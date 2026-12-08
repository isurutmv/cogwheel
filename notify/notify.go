// Package notify sends notifications over channels: email, the database (for
// an in-app inbox) and Slack, now or from a queue.
//
//	type InvoicePaid struct {
//		InvoiceID int64 `json:"invoice_id"`
//	}
//
//	func (n *InvoicePaid) Via(notify.Notifiable) []string { return []string{"mail", "database"} }
//	func (n *InvoicePaid) ToMail(ctx context.Context, to notify.Notifiable) (*mail.Message, error) { ... }
//	func (n *InvoicePaid) ToDatabase(ctx context.Context, to notify.Notifiable) (map[string]any, error) { ... }
//
//	err := notify.Send(ctx, user, &notifications.InvoicePaid{InvoiceID: inv.ID})
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/queue"
)

// Notifiable receives notifications; usually the user model.
type Notifiable interface {
	// RouteNotificationFor says where a channel delivers: an email address
	// (string or mail.Address) for "mail", a DatabaseRoute for "database", a
	// webhook URL for "slack". nil skips the channel.
	RouteNotificationFor(channel string) any
}

// Notification is a message to notifiables. Its exported fields are stored as
// JSON when it is queued.
type Notification interface {
	// Via lists the channels to deliver on.
	Via(to Notifiable) []string
}

// Channel content.
type (
	// MailNotification builds the email. To defaults to the "mail" route.
	MailNotification interface {
		ToMail(ctx context.Context, to Notifiable) (*mail.Message, error)
	}
	// DatabaseNotification builds the data stored for the in-app inbox.
	DatabaseNotification interface {
		ToDatabase(ctx context.Context, to Notifiable) (map[string]any, error)
	}
	// SlackNotification builds a Slack message.
	SlackNotification interface {
		ToSlack(ctx context.Context, to Notifiable) (*SlackMessage, error)
	}
	// ShouldQueue makes a notification go through the queue when it returns
	// true. Queued notifications get the notifiable's routes, not the
	// notifiable itself: keep what the message needs in the notification.
	ShouldQueue interface{ ShouldQueue() bool }
	// Named overrides the name stored with queued and database notifications.
	Named interface{ NotificationName() string }
)

// DatabaseRoute identifies a notifiable in the notifications table.
type DatabaseRoute struct {
	Type string `json:"type"` // e.g. "users"
	ID   string `json:"id"`
}

// Channel delivers notifications.
type Channel interface {
	Send(ctx context.Context, to Notifiable, n Notification) error
}

// ChannelFunc adapts a function to Channel.
type ChannelFunc func(ctx context.Context, to Notifiable, n Notification) error

// Send implements Channel.
func (f ChannelFunc) Send(ctx context.Context, to Notifiable, n Notification) error {
	return f(ctx, to, n)
}

// ---- registry ---------------------------------------------------------------------------

var registry = struct {
	sync.RWMutex
	types map[string]reflect.Type
}{types: map[string]reflect.Type{}}

// Register makes notification types known to queue workers.
func Register(ns ...Notification) {
	registry.Lock()
	defer registry.Unlock()
	for _, n := range ns {
		registry.types[NameOf(n)] = elem(reflect.TypeOf(n))
	}
}

func elem(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// NameOf returns the name a notification is stored under.
func NameOf(n Notification) string {
	if nn, ok := n.(Named); ok {
		return nn.NotificationName()
	}
	return elem(reflect.TypeOf(n)).String()
}

// ---- manager -------------------------------------------------------------------------------

// Manager sends notifications.
type Manager struct {
	db       func() (*database.DB, error)
	table    string
	mail     func() *mail.Manager
	queue    func() *queue.Manager
	mu       sync.RWMutex
	channels map[string]Channel
	client   *http.Client
}

// Option configures a Manager.
type Option func(*Manager)

// WithDatabase stores database notifications in table (default
// "notifications") on the connection.
func WithDatabase(db func() (*database.DB, error), table string) Option {
	return func(m *Manager) { m.db, m.table = db, table }
}

// WithMail sets the mailer (default: the mail package's default manager).
func WithMail(fn func() *mail.Manager) Option { return func(m *Manager) { m.mail = fn } }

// WithQueue sets the queue (default: the queue package's default manager).
func WithQueue(fn func() *queue.Manager) Option { return func(m *Manager) { m.queue = fn } }

// WithChannel adds or replaces a channel.
func WithChannel(name string, c Channel) Option {
	return func(m *Manager) { m.channels[name] = c }
}

// NewManager returns a manager with the mail, database and slack channels.
func NewManager(opts ...Option) *Manager {
	m := &Manager{table: "notifications", mail: mail.Default, queue: queue.Default,
		channels: map[string]Channel{}, client: &http.Client{Timeout: 15 * time.Second}}
	m.channels["mail"] = ChannelFunc(m.sendMail)
	m.channels["database"] = ChannelFunc(m.sendDatabase)
	m.channels["slack"] = ChannelFunc(m.sendSlack)
	for _, o := range opts {
		o(m)
	}
	if m.table == "" {
		m.table = "notifications"
	}
	return m
}

// Extend adds or replaces a channel.
func (m *Manager) Extend(name string, c Channel) {
	m.mu.Lock()
	m.channels[name] = c
	m.mu.Unlock()
}

// Send delivers n to a notifiable on each of its channels, or queues it if it
// implements ShouldQueue.
func (m *Manager) Send(ctx context.Context, to Notifiable, n Notification) error {
	if q, ok := n.(ShouldQueue); ok && q.ShouldQueue() {
		return m.enqueue(ctx, to, n)
	}
	return m.SendNow(ctx, to, n)
}

// SendNow delivers n now, whether or not it would be queued.
func (m *Manager) SendNow(ctx context.Context, to Notifiable, n Notification) error {
	var errs []error
	for _, ch := range n.Via(to) {
		if err := m.deliver(ctx, ch, to, n); err != nil {
			errs = append(errs, fmt.Errorf("notify: %s via %s: %w", NameOf(n), ch, err))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) deliver(ctx context.Context, ch string, to Notifiable, n Notification) error {
	m.mu.RLock()
	c, ok := m.channels[ch]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel %q", ch)
	}
	return c.Send(ctx, to, n)
}

// ---- channels ------------------------------------------------------------------------------

func mailRoute(v any) (mail.Address, bool) {
	switch r := v.(type) {
	case string:
		if r == "" {
			return mail.Address{}, false
		}
		a, err := mail.ParseAddress(r)
		if err != nil {
			return mail.Address{Email: r}, true
		}
		return a, true
	case mail.Address:
		return r, r.Email != ""
	case *mail.Address:
		if r != nil {
			return *r, r.Email != ""
		}
	case map[string]any: // a queued route
		email, _ := r["email"].(string)
		name, _ := r["name"].(string)
		return mail.Address{Name: name, Email: email}, email != ""
	}
	return mail.Address{}, false
}

func (m *Manager) sendMail(ctx context.Context, to Notifiable, n Notification) error {
	mn, ok := n.(MailNotification)
	if !ok {
		return fmt.Errorf("%s has no ToMail method", NameOf(n))
	}
	msg, err := mn.ToMail(ctx, to)
	if err != nil || msg == nil {
		return err
	}
	if len(msg.Recipients()) == 0 {
		addr, ok := mailRoute(to.RouteNotificationFor("mail"))
		if !ok {
			return nil // nowhere to send
		}
		msg.To = []mail.Address{addr}
	}
	return m.mail().Send(ctx, msg)
}

func dbRoute(v any) (DatabaseRoute, bool) {
	switch r := v.(type) {
	case DatabaseRoute:
		return r, r.ID != ""
	case *DatabaseRoute:
		if r != nil {
			return *r, r.ID != ""
		}
	case map[string]any: // a queued route
		t, _ := r["type"].(string)
		id, _ := r["id"].(string)
		return DatabaseRoute{Type: t, ID: id}, id != ""
	}
	return DatabaseRoute{}, false
}

func (m *Manager) sendDatabase(ctx context.Context, to Notifiable, n Notification) error {
	dn, ok := n.(DatabaseNotification)
	if !ok {
		return fmt.Errorf("%s has no ToDatabase method", NameOf(n))
	}
	if m.db == nil {
		return errors.New("the database channel needs notify.WithDatabase")
	}
	route, ok := dbRoute(to.RouteNotificationFor("database"))
	if !ok {
		return nil
	}
	data, err := dn.ToDatabase(ctx, to)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	db, err := m.db()
	if err != nil {
		return err
	}
	return db.Table(m.table).Insert(ctx, database.Map{
		"id": newID(), "type": NameOf(n), "notifiable_type": route.Type, "notifiable_id": route.ID,
		"data": string(raw), "read_at": nil, "created_at": clock.Now().UTC(),
	})
}

// SlackMessage is posted to a Slack incoming webhook. Blocks are Block Kit
// blocks; Text is the fallback shown in notifications.
type SlackMessage struct {
	Text      string `json:"text"`
	Blocks    []any  `json:"blocks,omitempty"`
	Username  string `json:"username,omitempty"`
	IconEmoji string `json:"icon_emoji,omitempty"`
	Channel   string `json:"channel,omitempty"`
}

func (m *Manager) sendSlack(ctx context.Context, to Notifiable, n Notification) error {
	sn, ok := n.(SlackNotification)
	if !ok {
		return fmt.Errorf("%s has no ToSlack method", NameOf(n))
	}
	url, _ := to.RouteNotificationFor("slack").(string)
	if url == "" {
		return nil
	}
	msg, err := sn.ToSlack(ctx, to)
	if err != nil || msg == nil {
		return err
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("slack answered %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func newID() string {
	var u [16]byte
	_, _ = rand.Read(u[:])
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	h := hex.EncodeToString(u[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ---- queued notifications ---------------------------------------------------------------------

// Routes is a notifiable reduced to its routes, which queued notifications
// receive.
type Routes map[string]any

// RouteNotificationFor implements Notifiable.
func (r Routes) RouteNotificationFor(channel string) any { return r[channel] }

// Route builds a notifiable from routes, for notifying someone who isn't a
// user: notify.Send(ctx, notify.Route("mail", "ops@acme.test"), n).
func Route(channel string, route any) Routes { return Routes{channel: route} }

// SendQueued is the queue job that delivers a queued notification on one
// channel.
type SendQueued struct {
	Name         string          `json:"name"`
	Notification json.RawMessage `json:"notification"`
	Channel      string          `json:"channel"`
	Routes       Routes          `json:"routes"`
}

// JobName implements queue.Named.
func (*SendQueued) JobName() string { return "notify.SendQueued" }

// Handle implements queue.Job.
func (j *SendQueued) Handle(ctx context.Context) error {
	registry.RLock()
	t, ok := registry.types[j.Name]
	registry.RUnlock()
	if !ok {
		return queue.Fail(fmt.Errorf("notify: unknown notification %q; register it with notify.Register", j.Name))
	}
	v := reflect.New(t)
	if err := json.Unmarshal(j.Notification, v.Interface()); err != nil {
		return queue.Fail(err)
	}
	n, ok := v.Interface().(Notification)
	if !ok {
		return queue.Fail(fmt.Errorf("notify: %s is not a Notification", j.Name))
	}
	return Default().deliver(ctx, j.Channel, j.Routes, n)
}

// Tries implements queue.HasTries.
func (*SendQueued) Tries() int { return 3 }

// Backoff implements queue.HasBackoff.
func (*SendQueued) Backoff() []time.Duration { return []time.Duration{10 * time.Second, time.Minute} }

func init() { queue.Register(&SendQueued{}) }

func (m *Manager) enqueue(ctx context.Context, to Notifiable, n Notification) error {
	raw, err := json.Marshal(n)
	if err != nil {
		return fmt.Errorf("notify: encoding %s: %w", NameOf(n), err)
	}
	var opts []queue.Option
	if q, ok := n.(queue.HasQueue); ok {
		opts = append(opts, queue.OnQueue(q.Queue()))
	}
	var errs []error
	for _, ch := range n.Via(to) {
		route := to.RouteNotificationFor(ch)
		if a, ok := route.(*mail.Address); ok && a != nil {
			route = *a
		}
		if r, ok := route.(*DatabaseRoute); ok && r != nil {
			route = *r
		}
		if route == nil {
			continue
		}
		job := &SendQueued{Name: NameOf(n), Notification: raw, Channel: ch, Routes: Routes{ch: route}}
		if err := m.queue().Dispatch(ctx, job, opts...); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ---- the database inbox ---------------------------------------------------------------------------

// Record is a stored database notification.
type Record struct {
	ID             string         `json:"id"`
	Type           string         `json:"type"`
	NotifiableType string         `json:"-"`
	NotifiableID   string         `json:"-"`
	Data           map[string]any `json:"data"`
	ReadAt         *time.Time     `json:"read_at"`
	CreatedAt      time.Time      `json:"created_at"`
}

// Read reports whether the notification was read.
func (r Record) Read() bool { return r.ReadAt != nil }

type recordRow struct {
	ID             string
	Type           string
	NotifiableType string
	NotifiableID   string
	Data           string
	ReadAt         *time.Time
	CreatedAt      time.Time
}

func (m *Manager) inbox(to Notifiable) (*database.Builder, error) {
	if m.db == nil {
		return nil, errors.New("notify: the inbox needs notify.WithDatabase")
	}
	route, ok := dbRoute(to.RouteNotificationFor("database"))
	if !ok {
		return nil, errors.New("notify: the notifiable has no database route")
	}
	db, err := m.db()
	if err != nil {
		return nil, err
	}
	return db.Table(m.table).Where("notifiable_type", route.Type).Where("notifiable_id", route.ID), nil
}

// Notifications returns a notifiable's database notifications, newest first;
// unreadOnly limits them to unread ones.
func (m *Manager) Notifications(ctx context.Context, to Notifiable, unreadOnly bool) ([]Record, error) {
	q, err := m.inbox(to)
	if err != nil {
		return nil, err
	}
	if unreadOnly {
		q.WhereNull("read_at")
	}
	var rows []recordRow
	if err := q.OrderByDesc("created_at").OrderByDesc("id").Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]Record, len(rows))
	for i, r := range rows {
		out[i] = Record{ID: r.ID, Type: r.Type, NotifiableType: r.NotifiableType, NotifiableID: r.NotifiableID,
			ReadAt: r.ReadAt, CreatedAt: r.CreatedAt}
		_ = json.Unmarshal([]byte(r.Data), &out[i].Data)
	}
	return out, nil
}

// UnreadCount counts a notifiable's unread notifications.
func (m *Manager) UnreadCount(ctx context.Context, to Notifiable) (int64, error) {
	q, err := m.inbox(to)
	if err != nil {
		return 0, err
	}
	return q.WhereNull("read_at").Count(ctx)
}

// MarkAsRead marks notifications read; no IDs marks them all.
func (m *Manager) MarkAsRead(ctx context.Context, to Notifiable, ids ...string) error {
	q, err := m.inbox(to)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		q.WhereIn("id", ids)
	}
	_, err = q.WhereNull("read_at").Update(ctx, database.Map{"read_at": clock.Now().UTC()})
	return err
}

// Delete deletes notifications; no IDs deletes them all.
func (m *Manager) Delete(ctx context.Context, to Notifiable, ids ...string) error {
	q, err := m.inbox(to)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		q.WhereIn("id", ids)
	}
	_, err = q.Delete(ctx)
	return err
}

// ---- the default manager ------------------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = NewManager()
)

// Default returns the default manager.
func Default() *Manager {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default manager.
func Use(m *Manager) {
	if m == nil {
		m = NewManager()
	}
	defMu.Lock()
	def = m
	defMu.Unlock()
}

// Send delivers (or queues) a notification with the default manager.
func Send(ctx context.Context, to Notifiable, n Notification) error {
	return Default().Send(ctx, to, n)
}

// SendAll delivers a notification to several notifiables.
func SendAll[N Notifiable](ctx context.Context, list []N, n Notification) error {
	var errs []error
	for _, to := range list {
		errs = append(errs, Default().Send(ctx, to, n))
	}
	return errors.Join(errs...)
}

// SendNow delivers a notification now with the default manager.
func SendNow(ctx context.Context, to Notifiable, n Notification) error {
	return Default().SendNow(ctx, to, n)
}
