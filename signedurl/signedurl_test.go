package signedurl_test

import (
	"crypto/rand"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/signedurl"
)

func signer(t *testing.T) *signedurl.Signer {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	e, err := crypt.New(k)
	if err != nil {
		t.Fatal(err)
	}
	return signedurl.New(e)
}

func TestSignedURLs(t *testing.T) {
	s := signer(t)
	r := http.NewRouter()
	r.Get("/unsubscribe/{user}", func(c *http.Context) error { return c.String(200, "bye "+c.Param("user")) }).
		Name("unsubscribe").Middleware(s.Middleware())
	r.Build()
	get := func(u string) int {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", u, nil))
		return rec.Code
	}
	link, err := s.Route(r, "unsubscribe", time.Now().Add(time.Hour), 7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link, "/unsubscribe/7?") || get(link) != 200 {
		t.Fatalf("valid link %q rejected", link)
	}
	for name, bad := range map[string]string{
		"other user":        strings.Replace(link, "/7?", "/8?", 1),
		"no signature":      "/unsubscribe/7",
		"extended expiry":   strings.Replace(link, "expires=", "expires=9", 1),
		"extra parameter":   link + "&admin=1",
		"garbage signature": "/unsubscribe/7?signature=abc",
	} {
		if get(bad) != 403 {
			t.Errorf("%s: accepted %q", name, bad)
		}
	}
	expired, _ := s.Route(r, "unsubscribe", time.Now().Add(-time.Minute), 7)
	if get(expired) != 403 {
		t.Error("expired link accepted")
	}
	forever, _ := s.Sign("/unsubscribe/9?b=2&a=1", time.Time{})
	if get(forever) != 200 || strings.Contains(forever, "expires") {
		t.Errorf("non-expiring link %q", forever)
	}
	foreign, _ := signer(t).Route(r, "unsubscribe", time.Now().Add(time.Hour), 7)
	if get(foreign) != 403 {
		t.Error("a link signed with another key must fail")
	}
}

func TestExpiryFollowsTheClock(t *testing.T) {
	t.Cleanup(clock.Reset)
	clock.Freeze()
	s := signer(t)
	link, err := s.Sign("/download", clock.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Valid(httptest.NewRequest("GET", link, nil)) {
		t.Fatal("a fresh link should be valid")
	}
	clock.Travel(61 * time.Minute)
	if s.Valid(httptest.NewRequest("GET", link, nil)) {
		t.Fatal("the link should expire after an hour on the clock")
	}
}
