// Package xcrypto adds bcrypt and argon2id to Cogwheel's password hashing. It is a
// separate module so the framework itself keeps no third-party dependencies:
//
//	go get github.com/isurutmv/cogwheel/hash/xcrypto
//
//	hash.Extend("bcrypt", xcrypto.Bcrypt(12))
//	hash.Extend("argon2id", xcrypto.Argon2id(xcrypto.Argon2Params{}))
//
// Then set HASH_DRIVER=argon2id (or bcrypt). Hashes use the same formats as PHP's
// password_hash, so passwords from a Laravel application ($2y$..., $argon2id$...)
// verify unchanged.
package xcrypto

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// ErrMalformed is returned for hashes that can't be parsed.
var ErrMalformed = errors.New("xcrypto: malformed hash")

// ---- bcrypt -------------------------------------------------------------------------

// BcryptHasher hashes with bcrypt. Passwords longer than 72 bytes are rejected
// (bcrypt ignores everything after them).
type BcryptHasher struct{ Cost int }

// Bcrypt returns a bcrypt hasher with the given cost (default 12).
func Bcrypt(cost int) BcryptHasher {
	if cost <= 0 {
		cost = 12
	}
	return BcryptHasher{Cost: cost}
}

// Hash implements hash.Driver.
func (b BcryptHasher) Hash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), b.Cost)
	return string(h), err
}

// Verify implements hash.Driver.
func (b BcryptHasher) Verify(password, encoded string) (bool, error) {
	err := bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, bcrypt.ErrMismatchedHashAndPassword):
		return false, nil
	}
	return false, err
}

// NeedsRehash implements hash.Driver.
func (b BcryptHasher) NeedsRehash(encoded string) bool {
	cost, err := bcrypt.Cost([]byte(encoded))
	return err != nil || cost != b.Cost
}

// Identifies implements hash.Driver.
func (b BcryptHasher) Identifies(encoded string) bool {
	return strings.HasPrefix(encoded, "$2a$") || strings.HasPrefix(encoded, "$2b$") || strings.HasPrefix(encoded, "$2y$")
}

// ---- argon2id -----------------------------------------------------------------------

// Argon2Params are argon2id's cost parameters.
type Argon2Params struct {
	Memory  uint32 // KiB (default 65536 = 64 MiB)
	Time    uint32 // passes (default 3)
	Threads uint8  // lanes (default 2)
}

// Argon2Hasher hashes with argon2id.
type Argon2Hasher struct{ p Argon2Params }

// Argon2id returns an argon2id hasher; zero fields take the defaults.
func Argon2id(p Argon2Params) Argon2Hasher {
	if p.Memory == 0 {
		p.Memory = 64 * 1024
	}
	if p.Time == 0 {
		p.Time = 3
	}
	if p.Threads == 0 {
		p.Threads = 2
	}
	return Argon2Hasher{p: p}
}

const keyLen = 32

var b64 = base64.RawStdEncoding

// Hash implements hash.Driver; the format is $argon2id$v=19$m=..,t=..,p=..$salt$hash.
func (a Argon2Hasher) Hash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, a.p.Time, a.p.Memory, a.p.Threads, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, a.p.Memory, a.p.Time, a.p.Threads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

func parseArgon2(encoded string) (Argon2Params, []byte, []byte, error) {
	var p Argon2Params
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return p, nil, nil, ErrMalformed
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return p, nil, nil, ErrMalformed
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads); err != nil {
		return p, nil, nil, ErrMalformed
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return p, nil, nil, ErrMalformed
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) == 0 {
		return p, nil, nil, ErrMalformed
	}
	return p, salt, key, nil
}

// Verify implements hash.Driver.
func (a Argon2Hasher) Verify(password, encoded string) (bool, error) {
	p, salt, key, err := parseArgon2(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, uint32(len(key))) //nolint:gosec // key length comes from a decoded hash
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}

// NeedsRehash implements hash.Driver.
func (a Argon2Hasher) NeedsRehash(encoded string) bool {
	p, _, _, err := parseArgon2(encoded)
	return err != nil || p != a.p
}

// Identifies implements hash.Driver.
func (a Argon2Hasher) Identifies(encoded string) bool {
	return strings.HasPrefix(encoded, "$argon2id$")
}
