package broadcast

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/websocket"
)

// client is one WebSocket connection.
type client struct {
	s        *Server
	ws       *websocket.Conn
	socketID string
	out      chan []byte
	done     chan struct{}
	once     sync.Once

	mu       sync.Mutex
	channels map[string]string // channel -> presence user ID ("" for other channels)
	// members are the presence members each channel's client knows about, so
	// it is never told twice that someone joined or left: a join announced
	// through another server can arrive after the client's own member list.
	members map[string]map[string]bool
}

// memberEvent reports whether a presence event should reach this client, and
// updates what it knows.
func (c *client) memberEvent(channel, event, userID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	known, presence := c.members[channel]
	if !presence {
		return true
	}
	if known == nil {
		// The client's member list isn't out yet; it is read after this
		// event happened, so it already includes the change.
		return false
	}
	switch event {
	case "pusher_internal:member_added":
		if known[userID] {
			return false
		}
		known[userID] = true
	case "pusher_internal:member_removed":
		if !known[userID] {
			return false
		}
		delete(known, userID)
	}
	return true
}

// send queues a frame; a client too slow to keep up is disconnected rather
// than slowing everyone down.
func (c *client) send(frame []byte) {
	select {
	case c.out <- frame:
	case <-c.done:
	default:
		go c.close(4100, "over capacity")
	}
}

func (c *client) close(code int, reason string) {
	c.once.Do(func() {
		close(c.done)
		_ = c.ws.Close(code, reason)
	})
}

type inbound struct {
	Event   string          `json:"event"`
	Channel string          `json:"channel"`
	Data    json.RawMessage `json:"data"`
}

func (c *client) emit(event string, data any, channel ...string) {
	var dataStr string
	switch d := data.(type) {
	case string:
		dataStr = d
	default:
		b, _ := json.Marshal(d)
		dataStr = string(b)
	}
	frame := map[string]any{"event": event, "data": dataStr}
	if len(channel) > 0 {
		frame["channel"] = channel[0]
	}
	b, _ := json.Marshal(frame)
	c.send(b)
}

func (c *client) emitError(code int, message string) {
	b, _ := json.Marshal(map[string]any{"event": "pusher:error", "data": map[string]any{"code": code, "message": message}})
	c.send(b)
}

// serve runs a connection until it closes.
func (s *Server) serve(ws *websocket.Conn) {
	c := &client{s: s, ws: ws, socketID: s.newSocketID(), out: make(chan []byte, 256),
		done: make(chan struct{}), channels: map[string]string{}, members: map[string]map[string]bool{}}
	ws.SetReadLimit(s.cfg.MaxMessageSize)
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()

	go c.writeLoop()
	c.emit("pusher:connection_established", map[string]any{
		"socket_id": c.socketID, "activity_timeout": int(s.cfg.ActivityTimeout / time.Second),
	})
	c.readLoop()
	c.close(1000, "")
	s.disconnect(c)
}

func (c *client) writeLoop() {
	ping := time.NewTicker(c.s.cfg.ActivityTimeout)
	defer ping.Stop()
	for {
		select {
		case <-c.done:
			return
		case frame := <-c.out:
			_ = c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.ws.WriteMessage(websocket.TextMessage, frame); err != nil {
				c.close(1011, "write failed")
				return
			}
		case <-ping.C:
			_ = c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.ws.WriteText(`{"event":"pusher:ping","data":"{}"}`); err != nil {
				c.close(1011, "write failed")
				return
			}
		}
	}
}

func (c *client) readLoop() {
	ctx := context.Background()
	for {
		// A client must say something (or answer a ping) within two activity
		// timeouts, or it is presumed gone.
		_ = c.ws.SetReadDeadline(time.Now().Add(2*c.s.cfg.ActivityTimeout + 10*time.Second))
		_, raw, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		var msg inbound
		if err := json.Unmarshal(raw, &msg); err != nil {
			c.emitError(4200, "invalid JSON")
			continue
		}
		switch {
		case msg.Event == "pusher:ping":
			c.emit("pusher:pong", "{}")
		case msg.Event == "pusher:pong":
		case msg.Event == "pusher:subscribe":
			c.subscribe(ctx, msg.Data)
		case msg.Event == "pusher:unsubscribe":
			var d struct {
				Channel string `json:"channel"`
			}
			_ = json.Unmarshal(msg.Data, &d)
			c.unsubscribe(ctx, d.Channel)
		case strings.HasPrefix(msg.Event, "client-"):
			c.clientEvent(ctx, msg)
		default:
			c.emitError(4200, "unknown event "+msg.Event)
		}
	}
}

// subData reads pusher:subscribe's data, which clients send as an object or
// as a JSON string.
func subData(raw json.RawMessage) (channel, authSig, channelData string) {
	var d struct {
		Channel     string `json:"channel"`
		Auth        string `json:"auth"`
		ChannelData string `json:"channel_data"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			_ = json.Unmarshal([]byte(s), &d)
		}
	}
	return d.Channel, d.Auth, d.ChannelData
}

func (c *client) subscriptionError(channel, msg string, status int) {
	b, _ := json.Marshal(map[string]any{"event": "pusher:subscription_error", "channel": channel,
		"data": map[string]any{"type": "AuthError", "error": msg, "status": status}})
	c.send(b)
}

func (c *client) subscribe(ctx context.Context, raw json.RawMessage) {
	channel, authSig, channelData := subData(raw)
	if !validChannel.MatchString(channel) {
		c.subscriptionError(channel, "invalid channel name", 400)
		return
	}
	kind, _ := channelKind(channel)
	if kind == "encrypted" {
		c.subscriptionError(channel, "encrypted channels are not supported", 400)
		return
	}
	if kind != "public" && !c.s.verify(c.socketID, channel, authSig, channelData) {
		c.subscriptionError(channel, "invalid authorization", 403)
		return
	}
	userID := ""
	var member Member
	if kind == "presence" {
		if err := json.Unmarshal([]byte(channelData), &member); err != nil || member.UserID == "" {
			c.subscriptionError(channel, "invalid channel_data", 400)
			return
		}
		userID = member.UserID
	}

	c.mu.Lock()
	_, already := c.channels[channel]
	c.channels[channel] = userID
	if _, ok := c.members[channel]; kind == "presence" && !ok {
		c.members[channel] = nil // pending until the member list is sent
	}
	c.mu.Unlock()
	c.s.mu.Lock()
	if c.s.subs[channel] == nil {
		c.s.subs[channel] = map[*client]struct{}{}
	}
	c.s.subs[channel][c] = struct{}{}
	c.s.mu.Unlock()

	if kind != "presence" {
		c.emit("pusher_internal:subscription_succeeded", "{}", channel)
		return
	}
	first := false
	if !already {
		var err error
		if first, err = c.s.presence.Join(ctx, channel, member, c.socketID); err != nil {
			c.s.log().Error("broadcast: presence join failed", "channel", channel, "error", err)
		}
	}
	// Read the members, record them and send them under the client's lock, so a
	// join or leave delivered meanwhile is either in the list or sent after it.
	c.mu.Lock()
	members, err := c.s.presence.Members(ctx, channel)
	if err != nil {
		c.s.log().Error("broadcast: listing presence members failed", "channel", channel, "error", err)
	}
	ids := make([]string, 0, len(members))
	hash := map[string]any{}
	known := map[string]bool{}
	for _, m := range members {
		ids = append(ids, m.UserID)
		hash[m.UserID] = m.UserInfo
		known[m.UserID] = true
	}
	c.members[channel] = known
	c.emit("pusher_internal:subscription_succeeded",
		map[string]any{"presence": map[string]any{"ids": ids, "hash": hash, "count": len(ids)}}, channel)
	c.mu.Unlock()
	if first {
		_ = c.s.Publish(ctx, []string{channel}, "pusher_internal:member_added", member, Except(c.socketID))
	}
}

func (c *client) unsubscribe(ctx context.Context, channel string) {
	c.mu.Lock()
	userID, ok := c.channels[channel]
	delete(c.channels, channel)
	delete(c.members, channel)
	c.mu.Unlock()
	if !ok {
		return
	}
	c.s.mu.Lock()
	delete(c.s.subs[channel], c)
	if len(c.s.subs[channel]) == 0 {
		delete(c.s.subs, channel)
	}
	c.s.mu.Unlock()
	if userID != "" {
		last, err := c.s.presence.Leave(ctx, channel, userID, c.socketID)
		if err != nil {
			c.s.log().Error("broadcast: presence leave failed", "channel", channel, "error", err)
		}
		if last {
			_ = c.s.Publish(ctx, []string{channel}, "pusher_internal:member_removed", Member{UserID: userID})
		}
	}
}

func (c *client) clientEvent(ctx context.Context, msg inbound) {
	kind, _ := channelKind(msg.Channel)
	c.mu.Lock()
	_, subscribed := c.channels[msg.Channel]
	c.mu.Unlock()
	switch {
	case !c.s.cfg.ClientEvents:
		c.emitError(4301, "client events are disabled")
	case kind != "private" && kind != "presence":
		c.emitError(4301, "client events are only allowed on private and presence channels")
	case !subscribed:
		c.emitError(4301, "subscribe to the channel before sending client events")
	default:
		data := msg.Data
		if len(data) == 0 {
			data = json.RawMessage("{}")
		}
		// Pass the data through as it came.
		env := Envelope{Channels: []string{msg.Channel}, Event: msg.Event, Data: data, Except: c.socketID}
		if err := c.s.bus.Publish(ctx, env); err != nil {
			c.s.log().Error("broadcast: publishing a client event failed", "error", err)
		}
	}
}

// disconnect forgets a closed connection.
func (s *Server) disconnect(c *client) {
	c.mu.Lock()
	channels := make([]string, 0, len(c.channels))
	for ch := range c.channels {
		channels = append(channels, ch)
	}
	c.mu.Unlock()
	for _, ch := range channels {
		c.unsubscribe(context.Background(), ch)
	}
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}
