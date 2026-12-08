// Package hash hashes passwords.
//
//	h, err := hash.Make("secret")      // "$pbkdf2-sha256$i=600000$..."
//	ok := hash.Check("secret", h)
//	if hash.NeedsRehash(h) { ... }     // after changing the algorithm or cost
//
// The default algorithm is PBKDF2-HMAC-SHA256 with 600,000 iterations (OWASP's
// recommendation, and Django's default algorithm), from the standard library.
// bcrypt and argon2id come from the optional github.com/isurutmv/cogwheel/hash/xcrypto
// module; register them with Extend. Check recognizes every registered format, so
// old hashes keep working and can be upgraded on the next login.
package hash

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// Driver is one hashing algorithm.
type Driver interface {
	// Hash returns an encoded hash of password, including salt and parameters.
	Hash(password string) (string, error)
	// Verify reports whether password matches an encoded hash made by this driver.
	Verify(password, encoded string) (bool, error)
	// NeedsRehash reports whether encoded was made with other parameters.
	NeedsRehash(encoded string) bool
	// Identifies reports whether encoded is in this driver's format.
	Identifies(encoded string) bool
}

// Config chooses the algorithm used for new hashes.
type Config struct {
	// Driver names the algorithm: "pbkdf2" (default), or one added with Extend
	// such as "bcrypt" or "argon2id".
	Driver string
	// Iterations for PBKDF2 (default 600,000). Lower it only in tests.
	Iterations int
}

// ErrMalformed is returned for strings that aren't a hash this package knows.
var ErrMalformed = errors.New("hash: unrecognized hash format")

var (
	mu      sync.RWMutex
	drivers = map[string]Driver{}
	current = &Manager{}
)

// Extend registers a driver under a name, so Config.Driver can select it and
// Check can verify its hashes:
//
//	hash.Extend("argon2id", xcrypto.Argon2id(xcrypto.Argon2Params{}))
func Extend(name string, d Driver) {
	mu.Lock()
	defer mu.Unlock()
	drivers[name] = d
}

// Manager hashes with the configured driver and verifies any registered format.
type Manager struct {
	name   string
	driver Driver
}

// New returns a manager for cfg.
func New(cfg Config) (*Manager, error) {
	name := cfg.Driver
	if name == "" {
		name = "pbkdf2"
	}
	if name == "pbkdf2" {
		return &Manager{name: name, driver: PBKDF2(cfg.Iterations)}, nil
	}
	mu.RLock()
	d, ok := drivers[name]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("hash: unknown driver %q (register it with hash.Extend; bcrypt and argon2id are in github.com/isurutmv/cogwheel/hash/xcrypto)", name)
	}
	return &Manager{name: name, driver: d}, nil
}

// Use makes m the manager behind the package-level functions. The application
// calls it at startup with the configured algorithm.
func Use(m *Manager) {
	mu.Lock()
	current = m
	mu.Unlock()
}

func defaultManager() *Manager {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

func (m *Manager) drv() Driver {
	if m.driver == nil {
		return PBKDF2(0)
	}
	return m.driver
}

// Driver returns the name of the algorithm used for new hashes.
func (m *Manager) Driver() string {
	if m.name == "" {
		return "pbkdf2"
	}
	return m.name
}

// Make hashes a password.
func (m *Manager) Make(password string) (string, error) { return m.drv().Hash(password) }

// Check reports whether password matches encoded, whatever registered
// algorithm made it. It takes constant time for a given hash.
func (m *Manager) Check(password, encoded string) bool {
	d := m.find(encoded)
	if d == nil {
		return false
	}
	ok, err := d.Verify(password, encoded)
	return err == nil && ok
}

// NeedsRehash reports whether encoded should be replaced: it was made by another
// algorithm or with other parameters. Rehash after a successful login.
func (m *Manager) NeedsRehash(encoded string) bool {
	d := m.drv()
	return !d.Identifies(encoded) || d.NeedsRehash(encoded)
}

func (m *Manager) find(encoded string) Driver {
	if d := m.drv(); d.Identifies(encoded) {
		return d
	}
	if p := PBKDF2(0); p.Identifies(encoded) {
		return p
	}
	mu.RLock()
	defer mu.RUnlock()
	for _, d := range drivers {
		if d.Identifies(encoded) {
			return d
		}
	}
	return nil
}

// Make hashes a password with the application's manager.
func Make(password string) (string, error) { return defaultManager().Make(password) }

// MustMake is Make that panics on error, for seeders and tests.
func MustMake(password string) string {
	h, err := Make(password)
	if err != nil {
		panic(err)
	}
	return h
}

// Check verifies a password with the application's manager.
func Check(password, encoded string) bool { return defaultManager().Check(password, encoded) }

// NeedsRehash reports whether encoded should be replaced.
func NeedsRehash(encoded string) bool { return defaultManager().NeedsRehash(encoded) }

// ---- PBKDF2 -------------------------------------------------------------------------

// DefaultIterations is OWASP's recommendation for PBKDF2-HMAC-SHA256.
const DefaultIterations = 600_000

const pbkdf2Prefix = "$pbkdf2-sha256$"

type pbkdf2Driver struct{ iter int }

// PBKDF2 returns the PBKDF2-HMAC-SHA256 driver. Hashes look like
// $pbkdf2-sha256$i=600000$<salt>$<hash> (base64, no padding).
func PBKDF2(iterations int) Driver {
	if iterations <= 0 {
		iterations = DefaultIterations
	}
	return pbkdf2Driver{iter: iterations}
}

func (p pbkdf2Driver) Identifies(encoded string) bool {
	return strings.HasPrefix(encoded, pbkdf2Prefix)
}

func (p pbkdf2Driver) Hash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, p.iter, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return pbkdf2Prefix + "i=" + strconv.Itoa(p.iter) + "$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(key), nil
}

func parsePBKDF2(encoded string) (iter int, salt, key []byte, err error) {
	parts := strings.Split(strings.TrimPrefix(encoded, pbkdf2Prefix), "$")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "i=") {
		return 0, nil, nil, ErrMalformed
	}
	iter, err = strconv.Atoi(strings.TrimPrefix(parts[0], "i="))
	if err != nil || iter <= 0 {
		return 0, nil, nil, ErrMalformed
	}
	enc := base64.RawStdEncoding
	if salt, err = enc.DecodeString(parts[1]); err != nil {
		return 0, nil, nil, ErrMalformed
	}
	if key, err = enc.DecodeString(parts[2]); err != nil || len(key) == 0 {
		return 0, nil, nil, ErrMalformed
	}
	return iter, salt, key, nil
}

func (p pbkdf2Driver) Verify(password, encoded string) (bool, error) {
	iter, salt, key, err := parsePBKDF2(encoded)
	if err != nil {
		return false, err
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(key))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}

func (p pbkdf2Driver) NeedsRehash(encoded string) bool {
	iter, _, _, err := parsePBKDF2(encoded)
	return err != nil || iter != p.iter
}
