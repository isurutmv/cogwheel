package openapi_test

import (
	"encoding/json"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/openapi"
	"github.com/isurutmv/cogwheel/resource"
)

type StorePostRequest struct {
	Title    string   `json:"title" validate:"required|max:120"`
	Email    string   `json:"email" validate:"required|email"`
	Status   string   `json:"status" validate:"in:draft,published"`
	Password string   `json:"password" validate:"required|min:8|confirmed"`
	Tags     []string `json:"tags" each:"max:20" validate:"max:5"`
	Rating   *int     `json:"rating" validate:"nullable|between:1,5"`
	Code     string   `json:"code" validate:"regex:/^[A-Z]{3}$/"`
	Internal string   `json:"-"`
}

type ListPostsRequest struct {
	Search string `query:"q" validate:"max:50"`
	Page   int    `query:"page" validate:"min:1"`
}

type post struct {
	ID        int64
	Title     string
	Body      *string
	CreatedAt time.Time
	Author    *author
}

type author struct{ Name string }

type authorResource struct{}

func (authorResource) Transform(_ *http.Context, a *author) resource.Map {
	return resource.Map{"name": a.Name}
}

type PostResource struct{}

func (PostResource) Transform(c *http.Context, p *post) resource.Map {
	return resource.Map{
		"id":         p.ID,
		"title":      p.Title,
		"body":       p.Body,
		"created_at": p.CreatedAt,
		"author":     resource.WhenLoaded(c, p.Author, authorResource{}),
	}
}

type Health struct {
	Status string `json:"status"`
	Uptime int64  `json:"uptime_seconds"`
}

func ok(c *http.Context) error { return c.NoContent(204) }

func router() *http.Router {
	r := http.NewRouter()
	r.Get("/", ok).Name("home") // not under /api
	r.Prefix("/api").Group("", func(r *http.Router) {
		r.Get("/health", ok).Name("api.health").Returns(200, Health{})
		r.Version("v1", func(r *http.Router) {
			r.Get("/posts", ok).Name("posts.index").
				Accepts(ListPostsRequest{}).
				Returns(200, resource.PageOf(PostResource{}))
			user := r.Secured()
			user.Post("/posts", ok).Name("posts.store").
				Summary("Publish a post").
				Accepts(StorePostRequest{}).
				Returns(201, resource.OneOf(PostResource{}))
			user.Delete("/posts/{post}", ok).Name("posts.destroy").Deprecated()
			r.Get("/secret", ok).Undocumented()
		})
	})
	return r
}

func generate(t *testing.T) map[string]any {
	t.Helper()
	doc := openapi.Generate(router(), openapi.Config{Title: "Blog", Servers: []string{"https://blog.test/"}})
	raw, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func at(v any, path string) any {
	for _, p := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

func TestDocument(t *testing.T) {
	doc := generate(t)
	if doc["openapi"] != "3.1.0" || at(doc, "info.title") != "Blog" || at(doc, "info.version") != "1.0.0" {
		t.Fatalf("header = %v %v", doc["openapi"], doc["info"])
	}
	if s := doc["servers"].([]any); s[0].(map[string]any)["url"] != "https://blog.test" {
		t.Errorf("servers = %v", s)
	}
	paths := doc["paths"].(map[string]any)
	for _, p := range []string{"/", "/api/v1/secret"} {
		if paths[p] != nil {
			t.Errorf("%s should not be documented", p)
		}
	}
	for _, p := range []string{"/api/health", "/api/v1/posts", "/api/v1/posts/{post}"} {
		if paths[p] == nil {
			t.Errorf("%s is missing; paths: %v", p, paths)
		}
	}
	if at(paths, "/api/health.head") != nil {
		t.Error("HEAD should be left out")
	}
}

func TestOperations(t *testing.T) {
	paths := generate(t)["paths"].(map[string]any)
	index := at(paths, "/api/v1/posts.get").(map[string]any)
	if index["operationId"] != "v1.posts.index" || index["summary"] != "List posts" {
		t.Errorf("index = %v %v", index["operationId"], index["summary"])
	}
	if tags := index["tags"].([]any); tags[0] != "posts" {
		t.Errorf("tags = %v", tags)
	}
	params := index["parameters"].([]any)
	if len(params) != 2 || params[0].(map[string]any)["name"] != "q" || params[0].(map[string]any)["in"] != "query" ||
		at(params[0], "schema.maxLength") != 50.0 || at(params[1], "schema.minimum") != 1.0 {
		t.Errorf("query parameters = %v", params)
	}

	store := at(paths, "/api/v1/posts.post").(map[string]any)
	if store["summary"] != "Publish a post" {
		t.Errorf("summary = %v", store["summary"])
	}
	if at(store, "requestBody.content.application/json.schema.$ref") != "#/components/schemas/StorePostRequest" {
		t.Errorf("request body = %v", store["requestBody"])
	}
	for _, code := range []string{"201", "401", "422"} {
		if at(store, "responses."+code) == nil {
			t.Errorf("no %s response: %v", code, store["responses"])
		}
	}
	if sec := store["security"].([]any); sec[0].(map[string]any)["bearerAuth"] == nil {
		t.Errorf("security = %v", sec)
	}

	destroy := at(paths, "/api/v1/posts/{post}.delete").(map[string]any)
	if destroy["deprecated"] != true || at(destroy, "responses.204") == nil {
		t.Errorf("destroy = %v", destroy)
	}
	if p := destroy["parameters"].([]any)[0].(map[string]any); p["name"] != "post" || p["in"] != "path" || p["required"] != true {
		t.Errorf("path parameter = %v", p)
	}
}

func TestRequestSchemaFromValidationRules(t *testing.T) {
	sc := at(generate(t), "components.schemas.StorePostRequest").(map[string]any)
	props := sc["properties"].(map[string]any)
	check := func(path string, want any) {
		t.Helper()
		if got := at(props, path); got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	check("title.maxLength", 120.0)
	check("email.format", "email")
	check("password.minLength", 8.0)
	check("tags.maxItems", 5.0)
	check("tags.items.maxLength", 20.0)
	check("rating.minimum", 1.0)
	check("rating.maximum", 5.0)
	check("code.pattern", "^[A-Z]{3}$")
	if enum := at(props, "status.enum").([]any); len(enum) != 2 || enum[0] != "draft" {
		t.Errorf("enum = %v", enum)
	}
	if typ := at(props, "rating.type").([]any); typ[1] != "null" {
		t.Errorf("rating type = %v", typ)
	}
	if props["password_confirmation"] == nil || props["Internal"] != nil {
		t.Errorf("properties = %v", props)
	}
	required := map[string]bool{}
	for _, r := range sc["required"].([]any) {
		required[r.(string)] = true
	}
	if !required["title"] || !required["email"] || !required["password"] || !required["password_confirmation"] || required["status"] {
		t.Errorf("required = %v", sc["required"])
	}
}

func TestResponseSchemas(t *testing.T) {
	doc := generate(t)
	res := at(doc, "components.schemas.PostResource").(map[string]any)
	props := res["properties"].(map[string]any)
	if at(props, "id.type") != "integer" || at(props, "created_at.format") != "date-time" || props["author"] != nil {
		t.Errorf("resource properties = %v", props)
	}
	if typ := at(props, "body.type").([]any); typ[1] != "null" {
		t.Errorf("body type = %v", typ)
	}
	paths := doc["paths"].(map[string]any)
	page := at(paths, "/api/v1/posts.get.responses.200.content.application/json.schema.properties").(map[string]any)
	if at(page, "data.items.$ref") != "#/components/schemas/PostResource" || page["links"] == nil || page["meta"] == nil {
		t.Errorf("page schema = %v", page)
	}
	one := at(paths, "/api/v1/posts.post.responses.201.content.application/json.schema.properties.data.$ref")
	if one != "#/components/schemas/PostResource" {
		t.Errorf("one schema = %v", one)
	}
	health := at(doc, "components.schemas.Health.properties").(map[string]any)
	if at(health, "uptime_seconds.format") != "int64" || at(health, "status.type") != "string" {
		t.Errorf("health = %v", health)
	}
	if at(doc, "components.schemas.ValidationError") == nil || at(doc, "components.securitySchemes.bearerAuth.scheme") != "bearer" {
		t.Error("ValidationError and bearerAuth should be in components")
	}
}

func TestRoutesServeTheDocumentAndTheReference(t *testing.T) {
	r := router()
	openapi.Routes(r, openapi.UIConfig{Config: openapi.Config{Title: "Blog"}})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodGet, "/_cogwheel/openapi.json", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"openapi": "3.1.0"`) || strings.Contains(rec.Body.String(), "_cogwheel") {
		t.Fatalf("openapi.json = %d\n%s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodGet, "/_cogwheel/docs", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `data-url="/_cogwheel/openapi.json"`) || !strings.Contains(rec.Body.String(), openapi.ScalarScript) {
		t.Fatalf("docs = %d\n%s", rec.Code, rec.Body)
	}
}

func TestExampleMapBodies(t *testing.T) {
	r := http.NewRouter()
	r.Post("/api/login", ok).Name("api.login").
		Returns(200, map[string]any{"token": "", "post": resource.NestedOf(PostResource{}), "count": 1})
	raw, _ := openapi.Generate(r, openapi.Config{}).JSON()
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	props := at(doc, "paths./api/login.post.responses.200.content.application/json.schema.properties").(map[string]any)
	if at(props, "token.type") != "string" || at(props, "count.type") != "integer" ||
		at(props, "post.$ref") != "#/components/schemas/PostResource" {
		t.Errorf("properties = %v", props)
	}
}
