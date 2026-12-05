package hash

import (
	"strings"
	"testing"
)

func TestPBKDF2(t *testing.T) {
	m, err := New(Config{Iterations: 1000})
	if err != nil {
		t.Fatal(err)
	}
	h, err := m.Make("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$pbkdf2-sha256$i=1000$") {
		t.Errorf("format = %s", h)
	}
	other, _ := m.Make("correct horse")
	if h == other {
		t.Error("two hashes of the same password must differ (random salt)")
	}
	if !m.Check("correct horse", h) || m.Check("wrong", h) || m.Check("correct horse", "garbage") {
		t.Error("Check")
	}
	if m.NeedsRehash(h) {
		t.Error("fresh hash needs no rehash")
	}
	stronger, _ := New(Config{Iterations: 2000})
	if !stronger.NeedsRehash(h) || !stronger.Check("correct horse", h) {
		t.Error("a higher cost should request a rehash but still verify old hashes")
	}
}

// fake is a registered driver standing in for bcrypt or argon2id.
type fake struct{}

func (fake) Hash(p string) (string, error)    { return "$fake$" + p, nil }
func (fake) Verify(p, e string) (bool, error) { return e == "$fake$"+p, nil }
func (fake) NeedsRehash(string) bool          { return false }
func (fake) Identifies(e string) bool         { return strings.HasPrefix(e, "$fake$") }

func TestExtendAndUpgrade(t *testing.T) {
	Extend("fake", fake{})
	pb, _ := New(Config{Iterations: 1000})
	fk, err := New(Config{Driver: "fake"})
	if err != nil || fk.Driver() != "fake" {
		t.Fatal(err)
	}
	legacy, _ := fk.Make("pw")
	// A PBKDF2 manager still verifies the old format and asks for an upgrade.
	if !pb.Check("pw", legacy) || !pb.NeedsRehash(legacy) {
		t.Error("cross-driver verification and upgrade")
	}
	if _, err := New(Config{Driver: "nope"}); err == nil {
		t.Error("unknown driver accepted")
	}
}

func TestPackageLevel(t *testing.T) {
	m, _ := New(Config{Iterations: 1000})
	Use(m)
	defer Use(&Manager{})
	h := MustMake("x")
	if !Check("x", h) || NeedsRehash(h) {
		t.Error("package-level functions")
	}
}
