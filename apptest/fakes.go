package apptest

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/isurutmv/cogwheel/event"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/storage"
)

// ---- mail ---------------------------------------------------------------------------------------

// MailFake records mail instead of sending it.
type MailFake struct {
	t      testing.TB
	mu     sync.Mutex
	sent   []*mail.Message
	queued []*mail.Message
}

// FakeMail records the messages the application sends or queues, rendered,
// instead of delivering them.
func (a *App) FakeMail() *MailFake {
	f := &MailFake{t: a.T}
	m := mail.Default()
	m.Intercept(f)
	a.T.Cleanup(func() { m.Intercept(nil) })
	return f
}

// Intercept implements mail.Interceptor.
func (f *MailFake) Intercept(_ context.Context, msg *mail.Message, queued bool) error {
	cp := *msg
	f.mu.Lock()
	defer f.mu.Unlock()
	if queued {
		f.queued = append(f.queued, &cp)
	} else {
		f.sent = append(f.sent, &cp)
	}
	return nil
}

// Sent returns the messages sent (not queued), oldest first.
func (f *MailFake) Sent() []*mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*mail.Message(nil), f.sent...)
}

// Queued returns the messages queued with mail.Queue, oldest first.
func (f *MailFake) Queued() []*mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*mail.Message(nil), f.queued...)
}

func matching(list []*mail.Message, fns []func(*mail.Message) bool) []*mail.Message {
	var out []*mail.Message
	for _, m := range list {
		ok := true
		for _, fn := range fns {
			if !fn(m) {
				ok = false
			}
		}
		if ok {
			out = append(out, m)
		}
	}
	return out
}

func subjects(list []*mail.Message) string {
	var s []string
	for _, m := range list {
		s = append(s, fmt.Sprintf("%q to %v", m.Subject, addresses(m)))
	}
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, "; ")
}

func addresses(m *mail.Message) []string {
	var out []string
	for _, a := range m.Recipients() {
		out = append(out, a.Email)
	}
	return out
}

// To matches messages sent to an address.
func To(email string) func(*mail.Message) bool {
	return func(m *mail.Message) bool {
		for _, a := range addresses(m) {
			if strings.EqualFold(a, email) {
				return true
			}
		}
		return false
	}
}

// LinkIn returns the first link in a message (its HTML, or its text) whose URL
// contains part, as a path with its query, ready to request; "" when there is
// none. Use it to follow verification and password reset links.
func LinkIn(msg *mail.Message, part string) string {
	for _, body := range []string{msg.HTML, msg.Text} {
		for _, m := range linkPattern.FindAllString(body, -1) {
			m = html.UnescapeString(m)
			if !strings.Contains(m, part) {
				continue
			}
			if u, err := url.Parse(m); err == nil {
				return u.RequestURI()
			}
		}
	}
	return ""
}

var linkPattern = regexp.MustCompile(`https?://[^\s"'<>()]+`)

// Subject matches messages whose subject contains text.
func Subject(text string) func(*mail.Message) bool {
	return func(m *mail.Message) bool { return strings.Contains(m.Subject, text) }
}

// AssertSent checks that a message matching every filter (To, Subject or your
// own) was sent, and returns the last one.
func (f *MailFake) AssertSent(filters ...func(*mail.Message) bool) *mail.Message {
	f.t.Helper()
	found := matching(f.Sent(), filters)
	if len(found) == 0 {
		f.t.Fatalf("no matching message was sent; sent: %s", subjects(f.Sent()))
	}
	return found[len(found)-1]
}

// AssertSentCount checks how many messages were sent.
func (f *MailFake) AssertSentCount(n int) {
	f.t.Helper()
	if got := len(f.Sent()); got != n {
		f.t.Fatalf("%d messages were sent, want %d: %s", got, n, subjects(f.Sent()))
	}
}

// AssertNotSent checks that no message matching the filters was sent.
func (f *MailFake) AssertNotSent(filters ...func(*mail.Message) bool) {
	f.t.Helper()
	if found := matching(f.Sent(), filters); len(found) > 0 {
		f.t.Fatalf("a matching message was sent: %s", subjects(found))
	}
}

// AssertNothingSent checks that nothing was sent.
func (f *MailFake) AssertNothingSent() {
	f.t.Helper()
	if s := f.Sent(); len(s) > 0 {
		f.t.Fatalf("messages were sent: %s", subjects(s))
	}
}

// AssertQueued checks that a matching message was queued, and returns the last.
func (f *MailFake) AssertQueued(filters ...func(*mail.Message) bool) *mail.Message {
	f.t.Helper()
	found := matching(f.Queued(), filters)
	if len(found) == 0 {
		f.t.Fatalf("no matching message was queued; queued: %s", subjects(f.Queued()))
	}
	return found[len(found)-1]
}

// AssertNothingQueued checks that no message was queued.
func (f *MailFake) AssertNothingQueued() {
	f.t.Helper()
	if q := f.Queued(); len(q) > 0 {
		f.t.Fatalf("messages were queued: %s", subjects(q))
	}
}

// ---- queue --------------------------------------------------------------------------------------

// QueueFake records jobs instead of running or storing them.
type QueueFake struct {
	t  testing.TB
	m  *queue.Manager
	mu sync.Mutex
	// pushed jobs, oldest first
	jobs []queue.Pushed
}

// FakeQueue records the jobs the application dispatches, on every connection,
// instead of queueing them. Run handles them when a test wants their effects.
func (a *App) FakeQueue() *QueueFake {
	f := &QueueFake{t: a.T, m: queue.Default()}
	f.m.Intercept(func(_ context.Context, p queue.Pushed) error {
		f.mu.Lock()
		f.jobs = append(f.jobs, p)
		f.mu.Unlock()
		return nil
	})
	a.T.Cleanup(func() { f.m.Intercept(nil) })
	return f
}

// Jobs returns the jobs pushed so far, oldest first.
func (f *QueueFake) Jobs() []queue.Pushed {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]queue.Pushed(nil), f.jobs...)
}

func sameType(a, b any) bool { return reflect.TypeOf(a) == reflect.TypeOf(b) }

func (f *QueueFake) of(job queue.Job, fns []func(queue.Job) bool) []queue.Pushed {
	var out []queue.Pushed
	for _, p := range f.Jobs() {
		if !sameType(p.Job, job) {
			continue
		}
		ok := true
		for _, fn := range fns {
			if !fn(p.Job) {
				ok = false
			}
		}
		if ok {
			out = append(out, p)
		}
	}
	return out
}

func (f *QueueFake) names() string {
	var s []string
	for _, p := range f.Jobs() {
		s = append(s, p.Name+"@"+p.Queue)
	}
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

// AssertPushed checks that a job of job's type (a zero value is fine) was
// pushed, matching every filter when given.
func (f *QueueFake) AssertPushed(job queue.Job, filters ...func(queue.Job) bool) {
	f.t.Helper()
	if len(f.of(job, filters)) == 0 {
		f.t.Fatalf("no matching %T was pushed; pushed: %s", job, f.names())
	}
}

// AssertPushedOn checks that a job of job's type was pushed to a queue.
func (f *QueueFake) AssertPushedOn(queueName string, job queue.Job) {
	f.t.Helper()
	for _, p := range f.of(job, nil) {
		if p.Queue == queueName {
			return
		}
	}
	f.t.Fatalf("no %T was pushed to %q; pushed: %s", job, queueName, f.names())
}

// AssertPushedTimes checks how many jobs of job's type were pushed.
func (f *QueueFake) AssertPushedTimes(job queue.Job, n int) {
	f.t.Helper()
	if got := len(f.of(job, nil)); got != n {
		f.t.Fatalf("%T was pushed %d times, want %d", job, got, n)
	}
}

// AssertNotPushed checks that no job of job's type was pushed.
func (f *QueueFake) AssertNotPushed(job queue.Job) {
	f.t.Helper()
	if got := len(f.of(job, nil)); got > 0 {
		f.t.Fatalf("%T was pushed %d times, want none", job, got)
	}
}

// AssertNothingPushed checks that no job was pushed.
func (f *QueueFake) AssertNothingPushed() {
	f.t.Helper()
	if len(f.Jobs()) > 0 {
		f.t.Fatalf("jobs were pushed: %s", f.names())
	}
}

// Run handles the recorded jobs now, oldest first, including jobs they push,
// and forgets them. A failing job fails the test.
func (f *QueueFake) Run(ctx context.Context) {
	f.t.Helper()
	for range 1000 {
		f.mu.Lock()
		if len(f.jobs) == 0 {
			f.mu.Unlock()
			return
		}
		p := f.jobs[0]
		f.jobs = f.jobs[1:]
		f.mu.Unlock()
		if err := p.Job.Handle(ctx); err != nil {
			f.t.Fatalf("job %s failed: %v", p.Name, err)
		}
	}
	f.t.Fatal("apptest: jobs kept pushing jobs (1000 run)")
}

// Pushed returns the pushed jobs of type T.
func Pushed[T queue.Job](f *QueueFake) []T {
	var out []T
	for _, p := range f.Jobs() {
		if j, ok := p.Job.(T); ok {
			out = append(out, j)
		}
	}
	return out
}

// ---- events -----------------------------------------------------------------------------------

// EventFake records events instead of running their listeners.
type EventFake struct {
	t      testing.TB
	only   map[reflect.Type]bool
	mu     sync.Mutex
	events []any
}

// FakeEvents records dispatched events and doesn't run their listeners. With
// examples (zero values are fine), only events of those types are faked; others
// are dispatched as usual.
func (a *App) FakeEvents(only ...any) *EventFake {
	f := &EventFake{t: a.T, only: map[reflect.Type]bool{}}
	for _, e := range only {
		f.only[reflect.TypeOf(e)] = true
	}
	b := event.Default()
	b.Intercept(func(_ context.Context, e any) bool {
		if len(f.only) > 0 && !f.only[reflect.TypeOf(e)] {
			return false
		}
		f.mu.Lock()
		f.events = append(f.events, e)
		f.mu.Unlock()
		return true
	})
	a.T.Cleanup(func() { b.Intercept(nil) })
	return f
}

// Events returns the recorded events, oldest first.
func (f *EventFake) Events() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]any(nil), f.events...)
}

func (f *EventFake) of(e any, fns []func(any) bool) []any {
	var out []any
	for _, got := range f.Events() {
		if !sameType(got, e) {
			continue
		}
		ok := true
		for _, fn := range fns {
			if !fn(got) {
				ok = false
			}
		}
		if ok {
			out = append(out, got)
		}
	}
	return out
}

func (f *EventFake) names() string {
	var s []string
	for _, e := range f.Events() {
		s = append(s, fmt.Sprintf("%T", e))
	}
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

// AssertDispatched checks that an event of e's type was dispatched, matching
// every filter when given.
func (f *EventFake) AssertDispatched(e any, filters ...func(any) bool) {
	f.t.Helper()
	if len(f.of(e, filters)) == 0 {
		f.t.Fatalf("no matching %T was dispatched; dispatched: %s", e, f.names())
	}
}

// AssertDispatchedTimes checks how many events of e's type were dispatched.
func (f *EventFake) AssertDispatchedTimes(e any, n int) {
	f.t.Helper()
	if got := len(f.of(e, nil)); got != n {
		f.t.Fatalf("%T was dispatched %d times, want %d", e, got, n)
	}
}

// AssertNotDispatched checks that no event of e's type was dispatched.
func (f *EventFake) AssertNotDispatched(e any) {
	f.t.Helper()
	if got := len(f.of(e, nil)); got > 0 {
		f.t.Fatalf("%T was dispatched %d times, want none", e, got)
	}
}

// AssertNothingDispatched checks that no faked event was dispatched.
func (f *EventFake) AssertNothingDispatched() {
	f.t.Helper()
	if len(f.Events()) > 0 {
		f.t.Fatalf("events were dispatched: %s", f.names())
	}
}

// Dispatched returns the recorded events of type T.
func Dispatched[T any](f *EventFake) []T {
	var out []T
	for _, e := range f.Events() {
		if v, ok := e.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

// ---- storage ------------------------------------------------------------------------------------

// DiskFake is a disk replaced by an empty temporary directory.
type DiskFake struct {
	*storage.Storage
	t   testing.TB
	ctx context.Context
}

// FakeStorage replaces a disk (the default disk when name is "") with an empty
// temporary directory for the rest of the test.
func (a *App) FakeStorage(name string) *DiskFake {
	a.T.Helper()
	m := storage.Default()
	if m == nil {
		a.T.Fatal("apptest: the application has no storage manager (storage.Use)")
	}
	if name == "" {
		d, err := m.Disk("")
		if err != nil {
			a.T.Fatalf("apptest: %v", err)
		}
		name = d.Name()
	}
	local, err := storage.NewLocal(a.T.TempDir(), "/storage/"+name, name, nil)
	if err != nil {
		a.T.Fatalf("apptest: %v", err)
	}
	s := storage.New(name, local)
	m.Set(name, s)
	return &DiskFake{Storage: s, t: a.T, ctx: a}
}

// AssertExists checks that files exist on the disk.
func (d *DiskFake) AssertExists(paths ...string) *DiskFake {
	d.t.Helper()
	for _, p := range paths {
		if ok, err := d.Exists(d.ctx, p); err != nil || !ok {
			d.t.Fatalf("%s isn't on the %s disk", p, d.Name())
		}
	}
	return d
}

// AssertMissing checks that files don't exist on the disk.
func (d *DiskFake) AssertMissing(paths ...string) *DiskFake {
	d.t.Helper()
	for _, p := range paths {
		if ok, _ := d.Exists(d.ctx, p); ok {
			d.t.Fatalf("%s shouldn't be on the %s disk", p, d.Name())
		}
	}
	return d
}

// AssertCount checks how many files a directory of the disk holds ("" for the
// root), counting subdirectories' files too.
func (d *DiskFake) AssertCount(dir string, n int) *DiskFake {
	d.t.Helper()
	files, err := d.AllFiles(d.ctx, dir)
	if err != nil {
		d.t.Fatalf("listing %s: %v", dir, err)
	}
	if len(files) != n {
		d.t.Fatalf("%q on the %s disk has %d files, want %d", dir, d.Name(), len(files), n)
	}
	return d
}
