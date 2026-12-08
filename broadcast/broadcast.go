// Package broadcast pushes server-side events to browsers in real time over
// WebSockets (or Server-Sent Events). It speaks the Pusher protocol, as Laravel
// Reverb does, with public, private and presence channels, and serves a small
// JavaScript client.
//
//	broadcast.Private("orders.{id}", func(ctx context.Context, u auth.Authenticatable, p broadcast.Params) bool {
//		return ownsOrder(ctx, u, p["id"])
//	})
//
//	broadcast.Publish(ctx, []string{"private-orders.7"}, "OrderShipped", order)
//
// In the browser:
//
//	const echo = new CogwheelEcho({ key: "app-key" })
//	echo.private("orders.7").listen("OrderShipped", (order) => { ... })
package broadcast

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/auth"
)

// Config configures a Server.
type Config struct {
	// AppID, Key and Secret identify the app to clients (Key) and sign channel
	// authorizations and REST requests (Secret).
	AppID  string
	Key    string
	Secret string
	// Origins lists the hosts browsers may connect from (default: the
	// request's own host). See websocket.UpgradeOptions.
	Origins []string
	// ActivityTimeout is how long a quiet connection waits before pinging
	// (default 30s); a client that doesn't answer in time is dropped.
	ActivityTimeout time.Duration
	// ClientEvents lets clients send "client-*" events to the other members of
	// private and presence channels (whispers).
	ClientEvents bool
	// MaxMessageSize limits incoming messages (default 10 KiB).
	MaxMessageSize int64
	// Logger defaults to slog.Default() at the time of logging.
	Logger *slog.Logger
}

// Params are the named segments of a channel pattern: "orders.{id}" matched
// by "orders.7" gives {"id": "7"}.
type Params map[string]string

type rule struct {
	pattern  string
	re       *regexp.Regexp
	names    []string
	presence bool
	private  func(ctx context.Context, u auth.Authenticatable, p Params) bool
	member   func(ctx context.Context, u auth.Authenticatable, p Params) (any, bool)
}

func compile(pattern string) (*regexp.Regexp, []string) {
	var names []string
	var b strings.Builder
	b.WriteString("^")
	for {
		i := strings.IndexByte(pattern, '{')
		j := strings.IndexByte(pattern, '}')
		if i < 0 || j < i {
			b.WriteString(regexp.QuoteMeta(pattern))
			break
		}
		b.WriteString(regexp.QuoteMeta(pattern[:i]))
		names = append(names, pattern[i+1:j])
		b.WriteString(`([^.]+)`)
		pattern = pattern[j+1:]
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String()), names
}

func (r rule) match(name string) (Params, bool) {
	m := r.re.FindStringSubmatch(name)
	if m == nil {
		return nil, false
	}
	p := Params{}
	for i, n := range r.names {
		p[n] = m[i+1]
	}
	return p, true
}

// Member is someone in a presence channel.
type Member struct {
	UserID   string `json:"user_id"`
	UserInfo any    `json:"user_info,omitempty"`
}

// Server is a broadcasting hub: it holds connections and channel rules, and
// delivers published events. It is safe for concurrent use.
type Server struct {
	cfg   Config
	mu    sync.RWMutex
	rules []rule
	subs  map[string]map[*client]struct{} // channel -> subscribers
	conns map[*client]struct{}
	sse   map[*sseClient]struct{}

	presence PresenceStore
	bus      Bus
	nextID   uint64
	idMu     sync.Mutex
}

// New returns a server; it delivers locally until UseBus.
func New(cfg Config) *Server {
	if cfg.ActivityTimeout <= 0 {
		cfg.ActivityTimeout = 30 * time.Second
	}
	if cfg.MaxMessageSize <= 0 {
		cfg.MaxMessageSize = 10 << 10
	}
	s := &Server{cfg: cfg, subs: map[string]map[*client]struct{}{}, conns: map[*client]struct{}{},
		sse: map[*sseClient]struct{}{}, presence: NewMemoryPresence()}
	s.bus = localBus{s}
	return s
}

func (s *Server) log() *slog.Logger {
	if s.cfg.Logger != nil {
		return s.cfg.Logger
	}
	return slog.Default()
}

// Key returns the app key clients connect with.
func (s *Server) Key() string { return s.cfg.Key }

// Private authorizes private channels matching pattern ("orders.{id}"
// authorizes "private-orders.7").
func (s *Server) Private(pattern string, fn func(ctx context.Context, u auth.Authenticatable, p Params) bool) {
	re, names := compile(pattern)
	s.mu.Lock()
	s.rules = append(s.rules, rule{pattern: pattern, re: re, names: names, private: fn})
	s.mu.Unlock()
}

// Presence authorizes presence channels matching pattern and returns what
// other members see about the user (shown as user_info).
func (s *Server) Presence(pattern string, fn func(ctx context.Context, u auth.Authenticatable, p Params) (info any, ok bool)) {
	re, names := compile(pattern)
	s.mu.Lock()
	s.rules = append(s.rules, rule{pattern: pattern, re: re, names: names, presence: true, member: fn})
	s.mu.Unlock()
}

// channelKind splits a channel name into its kind and the name rules match.
func channelKind(channel string) (kind, name string) {
	switch {
	case strings.HasPrefix(channel, "private-encrypted-"):
		return "encrypted", strings.TrimPrefix(channel, "private-encrypted-")
	case strings.HasPrefix(channel, "private-"):
		return "private", strings.TrimPrefix(channel, "private-")
	case strings.HasPrefix(channel, "presence-"):
		return "presence", strings.TrimPrefix(channel, "presence-")
	}
	return "public", channel
}

var validChannel = regexp.MustCompile(`^[A-Za-z0-9_\-=@,.;]{1,200}$`)

// ErrForbidden is returned when a user may not join a channel.
var ErrForbidden = errors.New("broadcast: not allowed on this channel")

// Authorize checks whether u may join a private or presence channel and
// returns the signed authorization the client subscribes with (and the
// presence channel data).
func (s *Server) Authorize(ctx context.Context, u auth.Authenticatable, socketID, channel string) (authSig, channelData string, err error) {
	if !validSocketID(socketID) || !validChannel.MatchString(channel) {
		return "", "", fmt.Errorf("broadcast: invalid socket ID or channel name")
	}
	kind, name := channelKind(channel)
	if kind == "public" || kind == "encrypted" {
		return "", "", ErrForbidden
	}
	if u == nil {
		return "", "", ErrForbidden
	}
	s.mu.RLock()
	rules := s.rules
	s.mu.RUnlock()
	for _, r := range rules {
		if r.presence != (kind == "presence") {
			continue
		}
		p, ok := r.match(name)
		if !ok {
			continue
		}
		if kind == "private" {
			if !r.private(ctx, u, p) {
				return "", "", ErrForbidden
			}
			return s.cfg.Key + ":" + s.sign(socketID+":"+channel), "", nil
		}
		info, ok := r.member(ctx, u, p)
		if !ok {
			return "", "", ErrForbidden
		}
		data, err := json.Marshal(Member{UserID: fmt.Sprint(u.AuthID()), UserInfo: info})
		if err != nil {
			return "", "", err
		}
		return s.cfg.Key + ":" + s.sign(socketID+":"+channel+":"+string(data)), string(data), nil
	}
	return "", "", ErrForbidden
}

func (s *Server) sign(msg string) string {
	h := hmac.New(sha256.New, []byte(s.cfg.Secret))
	h.Write([]byte(msg))
	return hex.EncodeToString(h.Sum(nil))
}

// verify checks a client's channel authorization.
func (s *Server) verify(socketID, channel, authSig, channelData string) bool {
	key, sig, ok := strings.Cut(authSig, ":")
	if !ok || key != s.cfg.Key {
		return false
	}
	msg := socketID + ":" + channel
	if channelData != "" {
		msg += ":" + channelData
	}
	want := s.sign(msg)
	return hmac.Equal([]byte(sig), []byte(want))
}

var socketIDRe = regexp.MustCompile(`^\d+\.\d+$`)

func validSocketID(id string) bool { return socketIDRe.MatchString(id) }

func (s *Server) newSocketID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	r := binary.BigEndian.Uint64(b[:]) % 1_000_000_000
	s.idMu.Lock()
	s.nextID++
	n := s.nextID
	s.idMu.Unlock()
	return strconv.FormatUint(r, 10) + "." + strconv.FormatUint(n, 10)
}

// ---- publishing ---------------------------------------------------------------------

// Bus carries published events to every server, for apps running on several
// machines. The default delivers to this server only.
type Bus interface {
	Publish(ctx context.Context, msg Envelope) error
}

// Envelope is a published event.
type Envelope struct {
	Channels []string        `json:"channels"`
	Event    string          `json:"event"`
	Data     json.RawMessage `json:"data"`
	// Except is a socket ID that doesn't receive it (the sender's own tab).
	Except string `json:"except,omitempty"`
}

type localBus struct{ s *Server }

func (b localBus) Publish(_ context.Context, msg Envelope) error { b.s.Deliver(msg); return nil }

// UseBus replaces how events reach servers (RedisBus for several machines).
func (s *Server) UseBus(b Bus) { s.bus = b }

// UsePresence replaces where presence members are kept (RedisPresence for
// several machines).
func (s *Server) UsePresence(p PresenceStore) { s.presence = p }

// Option changes a publish.
type Option func(*Envelope)

// Except leaves out one connection, usually the browser tab that made the
// request (its socket ID arrives in the X-Socket-ID header).
func Except(socketID string) Option { return func(e *Envelope) { e.Except = socketID } }

// Publish sends an event to channels. data is encoded as JSON.
func (s *Server) Publish(ctx context.Context, channels []string, event string, data any, opts ...Option) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("broadcast: encoding %s: %w", event, err)
	}
	env := Envelope{Channels: channels, Event: event, Data: raw}
	for _, o := range opts {
		o(&env)
	}
	return s.bus.Publish(ctx, env)
}

// Broadcastable is an event that knows where it goes.
type Broadcastable interface {
	BroadcastOn() []string
}

// Optional methods of a Broadcastable.
type (
	// BroadcastNamer names the event clients listen for (default: the Go type
	// name, such as "OrderShipped").
	BroadcastNamer interface{ BroadcastAs() string }
	// BroadcastPayload chooses what clients receive (default: the event itself
	// as JSON).
	BroadcastPayload interface{ BroadcastWith() any }
)

// Event publishes a Broadcastable.
func (s *Server) Event(ctx context.Context, e Broadcastable, opts ...Option) error {
	name := reflect.TypeOf(e).String()
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimPrefix(name, "*")
	if n, ok := e.(BroadcastNamer); ok {
		name = n.BroadcastAs()
	}
	var data any = e
	if p, ok := e.(BroadcastPayload); ok {
		data = p.BroadcastWith()
	}
	return s.Publish(ctx, e.BroadcastOn(), name, data, opts...)
}

// Deliver sends an envelope to this server's subscribers. Buses call it.
func (s *Server) Deliver(env Envelope) {
	dataStr, _ := json.Marshal(string(env.Data)) // Pusher sends data as a JSON string
	memberID := ""
	if env.Event == "pusher_internal:member_added" || env.Event == "pusher_internal:member_removed" {
		var m Member
		_ = json.Unmarshal(env.Data, &m)
		memberID = m.UserID
	}
	for _, ch := range env.Channels {
		// Copy the subscribers, then send without holding the server's lock.
		s.mu.RLock()
		clients := make([]*client, 0, len(s.subs[ch]))
		for c := range s.subs[ch] {
			clients = append(clients, c)
		}
		var streams []*sseClient
		for sc := range s.sse {
			if sc.channels[ch] {
				streams = append(streams, sc)
			}
		}
		s.mu.RUnlock()
		frame := []byte(`{"event":` + mustJSON(env.Event) + `,"channel":` + mustJSON(ch) + `,"data":` + string(dataStr) + `}`)
		for _, c := range clients {
			if c.socketID == env.Except || (memberID != "" && !c.memberEvent(ch, env.Event, memberID)) {
				continue
			}
			c.send(frame)
		}
		for _, sc := range streams {
			sc.send(ch, env.Event, env.Data)
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Connections returns how many WebSocket clients are connected.
func (s *Server) Connections() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.conns)
}

// ---- the default server ---------------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = New(Config{Key: "local", Secret: "local"})
)

// Default returns the default server.
func Default() *Server {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default server.
func Use(s *Server) {
	defMu.Lock()
	def = s
	defMu.Unlock()
}

// Private authorizes private channels on the default server.
func Private(pattern string, fn func(ctx context.Context, u auth.Authenticatable, p Params) bool) {
	Default().Private(pattern, fn)
}

// Presence authorizes presence channels on the default server.
func Presence(pattern string, fn func(ctx context.Context, u auth.Authenticatable, p Params) (any, bool)) {
	Default().Presence(pattern, fn)
}

// Publish sends an event with the default server.
func Publish(ctx context.Context, channels []string, event string, data any, opts ...Option) error {
	return Default().Publish(ctx, channels, event, data, opts...)
}

// Event publishes a Broadcastable with the default server.
func Event(ctx context.Context, e Broadcastable, opts ...Option) error {
	return Default().Event(ctx, e, opts...)
}

// Forward returns an event listener that broadcasts events of type E, so
// dispatching an event also broadcasts it:
//
//	event.Listen(broadcast.Forward[events.OrderShipped]())
func Forward[E Broadcastable]() func(ctx context.Context, e E) error {
	return func(ctx context.Context, e E) error { return Event(ctx, e) }
}
