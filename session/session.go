// Package session keeps per-visitor state across requests: values, flash
// messages, old form input, validation errors and the CSRF token.
//
//	r.Use(sessions.Middleware(), session.CSRF())
//
//	func (ctl *PostController) Store(c *http.Context) error {
//		...
//		session.From(c).Flash("status", "Post created!")
//		return c.RedirectRoute("posts.index")
//	}
//
// Drivers: "file" (default), "cookie" (the whole session encrypted in a cookie),
// "database" and "memory" (tests). Values are stored as JSON.
package session

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/isurutmv/torque/http"
	"github.com/isurutmv/torque/validation"
)

// Reserved keys.
const (
	keyToken    = "_token"
	keyFlashNew = "_flash.new"
	keyFlashOld = "_flash.old"
	keyPrevious = "_previous.url"
	keyOldInput = "_old_input"
	keyErrors   = "_errors"
)

// Session is one visitor's session for the current request. It is not safe for
// concurrent use; a request handles it on one goroutine.
type Session struct {
	id     string
	values map[string]json.RawMessage
	dirty  bool

	// set by the manager
	oldID string // destroyed on save after Regenerate
	saved bool
}

func newSession(id string, values map[string]json.RawMessage) *Session {
	if values == nil {
		values = map[string]json.RawMessage{}
	}
	return &Session{id: id, values: values}
}

const contextKey = "torque.session"

// From returns the request's session, or nil when the session middleware isn't
// installed. ctx is usually the *http.Context.
func From(ctx context.Context) *Session {
	if c, ok := ctx.(*http.Context); ok {
		if v, ok := c.Get(contextKey); ok {
			s, _ := v.(*Session)
			return s
		}
		return nil
	}
	s, _ := ctx.Value(ctxKey{}).(*Session)
	return s
}

type ctxKey struct{}

// NewContext returns a context carrying s, for code that runs outside a handler.
func NewContext(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

// ID returns the session ID.
func (s *Session) ID() string { return s.id }

func (s *Session) put(key string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("session: value for %q can't be stored as JSON: %v", key, err))
	}
	s.values[key] = b
	s.dirty = true
}

// Put stores a value. Values are kept as JSON, so read them back with Get,
// String, Int, Bool or Value.
func (s *Session) Put(key string, value any) { s.put(key, value) }

// Get returns a value decoded from JSON (numbers come back as float64; use Int
// or Value for exact types), or nil.
func (s *Session) Get(key string) any {
	raw, ok := s.values[key]
	if !ok {
		return nil
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	return v
}

// Value decodes a session value into T: session.Value[CartItem](s, "cart").
func Value[T any](s *Session, key string) (T, bool) {
	var v T
	if s == nil {
		return v, false
	}
	raw, ok := s.values[key]
	if !ok {
		return v, false
	}
	return v, json.Unmarshal(raw, &v) == nil
}

// String returns a string value, or "".
func (s *Session) String(key string) string {
	v, _ := Value[string](s, key)
	return v
}

// Int returns an integer value, or 0.
func (s *Session) Int(key string) int {
	if v, ok := Value[int](s, key); ok {
		return v
	}
	if str, ok := Value[string](s, key); ok {
		n, _ := strconv.Atoi(str)
		return n
	}
	return 0
}

// Bool returns a boolean value, or false.
func (s *Session) Bool(key string) bool {
	v, _ := Value[bool](s, key)
	return v
}

// Has reports whether a key is set.
func (s *Session) Has(key string) bool {
	_, ok := s.values[key]
	return ok
}

// Forget removes keys.
func (s *Session) Forget(keys ...string) {
	for _, k := range keys {
		if _, ok := s.values[k]; ok {
			delete(s.values, k)
			s.dirty = true
		}
	}
}

// Pull returns a value and removes it.
func (s *Session) Pull(key string) any {
	v := s.Get(key)
	s.Forget(key)
	return v
}

// All returns every value, including the reserved _-prefixed ones.
func (s *Session) All() map[string]any {
	out := make(map[string]any, len(s.values))
	for k := range s.values {
		out[k] = s.Get(k)
	}
	return out
}

// Flush removes every value (the CSRF token too).
func (s *Session) Flush() {
	s.values = map[string]json.RawMessage{}
	s.dirty = true
}

// ---- flash data -------------------------------------------------------------------

func (s *Session) list(key string) []string {
	v, _ := Value[[]string](s, key)
	return v
}

// Flash stores a value for the next request only, typically before a redirect:
//
//	session.From(c).Flash("status", "Profile updated.")
func (s *Session) Flash(key string, value any) {
	s.put(key, value)
	s.put(keyFlashNew, appendUnique(s.list(keyFlashNew), key))
	s.put(keyFlashOld, remove(s.list(keyFlashOld), key))
}

// Now stores a value for the current request only.
func (s *Session) Now(key string, value any) {
	s.put(key, value)
	s.put(keyFlashOld, appendUnique(s.list(keyFlashOld), key))
}

// Flashed returns the flash values available in this request (flashed by the
// previous request, or set with Now), without the reserved ones such as old input.
func (s *Session) Flashed() map[string]any {
	out := map[string]any{}
	if s == nil {
		return out
	}
	for _, k := range s.list(keyFlashOld) {
		if k == keyOldInput || k == keyErrors {
			continue
		}
		if v := s.Get(k); v != nil {
			out[k] = v
		}
	}
	return out
}

// Reflash keeps all of the current flash data for one more request.
func (s *Session) Reflash() {
	s.put(keyFlashNew, appendUnique(s.list(keyFlashNew), s.list(keyFlashOld)...))
	s.put(keyFlashOld, []string{})
}

// Keep keeps some of the current flash data for one more request.
func (s *Session) Keep(keys ...string) {
	s.put(keyFlashNew, appendUnique(s.list(keyFlashNew), keys...))
	old := s.list(keyFlashOld)
	for _, k := range keys {
		old = remove(old, k)
	}
	s.put(keyFlashOld, old)
}

// ageFlash removes last request's flash data and marks this request's as old.
func (s *Session) ageFlash() {
	old, fresh := s.list(keyFlashOld), s.list(keyFlashNew)
	if len(old) == 0 && len(fresh) == 0 {
		return
	}
	s.Forget(old...)
	s.put(keyFlashOld, fresh)
	s.put(keyFlashNew, []string{})
}

func appendUnique(list []string, keys ...string) []string {
	for _, k := range keys {
		if !slices.Contains(list, k) {
			list = append(list, k)
		}
	}
	return list
}

func remove(list []string, key string) []string {
	return slices.DeleteFunc(list, func(s string) bool { return s == key })
}

// ---- old input and errors -------------------------------------------------------------

// dontFlash lists inputs never kept as old input.
var dontFlash = []string{"password", "password_confirmation", "current_password", "_token", "_method"}

// FlashInput keeps form input for the next request, so a form can be refilled
// after a failed submission. Passwords are never kept.
func (s *Session) FlashInput(input url.Values) {
	kept := url.Values{}
	for k, v := range input {
		if !slices.Contains(dontFlash, k) {
			kept[k] = v
		}
	}
	s.Flash(keyOldInput, kept)
}

// OldInput returns the input flashed by the previous request.
func (s *Session) OldInput() url.Values {
	v, _ := Value[url.Values](s, keyOldInput)
	return v
}

// Old returns one field of the previous request's input, or def.
func (s *Session) Old(key string, def ...string) string {
	if v, ok := s.OldInput()[key]; ok && len(v) > 0 {
		return v[0]
	}
	if len(def) > 0 {
		return def[0]
	}
	return ""
}

type storedErrors struct {
	Fields map[string][]string `json:"fields"`
	Order  []string            `json:"order"`
}

// FlashErrors keeps validation errors for the next request, in a named bag
// (default "default") so pages with several forms can tell them apart.
func (s *Session) FlashErrors(errs *validation.Errors, bag ...string) {
	name := "default"
	if len(bag) > 0 && bag[0] != "" {
		name = bag[0]
	}
	all, _ := Value[map[string]storedErrors](s, keyErrors)
	if all == nil {
		all = map[string]storedErrors{}
	}
	all[name] = storedErrors{Fields: errs.Fields(), Order: errs.Keys()}
	s.Flash(keyErrors, all)
}

// Errors returns the validation errors flashed by the previous request (an empty
// set when there are none).
func (s *Session) Errors(bag ...string) *validation.Errors {
	name := "default"
	if len(bag) > 0 && bag[0] != "" {
		name = bag[0]
	}
	if s == nil {
		return validation.NewErrors()
	}
	all, _ := Value[map[string]storedErrors](s, keyErrors)
	stored, ok := all[name]
	if !ok {
		return validation.NewErrors()
	}
	return validation.FromMap(stored.Fields, stored.Order...)
}

// ---- security -------------------------------------------------------------------------

// Token returns the CSRF token, creating it on first use.
func (s *Session) Token() string {
	if t := s.String(keyToken); t != "" {
		return t
	}
	return s.RegenerateToken()
}

// RegenerateToken replaces the CSRF token.
func (s *Session) RegenerateToken() string {
	b := make([]byte, 30)
	_, _ = rand.Read(b)
	t := base64.RawURLEncoding.EncodeToString(b)
	s.put(keyToken, t)
	return t
}

// tokenMatches compares a submitted token with the session's in constant time.
func (s *Session) tokenMatches(token string) bool {
	want := s.String(keyToken)
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(token)) == 1
}

// Regenerate gives the session a new ID and keeps its data. Call it when the
// user's privileges change (log in, log out) to prevent session fixation.
func (s *Session) Regenerate() {
	if s.oldID == "" {
		s.oldID = s.id
	}
	s.id = newID()
	s.dirty = true
}

// Invalidate removes all data and gives the session a new ID (log out).
func (s *Session) Invalidate() {
	s.Flush()
	s.Regenerate()
}

// PreviousURL returns the last page the visitor loaded, used to redirect back.
func (s *Session) PreviousURL() string { return s.String(keyPrevious) }

// SetPreviousURL records the page to go back to.
func (s *Session) SetPreviousURL(u string) { s.put(keyPrevious, u) }

// newID returns a random session ID.
func newID() string { return rand.Text() + rand.Text()[:14] }

// validID checks that a client-supplied ID has the shape newID produces.
func validID(id string) bool {
	if len(id) != 40 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}
