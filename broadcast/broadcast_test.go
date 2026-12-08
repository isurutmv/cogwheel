package broadcast

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/redis"
	"github.com/isurutmv/cogwheel/websocket"
)

type user struct {
	id   int64
	name string
}

func (u *user) AuthID() any          { return u.id }
func (u *user) AuthPassword() string { return "" }

type users map[int64]*user

func (p users) ByID(_ context.Context, id any) (auth.Authenticatable, error) {
	var n int64
	fmt.Sscan(fmt.Sprint(id), &n)
	if u, ok := p[n]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}
func (users) ByLogin(context.Context, string) (auth.Authenticatable, error) {
	return nil, auth.ErrUserNotFound
}
func (users) Save(context.Context, auth.Authenticatable, ...string) error { return nil }

type fixture struct {
	t   *testing.T
	s   *Server
	srv *httptest.Server
	am  *auth.Manager
	ann *user
	bob *user
}

func newFixture(t *testing.T, cfg Config) *fixture {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	enc, _ := crypt.New(key)
	f := &fixture{t: t, ann: &user{1, "Ann"}, bob: &user{2, "Bob"}}
	am, err := auth.NewManager(auth.Options{Provider: users{1: f.ann, 2: f.bob}, Encrypter: enc})
	if err != nil {
		t.Fatal(err)
	}
	auth.Use(am)
	t.Cleanup(func() { auth.Use(nil) })
	f.am = am
	f.addServer(cfg)
	return f
}

// addServer (re)builds the broadcast server and its HTTP server, keeping the
// fixture's users and auth manager.
func (f *fixture) addServer(cfg Config) {
	t := f.t
	if cfg.Key == "" {
		cfg.AppID, cfg.Key, cfg.Secret = "app", "key", "secret"
	}
	f.s = New(cfg)
	f.s.Private("orders.{id}", func(_ context.Context, u auth.Authenticatable, p Params) bool {
		return fmt.Sprint(u.AuthID()) == p["id"]
	})
	f.s.Presence("chat.{room}", func(_ context.Context, u auth.Authenticatable, p Params) (any, bool) {
		return map[string]string{"name": u.(*user).name}, p["room"] == "lobby"
	})
	r := http.NewRouter()
	f.s.Routes(r)
	r.Middleware(auth.Authenticate("jwt")).Group("", func(r *http.Router) { f.s.WebRoutes(r) })
	r.Build()
	f.srv = httptest.NewServer(r)
	t.Cleanup(f.srv.Close)
}

func (f *fixture) token(u *user) string {
	tok, err := f.am.IssueJWT(u)
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

// sock is a raw protocol client.
type sock struct {
	t        *testing.T
	ws       *websocket.Conn
	socketID string
	first    frame
}

type frame struct {
	Event   string `json:"event"`
	Channel string `json:"channel"`
	Data    any    `json:"data"`
}

func (f *fixture) dial(key string) *sock {
	f.t.Helper()
	ws, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(f.srv.URL, "http")+"/app/"+key+"?protocol=7", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { ws.Close(1000, "") })
	s := &sock{t: f.t, ws: ws}
	fr := s.next()
	s.first = fr
	if fr.Event != "pusher:connection_established" {
		return s
	}
	var d map[string]any
	json.Unmarshal([]byte(fr.Data.(string)), &d)
	s.socketID = d["socket_id"].(string)
	return s
}

func (s *sock) next() frame {
	s.t.Helper()
	s.ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	var fr frame
	if err := s.ws.ReadJSON(&fr); err != nil {
		s.t.Fatalf("read: %v", err)
	}
	return fr
}

// expectNone checks nothing arrives for a moment.
func (s *sock) expectNone() {
	s.t.Helper()
	s.ws.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	var fr frame
	if err := s.ws.ReadJSON(&fr); err == nil {
		s.t.Errorf("unexpected %+v", fr)
	}
}

func (s *sock) send(event string, data any, channel ...string) {
	m := map[string]any{"event": event, "data": data}
	if len(channel) > 0 {
		m["channel"] = channel[0]
	}
	s.ws.WriteJSON(m)
}

func (f *fixture) authorize(s *sock, u *user, channel string) map[string]any {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"socket_id": s.socketID, "channel_name": channel})
	req, _ := nethttp.NewRequest("POST", f.srv.URL+"/broadcasting/auth", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+f.token(u))
	resp, err := nethttp.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{"status": float64(resp.StatusCode)}
	json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func dataMap(t *testing.T, d any) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(d.(string)), &m); err != nil {
		t.Fatalf("data %v is not a JSON string", d)
	}
	return m
}

func TestPublicChannels(t *testing.T) {
	f := newFixture(t, Config{})
	a, b := f.dial("key"), f.dial("key")
	if a.socketID == "" || a.socketID == b.socketID || !validSocketID(a.socketID) {
		t.Fatalf("socket IDs %q %q", a.socketID, b.socketID)
	}
	a.send("pusher:subscribe", map[string]string{"channel": "news"})
	if fr := a.next(); fr.Event != "pusher_internal:subscription_succeeded" || fr.Channel != "news" {
		t.Fatalf("subscribe = %+v", fr)
	}
	// Some clients send the data as a JSON string.
	b.send("pusher:subscribe", `{"channel":"news"}`)
	b.next()

	if err := f.s.Publish(context.Background(), []string{"news"}, "PostPublished", map[string]any{"id": 7}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*sock{a, b} {
		fr := s.next()
		if fr.Event != "PostPublished" || fr.Channel != "news" || dataMap(t, fr.Data)["id"] != float64(7) {
			t.Errorf("event = %+v", fr)
		}
	}
	// Except leaves out the sender's own connection.
	f.s.Publish(context.Background(), []string{"news"}, "Edited", "x", Except(a.socketID))
	if fr := b.next(); fr.Event != "Edited" {
		t.Errorf("b got %+v", fr)
	}
	a.expectNone()

	a.send("pusher:ping", map[string]any{})
	if fr := a.next(); fr.Event != "pusher:pong" {
		t.Errorf("ping = %+v", fr)
	}
	a.send("pusher:unsubscribe", map[string]string{"channel": "news"})
	time.Sleep(50 * time.Millisecond)
	f.s.Publish(context.Background(), []string{"news"}, "After", "x")
	a.expectNone()

	if bad := f.dial("wrong-key"); bad.first.Event != "pusher:error" {
		t.Errorf("unknown key = %+v", bad.first)
	}
	if f.s.Connections() < 2 {
		t.Errorf("connections = %d", f.s.Connections())
	}
}

type OrderShipped struct {
	OrderID int64 `json:"order_id"`
}

func (e OrderShipped) BroadcastOn() []string {
	return []string{fmt.Sprintf("private-orders.%d", e.OrderID/100)}
}

func TestPrivateChannels(t *testing.T) {
	f := newFixture(t, Config{})
	s := f.dial("key")
	// Without a valid signature the subscription is refused.
	s.send("pusher:subscribe", map[string]string{"channel": "private-orders.1", "auth": "key:forged"})
	if fr := s.next(); fr.Event != "pusher:subscription_error" {
		t.Fatalf("forged auth = %+v", fr)
	}
	if out := f.authorize(s, f.bob, "private-orders.1"); out["status"] != float64(403) {
		t.Errorf("bob on ann's orders = %v", out)
	}
	if out := f.authorize(s, f.ann, "private-unknown.1"); out["status"] != float64(403) {
		t.Errorf("a channel without a rule = %v", out)
	}
	out := f.authorize(s, f.ann, "private-orders.1")
	if out["status"] != float64(200) || !strings.HasPrefix(out["auth"].(string), "key:") {
		t.Fatalf("ann = %v", out)
	}
	// A signature is bound to the socket that asked for it.
	other := f.dial("key")
	other.send("pusher:subscribe", map[string]string{"channel": "private-orders.1", "auth": out["auth"].(string)})
	if fr := other.next(); fr.Event != "pusher:subscription_error" {
		t.Errorf("stolen signature = %+v", fr)
	}
	s.send("pusher:subscribe", map[string]string{"channel": "private-orders.1", "auth": out["auth"].(string)})
	if fr := s.next(); fr.Event != "pusher_internal:subscription_succeeded" {
		t.Fatalf("subscribe = %+v", fr)
	}
	if err := f.s.Event(context.Background(), OrderShipped{OrderID: 123}); err != nil {
		t.Fatal(err)
	}
	if fr := s.next(); fr.Event != "OrderShipped" || dataMap(t, fr.Data)["order_id"] != float64(123) {
		t.Errorf("event = %+v", fr)
	}
}

func TestPresenceAndWhispers(t *testing.T) {
	f := newFixture(t, Config{ClientEvents: true})
	join := func(u *user) *sock {
		s := f.dial("key")
		out := f.authorize(s, u, "presence-chat.lobby")
		s.send("pusher:subscribe", map[string]string{"channel": "presence-chat.lobby", "auth": out["auth"].(string), "channel_data": out["channel_data"].(string)})
		return s
	}
	a := join(f.ann)
	fr := a.next()
	pres := dataMap(t, fr.Data)["presence"].(map[string]any)
	if fr.Event != "pusher_internal:subscription_succeeded" || pres["count"] != float64(1) {
		t.Fatalf("ann joined = %+v", fr)
	}
	b := join(f.bob)
	pres = dataMap(t, b.next().Data)["presence"].(map[string]any)
	if pres["count"] != float64(2) || pres["hash"].(map[string]any)["1"].(map[string]any)["name"] != "Ann" {
		t.Errorf("bob sees %v", pres)
	}
	if fr := a.next(); fr.Event != "pusher_internal:member_added" || dataMap(t, fr.Data)["user_id"] != "2" {
		t.Errorf("ann sees %+v", fr)
	}
	// A second tab of Bob doesn't announce him again.
	b2 := join(f.bob)
	b2.next()
	a.expectNone()

	// Whispers reach the others, not the sender.
	a.send("client-typing", map[string]string{"name": "Ann"}, "presence-chat.lobby")
	if fr := b.next(); fr.Event != "client-typing" || dataMap(t, fr.Data)["name"] != "Ann" {
		t.Errorf("whisper = %+v", fr)
	}
	b2.next()
	a.expectNone()

	if out := f.authorize(a, f.ann, "presence-chat.vip"); out["status"] != float64(403) {
		t.Errorf("vip room = %v", out)
	}
	// Bob leaves when his last tab closes.
	b.ws.Close(1000, "")
	a.expectNone()
	b2.ws.Close(1000, "")
	if fr := a.next(); fr.Event != "pusher_internal:member_removed" || dataMap(t, fr.Data)["user_id"] != "2" {
		t.Errorf("leave = %+v", fr)
	}
	if m, _ := f.s.presence.Members(context.Background(), "presence-chat.lobby"); len(m) != 1 {
		t.Errorf("members = %v", m)
	}
}

func TestClientEventRules(t *testing.T) {
	f := newFixture(t, Config{}) // client events off
	s := f.dial("key")
	s.send("client-x", map[string]any{}, "private-orders.1")
	if fr := s.next(); fr.Event != "pusher:error" {
		t.Errorf("disabled whisper = %+v", fr)
	}
	f2 := newFixture(t, Config{AppID: "a", Key: "k2", Secret: "s", ClientEvents: true})
	s2 := f2.dial("k2")
	s2.send("pusher:subscribe", map[string]string{"channel": "news"})
	s2.next()
	s2.send("client-x", map[string]any{}, "news")
	if fr := s2.next(); fr.Event != "pusher:error" {
		t.Errorf("whisper on a public channel = %+v", fr)
	}
	s2.send("client-x", map[string]any{}, "private-orders.1")
	if fr := s2.next(); fr.Event != "pusher:error" {
		t.Errorf("whisper without subscribing = %+v", fr)
	}
}

func TestSSEAndRESTAPI(t *testing.T) {
	f := newFixture(t, Config{})
	req, _ := nethttp.NewRequest("GET", f.srv.URL+"/broadcasting/sse?channels=news,private-orders.1", nil)
	req.Header.Set("Authorization", "Bearer "+f.token(f.ann))
	resp, err := nethttp.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("sse = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 20)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	waitFor := func(prefix string) string {
		t.Helper()
		for {
			select {
			case l := <-lines:
				if strings.HasPrefix(l, prefix) {
					return l
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("no %q line", prefix)
			}
		}
	}
	waitFor("retry:")

	// Publish through the REST API, as a Pusher server library would.
	body := []byte(`{"name":"OrderShipped","channels":["private-orders.1"],"data":"{\"order_id\":1}"}`)
	q := f.s.SignREST("POST", "/apps/app/events", body, time.Now())
	post := func(q string) int {
		resp, err := nethttp.Post(f.srv.URL+"/apps/app/events?"+q, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(q.Encode()); code != 200 {
		t.Fatalf("REST publish = %d", code)
	}
	if l := waitFor("event:"); l != "event: OrderShipped" {
		t.Errorf("sse event = %q", l)
	}
	if l := waitFor("data:"); l != `data: {"channel":"private-orders.1","data":{"order_id":1}}` {
		t.Errorf("sse data = %q", l)
	}
	q.Set("auth_signature", "forged")
	if code := post(q.Encode()); code != 401 {
		t.Errorf("forged REST call = %d", code)
	}

	// Private channels need a user who may join them.
	req, _ = nethttp.NewRequest("GET", f.srv.URL+"/broadcasting/sse?channels=private-orders.1", nil)
	req.Header.Set("Authorization", "Bearer "+f.token(f.bob))
	if resp, _ := nethttp.DefaultClient.Do(req); resp.StatusCode != 403 {
		t.Errorf("bob's sse = %d", resp.StatusCode)
	}
	if resp, _ := nethttp.Get(f.srv.URL + "/broadcasting/client.js"); resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("client.js = %d", resp.StatusCode)
	}
}

func TestRedisBusAndPresence(t *testing.T) {
	url := os.Getenv("COGWHEEL_TEST_REDIS")
	if url == "" {
		t.Skip("set COGWHEEL_TEST_REDIS to run against Redis")
	}
	c := redis.MustNew(redis.Config{URL: url})
	defer c.Close()
	conn := func() (*redis.Client, error) { return c, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Two servers, as on two machines, sharing Redis (and the users).
	base := newFixture(t, Config{})
	var servers []*fixture
	for range 2 {
		f := *base
		f.addServer(Config{})
		f.s.UseBus(NewRedisBus(f.s, conn, "bctest:"))
		f.s.UsePresence(NewRedisPresence(conn, "bctest:"))
		go f.s.Run(ctx)
		servers = append(servers, &f)
	}
	_ = servers[0].s.presence.(*RedisPresence).Clear(ctx, "presence-chat.lobby")
	time.Sleep(200 * time.Millisecond) // let the subscriptions start
	a := servers[0].dial("key")
	b := servers[1].dial("key")
	b.send("pusher:subscribe", map[string]string{"channel": "news"})
	b.next()
	// Published on server A, delivered by server B.
	if err := servers[0].s.Publish(ctx, []string{"news"}, "Hello", "from A"); err != nil {
		t.Fatal(err)
	}
	if fr := b.next(); fr.Event != "Hello" {
		t.Errorf("cross-server event = %+v", fr)
	}
	// Presence: Ann on A, Bob on B see each other.
	out := servers[0].authorize(a, servers[0].ann, "presence-chat.lobby")
	a.send("pusher:subscribe", map[string]string{"channel": "presence-chat.lobby", "auth": out["auth"].(string), "channel_data": out["channel_data"].(string)})
	a.next()
	out = servers[1].authorize(b, servers[1].bob, "presence-chat.lobby")
	b.send("pusher:subscribe", map[string]string{"channel": "presence-chat.lobby", "auth": out["auth"].(string), "channel_data": out["channel_data"].(string)})
	pres := dataMap(t, b.next().Data)["presence"].(map[string]any)
	if pres["count"] != float64(2) {
		t.Errorf("bob on B sees %v", pres)
	}
	if fr := a.next(); fr.Event != "pusher_internal:member_added" {
		t.Errorf("ann on A sees %+v", fr)
	}
}

// TestJavaScriptClient runs client.js in Node against a real server.
func TestJavaScriptClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := newFixture(t, Config{ClientEvents: true})
	script := `
console.log("started");
const CogwheelEcho = require(process.argv[2]);
const out = (s) => console.log(s);
const echo = new CogwheelEcho({ key: "key", host: process.argv[3], authHeaders: { Authorization: "Bearer " + process.argv[4] } });
let ready = 0;
const done = () => { if (++ready === 3) out("READY"); };
echo.channel("news").listen("PostPublished", (p) => out("news " + p.title)).whenSubscribed(done);
echo.private("orders.1").listen("OrderShipped", (o) => out("order " + o.order_id)).whenSubscribed(done);
echo.private("orders.2").error((e) => out("denied " + e.status));
echo.join("chat.lobby").here((m) => { out("here " + m.map((x) => x.info.name).join(",")); done(); })
  .joining((m) => out("joining " + m.info.name)).leaving((m) => out("leaving " + m.id))
  .listenForWhisper("typing", (d) => out("whisper " + d.name));
setTimeout(() => process.exit(0), 40000);
`
	dir := t.TempDir()
	os.WriteFile(dir+"/run.js", []byte(script), 0o600)
	wd, _ := os.Getwd()
	cmd := exec.Command(node, dir+"/run.js", wd+"/client.js", strings.TrimPrefix(f.srv.URL, "http://"), f.token(f.ann))
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var mu sync.Mutex
	var got []string
	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			mu.Lock()
			got = append(got, sc.Text())
			mu.Unlock()
			if sc.Text() == "READY" {
				close(ready)
			}
		}
	}()
	// Generous: starting node on a loaded CI machine (Windows, -race) can
	// take several seconds.
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		mu.Lock()
		if len(got) == 0 {
			t.Fatal("node printed nothing in 30s: it didn't start")
		}
		t.Fatalf("the client never became ready: %v", got)
	}
	ctx := context.Background()
	f.s.Publish(ctx, []string{"news"}, "PostPublished", map[string]string{"title": "Hello"})
	f.s.Publish(ctx, []string{"private-orders.1"}, "OrderShipped", map[string]int{"order_id": 42})
	// Bob joins the lobby, whispers, and leaves.
	bob := f.dial("key")
	out := f.authorize(bob, f.bob, "presence-chat.lobby")
	bob.send("pusher:subscribe", map[string]string{"channel": "presence-chat.lobby", "auth": out["auth"].(string), "channel_data": out["channel_data"].(string)})
	bob.next()
	bob.send("client-typing", map[string]string{"name": "Bob"}, "presence-chat.lobby")
	time.Sleep(200 * time.Millisecond)
	bob.ws.Close(1000, "")

	want := []string{"here Ann", "denied 403", "news Hello", "order 42", "joining Bob", "whisper Bob", "leaving 2"}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		all := strings.Join(got, "\n")
		mu.Unlock()
		missing := 0
		for _, w := range want {
			if !strings.Contains(all, w) {
				missing++
			}
		}
		if missing == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Errorf("the JavaScript client printed:\n%s\nwant lines: %v", strings.Join(got, "\n"), want)
}

func TestMembersAreNeverAnnouncedTwice(t *testing.T) {
	f := newFixture(t, Config{})
	join := func(u *user) *sock {
		s := f.dial("key")
		out := f.authorize(s, u, "presence-chat.lobby")
		s.send("pusher:subscribe", map[string]string{"channel": "presence-chat.lobby", "auth": out["auth"].(string), "channel_data": out["channel_data"].(string)})
		s.next() // subscription_succeeded, with the members so far
		return s
	}
	a := join(f.ann)
	b := join(f.bob)
	a.next() // Bob joined
	ctx := context.Background()

	// Ann's join, arriving late (as it can through Redis from another server):
	// Bob's member list already had her.
	_ = f.s.Publish(ctx, []string{"presence-chat.lobby"}, "pusher_internal:member_added", Member{UserID: "1"})
	// Someone neither of them saw, leaving.
	_ = f.s.Publish(ctx, []string{"presence-chat.lobby"}, "pusher_internal:member_removed", Member{UserID: "9"})
	a.expectNone()
	b.expectNone()

	// A real newcomer reaches both, once.
	_ = f.s.Publish(ctx, []string{"presence-chat.lobby"}, "pusher_internal:member_added", Member{UserID: "3"})
	_ = f.s.Publish(ctx, []string{"presence-chat.lobby"}, "pusher_internal:member_added", Member{UserID: "3"})
	for _, s := range []*sock{a, b} {
		if fr := s.next(); fr.Event != "pusher_internal:member_added" || dataMap(t, fr.Data)["user_id"] != "3" {
			t.Errorf("newcomer = %+v", fr)
		}
		s.expectNone()
	}
}
