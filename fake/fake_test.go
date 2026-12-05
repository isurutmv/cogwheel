package fake

import (
	"strings"
	"testing"
	"time"
)

func TestDeterministic(t *testing.T) {
	a, b := Seeded(42), Seeded(42)
	for i := 0; i < 20; i++ {
		if x, y := a.Name(), b.Name(); x != y {
			t.Fatalf("seeded fakers differ: %q vs %q", x, y)
		}
	}
}

func TestValues(t *testing.T) {
	f := New()
	if e := f.Email(); !strings.Contains(e, "@example.") {
		t.Errorf("email = %q", e)
	}
	if n := f.Int(3, 5); n < 3 || n > 5 {
		t.Errorf("int = %d", n)
	}
	if s := f.Sentence(4); len(strings.Fields(s)) != 4 || !strings.HasSuffix(s, ".") {
		t.Errorf("sentence = %q", s)
	}
	if u := f.UUID(); len(u) != 36 || u[14] != '4' {
		t.Errorf("uuid = %q", u)
	}
	past := f.Past(time.Hour)
	if past.After(time.Now()) || past.Before(time.Now().Add(-time.Hour-time.Second)) {
		t.Errorf("past = %v", past)
	}
	if p := f.Password(); len(p) != 16 {
		t.Errorf("password = %q", p)
	}
	if c := Pick(f, "a", "b"); c != "a" && c != "b" {
		t.Errorf("pick = %q", c)
	}
}

func TestUnique(t *testing.T) {
	f := Seeded(1)
	seen := map[string]bool{}
	for i := 0; i < 500; i++ {
		e := f.Unique(f.Email)
		if seen[e] {
			t.Fatalf("Unique repeated %q", e)
		}
		seen[e] = true
	}
	defer func() {
		if recover() == nil {
			t.Error("Unique should panic when values run out")
		}
	}()
	g := New()
	for i := 0; i < 3; i++ {
		g.Unique(func() string { return Pick(g, "x", "y") })
	}
}
