// Package redis is a small Redis client for the framework's cache, queue,
// session and rate limit drivers, and for your own code. It speaks RESP2 over a
// connection pool, needs nothing outside the standard library, and supports
// TLS (rediss://), AUTH (with ACL users), database selection and Lua scripts.
// Cluster and Sentinel are not supported.
//
//	c, err := redis.New(redis.Config{URL: "redis://localhost:6379/0"})
//	err = c.Set(ctx, "greeting", "hello", time.Minute)
//	v, err := c.Get(ctx, "greeting")      // "hello"; ErrNil when missing
//	n, err := redis.Int(c.Do(ctx, "INCR", "visits"))
package redis

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // Redis names scripts by their SHA-1
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrNil is returned when a key (or a reply) doesn't exist.
var ErrNil = errors.New("redis: nil")

// ErrClosed is returned after Close.
var ErrClosed = errors.New("redis: client closed")

// Error is an error reply from the server, such as "WRONGTYPE ...". The
// connection stays usable.
type Error string

func (e Error) Error() string { return "redis: " + string(e) }

// Config describes a connection. URL, when set, fills the fields it names:
// redis://user:password@host:6379/2, or rediss:// for TLS.
type Config struct {
	URL      string
	Host     string // default 127.0.0.1
	Port     int    // default 6379
	Username string // ACL user (Redis 6+)
	Password string
	DB       int
	TLS      *tls.Config // set (or use rediss://) to connect over TLS

	PoolSize     int           // most open connections (default 10)
	DialTimeout  time.Duration // default 5s
	ReadTimeout  time.Duration // per command, besides blocking time (default 5s)
	WriteTimeout time.Duration // default 5s
	IdleTimeout  time.Duration // idle connections older than this are closed (default 5m)
	// Prefix is prepended to keys by the framework's drivers (not by Do).
	Prefix string
}

func (cfg *Config) normalize() error {
	if cfg.URL != "" {
		u, err := url.Parse(cfg.URL)
		if err != nil {
			return fmt.Errorf("redis: invalid URL: %w", err)
		}
		switch u.Scheme {
		case "redis":
		case "rediss":
			if cfg.TLS == nil {
				cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
			}
		default:
			return fmt.Errorf("redis: URL scheme must be redis or rediss, got %q", u.Scheme)
		}
		if h := u.Hostname(); h != "" {
			cfg.Host = h
		}
		if p := u.Port(); p != "" {
			if cfg.Port, err = strconv.Atoi(p); err != nil {
				return fmt.Errorf("redis: invalid port %q", p)
			}
		}
		if u.User != nil {
			if pw, ok := u.User.Password(); ok {
				cfg.Username, cfg.Password = u.User.Username(), pw
			} else {
				cfg.Password = u.User.Username() // redis://:password@ or redis://password@
			}
		}
		if db := strings.Trim(u.Path, "/"); db != "" {
			if cfg.DB, err = strconv.Atoi(db); err != nil {
				return fmt.Errorf("redis: invalid database %q", db)
			}
		}
	}
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Port == 0 {
		cfg.Port = 6379
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 10
	}
	for _, d := range []*time.Duration{&cfg.DialTimeout, &cfg.ReadTimeout, &cfg.WriteTimeout} {
		if *d <= 0 {
			*d = 5 * time.Second
		}
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 5 * time.Minute
	}
	return nil
}

// Client is a pool of connections to one Redis server. It is safe for
// concurrent use.
type Client struct {
	cfg  Config
	sem  chan struct{} // one slot per open connection
	mu   sync.Mutex
	idle []*conn
	done bool
}

// New returns a client. It doesn't connect until the first command.
func New(cfg Config) (*Client, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	return &Client{cfg: cfg, sem: make(chan struct{}, cfg.PoolSize)}, nil
}

// MustNew is New that panics on a bad configuration.
func MustNew(cfg Config) *Client {
	c, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return c
}

// Prefix returns the key prefix drivers should use.
func (c *Client) Prefix() string { return c.cfg.Prefix }

// Close closes idle connections; connections in use close when returned.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.done = true
	for _, cn := range c.idle {
		_ = cn.nc.Close()
	}
	c.idle = nil
	return nil
}

type conn struct {
	nc     net.Conn
	r      *bufio.Reader
	buf    []byte // reused for encoding commands
	usedAt time.Time
}

func (c *Client) dial(ctx context.Context) (*conn, error) {
	d := net.Dialer{Timeout: c.cfg.DialTimeout}
	addr := net.JoinHostPort(c.cfg.Host, strconv.Itoa(c.cfg.Port))
	var nc net.Conn
	var err error
	if c.cfg.TLS != nil {
		tc := c.cfg.TLS.Clone()
		if tc.ServerName == "" {
			tc.ServerName = c.cfg.Host
		}
		nc, err = (&tls.Dialer{NetDialer: &d, Config: tc}).DialContext(ctx, "tcp", addr)
	} else {
		nc, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	cn := &conn{nc: nc, r: bufio.NewReader(nc)}
	var setup [][]any
	if c.cfg.Password != "" {
		if c.cfg.Username != "" {
			setup = append(setup, []any{"AUTH", c.cfg.Username, c.cfg.Password})
		} else {
			setup = append(setup, []any{"AUTH", c.cfg.Password})
		}
	}
	if c.cfg.DB != 0 {
		setup = append(setup, []any{"SELECT", c.cfg.DB})
	}
	for _, args := range setup {
		if _, err := c.roundTrip(ctx, cn, 0, args); err != nil {
			_ = nc.Close()
			return nil, err
		}
	}
	return cn, nil
}

func (c *Client) get(ctx context.Context) (*conn, error) {
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.mu.Lock()
	if c.done {
		c.mu.Unlock()
		<-c.sem
		return nil, ErrClosed
	}
	for len(c.idle) > 0 {
		cn := c.idle[len(c.idle)-1]
		c.idle = c.idle[:len(c.idle)-1]
		if time.Since(cn.usedAt) < c.cfg.IdleTimeout {
			c.mu.Unlock()
			return cn, nil
		}
		_ = cn.nc.Close()
	}
	c.mu.Unlock()
	cn, err := c.dial(ctx)
	if err != nil {
		<-c.sem
		return nil, err
	}
	return cn, nil
}

func (c *Client) put(cn *conn, broken bool) {
	c.mu.Lock()
	if broken || c.done {
		_ = cn.nc.Close()
	} else {
		cn.usedAt = time.Now()
		c.idle = append(c.idle, cn)
	}
	c.mu.Unlock()
	<-c.sem
}

// Do runs a command and returns its reply: a string for simple and bulk
// strings, int64 for integers, []any for arrays, and nil for a nil reply. Error
// replies come back as Error.
func (c *Client) Do(ctx context.Context, args ...any) (any, error) {
	return c.do(ctx, 0, args)
}

// DoBlocking runs a command that may block on the server for up to block, such
// as BRPOP or BLMOVE with that timeout. Cancelling ctx interrupts it.
func (c *Client) DoBlocking(ctx context.Context, block time.Duration, args ...any) (any, error) {
	return c.do(ctx, block, args)
}

func (c *Client) do(ctx context.Context, block time.Duration, args []any) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("redis: no command")
	}
	cn, err := c.get(ctx)
	if err != nil {
		return nil, err
	}
	reply, err := c.roundTrip(ctx, cn, block, args)
	var re Error
	c.put(cn, err != nil && !errors.As(err, &re))
	return reply, err
}

func (c *Client) roundTrip(ctx context.Context, cn *conn, block time.Duration, args []any) (any, error) {
	deadline := time.Now().Add(c.cfg.WriteTimeout + c.cfg.ReadTimeout + block)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := cn.nc.SetDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = cn.nc.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	cmd, err := appendCommand(cn.buf[:0], args)
	if err != nil {
		return nil, err
	}
	cn.buf = cmd
	if _, err := cn.nc.Write(cmd); err != nil {
		return nil, c.netErr(ctx, err)
	}
	reply, err := readReply(cn.r)
	if err != nil {
		var re Error
		if errors.As(err, &re) {
			return nil, err
		}
		return nil, c.netErr(ctx, err)
	}
	return reply, nil
}

func (c *Client) netErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("redis: %w", err)
}

// ---- protocol -----------------------------------------------------------------

// appendCommand encodes a command as a RESP array of bulk strings.
func appendCommand(buf []byte, args []any) ([]byte, error) {
	buf = append(buf, '*')
	buf = strconv.AppendInt(buf, int64(len(args)), 10)
	buf = append(buf, '\r', '\n')
	for _, a := range args {
		var s string
		switch v := a.(type) {
		case string:
			s = v
		case []byte:
			s = string(v)
		case int:
			s = strconv.Itoa(v)
		case int64:
			s = strconv.FormatInt(v, 10)
		case int32:
			s = strconv.FormatInt(int64(v), 10)
		case uint:
			s = strconv.FormatUint(uint64(v), 10)
		case uint64:
			s = strconv.FormatUint(v, 10)
		case float64:
			s = strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			s = "0"
			if v {
				s = "1"
			}
		case nil:
			s = ""
		case fmt.Stringer:
			s = v.String()
		default:
			return nil, fmt.Errorf("redis: can't send argument of type %T", a)
		}
		buf = append(buf, '$')
		buf = strconv.AppendInt(buf, int64(len(s)), 10)
		buf = append(buf, '\r', '\n')
		buf = append(buf, s...)
		buf = append(buf, '\r', '\n')
	}
	return buf, nil
}

func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return "", errors.New("malformed reply line")
	}
	return line[:len(line)-2], nil
}

// Limits on what a reply may claim, so a broken or hostile server can't make
// the client allocate without bound: Redis's own maximum bulk length, and a
// nesting depth no real reply reaches.
const (
	maxBulkLen    = 512 << 20
	maxReplyDepth = 64
)

func readReply(r *bufio.Reader) (any, error) { return readReplyDepth(r, 0) }

func readReplyDepth(r *bufio.Reader, depth int) (any, error) {
	if depth > maxReplyDepth {
		return nil, errors.New("redis: reply nested too deeply")
	}
	line, err := readLine(r)
	if err != nil {
		return nil, err
	}
	if line == "" {
		return nil, errors.New("empty reply line")
	}
	switch line[0] {
	case '+':
		return line[1:], nil
	case '-':
		return nil, Error(line[1:])
	case ':':
		return strconv.ParseInt(line[1:], 10, 64)
	case '$':
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		if n > maxBulkLen {
			return nil, fmt.Errorf("redis: bulk reply of %d bytes is over the 512 MB limit", n)
		}
		// Grow the buffer as the data arrives rather than trusting the length.
		var b bytes.Buffer
		b.Grow(min(n+2, 64<<10))
		if _, err := io.CopyN(&b, r, int64(n)+2); err != nil {
			return nil, err
		}
		return string(b.Bytes()[:n]), nil
	case '*':
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		out := make([]any, 0, min(n, 1024))
		var firstErr error
		for range n {
			v, err := readReplyDepth(r, depth+1)
			var re Error
			if err != nil && !errors.As(err, &re) {
				return nil, err
			}
			if err != nil && firstErr == nil {
				firstErr = err // e.g. one failed command in EXEC; keep reading
			}
			out = append(out, v)
		}
		return out, firstErr
	}
	return nil, fmt.Errorf("unknown reply type %q", line[0])
}

// ---- reply conversion -----------------------------------------------------------

// String converts a reply to a string; a nil reply is ErrNil.
func String(v any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	switch v := v.(type) {
	case string:
		return v, nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case nil:
		return "", ErrNil
	}
	return "", fmt.Errorf("redis: unexpected %T reply", v)
}

// Int converts a reply to an int64; a nil reply is ErrNil.
func Int(v any, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	switch v := v.(type) {
	case int64:
		return v, nil
	case string:
		return strconv.ParseInt(v, 10, 64)
	case nil:
		return 0, ErrNil
	}
	return 0, fmt.Errorf("redis: unexpected %T reply", v)
}

// Bool converts an integer reply to a bool (non-zero is true).
func Bool(v any, err error) (bool, error) {
	n, err := Int(v, err)
	if errors.Is(err, ErrNil) {
		return false, nil
	}
	return n != 0, err
}

// Strings converts an array reply to strings; nil elements become "".
func Strings(v any, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("redis: unexpected %T reply", v)
	}
	out := make([]string, len(arr))
	for i, e := range arr {
		switch e := e.(type) {
		case string:
			out[i] = e
		case int64:
			out[i] = strconv.FormatInt(e, 10)
		}
	}
	return out, nil
}

// ---- commands -------------------------------------------------------------------

// Ping checks the connection.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.Do(ctx, "PING")
	return err
}

// Get returns a key's value, or ErrNil.
func (c *Client) Get(ctx context.Context, key string) (string, error) {
	return String(c.Do(ctx, "GET", key))
}

// Set stores a value; ttl 0 keeps it until deleted.
func (c *Client) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	args := []any{"SET", key, value}
	if ttl > 0 {
		args = append(args, "PX", ttl.Milliseconds())
	}
	_, err := c.Do(ctx, args...)
	return err
}

// SetNX stores a value only if the key doesn't exist, and reports whether it did.
func (c *Client) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	args := []any{"SET", key, value, "NX"}
	if ttl > 0 {
		args = append(args, "PX", ttl.Milliseconds())
	}
	v, err := c.Do(ctx, args...)
	return v != nil && err == nil, err
}

// Del deletes keys and returns how many existed.
func (c *Client) Del(ctx context.Context, keys ...string) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	return Int(c.Do(ctx, append([]any{"DEL"}, toAny(keys)...)...))
}

// Exists returns how many of the keys exist.
func (c *Client) Exists(ctx context.Context, keys ...string) (int64, error) {
	return Int(c.Do(ctx, append([]any{"EXISTS"}, toAny(keys)...)...))
}

// IncrBy adds n to an integer key (missing keys start at 0).
func (c *Client) IncrBy(ctx context.Context, key string, n int64) (int64, error) {
	return Int(c.Do(ctx, "INCRBY", key, n))
}

// Expire sets a key's time to live and reports whether the key exists.
func (c *Client) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return Bool(c.Do(ctx, "PEXPIRE", key, ttl.Milliseconds()))
}

// TTL returns a key's remaining time to live: -1 for no expiry, ErrNil for a
// missing key.
func (c *Client) TTL(ctx context.Context, key string) (time.Duration, error) {
	ms, err := Int(c.Do(ctx, "PTTL", key))
	if err != nil {
		return 0, err
	}
	switch ms {
	case -2:
		return 0, ErrNil
	case -1:
		return -1, nil
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// Scan returns the keys matching a glob pattern, iterating with SCAN so the
// server isn't blocked.
func (c *Client) Scan(ctx context.Context, match string) ([]string, error) {
	var keys []string
	cursor := "0"
	for {
		v, err := c.Do(ctx, "SCAN", cursor, "MATCH", match, "COUNT", 500)
		if err != nil {
			return nil, err
		}
		arr, ok := v.([]any)
		if !ok || len(arr) != 2 {
			return nil, fmt.Errorf("redis: unexpected SCAN reply %v", v)
		}
		cursor, _ = arr[0].(string)
		page, _ := Strings(arr[1], nil)
		keys = append(keys, page...)
		if cursor == "0" {
			return keys, nil
		}
	}
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// Script is a Lua script, run with EVALSHA and loaded on first use.
type Script struct {
	src string
	sha string
}

// NewScript prepares a script.
func NewScript(src string) *Script {
	sum := sha1.Sum([]byte(src)) //nolint:gosec // Redis names scripts by their SHA-1
	return &Script{src: src, sha: hex.EncodeToString(sum[:])}
}

// Run runs the script with keys (KEYS[1]...) and args (ARGV[1]...).
func (s *Script) Run(ctx context.Context, c *Client, keys []string, args ...any) (any, error) {
	cmd := make([]any, 0, 3+len(keys)+len(args))
	cmd = append(cmd, "EVALSHA", s.sha, len(keys))
	cmd = append(cmd, toAny(keys)...)
	cmd = append(cmd, args...)
	v, err := c.Do(ctx, cmd...)
	var re Error
	if errors.As(err, &re) && strings.HasPrefix(string(re), "NOSCRIPT") {
		cmd[0], cmd[1] = "EVAL", s.src
		return c.Do(ctx, cmd...)
	}
	return v, err
}

// ---- named connections ------------------------------------------------------------

// Manager holds named connections, created on first use.
type Manager struct {
	mu      sync.Mutex
	configs map[string]Config
	clients map[string]*Client
}

// NewManager returns a manager for the named configurations. "default" is the
// connection Connection("") returns.
func NewManager(configs map[string]Config) *Manager {
	return &Manager{configs: configs, clients: map[string]*Client{}}
}

// Connection returns the named client ("" for "default").
func (m *Manager) Connection(name string) (*Client, error) {
	if name == "" {
		name = "default"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.clients[name]; ok {
		return c, nil
	}
	cfg, ok := m.configs[name]
	if !ok {
		return nil, fmt.Errorf("redis: no connection named %q", name)
	}
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	m.clients[name] = c
	return c, nil
}

// Close closes every client.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.clients {
		_ = c.Close()
	}
	m.clients = map[string]*Client{}
	return nil
}
