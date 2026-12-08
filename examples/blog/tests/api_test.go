// Package tests runs the blog's API against SQLite, and against PostgreSQL and
// MySQL when COGWHEEL_TEST_POSTGRES / COGWHEEL_TEST_MYSQL hold DSNs.
package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/database/seed"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
	"github.com/isurutmv/cogwheel/examples/blog/bootstrap"
	"github.com/isurutmv/cogwheel/examples/blog/database/migrations"
	"github.com/isurutmv/cogwheel/examples/blog/database/seeders"
)

type target struct{ name, url string }

func targets(t *testing.T) []target {
	list := []target{{"sqlite", ""}}
	if dsn := os.Getenv("COGWHEEL_TEST_POSTGRES"); dsn != "" {
		list = append(list, target{"postgres", dsn})
	}
	if dsn := os.Getenv("COGWHEEL_TEST_MYSQL"); dsn != "" {
		list = append(list, target{"mysql", dsn})
	}
	return list
}

type client struct {
	t     *testing.T
	h     http.Handler
	token string // sent as a Bearer token when set
}

func (c client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			c.t.Fatalf("%s %s: invalid JSON (%d): %s", method, path, rec.Code, rec.Body)
		}
	}
	return rec.Code, out
}

func TestBlogAPI(t *testing.T) {
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			t.Setenv("APP_ENV", "testing")
			t.Setenv("APP_DEBUG", "false")
			t.Setenv("LOG_LEVEL", "error")
			t.Setenv("DB_CONNECTION", tg.name)
			t.Setenv("DB_URL", tg.url)
			t.Setenv("DB_DATABASE", filepath.Join(t.TempDir(), "blog.sqlite"))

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
			if db.Driver() != tg.name {
				t.Fatalf("connected to %s, want %s", db.Driver(), tg.name)
			}
			if _, err := migrate.New(db, migrations.All()).Fresh(ctx); err != nil {
				t.Fatal(err)
			}
			if err := seed.Call(ctx, db, seeders.DatabaseSeeder{}); err != nil {
				t.Fatal(err)
			}
			// API tokens: user 1 can write posts; a read-only token; user 2 can write too.
			token := func(id int64, abilities ...string) string {
				u, err := models.Users.Find(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				plain, _, err := auth.Default().CreateToken(ctx, u, "tests", abilities, time.Time{})
				if err != nil {
					t.Fatal(err)
				}
				return plain
			}
			api := client{t, h, token(1, "posts:write")}
			guest := client{t, h, ""}
			readOnly := client{t, h, token(1, "posts:read")}
			other := client{t, h, token(2, "posts:write")}

			code, list := api.do("GET", "/api/posts?drafts=1&per_page=5", nil)
			meta := list["meta"].(map[string]any)
			if code != 200 || meta["total"].(float64) != 12 || len(list["data"].([]any)) != 5 {
				t.Fatalf("index: %d %v", code, meta)
			}
			first := list["data"].([]any)[0].(map[string]any)
			if first["author"] == nil || first["tags"] == nil {
				t.Errorf("index didn't eager load: %v", first)
			}

			if code, _ := guest.do("POST", "/api/posts", map[string]any{"title": "x", "body": "y"}); code != 401 {
				t.Errorf("store without a token = %d, want 401", code)
			}
			if code, _ := readOnly.do("POST", "/api/posts", map[string]any{"title": "x", "body": "y"}); code != 403 {
				t.Errorf("store with a read-only token = %d, want 403", code)
			}
			code, body := api.do("POST", "/api/posts", map[string]any{"title": " "})
			if code != 422 || !strings.Contains(fmt.Sprint(body), "required") {
				t.Errorf("invalid store: %d %v", code, body)
			}
			code, body = api.do("POST", "/api/posts", map[string]any{
				"title": "Typed queries in Go", "body": "100% compile-time checked.",
				"published": true, "tags": []string{"Go", "orm"},
			})
			if code != 201 {
				t.Fatalf("store: %d %v", code, body)
			}
			post := body["data"].(map[string]any)
			id := int(post["id"].(float64))
			if len(post["tags"].([]any)) != 2 || post["author"].(map[string]any)["id"].(float64) != 1 {
				t.Errorf("stored post = %v", post)
			}

			if code, _ := other.do("PATCH", fmt.Sprintf("/api/posts/%d", id), map[string]any{"title": "Mine now"}); code != 403 {
				t.Errorf("someone else's post = %d, want 403", code)
			}
			code, body = api.do("PATCH", fmt.Sprintf("/api/posts/%d", id), map[string]any{"title": "Typed queries, revisited", "tags": []string{"go"}})
			post = body["data"].(map[string]any)
			if code != 200 || post["title"] != "Typed queries, revisited" || len(post["tags"].([]any)) != 1 {
				t.Errorf("update: %d %v", code, post)
			}

			code, body = api.do("POST", fmt.Sprintf("/api/posts/%d/comments", id), map[string]any{"author_name": "Ann", "body": "Great!"})
			if code != 201 {
				t.Errorf("comment: %d %v", code, body)
			}
			code, body = api.do("GET", fmt.Sprintf("/api/posts/%d", id), nil)
			post = body["data"].(map[string]any)
			if code != 200 || len(post["comments"].([]any)) != 1 {
				t.Errorf("show: %d %v", code, post)
			}

			code, body = api.do("GET", "/api/posts?search=100%25", nil)
			if code != 200 || body["meta"].(map[string]any)["total"].(float64) != 1 {
				t.Errorf("search: %d %v", code, body["meta"])
			}
			code, body = api.do("GET", "/api/posts?tag=go&drafts=1", nil)
			if code != 200 || body["meta"].(map[string]any)["total"].(float64) < 1 {
				t.Errorf("tag filter: %d %v", code, body["meta"])
			}

			// Cursor pagination walks every published post exactly once.
			seen, cursor := map[float64]bool{}, ""
			for i := 0; i < 20; i++ {
				code, body = api.do("GET", "/api/posts?cursor_mode=1&per_page=4&cursor="+cursor, nil)
				if code != 200 {
					t.Fatalf("cursor page: %d %v", code, body)
				}
				for _, p := range body["data"].([]any) {
					pid := p.(map[string]any)["id"].(float64)
					if seen[pid] {
						t.Fatalf("cursor returned post %v twice", pid)
					}
					seen[pid] = true
				}
				cursor, _ = body["meta"].(map[string]any)["next_cursor"].(string)
				if cursor == "" {
					break
				}
			}
			published, _ := db.Table("posts").Where("published", true).WhereNull("deleted_at").Count(ctx)
			if int64(len(seen)) != published {
				t.Errorf("cursor walked %d posts, %d are published", len(seen), published)
			}

			if code, _ = api.do("DELETE", fmt.Sprintf("/api/posts/%d", id), nil); code != 204 {
				t.Errorf("destroy: %d", code)
			}
			code, body = api.do("GET", fmt.Sprintf("/api/posts/%d", id), nil)
			if code != 404 {
				t.Errorf("deleted post: %d %v", code, body)
			}
			if code, _ = api.do("GET", "/api/posts/not-a-number", nil); code != 404 {
				t.Errorf("bad id: %d", code)
			}
			trashed, _ := db.Table("posts").WhereNotNull("deleted_at").Count(ctx)
			if trashed != 1 {
				t.Errorf("soft-deleted rows = %d", trashed)
			}
		})
	}
}
