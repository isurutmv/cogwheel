package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/smtp"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/internal/sigv4"
)

// Transport delivers messages.
type Transport interface {
	Send(ctx context.Context, msg *Message) error
}

// TransportFunc adapts a function to Transport.
type TransportFunc func(ctx context.Context, msg *Message) error

// Send implements Transport.
func (f TransportFunc) Send(ctx context.Context, msg *Message) error { return f(ctx, msg) }

var httpClient = &http.Client{Timeout: 30 * time.Second}

// ---- SMTP ---------------------------------------------------------------------------

// SMTP sends through an SMTP server.
type SMTP struct {
	Host     string
	Port     int // default 587 (465 with implicit TLS)
	Username string
	Password string
	// Encryption is "starttls" (default: upgrade when the server offers it),
	// "tls" (implicit TLS, usually port 465) or "none".
	Encryption string
	LocalName  string // the HELO name (default "localhost")
	Timeout    time.Duration
}

// Send implements Transport.
func (s *SMTP) Send(ctx context.Context, msg *Message) error {
	raw, err := msg.Bytes()
	if err != nil {
		return err
	}
	port := s.Port
	if port == 0 {
		port = 587
		if s.Encryption == "tls" {
			port = 465
		}
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	addr := net.JoinHostPort(s.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: timeout}
	var conn net.Conn
	if s.Encryption == "tls" {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("mail: connecting to %s: %w", addr, err)
	}
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("mail: %w", err)
	}
	defer c.Close()
	local := s.LocalName
	if local == "" {
		local = "localhost"
	}
	if err := c.Hello(local); err != nil {
		return fmt.Errorf("mail: HELO: %w", err)
	}
	if s.Encryption != "tls" && s.Encryption != "none" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("mail: STARTTLS: %w", err)
			}
		} else if s.Encryption == "starttls" {
			return errors.New("mail: the server doesn't offer STARTTLS")
		}
	}
	if s.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return fmt.Errorf("mail: authentication failed: %w", err)
		}
	}
	if err := c.Mail(msg.From.Email); err != nil {
		return fmt.Errorf("mail: MAIL FROM: %w", err)
	}
	for _, r := range msg.Recipients() {
		if err := c.Rcpt(r.Email); err != nil {
			return fmt.Errorf("mail: RCPT TO %s: %w", r.Email, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("mail: writing the message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	return c.Quit()
}

// ---- log, array, preview ---------------------------------------------------------------

// Log writes messages to a logger instead of sending them.
type Log struct{ Logger *slog.Logger }

// Send implements Transport.
func (l Log) Send(ctx context.Context, msg *Message) error {
	logger := l.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.InfoContext(ctx, "mail: message (not sent; MAIL_MAILER=log)",
		"to", joinAddrs(msg.Recipients()), "subject", msg.Subject, "text", msg.Text)
	return nil
}

// Array keeps messages in memory: for tests.
type Array struct {
	mu   sync.Mutex
	sent []Message
}

// Send implements Transport.
func (a *Array) Send(_ context.Context, msg *Message) error {
	a.mu.Lock()
	a.sent = append(a.sent, *msg)
	a.mu.Unlock()
	return nil
}

// Sent returns the messages sent so far.
func (a *Array) Sent() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Message(nil), a.sent...)
}

// Reset forgets the sent messages.
func (a *Array) Reset() { a.mu.Lock(); a.sent = nil; a.mu.Unlock() }

// Preview writes each message to a directory (as .json and .eml) for the local
// mail preview at /_cogwheel/mail.
type Preview struct{ Dir string }

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Send implements Transport.
func (p Preview) Send(_ context.Context, msg *Message) error {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil { //nolint:gosec // the app's own storage directory
		return err
	}
	raw, err := msg.Bytes()
	if err != nil {
		return err
	}
	slug := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(msg.Subject), "-"), "-")
	if len(slug) > 40 {
		slug = slug[:40]
	}
	id := strconv.FormatInt(time.Now().UnixNano(), 10) + "-" + slug
	data, err := json.MarshalIndent(msg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(p.Dir, id+".json"), data, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.Dir, id+".eml"), raw, 0o600)
}

// ---- failover ---------------------------------------------------------------------------

// Failover tries transports in order until one succeeds.
type Failover []Transport

// Send implements Transport.
func (f Failover) Send(ctx context.Context, msg *Message) error {
	var errs []error
	for _, t := range f {
		err := t.Send(ctx, msg)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return fmt.Errorf("mail: every mailer failed: %w", errors.Join(errs...))
}

// ---- HTTP APIs ------------------------------------------------------------------------------

func postJSON(ctx context.Context, url string, body any, headers map[string]string) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return do(req)
}

func do(req *http.Request) error {
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("mail: %s answered %d: %s", req.URL.Host, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func emails(list []Address) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return out
}

// Postmark sends through Postmark's API.
type Postmark struct {
	Token         string
	MessageStream string // default "outbound"
	Endpoint      string // default https://api.postmarkapp.com
}

// Send implements Transport.
func (p Postmark) Send(ctx context.Context, msg *Message) error {
	type att struct {
		Name, Content, ContentType string
		ContentID                  string `json:",omitempty"`
	}
	type header struct{ Name, Value string }
	body := map[string]any{
		"From": msg.From.String(), "To": strings.Join(emails(msg.To), ","), "Subject": msg.Subject,
		"HtmlBody": msg.HTML, "TextBody": msg.Text,
	}
	if len(msg.Cc) > 0 {
		body["Cc"] = strings.Join(emails(msg.Cc), ",")
	}
	if len(msg.Bcc) > 0 {
		body["Bcc"] = strings.Join(emails(msg.Bcc), ",")
	}
	if len(msg.ReplyTo) > 0 {
		body["ReplyTo"] = strings.Join(emails(msg.ReplyTo), ",")
	}
	if len(msg.Tags) > 0 {
		body["Tag"] = msg.Tags[0]
	}
	if len(msg.Metadata) > 0 {
		body["Metadata"] = msg.Metadata
	}
	stream := p.MessageStream
	if stream == "" {
		stream = "outbound"
	}
	body["MessageStream"] = stream
	var headers []header
	for k, v := range msg.Headers {
		headers = append(headers, header{k, v})
	}
	if len(headers) > 0 {
		body["Headers"] = headers
	}
	var atts []att
	for _, a := range msg.Attachments {
		cid := ""
		if a.Inline {
			cid = "cid:" + a.ContentID
		}
		atts = append(atts, att{Name: a.Filename, Content: base64.StdEncoding.EncodeToString(a.Data), ContentType: a.contentType(), ContentID: cid})
	}
	if len(atts) > 0 {
		body["Attachments"] = atts
	}
	endpoint := p.Endpoint
	if endpoint == "" {
		endpoint = "https://api.postmarkapp.com"
	}
	return postJSON(ctx, endpoint+"/email", body, map[string]string{"X-Postmark-Server-Token": p.Token})
}

// Resend sends through Resend's API.
type Resend struct {
	Key      string
	Endpoint string // default https://api.resend.com
}

// Send implements Transport.
func (r Resend) Send(ctx context.Context, msg *Message) error {
	type att struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	type tag struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	body := map[string]any{"from": msg.From.String(), "to": emails(msg.To), "subject": msg.Subject}
	if msg.HTML != "" {
		body["html"] = msg.HTML
	}
	if msg.Text != "" {
		body["text"] = msg.Text
	}
	if len(msg.Cc) > 0 {
		body["cc"] = emails(msg.Cc)
	}
	if len(msg.Bcc) > 0 {
		body["bcc"] = emails(msg.Bcc)
	}
	if len(msg.ReplyTo) > 0 {
		body["reply_to"] = emails(msg.ReplyTo)
	}
	if len(msg.Headers) > 0 {
		body["headers"] = msg.Headers
	}
	var tags []tag
	for _, t := range msg.Tags {
		tags = append(tags, tag{Name: "tag", Value: t})
	}
	for k, v := range msg.Metadata {
		tags = append(tags, tag{Name: k, Value: v})
	}
	if len(tags) > 0 {
		body["tags"] = tags
	}
	var atts []att
	for _, a := range msg.Attachments {
		atts = append(atts, att{a.Filename, base64.StdEncoding.EncodeToString(a.Data)})
	}
	if len(atts) > 0 {
		body["attachments"] = atts
	}
	endpoint := r.Endpoint
	if endpoint == "" {
		endpoint = "https://api.resend.com"
	}
	return postJSON(ctx, endpoint+"/emails", body, map[string]string{"Authorization": "Bearer " + r.Key})
}

// Mailgun sends through Mailgun's API, posting the MIME message.
type Mailgun struct {
	Key      string
	Domain   string
	Endpoint string // default https://api.mailgun.net (https://api.eu.mailgun.net in the EU)
}

// Send implements Transport.
func (m Mailgun) Send(ctx context.Context, msg *Message) error {
	raw, err := msg.Bytes()
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, r := range msg.Recipients() {
		_ = w.WriteField("to", r.Email)
	}
	for _, t := range msg.Tags {
		_ = w.WriteField("o:tag", t)
	}
	for k, v := range msg.Metadata {
		_ = w.WriteField("v:"+k, v)
	}
	part, err := w.CreateFormFile("message", "message.eml")
	if err != nil {
		return err
	}
	_, _ = part.Write(raw)
	w.Close()
	endpoint := m.Endpoint
	if endpoint == "" {
		endpoint = "https://api.mailgun.net"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v3/"+m.Domain+"/messages.mime", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.SetBasicAuth("api", m.Key)
	return do(req)
}

// SES sends through Amazon SES (API v2), signed with AWS Signature V4.
type SES struct {
	Key, Secret, SessionToken string
	Region                    string // default us-east-1
	ConfigurationSet          string
	Endpoint                  string // default https://email.<region>.amazonaws.com
}

// Send implements Transport.
func (s SES) Send(ctx context.Context, msg *Message) error {
	raw, err := msg.Bytes()
	if err != nil {
		return err
	}
	region := s.Region
	if region == "" {
		region = "us-east-1"
	}
	body := map[string]any{
		"FromEmailAddress": msg.From.String(),
		"Destination": map[string][]string{
			"ToAddresses": emails(msg.To), "CcAddresses": emails(msg.Cc), "BccAddresses": emails(msg.Bcc),
		},
		"Content": map[string]any{"Raw": map[string]string{"Data": base64.StdEncoding.EncodeToString(raw)}},
	}
	if s.ConfigurationSet != "" {
		body["ConfigurationSetName"] = s.ConfigurationSet
	}
	var tags []map[string]string
	for k, v := range msg.Metadata {
		tags = append(tags, map[string]string{"Name": k, "Value": v})
	}
	if len(tags) > 0 {
		body["EmailTags"] = tags
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	endpoint := s.Endpoint
	if endpoint == "" {
		endpoint = "https://email." + region + ".amazonaws.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v2/email/outbound-emails", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	sigv4.Sign(req, sigv4.Credentials{AccessKey: s.Key, SecretKey: s.Secret, SessionToken: s.SessionToken},
		region, "ses", sigv4.HashHex(b), time.Now())
	return do(req)
}
