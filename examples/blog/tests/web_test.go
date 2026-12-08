package tests

import (
	"context"
	"io"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/database/seed"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
	"github.com/isurutmv/cogwheel/examples/blog/bootstrap"
	"github.com/isurutmv/cogwheel/examples/blog/database/migrations"
	"github.com/isurutmv/cogwheel/examples/blog/database/seeders"
)

type browser struct {
	t      *testing.T
	base   string
	client *nethttp.Client
}

func (b *browser) do(method, path string, form url.Values) (int, string, string) {
	b.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := nethttp.NewRequest(method, b.base+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out), resp.Header.Get("Location")
}

// redirect reports a POST-redirect-GET answer (302 or 303).
func redirect(code int) bool { return code == 302 || code == 303 }

var tokenRe = regexp.MustCompile(`name="_token" value="([^"]+)"`)

func token(t *testing.T, page string) string {
	t.Helper()
	m := tokenRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no CSRF token in page:\n%s", page)
	}
	return m[1]
}

func mustContain(t *testing.T, page string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(page, w) {
			t.Errorf("page lacks %q", w)
		}
	}
	if t.Failed() {
		t.Logf("page:\n%s", page)
		t.FailNow()
	}
}

func TestBlogWeb(t *testing.T) {
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			t.Setenv("APP_ENV", "testing")
			t.Setenv("APP_DEBUG", "false")
			t.Setenv("LOG_LEVEL", "error")
			t.Setenv("APP_KEY", "base64:"+strings.Repeat("A", 43)+"=")
			t.Setenv("DB_CONNECTION", tg.name)
			t.Setenv("DB_URL", tg.url)
			t.Setenv("DB_DATABASE", filepath.Join(t.TempDir(), "blog.sqlite"))
			t.Setenv("SESSION_DRIVER", "cookie")

			app := bootstrap.App()
			h, err := app.Handler()
			if err != nil {
				t.Fatal(err)
			}
			defer app.Shutdown(context.Background())
			ctx := context.Background()
			db, err := container.MustMake[*database.Manager](app.Container()).Connection("")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := migrate.New(db, migrations.All()).Fresh(ctx); err != nil {
				t.Fatal(err)
			}
			if err := seed.Call(ctx, db, seeders.DatabaseSeeder{}); err != nil {
				t.Fatal(err)
			}

			srv := httptest.NewServer(h)
			defer srv.Close()
			jar, _ := cookiejar.New(nil)
			b := &browser{t: t, base: srv.URL, client: &nethttp.Client{
				Jar:           jar,
				CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse },
			}}

			code, page, _ := b.do("GET", "/posts", nil)
			if code != 200 {
				t.Fatalf("index = %d", code)
			}
			mustContain(t, page, `<h1>Posts</h1>`, `class="pagination"`, "Page 1 of 3")

			// A form submitted without its CSRF token is refused.
			if code, _, _ := b.do("POST", "/posts", url.Values{"title": {"x"}}); code != 419 {
				t.Errorf("POST without token = %d, want 419", code)
			}

			// Writing needs an account: guests are sent to log in, then back.
			code, _, loc := b.do("GET", "/posts/create", nil)
			if !redirect(code) || loc != "/login" {
				t.Fatalf("guest create = %d -> %q", code, loc)
			}
			_, login, _ := b.do("GET", "/login", nil)
			code, _, loc = b.do("POST", "/login", url.Values{"_token": {token(t, login)}, "email": {"demo@example.com"}, "password": {"password"}})
			if !redirect(code) || loc != "/posts/create" {
				t.Fatalf("login = %d -> %q", code, loc)
			}

			_, form, _ := b.do("GET", "/posts/create", nil)
			mustContain(t, form, "Demo Author") // in the top bar
			tok := token(t, form)
			code, _, loc = b.do("POST", "/posts", url.Values{"_token": {tok}, "title": {"Hi <b>"}, "body": {"short"}})
			if !redirect(code) || loc != "/posts/create" {
				t.Fatalf("invalid store = %d -> %q", code, loc)
			}
			_, form, _ = b.do("GET", "/posts/create", nil)
			mustContain(t, form,
				"The text field must be at least 10 characters.",
				`value="Hi &lt;b&gt;"`, // old input, escaped
				">short</textarea>",
			)

			code, _, loc = b.do("POST", "/posts", url.Values{
				"_token": {tok}, "title": {"Server-rendered Go"},
				"body": {"Forms, sessions and CSRF in one place."}, "tags": {"Go, Web"}, "published": {"1"},
			})
			if !redirect(code) || !strings.HasPrefix(loc, "/posts/") {
				t.Fatalf("store = %d -> %q", code, loc)
			}
			postURL := loc
			_, show, _ := b.do("GET", postURL, nil)
			mustContain(t, show, `<div class="flash" role="status">Post created.</div>`, "<h1>Server-rendered Go</h1>", "#go", "#web", "No comments yet")
			if _, again, _ := b.do("GET", postURL, nil); strings.Contains(again, "Post created.") {
				t.Error("flash message shown twice")
			}

			// Comments: a failed one goes back to the post with errors.
			code, _, loc = b.do("POST", postURL+"/comments", url.Values{"_token": {tok}, "body": {"Nice"}})
			if !redirect(code) || loc != postURL {
				t.Fatalf("invalid comment = %d -> %q", code, loc)
			}
			_, show, _ = b.do("GET", postURL, nil)
			mustContain(t, show, "The name field is required.", ">Nice</textarea>")
			b.do("POST", postURL+"/comments", url.Values{"_token": {tok}, "author_name": {"Ann"}, "body": {"Nice post"}})
			_, show, _ = b.do("GET", postURL, nil)
			mustContain(t, show, "One comment", "<strong>Ann</strong>", "Thanks for your comment!")

			// Edit through PUT (method override) and check the form refills.
			_, edit, _ := b.do("GET", postURL+"/edit", nil)
			mustContain(t, edit, `value="Server-rendered Go"`, `value="go, web"`, `name="_method" value="PUT"`, "checked")
			code, _, loc = b.do("POST", postURL, url.Values{
				"_token": {tok}, "_method": {"PUT"}, "title": {"Edited title"},
				"body": {"Forms, sessions and CSRF in one place."}, "tags": {"go"},
			})
			if !redirect(code) || loc != postURL {
				t.Fatalf("update = %d -> %q", code, loc)
			}
			_, show, _ = b.do("GET", postURL, nil)
			mustContain(t, show, "<h1>Edited title</h1>", "Post updated.")
			if strings.Contains(show, "#web") {
				t.Error("tags not synced on update")
			}

			// Spanish, including validation messages.
			_, es, _ := b.do("GET", "/posts/create?lang=es", nil)
			mustContain(t, es, `<html lang="es">`, "Nuevo artículo")
			b.do("POST", "/posts", url.Values{"_token": {tok}})
			_, es, _ = b.do("GET", "/posts/create", nil)
			mustContain(t, es, "El campo título es obligatorio.", "Cerrar sesión")
			b.do("GET", "/posts?lang=en", nil)

			// Other users see no edit button and can't edit or delete (PostPolicy).
			other, err := models.Users.Find(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			jar2, _ := cookiejar.New(nil)
			b2 := &browser{t: t, base: srv.URL, client: &nethttp.Client{
				Jar:           jar2,
				CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse },
			}}
			_, login2, _ := b2.do("GET", "/login", nil)
			b2.do("POST", "/login", url.Values{"_token": {token(t, login2)}, "email": {other.Email}, "password": {"password"}})
			_, page2, _ := b2.do("GET", postURL, nil)
			mustContain(t, page2, other.Name)
			if strings.Contains(page2, postURL+"/edit") {
				t.Error("edit link shown to someone else")
			}
			if code, _, _ := b2.do("GET", postURL+"/edit", nil); code != 403 {
				t.Errorf("someone else's edit form = %d, want 403", code)
			}
			if code, _, _ := b2.do("POST", postURL, url.Values{"_token": {token(t, page2)}, "_method": {"DELETE"}}); code != 403 {
				t.Errorf("deleting someone else's post = %d, want 403", code)
			}

			// Delete through DELETE (method override): soft delete, then a custom 404.
			code, _, loc = b.do("POST", postURL, url.Values{"_token": {tok}, "_method": {"DELETE"}})
			if !redirect(code) || loc != "/posts" {
				t.Fatalf("destroy = %d -> %q", code, loc)
			}
			_, index, _ := b.do("GET", "/posts", nil)
			mustContain(t, index, "Deleted “Edited title”.")
			code, missing, _ := b.do("GET", postURL, nil)
			if code != 404 || !strings.Contains(missing, "That page doesn&#39;t exist.") {
				t.Errorf("deleted post = %d\n%s", code, missing)
			}

			// Search and tag filters.
			_, found, _ := b.do("GET", "/posts?q=zzzz-no-match", nil)
			mustContain(t, found, "No posts yet.")
		})
	}
}
