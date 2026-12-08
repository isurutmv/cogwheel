package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/http"
)

// JWTGuard authenticates "Authorization: Bearer <jwt>" tokens signed (HS256)
// with a key derived from APP_KEY. Tokens are verified by the same application
// that issued them; previous APP_KEYs still verify during a key rotation.
type JWTGuard struct {
	m    *Manager
	name string
}

// Name implements Guard.
func (g *JWTGuard) Name() string { return g.name }

type jwtClaims struct {
	Sub string `json:"sub"`
	Iss string `json:"iss,omitempty"`
	Iat int64  `json:"iat"`
	Nbf int64  `json:"nbf"`
	Exp int64  `json:"exp"`
	Jti string `json:"jti"`
}

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// IssueJWT returns a signed JWT for u, valid for ttl (default, or 0: Options.JWTTTL).
// A negative ttl makes an already expired token, which is useful in tests.
func (m *Manager) IssueJWT(u Authenticatable, ttl ...time.Duration) (string, error) {
	if m.o.Encrypter == nil {
		return "", errors.New("auth: JWTs need Options.Encrypter")
	}
	life := m.o.JWTTTL
	if len(ttl) > 0 && ttl[0] != 0 {
		life = ttl[0]
	}
	now := clock.Now()
	claims, err := json.Marshal(jwtClaims{Sub: fmt.Sprint(u.AuthID()), Iss: m.o.Issuer, Iat: now.Unix(), Nbf: now.Unix(), Exp: now.Add(life).Unix(), Jti: randomToken(8)})
	if err != nil {
		return "", err
	}
	signing := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(claims)
	return signing + "." + m.o.Encrypter.Sign([]byte(signing)), nil
}

// parseJWT verifies a token and returns its claims.
func (m *Manager) parseJWT(token string) (*jwtClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || m.o.Encrypter == nil {
		return nil, false
	}
	var header struct {
		Alg string `json:"alg"`
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(hb, &header) != nil || header.Alg != "HS256" {
		return nil, false // rejects alg "none" and algorithm switching
	}
	if !m.o.Encrypter.Verify([]byte(parts[0]+"."+parts[1]), parts[2]) {
		return nil, false
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	var c jwtClaims
	if json.Unmarshal(cb, &c) != nil || c.Sub == "" {
		return nil, false
	}
	now := clock.Now().Unix()
	const leeway = 30
	if now > c.Exp+leeway || now+leeway < c.Nbf || (m.o.Issuer != "" && c.Iss != m.o.Issuer) {
		return nil, false
	}
	return &c, true
}

// User implements Guard.
func (g *JWTGuard) User(c *http.Context) (Authenticatable, error) {
	if u, ok := cachedUser(c, g.name); ok {
		return u, nil
	}
	var u Authenticatable
	if t := bearer(c); strings.Count(t, ".") == 2 {
		if claims, ok := g.m.parseJWT(t); ok {
			found, err := g.m.o.Provider.ByID(c, claims.Sub)
			switch {
			case err == nil:
				u = found
			case !errors.Is(err, ErrUserNotFound):
				return nil, err
			}
		}
	}
	cacheUser(c, g.name, u)
	return u, nil
}
