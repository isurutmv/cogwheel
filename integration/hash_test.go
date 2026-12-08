package integration

import (
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/hash"
	"github.com/isurutmv/cogwheel/hash/xcrypto"
)

// A Laravel app's bcrypt hashes keep working and upgrade to argon2id on login.
func TestHashDriversFromXcrypto(t *testing.T) {
	bc := xcrypto.Bcrypt(4)
	hash.Extend("bcrypt", bc)
	hash.Extend("argon2id", xcrypto.Argon2id(xcrypto.Argon2Params{Memory: 8 * 1024, Time: 1, Threads: 1}))

	legacy, err := bc.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	legacy = "$2y$" + strings.TrimPrefix(legacy, "$2a$") // as PHP writes it

	m, err := hash.New(hash.Config{Driver: "argon2id"})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Check("secret", legacy) || m.Check("nope", legacy) {
		t.Fatal("bcrypt hash didn't verify through the manager")
	}
	if !m.NeedsRehash(legacy) {
		t.Error("bcrypt hash should be upgraded to argon2id")
	}
	fresh, err := m.Make("secret")
	if err != nil || !strings.HasPrefix(fresh, "$argon2id$") || m.NeedsRehash(fresh) || !m.Check("secret", fresh) {
		t.Errorf("argon2id hash %q: %v", fresh, err)
	}
	// The PBKDF2 default still reads both formats.
	pb, _ := hash.New(hash.Config{Iterations: 1000})
	if !pb.Check("secret", fresh) || !pb.Check("secret", legacy) {
		t.Error("PBKDF2 manager should verify registered formats")
	}
}
