// Package mail sends email through SMTP, Amazon SES, Mailgun, Postmark or
// Resend, renders bodies from view templates, queues messages, and keeps a
// local preview for development.
//
//	err := mail.Send(ctx, &mail.Message{
//		To:      []mail.Address{mail.Addr(user.Email, user.Name)},
//		Subject: "Welcome to Acme",
//		View:    "emails/welcome",
//		Data:    map[string]any{"user": user},
//	})
//	err = mail.Queue(ctx, msg) // sent by a queue worker
package mail

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/queue"
)

// MailerConfig configures one named mailer.
type MailerConfig struct {
	// Transport is "smtp", "ses", "mailgun", "postmark", "resend", "log",
	// "preview", "array" or "failover".
	Transport string

	// SMTP.
	Host       string
	Port       int
	Username   string
	Password   string
	Encryption string // "starttls" (default), "tls" or "none"
	LocalName  string

	// API keys: Key for SES (with Secret and Region), Mailgun (with Domain) and
	// Resend; Token for Postmark.
	Key              string
	Secret           string
	SessionToken     string
	Region           string
	Domain           string
	Token            string
	MessageStream    string
	ConfigurationSet string
	// Endpoint overrides the provider's API address (Mailgun EU, tests).
	Endpoint string

	// Path is the preview transport's directory.
	Path string
	// Mailers lists the failover transport's mailers, in order.
	Mailers []string
}

// Config lists the mailers.
type Config struct {
	Default string
	// From is the sender of messages that don't set one.
	From    Address
	Mailers map[string]MailerConfig
}

// Renderer renders a named template, such as the view engine.
type Renderer interface {
	String(name string, data any) (string, error)
}

// Manager builds mailers and sends messages.
type Manager struct {
	cfg      Config
	renderer Renderer
	logger   *slog.Logger
	queue    func() *queue.Manager

	mu          sync.Mutex
	transports  map[string]Transport
	interceptor Interceptor
	observers   []func(ctx context.Context, msg *Message, err error)
}

// Observe calls fn after every message is handed to its transport, with the
// transport's error (sent directly, or by a queue worker for queued mail).
func (m *Manager) Observe(fn func(ctx context.Context, msg *Message, err error)) {
	m.mu.Lock()
	m.observers = append(m.observers, fn)
	m.mu.Unlock()
}

func (m *Manager) observed(ctx context.Context, msg *Message, err error) error {
	m.mu.Lock()
	obs := m.observers
	m.mu.Unlock()
	for _, fn := range obs {
		fn(ctx, msg, err)
	}
	return err
}

// Interceptor receives messages instead of their mailers: a mail fake in tests.
// queued tells whether the message was queued (Queue) rather than sent (Send).
// Messages arrive rendered, with their HTML and text bodies.
type Interceptor interface {
	Intercept(ctx context.Context, msg *Message, queued bool) error
}

// Intercept sends every message to i instead of delivering or queueing it, until
// Intercept(nil).
func (m *Manager) Intercept(i Interceptor) {
	m.mu.Lock()
	m.interceptor = i
	m.mu.Unlock()
}

func (m *Manager) intercepting() Interceptor {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.interceptor
}

// Option configures a Manager.
type Option func(*Manager)

// WithRenderer renders Message.View (pass the view engine).
func WithRenderer(r Renderer) Option { return func(m *Manager) { m.renderer = r } }

// WithLogger sets the log transport's logger.
func WithLogger(l *slog.Logger) Option { return func(m *Manager) { m.logger = l } }

// WithQueue sets the queue Queue dispatches on (default: the queue package's
// default manager).
func WithQueue(fn func() *queue.Manager) Option { return func(m *Manager) { m.queue = fn } }

// WithTransport installs a transport under a mailer name, overriding the
// configuration (custom providers, tests).
func WithTransport(name string, t Transport) Option {
	return func(m *Manager) { m.transports[name] = t }
}

// NewManager returns a manager for cfg.
func NewManager(cfg Config, opts ...Option) *Manager {
	if cfg.Default == "" {
		cfg.Default = "log"
	}
	m := &Manager{cfg: cfg, transports: map[string]Transport{}, queue: queue.Default}
	for _, o := range opts {
		o(m)
	}
	return m
}

// Mailer returns a mailer's transport ("" for the default).
func (m *Manager) Mailer(name string) (Transport, error) {
	if name == "" {
		name = m.cfg.Default
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.transport(name, 0)
}

func (m *Manager) transport(name string, depth int) (Transport, error) {
	if t, ok := m.transports[name]; ok {
		return t, nil
	}
	mc, ok := m.cfg.Mailers[name]
	if !ok {
		if name == "log" || name == "array" {
			mc = MailerConfig{Transport: name}
		} else {
			return nil, fmt.Errorf("mail: no mailer named %q", name)
		}
	}
	var t Transport
	switch mc.Transport {
	case "smtp":
		t = &SMTP{Host: mc.Host, Port: mc.Port, Username: mc.Username, Password: mc.Password, Encryption: mc.Encryption, LocalName: mc.LocalName}
	case "ses":
		t = SES{Key: mc.Key, Secret: mc.Secret, SessionToken: mc.SessionToken, Region: mc.Region, ConfigurationSet: mc.ConfigurationSet, Endpoint: mc.Endpoint}
	case "mailgun":
		t = Mailgun{Key: mc.Key, Domain: mc.Domain, Endpoint: mc.Endpoint}
	case "postmark":
		t = Postmark{Token: mc.Token, MessageStream: mc.MessageStream, Endpoint: mc.Endpoint}
	case "resend":
		t = Resend{Key: mc.Key, Endpoint: mc.Endpoint}
	case "log":
		t = Log{Logger: m.logger}
	case "array":
		t = &Array{}
	case "preview":
		dir := mc.Path
		if dir == "" {
			dir = "storage/framework/mail"
		}
		t = Preview{Dir: dir}
	case "failover":
		if depth > 3 {
			return nil, fmt.Errorf("mail: failover mailers nest too deep")
		}
		var list Failover
		for _, n := range mc.Mailers {
			sub, err := m.transport(n, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, sub)
		}
		t = list
	default:
		return nil, fmt.Errorf("mail: mailer %q has unknown transport %q", name, mc.Transport)
	}
	m.transports[name] = t
	return t, nil
}

// prepare fills in From, renders the view and makes the text version.
func (m *Manager) prepare(msg *Message) error {
	if msg.From.Email == "" {
		msg.From = m.cfg.From
	}
	if msg.View != "" {
		if m.renderer == nil {
			return fmt.Errorf("mail: Message.View needs a renderer (mail.WithRenderer)")
		}
		html, err := m.renderer.String(msg.View, msg.Data)
		if err != nil {
			return fmt.Errorf("mail: rendering %s: %w", msg.View, err)
		}
		msg.HTML, msg.View, msg.Data = html, "", nil
	}
	if msg.Text == "" && msg.HTML != "" {
		msg.Text = TextFromHTML(msg.HTML)
	}
	if msg.From.Email == "" {
		return fmt.Errorf("mail: no From address (set MAIL_FROM_ADDRESS)")
	}
	if len(msg.Recipients()) == 0 {
		return fmt.Errorf("mail: %q has no recipients", msg.Subject)
	}
	return nil
}

// Send renders and sends a message now.
func (m *Manager) Send(ctx context.Context, msg *Message) error {
	if err := m.prepare(msg); err != nil {
		return err
	}
	if i := m.intercepting(); i != nil {
		return i.Intercept(ctx, msg, false)
	}
	t, err := m.Mailer(msg.Mailer)
	if err != nil {
		return err
	}
	return m.observed(ctx, msg, t.Send(ctx, msg))
}

// Queue renders a message now and has a queue worker send it, retrying on
// failure. The rendered message is stored with the job.
func (m *Manager) Queue(ctx context.Context, msg *Message, opts ...queue.Option) error {
	if err := m.prepare(msg); err != nil {
		return err
	}
	if i := m.intercepting(); i != nil {
		return i.Intercept(ctx, msg, true)
	}
	return m.queue().Dispatch(ctx, &SendQueued{Message: *msg}, opts...)
}

// SendQueued is the queue job that sends a queued message.
type SendQueued struct {
	Message Message `json:"message"`
}

// JobName implements queue.Named.
func (*SendQueued) JobName() string { return "mail.SendQueued" }

// Handle implements queue.Job.
func (j *SendQueued) Handle(ctx context.Context) error {
	m := Default()
	t, err := m.Mailer(j.Message.Mailer)
	if err != nil {
		return queue.Fail(err)
	}
	return m.observed(ctx, &j.Message, t.Send(ctx, &j.Message))
}

// Tries implements queue.HasTries.
func (*SendQueued) Tries() int { return 3 }

// Backoff implements queue.HasBackoff.
func (*SendQueued) Backoff() []time.Duration {
	return []time.Duration{10 * time.Second, time.Minute}
}

func init() { queue.Register(&SendQueued{}) }

// ---- the default manager ---------------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = NewManager(Config{})
)

// Default returns the default manager (logging messages until Use).
func Default() *Manager {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default manager.
func Use(m *Manager) {
	if m == nil {
		m = NewManager(Config{})
	}
	defMu.Lock()
	def = m
	defMu.Unlock()
}

// Send sends a message with the default manager.
func Send(ctx context.Context, msg *Message) error { return Default().Send(ctx, msg) }

// Queue queues a message with the default manager.
func Queue(ctx context.Context, msg *Message, opts ...queue.Option) error {
	return Default().Queue(ctx, msg, opts...)
}
