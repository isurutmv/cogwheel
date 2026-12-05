// Package validation checks input against Laravel-style rules written in struct
// tags:
//
//	type StorePost struct {
//		Title   string   `form:"title"   validate:"required|max:255"`
//		Email   string   `form:"email"   validate:"required|email|unique:users,email"`
//		Tags    []string `form:"tags"    validate:"max:5" each:"alpha_dash|max:20"`
//		Publish *bool    `form:"publish" validate:"required|boolean"`
//	}
//
//	if err := validation.Struct(ctx, &req); err != nil {
//		return err // *validation.Errors: a 422 with {"message", "errors"} in handlers
//	}
//
// In HTTP handlers, c.Validate(&req) binds the request and validates in one step.
//
// Fields are optional unless marked required: other rules are skipped when a
// value is empty (nil, "" or whitespace, or an empty slice or map). Numbers and
// booleans are never empty, so `required` rejects their zero value; use a
// pointer (*int, *bool) when zero is a valid answer.
//
// Errors are keyed by the input name: the field's json tag, else its form tag,
// else its snake_case name. Nested structs and slices of structs are validated
// too, with keys like "address.city" and "items.0.qty".
package validation
