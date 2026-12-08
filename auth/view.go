package auth

import (
	"context"

	"github.com/isurutmv/cogwheel/http"
)

// Authorizer answers "can the user do this?" for templates; the authz package
// installs one.
type Authorizer func(ctx context.Context, u Authenticatable, ability string, args ...any) bool

var authorizer Authorizer

// SetAuthorizer installs the function behind {{.auth.Can}} in templates.
func SetAuthorizer(fn Authorizer) { authorizer = fn }

// View gives templates the request's authentication state as .auth:
//
//	{{if .auth.Check}}Hello, {{.auth.User.Name}}{{else}}<a href="/login">Log in</a>{{end}}
//	{{if .auth.Can "update" .post}}<a href="...">Edit</a>{{end}}
type View struct{ c *http.Context }

// Check reports whether someone is logged in.
func (v View) Check() bool { return Check(v.c) }

// Guest reports whether nobody is logged in.
func (v View) Guest() bool { return !Check(v.c) }

// User returns the logged-in user, or nil.
func (v View) User() any { return Current(v.c) }

// ID returns the logged-in user's ID, or nil.
func (v View) ID() any { return ID(v.c) }

// Can asks the authorizer (gates and policies) whether the user may do ability.
func (v View) Can(ability string, args ...any) bool {
	u := Current(v.c)
	if u == nil || authorizer == nil {
		return false
	}
	return authorizer(v.c, u, ability, args...)
}

// ViewComposer exposes View as .auth: engine.Composer(auth.ViewComposer()).
func ViewComposer() func(c *http.Context, data map[string]any) {
	return func(c *http.Context, data map[string]any) { data["auth"] = View{c} }
}
