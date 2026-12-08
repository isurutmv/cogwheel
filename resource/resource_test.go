package resource_test

import (
	"encoding/json"
	nethttp "net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/resource"
)

type author struct{ Name string }

type post struct {
	ID       int
	Title    string
	Secret   string
	Author   *author
	Comments []*comment
}

type comment struct{ Body string }

type authorResource struct{}

func (authorResource) Transform(_ *http.Context, a *author) resource.Map {
	return resource.Map{"name": a.Name}
}

var commentResource = resource.Func[*comment](func(_ *http.Context, c *comment) resource.Map {
	return resource.Map{"body": c.Body}
})

type postResource struct{}

func (postResource) Transform(c *http.Context, p *post) resource.Map {
	admin := c.Query("admin") == "1"
	return resource.Map{
		"id":       p.ID,
		"title":    p.Title,
		"secret":   resource.When(admin, p.Secret),
		"author":   resource.WhenLoaded(c, p.Author, authorResource{}),
		"comments": resource.WhenLoadedMany(c, p.Comments, commentResource),
		"computed": resource.WhenFunc(admin, func() any { return "costly" }),
		"nothing":  resource.WhenNotNil((*author)(nil)),
	}.MergeWhen(admin, resource.Map{"edit_url": "/posts/1/edit"})
}

// serve runs h for a request to target and decodes the JSON response.
func serve(t *testing.T, target string, h http.HandlerFunc) (int, map[string]any) {
	t.Helper()
	r := http.NewRouter()
	r.Get("/posts", h)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodGet, target, nil))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return rec.Code, out
}

func jsonOf(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func TestOneLeavesOutWhatDoesntApply(t *testing.T) {
	p := &post{ID: 1, Title: "Hi", Secret: "s"}
	code, out := serve(t, "/posts", func(c *http.Context) error {
		return resource.One(c, p, postResource{}).Send(http.StatusCreated)
	})
	want := map[string]any{"data": map[string]any{"id": 1.0, "title": "Hi"}}
	if code != 201 || !reflect.DeepEqual(out, want) {
		t.Fatalf("%d %v, want %v", code, out, want)
	}

	p.Author, p.Comments = &author{Name: "Ann"}, []*comment{}
	_, out = serve(t, "/posts?admin=1", func(c *http.Context) error {
		return resource.One(c, p, postResource{}).With("meta", resource.Map{"v": 2}).Send()
	})
	want = map[string]any{
		"data": map[string]any{"id": 1.0, "title": "Hi", "secret": "s", "author": map[string]any{"name": "Ann"},
			"comments": []any{}, "computed": "costly", "edit_url": "/posts/1/edit"},
		"meta": map[string]any{"v": 2.0},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("admin view:\n got %v\nwant %v", out, want)
	}
}

func TestManyAndUnwrapped(t *testing.T) {
	posts := []*post{{ID: 1, Title: "A"}, {ID: 2, Title: "B"}}
	_, out := serve(t, "/posts", func(c *http.Context) error { return resource.Many(c, posts, postResource{}).Send() })
	if got := jsonOf(out["data"]); !reflect.DeepEqual(got, []any{map[string]any{"id": 1.0, "title": "A"}, map[string]any{"id": 2.0, "title": "B"}}) {
		t.Fatalf("many = %v", got)
	}
	_, out = serve(t, "/posts", func(c *http.Context) error {
		return resource.One(c, posts[0], postResource{}).Unwrapped().With("ok", true).Send()
	})
	if !reflect.DeepEqual(out, map[string]any{"id": 1.0, "title": "A", "ok": true}) {
		t.Fatalf("unwrapped = %v", out)
	}
}

func TestPaginated(t *testing.T) {
	page := database.NewPage([]*post{{ID: 3, Title: "C"}}, 7, 2, 3)
	_, out := serve(t, "/posts?page=2&sort=new", func(c *http.Context) error {
		return resource.Paginated(c, page, postResource{}).Send()
	})
	links := out["links"].(map[string]any)
	if links["first"] != "/posts?page=1&sort=new" || links["last"] != "/posts?page=3&sort=new" ||
		links["prev"] != "/posts?page=1&sort=new" || links["next"] != "/posts?page=3&sort=new" {
		t.Errorf("links = %v", links)
	}
	meta := out["meta"].(map[string]any)
	if meta["current_page"] != 2.0 || meta["total"] != 7.0 || meta["from"] != 4.0 || meta["to"] != 4.0 || meta["path"] != "/posts" {
		t.Errorf("meta = %v", meta)
	}
	last := database.NewPage([]*post{}, 7, 3, 3)
	_, out = serve(t, "/posts?page=3", func(c *http.Context) error { return resource.Paginated(c, last, postResource{}).Send() })
	if l := out["links"].(map[string]any); l["next"] != nil || l["prev"] != "/posts?page=2" {
		t.Errorf("last page links = %v", l)
	}
	if d := out["data"].([]any); len(d) != 0 {
		t.Errorf("data = %v", d)
	}
}

func TestCursorPaginated(t *testing.T) {
	page := &database.CursorPage[*post]{Items: []*post{{ID: 1, Title: "A"}}, PerPage: 1, NextCursor: "abc"}
	_, out := serve(t, "/posts?cursor=xyz", func(c *http.Context) error {
		return resource.CursorPaginated(c, page, postResource{}).Send()
	})
	if l := out["links"].(map[string]any); l["next"] != "/posts?cursor=abc" || l["prev"] != nil {
		t.Errorf("links = %v", l)
	}
}
