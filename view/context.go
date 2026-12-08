package view

import (
	"context"
	"html/template"

	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/validation"
)

// Helpers for components that receive a context instead of template data, such
// as templ components (c.Render passes the request as the context):
//
//	templ PostForm(post models.Post) {
//		<form method="POST">
//			@templ.Raw(view.CSRFField(ctx))
//			<input name="title" value={ view.Old(ctx, "title", post.Title) }>
//			if view.Errors(ctx).Has("title") {
//				<p>{ view.Errors(ctx).First("title") }</p>
//			}
//		</form>
//	}

// CSRFToken returns the session's CSRF token.
func CSRFToken(ctx context.Context) string { return session.Token(ctx) }

// CSRFField returns the hidden _token input for forms.
func CSRFField(ctx context.Context) string {
	return `<input type="hidden" name="_token" value="` + template.HTMLEscapeString(session.Token(ctx)) + `">`
}

// Old returns a field of the input flashed by a failed submission, or def.
func Old(ctx context.Context, key string, def ...string) string {
	if s := session.From(ctx); s != nil {
		return s.Old(key, def...)
	}
	if len(def) > 0 {
		return def[0]
	}
	return ""
}

// Errors returns the validation errors flashed by a failed submission.
func Errors(ctx context.Context, bag ...string) *validation.Errors {
	return session.From(ctx).Errors(bag...)
}

// Flash returns a flashed value as a string ("" when absent).
func Flash(ctx context.Context, key string) string {
	if s := session.From(ctx); s != nil {
		return s.String(key)
	}
	return ""
}
