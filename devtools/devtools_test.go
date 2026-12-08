package devtools_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/apptest"
	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/devtools"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/queue"
)

type Ping struct{}

func (Ping) Handle(ctx context.Context) error { return nil }

type Broken struct{}

func (Broken) Handle(ctx context.Context) error { return errors.New("out of paper") }

func init() { queue.Register(Ping{}, Broken{}) }

type provider struct {
	dir string
	rec **devtools.Recorder
}

func (p *provider) Register(app *foundation.Application) error {
	mail.Use(mail.NewManager(mail.Config{Default: "array", From: mail.Addr("app@example.com")}))
	queue.Use(queue.NewManager(queue.Config{Default: "sync", Connections: map[string]queue.ConnectionConfig{"sync": {Driver: "sync"}}}))
	return nil
}

func (p *provider) Boot(app *foundation.Application) error {
	*p.rec = devtools.Install(app, devtools.Config{Dir: p.dir})
	return nil
}

func newApp(t *testing.T, dir string) (*apptest.App, *devtools.Recorder) {
	var rec *devtools.Recorder
	app := apptest.New(t, func() *foundation.Application {
		return foundation.New(foundation.Config{Name: "Dash"}).
			WithProviders(&provider{dir: dir, rec: &rec}).
			WithRouting(foundation.Routing{Web: func(r *http.Router) {
				r.Get("/posts", func(c *http.Context) error {
					// Six identical queries: an N+1.
					for range 6 {
						rec.Query(database.QueryEvent{Ctx: c, SQL: "select * from users where id = ?", Args: []any{1}})
					}
					rec.Query(database.QueryEvent{Ctx: c, SQL: "select * from posts"})
					c.Logger().Warn("low on coffee", "cups", 1)
					store := cache.New(cache.NewMemoryStore(), "")
					var v string
					_, _ = store.Get(c, "greeting", &v)
					_ = store.Put(c, "greeting", "hi", 0)
					_ = mail.Send(c, &mail.Message{To: []mail.Address{mail.Addr("ann@example.com")}, Subject: "Hello", Text: "!"})
					_ = queue.Dispatch(c, Ping{})
					return c.String(200, "posts")
				}).Name("posts.index")
				r.Get("/boom", func(c *http.Context) error { return errors.New("kaboom") })
				r.Get("/job", func(c *http.Context) error {
					_ = queue.Dispatch(c, Broken{})
					return c.NoContent(204)
				})
			}})
	})
	return app, rec
}

func TestRecordsARequestAndWhatItDid(t *testing.T) {
	app, rec := newApp(t, "")
	app.Get("/posts").AssertOK()

	reqs := rec.Entries(devtools.TypeRequest)
	if len(reqs) != 1 {
		t.Fatalf("requests = %v", reqs)
	}
	r := reqs[0]
	if r.Summary != "GET /posts" || r.Status != "200" || r.Data["route"] != "posts.index" || r.Data["queries"] != 7 || !r.Warn {
		t.Fatalf("request = %+v", r)
	}
	repeats := r.Data["n_plus_one"].([]map[string]any)
	if len(repeats) != 1 || repeats[0]["count"] != 6 || !strings.Contains(repeats[0]["sql"].(string), "users") {
		t.Fatalf("N+1 = %v", repeats)
	}
	if h := r.Data["headers"].(map[string]string); h["Cookie"] != "" && h["Cookie"] != "(hidden)" {
		t.Errorf("cookies should be hidden: %v", h)
	}

	byType := map[string]int{}
	for _, e := range rec.Batch(r.Batch) {
		byType[e.Type]++
	}
	if byType[devtools.TypeQuery] != 7 || byType[devtools.TypeLog] != 1 || byType[devtools.TypeCache] != 2 || byType[devtools.TypeMail] != 1 {
		t.Errorf("batch = %v", byType)
	}
	if cacheOps := rec.Entries(devtools.TypeCache); cacheOps[0].Status != "write" || cacheOps[1].Status != "miss" {
		t.Errorf("cache = %+v", cacheOps)
	}
	if logs := rec.Entries(devtools.TypeLog); logs[0].Summary != "low on coffee" || logs[0].Status != "warn" || logs[0].Data["cups"] != "1" {
		t.Errorf("logs = %+v", logs)
	}
	if jobs := rec.Entries(devtools.TypeJob); len(jobs) != 1 || jobs[0].Status != "done" || jobs[0].Data["request"] != r.Batch {
		t.Errorf("jobs = %+v", jobs)
	}
}

func TestErrorsAndFailedJobs(t *testing.T) {
	app, rec := newApp(t, "")
	app.Get("/boom").AssertStatus(500)
	app.Get("/job")
	reqs := rec.Entries(devtools.TypeRequest)
	boom := reqs[1]
	if boom.Status != "500" || boom.Data["error"] != "kaboom" || !boom.Warn {
		t.Errorf("error request = %+v", boom)
	}
	if jobs := rec.Entries(devtools.TypeJob); jobs[0].Status != "failed" || jobs[0].Data["error"] != "out of paper" {
		t.Errorf("failed job = %+v", jobs)
	}
}

func TestTheDashboard(t *testing.T) {
	app, rec := newApp(t, "")
	app.Get("/posts")
	app.Get("/_cogwheel/dashboard").AssertOK().AssertSee("GET /posts", "N+1", "Requests")
	app.Get("/_cogwheel/dashboard?fragment=1").AssertOK().AssertSee("GET /posts").AssertDontSee("<header>")
	app.Get("/_cogwheel/dashboard/queries").AssertSee("select * from posts")
	app.Get("/_cogwheel/dashboard/queries?q=posts").AssertSee("select * from posts").AssertDontSee("from users")
	app.Get("/_cogwheel/dashboard/logs").AssertSee("low on coffee")

	id := rec.Entries(devtools.TypeRequest)[0].ID
	page := app.Get("/_cogwheel/dashboard/entries/" + itoa(id)).AssertOK()
	page.AssertSee("Likely N+1", "select * from users where id = ?", "Queries", "low on coffee", "Hello", "greeting")

	// The dashboard's own requests aren't recorded.
	if n := len(rec.Entries(devtools.TypeRequest)); n != 1 {
		t.Errorf("%d requests recorded", n)
	}
	app.Post("/_cogwheel/dashboard/clear", nil).AssertRedirect("/_cogwheel/dashboard")
	if n := len(rec.Entries(devtools.TypeRequest)); n != 0 {
		t.Errorf("%d requests after clearing", n)
	}
}

func TestEntriesSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	app, _ := newApp(t, dir)
	app.Get("/posts")
	_, rec := newApp(t, dir)
	reqs := rec.Entries(devtools.TypeRequest)
	if len(reqs) != 1 || reqs[0].Summary != "GET /posts" {
		t.Fatalf("after a restart = %v", reqs)
	}
	if len(rec.Entries(devtools.TypeQuery)) != 7 {
		t.Errorf("queries = %d", len(rec.Entries(devtools.TypeQuery)))
	}
}

func itoa(n int64) string {
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
