package integration

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/hash"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/integration/models"
	"github.com/isurutmv/cogwheel/orm"
)

func createAuthTables(t *testing.T, s *schema.Builder) {
	t.Helper()
	must(t, s.Create("members", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.String("password")
		t.String("remember_token", 100).Nullable()
		t.Timestamp("email_verified_at").Nullable()
		t.Timestamps()
	}))
	must(t, s.Create("personal_access_tokens", func(t *schema.Blueprint) {
		t.ID()
		t.String("user_id", 64).Index()
		t.String("name")
		t.String("token", 64).Unique()
		t.Text("abilities").Nullable()
		t.Timestamp("last_used_at").Nullable()
		t.Timestamp("expires_at").Nullable()
		t.Timestamps()
	}))
	must(t, s.Create("password_reset_tokens", func(t *schema.Blueprint) {
		t.String("email").Primary()
		t.String("token")
		t.Timestamp("created_at").Nullable()
	}))
}

type linkCatcher struct{ links []string }

func (l *linkCatcher) PasswordResetLink(_ context.Context, _ auth.Authenticatable, link string) error {
	l.links = append(l.links, link)
	return nil
}

func (l *linkCatcher) VerificationLink(_ context.Context, _ auth.Authenticatable, link string) error {
	l.links = append(l.links, link)
	return nil
}

func authSetup(t *testing.T, ctx context.Context, db *database.DB) (*auth.Manager, *linkCatcher, *http.Router) {
	t.Helper()
	createAuthTables(t, fresh(t, ctx, db))
	orm.UseDB(db)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	enc, err := crypt.New(key)
	must(t, err)
	hasher, err := hash.New(hash.Config{Iterations: 1000})
	must(t, err)
	links := &linkCatcher{}
	r := http.NewRouter()
	m, err := auth.NewManager(auth.Options{
		Provider:  auth.ORM(models.Members.Table),
		Hasher:    hasher,
		Encrypter: enc,
		DB:        func() (*database.DB, error) { return db, nil },
		Router:    r,
		Notifier:  links,
		BaseURL:   "https://app.test",
	})
	must(t, err)
	auth.Use(m)
	t.Cleanup(func() { auth.Use(nil) })
	r.Get("/reset/{token}", func(c *http.Context) error { return nil }).Name("password.reset")
	return m, links, r
}

func newMember(t *testing.T, ctx context.Context, m *auth.Manager, email string) *models.Member {
	t.Helper()
	pw, err := hash.New(hash.Config{Iterations: 1000})
	must(t, err)
	h, _ := pw.Make("secret")
	u := &models.Member{Name: "Ann", Email: email, Password: h}
	must(t, models.Members.Save(ctx, u))
	return u
}

func TestAuthORMProvider(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		m, _, _ := authSetup(t, ctx, db)
		ann := newMember(t, ctx, m, "ann@example.com")
		p := auth.ORM(models.Members.Table)

		for _, id := range []any{ann.ID, "1", float64(1), int(1)} {
			u, err := p.ByID(ctx, id)
			if err != nil || u.(*models.Member).Email != "ann@example.com" {
				t.Errorf("ByID(%T %v) = %v, %v", id, id, u, err)
			}
		}
		for _, id := range []any{int64(99), "nope", ""} {
			if _, err := p.ByID(ctx, id); !errors.Is(err, auth.ErrUserNotFound) {
				t.Errorf("ByID(%q) err = %v", id, err)
			}
		}
		if _, err := p.ByLogin(ctx, "nobody@example.com"); !errors.Is(err, auth.ErrUserNotFound) {
			t.Errorf("unknown login err = %v", err)
		}

		u, err := m.Validate(ctx, "ann@example.com", "secret")
		if err != nil || u.AuthID() != ann.ID {
			t.Fatalf("Validate = %v, %v", u, err)
		}
		if _, err := m.Validate(ctx, "ann@example.com", "wrong"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("wrong password err = %v", err)
		}
		if _, err := m.Validate(ctx, "nobody@example.com", "secret"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("unknown user err = %v", err)
		}

		// Save writes only the named fields.
		member := u.(*models.Member)
		member.Name = "not saved"
		member.SetAuthRememberToken("tok")
		member.MarkAuthEmailVerified()
		must(t, p.Save(ctx, member, auth.FieldRememberToken, auth.FieldEmailVerifiedAt))
		fresh, err := models.Members.Find(ctx, ann.ID)
		must(t, err)
		if fresh.Name != "Ann" || fresh.AuthRememberToken() != "tok" || !fresh.AuthEmailVerified() {
			t.Errorf("after Save: name %q token %q verified %v", fresh.Name, fresh.AuthRememberToken(), fresh.AuthEmailVerified())
		}
	})
}

func TestAuthAPITokens(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		m, _, r := authSetup(t, ctx, db)
		ann := newMember(t, ctx, m, "ann@example.com")
		bob := newMember(t, ctx, m, "bob@example.com")
		api := r.Prefix("/api").Middleware(auth.Authenticate("api"))
		api.Get("/user", func(c *http.Context) error {
			return c.JSON(200, http.Map{"email": auth.User[*models.Member](c).Email, "token": auth.CurrentToken(c).Name})
		})
		api.Middleware(auth.Abilities("posts:write")).Post("/posts", func(c *http.Context) error { return c.NoContent(201) })
		r.Build()
		srv := httptest.NewServer(r)
		defer srv.Close()
		call := func(method, path, token string) (int, string) {
			req, _ := nethttp.NewRequest(method, srv.URL+path, nil)
			req.Header.Set("Accept", "application/json")
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := nethttp.DefaultClient.Do(req)
			must(t, err)
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(body)
		}

		plain, tok, err := m.CreateToken(ctx, ann, "phone", []string{"posts:read"}, time.Time{})
		must(t, err)
		if !strings.Contains(plain, "|") || tok.ID == 0 || !tok.Can("posts:read") || tok.Can("posts:write") {
			t.Fatalf("token %q %+v", plain, tok)
		}
		if code, body := call("GET", "/api/user", plain); code != 200 || !strings.Contains(body, `"email":"ann@example.com"`) || !strings.Contains(body, `"token":"phone"`) {
			t.Errorf("token request = %d %s", code, body)
		}
		if code, _ := call("POST", "/api/posts", plain); code != 403 {
			t.Errorf("missing ability = %d, want 403", code)
		}
		all, _, err := m.CreateToken(ctx, ann, "cli", []string{"*"}, time.Time{})
		must(t, err)
		if code, _ := call("POST", "/api/posts", all); code != 201 {
			t.Errorf("wildcard ability = %d", code)
		}

		id := strings.SplitN(plain, "|", 2)[0]
		for name, bad := range map[string]string{"none": "", "wrong secret": id + "|nope", "no id": "nope", "unknown id": "999999|" + strings.SplitN(plain, "|", 2)[1]} {
			if code, _ := call("GET", "/api/user", bad); code != 401 {
				t.Errorf("%s = %d, want 401", name, code)
			}
		}
		expired, _, err := m.CreateToken(ctx, ann, "old", nil, time.Now().Add(-time.Minute))
		must(t, err)
		if code, _ := call("GET", "/api/user", expired); code != 401 {
			t.Errorf("expired token = %d", code)
		}

		tokens, err := m.Tokens(ctx, ann)
		must(t, err)
		if len(tokens) != 3 || tokens[len(tokens)-1].LastUsedAt == nil {
			t.Errorf("tokens = %d, first used %v", len(tokens), tokens[len(tokens)-1].LastUsedAt)
		}
		// Bob can't revoke Ann's tokens.
		must(t, m.RevokeToken(ctx, bob, tok.ID))
		if code, _ := call("GET", "/api/user", plain); code != 200 {
			t.Errorf("revoked by someone else = %d", code)
		}
		must(t, m.RevokeToken(ctx, ann, tok.ID))
		if code, _ := call("GET", "/api/user", plain); code != 401 {
			t.Errorf("revoked token = %d", code)
		}
		must(t, m.RevokeTokens(ctx, ann))
		if left, _ := m.Tokens(ctx, ann); len(left) != 0 {
			t.Errorf("%d tokens left", len(left))
		}
	})
}

func TestAuthPasswordReset(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		m, links, _ := authSetup(t, ctx, db)
		ann := newMember(t, ctx, m, "ann@example.com")
		ann.SetAuthRememberToken("before")
		must(t, models.Members.Save(ctx, ann))

		if err := m.SendResetLink(ctx, "nobody@example.com"); !errors.Is(err, auth.ErrUserNotFound) {
			t.Errorf("unknown email err = %v", err)
		}
		must(t, m.SendResetLink(ctx, "ann@example.com"))
		if err := m.SendResetLink(ctx, "ann@example.com"); !errors.Is(err, auth.ErrResetThrottled) {
			t.Errorf("second link err = %v", err)
		}
		if len(links.links) != 1 {
			t.Fatalf("links = %v", links.links)
		}
		u, err := url.Parse(links.links[0])
		must(t, err)
		if u.Host != "app.test" || u.Query().Get("email") != "ann@example.com" || !strings.HasPrefix(u.Path, "/reset/") {
			t.Fatalf("link = %s", links.links[0])
		}
		token := strings.TrimPrefix(u.Path, "/reset/")

		if _, err := m.ResetPassword(ctx, "ann@example.com", "wrong", "new-secret"); !errors.Is(err, auth.ErrInvalidResetToken) {
			t.Errorf("wrong token err = %v", err)
		}
		if _, err := m.ResetPassword(ctx, "bob@example.com", token, "new-secret"); !errors.Is(err, auth.ErrInvalidResetToken) {
			t.Errorf("other email err = %v", err)
		}
		if _, err := m.ResetPassword(ctx, "ann@example.com", token, "new-secret"); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Validate(ctx, "ann@example.com", "new-secret"); err != nil {
			t.Errorf("new password doesn't work: %v", err)
		}
		if _, err := m.Validate(ctx, "ann@example.com", "secret"); err == nil {
			t.Error("old password still works")
		}
		after, err := models.Members.Find(ctx, ann.ID)
		must(t, err)
		if after.AuthRememberToken() == "before" {
			t.Error("remember token wasn't rotated")
		}
		if _, err := m.ResetPassword(ctx, "ann@example.com", token, "again"); !errors.Is(err, auth.ErrInvalidResetToken) {
			t.Errorf("reused token err = %v", err)
		}

		// Links expire.
		_, err = db.Table("password_reset_tokens").Upsert(ctx, []map[string]any{{"email": "ann@example.com", "token": "x", "created_at": time.Now().UTC().Add(-2 * time.Hour)}}, []string{"email"}, "token", "created_at")
		must(t, err)
		must(t, m.SendResetLink(ctx, "ann@example.com")) // the throttle has passed too
		token = strings.TrimPrefix(strings.SplitN(links.links[1], "?", 2)[0], "https://app.test/reset/")
		_, err = db.Table("password_reset_tokens").Where("email", "ann@example.com").Update(ctx, database.Map{"created_at": time.Now().UTC().Add(-2 * time.Hour)})
		must(t, err)
		if _, err := m.ResetPassword(ctx, "ann@example.com", token, "new"); !errors.Is(err, auth.ErrInvalidResetToken) {
			t.Errorf("expired token err = %v", err)
		}
	})
}

func TestAuthVerificationURL(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		m, links, r := authSetup(t, ctx, db)
		r.Get("/email/verify/{id}/{hash}", func(c *http.Context) error { return nil }).Name("verification.verify")
		ann := newMember(t, ctx, m, "ann@example.com")
		must(t, m.SendVerificationLink(ctx, ann))
		if len(links.links) != 1 || !strings.HasPrefix(links.links[0], "https://app.test/email/verify/1/") || !strings.Contains(links.links[0], "signature=") {
			t.Errorf("verification link = %v", links.links)
		}
	})
}
