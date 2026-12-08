package http

// RouteDoc documents a route for API documentation; the openapi package turns
// the routes into an OpenAPI description. Set it with the Route methods:
//
//	r.Post("/posts", ctl.Store).
//		Summary("Create a post").
//		Accepts(requests.StorePostRequest{}).
//		Returns(201, resource.OneOf(resources.PostResource{}))
type RouteDoc struct {
	Summary     string
	Description string
	Tags        []string
	// Request is the input: a struct whose json, form, query and validate tags
	// describe the body or query parameters.
	Request any
	// Responses, by status code, in the order given.
	Responses  []RouteResponse
	Deprecated bool
	// Secured routes need an API token (Authorization: Bearer).
	Secured bool
	// Hidden routes are left out of API documentation.
	Hidden bool
}

// RouteResponse is a documented response.
type RouteResponse struct {
	Status      int
	Body        any // a struct, a resource shape (resource.OneOf...) or nil
	Description string
}

// groupDoc holds documentation that applies to every route of a group.
type groupDoc struct {
	tags    []string
	secured bool
	hidden  bool
}

func (rt *Route) doc() *RouteDoc {
	if rt.docs == nil {
		rt.docs = &RouteDoc{}
	}
	return rt.docs
}

// Summary sets the route's one-line summary in API documentation.
func (rt *Route) Summary(s string) *Route {
	rt.doc().Summary = s
	return rt
}

// Describe sets the route's longer description (Markdown) in API documentation.
func (rt *Route) Describe(s string) *Route {
	rt.doc().Description = s
	return rt
}

// Tags groups the route in API documentation (by default, by the first path
// segment after /api and the version).
func (rt *Route) Tags(tags ...string) *Route {
	rt.doc().Tags = append(rt.doc().Tags, tags...)
	return rt
}

// Accepts documents the route's input: a value of the struct the handler
// validates or binds.
func (rt *Route) Accepts(v any) *Route {
	rt.doc().Request = v
	return rt
}

// Returns documents a response: its status, its body (a struct, a resource
// shape such as resource.OneOf(PostResource{}), or nil) and a description.
func (rt *Route) Returns(status int, body any, description ...string) *Route {
	r := RouteResponse{Status: status, Body: body}
	if len(description) > 0 {
		r.Description = description[0]
	}
	rt.doc().Responses = append(rt.doc().Responses, r)
	return rt
}

// Deprecated marks the route deprecated in API documentation.
func (rt *Route) Deprecated() *Route {
	rt.doc().Deprecated = true
	return rt
}

// Secured documents that the route needs an API token.
func (rt *Route) Secured() *Route {
	rt.doc().Secured = true
	return rt
}

// Undocumented leaves the route out of API documentation.
func (rt *Route) Undocumented() *Route {
	rt.doc().Hidden = true
	return rt
}

// Doc returns the route's documentation, with its groups' tags and flags.
func (rt *Route) Doc() RouteDoc {
	var d RouteDoc
	if rt.docs != nil {
		d = *rt.docs
		d.Tags = append([]string(nil), rt.docs.Tags...)
		d.Responses = append([]RouteResponse(nil), rt.docs.Responses...)
	}
	for g := rt.group; g != nil; g = g.parent {
		if g.doc == nil {
			continue
		}
		d.Tags = append(d.Tags, g.doc.tags...)
		d.Secured = d.Secured || g.doc.secured
		d.Hidden = d.Hidden || g.doc.hidden
	}
	return d
}

func (r *Router) withDoc(fn func(d *groupDoc)) *Router {
	child := r.child()
	child.doc = &groupDoc{}
	fn(child.doc)
	return child
}

// Tags returns a group whose routes are tagged in API documentation.
func (r *Router) Tags(tags ...string) *Router {
	return r.withDoc(func(d *groupDoc) { d.tags = tags })
}

// Secured returns a group whose routes are documented as needing an API token
// (put it next to the auth middleware: r.Middleware(auth.Authenticate("api")).Secured()).
func (r *Router) Secured() *Router {
	return r.withDoc(func(d *groupDoc) { d.secured = true })
}

// Undocumented returns a group whose routes are left out of API documentation.
func (r *Router) Undocumented() *Router {
	return r.withDoc(func(d *groupDoc) { d.hidden = true })
}
