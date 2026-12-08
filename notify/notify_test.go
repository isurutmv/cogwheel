package notify_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/notify"
	"github.com/isurutmv/cogwheel/queue"
)

type user struct {
	ID    int64
	Name  string
	Email string
	Slack string
}

func (u *user) RouteNotificationFor(ch string) any {
	switch ch {
	case "mail":
		return mail.Addr(u.Email, u.Name)
	case "slack":
		return u.Slack
	case "database":
		return notify.DatabaseRoute{Type: "users", ID: "1"}
	}
	return nil
}

type InvoicePaid struct {
	Number string `json:"number"`
	Amount string `json:"amount"`
	Queued bool   `json:"queued"`
}

func (n *InvoicePaid) Via(notify.Notifiable) []string { return []string{"mail", "slack", "sms"} }
func (n *InvoicePaid) ToMail(_ context.Context, to notify.Notifiable) (*mail.Message, error) {
	return &mail.Message{Subject: "Invoice " + n.Number + " paid", Text: "Thanks for paying " + n.Amount}, nil
}
func (n *InvoicePaid) ToSlack(context.Context, notify.Notifiable) (*notify.SlackMessage, error) {
	return &notify.SlackMessage{Text: "Invoice " + n.Number + " was paid"}, nil
}
func (n *InvoicePaid) ShouldQueue() bool { return n.Queued }

func setup(t *testing.T) (*mail.Array, *[]string, *queue.Manager, *notify.Manager, *httptest.Server) {
	t.Helper()
	arr := &mail.Array{}
	mailer := mail.NewManager(mail.Config{Default: "test", From: mail.Addr("noreply@acme.test")}, mail.WithTransport("test", arr))
	var mu sync.Mutex
	var slack []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m notify.SlackMessage
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		slack = append(slack, m.Text)
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	q := queue.NewManager(queue.Config{Default: "mem", Connections: map[string]queue.ConnectionConfig{"mem": {Driver: "memory"}}},
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	var sms []string
	m := notify.NewManager(
		notify.WithMail(func() *mail.Manager { return mailer }),
		notify.WithQueue(func() *queue.Manager { return q }),
		notify.WithChannel("sms", notify.ChannelFunc(func(_ context.Context, to notify.Notifiable, n notify.Notification) error {
			sms = append(sms, notify.NameOf(n))
			return nil
		})),
	)
	notify.Use(m)
	t.Cleanup(func() { notify.Use(nil) })
	notify.Register(&InvoicePaid{})
	return arr, &sms, q, m, srv
}

func TestSendNow(t *testing.T) {
	arr, sms, _, _, srv := setup(t)
	ann := &user{ID: 1, Name: "Ann", Email: "ann@example.com", Slack: srv.URL}
	if err := notify.Send(context.Background(), ann, &InvoicePaid{Number: "INV-7", Amount: "$20"}); err != nil {
		t.Fatal(err)
	}
	sent := arr.Sent()
	if len(sent) != 1 || sent[0].To[0].Email != "ann@example.com" || sent[0].Subject != "Invoice INV-7 paid" {
		t.Errorf("mail = %+v", sent)
	}
	if len(*sms) != 1 || (*sms)[0] != "notify_test.InvoicePaid" {
		t.Errorf("sms = %v", *sms)
	}
	// No route: the channel is skipped.
	nobody := notify.Route("mail", "")
	if err := notify.SendNow(context.Background(), nobody, &InvoicePaid{}); err != nil {
		t.Errorf("empty routes should be skipped: %v", err)
	}
}

func TestQueued(t *testing.T) {
	arr, _, q, _, srv := setup(t)
	ann := &user{ID: 1, Name: "Ann", Email: "ann@example.com", Slack: srv.URL}
	ctx := context.Background()
	if err := notify.SendAll(ctx, []*user{ann}, &InvoicePaid{Number: "INV-8", Amount: "$5", Queued: true}); err != nil {
		t.Fatal(err)
	}
	if len(arr.Sent()) != 0 {
		t.Fatal("a queued notification was sent at once")
	}
	if err := q.Work(ctx, queue.WorkerOptions{StopWhenEmpty: true}); err != nil {
		t.Fatal(err)
	}
	sent := arr.Sent()
	if len(sent) != 1 || sent[0].To[0].Name != "Ann" || sent[0].Text != "Thanks for paying $5" {
		t.Errorf("queued mail = %+v", sent)
	}
	// The sms channel has no route on this user, so only mail and slack were queued.
	if failed, _ := q.Failed().All(ctx); len(failed) != 0 {
		t.Errorf("failed: %+v", failed)
	}
}

type broken struct{}

func (broken) Via(notify.Notifiable) []string { return []string{"mail", "database", "slack", "pigeon"} }

func TestErrors(t *testing.T) {
	setup(t)
	err := notify.SendNow(context.Background(), &user{Email: "a@b.test", Slack: "http://127.0.0.1:1"}, broken{})
	for _, want := range []string{"has no ToMail", "has no ToDatabase", "has no ToSlack", `unknown channel "pigeon"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v should mention %q", err, want)
		}
	}
}
