package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

// Address is a mailbox: an email address with an optional display name.
type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// Addr builds an Address.
func Addr(email string, name ...string) Address {
	a := Address{Email: email}
	if len(name) > 0 {
		a.Name = name[0]
	}
	return a
}

// ParseAddress parses "Ann Lee <ann@example.com>" or "ann@example.com".
func ParseAddress(s string) (Address, error) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return Address{}, fmt.Errorf("mail: %q is not an email address: %w", s, err)
	}
	return Address{Name: a.Name, Email: a.Address}, nil
}

// String formats the address for a header, encoding non-ASCII names.
func (a Address) String() string {
	return (&mail.Address{Name: a.Name, Address: a.Email}).String()
}

// Attachment is a file sent with a message. Inline attachments with a
// ContentID can be shown in the HTML body as <img src="cid:ID">.
type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type,omitempty"`
	Data        []byte `json:"data"`
	Inline      bool   `json:"inline,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
}

// Message is an email. Build it as a struct:
//
//	msg := &mail.Message{
//		To:      []mail.Address{mail.Addr(user.Email, user.Name)},
//		Subject: "Welcome!",
//		View:    "emails/welcome",
//		Data:    map[string]any{"user": user},
//	}
//
// From defaults to the configured address. View renders a template into HTML,
// and a plain-text version is made from the HTML when Text is empty.
type Message struct {
	From        Address           `json:"from"`
	To          []Address         `json:"to,omitempty"`
	Cc          []Address         `json:"cc,omitempty"`
	Bcc         []Address         `json:"bcc,omitempty"`
	ReplyTo     []Address         `json:"reply_to,omitempty"`
	Subject     string            `json:"subject"`
	Text        string            `json:"text,omitempty"`
	HTML        string            `json:"html,omitempty"`
	View        string            `json:"view,omitempty"`
	Data        any               `json:"-"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	// Tags and Metadata go to providers that support them (Postmark, Resend,
	// Mailgun, SES) for filtering and webhooks.
	Tags     []string          `json:"tags,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
	// Mailer picks a configured mailer instead of the default.
	Mailer string `json:"mailer,omitempty"`
}

// Attach adds a file.
func (m *Message) Attach(filename string, data []byte, contentType ...string) *Message {
	a := Attachment{Filename: filename, Data: data}
	if len(contentType) > 0 {
		a.ContentType = contentType[0]
	}
	m.Attachments = append(m.Attachments, a)
	return m
}

// Recipients returns every recipient: To, Cc and Bcc.
func (m *Message) Recipients() []Address {
	out := append(append(append([]Address(nil), m.To...), m.Cc...), m.Bcc...)
	return out
}

func (a Attachment) contentType() string {
	if a.ContentType != "" {
		return a.ContentType
	}
	if t := mime.TypeByExtension(extension(a.Filename)); t != "" {
		return t
	}
	return "application/octet-stream"
}

func extension(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i:]
	}
	return ""
}

func joinAddrs(list []Address) string {
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = a.String()
	}
	return strings.Join(parts, ", ")
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Bytes encodes the message as MIME (RFC 5322), as sent over SMTP. Bcc
// recipients are left out of the headers.
func (m *Message) Bytes() ([]byte, error) {
	if m.From.Email == "" {
		return nil, fmt.Errorf("mail: the message has no From address")
	}
	if len(m.Recipients()) == 0 {
		return nil, fmt.Errorf("mail: the message has no recipients")
	}
	var buf bytes.Buffer
	h := textproto.MIMEHeader{}
	h.Set("From", m.From.String())
	if len(m.To) > 0 {
		h.Set("To", joinAddrs(m.To))
	}
	if len(m.Cc) > 0 {
		h.Set("Cc", joinAddrs(m.Cc))
	}
	if len(m.ReplyTo) > 0 {
		h.Set("Reply-To", joinAddrs(m.ReplyTo))
	}
	h.Set("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	h.Set("Date", clock.Now().Format(time.RFC1123Z))
	domain := "localhost"
	if i := strings.LastIndexByte(m.From.Email, '@'); i >= 0 {
		domain = m.From.Email[i+1:]
	}
	h.Set("Message-ID", "<"+randomHex(16)+"@"+domain+">")
	h.Set("MIME-Version", "1.0")
	for k, v := range m.Headers {
		h.Set(k, mime.QEncoding.Encode("utf-8", v))
	}

	var inline, files []Attachment
	for _, a := range m.Attachments {
		if a.Inline && a.ContentID != "" {
			inline = append(inline, a)
		} else {
			files = append(files, a)
		}
	}

	// Build the body part by part, innermost first.
	body, bodyHeader, err := m.alternative(inline)
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		var mixed bytes.Buffer
		w := multipart.NewWriter(&mixed)
		part, err := w.CreatePart(bodyHeader)
		if err != nil {
			return nil, err
		}
		_, _ = part.Write(body)
		for _, a := range files {
			if err := writeAttachment(w, a, "attachment"); err != nil {
				return nil, err
			}
		}
		w.Close()
		body = mixed.Bytes()
		bodyHeader = textproto.MIMEHeader{"Content-Type": {"multipart/mixed; boundary=" + w.Boundary()}}
	}
	for k, v := range bodyHeader {
		h[k] = v
	}
	writeHeader(&buf, h)
	buf.Write(body)
	return buf.Bytes(), nil
}

// alternative builds the body: plain text, or text and HTML alternatives, with
// inline images related to the HTML. It returns the part's headers.
func (m *Message) alternative(inline []Attachment) ([]byte, textproto.MIMEHeader, error) {
	textHeader := textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}}
	if m.HTML == "" {
		return qp(m.Text), textHeader, nil
	}
	htmlBody := qp(m.HTML)
	htmlHeader := textproto.MIMEHeader{"Content-Type": {"text/html; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}}
	if len(inline) > 0 {
		var rel bytes.Buffer
		w := multipart.NewWriter(&rel)
		part, err := w.CreatePart(htmlHeader)
		if err != nil {
			return nil, nil, err
		}
		_, _ = part.Write(htmlBody)
		for _, a := range inline {
			if err := writeAttachment(w, a, "inline"); err != nil {
				return nil, nil, err
			}
		}
		w.Close()
		htmlBody = rel.Bytes()
		htmlHeader = textproto.MIMEHeader{"Content-Type": {"multipart/related; boundary=" + w.Boundary()}}
	}
	var alt bytes.Buffer
	w := multipart.NewWriter(&alt)
	part, err := w.CreatePart(textHeader)
	if err != nil {
		return nil, nil, err
	}
	_, _ = part.Write(qp(m.Text))
	if part, err = w.CreatePart(htmlHeader); err != nil {
		return nil, nil, err
	}
	_, _ = part.Write(htmlBody)
	w.Close()
	return alt.Bytes(), textproto.MIMEHeader{"Content-Type": {"multipart/alternative; boundary=" + w.Boundary()}}, nil
}

func qp(s string) []byte {
	var b bytes.Buffer
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")))
	w.Close()
	return b.Bytes()
}

func writeAttachment(w *multipart.Writer, a Attachment, disposition string) error {
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", mime.FormatMediaType(a.contentType(), map[string]string{"name": a.Filename}))
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": a.Filename}))
	h.Set("Content-Transfer-Encoding", "base64")
	if a.ContentID != "" {
		h.Set("Content-ID", "<"+a.ContentID+">")
	}
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	enc := base64.StdEncoding.EncodeToString(a.Data)
	for len(enc) > 76 {
		_, _ = part.Write([]byte(enc[:76] + "\r\n"))
		enc = enc[76:]
	}
	_, err = part.Write([]byte(enc + "\r\n"))
	return err
}

func writeHeader(buf *bytes.Buffer, h textproto.MIMEHeader) {
	// A stable order keeps messages readable and tests simple.
	order := []string{"From", "To", "Cc", "Reply-To", "Subject", "Date", "Message-Id", "Mime-Version"}
	seen := map[string]bool{}
	for _, k := range order {
		if v := h.Get(k); v != "" {
			fmt.Fprintf(buf, "%s: %s\r\n", headerName(k), v)
			seen[textproto.CanonicalMIMEHeaderKey(k)] = true
		}
	}
	keys := make([]string, 0, len(h))
	for k := range h {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(buf, "%s: %s\r\n", headerName(k), h.Get(k))
	}
	buf.WriteString("\r\n")
}

func headerName(k string) string {
	switch textproto.CanonicalMIMEHeaderKey(k) {
	case "Message-Id":
		return "Message-ID"
	case "Mime-Version":
		return "MIME-Version"
	}
	return textproto.CanonicalMIMEHeaderKey(k)
}

// ---- HTML to text ----------------------------------------------------------------------

var (
	reDrop    = regexp.MustCompile(`(?is)<(style|script|head)[^>]*>.*?</(style|script|head)>`)
	reLink    = regexp.MustCompile(`(?is)<a\s[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>`)
	reBreak   = regexp.MustCompile(`(?i)<br\s*/?>`)
	reBlock   = regexp.MustCompile(`(?i)</(p|div|h[1-6]|li|tr|table|ul|ol|blockquote)>`)
	reItem    = regexp.MustCompile(`(?i)<li[^>]*>`)
	reTag     = regexp.MustCompile(`<[^>]+>`)
	reSpaces  = regexp.MustCompile(`[ \t]+`)
	reNewline = regexp.MustCompile(`\n\s*\n\s*\n+`)
)

// TextFromHTML turns an HTML email into readable plain text, keeping link
// targets, for the text version of a message.
func TextFromHTML(s string) string {
	s = reDrop.ReplaceAllString(s, "")
	s = reLink.ReplaceAllStringFunc(s, func(m string) string {
		parts := reLink.FindStringSubmatch(m)
		text := strings.TrimSpace(reTag.ReplaceAllString(parts[2], ""))
		if text == "" || text == parts[1] {
			return parts[1]
		}
		return text + " (" + parts[1] + ")"
	})
	s = reBreak.ReplaceAllString(s, "\n")
	s = reItem.ReplaceAllString(s, "- ")
	s = reBlock.ReplaceAllString(s, "\n\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reSpaces.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	return strings.TrimSpace(reNewline.ReplaceAllString(s, "\n\n"))
}
