package websocket

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	thttp "github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/http/middleware"
)

func TestAcceptKey(t *testing.T) {
	// The example from RFC 6455, section 1.3.
	if got := acceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("accept = %s", got)
	}
}

// echoServer serves /ws through the framework's router, behind gzip, so the
// upgrade is tested through the real middleware stack.
func echoServer(t *testing.T, opts *UpgradeOptions, onConn func(*Conn)) *httptest.Server {
	t.Helper()
	r := thttp.NewRouter()
	r.Use(middleware.Gzip())
	r.Get("/ws", func(c *thttp.Context) error {
		conn, err := Upgrade(c.Response(), c.Request(), opts)
		if err != nil {
			return err
		}
		if onConn != nil {
			onConn(conn)
			return nil
		}
		defer conn.Close(CloseNormal, "")
		for {
			kind, msg, err := conn.ReadMessage()
			if err != nil {
				return nil
			}
			if err := conn.WriteMessage(kind, msg); err != nil {
				return nil
			}
		}
	})
	r.Build()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server) string { return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws" }

func TestEcho(t *testing.T) {
	srv := echoServer(t, &UpgradeOptions{Subprotocols: []string{"chat.v2", "chat.v1"}, ReadLimit: 1 << 20}, nil)
	h := http.Header{"Sec-WebSocket-Protocol": {"chat.v1, chat.v2"}}
	c, resp, err := Dial(context.Background(), wsURL(srv), h)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(CloseNormal, "")
	if resp.StatusCode != 101 || c.Subprotocol() != "chat.v2" {
		t.Errorf("status %d, subprotocol %q", resp.StatusCode, c.Subprotocol())
	}
	for _, msg := range []string{"hello", "", strings.Repeat("x", 200), strings.Repeat("y", 70000)} {
		if err := c.WriteText(msg); err != nil {
			t.Fatal(err)
		}
		kind, got, err := c.ReadMessage()
		if err != nil || kind != TextMessage || string(got) != msg {
			t.Fatalf("echo of %d bytes: kind %d, %d bytes, %v", len(msg), kind, len(got), err)
		}
	}
	if err := c.WriteMessage(BinaryMessage, []byte{0, 1, 2, 255}); err != nil {
		t.Fatal(err)
	}
	if kind, got, _ := c.ReadMessage(); kind != BinaryMessage || len(got) != 4 || got[3] != 255 {
		t.Errorf("binary echo = %d %v", kind, got)
	}
	if err := c.WriteJSON(map[string]int{"n": 7}); err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	if err := c.ReadJSON(&v); err != nil || v["n"] != 7 {
		t.Errorf("json echo = %v %v", v, err)
	}
	// A ping is answered without disturbing the message stream.
	if err := c.Ping([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	c.WriteText("after ping")
	if _, got, _ := c.ReadMessage(); string(got) != "after ping" {
		t.Errorf("after ping = %q", got)
	}
}

func TestCloseHandshake(t *testing.T) {
	got := make(chan error, 1)
	srv := echoServer(t, nil, func(conn *Conn) {
		_, _, err := conn.ReadMessage()
		got <- err
	})
	c, _, err := Dial(context.Background(), wsURL(srv), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Close(CloseGoingAway, "bye")
	select {
	case err := <-got:
		var ce *CloseError
		if !errors.As(err, &ce) || ce.Code != CloseGoingAway || ce.Reason != "bye" || !IsClose(err) {
			t.Errorf("server saw %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server never saw the close")
	}
	if err := c.WriteText("x"); !errors.Is(err, ErrClosed) {
		t.Errorf("write after close = %v", err)
	}
}

func TestConcurrentWrites(t *testing.T) {
	srv := echoServer(t, nil, func(conn *Conn) {
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				conn.WriteText(strings.Repeat(string(rune('a'+i)), 1000))
			}()
		}
		wg.Wait()
		conn.Close(CloseNormal, "")
	})
	c, _, err := Dial(context.Background(), wsURL(srv), nil)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for {
		_, msg, err := c.ReadMessage()
		if err != nil {
			break
		}
		if len(msg) != 1000 || strings.Count(string(msg), string(msg[0])) != 1000 {
			t.Fatal("interleaved frames")
		}
		n++
	}
	if n != 20 {
		t.Errorf("%d messages", n)
	}
}

// raw opens a TCP connection, does the handshake by hand and returns it.
func raw(t *testing.T, srv *httptest.Server) (net.Conn, *bufio.Reader) {
	t.Helper()
	nc, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	nc.Write([]byte("GET /ws HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\nSec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\n\r\n"))
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("handshake: %v %v", resp, err)
	}
	return nc, br
}

// clientFrame builds a frame; masked as clients must unless mask is false.
func clientFrame(fin bool, op byte, payload []byte, mask bool) []byte {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	out := []byte{b0}
	m := byte(0)
	if mask {
		m = 0x80
	}
	switch n := len(payload); {
	case n <= 125:
		out = append(out, m|byte(n))
	default:
		out = append(out, m|126, byte(n>>8), byte(n))
	}
	if !mask {
		return append(out, payload...)
	}
	key := []byte{1, 2, 3, 4}
	out = append(out, key...)
	for i, c := range payload {
		out = append(out, c^key[i%4])
	}
	return out
}

func readServerFrame(t *testing.T, br *bufio.Reader) (byte, []byte) {
	t.Helper()
	h := make([]byte, 2)
	if _, err := br.Read(h[:1]); err != nil {
		t.Fatal(err)
	}
	br.Read(h[1:])
	n := int(h[1] & 0x7F)
	if n == 126 {
		var b [2]byte
		br.Read(b[:])
		n = int(binary.BigEndian.Uint16(b[:]))
	}
	p := make([]byte, n)
	for read := 0; read < n; {
		m, err := br.Read(p[read:])
		if err != nil {
			t.Fatal(err)
		}
		read += m
	}
	return h[0] & 0x0F, p
}

func closeCode(p []byte) int {
	if len(p) < 2 {
		return 0
	}
	return int(binary.BigEndian.Uint16(p))
}

func TestFragmentsAndControlFrames(t *testing.T) {
	srv := echoServer(t, nil, nil)
	nc, br := raw(t, srv)
	// "Hel" + ping + "lo": control frames may arrive between fragments.
	nc.Write(clientFrame(false, opText, []byte("Hel"), true))
	nc.Write(clientFrame(true, opPing, []byte("p"), true))
	nc.Write(clientFrame(true, opContinuation, []byte("lo"), true))
	if op, p := readServerFrame(t, br); op != opPong || string(p) != "p" {
		t.Fatalf("expected pong, got %d %q", op, p)
	}
	if op, p := readServerFrame(t, br); op != opText || string(p) != "Hello" {
		t.Fatalf("fragmented echo = %d %q", op, p)
	}
}

func TestProtocolErrors(t *testing.T) {
	cases := map[string]struct {
		frames [][]byte
		code   int
	}{
		"unmasked client frame": {[][]byte{clientFrame(true, opText, []byte("x"), false)}, CloseProtocolError},
		"reserved bits":         {[][]byte{append([]byte{0xC1}, clientFrame(true, opText, []byte("x"), true)[1:]...)}, CloseProtocolError},
		"invalid UTF-8":         {[][]byte{clientFrame(true, opText, []byte{0xff, 0xfe}, true)}, CloseInvalidPayload},
		"unknown opcode":        {[][]byte{clientFrame(true, 3, nil, true)}, CloseProtocolError},
		"lone continuation":     {[][]byte{clientFrame(true, opContinuation, []byte("x"), true)}, CloseProtocolError},
		"fragmented ping":       {[][]byte{clientFrame(false, opPing, nil, true)}, CloseProtocolError},
		"too big":               {[][]byte{clientFrame(true, opBinary, make([]byte, 300), true)}, CloseTooBig},
		"bad close code":        {[][]byte{clientFrame(true, opClose, []byte{0x03, 0xE8 + 4}, true)}, CloseProtocolError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := echoServer(t, &UpgradeOptions{ReadLimit: 256}, nil)
			nc, br := raw(t, srv)
			for _, f := range tc.frames {
				nc.Write(f)
			}
			op, p := readServerFrame(t, br)
			if op != opClose || closeCode(p) != tc.code {
				t.Errorf("got op %d code %d, want close %d", op, closeCode(p), tc.code)
			}
		})
	}
}

func TestHandshakeChecks(t *testing.T) {
	srv := echoServer(t, &UpgradeOptions{Origins: []string{"app.example.com", "*.trusted.test"}}, nil)
	try := func(method string, headers map[string]string) int {
		req, _ := http.NewRequest(method, srv.URL+"/ws", nil)
		for k, v := range map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Version": "13",
			"Sec-WebSocket-Key": base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))} {
			req.Header.Set(k, v)
		}
		for k, v := range headers {
			if v == "" {
				req.Header.Del(k)
			} else {
				req.Header.Set(k, v)
			}
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for name, c := range map[string]struct {
		headers map[string]string
		want    int
	}{
		"allowed origin":  {map[string]string{"Origin": "https://app.example.com"}, 101},
		"wildcard origin": {map[string]string{"Origin": "https://eu.trusted.test"}, 101},
		"foreign origin":  {map[string]string{"Origin": "https://evil.test"}, 403},
		"no origin":       {nil, 101},
		"old version":     {map[string]string{"Sec-WebSocket-Version": "8"}, 426},
		"bad key":         {map[string]string{"Sec-WebSocket-Key": "short"}, 400},
		"not an upgrade":  {map[string]string{"Upgrade": ""}, 400},
	} {
		if got := try("GET", c.headers); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	// By default only the request's own host may connect.
	plain := echoServer(t, nil, nil)
	req, _ := http.NewRequest("GET", plain.URL+"/ws", nil)
	if originAllowed(req, nil) != true {
		t.Error("no Origin header should pass")
	}
	req.Header.Set("Origin", "https://evil.test")
	if originAllowed(req, nil) {
		t.Error("a foreign origin passed the default check")
	}
	req.Header.Set("Origin", "http://"+req.Host)
	if !originAllowed(req, nil) {
		t.Error("the same host should pass")
	}
	if _, _, err := Dial(context.Background(), "http://x", nil); err == nil {
		t.Error("Dial needs ws or wss")
	}
}
