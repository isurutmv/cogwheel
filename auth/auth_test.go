package auth_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/hash"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
)

type user struct {
	id       int64
	email    string
	pass     string
	remember string
	verified bool
}

func (u *user) AuthID() any                   { return u.id }
func (u *user) AuthPassword() string          { return u.pass }
func (u *user) SetAuthPassword(h string)      { u.pass = h }
func (u *user) AuthRememberToken() string     { return u.remember }
func (u *user) SetAuthRememberToken(t string) { u.remember = t }
func (u *user) AuthEmail() string             { return u.email }
func (u *user) AuthEmailVerified() bool       { return u.verified }
func (u *user) MarkAuthEmailVerified()        { u.verified = true }

type provider struct {
	mu    sync.Mutex
	users map[int64]*user
	saves []string
}

func (p *provider) ByID(_ context.Context, id any) (auth.Authenticatable, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var n int64
	switch v := id.(type) {
	case int64:
		n = v
	case float64:
		n = int64(v)
	case string:
		fmt.Sscan(v, &n)
	}
	if u, ok := p.users[n]; ok {
		cp := *u
		return &cp, nil
	}
	return nil, auth.ErrUserNotFound
}

func (p *provider) ByLogin(_ context.Context, login string) (auth.Authenticatable, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, u := range p.users {
		if u.email == login {
			cp := *u
			return &cp, nil
		}
	}
	return nil, auth.ErrUserNotFound
}

func (p *provider) Save(_ context.Context, a auth.Authenticatable, fields ...string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	u := a.(*user)
	cp := *u
	p.users[u.id] = &cp
	p.saves = append(p.saves, fields...)
	return nil
}

type fixture struct {
	t     *testing.T
	m     *auth.Manager
	prov  *provider
	srv   *httptest.Server
	links []string
}

type notifier struct{ f *fixture }

func (n notifier) PasswordResetLink(_ context.Context, _ auth.Authenticatable, l string) error {
	n.f.links = append(n.f.links, l)
	return nil
}
func (n notifier) VerificationLink(_ context.Context, _ auth.Authenticatable, l string) error {
	n.f.links = append(n.f.links, l)
	return nil
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	enc, _ := crypt.New(k)
	hasher, _ := hash.New(hash.Config{Iterations: 1000})
	pw, _ := hasher.Make("secret")
	f := &fixture{t: t, prov: &provider{users: map[int64]*user{
		1: {id: 1, email: "ann@example.com", pass: pw},
		2: {id: 2, email: "bob@example.com", pass: pw, verified: true},
	}}}
	r := http.NewRouter()
	m, err := auth.NewManager(auth.Options{Provider: f.prov, Hasher: hasher, Encrypter: enc, Router: r, Notifier: notifier{f}, BaseURL: "https://app.test"})
	if err != nil {
		t.Fatal(err)
	}
	auth.Use(m)
	t.Cleanup(func() { auth.Use(nil) })
	f.m = m
	sessions, _ := session.NewManager(session.Config{Driver: "memory"})
	r.Use(sessions.Middleware())
	r.Get("/login", func(c *http.Context) error { return c.String(200, "login page") }).Name("login")
	r.Post("/login", func(c *http.Context) error {
		ok, err := auth.Attempt(c, c.Form("email"), c.Form("password"), c.Form("remember") == "1")
		if err != nil {
			return err
		}
		if !ok {
			return c.String(422, "bad credentials")
		}
		return auth.Intended(c, "/home")
	})
	r.Post("/logout", func(c *http.Context) error {
		if err := auth.Logout(c); err != nil {
			return err
		}
		return c.String(200, "bye")
	})
	r.Get("/me", func(c *http.Context) error {
		if u := auth.User[*user](c); u != nil {
			return c.String(200, u.email)
		}
		return c.String(200, "guest")
	})
	r.Middleware(auth.Authenticate()).Get("/dashboard", func(c *http.Context) error {
		return c.String(200, fmt.Sprint("dashboard ", auth.ID(c)))
	})
	r.Middleware(auth.Guest()).Get("/register", func(c *http.Context) error { return c.String(200, "register") })
	r.Middleware(auth.Authenticate(), auth.Verified()).Get("/billing", func(c *http.Context) error { return c.String(200, "billing") })
	r.Get("/email/verify", func(c *http.Context) error { return c.String(200, "please verify") }).Name("verification.notice")
	r.Middleware(m.Signer().Middleware(), auth.Authenticate()).Get("/email/verify/{id}/{hash}", func(c *http.Context) error {
		if err := m.VerifyEmail(c); err != nil {
			return err
		}
		return c.String(200, "verified")
	}).Name("verification.verify")
	r.Middleware(auth.Authenticate("jwt")).Get("/api/me", func(c *http.Context) error {
		return c.JSON(200, http.Map{"id": auth.ID(c)})
	})
	r.Get("/reset/{token}", func(c *http.Context) error { return nil }).Name("password.reset")
	r.Get("/view", func(c *http.Context) error {
		data := map[string]any{}
		auth.ViewComposer()(c, data)
		v := data["auth"].(auth.View)
		return c.String(200, fmt.Sprint(v.Check(), v.Guest(), v.ID(), v.User() != nil, v.Can("edit")))
	})
	r.Build()
	f.srv = httptest.NewServer(r)
	t.Cleanup(f.srv.Close)
	return f
}

type browser struct {
	t      *testing.T
	base   string
	client *nethttp.Client
}

func (f *fixture) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: f.t, base: f.srv.URL, client: &nethttp.Client{Jar: jar,
		CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse }}}
}

func (b *browser) do(method, path string, form url.Values, headers ...string) (int, string, string) {
	b.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := nethttp.NewRequest(method, b.base+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out), resp.Header.Get("Location")
}

func (b *browser) dropSessionCookie() {
	u, _ := url.Parse(b.base)
	var keep []*nethttp.Cookie
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == "cogwheel_session" {
			c.MaxAge = -1
		}
		keep = append(keep, c)
	}
	b.client.Jar.SetCookies(u, keep)
}

func TestSessionLogin(t *testing.T) {
	f := newFixture(t)
	b := f.browser()

	// Guests are sent to the login page and back where they wanted to go.
	if code, _, loc := b.do("GET", "/dashboard", nil); code != 302 || loc != "/login" {
		t.Fatalf("guest dashboard = %d %q", code, loc)
	}
	if code, _, _ := b.do("GET", "/dashboard", nil, "Accept", "application/json"); code != 401 {
		t.Errorf("JSON guest = %d, want 401", code)
	}
	if code, body, _ := b.do("POST", "/login", url.Values{"email": {"ann@example.com"}, "password": {"nope"}}); code != 422 {
		t.Errorf("wrong password = %d %q", code, body)
	}
	if code, _, _ := b.do("POST", "/login", url.Values{"email": {"nobody@example.com"}, "password": {"secret"}}); code != 422 {
		t.Errorf("unknown user = %d", code)
	}
	code, _, loc := b.do("POST", "/login", url.Values{"email": {"ann@example.com"}, "password": {"secret"}})
	if code != 302 || loc != "/dashboard" {
		t.Fatalf("login = %d -> %q (should go to the intended page)", code, loc)
	}
	if _, body, _ := b.do("GET", "/dashboard", nil); body != "dashboard 1" {
		t.Errorf("dashboard = %q", body)
	}
	if _, body, _ := b.do("GET", "/me", nil); body != "ann@example.com" {
		t.Errorf("me = %q", body)
	}
	if _, _, loc := b.do("GET", "/register", nil); loc != "/" {
		t.Errorf("guest-only page for a user should redirect home, got %q", loc)
	}

	b.do("POST", "/logout", url.Values{})
	if _, body, _ := b.do("GET", "/me", nil); body != "guest" {
		t.Errorf("after logout = %q", body)
	}
}

func TestRememberMe(t *testing.T) {
	f := newFixture(t)
	b := f.browser()
	b.do("POST", "/login", url.Values{"email": {"ann@example.com"}, "password": {"secret"}, "remember": {"1"}})
	if f.prov.users[1].remember == "" {
		t.Fatal("remember token not stored")
	}
	// The session expires; the remember cookie logs the user back in.
	b.dropSessionCookie()
	if _, body, _ := b.do("GET", "/me", nil); body != "ann@example.com" {
		t.Fatalf("remembered login = %q", body)
	}
	// Logging out rotates the token, so the old cookie stops working everywhere.
	stolen := f.browser()
	u, _ := url.Parse(f.srv.URL)
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == "remember_web" {
			stolen.client.Jar.SetCookies(u, []*nethttp.Cookie{c})
		}
	}
	b.do("POST", "/logout", url.Values{})
	if _, body, _ := stolen.do("GET", "/me", nil); body != "guest" {
		t.Errorf("remember cookie still works after logout: %q", body)
	}
}

func TestRehashOnLogin(t *testing.T) {
	f := newFixture(t)
	weak, _ := hash.New(hash.Config{Iterations: 500})
	f.prov.users[1].pass, _ = weak.Make("secret")
	f.browser().do("POST", "/login", url.Values{"email": {"ann@example.com"}, "password": {"secret"}})
	if !strings.Contains(f.prov.users[1].pass, "i=1000$") {
		t.Errorf("password wasn't rehashed with the current cost: %s", f.prov.users[1].pass)
	}
}

func TestVerification(t *testing.T) {
	f := newFixture(t)
	b := f.browser()
	b.do("POST", "/login", url.Values{"email": {"ann@example.com"}, "password": {"secret"}})
	if _, _, loc := b.do("GET", "/billing", nil); loc != "/email/verify" {
		t.Fatalf("unverified user should see the notice, got %q", loc)
	}
	ann, _ := f.prov.ByID(context.Background(), int64(1))
	if err := f.m.SendVerificationLink(context.Background(), ann); err != nil {
		t.Fatal(err)
	}
	link := f.links[len(f.links)-1]
	if !strings.HasPrefix(link, "https://app.test/email/verify/1/") {
		t.Fatalf("link = %q", link)
	}
	path := strings.TrimPrefix(link, "https://app.test")
	if code, _, _ := b.do("GET", strings.Replace(path, "/1/", "/2/", 1), nil); code != 403 {
		t.Errorf("tampered link = %d", code)
	}
	if code, body, _ := b.do("GET", path, nil); code != 200 || body != "verified" {
		t.Fatalf("verify = %d %q", code, body)
	}
	if !f.prov.users[1].verified {
		t.Error("not saved as verified")
	}
	if _, body, _ := b.do("GET", "/billing", nil); body != "billing" {
		t.Errorf("billing after verifying = %q", body)
	}
	// Bob can't use Ann's link.
	bob := f.browser()
	bob.do("POST", "/login", url.Values{"email": {"bob@example.com"}, "password": {"secret"}})
	if code, _, _ := bob.do("GET", path, nil); code != 403 {
		t.Errorf("someone else's link = %d", code)
	}
}

func TestJWT(t *testing.T) {
	f := newFixture(t)
	bob, _ := f.prov.ByID(context.Background(), int64(2))
	token, err := f.m.IssueJWT(bob)
	if err != nil {
		t.Fatal(err)
	}
	b := f.browser()
	if code, body, _ := b.do("GET", "/api/me", nil, "Authorization", "Bearer "+token, "Accept", "application/json"); code != 200 || !strings.Contains(body, `"id":2`) {
		t.Errorf("jwt = %d %s", code, body)
	}
	parts := strings.Split(token, ".")
	bad := map[string]string{
		"tampered payload": parts[0] + "." + parts[1] + "x." + parts[2],
		"alg none":         "eyJhbGciOiJub25lIn0." + parts[1] + ".",
		"garbage":          "a.b.c",
	}
	expired, _ := f.m.IssueJWT(bob, -time.Hour)
	bad["expired"] = expired
	for name, tok := range bad {
		if code, _, _ := b.do("GET", "/api/me", nil, "Authorization", "Bearer "+tok, "Accept", "application/json"); code != 401 {
			t.Errorf("%s token = %d, want 401", name, code)
		}
	}
}

func TestViewHelpers(t *testing.T) {
	f := newFixture(t)
	b := f.browser()
	if _, body, _ := b.do("GET", "/view", nil); body != "false true <nil> false false" {
		t.Errorf("guest view = %q", body)
	}
	auth.SetAuthorizer(func(_ context.Context, u auth.Authenticatable, ability string, _ ...any) bool {
		return ability == "edit" && u.AuthID() == int64(1)
	})
	t.Cleanup(func() { auth.SetAuthorizer(nil) })
	b.do("POST", "/login", url.Values{"email": {"ann@example.com"}, "password": {"secret"}})
	if _, body, _ := b.do("GET", "/view", nil); body != "true false 1 true true" {
		t.Errorf("user view = %q", body)
	}
}
