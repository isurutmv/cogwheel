package broadcast

import (
	"context"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // the Pusher REST API signs body_md5
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/websocket"
)

// Routes registers the routes that need no session: the WebSocket endpoint
// /app/{key}, the JavaScript client at /broadcasting/client.js and the REST
// API at /apps/{app}/events (signed with the secret, for publishing from
// other services).
func (s *Server) Routes(r *http.Router) {
	r.Get("/app/{key}", s.WebSocketHandler())
	r.Get("/broadcasting/client.js", ClientScript)
	r.Post("/apps/{app}/events", s.EventsAPIHandler())
}

// WebRoutes registers the routes that need the user's session: POST
// /broadcasting/auth (channel authorization) and GET /broadcasting/sse
// (Server-Sent Events). Put them in the web group, which has sessions and
// CSRF protection.
func (s *Server) WebRoutes(r *http.Router) {
	r.Post("/broadcasting/auth", s.AuthHandler())
	r.Get("/broadcasting/sse", s.SSEHandler())
}

// WebSocketHandler upgrades connections at /app/{key}.
func (s *Server) WebSocketHandler() http.HandlerFunc {
	return func(c *http.Context) error {
		ws, err := websocket.Upgrade(c.Response(), c.Request(), &websocket.UpgradeOptions{Origins: s.cfg.Origins})
		if err != nil {
			return err
		}
		if c.Param("key") != s.cfg.Key {
			_ = ws.WriteText(`{"event":"pusher:error","data":{"code":4001,"message":"Application does not exist"}}`)
			_ = ws.Close(4001, "unknown app key")
			return nil
		}
		s.serve(ws)
		return nil
	}
}

// AuthHandler answers channel authorization requests from clients: socket_id
// and channel_name, form-encoded or JSON, from a logged-in user.
func (s *Server) AuthHandler() http.HandlerFunc {
	return func(c *http.Context) error {
		var in struct {
			SocketID    string `json:"socket_id" form:"socket_id"`
			ChannelName string `json:"channel_name" form:"channel_name"`
		}
		if err := c.Bind(&in); err != nil {
			return http.NewError(http.StatusBadRequest, "socket_id and channel_name are required")
		}
		sig, data, err := s.Authorize(c, auth.Current(c), in.SocketID, in.ChannelName)
		if errors.Is(err, ErrForbidden) {
			return http.NewError(http.StatusForbidden, "Not allowed on this channel.")
		}
		if err != nil {
			return http.NewError(http.StatusBadRequest, err.Error())
		}
		out := http.Map{"auth": sig}
		if data != "" {
			out["channel_data"] = data
		}
		return c.JSON(http.StatusOK, out)
	}
}

// ---- Server-Sent Events -------------------------------------------------------------

type sseEvent struct {
	channel, event string
	data           json.RawMessage
}

type sseClient struct {
	channels map[string]bool
	events   chan sseEvent
	once     sync.Once
	done     chan struct{}
}

func (sc *sseClient) send(channel, event string, data json.RawMessage) {
	select {
	case sc.events <- sseEvent{channel, event, data}:
	default:
		sc.once.Do(func() { close(sc.done) }) // too slow: drop it
	}
}

// SSEHandler streams events as Server-Sent Events, for browsers that only
// listen: GET /broadcasting/sse?channels=news,private-orders.7. Private and
// presence channels are checked against the channel rules for the logged-in
// user. Each event arrives as
//
//	event: OrderShipped
//	data: {"channel":"private-orders.7","data":{...}}
func (s *Server) SSEHandler() http.HandlerFunc {
	return func(c *http.Context) error {
		names := strings.Split(c.Query("channels"), ",")
		sc := &sseClient{channels: map[string]bool{}, events: make(chan sseEvent, 256), done: make(chan struct{})}
		for _, ch := range names {
			ch = strings.TrimSpace(ch)
			if ch == "" {
				continue
			}
			if !validChannel.MatchString(ch) {
				return http.NewError(http.StatusBadRequest, "invalid channel name "+ch)
			}
			if kind, _ := channelKind(ch); kind != "public" {
				if _, _, err := s.Authorize(c, auth.Current(c), "0.0", ch); err != nil {
					return http.NewError(http.StatusForbidden, "Not allowed on "+ch+".")
				}
			}
			sc.channels[ch] = true
		}
		if len(sc.channels) == 0 {
			return http.NewError(http.StatusBadRequest, "name the channels: ?channels=news")
		}
		s.mu.Lock()
		s.sse[sc] = struct{}{}
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.sse, sc)
			s.mu.Unlock()
		}()

		w := c.Response()
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "retry: 3000\n\n")
		w.Flush()
		heartbeat := time.NewTicker(25 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-c.Request().Context().Done():
				return nil
			case <-sc.done:
				return nil
			case <-heartbeat.C:
				_, _ = io.WriteString(w, ": ping\n\n")
				w.Flush()
			case e := <-sc.events:
				payload, _ := json.Marshal(map[string]any{"channel": e.channel, "data": e.data})
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", strings.ReplaceAll(e.event, "\n", ""), payload)
				w.Flush()
			}
		}
	}
}

// ---- REST API -------------------------------------------------------------------------

// EventsAPIHandler accepts events from other services in the Pusher REST
// format (POST /apps/{app}/events, signed with the app secret), so existing
// Pusher server libraries can publish to this server.
func (s *Server) EventsAPIHandler() http.HandlerFunc {
	return func(c *http.Context) error {
		if c.Param("app") != s.cfg.AppID {
			return http.NewError(http.StatusNotFound, "Unknown app")
		}
		body, err := io.ReadAll(io.LimitReader(c.Request().Body, 1<<20))
		if err != nil {
			return err
		}
		if err := s.verifyREST(c.Request().Method, c.Request().URL.Path, c.Request().URL.Query(), body); err != nil {
			return http.NewError(http.StatusUnauthorized, err.Error())
		}
		var in struct {
			Name     string   `json:"name"`
			Data     string   `json:"data"`
			Channels []string `json:"channels"`
			Channel  string   `json:"channel"`
			SocketID string   `json:"socket_id"`
		}
		if err := json.Unmarshal(body, &in); err != nil || in.Name == "" {
			return http.NewError(http.StatusBadRequest, "name, data and channels are required")
		}
		if in.Channel != "" {
			in.Channels = append(in.Channels, in.Channel)
		}
		data := json.RawMessage(in.Data)
		if !json.Valid(data) {
			data, _ = json.Marshal(in.Data) // plain text
		}
		env := Envelope{Channels: in.Channels, Event: in.Name, Data: data, Except: in.SocketID}
		if err := s.bus.Publish(c, env); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, http.Map{})
	}
}

func (s *Server) verifyREST(method, path string, q url.Values, body []byte) error {
	if q.Get("auth_key") != s.cfg.Key {
		return errors.New("unknown auth_key")
	}
	ts, err := strconv.ParseInt(q.Get("auth_timestamp"), 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)).Abs() > 10*time.Minute {
		return errors.New("auth_timestamp is missing or too far from now")
	}
	if len(body) > 0 {
		sum := md5.Sum(body) //nolint:gosec // required by the Pusher REST API
		if q.Get("body_md5") != hex.EncodeToString(sum[:]) {
			return errors.New("body_md5 doesn't match the body")
		}
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		if k != "auth_signature" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = strings.ToLower(k) + "=" + q.Get(k)
	}
	want := s.sign(method + "\n" + path + "\n" + strings.Join(parts, "&"))
	if !hmac.Equal([]byte(q.Get("auth_signature")), []byte(want)) {
		return errors.New("invalid auth_signature")
	}
	return nil
}

// SignREST returns the query string that signs a REST request, for tests and
// tools that publish to a server.
func (s *Server) SignREST(method, path string, body []byte, now time.Time) url.Values {
	sum := md5.Sum(body) //nolint:gosec // required by the Pusher REST API
	q := url.Values{"auth_key": {s.cfg.Key}, "auth_timestamp": {strconv.FormatInt(now.Unix(), 10)},
		"auth_version": {"1.0"}, "body_md5": {hex.EncodeToString(sum[:])}}
	keys := []string{"auth_key", "auth_timestamp", "auth_version", "body_md5"}
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + q.Get(k)
	}
	q.Set("auth_signature", s.sign(method+"\n"+path+"\n"+strings.Join(parts, "&")))
	return q
}

// ---- the JavaScript client --------------------------------------------------------------

//go:embed client.js
var clientJS []byte

// ClientScript serves the JavaScript client (CogwheelEcho).
func ClientScript(c *http.Context) error {
	c.SetHeader("Cache-Control", "public, max-age=3600")
	return c.Blob(http.StatusOK, "text/javascript; charset=utf-8", clientJS)
}

// Run starts what the server needs in the background (the Redis bus, when
// used) until ctx is cancelled.
func (s *Server) Run(ctx context.Context) {
	if b, ok := s.bus.(*RedisBus); ok {
		b.Run(ctx)
	}
}
