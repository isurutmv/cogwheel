package crypt

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"
)

func key(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}

func TestRoundTrip(t *testing.T) {
	e, err := New(key(t))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := e.EncryptString("hello")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := e.EncryptString("hello")
	if tok == other {
		t.Error("encrypting twice gave the same ciphertext (nonce reuse)")
	}
	plain, err := e.DecryptString(tok)
	if err != nil || plain != "hello" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	// Tampering is detected.
	raw, _ := base64.RawURLEncoding.DecodeString(tok)
	raw[len(raw)-1] ^= 1
	if _, err := e.Decrypt(base64.RawURLEncoding.EncodeToString(raw)); !errors.Is(err, ErrInvalid) {
		t.Errorf("tampered: %v", err)
	}
	if _, err := e.Decrypt("not base64!"); !errors.Is(err, ErrInvalid) {
		t.Errorf("garbage: %v", err)
	}
}

func TestAdditionalData(t *testing.T) {
	e, _ := New(key(t))
	tok, _ := e.Encrypt([]byte("v"), []byte("session"))
	if _, err := e.Decrypt(tok, []byte("other")); err == nil {
		t.Error("decrypting with different additional data should fail")
	}
	if b, err := e.Decrypt(tok, []byte("session")); err != nil || !bytes.Equal(b, []byte("v")) {
		t.Errorf("decrypt = %q, %v", b, err)
	}
}

func TestRotationAndSigning(t *testing.T) {
	oldKey, newKey := key(t), key(t)
	old, _ := New(oldKey)
	tok, _ := old.EncryptString("legacy")
	sig := old.Sign([]byte("data"))

	rotated, _ := New(newKey, oldKey)
	if s, err := rotated.DecryptString(tok); err != nil || s != "legacy" {
		t.Errorf("rotated decrypt = %q, %v", s, err)
	}
	if !rotated.Verify([]byte("data"), sig) || rotated.Verify([]byte("datA"), sig) {
		t.Error("verify with previous key")
	}
	fresh, _ := New(newKey)
	if _, err := fresh.DecryptString(tok); err == nil {
		t.Error("a ciphertext from another key must not decrypt")
	}
}

func TestAppKey(t *testing.T) {
	k := key(t)
	appKey := "base64:" + base64.StdEncoding.EncodeToString(k)
	e, err := FromAppKey(appKey, "", appKey)
	if err != nil || len(e.keys) != 2 {
		t.Fatalf("FromAppKey: %v", err)
	}
	if _, err := FromAppKey(""); err == nil {
		t.Error("empty APP_KEY accepted")
	}
	if _, err := FromAppKey("too-short"); err == nil {
		t.Error("short key accepted")
	}
	if _, err := FromAppKey("12345678901234567890123456789012"); err != nil {
		t.Errorf("raw 32-char key: %v", err)
	}
}
