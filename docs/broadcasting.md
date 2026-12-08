# Broadcasting

Broadcasting pushes events from the server to browsers as they happen: a new
comment appears without a reload, an order's status updates live, a chat shows
who is online. The WebSocket server is built into your app, so there is nothing
else to run.

```go
// on the server
broadcast.Publish(ctx, []string{"posts.7"}, "CommentAdded", comment)
```

```html
<!-- in the browser -->
<script src="/broadcasting/client.js"></script>
<script>
  const echo = new CogwheelEcho({ key: "{{.broadcastKey}}" });
  echo.channel("posts.7").listen("CommentAdded", (comment) => { /* show it */ });
</script>
```

It speaks the Pusher protocol (as Laravel Reverb does), and new projects serve
the WebSocket endpoint at `/app/{key}`.

## Channels

| Kind | Name | Who may listen |
|---|---|---|
| public | `posts.7` | anyone |
| private | `private-orders.7` | users a rule allows |
| presence | `presence-chat.1` | users a rule allows; members see each other |

Rules for private and presence channels live in `routes/channels.go`:

```go
func Channels() {
	broadcast.Private("orders.{id}", func(ctx context.Context, u auth.Authenticatable, p broadcast.Params) bool {
		order, err := models.Orders.Find(ctx, p["id"])
		return err == nil && order.UserID == u.(*models.User).ID
	})

	// What presence members see about each other.
	broadcast.Presence("chat.{room}", func(ctx context.Context, u auth.Authenticatable, p broadcast.Params) (any, bool) {
		user := u.(*models.User)
		return map[string]any{"name": user.Name}, canJoinRoom(ctx, user, p["room"])
	})
}
```

The client asks `POST /broadcasting/auth` (with the session and CSRF token) for a
signed authorization before subscribing; the signature is bound to that
connection, so it can't be reused elsewhere.

## Publishing

```go
broadcast.Publish(ctx, []string{"private-orders.7"}, "OrderShipped", order)
broadcast.Publish(ctx, channels, "Edited", post, broadcast.Except(c.Header("X-Socket-ID")))
```

`data` is sent as JSON. `broadcast.Except` leaves out the browser tab that made
the request; the JS client sends its socket ID as `X-Socket-ID` with
authorization requests, and you can pass `echo.socketId()` along in your own.

Events can describe where they go:

```go
type OrderShipped struct {
	OrderID int64 `json:"order_id"`
	UserID  int64 `json:"-"`
}

func (e OrderShipped) BroadcastOn() []string { return []string{fmt.Sprintf("private-orders.%d", e.OrderID)} }
func (e OrderShipped) BroadcastAs() string   { return "order.shipped" } // default: the type name

broadcast.Event(ctx, OrderShipped{OrderID: 7})

// Or broadcast every time the event is dispatched:
event.Listen(broadcast.Forward[events.OrderShipped]())
```

## The JavaScript client

`/broadcasting/client.js` serves `CogwheelEcho`, with no build step needed:

```js
const echo = new CogwheelEcho({ key: "app-key" }); // host, scheme and CSRF token come from the page

echo.channel("news").listen("PostPublished", (post) => {});
echo.private("orders.7")
  .listen("OrderShipped", (order) => {})
  .error((err) => {}); // not allowed (403)

echo.join("chat.1")
  .here((members) => {})       // [{id, info}, ...]
  .joining((member) => {})
  .leaving((member) => {})
  .listenForWhisper("typing", (data) => {});

echo.join("chat.1").whisper("typing", { name: "Ann" }); // client events
echo.leave("chat.1");
```

It reconnects with backoff, resubscribes, and keeps the connection alive. With
Vite you can also use the Pusher protocol clients from npm (`pusher-js`,
`laravel-echo`) pointed at your app.

**Whispers** (client events, `client-*`) go from one browser to the others on a
private or presence channel without touching your code. They are off unless
`BROADCAST_CLIENT_EVENTS=true`.

## Server-Sent Events

For pages that only listen, `GET /broadcasting/sse?channels=news,private-orders.7`
streams events over plain HTTP, which works through proxies that block
WebSockets:

```js
const source = new EventSource("/broadcasting/sse?channels=news");
source.addEventListener("PostPublished", (e) => {
  const { channel, data } = JSON.parse(e.data);
});
```

Private and presence channels are checked against the same rules, for the
logged-in user.

## Several servers

Each server delivers to its own connections. With more than one server, set
`BROADCAST_CONNECTION=redis`: events go through Redis pub/sub to every server,
and presence members are kept in Redis.

## Publishing from other services

`POST /apps/{app-id}/events` accepts events in the Pusher REST format, signed
with the app secret, so the Pusher server libraries for PHP, Node, Python and
others can publish to your app (point them at its host, with `BROADCAST_APP_ID`,
`BROADCAST_APP_KEY` and `BROADCAST_APP_SECRET`).

## Configuration

`config/broadcasting.go`:

| Setting | Env | |
|---|---|---|
| `AppID`, `Key`, `Secret` | `BROADCAST_APP_ID`, `BROADCAST_APP_KEY`, `BROADCAST_APP_SECRET` | the key is public; keep the secret secret |
| `Origins` | `BROADCAST_ALLOWED_ORIGINS` | other hosts browsers may connect from (default: your own) |
| `ClientEvents` | `BROADCAST_CLIENT_EVENTS` | allow whispers |
| `ActivityTimeout` | | seconds between keep-alive pings (30) |
| `MaxMessageSize` | | largest message a client may send (10 KiB) |
