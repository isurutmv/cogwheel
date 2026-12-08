package http

import "github.com/isurutmv/cogwheel/validation"

// Validate binds the request into v (see Bind) and validates it with its
// `validate` tags (see the validation package). It is the usual first line of a
// controller action:
//
//	var req requests.StorePost
//	if err := c.Validate(&req); err != nil {
//		return err
//	}
//
// v may implement these hooks, Laravel form-request style:
//
//	Prepare(c *http.Context) error   // normalize input before validating
//	Authorize(c *http.Context) bool  // false answers 403 Forbidden
//
// plus the validation package's Rules, Messages, Attributes and After.
//
// When validation fails, returning the error gives JSON clients a 422 with
// {"message", "errors"}; browsers are redirected back to the form with the
// errors and their input, when the session middleware is installed.
func (c *Context) Validate(v any) error {
	if err := c.Bind(v); err != nil {
		return err
	}
	if p, ok := v.(interface{ Prepare(c *Context) error }); ok {
		if err := p.Prepare(c); err != nil {
			return err
		}
	}
	if a, ok := v.(interface{ Authorize(c *Context) bool }); ok && !a.Authorize(c) {
		return ErrForbidden
	}
	return validation.Struct(c, v)
}

// ValidationResponder answers a browser request that failed validation. The
// session middleware installs one per request that flashes the errors and input
// and redirects back to the form.
type ValidationResponder func(c *Context, errs *validation.Errors) error

const validationResponderKey = "cogwheel.validation_responder"

// SetValidationResponder installs the responder for this request.
func (c *Context) SetValidationResponder(fn ValidationResponder) { c.Set(validationResponderKey, fn) }

// asValidation finds *validation.Errors in err's chain. Unlike errors.As it
// doesn't allocate, which keeps the 404 path (and every other error) fast.
func asValidation(err error) *validation.Errors {
	for err != nil {
		switch e := err.(type) { //nolint:errorlint // walks the wrap chain itself, without allocating
		case *validation.Errors:
			return e
		case interface{ Unwrap() error }:
			err = e.Unwrap()
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				if v := asValidation(inner); v != nil {
					return v
				}
			}
			return nil
		default:
			return nil
		}
	}
	return nil
}

// handleValidation renders validation errors and reports whether err was one.
func handleValidation(c *Context, err error) bool {
	verr := asValidation(err)
	if verr == nil {
		return false
	}
	if c.res.committed {
		return true
	}
	if !c.WantsJSON() {
		if v, ok := c.Get(validationResponderKey); ok {
			if fn, ok := v.(ValidationResponder); ok {
				if rerr := fn(c, verr); rerr == nil {
					return true
				}
			}
		}
		renderErrorPage(c, StatusUnprocessableEntity, verr.Error())
		return true
	}
	_ = c.JSON(StatusUnprocessableEntity, verr)
	return true
}
