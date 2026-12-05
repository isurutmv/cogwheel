# WebSockets

The `websocket` package implements the WebSocket protocol (RFC 6455) with the
standard library. Most apps use it through [broadcasting](broadcasting.md); use it
directly for custom protocols.

```go
r.Get("/ws/echo", func(c *http.Context) error {
	conn, err := websocket.Upgrade(c.Response(), c.Request(), nil)
	if err != nil {
		return err // a bad handshake answers 400, 403, 405 or 426
	}
	defer conn.Close(websocket.CloseNormal, "")
	for {
		kind, msg, err := conn.ReadMessage()
		if err != nil {
			return nil // the client left (websocket.IsClose(err))
		}
		if err := conn.WriteMessage(kind, msg); err != nil {
			return nil
		}
	}
})
```

## Connections

| Method | |
|---|---|
| `ReadMessage()` | the next text or binary message; answers pings, skips pongs, returns a `*websocket.CloseError` when the peer closes |
| `ReadJSON(&v)` | reads and decodes |
| `WriteMessage(kind, data)`, `WriteText(s)`, `WriteJSON(v)` | safe to call from several goroutines |
| `Ping(data)` | keep-alives; the pong is absorbed by `ReadMessage` |
| `Close(code, reason)` | sends a close frame and closes |
| `SetReadLimit(n)` | largest message (default 1 MiB); bigger ones close the connection with 1009 |
| `SetReadDeadline(t)`, `SetWriteDeadline(t)` | |

Only one goroutine may read at a time. Fragmented messages are reassembled,
text is checked to be valid UTF-8, and protocol errors close the connection
with the right code. Compression extensions aren't supported; browsers fall
back to plain frames.

## Origins

Browsers send cookies with WebSocket handshakes, so a page on another site could
open a socket as your logged-in user. By default `Upgrade` only accepts the
request's own host as `Origin`; list others explicitly:

```go
websocket.Upgrade(w, r, &websocket.UpgradeOptions{
	Origins:      []string{"app.example.com", "*.example.com"},
	Subprotocols: []string{"chat.v2", "chat.v1"},
	ReadLimit:    64 << 10,
})
```

Requests without an `Origin` header (non-browser clients) are accepted.

## Clients

`websocket.Dial(ctx, "wss://example.com/ws", headers)` connects as a client, for tests
and tools.
