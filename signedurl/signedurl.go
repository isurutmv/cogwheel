// Package signedurl makes URLs that can't be altered, such as email verification
// or unsubscribe links:
//
//	link, err := signer.Route(router, "unsubscribe", time.Now().Add(24*time.Hour), user.ID)
//	r.Get("/unsubscribe/{user}", h).Name("unsubscribe").Middleware(signer.Middleware())
//
// The signature covers the path and query (not the host, so links survive proxies)
// and is an HMAC made with APP_KEY. Changing any part, or using the link after it
// expires, makes it invalid.
package signedurl

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	nethttp "net/http"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/http"
)

// ErrInvalidSignature renders as 403 Forbidden.
var ErrInvalidSignature = http.NewError(http.StatusForbidden, "Invalid signature.")

// Signer signs and checks URLs.
type Signer struct{ enc *crypt.Encrypter }

// New returns a signer using enc's signing key.
func New(enc *crypt.Encrypter) *Signer { return &Signer{enc: enc} }

// canonical returns the signed part of a URL: the path and the sorted query
// without the signature.
func canonical(u *url.URL) string {
	q := u.Query()
	q.Del("signature")
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(u.EscapedPath())
	for i, k := range keys {
		if i == 0 {
			b.WriteByte('?')
		} else {
			b.WriteByte('&')
		}
		vs := q[k]
		sort.Strings(vs)
		for j, v := range vs {
			if j > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(k) + "=" + url.QueryEscape(v))
		}
	}
	return b.String()
}

// Sign adds expires (when not zero) and signature parameters to a URL.
func (s *Signer) Sign(raw string, expires time.Time) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Del("signature")
	if !expires.IsZero() {
		q.Set("expires", strconv.FormatInt(expires.Unix(), 10))
	}
	u.RawQuery = q.Encode()
	q.Set("signature", s.enc.Sign([]byte(canonical(u))))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Route signs the URL of a named route.
func (s *Signer) Route(r *http.Router, name string, expires time.Time, params ...any) (string, error) {
	u, err := r.URL(name, params...)
	if err != nil {
		return "", err
	}
	return s.Sign(u, expires)
}

// Valid reports whether a request's URL carries a valid, unexpired signature.
func (s *Signer) Valid(r *nethttp.Request) bool {
	sig := r.URL.Query().Get("signature")
	if sig == "" || !s.enc.Verify([]byte(canonical(r.URL)), sig) {
		return false
	}
	if exp := r.URL.Query().Get("expires"); exp != "" {
		ts, err := strconv.ParseInt(exp, 10, 64)
		if err != nil || clock.Now().Unix() > ts {
			return false
		}
	}
	return true
}

// Middleware rejects requests without a valid signature with 403.
func (s *Signer) Middleware() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if !s.Valid(c.Request()) {
				return ErrInvalidSignature
			}
			return next(c)
		}
	}
}
