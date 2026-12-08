package authz_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/authz"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/http"
)

type user struct {
	id    int64
	admin bool
	mod   bool
}

func (u *user) AuthID() any          { return u.id }
func (u *user) AuthPassword() string { return "" }

type post struct {
	authorID int64
	locked   bool
}

type comment struct{ authorID int64 }

type postPolicy struct{}

func (postPolicy) ViewAny(ctx context.Context, u *user) bool         { return true }
func (postPolicy) Create(ctx context.Context, u *user) bool          { return u.id != 3 }
func (postPolicy) Update(ctx context.Context, u *user, p *post) bool { return p.authorID == u.id }
func (postPolicy) Delete(ctx context.Context, u *user, p *post) error {
	if p.locked {
		return authz.Forbidden("Locked posts can't be deleted.")
	}
	if p.authorID != u.id {
		return authz.NotFound()
	}
	return nil
}
func (postPolicy) ForceDelete(ctx context.Context, u *user, p *post) bool { return false }
func (postPolicy) Before(ctx context.Context, u auth.Authenticatable, ability string) authz.Result {
	if u.(*user).mod && ability != "force-delete" {
		return authz.Allow
	}
	return authz.Next
}

func message(err error) string {
	var he *http.HTTPError
	if errors.As(err, &he) {
		return he.Message
	}
	return fmt.Sprint(err)
}

func newGate() *authz.Gate {
	g := authz.New()
	g.RegisterPolicy((*post)(nil), postPolicy{})
	g.Define("view-reports", func(ctx context.Context, u *user) bool { return u.admin })
	g.Define("edit-comment", func(ctx context.Context, u *user, c *comment) bool { return c.authorID == u.id })
	g.Define("transfer", func(ctx context.Context, u *user, amount int, to string) error {
		if amount > 100 {
			return authz.Forbidden("Too much.")
		}
		return nil
	})
	return g
}

func TestGates(t *testing.T) {
	g := newGate()
	ctx := context.Background()
	ann, admin := &user{id: 1}, &user{id: 2, admin: true}

	if g.Allows(ctx, ann, "view-reports") || !g.Allows(ctx, admin, "view-reports") {
		t.Error("view-reports")
	}
	if !g.Allows(ctx, ann, "edit-comment", &comment{authorID: 1}) || g.Allows(ctx, ann, "edit-comment", &comment{authorID: 2}) {
		t.Error("edit-comment")
	}
	if g.Allows(ctx, ann, "undefined-ability") {
		t.Error("undefined abilities must be denied")
	}
	if g.Allows(ctx, nil, "view-reports") || g.Allows(ctx, (*user)(nil), "view-reports") {
		t.Error("guests must be denied")
	}
	if err := g.Inspect(ctx, ann, "transfer", 500, "bob"); message(err) != "Too much." {
		t.Errorf("transfer denial = %v", err)
	}
	if err := g.Inspect(ctx, ann, "transfer", 5, "bob"); err != nil {
		t.Errorf("transfer = %v", err)
	}
	// Wrong arguments are bugs, reported as such rather than as a denial.
	if err := g.Inspect(ctx, ann, "transfer", "5", "bob"); err == nil || !strings.Contains(err.Error(), "argument 1 is string, want int") {
		t.Errorf("bad argument err = %v", err)
	}
	if err := g.Inspect(ctx, ann, "edit-comment"); err == nil || !strings.Contains(err.Error(), "takes 1 argument") {
		t.Errorf("missing argument err = %v", err)
	}
	if g.Allows(ctx, ann, "edit-comment", nil) {
		t.Error("nil comment shouldn't be allowed")
	}
}

func TestPolicies(t *testing.T) {
	g := newGate()
	ctx := context.Background()
	ann, bob, guest, mod := &user{id: 1}, &user{id: 2}, &user{id: 3}, &user{id: 4, mod: true}
	mine := &post{authorID: 1}

	if !g.Allows(ctx, ann, "update", mine) || g.Allows(ctx, bob, "update", mine) {
		t.Error("update")
	}
	// Abilities without a model take a typed nil.
	if !g.Allows(ctx, ann, "create", (*post)(nil)) || g.Allows(ctx, guest, "create", (*post)(nil)) {
		t.Error("create")
	}
	if !g.Allows(ctx, ann, "view-any", (*post)(nil)) || !g.Allows(ctx, ann, "viewAny", (*post)(nil)) {
		t.Error("view-any / viewAny")
	}
	// A value works as well as a pointer.
	if !g.Allows(ctx, ann, "create", post{}) {
		t.Error("policy lookup by value type")
	}
	var he *http.HTTPError
	if err := g.Inspect(ctx, bob, "delete", mine); !errors.As(err, &he) || he.Code != 404 {
		t.Errorf("delete by someone else = %v", err)
	}
	if err := g.Inspect(ctx, ann, "delete", &post{authorID: 1, locked: true}); message(err) != "Locked posts can't be deleted." {
		t.Errorf("locked delete = %v", err)
	}
	if g.Allows(ctx, ann, "publish", mine) {
		t.Error("missing policy method should deny")
	}
	// The policy's Before lets moderators through, except where it abstains.
	if !g.Allows(ctx, mod, "update", mine) || g.Allows(ctx, mod, "force-delete", mine) {
		t.Error("policy Before")
	}

	// Gate-wide Before hooks run first.
	g.Before(func(ctx context.Context, u auth.Authenticatable, ability string, args ...any) authz.Result {
		if u.(*user).admin {
			return authz.Allow
		}
		if ability == "update" && len(args) > 0 && args[0].(*post).locked {
			return authz.Deny
		}
		return authz.Next
	})
	if !g.Allows(ctx, &user{id: 9, admin: true}, "force-delete", mine) {
		t.Error("admin Before")
	}
	if g.Allows(ctx, ann, "update", &post{authorID: 1, locked: true}) {
		t.Error("Before deny")
	}
}

func TestPolicyShapeErrors(t *testing.T) {
	g := authz.New()
	defer func() {
		if recover() == nil {
			t.Error("Define with a non-function should panic")
		}
	}()
	g.Define("x", 42)
}

type jwtUsers map[int64]*user

func (p jwtUsers) ByID(_ context.Context, id any) (auth.Authenticatable, error) {
	n, _ := strconv.ParseInt(fmt.Sprint(id), 10, 64)
	if u, ok := p[n]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}

func (p jwtUsers) ByLogin(context.Context, string) (auth.Authenticatable, error) {
	return nil, auth.ErrUserNotFound
}
func (p jwtUsers) Save(context.Context, auth.Authenticatable, ...string) error { return nil }

func TestRequestHelpers(t *testing.T) {
	g := newGate()
	authz.Use(g)
	t.Cleanup(func() { authz.Use(nil) })
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	enc, _ := crypt.New(key)
	users := jwtUsers{1: {id: 1}, 2: {id: 2, admin: true}}
	m, err := auth.NewManager(auth.Options{Provider: users, Encrypter: enc})
	if err != nil {
		t.Fatal(err)
	}
	auth.Use(m)
	t.Cleanup(func() { auth.Use(nil) })

	r := http.NewRouter()
	api := r.Middleware(auth.Authenticate("jwt"))
	api.Middleware(authz.Can("view-reports")).Get("/reports", func(c *http.Context) error { return c.String(200, "reports") })
	api.Put("/posts/{author}", func(c *http.Context) error {
		author, _ := c.ParamInt("author")
		p := &post{authorID: int64(author)}
		if err := authz.Authorize(c, "update", p); err != nil {
			return err
		}
		data := map[string]any{}
		auth.ViewComposer()(c, data)
		return c.String(200, "updated "+map[bool]string{true: "can-delete", false: "cannot-delete"}[data["auth"].(auth.View).Can("delete", p)])
	})
	r.Middleware(authz.Can("view-reports")).Get("/public-reports", func(c *http.Context) error { return nil })
	r.Build()
	srv := httptest.NewServer(r)
	defer srv.Close()

	call := func(method, path string, u *user) (int, string) {
		req, _ := nethttp.NewRequest(method, srv.URL+path, nil)
		req.Header.Set("Accept", "application/json")
		if u != nil {
			tok, _ := m.IssueJWT(u)
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := nethttp.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := call("GET", "/reports", users[1]); code != 403 {
		t.Errorf("reports for ann = %d", code)
	}
	if code, body := call("GET", "/reports", users[2]); code != 200 || body != "reports" {
		t.Errorf("reports for admin = %d %s", code, body)
	}
	if code, _ := call("GET", "/public-reports", nil); code != 401 {
		t.Errorf("guest = %d, want 401", code)
	}
	if code, body := call("PUT", "/posts/1", users[1]); code != 200 || body != "updated can-delete" {
		t.Errorf("own post = %d %s", code, body)
	}
	if code, body := call("PUT", "/posts/2", users[1]); code != 403 || !strings.Contains(body, "This action is unauthorized.") {
		t.Errorf("someone else's post = %d %s", code, body)
	}
	if !authz.ForUser(users[2]).Allows(context.Background(), "view-reports") || authz.ForUser(users[1]).Allows(context.Background(), "view-reports") {
		t.Error("ForUser")
	}
}
