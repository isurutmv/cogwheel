package tests

import (
	"bytes"
	"context"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/database/seed"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/queue"

	"github.com/isurutmv/cogwheel/examples/blog/bootstrap"
	"github.com/isurutmv/cogwheel/examples/blog/database/migrations"
	"github.com/isurutmv/cogwheel/examples/blog/database/seeders"
)

// The Phase 6 goal: registering sends a welcome email from the queue, and the
// scheduler sends the daily report.
func TestQueuedWelcomeEmailAndScheduledReport(t *testing.T) {
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			t.Setenv("APP_ENV", "testing")
			t.Setenv("APP_DEBUG", "false")
			t.Setenv("LOG_LEVEL", "error")
			t.Setenv("APP_KEY", "base64:"+strings.Repeat("A", 43)+"=")
			t.Setenv("APP_URL", "https://blog.test")
			t.Setenv("DB_CONNECTION", tg.name)
			t.Setenv("DB_URL", tg.url)
			t.Setenv("DB_DATABASE", filepath.Join(t.TempDir(), "blog.sqlite"))
			t.Setenv("SESSION_DRIVER", "cookie")
			t.Setenv("HASH_PBKDF2_ITERATIONS", "1000")
			t.Setenv("QUEUE_CONNECTION", "database")
			t.Setenv("MAIL_MAILER", "array")
			t.Setenv("CACHE_STORE", "memory")
			t.Setenv("REPORT_EMAIL", "ops@blog.test")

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
			transport, err := mail.Default().Mailer("array")
			if err != nil {
				t.Fatal(err)
			}
			outbox := transport.(*mail.Array)
			subjects := func() []string {
				var s []string
				for _, m := range outbox.Sent() {
					s = append(s, m.Subject+" -> "+m.To[0].Email)
				}
				return s
			}

			srv := httptest.NewServer(h)
			defer srv.Close()
			jar, _ := cookiejar.New(nil)
			b := &browser{t: t, base: srv.URL, client: &nethttp.Client{Jar: jar,
				CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse }}}
			_, form, _ := b.do("GET", "/register", nil)
			code, _, loc := b.do("POST", "/register", url.Values{"_token": {token(t, form)}, "name": {"Dana"},
				"email": {"dana@example.com"}, "password": {"correct horse"}, "password_confirmation": {"correct horse"}})
			if !redirect(code) || loc != "/dashboard" {
				t.Fatalf("register = %d -> %q", code, loc)
			}

			// The verification email went out at once; the welcome email is queued.
			if got := subjects(); len(got) != 1 || got[0] != "Verify your email address -> dana@example.com" {
				t.Fatalf("sent before the worker ran: %v", got)
			}
			if n, _ := db.Table("jobs").Count(ctx); n != 1 {
				t.Fatalf("%d jobs queued, want 1", n)
			}
			if err := queue.Default().Work(ctx, queue.WorkerOptions{StopWhenEmpty: true}); err != nil {
				t.Fatal(err)
			}
			sent := outbox.Sent()
			if len(sent) != 2 || sent[1].Subject != "Welcome to the blog, Dana" || sent[1].To[0].Email != "dana@example.com" ||
				!strings.Contains(sent[1].HTML, `href="https://blog.test/posts/create"`) || !strings.Contains(sent[1].Text, "Welcome, Dana!") {
				t.Fatalf("after the worker: %v", subjects())
			}
			if n, _ := db.Table("jobs").Count(ctx); n != 0 {
				t.Errorf("%d jobs left", n)
			}

			// The scheduler's daily report.
			con := app.Console()
			var out, errOut bytes.Buffer
			con.SetIO(strings.NewReader(""), &out, &errOut)
			if code := con.Run(ctx, []string{"schedule:list", "--no-ansi"}); code != 0 || !strings.Contains(out.String(), "0 8 * * *") {
				t.Fatalf("schedule:list = %d\n%s%s", code, out.String(), errOut.String())
			}
			if code := con.Run(ctx, []string{"schedule:test", "blog:report", "--no-ansi"}); code != 0 {
				t.Fatalf("schedule:test = %d\n%s%s", code, out.String(), errOut.String())
			}
			sent = outbox.Sent()
			report := sent[len(sent)-1]
			if report.To[0].Email != "ops@blog.test" || !strings.HasPrefix(report.Subject, "Blog report for ") ||
				!strings.Contains(report.Text, "New users: 4") || !strings.Contains(report.Text, "New posts: 12") {
				t.Errorf("report = %s\n%s", report.Subject, report.Text)
			}
		})
	}
}
