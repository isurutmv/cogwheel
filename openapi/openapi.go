// Package openapi describes an application's API as an OpenAPI 3.1 document,
// built from its routes: their paths and parameters, and the documentation set
// on them (Summary, Accepts, Returns...). Request schemas come from the request
// structs' json, form and query tags, with their validation rules turned into
// constraints (required, maxLength, format: email, enum...); response schemas
// from structs or resources.
//
//	r.Post("/posts", ctl.Store).
//		Summary("Create a post").
//		Accepts(requests.StorePostRequest{}).
//		Returns(201, resource.OneOf(resources.PostResource{}))
//
// New projects serve the document at /_cogwheel/openapi.json and a browsable
// reference at /_cogwheel/docs in development; `openapi:export` writes it.
package openapi

import (
	"context"
	"encoding/json"
	nethttp "net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/internal/naming"
	"github.com/isurutmv/cogwheel/resource"
)

// Config describes the API.
type Config struct {
	Title       string
	Version     string // the API's version (default "1.0.0")
	Description string
	// Servers are base URLs, e.g. the app's URL.
	Servers []string
	// Include picks the routes to describe (default: those under /api).
	Include func(http.RouteInfo) bool
}

// Document is an OpenAPI document.
type Document struct {
	OpenAPI    string                           `json:"openapi"`
	Info       Info                             `json:"info"`
	Servers    []Server                         `json:"servers,omitempty"`
	Paths      map[string]map[string]*Operation `json:"paths"`
	Components Components                       `json:"components"`
	Tags       []Tag                            `json:"tags,omitempty"`
}

// Info describes the API.
type Info struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// Server is a base URL.
type Server struct {
	URL string `json:"url"`
}

// Tag groups operations.
type Tag struct {
	Name string `json:"name"`
}

// Components holds shared schemas and security schemes.
type Components struct {
	Schemas         map[string]*Schema        `json:"schemas,omitempty"`
	SecuritySchemes map[string]SecurityScheme `json:"securitySchemes,omitempty"`
}

// SecurityScheme is how clients authenticate.
type SecurityScheme struct {
	Type   string `json:"type"`
	Scheme string `json:"scheme,omitempty"`
}

// Operation is one method of one path.
type Operation struct {
	OperationID string                `json:"operationId,omitempty"`
	Summary     string                `json:"summary,omitempty"`
	Description string                `json:"description,omitempty"`
	Tags        []string              `json:"tags,omitempty"`
	Parameters  []Parameter           `json:"parameters,omitempty"`
	RequestBody *RequestBody          `json:"requestBody,omitempty"`
	Responses   map[string]*Response  `json:"responses"`
	Security    []map[string][]string `json:"security,omitempty"`
	Deprecated  bool                  `json:"deprecated,omitempty"`
}

// Parameter is a path, query or header parameter.
type Parameter struct {
	Name     string  `json:"name"`
	In       string  `json:"in"`
	Required bool    `json:"required,omitempty"`
	Schema   *Schema `json:"schema"`
}

// RequestBody is a request's body.
type RequestBody struct {
	Required bool                 `json:"required,omitempty"`
	Content  map[string]MediaType `json:"content"`
}

// Response is a documented response.
type Response struct {
	Description string               `json:"description"`
	Content     map[string]MediaType `json:"content,omitempty"`
}

// MediaType is a body's schema.
type MediaType struct {
	Schema *Schema `json:"schema"`
}

var versionSegment = regexp.MustCompile(`^v[0-9]+$`)

func isAPIRoute(rt http.RouteInfo) bool {
	return rt.Pattern == "/api" || strings.HasPrefix(rt.Pattern, "/api/")
}

// Generate describes the routes of r.
func Generate(r *http.Router, cfg Config) *Document {
	if cfg.Version == "" {
		cfg.Version = "1.0.0"
	}
	if cfg.Title == "" {
		cfg.Title = "API"
	}
	include := cfg.Include
	if include == nil {
		include = isAPIRoute
	}
	doc := &Document{
		OpenAPI: "3.1.0",
		Info:    Info{Title: cfg.Title, Version: cfg.Version, Description: cfg.Description},
		Paths:   map[string]map[string]*Operation{},
	}
	for _, s := range cfg.Servers {
		doc.Servers = append(doc.Servers, Server{URL: strings.TrimRight(s, "/")})
	}
	g := &generator{s: newSchemas(), ids: map[string]bool{}}
	tags := map[string]bool{}
	routes := r.Routes()
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].Pattern < routes[j].Pattern })
	for _, rt := range routes {
		if !include(rt) || rt.Doc.Hidden {
			continue
		}
		path := openAPIPath(rt.Pattern)
		for _, m := range rt.Methods {
			if m == nethttp.MethodHead || m == nethttp.MethodOptions {
				continue
			}
			op := g.operation(rt, m)
			if doc.Paths[path] == nil {
				doc.Paths[path] = map[string]*Operation{}
			}
			doc.Paths[path][strings.ToLower(m)] = op
			for _, t := range op.Tags {
				tags[t] = true
			}
			if len(op.Security) > 0 {
				g.secured = true
			}
		}
	}
	for t := range tags {
		doc.Tags = append(doc.Tags, Tag{Name: t})
	}
	sort.Slice(doc.Tags, func(i, j int) bool { return doc.Tags[i].Name < doc.Tags[j].Name })
	doc.Components.Schemas = g.s.components
	if g.validation {
		doc.Components.Schemas["ValidationError"] = validationError()
	}
	if g.secured {
		doc.Components.SecuritySchemes = map[string]SecurityScheme{"bearerAuth": {Type: "http", Scheme: "bearer"}}
	}
	return doc
}

// JSON renders the document, indented.
func (d *Document) JSON() ([]byte, error) { return json.MarshalIndent(d, "", "  ") }

func openAPIPath(pattern string) string {
	return strings.ReplaceAll(pattern, "...}", "}")
}

type generator struct {
	s          *schemas
	ids        map[string]bool
	secured    bool
	validation bool
}

func (g *generator) operation(rt http.RouteInfo, method string) *Operation {
	d := rt.Doc
	op := &Operation{
		OperationID: g.operationID(rt, method),
		Summary:     d.Summary,
		Description: d.Description,
		Tags:        d.Tags,
		Deprecated:  d.Deprecated,
		Responses:   map[string]*Response{},
	}
	if op.Summary == "" {
		op.Summary = summarize(rt, method)
	}
	if len(op.Tags) == 0 {
		op.Tags = []string{defaultTag(rt.Pattern)}
	}
	for _, p := range rt.Params {
		op.Parameters = append(op.Parameters, Parameter{Name: p, In: "path", Required: true, Schema: &Schema{Type: "string"}})
	}
	if d.Request != nil {
		g.request(op, reflect.TypeOf(d.Request), method)
	}
	for _, resp := range d.Responses {
		op.Responses[strconv.Itoa(resp.Status)] = g.response(resp)
	}
	if len(op.Responses) == 0 {
		code := "200"
		if method == nethttp.MethodPost {
			code = "201"
		}
		if method == nethttp.MethodDelete {
			code = "204"
		}
		op.Responses[code] = &Response{Description: statusText(code)}
	}
	if d.Request != nil && op.Responses["422"] == nil {
		op.Responses["422"] = &Response{Description: "The input is invalid.",
			Content: map[string]MediaType{"application/json": {Schema: ref("ValidationError")}}}
		g.validation = true
	}
	if d.Secured {
		op.Security = []map[string][]string{{"bearerAuth": {}}}
		if op.Responses["401"] == nil {
			op.Responses["401"] = &Response{Description: "Unauthenticated: send a valid API token."}
		}
	}
	return op
}

func (g *generator) operationID(rt http.RouteInfo, method string) string {
	id := rt.Name
	if id == "" {
		id = strings.ToLower(method) + strings.NewReplacer("/", "_", "{", "", "}", "", ".", "").Replace(rt.Pattern)
	}
	if g.ids[id] {
		id += "." + strings.ToLower(method)
	}
	g.ids[id] = true
	return id
}

// summarize makes a summary from a route name like "api.posts.store".
func summarize(rt http.RouteInfo, method string) string {
	if rt.Name == "" {
		return method + " " + rt.Pattern
	}
	parts := strings.Split(rt.Name, ".")
	for len(parts) > 1 && (parts[0] == "api" || versionSegment.MatchString(parts[0])) {
		parts = parts[1:]
	}
	if len(parts) == 1 {
		return naming.Title(parts[0])
	}
	subject := strings.Join(parts[:len(parts)-1], " ")
	switch action := parts[len(parts)-1]; action {
	case "index":
		return "List " + naming.Plural(naming.Singular(subject))
	case "store":
		return "Create a " + naming.Singular(subject)
	case "show":
		return "Get a " + naming.Singular(subject)
	case "update":
		return "Update a " + naming.Singular(subject)
	case "destroy":
		return "Delete a " + naming.Singular(subject)
	default:
		return naming.Title(subject + " " + action)
	}
}

// defaultTag groups a route by the first path segment after /api and the
// version.
func defaultTag(pattern string) string {
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	for len(segs) > 1 && (segs[0] == "api" || versionSegment.MatchString(segs[0])) {
		segs = segs[1:]
	}
	if len(segs) == 0 || segs[0] == "" || strings.HasPrefix(segs[0], "{") {
		return "default"
	}
	return segs[0]
}

func (g *generator) request(op *Operation, t reflect.Type, method string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	inQuery := method == nethttp.MethodGet || method == nethttp.MethodHead || method == nethttp.MethodDelete
	hasBody := false
	files := false
	for _, f := range fields(t) {
		switch {
		case f.in == "path":
			continue // the route's own parameters
		case f.in == "query" || f.in == "header" || (inQuery && f.in == "body"):
			in := f.in
			if in == "body" {
				in = "query"
			}
			sc := g.s.of(f.typ)
			required := applyRules(sc, f.typ, f.rules, f.each)
			op.Parameters = append(op.Parameters, Parameter{Name: f.name, In: in, Required: required, Schema: sc})
		default:
			hasBody = true
			if f.typ == fileType || (f.typ.Kind() == reflect.Slice && f.typ.Elem() == fileType) {
				files = true
			}
		}
	}
	if !hasBody {
		return
	}
	body := g.s.object(t, func(f field) bool { return f.in == "body" })
	if t.Name() != "" {
		name := g.s.name(t)
		g.s.components[name] = body
		body = ref(name)
	}
	contentType := "application/json"
	if files {
		contentType = "multipart/form-data"
	}
	op.RequestBody = &RequestBody{Required: true, Content: map[string]MediaType{contentType: {Schema: body}}}
}

func (g *generator) response(r http.RouteResponse) *Response {
	desc := r.Description
	if desc == "" {
		desc = statusText(strconv.Itoa(r.Status))
	}
	out := &Response{Description: desc}
	if r.Body == nil {
		return out
	}
	out.Content = map[string]MediaType{"application/json": {Schema: g.body(r.Body)}}
	return out
}

// body describes a response body: a resource shape, an example map (whose
// values may be shapes) or a Go value.
func (g *generator) body(v any) *Schema {
	switch x := v.(type) {
	case resource.Shape:
		return g.shape(x)
	case map[string]any:
		sc := &Schema{Type: "object", Properties: map[string]*Schema{}}
		for k, e := range x {
			sc.Properties[k] = g.body(e)
			sc.Required = append(sc.Required, k)
		}
		sort.Strings(sc.Required)
		return sc
	case nil:
		return &Schema{}
	}
	return g.s.of(reflect.TypeOf(v))
}

func statusText(code string) string {
	n, _ := strconv.Atoi(code)
	if t := nethttp.StatusText(n); t != "" {
		return t
	}
	return "Response"
}

// shape describes a resource document.
func (g *generator) shape(s resource.Shape) *Schema {
	item := g.transformerSchema(s.Transformer)
	obj := func(props map[string]*Schema, required ...string) *Schema {
		return &Schema{Type: "object", Properties: props, Required: required}
	}
	list := &Schema{Type: "array", Items: item}
	str, num := &Schema{Type: []string{"string", "null"}}, &Schema{Type: "integer"}
	switch s.Kind {
	case resource.KindNested:
		return item
	case resource.KindMany:
		return obj(map[string]*Schema{"data": list}, "data")
	case resource.KindPaginated:
		return obj(map[string]*Schema{
			"data":  list,
			"links": obj(map[string]*Schema{"first": str, "last": str, "prev": str, "next": str}),
			"meta": obj(map[string]*Schema{"current_page": num, "per_page": num, "total": num, "last_page": num,
				"from": num, "to": num, "path": {Type: "string"}}),
		}, "data", "links", "meta")
	case resource.KindCursorPaginated:
		return obj(map[string]*Schema{
			"data":  list,
			"links": obj(map[string]*Schema{"prev": str, "next": str}),
			"meta":  obj(map[string]*Schema{"per_page": num, "next_cursor": str, "prev_cursor": str, "path": {Type: "string"}}),
		}, "data", "links", "meta")
	default:
		return obj(map[string]*Schema{"data": item}, "data")
	}
}

// transformerSchema learns a resource's fields by transforming an empty value
// of the type it takes, in a throwaway request.
func (g *generator) transformerSchema(t any) *Schema {
	tv := reflect.ValueOf(t)
	if !tv.IsValid() {
		return &Schema{Type: "object"}
	}
	name := strings.TrimPrefix(tv.Type().Name(), "*")
	if name != "" {
		if _, done := g.s.components[name]; done {
			return ref(name)
		}
	}
	m := tv.MethodByName("Transform")
	if !m.IsValid() || m.Type().NumIn() != 2 {
		return &Schema{Type: "object"}
	}
	arg := m.Type().In(1)
	var in reflect.Value
	if arg.Kind() == reflect.Pointer {
		in = reflect.New(arg.Elem())
	} else {
		in = reflect.Zero(arg)
	}
	var out resource.Map
	func() {
		defer func() { _ = recover() }() // a resource that needs real data
		r := http.NewRouter()
		r.Get("/", func(c *http.Context) error {
			res := m.Call([]reflect.Value{reflect.ValueOf(c), in})
			out, _ = res[0].Interface().(resource.Map)
			return nil
		})
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), nethttp.MethodGet, "/", nil))
	}()
	sc := g.mapSchema(out)
	if name == "" {
		return sc
	}
	g.s.components[name] = sc
	return ref(name)
}

// mapSchema describes a resource.Map from the types of its values.
func (g *generator) mapSchema(m resource.Map) *Schema {
	sc := &Schema{Type: "object", Properties: map[string]*Schema{}}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		if v == resource.Missing {
			continue
		}
		switch x := v.(type) {
		case resource.Map:
			sc.Properties[k] = g.mapSchema(x)
		case []resource.Map:
			item := &Schema{Type: "object"}
			if len(x) > 0 {
				item = g.mapSchema(x[0])
			}
			sc.Properties[k] = &Schema{Type: "array", Items: item}
		case nil:
			sc.Properties[k] = &Schema{}
		default:
			sc.Properties[k] = g.s.of(reflect.TypeOf(v))
		}
		if !isNullable(sc.Properties[k]) {
			sc.Required = append(sc.Required, k)
		}
	}
	return sc
}

func isNullable(sc *Schema) bool {
	list, ok := sc.Type.([]string)
	return ok && slices.Contains(list, "null")
}

func validationError() *Schema {
	return &Schema{Type: "object", Required: []string{"message", "errors"}, Properties: map[string]*Schema{
		"message": {Type: "string"},
		"errors": {Type: "object", Description: "The first messages for each invalid field.",
			AdditionalProperties: &Schema{Type: "array", Items: &Schema{Type: "string"}}},
	}}
}
