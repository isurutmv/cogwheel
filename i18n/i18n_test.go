package i18n_test

import (
	"context"
	"errors"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/validation"
)

func files() fstest.MapFS {
	return fstest.MapFS{
		"en.json": {Data: []byte(`{
			"messages": {"welcome": "Welcome, :name!", "apples": "One apple|:count apples", "only_en": "English only"},
			"Log out": "Log out"
		}`)},
		"es/messages.json": {Data: []byte(`{
			"welcome": "¡Bienvenido, :name!",
			"apples": "{0} Ninguna manzana|{1} Una manzana|[2,*] :count manzanas"
		}`)},
		"es/validation.json": {Data: []byte(`{
			"required": "El campo :attribute es obligatorio.",
			"min": {"string": "El campo :attribute debe tener al menos :min caracteres."},
			"attributes": {"title": "título"}
		}`)},
		"es.json":          {Data: []byte(`{"Log out": "Cerrar sesión"}`)},
		"pt.json":          {Data: []byte(`{"messages": {"welcome": "Bem-vindo, :name!"}}`)},
		"ru/messages.json": {Data: []byte(`{"files": ":count файл|:count файла|:count файлов"}`)},
		"fr/messages.json": {Data: []byte(`{"items": ":count article|:count articles"}`)},
	}
}

func bundle(t *testing.T) *i18n.Bundle {
	t.Helper()
	b, err := i18n.New(i18n.Config{FS: files(), Default: "en"})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTranslate(t *testing.T) {
	b := bundle(t)
	es := b.For("es")
	cases := []struct{ got, want string }{
		{b.For("en").T("messages.welcome", "name", "Ann"), "Welcome, Ann!"},
		{es.T("messages.welcome", map[string]any{"name": "Ana"}), "¡Bienvenido, Ana!"},
		{es.T("Log out"), "Cerrar sesión"},
		{es.T("messages.only_en"), "English only"},                               // falls back to en
		{b.For("pt-BR").T("messages.welcome", "name", "Bia"), "Bem-vindo, Bia!"}, // base language
		{es.T("no.such.key"), "no.such.key"},
		{b.For("en").T("Hello :name and :NAME and :Name", "name", "bo"), "Hello bo and BO and Bo"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %q, want %q", i, c.got, c.want)
		}
	}
	var nilLang *i18n.Lang
	if nilLang.T("Hi :x", "x", "y") != "Hi y" {
		t.Error("nil Lang should return the key with placeholders filled")
	}
	if got := b.Locales(); len(got) != 5 || got[0] != "en" {
		t.Errorf("locales = %v", got)
	}
}

func TestChoice(t *testing.T) {
	b := bundle(t)
	cases := []struct {
		locale, key string
		n           int
		want        string
	}{
		{"en", "messages.apples", 1, "One apple"},
		{"en", "messages.apples", 5, "5 apples"},
		{"es", "messages.apples", 0, "Ninguna manzana"},
		{"es", "messages.apples", 1, "Una manzana"},
		{"es", "messages.apples", 12, "12 manzanas"},
		{"ru", "messages.files", 1, "1 файл"},
		{"ru", "messages.files", 3, "3 файла"},
		{"ru", "messages.files", 5, "5 файлов"},
		{"ru", "messages.files", 21, "21 файл"},
		{"fr", "messages.items", 0, "0 article"},
		{"fr", "messages.items", 2, "2 articles"},
	}
	for _, c := range cases {
		if got := b.For(c.locale).Choice(c.key, c.n); got != c.want {
			t.Errorf("%s %s(%d) = %q, want %q", c.locale, c.key, c.n, got, c.want)
		}
	}
}

func TestMiddleware(t *testing.T) {
	b := bundle(t)
	m, _ := session.NewManager(session.Config{Driver: "memory"})
	r := http.NewRouter()
	r.Use(m.Middleware(), b.Middleware())
	r.Get("/", func(c *http.Context) error { return c.String(200, i18n.T(c, "messages.welcome", "name", "X")) })
	r.Build()
	srv := httptest.NewServer(r)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	client := &nethttp.Client{Jar: jar}
	get := func(path, accept string) (string, string) {
		req, _ := nethttp.NewRequest("GET", srv.URL+path, nil)
		if accept != "" {
			req.Header.Set("Accept-Language", accept)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 256)
		n, _ := resp.Body.Read(buf)
		return string(buf[:n]), resp.Header.Get("Content-Language")
	}
	if body, lang := get("/", "de-DE,de;q=0.9,es;q=0.8,en;q=0.5"); body != "¡Bienvenido, X!" || lang != "es" {
		t.Errorf("negotiated = %q %q", body, lang)
	}
	if body, _ := get("/", "xx"); body != "Welcome, X!" {
		t.Errorf("default = %q", body)
	}
	if body, _ := get("/?lang=pt", "es"); body != "Bem-vindo, X!" {
		t.Errorf("query = %q", body)
	}
	// The choice sticks through the session, even against the header.
	if body, _ := get("/", "es"); body != "Bem-vindo, X!" {
		t.Errorf("remembered = %q", body)
	}
	if body, _ := get("/?lang=klingon", ""); body != "Bem-vindo, X!" {
		t.Errorf("unknown locales are ignored, got %q", body)
	}
}

func TestValidationAndViews(t *testing.T) {
	b := bundle(t)
	validation.UseTranslator(b.ValidationTranslator())
	defer validation.UseTranslator(nil)
	type post struct {
		Title string `json:"title" validate:"required|min:5"`
		Body  string `json:"body" validate:"required"`
	}
	ctx := i18n.NewContext(context.Background(), b.For("es"))
	var errs *validation.Errors
	if err := validation.Struct(ctx, &post{Title: "ab"}); !errors.As(err, &errs) {
		t.Fatal(err)
	}
	if errs.First("title") != "El campo título debe tener al menos 5 caracteres." || errs.First("body") != "El campo body es obligatorio." {
		t.Errorf("spanish messages = %v", errs.Fields())
	}
	// Without a locale in the context, the default (English) applies.
	if err := validation.Struct(context.Background(), &post{}); !errors.As(err, &errs) || errs.First("body") != "The body field is required." {
		t.Errorf("english = %v", err)
	}

	data := map[string]any{}
	r := http.NewRouter()
	r.Use(b.Middleware())
	r.Get("/", func(c *http.Context) error {
		b.ViewComposer()(c, data)
		return c.NoContent(204)
	})
	r.Build()
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept-Language", "ru")
	r.ServeHTTP(httptest.NewRecorder(), req)
	if data["locale"] != "ru" || data["lang"].(*i18n.Lang).Choice("messages.files", 2) != "2 файла" {
		t.Errorf("composer data = %v", data)
	}
}

func TestReloadAndErrors(t *testing.T) {
	fsys := files()
	b, _ := i18n.New(i18n.Config{FS: fsys, Reload: true})
	fsys["en.json"] = &fstest.MapFile{Data: []byte(`{"hi": "Hello again"}`)}
	if got := b.For("en").T("hi"); got != "Hello again" {
		t.Errorf("reload = %q", got)
	}
	bad := files()
	bad["de.json"] = &fstest.MapFile{Data: []byte(`{"n": 5}`)}
	if _, err := i18n.New(i18n.Config{FS: bad}); err == nil {
		t.Error("non-string message should fail to load")
	}
}
