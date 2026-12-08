// Package authz decides what users may do, with gates (named abilities) and
// policies (abilities grouped by model type).
//
//	authz.Define("view-reports", func(ctx context.Context, u *models.User) bool {
//		return u.IsAdmin
//	})
//	authz.Policy[*models.Post](policies.PostPolicy{})
//
//	if err := authz.Authorize(c, "update", post); err != nil {
//		return err // 403
//	}
//
// Abilities are checked for the request's user (auth.Current); guests are
// denied.
package authz

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
)

// Result is a Before hook's answer.
type Result int

// Before hook results.
const (
	Next  Result = iota // no opinion: keep checking
	Allow               // allow without further checks
	Deny                // deny without further checks
)

// ErrForbidden is the default denial: 403 "This action is unauthorized."
var ErrForbidden = http.NewError(http.StatusForbidden, "This action is unauthorized.")

// Forbidden denies with a message. Return it from a gate or policy method that
// returns error.
func Forbidden(message string) error { return http.NewError(http.StatusForbidden, message) }

// NotFound denies with 404, hiding that the resource exists.
func NotFound() error { return http.NewError(http.StatusNotFound) }

// BeforeFunc runs before gates and policies. It sees every check, including
// abilities nothing defines.
type BeforeFunc func(ctx context.Context, u auth.Authenticatable, ability string, args ...any) Result

// PolicyBefore is implemented by policies that decide some checks up front, for
// example letting moderators do anything with posts.
type PolicyBefore interface {
	Before(ctx context.Context, u auth.Authenticatable, ability string) Result
}

var (
	ctxType   = reflect.TypeFor[context.Context]()
	errorType = reflect.TypeFor[error]()
	boolType  = reflect.TypeFor[bool]()
)

// check is a validated gate function or policy method.
type check struct {
	fn   reflect.Value
	user reflect.Type
	args []reflect.Type
	errs bool // returns error rather than bool
}

func newCheck(fn reflect.Value, what string) (*check, error) {
	t := fn.Type()
	if t.Kind() != reflect.Func {
		return nil, fmt.Errorf("authz: %s must be a function, got %s", what, t)
	}
	if t.NumIn() < 2 || t.In(0) != ctxType {
		return nil, fmt.Errorf("authz: %s must take (context.Context, user, args...), got %s", what, t)
	}
	if t.IsVariadic() {
		return nil, fmt.Errorf("authz: %s can't be variadic", what)
	}
	if t.NumOut() != 1 || (t.Out(0) != boolType && t.Out(0) != errorType) {
		return nil, fmt.Errorf("authz: %s must return bool or error, got %s", what, t)
	}
	c := &check{fn: fn, user: t.In(1), errs: t.Out(0) == errorType}
	for i := 2; i < t.NumIn(); i++ {
		c.args = append(c.args, t.In(i))
	}
	return c, nil
}

// call runs the check: nil allows, anything else denies.
func (c *check) call(ctx context.Context, u auth.Authenticatable, ability string, args []any) error {
	uv := reflect.ValueOf(u)
	if !uv.Type().AssignableTo(c.user) {
		return ErrForbidden // a different kind of user
	}
	if len(args) != len(c.args) {
		return fmt.Errorf("authz: %q takes %d argument(s) after the user, got %d", ability, len(c.args), len(args))
	}
	in := make([]reflect.Value, 0, 2+len(args))
	in = append(in, reflect.ValueOf(ctx), uv)
	for i, a := range args {
		want := c.args[i]
		v := reflect.ValueOf(a)
		if a == nil || (v.Kind() == reflect.Pointer && v.IsNil()) {
			return ErrForbidden // nothing to authorize against
		}
		if !v.Type().AssignableTo(want) {
			return fmt.Errorf("authz: %q argument %d is %s, want %s", ability, i+1, v.Type(), want)
		}
		in = append(in, v)
	}
	out := c.fn.Call(in)[0]
	if c.errs {
		if out.IsNil() {
			return nil
		}
		return out.Interface().(error)
	}
	if out.Bool() {
		return nil
	}
	return ErrForbidden
}

type policy struct {
	value   reflect.Value
	methods sync.Map // method name -> *check, or nil when missing
}

func (p *policy) method(name string) (*check, error) {
	if c, ok := p.methods.Load(name); ok {
		if c == nil {
			return nil, nil
		}
		return c.(*check), nil
	}
	m := p.value.MethodByName(name)
	if !m.IsValid() {
		p.methods.Store(name, nil)
		return nil, nil
	}
	c, err := newCheck(m, fmt.Sprintf("%s.%s", p.value.Type(), name))
	if err != nil {
		return nil, err
	}
	p.methods.Store(name, c)
	return c, nil
}

// Gate holds abilities, policies and Before hooks. Most apps use the package
// functions, which act on the default gate.
type Gate struct {
	mu       sync.RWMutex
	gates    map[string]*check
	policies map[reflect.Type]*policy
	before   []BeforeFunc
}

// New returns an empty gate.
func New() *Gate {
	return &Gate{gates: map[string]*check{}, policies: map[reflect.Type]*policy{}}
}

// Define adds an ability. fn takes a context, the user (with your user model's
// type) and any arguments the checks pass, and returns bool or error:
//
//	g.Define("delete-comment", func(ctx context.Context, u *models.User, c *models.Comment) bool {
//		return c.UserID == u.ID
//	})
//
// An error return denies with that error (use Forbidden for a message). It
// panics when fn has the wrong shape, as that is a programming error.
func (g *Gate) Define(ability string, fn any) {
	c, err := newCheck(reflect.ValueOf(fn), fmt.Sprintf("ability %q", ability))
	if err != nil {
		panic(err)
	}
	g.mu.Lock()
	g.gates[ability] = c
	g.mu.Unlock()
}

// Before adds a hook that runs before every check.
func (g *Gate) Before(fn BeforeFunc) {
	g.mu.Lock()
	g.before = append(g.before, fn)
	g.mu.Unlock()
}

// RegisterPolicy registers policy for the type of model (a value or a typed nil
// such as (*models.Post)(nil)). Prefer the Policy function.
func (g *Gate) RegisterPolicy(model, p any) {
	t := reflect.TypeOf(model)
	if t == nil {
		panic("authz: RegisterPolicy needs a typed model, such as (*models.Post)(nil)")
	}
	g.register(t, p)
}

func (g *Gate) register(t reflect.Type, p any) {
	if p == nil {
		panic("authz: nil policy for " + t.String())
	}
	g.mu.Lock()
	g.policies[t] = &policy{value: reflect.ValueOf(p)}
	g.mu.Unlock()
}

// policyFor finds the policy for an argument's type, trying T, *T and the
// element type of *T.
func (g *Gate) policyFor(arg any) *policy {
	t := reflect.TypeOf(arg)
	if t == nil {
		return nil
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if p := g.policies[t]; p != nil {
		return p
	}
	if t.Kind() == reflect.Pointer {
		return g.policies[t.Elem()]
	}
	return g.policies[reflect.PointerTo(t)]
}

// methodName turns an ability into a policy method name: "update" -> Update,
// "view-any", "view_any" and "viewAny" -> ViewAny.
func methodName(ability string) string {
	var b strings.Builder
	upper := true
	for _, r := range ability {
		switch {
		case r == '-' || r == '_' || r == ' ' || r == '.':
			upper = true
		case upper:
			b.WriteRune(unicode.ToUpper(r))
			upper = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Inspect checks an ability for u and returns nil when it is allowed, the
// denial (ErrForbidden, or what the gate or policy returned) when it isn't, or
// an error when the check itself is broken (wrong argument types).
func (g *Gate) Inspect(ctx context.Context, u auth.Authenticatable, ability string, args ...any) error {
	if u == nil || (reflect.ValueOf(u).Kind() == reflect.Pointer && reflect.ValueOf(u).IsNil()) {
		return ErrForbidden
	}
	g.mu.RLock()
	before := g.before
	gate := g.gates[ability]
	g.mu.RUnlock()
	for _, fn := range before {
		switch fn(ctx, u, ability, args...) {
		case Allow:
			return nil
		case Deny:
			return ErrForbidden
		}
	}
	if len(args) > 0 {
		if p := g.policyFor(args[0]); p != nil {
			if pb, ok := p.value.Interface().(PolicyBefore); ok {
				switch pb.Before(ctx, u, ability) {
				case Allow:
					return nil
				case Deny:
					return ErrForbidden
				}
			}
			m, err := p.method(methodName(ability))
			if err != nil {
				return err
			}
			if m != nil {
				return m.call(ctx, u, ability, policyArgs(m, args))
			}
		}
	}
	if gate != nil {
		return gate.call(ctx, u, ability, args)
	}
	return ErrForbidden
}

// policyArgs drops the model argument for methods that don't take one, so
// Allows(c, "create", (*models.Post)(nil)) can call Create(ctx, user).
func policyArgs(m *check, args []any) []any {
	if len(m.args) == len(args)-1 {
		return args[1:]
	}
	return args
}

// Allows reports whether u may do ability.
func (g *Gate) Allows(ctx context.Context, u auth.Authenticatable, ability string, args ...any) bool {
	return g.Inspect(ctx, u, ability, args...) == nil
}

// ---- the default gate ---------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = New()
)

func init() { install(def) }

func install(g *Gate) {
	auth.SetAuthorizer(func(ctx context.Context, u auth.Authenticatable, ability string, args ...any) bool {
		return g.Allows(ctx, u, ability, args...)
	})
}

// Default returns the default gate.
func Default() *Gate {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default gate (and what templates' .auth.Can asks).
func Use(g *Gate) {
	if g == nil {
		g = New()
	}
	defMu.Lock()
	def = g
	defMu.Unlock()
	install(g)
}

// Define adds an ability to the default gate. See Gate.Define.
func Define(ability string, fn any) { Default().Define(ability, fn) }

// Before adds a hook to the default gate.
func Before(fn BeforeFunc) { Default().Before(fn) }

// Policy registers policy for model type M on the default gate:
//
//	authz.Policy[*models.Post](policies.PostPolicy{})
//
// Its methods are named after abilities (Update for "update", ViewAny for
// "view-any") and take (ctx, user) or (ctx, user, model, args...).
func Policy[M any](policy any) { Default().register(reflect.TypeFor[M](), policy) }

// Allows reports whether the request's user may do ability.
func Allows(ctx context.Context, ability string, args ...any) bool {
	return Default().Allows(ctx, auth.Current(ctx), ability, args...)
}

// Denies is the opposite of Allows.
func Denies(ctx context.Context, ability string, args ...any) bool {
	return !Allows(ctx, ability, args...)
}

// Authorize returns nil when the request's user may do ability, and otherwise
// an error to return from the handler: 403 (or the policy's own denial), or 401
// for guests.
func Authorize(ctx context.Context, ability string, args ...any) error {
	u := auth.Current(ctx)
	if u == nil {
		return auth.ErrUnauthenticated
	}
	return Default().Inspect(ctx, u, ability, args...)
}

// Any reports whether the request's user may do at least one of the abilities.
func Any(ctx context.Context, abilities []string, args ...any) bool {
	for _, a := range abilities {
		if Allows(ctx, a, args...) {
			return true
		}
	}
	return false
}

// ForUser checks abilities for another user:
//
//	authz.ForUser(other).Allows(ctx, "update", post)
func ForUser(u auth.Authenticatable) UserGate { return UserGate{u} }

// UserGate checks abilities for one user.
type UserGate struct{ u auth.Authenticatable }

// Allows reports whether the user may do ability.
func (ug UserGate) Allows(ctx context.Context, ability string, args ...any) bool {
	return Default().Allows(ctx, ug.u, ability, args...)
}

// Authorize returns nil when the user may do ability, or the denial.
func (ug UserGate) Authorize(ctx context.Context, ability string, args ...any) error {
	return Default().Inspect(ctx, ug.u, ability, args...)
}

// Can is middleware requiring the request's user to have an ability that needs
// no model, such as "view-reports". Check abilities on models in the handler
// with Authorize, once the model is loaded.
func Can(ability string, args ...any) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if err := Authorize(c, ability, args...); err != nil {
				return err
			}
			return next(c)
		}
	}
}
