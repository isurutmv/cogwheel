package validation

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Errors holds validation messages per input field. It is the error returned
// when validation fails; in HTTP handlers it renders as a 422 response.
type Errors struct {
	fields map[string][]string
	order  []string
}

// NewErrors returns an empty set of errors.
func NewErrors() *Errors { return &Errors{fields: map[string][]string{}} }

// Add records a message for field.
func (e *Errors) Add(field, message string) {
	if e.fields == nil {
		e.fields = map[string][]string{}
	}
	if _, ok := e.fields[field]; !ok {
		e.order = append(e.order, field)
	}
	e.fields[field] = append(e.fields[field], message)
}

// Has reports whether field has errors.
func (e *Errors) Has(field string) bool { return e != nil && len(e.fields[field]) > 0 }

// First returns field's first message, or "".
func (e *Errors) First(field string) string {
	if e == nil || len(e.fields[field]) == 0 {
		return ""
	}
	return e.fields[field][0]
}

// Get returns field's messages.
func (e *Errors) Get(field string) []string {
	if e == nil {
		return nil
	}
	return e.fields[field]
}

// All returns every message, in the order fields failed.
func (e *Errors) All() []string {
	if e == nil {
		return nil
	}
	var out []string
	for _, f := range e.order {
		out = append(out, e.fields[f]...)
	}
	return out
}

// Fields returns the messages keyed by field.
func (e *Errors) Fields() map[string][]string {
	if e == nil {
		return map[string][]string{}
	}
	return e.fields
}

// Keys returns the failed fields in order.
func (e *Errors) Keys() []string {
	if e == nil {
		return nil
	}
	return e.order
}

// Any reports whether there are errors.
func (e *Errors) Any() bool { return e != nil && len(e.order) > 0 }

// Count returns the number of messages.
func (e *Errors) Count() int { return len(e.All()) }

// Error summarizes the errors: "The title field is required. (and 2 more errors)".
func (e *Errors) Error() string {
	all := e.All()
	switch len(all) {
	case 0:
		return "The given data was invalid."
	case 1:
		return all[0]
	case 2:
		return all[0] + " (and 1 more error)"
	}
	return fmt.Sprintf("%s (and %d more errors)", all[0], len(all)-1)
}

// StatusCode makes HTTP handlers answer 422 Unprocessable Entity.
func (e *Errors) StatusCode() int { return 422 }

// MarshalJSON renders {"message": "...", "errors": {"field": ["..."]}}.
func (e *Errors) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Message string              `json:"message"`
		Errors  map[string][]string `json:"errors"`
	}{e.Error(), e.Fields()})
}

// FromMap rebuilds Errors from field messages (for example from the session).
func FromMap(fields map[string][]string, order ...string) *Errors {
	e := NewErrors()
	seen := map[string]bool{}
	for _, f := range order {
		for _, m := range fields[f] {
			e.Add(f, m)
		}
		seen[f] = true
	}
	var rest []string
	for f := range fields {
		if !seen[f] {
			rest = append(rest, f)
		}
	}
	sortStrings(rest)
	for _, f := range rest {
		for _, m := range fields[f] {
			e.Add(f, m)
		}
	}
	return e
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && strings.Compare(s[j-1], s[j]) > 0; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}
