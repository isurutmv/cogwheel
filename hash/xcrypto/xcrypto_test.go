package xcrypto

import (
	"strings"
	"testing"
)

func TestBcrypt(t *testing.T) {
	b := Bcrypt(4)
	h, err := b.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := b.Verify("secret", h); !ok {
		t.Error("verify")
	}
	if ok, _ := b.Verify("wrong", h); ok {
		t.Error("wrong password accepted")
	}
	// Laravel/PHP writes $2y$; it is the same algorithm.
	php := "$2y$" + strings.TrimPrefix(h, "$2a$")
	if !b.Identifies(php) {
		t.Fatal("$2y$ not identified")
	}
	if ok, err := b.Verify("secret", php); !ok || err != nil {
		t.Errorf("$2y$ hash: %v %v", ok, err)
	}
	if b.NeedsRehash(h) || !Bcrypt(5).NeedsRehash(h) {
		t.Error("NeedsRehash")
	}
	if _, err := b.Hash(strings.Repeat("x", 73)); err == nil {
		t.Error("passwords over 72 bytes must be rejected")
	}
}

func TestArgon2id(t *testing.T) {
	a := Argon2id(Argon2Params{Memory: 8 * 1024, Time: 1, Threads: 1})
	h, err := a.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Errorf("format = %s", h)
	}
	if ok, _ := a.Verify("secret", h); !ok {
		t.Error("verify")
	}
	if ok, _ := a.Verify("wrong", h); ok {
		t.Error("wrong password accepted")
	}
	if a.NeedsRehash(h) || !Argon2id(Argon2Params{}).NeedsRehash(h) {
		t.Error("NeedsRehash")
	}
	if _, err := a.Verify("x", "$argon2id$v=19$m=bad$x$y"); err == nil {
		t.Error("malformed hash accepted")
	}
}
