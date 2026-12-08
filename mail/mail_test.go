package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	netmail "net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	thttp "github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
)

func sample() *Message {
	return &Message{
		From:    Addr("hello@acme.test", "Acme"),
		To:      []Address{Addr("ann@example.com", "Ann Lee")},
		Cc:      []Address{Addr("cc@example.com")},
		Bcc:     []Address{Addr("secret@example.com")},
		ReplyTo: []Address{Addr("support@acme.test")},
		Subject: "Grüße from Acme",
		Text:    "Hello Ann",
		HTML:    "<p>Hello <b>Ann</b></p>",
		Headers: map[string]string{"X-Campaign": "welcome"},
	}
}

func TestMIME(t *testing.T) {
	msg := sample()
	msg.Attach("report.pdf", []byte("%PDF-1.4 data"))
	msg.Attachments = append(msg.Attachments, Attachment{Filename: "logo.png", Data: []byte("png"), Inline: true, ContentID: "logo"})
	raw, err := msg.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	m, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	subject, _ := dec.DecodeHeader(m.Header.Get("Subject"))
	if subject != "Grüße from Acme" || m.Header.Get("X-Campaign") != "welcome" {
		t.Errorf("headers: subject %q, campaign %q", subject, m.Header.Get("X-Campaign"))
	}
	if strings.Contains(string(raw), "secret@example.com") {
		t.Error("Bcc must not appear in the message")
	}
	if to, _ := m.Header.AddressList("To"); len(to) != 1 || to[0].Name != "Ann Lee" {
		t.Errorf("To = %v", to)
	}
	if m.Header.Get("Message-ID") == "" || m.Header.Get("Date") == "" || !strings.HasSuffix(m.Header.Get("Message-ID"), "@acme.test>") {
		t.Error("Message-ID and Date")
	}

	// multipart/mixed: [alternative: text, related: html + inline], attachment
	_, params, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	mr := multipart.NewReader(m.Body, params["boundary"])
	alt, _ := mr.NextPart()
	if !strings.HasPrefix(alt.Header.Get("Content-Type"), "multipart/alternative") {
		t.Fatalf("first part = %s", alt.Header.Get("Content-Type"))
	}
	_, ap, _ := mime.ParseMediaType(alt.Header.Get("Content-Type"))
	ar := multipart.NewReader(alt, ap["boundary"])
	text, _ := ar.NextPart()
	if b, _ := io.ReadAll(text); string(b) != "Hello Ann" {
		t.Errorf("text part = %q", b)
	}
	rel, _ := ar.NextPart()
	if !strings.HasPrefix(rel.Header.Get("Content-Type"), "multipart/related") {
		t.Errorf("html part = %s", rel.Header.Get("Content-Type"))
	}
	att, _ := mr.NextPart()
	if att.FileName() != "report.pdf" || att.Header.Get("Content-Type") != `application/pdf; name=report.pdf` {
		t.Errorf("attachment %q %q", att.FileName(), att.Header.Get("Content-Type"))
	}
	b, _ := io.ReadAll(base64.NewDecoder(base64.StdEncoding, att))
	if string(b) != "%PDF-1.4 data" {
		t.Errorf("attachment data = %q", b)
	}

	plain := &Message{From: Addr("a@b.test"), To: []Address{Addr("c@d.test")}, Subject: "Hi", Text: "Just text"}
	raw, _ = plain.Bytes()
	if !strings.Contains(string(raw), "Content-Type: text/plain; charset=utf-8") || !strings.Contains(string(raw), "Just text") {
		t.Errorf("plain message:\n%s", raw)
	}
	if _, err := (&Message{To: []Address{Addr("x@y.test")}}).Bytes(); err == nil {
		t.Error("a message without From must fail")
	}
	if _, err := (&Message{From: Addr("x@y.test")}).Bytes(); err == nil {
		t.Error("a message without recipients must fail")
	}
}

func TestTextFromHTML(t *testing.T) {
	html := `<html><head><style>p{color:red}</style></head><body>
<h1>Welcome, Ann &amp; Bob</h1><p>Thanks for joining.<br>Confirm your address:</p>
<p><a href="https://acme.test/verify?x=1">Verify email</a></p><ul><li>One</li><li>Two</li></ul>
<p><a href="https://acme.test">https://acme.test</a></p></body></html>`
	got := TextFromHTML(html)
	want := "Welcome, Ann & Bob\n\nThanks for joining.\nConfirm your address:\n\nVerify email (https://acme.test/verify?x=1)\n\n- One\n\n- Two\n\nhttps://acme.test"
	if got != want {
		t.Errorf("text =\n%q\nwant\n%q", got, want)
	}
}

// fakeSMTP is a minimal SMTP server that records one session.
type fakeSMTP struct {
	addr string
	mu   sync.Mutex
	from string
	rcpt []string
	data string
	auth string
}

func startSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeSMTP{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	say := func(s string) { conn.Write([]byte(s + "\r\n")) }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimSpace(line)
		f.mu.Lock()
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			say("250-fake")
			say("250 AUTH PLAIN")
		case strings.HasPrefix(cmd, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(cmd, "AUTH PLAIN "))
			f.auth = strings.ReplaceAll(string(raw), "\x00", "|")
			say("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			f.from = cmd
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			f.rcpt = append(f.rcpt, cmd)
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.data = b.String()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			f.mu.Unlock()
			return
		default:
			say("250 ok")
		}
		f.mu.Unlock()
	}
}

func TestSMTP(t *testing.T) {
	srv := startSMTP(t)
	host, port, _ := net.SplitHostPort(srv.addr)
	p := 0
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	s := &SMTP{Host: host, Port: p, Username: "user", Password: "pass", Encryption: "none"}
	if err := s.Send(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.from != "MAIL FROM:<hello@acme.test>" || len(srv.rcpt) != 3 || srv.auth != "|user|pass" {
		t.Errorf("from %q rcpt %v auth %q", srv.from, srv.rcpt, srv.auth)
	}
	if !strings.Contains(srv.data, "Subject: =?utf-8?q?Gr=C3=BC=C3=9Fe_from_Acme?=") {
		t.Errorf("data:\n%s", srv.data)
	}
	if err := (&SMTP{Host: "127.0.0.1", Port: 1, Timeout: time.Second}).Send(context.Background(), sample()); err == nil {
		t.Error("an unreachable server must fail")
	}
}

type captured struct {
	path, auth string
	header     http.Header
	body       []byte
}

func capture(t *testing.T, status int) (*httptest.Server, *captured) {
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.auth, c.header = r.URL.Path, r.Header.Get("Authorization"), r.Header.Clone()
		c.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		w.Write([]byte(`{"message":"nope"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestHTTPTransports(t *testing.T) {
	ctx := context.Background()

	srv, c := capture(t, 200)
	if err := (Postmark{Token: "pm-token", Endpoint: srv.URL}).Send(ctx, sample()); err != nil {
		t.Fatal(err)
	}
	var pm map[string]any
	json.Unmarshal(c.body, &pm)
	if c.path != "/email" || c.header.Get("X-Postmark-Server-Token") != "pm-token" || pm["Subject"] != "Grüße from Acme" ||
		pm["Bcc"] != "<secret@example.com>" || pm["MessageStream"] != "outbound" || pm["HtmlBody"] != "<p>Hello <b>Ann</b></p>" {
		t.Errorf("postmark: %s %v", c.path, pm)
	}

	srv, c = capture(t, 200)
	msg := sample()
	msg.Tags = []string{"welcome"}
	msg.Attach("a.txt", []byte("hi"))
	if err := (Resend{Key: "re_key", Endpoint: srv.URL}).Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	var re map[string]any
	json.Unmarshal(c.body, &re)
	atts, _ := re["attachments"].([]any)
	if c.path != "/emails" || c.auth != "Bearer re_key" || len(re["to"].([]any)) != 1 || len(atts) != 1 || re["reply_to"] == nil {
		t.Errorf("resend: %s %v", c.path, re)
	}

	srv, c = capture(t, 200)
	if err := (Mailgun{Key: "mg-key", Domain: "mg.acme.test", Endpoint: srv.URL}).Send(ctx, sample()); err != nil {
		t.Fatal(err)
	}
	if c.path != "/v3/mg.acme.test/messages.mime" || !strings.HasPrefix(c.auth, "Basic ") ||
		!strings.Contains(string(c.body), `name="message"; filename="message.eml"`) || strings.Count(string(c.body), `name="to"`) != 3 {
		t.Errorf("mailgun: %s %s", c.path, c.body)
	}

	srv, c = capture(t, 200)
	if err := (SES{Key: "AKID", Secret: "secret", Region: "eu-west-1", Endpoint: srv.URL}).Send(ctx, sample()); err != nil {
		t.Fatal(err)
	}
	var ses map[string]any
	json.Unmarshal(c.body, &ses)
	dest := ses["Destination"].(map[string]any)
	if c.path != "/v2/email/outbound-emails" || !strings.Contains(c.auth, "Credential=AKID/") || !strings.Contains(c.auth, "/eu-west-1/ses/aws4_request") ||
		len(dest["BccAddresses"].([]any)) != 1 || ses["Content"] == nil {
		t.Errorf("ses: %s %s %v", c.path, c.auth, ses)
	}

	srv, _ = capture(t, 422)
	if err := (Resend{Key: "k", Endpoint: srv.URL}).Send(ctx, sample()); err == nil || !strings.Contains(err.Error(), "422") {
		t.Errorf("an API error must surface: %v", err)
	}
}

type fakeRenderer struct{}

func (fakeRenderer) String(name string, data any) (string, error) {
	if name == "missing" {
		return "", errors.New("no such view")
	}
	return "<h1>" + name + " for " + data.(map[string]any)["name"].(string) + "</h1>", nil
}

func TestManager(t *testing.T) {
	ctx := context.Background()
	arr := &Array{}
	broken := TransportFunc(func(context.Context, *Message) error { return errors.New("down") })
	m := NewManager(Config{
		Default: "main",
		From:    Addr("noreply@acme.test", "Acme"),
		Mailers: map[string]MailerConfig{
			"main":    {Transport: "failover", Mailers: []string{"broken", "backup"}},
			"preview": {Transport: "preview", Path: t.TempDir()},
			"weird":   {Transport: "pigeon"},
		},
	}, WithRenderer(fakeRenderer{}), WithTransport("broken", broken), WithTransport("backup", arr),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	err := m.Send(ctx, &Message{To: []Address{Addr("ann@example.com")}, Subject: "Hi", View: "emails/welcome", Data: map[string]any{"name": "Ann"}})
	if err != nil {
		t.Fatal(err)
	}
	sent := arr.Sent()
	if len(sent) != 1 || sent[0].From.Email != "noreply@acme.test" || sent[0].HTML != "<h1>emails/welcome for Ann</h1>" || sent[0].Text != "emails/welcome for Ann" {
		t.Errorf("sent = %+v", sent)
	}
	if err := m.Send(ctx, &Message{Subject: "nobody"}); err == nil {
		t.Error("no recipients")
	}
	if err := m.Send(ctx, &Message{To: []Address{Addr("a@b.test")}, View: "missing", Data: map[string]any{"name": "x"}}); err == nil {
		t.Error("a missing view must fail")
	}
	for _, name := range []string{"weird", "nope"} {
		if _, err := m.Mailer(name); err == nil {
			t.Errorf("mailer %q should fail", name)
		}
	}
	if err := (Failover{broken, broken}).Send(ctx, sample()); err == nil {
		t.Error("failover with every mailer down")
	}
	if _, err := m.Mailer("log"); err != nil {
		t.Error("the log mailer needs no configuration")
	}
}

func TestQueueAndPreview(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	q := queue.NewManager(queue.Config{Default: "mem", Connections: map[string]queue.ConnectionConfig{"mem": {Driver: "memory"}}},
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	m := NewManager(Config{Default: "preview", From: Addr("noreply@acme.test"),
		Mailers: map[string]MailerConfig{"preview": {Transport: "preview", Path: dir}}},
		WithQueue(func() *queue.Manager { return q }))
	Use(m)
	t.Cleanup(func() { Use(nil) })

	msg := sample()
	msg.From = Address{}
	if err := Queue(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(files) != 0 {
		t.Fatal("queued mail was sent at once")
	}
	if err := q.Work(ctx, queue.WorkerOptions{StopWhenEmpty: true}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.eml"))
	if len(files) != 1 {
		t.Fatalf("%d previews", len(files))
	}
	eml, _ := os.ReadFile(files[0])
	if !strings.Contains(string(eml), "From: <noreply@acme.test>") {
		t.Errorf("eml:\n%s", eml)
	}

	r := thttp.NewRouter()
	PreviewRoutes(r, "/_cogwheel/mail", dir)
	r.Build()
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Body.String()
	}
	code, page := get("/_cogwheel/mail")
	id := strings.TrimSuffix(filepath.Base(files[0]), ".eml")
	if code != 200 || !strings.Contains(page, "Grüße from Acme") || !strings.Contains(page, `<iframe sandbox srcdoc="&lt;p&gt;Hello &lt;b&gt;Ann&lt;/b&gt;&lt;/p&gt;"></iframe>`) {
		t.Errorf("index = %d\n%s", code, page)
	}
	if code, body := get("/_cogwheel/mail/" + id + "/html"); code != 200 || body != "<p>Hello <b>Ann</b></p>" {
		t.Errorf("html = %d %s", code, body)
	}
	if code, body := get("/_cogwheel/mail/" + id + "?text=1"); code != 200 || !strings.Contains(body, "<pre>Hello Ann</pre>") {
		t.Errorf("text view = %d", code)
	}
	if code, _ := get("/_cogwheel/mail/" + id + "/eml"); code != 200 {
		t.Errorf("eml = %d", code)
	}
	if code, _ := get("/_cogwheel/mail/..%2f..%2fetc"); code != 404 {
		t.Errorf("bad id = %d", code)
	}
}
