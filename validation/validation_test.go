package validation

import (
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

func errsOf(t *testing.T, err error) *Errors {
	t.Helper()
	if err == nil {
		return NewErrors()
	}
	var e *Errors
	if !errors.As(err, &e) {
		t.Fatalf("expected *Errors, got %T: %v", err, err)
	}
	return e
}

type signup struct {
	Name                 string   `json:"name" validate:"required|max:10"`
	Email                string   `json:"email" validate:"required|email"`
	Age                  int      `json:"age" validate:"required|between:18,99"`
	Password             string   `json:"password" validate:"required|min:8|confirmed"`
	PasswordConfirmation string   `json:"password_confirmation"`
	Website              string   `json:"website" validate:"url"`
	Role                 string   `json:"role" validate:"in:admin,member"`
	Tags                 []string `json:"tags" validate:"max:2" each:"alpha_dash|max:5"`
	Terms                bool     `form:"terms" validate:"accepted"`
	Nickname             *string  `json:"nickname" validate:"min:3"`
}

func TestStructRules(t *testing.T) {
	ok := signup{Name: "Ann", Email: "ann@example.com", Age: 30, Password: "secret123", PasswordConfirmation: "secret123",
		Role: "member", Tags: []string{"go"}, Terms: true}
	if err := Struct(ctx, &ok); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}

	nick := "x"
	bad := signup{Name: "Bartholomew Jr", Email: "not-an-email", Age: 12, Password: "short", PasswordConfirmation: "other",
		Website: "nope", Role: "root", Tags: []string{"ok", "bad tag", "toolong!"}, Nickname: &nick}
	e := errsOf(t, Struct(ctx, &bad))
	want := map[string]string{
		"name":     "The name field must not be greater than 10 characters.",
		"email":    "The email field must be a valid email address.",
		"age":      "The age field must be between 18 and 99.",
		"website":  "The website field must be a valid URL.",
		"role":     "The selected role is invalid.",
		"tags":     "The tags field must not have more than 2 items.",
		"tags.1":   "The tags field must only contain letters, numbers, dashes, and underscores.",
		"terms":    "The terms field must be accepted.",
		"nickname": "The nickname field must be at least 3 characters.",
	}
	for field, msg := range want {
		if got := e.First(field); got != msg {
			t.Errorf("%s: got %q, want %q", field, got, msg)
		}
	}
	if got := e.Get("password"); len(got) != 2 || got[1] != "The password field confirmation does not match." {
		t.Errorf("password = %v", got)
	}
	if len(e.Get("tags.2")) != 2 {
		t.Errorf("tags.2 = %v", e.Get("tags.2"))
	}
}

func TestRequiredAndEmpty(t *testing.T) {
	type in struct {
		Name  string  `json:"name" validate:"required"`
		Count int     `json:"count" validate:"required"`
		Opt   *int    `json:"opt" validate:"required"`
		Bio   string  `json:"bio" validate:"email"` // optional: skipped when empty
		Score float64 `json:"score" validate:"min:1"`
	}
	zero := 0
	e := errsOf(t, Struct(ctx, &in{Name: "   ", Opt: &zero}))
	if !e.Has("name") || !e.Has("count") || e.Has("opt") || e.Has("bio") {
		t.Errorf("errors = %v", e.Fields())
	}
	// Numbers are never "empty", so min still applies to 0.
	if e.First("score") != "The score field must be at least 1." {
		t.Errorf("score = %q", e.First("score"))
	}
	// required stops further checks of the field.
	type one struct {
		Email string `json:"email" validate:"required|email|max:3"`
	}
	if got := errsOf(t, Struct(ctx, &one{})).Get("email"); len(got) != 1 {
		t.Errorf("email = %v", got)
	}
}

func TestCrossField(t *testing.T) {
	type in struct {
		Type    string    `json:"type" validate:"required|in:person,company"`
		Company string    `json:"company" validate:"required_if:type,company"`
		Start   time.Time `json:"start" validate:"required"`
		End     string    `json:"end" validate:"required|date|after:start"`
		Phone   string    `json:"phone" validate:"required_without:email"`
		Email   string    `json:"email"`
		Low     int       `json:"low"`
		High    int       `json:"high" validate:"gt:low"`
		Same    string    `json:"same" validate:"same:type"`
	}
	start := time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC)
	e := errsOf(t, Struct(ctx, &in{Type: "company", Start: start, End: "2025-01-01", Low: 5, High: 3, Same: "x"}))
	for field, msg := range map[string]string{
		"company": "The company field is required when type is company.",
		"end":     "The end field must be a date after start.",
		"phone":   "The phone field is required when email is not present.",
		"high":    "The high field must be greater than 5.",
		"same":    "The same field must match type.",
	} {
		if got := e.First(field); got != msg {
			t.Errorf("%s: got %q, want %q", field, got, msg)
		}
	}
	if err := Struct(ctx, &in{Type: "person", Start: start, End: "2025-02-01", Email: "a@b.co", Low: 1, High: 2, Same: "person"}); err != nil {
		t.Errorf("valid cross-field input rejected: %v", err)
	}
}

type address struct {
	City string `json:"city" validate:"required"`
	Zip  string `json:"zip" validate:"digits:5"`
}

type item struct {
	SKU string `json:"sku" validate:"required|uppercase"`
	Qty int    `json:"qty" validate:"min:1"`
}

type order struct {
	Address address  `json:"address"`
	Billing *address `json:"billing"`
	Items   []item   `json:"items" validate:"required|min:1"`
}

func TestNested(t *testing.T) {
	e := errsOf(t, Struct(ctx, &order{Address: address{Zip: "12a"}, Items: []item{{SKU: "AB", Qty: 1}, {SKU: "ab", Qty: 0}}}))
	for _, k := range []string{"address.city", "address.zip", "items.1.sku", "items.1.qty"} {
		if !e.Has(k) {
			t.Errorf("missing error for %s; got %v", k, e.Fields())
		}
	}
	if e.Has("billing.city") || e.Has("items.0.sku") {
		t.Errorf("unexpected errors: %v", e.Fields())
	}
	if !errsOf(t, Struct(ctx, &order{Address: address{City: "x"}})).Has("items") {
		t.Error("empty items should fail required")
	}
}

type hooked struct {
	ID    int    `json:"id"`
	Email string `json:"email" validate:"required"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

func (h *hooked) Rules(context.Context) map[string]string {
	return map[string]string{"email": "required|email|max:" + "5"}
}
func (h *hooked) Messages() map[string]string {
	return map[string]string{"email.email": "We need a real :attribute.", "max": ":Attribute is too long (:max)."}
}
func (h *hooked) Attributes() map[string]string { return map[string]string{"email": "e-mail address"} }
func (h *hooked) After(_ context.Context, errs *Errors) {
	if h.End < h.Start {
		errs.Add("end", "The end must come after the start.")
	}
}

func TestHooks(t *testing.T) {
	e := errsOf(t, Struct(ctx, &hooked{Email: "nope-too-long", Start: 5, End: 1}))
	got := e.Get("email")
	if len(got) != 2 || got[0] != "We need a real e-mail address." || got[1] != "E-mail address is too long (5)." {
		t.Errorf("email = %q", got)
	}
	if e.First("end") != "The end must come after the start." {
		t.Errorf("after hook: %v", e.Fields())
	}
}

func TestMapAndValue(t *testing.T) {
	data := map[string]any{
		"title": "Hi",
		"price": "abc",
		"qty":   "3",
		"tags":  []any{"go", "", "a very long tag"},
		"user":  map[string]any{"email": "bad"},
	}
	e := errsOf(t, Map(ctx, data, map[string]string{
		"title":      "required|min:3",
		"price":      "required|numeric",
		"qty":        "integer|max:2",
		"tags.*":     "required|max:5",
		"user.email": "email",
		"missing":    "required",
	}))
	for _, k := range []string{"title", "price", "tags.1", "tags.2", "user.email", "missing"} {
		if !e.Has(k) {
			t.Errorf("missing error for %s: %v", k, e.Fields())
		}
	}
	// "3" is compared as a number because of the integer rule.
	if e.First("qty") != "The qty field must not be greater than 2." {
		t.Errorf("qty = %q", e.First("qty"))
	}
	if err := Value(ctx, "email", "ann@example.com", "required|email"); err != nil {
		t.Errorf("Value: %v", err)
	}
}

type fakeDB struct{ taken map[string]bool }

func (f fakeDB) CountMatching(_ context.Context, table, column string, value any, ignoreColumn string, ignore any) (int64, error) {
	key := table + "." + column + "=" + value.(string)
	if f.taken[key] && (ignoreColumn != "id" || ignore != "7") {
		return 1, nil
	}
	return 0, nil
}

func TestDatabaseRules(t *testing.T) {
	type in struct {
		Email string `json:"email" validate:"unique:users"`
		Team  string `json:"team" validate:"exists:teams,slug"`
	}
	UsePresenceVerifier(nil)
	if err := Struct(ctx, &in{Email: "x"}); err == nil || errors.As(err, new(*Errors)) {
		t.Errorf("without a verifier unique should fail loudly, got %v", err)
	}
	UsePresenceVerifier(fakeDB{taken: map[string]bool{"users.email=ann@x.io": true, "teams.slug=core": true}})
	defer UsePresenceVerifier(nil)
	e := errsOf(t, Struct(ctx, &in{Email: "ann@x.io", Team: "ghost"}))
	if e.First("email") != "The email has already been taken." || e.First("team") != "The selected team is invalid." {
		t.Errorf("db rules: %v", e.Fields())
	}
	if err := Struct(ctx, &in{Email: "new@x.io", Team: "core"}); err != nil {
		t.Errorf("valid db input rejected: %v", err)
	}
	type update struct {
		Email string `json:"email" validate:"unique:users,email,7"`
	}
	if err := Struct(ctx, &update{Email: "ann@x.io"}); err != nil {
		t.Errorf("unique with ignore: %v", err)
	}
}

func TestFiles(t *testing.T) {
	file := func(name string, size int64, ct string) *multipart.FileHeader {
		return &multipart.FileHeader{Filename: name, Size: size, Header: textproto.MIMEHeader{"Content-Type": {ct}}}
	}
	type in struct {
		Avatar *multipart.FileHeader `form:"avatar" validate:"required|image|max:100"`
		Doc    *multipart.FileHeader `form:"doc" validate:"mimes:pdf,docx|mimetypes:application/*"`
	}
	e := errsOf(t, Struct(ctx, &in{Avatar: file("a.exe", 300*1024, "application/octet-stream"), Doc: file("x.txt", 1, "text/plain")}))
	if e.First("avatar") != "The avatar field must be an image." || len(e.Get("avatar")) != 2 || len(e.Get("doc")) != 2 {
		t.Errorf("files: %v", e.Fields())
	}
	if !strings.Contains(e.Get("avatar")[1], "100 kilobytes") {
		t.Errorf("file size message = %q", e.Get("avatar")[1])
	}
	if err := Struct(ctx, &in{Avatar: file("me.PNG", 1024, "image/png"), Doc: file("cv.pdf", 1, "application/pdf")}); err != nil {
		t.Errorf("valid files rejected: %v", err)
	}
}

func TestMiscRules(t *testing.T) {
	cases := []struct {
		rules string
		good  []any
		bad   []any
	}{
		{"alpha", []any{"abcÉ"}, []any{"ab1"}},
		{"alpha_num", []any{"ab1"}, []any{"ab-1"}},
		{"uuid", []any{"7c9e6679-7425-40de-944b-e07fc1f90ae7"}, []any{"nope"}},
		{"ip", []any{"10.0.0.1", "::1"}, []any{"999.1.1.1"}},
		{"ipv4", []any{"10.0.0.1"}, []any{"::1"}},
		{"json", []any{`{"a":1}`}, []any{"{nope"}},
		{"regex:/^[a-z]+$/i", []any{"AbC"}, []any{"ab1"}},
		{"not_regex:^admin", []any{"user"}, []any{"admin1"}},
		{"starts_with:foo,bar", []any{"barn"}, []any{"baz"}},
		{"date_format:2006-01-02", []any{"2025-03-04"}, []any{"03/04/2025"}},
		{"before:2030-01-01", []any{"2029-12-31"}, []any{"2031-01-01"}},
		{"hex_color", []any{"#fff", "#a1b2c3"}, []any{"fff", "#ggg"}},
		{"distinct", []any{[]string{"a", "b"}}, []any{[]string{"a", "a"}}},
		{"boolean", []any{"yes", "0", true}, []any{"maybe"}},
		{"size:3", []any{"abc", []int{1, 2, 3}}, []any{"ab"}},
		{"digits_between:2,4", []any{"123"}, []any{"1", "12345", "-12"}},
		{"lowercase", []any{"abc"}, []any{"aBc"}},
		{"timezone", []any{"Europe/Paris"}, []any{"Mars/Base"}},
		{"declined", []any{"no", false}, []any{"yes"}},
		{"different:other", []any{"x"}, []any{"same"}},
	}
	for _, c := range cases {
		for _, v := range c.good {
			if err := Map(ctx, map[string]any{"f": v, "other": "same"}, map[string]string{"f": c.rules}); err != nil {
				t.Errorf("%s should accept %#v: %v", c.rules, v, err)
			}
		}
		for _, v := range c.bad {
			if err := Map(ctx, map[string]any{"f": v, "other": "same"}, map[string]string{"f": c.rules}); err == nil {
				t.Errorf("%s should reject %#v", c.rules, v)
			}
		}
	}
}

func TestCustomRulesAndTranslator(t *testing.T) {
	Register("slug", func(f *Field) (bool, error) {
		return !strings.ContainsAny(f.String(), " _"), nil
	}, "The :attribute must be a slug.")
	type in struct {
		Slug string `json:"slug" validate:"slug"`
		Name string `json:"name" validate:"required"`
		Bad  string `json:"bad" validate:"nonexistent"`
	}
	type ok struct {
		Slug string `json:"slug" validate:"slug"`
		Name string `json:"name" validate:"required"`
	}
	if err := Struct(ctx, &in{Slug: "x", Name: "y", Bad: "z"}); err == nil || !strings.Contains(err.Error(), "unknown rule") {
		t.Errorf("unknown rule err = %v", err)
	}
	UseTranslator(func(_ context.Context, key string) (string, bool) {
		switch key {
		case "validation.required":
			return "El campo :attribute es obligatorio.", true
		case "validation.attributes.name":
			return "nombre", true
		}
		return "", false
	})
	defer UseTranslator(nil)
	e := errsOf(t, Struct(ctx, &ok{Slug: "not a slug"}))
	if e.First("slug") != "The slug must be a slug." || e.First("name") != "El campo nombre es obligatorio." {
		t.Errorf("messages = %v", e.Fields())
	}
}

func TestErrorsJSONAndSummary(t *testing.T) {
	e := NewErrors()
	e.Add("title", "The title field is required.")
	e.Add("body", "The body field is required.")
	e.Add("body", "Another.")
	if e.Error() != "The title field is required. (and 2 more errors)" || e.StatusCode() != 422 || e.Count() != 3 {
		t.Errorf("summary = %q", e.Error())
	}
	b, _ := json.Marshal(e)
	want := `{"message":"The title field is required. (and 2 more errors)","errors":{"body":["The body field is required.","Another."],"title":["The title field is required."]}}`
	if string(b) != want {
		t.Errorf("json = %s", b)
	}
	back := FromMap(e.Fields(), e.Keys()...)
	if back.First("title") != e.First("title") || back.Keys()[0] != "title" {
		t.Errorf("FromMap = %v", back.Fields())
	}
}

func BenchmarkStruct(b *testing.B) {
	in := signup{Name: "Ann", Email: "ann@example.com", Age: 30, Password: "secret123", PasswordConfirmation: "secret123",
		Role: "member", Tags: []string{"go"}, Terms: true}
	b.ReportAllocs()
	for b.Loop() {
		if err := Struct(ctx, &in); err != nil {
			b.Fatal(err)
		}
	}
}
