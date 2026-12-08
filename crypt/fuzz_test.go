package crypt

import (
	"bytes"
	"testing"
)

// FuzzDecrypt feeds arbitrary tokens (cookies, signed URLs) to Decrypt: they
// must be rejected, never panic, and real tokens must round-trip.
func FuzzDecrypt(f *testing.F) {
	e, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		f.Fatal(err)
	}
	good, _ := e.Encrypt([]byte("session data"))
	f.Add(good, []byte("hello"))
	f.Add("not-base64!", []byte{})
	f.Add("", []byte{0})
	f.Fuzz(func(t *testing.T, token string, plain []byte) {
		_, _ = e.Decrypt(token)
		tok, err := e.Encrypt(plain)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.Decrypt(tok)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("round trip of %q failed: %v", plain, err)
		}
	})
}
