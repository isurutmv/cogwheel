// Package websocket implements the WebSocket protocol (RFC 6455) on the
// standard library: the server handshake, a client for tests and tools, and
// connections that read and write messages.
//
//	r.Get("/ws", func(c *http.Context) error {
//		conn, err := websocket.Upgrade(c.Response(), c.Request(), nil)
//		if err != nil {
//			return err
//		}
//		defer conn.Close(websocket.CloseNormal, "")
//		for {
//			kind, msg, err := conn.ReadMessage()
//			if err != nil {
//				return nil
//			}
//			conn.WriteMessage(kind, msg) // echo
//		}
//	})
//
// Extensions (such as per-message compression) are not supported; clients
// fall back to plain frames.
package websocket

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // required by the WebSocket handshake
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MessageType is a data message's type.
type MessageType int

// Message types.
const (
	TextMessage   MessageType = 1
	BinaryMessage MessageType = 2
)

const (
	opContinuation = 0
	opText         = 1
	opBinary       = 2
	opClose        = 8
	opPing         = 9
	opPong         = 10
)

// Close codes.
const (
	CloseNormal          = 1000
	CloseGoingAway       = 1001
	CloseProtocolError   = 1002
	CloseUnsupportedData = 1003
	CloseNoStatus        = 1005
	CloseAbnormal        = 1006
	CloseInvalidPayload  = 1007
	ClosePolicyViolation = 1008
	CloseTooBig          = 1009
	CloseInternalError   = 1011
)

// CloseError is returned by ReadMessage when the peer closes the connection.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	return fmt.Sprintf("websocket: closed (%d) %s", e.Code, e.Reason)
}

// ErrClosed is returned when using a connection after Close.
var ErrClosed = errors.New("websocket: connection closed")

// IsClose reports whether err is the peer closing normally (1000 or 1001) or
// without a status.
func IsClose(err error) bool {
	var ce *CloseError
	if errors.As(err, &ce) {
		return ce.Code == CloseNormal || ce.Code == CloseGoingAway || ce.Code == CloseNoStatus
	}
	return errors.Is(err, io.EOF) || errors.Is(err, ErrClosed)
}

const acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + acceptGUID)) //nolint:gosec // required by RFC 6455
	return base64.StdEncoding.EncodeToString(sum[:])
}

// ---- the connection ------------------------------------------------------------------

// Conn is a WebSocket connection. One goroutine may read at a time; writes are
// safe from several goroutines.
type Conn struct {
	nc        net.Conn
	br        *bufio.Reader
	server    bool // server connections read masked frames and write unmasked ones
	readLimit int64
	proto     string

	wmu       sync.Mutex
	closeOnce sync.Once
	closed    bool
	sentClose bool
}

func newConn(nc net.Conn, br *bufio.Reader, server bool, limit int64, proto string) *Conn {
	if br == nil {
		br = bufio.NewReaderSize(nc, 4096)
	}
	if limit <= 0 {
		limit = 1 << 20
	}
	return &Conn{nc: nc, br: br, server: server, readLimit: limit, proto: proto}
}

// Subprotocol returns the negotiated subprotocol, if any.
func (c *Conn) Subprotocol() string { return c.proto }

// RemoteAddr returns the peer's address.
func (c *Conn) RemoteAddr() net.Addr { return c.nc.RemoteAddr() }

// SetReadLimit sets the largest message ReadMessage accepts (default 1 MiB);
// a larger one closes the connection with 1009.
func (c *Conn) SetReadLimit(n int64) { c.readLimit = n }

// SetReadDeadline sets when a blocked ReadMessage gives up.
func (c *Conn) SetReadDeadline(t time.Time) error { return c.nc.SetReadDeadline(t) }

// SetWriteDeadline sets when a blocked write gives up.
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.nc.SetWriteDeadline(t) }

func (c *Conn) writeFrame(op byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed || c.sentClose {
		return ErrClosed
	}
	header := make([]byte, 0, 14)
	header = append(header, 0x80|op) // FIN + opcode
	mask := byte(0)
	if !c.server {
		mask = 0x80
	}
	switch n := len(payload); {
	case n <= 125:
		header = append(header, mask|byte(n))
	case n <= 0xFFFF:
		header = binary.BigEndian.AppendUint16(append(header, mask|126), uint16(n)) //nolint:gosec // n <= 0xFFFF here
	default:
		header = append(header, mask|127)
		header = binary.BigEndian.AppendUint64(header, uint64(n))
	}
	if !c.server {
		var key [4]byte
		_, _ = rand.Read(key[:])
		header = append(header, key[:]...)
		masked := make([]byte, len(payload))
		for i := range payload {
			masked[i] = payload[i] ^ key[i%4]
		}
		payload = masked
	}
	if op == opClose {
		c.sentClose = true
	}
	if _, err := c.nc.Write(header); err != nil {
		return err
	}
	_, err := c.nc.Write(payload)
	return err
}

// WriteMessage sends a text or binary message.
func (c *Conn) WriteMessage(t MessageType, data []byte) error {
	if t != TextMessage && t != BinaryMessage {
		return fmt.Errorf("websocket: invalid message type %d", t)
	}
	return c.writeFrame(byte(t), data)
}

// WriteText sends a text message.
func (c *Conn) WriteText(s string) error { return c.writeFrame(opText, []byte(s)) }

// WriteJSON sends v as a JSON text message.
func (c *Conn) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.writeFrame(opText, b)
}

// Ping sends a ping; the peer answers with a pong, which ReadMessage absorbs.
func (c *Conn) Ping(data []byte) error {
	if len(data) > 125 {
		return errors.New("websocket: ping payload over 125 bytes")
	}
	return c.writeFrame(opPing, data)
}

// Close sends a close frame and closes the connection.
func (c *Conn) Close(code int, reason string) error {
	var err error
	c.closeOnce.Do(func() {
		payload := make([]byte, 2, 2+len(reason))
		binary.BigEndian.PutUint16(payload, uint16(code)) //nolint:gosec // close codes fit
		payload = append(payload, reason...)
		if len(payload) > 125 {
			payload = payload[:125]
		}
		_ = c.nc.SetWriteDeadline(time.Now().Add(time.Second))
		_ = c.writeFrame(opClose, payload)
		c.wmu.Lock()
		c.closed = true
		c.wmu.Unlock()
		err = c.nc.Close()
	})
	return err
}

type frame struct {
	fin     bool
	op      byte
	payload []byte
}

func (c *Conn) readFrame(remaining int64) (frame, error) {
	var h [2]byte
	if _, err := io.ReadFull(c.br, h[:]); err != nil {
		return frame{}, err
	}
	f := frame{fin: h[0]&0x80 != 0, op: h[0] & 0x0F}
	if h[0]&0x70 != 0 {
		return f, c.fail(CloseProtocolError, "reserved bits set")
	}
	masked := h[1]&0x80 != 0
	if masked != c.server {
		return f, c.fail(CloseProtocolError, "wrong masking")
	}
	n := int64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return f, err
		}
		n = int64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return f, err
		}
		u := binary.BigEndian.Uint64(b[:])
		if u > 1<<62 {
			return f, c.fail(CloseProtocolError, "bad length")
		}
		n = int64(u)
	}
	control := f.op >= 8
	switch {
	case control && (n > 125 || !f.fin):
		return f, c.fail(CloseProtocolError, "bad control frame")
	case f.op > 2 && !control || f.op > 10:
		return f, c.fail(CloseProtocolError, "unknown opcode")
	case !control && n > remaining:
		return f, c.fail(CloseTooBig, "message too big")
	}
	var key [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, key[:]); err != nil {
			return f, err
		}
	}
	f.payload = make([]byte, n)
	if _, err := io.ReadFull(c.br, f.payload); err != nil {
		return f, err
	}
	if masked {
		for i := range f.payload {
			f.payload[i] ^= key[i%4]
		}
	}
	return f, nil
}

// fail closes the connection with a protocol error.
func (c *Conn) fail(code int, reason string) error {
	_ = c.Close(code, reason)
	return &CloseError{Code: code, Reason: reason}
}

func validCloseCode(code int) bool {
	switch {
	case code >= 1000 && code <= 1003, code >= 1007 && code <= 1014:
		return true
	case code >= 3000 && code <= 4999:
		return true
	}
	return false
}

// ReadMessage returns the next text or binary message. It answers pings,
// skips pongs, and returns a *CloseError when the peer closes.
func (c *Conn) ReadMessage() (MessageType, []byte, error) {
	var (
		kind MessageType
		buf  []byte
	)
	for {
		f, err := c.readFrame(c.readLimit - int64(len(buf)))
		if err != nil {
			return 0, nil, err
		}
		switch f.op {
		case opPing:
			if err := c.writeFrame(opPong, f.payload); err != nil && !errors.Is(err, ErrClosed) {
				return 0, nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			code, reason := CloseNoStatus, ""
			switch {
			case len(f.payload) == 1:
				return 0, nil, c.fail(CloseProtocolError, "bad close frame")
			case len(f.payload) >= 2:
				code = int(binary.BigEndian.Uint16(f.payload))
				reason = string(f.payload[2:])
				if !validCloseCode(code) || !utf8.ValidString(reason) {
					return 0, nil, c.fail(CloseProtocolError, "bad close frame")
				}
			}
			echo := code
			if echo == CloseNoStatus {
				echo = CloseNormal
			}
			_ = c.Close(echo, "")
			return 0, nil, &CloseError{Code: code, Reason: reason}
		case opContinuation:
			if buf == nil && kind == 0 {
				return 0, nil, c.fail(CloseProtocolError, "unexpected continuation")
			}
		default: // text or binary
			if kind != 0 {
				return 0, nil, c.fail(CloseProtocolError, "expected continuation")
			}
			kind = MessageType(f.op)
		}
		buf = append(buf, f.payload...)
		if buf == nil {
			buf = []byte{}
		}
		if f.fin {
			if kind == TextMessage && !utf8.Valid(buf) {
				return 0, nil, c.fail(CloseInvalidPayload, "invalid UTF-8")
			}
			return kind, buf, nil
		}
	}
}

// ReadJSON reads a message and decodes it into v.
func (c *Conn) ReadJSON(v any) error {
	_, b, err := c.ReadMessage()
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// ---- server handshake --------------------------------------------------------------------

// UpgradeOptions configures Upgrade.
type UpgradeOptions struct {
	// Origins lists the hosts browsers may connect from ("app.example.com",
	// "*.example.com", or "*" for any). By default only the request's own host
	// is accepted, which stops other sites from opening sockets with your
	// users' cookies. Requests without an Origin (non-browser clients) pass.
	Origins []string
	// Subprotocols lists supported subprotocols in preference order.
	Subprotocols []string
	// ReadLimit is the largest message accepted (default 1 MiB).
	ReadLimit int64
}

// HandshakeError is an invalid upgrade request; it renders as its status.
type HandshakeError struct {
	Status  int
	Message string
}

func (e *HandshakeError) Error() string { return "websocket: " + e.Message }

// StatusCode lets the framework's error handler use the status.
func (e *HandshakeError) StatusCode() int { return e.Status }

func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

func originAllowed(r *http.Request, allowed []string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if len(allowed) == 0 {
		return strings.EqualFold(u.Host, r.Host)
	}
	for _, a := range allowed {
		switch {
		case a == "*", strings.EqualFold(a, u.Host), strings.EqualFold(a, u.Hostname()):
			return true
		case strings.HasPrefix(a, "*.") && strings.HasSuffix(strings.ToLower(u.Hostname()), strings.ToLower(a[1:])):
			return true
		}
	}
	return false
}

// IsUpgrade reports whether r asks for a WebSocket upgrade.
func IsUpgrade(r *http.Request) bool {
	return headerHasToken(r.Header, "Connection", "upgrade") && headerHasToken(r.Header, "Upgrade", "websocket")
}

// Upgrade completes the handshake and returns the connection. On a bad
// request it answers with an error status and returns a *HandshakeError.
func Upgrade(w http.ResponseWriter, r *http.Request, opts *UpgradeOptions) (*Conn, error) {
	if opts == nil {
		opts = &UpgradeOptions{}
	}
	fail := func(status int, msg string) (*Conn, error) {
		return nil, &HandshakeError{Status: status, Message: msg}
	}
	if r.Method != http.MethodGet {
		return fail(http.StatusMethodNotAllowed, "the handshake must be a GET")
	}
	if !IsUpgrade(r) {
		return fail(http.StatusBadRequest, "not a WebSocket upgrade request")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		return fail(http.StatusUpgradeRequired, "unsupported WebSocket version")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if decoded, err := base64.StdEncoding.DecodeString(key); err != nil || len(decoded) != 16 {
		return fail(http.StatusBadRequest, "bad Sec-WebSocket-Key")
	}
	if !originAllowed(r, opts.Origins) {
		return fail(http.StatusForbidden, "origin not allowed")
	}
	proto := ""
	if len(opts.Subprotocols) > 0 {
	outer:
		for _, want := range opts.Subprotocols {
			for _, v := range r.Header.Values("Sec-WebSocket-Protocol") {
				for _, p := range strings.Split(v, ",") {
					if strings.TrimSpace(p) == want {
						proto = want
						break outer
					}
				}
			}
		}
	}
	nc, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return fail(http.StatusInternalServerError, "the connection can't be taken over (HTTP/2?)")
	}
	_ = nc.SetDeadline(time.Time{})
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + acceptKey(key) + "\r\n"
	if proto != "" {
		resp += "Sec-WebSocket-Protocol: " + proto + "\r\n"
	}
	resp += "\r\n"
	if _, err := nc.Write([]byte(resp)); err != nil {
		nc.Close()
		return nil, err
	}
	var br *bufio.Reader
	if brw != nil && brw.Reader.Buffered() > 0 {
		br = brw.Reader
	}
	return newConn(nc, br, true, opts.ReadLimit, proto), nil
}

// ---- client --------------------------------------------------------------------------------

// Dial connects to a ws:// or wss:// URL (wss uses the default TLS settings).
// headers are sent with the handshake (Origin, Cookie, Authorization...).
func Dial(ctx context.Context, rawURL string, headers http.Header) (*Conn, *http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	var nc net.Conn
	host := u.Host
	switch u.Scheme {
	case "ws":
		if u.Port() == "" {
			host += ":80"
		}
		nc, err = (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", host)
	case "wss":
		if u.Port() == "" {
			host += ":443"
		}
		nc, err = tlsDial(ctx, host, u.Hostname())
	default:
		return nil, nil, fmt.Errorf("websocket: URL scheme must be ws or wss, got %q", u.Scheme)
	}
	if err != nil {
		return nil, nil, err
	}
	var keyBytes [16]byte
	_, _ = rand.Read(keyBytes[:])
	key := base64.StdEncoding.EncodeToString(keyBytes[:])
	req := &http.Request{Method: http.MethodGet, URL: u, Host: u.Host, Header: http.Header{}, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}
	for k, v := range headers {
		req.Header[k] = v
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	_ = nc.SetDeadline(time.Now().Add(10 * time.Second))
	if err := req.Write(nc); err != nil {
		nc.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		nc.Close()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Accept") != acceptKey(key) {
		nc.Close()
		return nil, resp, fmt.Errorf("websocket: handshake failed with status %d", resp.StatusCode)
	}
	_ = nc.SetDeadline(time.Time{})
	return newConn(nc, br, false, 0, resp.Header.Get("Sec-WebSocket-Protocol")), resp, nil
}

func tlsDial(ctx context.Context, addr, serverName string) (net.Conn, error) {
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config: &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}}
	return d.DialContext(ctx, "tcp", addr)
}
