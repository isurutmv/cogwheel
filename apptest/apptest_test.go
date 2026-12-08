package apptest_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/apptest"
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/event"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/inertia"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/storage"
)

// ---- a small application -------------------------------------------------------------------

type user struct {
	id   int64
	name string
}

func (u *user) AuthID() any          { return u.id }
func (u *user) AuthPassword() string { return "" }

type users struct{}

func (users) ByID(context.Context, any) (auth.Authenticatable, error) {
	return nil, auth.ErrUserNotFound
}
func (users) ByLogin(context.Context, string) (auth.Authenticatable, error) {
	return nil, auth.ErrUserNotFound
}
func (users) Save(context.Context, auth.Authenticatable, ...string) error { return nil }

type SendReport struct {
	Week int `json:"week"`
}

func (j *SendReport) Handle(ctx context.Context) error {
	return mail.Send(ctx, &mail.Message{To: []mail.Address{mail.Addr("boss@example.com")},
		Subject: fmt.Sprintf("Report for week %d", j.Week), Text: "Numbers."})
}

type OrderPlaced struct{ ID int }

type provider struct{ disk string }

func (p *provider) Register(app *foundation.Application) error {
	sessions, err := session.NewManager(session.Config{Driver: "memory"})
	if err != nil {
		return err
	}
	adapter := inertia.New(inertia.Config{})
	inertia.Use(adapter)
	app.UseWeb(sessions.Middleware(), session.CSRF(), adapter.Middleware())

	m, err := auth.NewManager(auth.Options{Provider: users{}, Router: app.Router()})
	if err != nil {
		return err
	}
	auth.Use(m)
	mail.Use(mail.NewManager(mail.Config{Default: "array", From: mail.Addr("app@example.com")}))
	q := queue.NewManager(queue.Config{Default: "sync", Connections: map[string]queue.ConnectionConfig{"sync": {Driver: "sync"}}})
	queue.Use(q)
	bus := event.New(q)
	event.Use(bus)
	event.Listen(func(ctx context.Context, e OrderPlaced) error {
		return mail.Send(ctx, &mail.Message{To: []mail.Address{mail.Addr("shop@example.com")}, Subject: "Order placed", Text: "!"})
	})
	storage.Use(storage.NewManager(storage.Config{Default: "public",
		Disks: map[string]storage.DiskConfig{"public": {Driver: "local", Root: p.disk, URL: "/storage"}}}))
	return nil
}

func init() { queue.Register(&SendReport{}) }

func routes(r *http.Router) {
	r.Get("/form", func(c *http.Context) error {
		return c.HTML(200, `<h1>Tell us</h1><p>`+session.From(c).String("status")+`</p>`)
	})
	r.Post("/form", func(c *http.Context) error {
		var in struct {
			Name string `form:"name" validate:"required|max:5"`
		}
		if err := c.Validate(&in); err != nil {
			return err
		}
		session.From(c).Flash("status", "Thanks, "+in.Name+"!")
		return c.Redirect("/form")
	})
	r.Get("/login", func(c *http.Context) error { return c.String(200, "log in") }).Name("login")
	r.Get("/me", func(c *http.Context) error {
		u, _ := auth.Current(c).(*user)
		if u == nil {
			return c.String(200, "guest")
		}
		return c.String(200, "hello "+u.name)
	})
	r.Middleware(auth.Authenticate()).Get("/private", func(c *http.Context) error { return c.String(200, "secret") })
	r.Get("/page", func(c *http.Context) error {
		return inertia.Render(c, "Posts/Index", inertia.Props{"posts": []map[string]any{{"id": 1, "title": "Hi"}}})
	})
	r.Post("/mail", func(c *http.Context) error {
		msg := &mail.Message{To: []mail.Address{mail.Addr(c.Form("to"))}, Subject: "Welcome!", Text: "Hi."}
		if c.Form("queue") != "" {
			return mail.Queue(c, msg)
		}
		return mail.Send(c, msg)
	})
	r.Post("/report", func(c *http.Context) error {
		if err := queue.Dispatch(c, &SendReport{Week: 7}, queue.OnQueue("reports")); err != nil {
			return err
		}
		return c.NoContent(204)
	})
	r.Post("/order", func(c *http.Context) error {
		if err := event.Dispatch(c, OrderPlaced{ID: 9}); err != nil {
			return err
		}
		return c.NoContent(204)
	})
	r.Post("/avatar", func(c *http.Context) error {
		fh, err := c.FormFile("avatar")
		if err != nil {
			return http.NewError(422, "no file")
		}
		p, err := storage.Disk("public").PutUploadAs(c, "avatars", "1.png", fh)
		if err != nil {
			return err
		}
		return c.JSON(201, http.Map{"path": p})
	})
	r.Get("/today", func(c *http.Context) error { return c.String(200, clock.Now().Format("2006-01-02")) })
}

func api(r *http.Router) {
	r.Post("/items", func(c *http.Context) error {
		var in struct {
			Title string `json:"title" validate:"required"`
		}
		if err := c.Validate(&in); err != nil {
			return err
		}
		return c.JSON(201, http.Map{"data": http.Map{"id": 1, "title": in.Title, "tags": []string{"a", "b"}}})
	})
}

func newApp(t *testing.T) *apptest.App {
	disk := t.TempDir()
	return apptest.New(t, func() *foundation.Application {
		return foundation.New(foundation.Config{Name: "Test"}).
			WithProviders(&provider{disk: disk}).
			WithRouting(foundation.Routing{Web: routes, API: api})
	})
}

// ---- tests ------------------------------------------------------------------------------------

func TestFormsSessionsAndValidation(t *testing.T) {
	app := newApp(t)
	app.Get("/form").AssertOK().AssertSee("Tell us")

	app.Post("/form", apptest.Form{"name": ""}).
		AssertRedirect("/form").
		AssertInvalid("name").
		AssertInvalidMessage("name", "required")
	app.Post("/form", apptest.Form{"name": "Bartholomew"}).AssertInvalid("name")

	app.Post("/form", apptest.Form{"name": "Ann"}).
		AssertRedirect("/form").
		AssertValid().
		AssertSessionHas("status", "Thanks, Ann!")
	app.Get("/form").AssertSee("Thanks, Ann!")
	app.Get("/form").AssertDontSee("Thanks, Ann!") // flash lasts one request

	app.FollowRedirects().Post("/form", apptest.Form{"name": "Bob"}).AssertOK().AssertSee("Thanks, Bob!")
}

func TestCSRFIsSkippedUnlessAsked(t *testing.T) {
	app := newApp(t)
	c := app.NewClient().WithCSRF()
	c.Post("/form", apptest.Form{"name": "Ann"}).AssertStatus(419)
	c.Get("/form").AssertCookie("XSRF-TOKEN")
	c.Post("/form", apptest.Form{"name": "Ann"}).AssertRedirect("/form")
}

func TestJSON(t *testing.T) {
	app := newApp(t)
	app.PostJSON("/api/items", apptest.JSON{"title": ""}).AssertUnprocessable().AssertInvalid("title")
	res := app.PostJSON("/api/items", apptest.JSON{"title": "Milk"}).
		AssertCreated().
		AssertJSON(apptest.JSON{"data": apptest.JSON{"title": "Milk"}}).
		AssertJSONPath("data.id", 1).
		AssertJSONPath("data.tags.1", "b").
		AssertJSONCount(2, "data.tags").
		AssertJSONMissing("data.price").
		AssertExactJSON(apptest.JSON{"data": apptest.JSON{"id": 1, "title": "Milk", "tags": []string{"a", "b"}}})
	var out struct {
		Data struct{ Title string } `json:"data"`
	}
	if res.Decode(&out); out.Data.Title != "Milk" {
		t.Fatalf("decoded %+v", out)
	}
}

func TestActingAs(t *testing.T) {
	app := newApp(t)
	app.Get("/me").AssertSee("guest")
	app.Get("/private").AssertRedirect("/login")
	app.GetJSON("/private").AssertUnauthorized()

	ann := &user{id: 1, name: "Ann"}
	app.ActingAs(ann)
	app.Get("/me").AssertSee("hello Ann")
	app.Get("/private").AssertOK().AssertSee("secret")
	app.NewClient().Get("/me").AssertSee("guest") // another visitor
}

func TestInertia(t *testing.T) {
	app := newApp(t)
	app.NewClient().Inertia().Get("/page").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertInertia("Posts/Index", "posts.0.title", "Hi", "posts", []any{map[string]any{"id": 1, "title": "Hi"}})
}

func TestMailFake(t *testing.T) {
	app := newApp(t)
	mails := app.FakeMail()
	mails.AssertNothingSent()
	app.Post("/mail", apptest.Form{"to": "ann@example.com"}).AssertSuccessful()
	msg := mails.AssertSent(apptest.To("ann@example.com"), apptest.Subject("Welcome"))
	if msg.Text != "Hi." {
		t.Fatalf("text = %q", msg.Text)
	}
	mails.AssertSentCount(1)
	mails.AssertNotSent(apptest.To("bob@example.com"))
	mails.AssertNothingQueued()

	app.Post("/mail", apptest.Form{"to": "bob@example.com", "queue": "1"}).AssertSuccessful()
	mails.AssertQueued(apptest.To("bob@example.com"))
	mails.AssertSentCount(1)
}

func TestQueueFake(t *testing.T) {
	app := newApp(t)
	jobs := app.FakeQueue()
	mails := app.FakeMail()
	jobs.AssertNothingPushed()
	app.Post("/report", nil).AssertNoContent()

	jobs.AssertPushed(&SendReport{})
	jobs.AssertPushed(&SendReport{}, func(j queue.Job) bool { return j.(*SendReport).Week == 7 })
	jobs.AssertPushedOn("reports", &SendReport{})
	jobs.AssertPushedTimes(&SendReport{}, 1)
	if got := apptest.Pushed[*SendReport](jobs); len(got) != 1 || got[0].Week != 7 {
		t.Fatalf("pushed = %v", got)
	}
	mails.AssertNothingSent() // the job hasn't run

	jobs.Run(app)
	mails.AssertSent(apptest.Subject("week 7"))
	jobs.AssertNothingPushed()
}

func TestEventFake(t *testing.T) {
	app := newApp(t)
	mails := app.FakeMail()
	events := app.FakeEvents(OrderPlaced{})
	app.Post("/order", nil).AssertNoContent()
	events.AssertDispatched(OrderPlaced{}, func(e any) bool { return e.(OrderPlaced).ID == 9 })
	events.AssertDispatchedTimes(OrderPlaced{}, 1)
	if got := apptest.Dispatched[OrderPlaced](events); len(got) != 1 {
		t.Fatalf("dispatched = %v", got)
	}
	mails.AssertNothingSent() // its listener didn't run
}

func TestEventsRunWithoutAFake(t *testing.T) {
	app := newApp(t)
	mails := app.FakeMail()
	app.Post("/order", nil).AssertNoContent()
	mails.AssertSent(apptest.Subject("Order placed"))
}

func TestStorageFakeAndUploads(t *testing.T) {
	app := newApp(t)
	disk := app.FakeStorage("public")
	app.Post("/avatar", apptest.Form{"avatar": apptest.File{Name: "me.png", Content: []byte("png!")}}).
		AssertCreated().
		AssertJSONPath("path", "avatars/1.png")
	disk.AssertExists("avatars/1.png").AssertMissing("avatars/2.png").AssertCount("avatars", 1)
	if b, _ := disk.Read(app, "avatars/1.png"); string(b) != "png!" {
		t.Fatalf("stored %q", b)
	}
}

func TestTime(t *testing.T) {
	app := newApp(t)
	app.TravelTo(time.Date(2031, 2, 3, 10, 0, 0, 0, time.UTC))
	app.Get("/today").AssertSee("2031-02-03")
	app.Travel(24 * time.Hour)
	app.Get("/today").AssertSee("2031-02-04")
}

func TestClockResetsAfterTheTest(t *testing.T) {
	t.Run("travel", func(t *testing.T) {
		newApp(t).Travel(1000 * time.Hour)
	})
	if clock.Frozen() {
		t.Fatal("the clock should be reset when the test that froze it ends")
	}
}

func TestFailuresDescribeTheResponse(t *testing.T) {
	ft := &fakeT{TB: t}
	disk := t.TempDir()
	app := apptest.New(ft, func() *foundation.Application {
		return foundation.New(foundation.Config{Name: "Test"}).
			WithProviders(&provider{disk: disk}).
			WithRouting(foundation.Routing{Web: routes, API: api})
	})
	func() {
		defer func() { _ = recover() }()
		app.Get("/form").AssertStatus(404)
	}()
	if !strings.Contains(ft.msg, "want status 404") || !strings.Contains(ft.msg, "got 200") || !strings.Contains(ft.msg, "Tell us") {
		t.Fatalf("failure message:\n%s", ft.msg)
	}
}

// fakeT captures a failure instead of failing the test.
type fakeT struct {
	testing.TB
	msg string
}

func (f *fakeT) Helper() {}
func (f *fakeT) Fatalf(format string, args ...any) {
	f.msg = fmt.Sprintf(format, args...)
	panic("failed")
}

func TestLinkIn(t *testing.T) {
	msg := &mail.Message{
		HTML: `<a href="http://localhost/verify-email/1/abc?expires=9&amp;signature=x">Verify</a>`,
		Text: "Reset: http://localhost/reset-password/tok?email=ann%40example.com",
	}
	if got := apptest.LinkIn(msg, "/verify-email/"); got != "/verify-email/1/abc?expires=9&signature=x" {
		t.Errorf("verify link = %q", got)
	}
	if got := apptest.LinkIn(msg, "/reset-password/"); got != "/reset-password/tok?email=ann%40example.com" {
		t.Errorf("reset link = %q", got)
	}
	if got := apptest.LinkIn(msg, "/nowhere"); got != "" {
		t.Errorf("missing link = %q", got)
	}
}
