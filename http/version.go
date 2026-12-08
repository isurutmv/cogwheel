package http

const versionKey = "cogwheel.api.version"

// Version registers a version of an API: routes under /<v> (Version("v1",
// ...) serves /api/v1/...), named "<v>.<name>", whose handlers read the
// version with APIVersion.
//
//	r.Version("v1", func(r *http.Router) {
//		r.Get("/posts", v1.PostController{}.Index).Name("posts.index") // "v1.posts.index"
//	})
func (r *Router) Version(v string, fn func(r *Router)) {
	fn(r.Name(v + ".").Middleware(func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			SetAPIVersion(c, v)
			return next(c)
		}
	}).Prefix("/" + v))
}

// APIVersion returns the API version of the request: from the Version group
// that matched it, or from the middleware.APIVersion negotiation; "" when
// neither applies.
func APIVersion(c *Context) string {
	v, _ := c.Get(versionKey)
	s, _ := v.(string)
	return s
}

// SetAPIVersion sets the request's API version.
func SetAPIVersion(c *Context, v string) { c.Set(versionKey, v) }
