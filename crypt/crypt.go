// Package crypt encrypts and signs data with the application key (APP_KEY).
//
//	enc, err := crypt.FromAppKey(cfg.Key)
//	token, err := enc.EncryptString("secret")
//	plain, err := enc.DecryptString(token)
//
// Encryption is AES-256-GCM, so ciphertexts are authenticated: tampering makes
// Decrypt fail. Separate keys for encryption and signing are derived from
// APP_KEY with HKDF. Old keys can be kept for decryption while you rotate.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// ErrInvalid is returned for ciphertexts or signatures that are malformed, were
// made with another key, or were tampered with.
var ErrInvalid = errors.New("crypt: invalid payload")

// Encrypter encrypts, decrypts, signs and verifies. It is safe for concurrent use.
type Encrypter struct {
	keys []keySet // current first, then previous keys
}

type keySet struct {
	aead cipher.AEAD
	mac  []byte
}

func newKeySet(key []byte) (keySet, error) {
	if len(key) != 32 {
		return keySet{}, fmt.Errorf("crypt: key must be 32 bytes, got %d (generate one with `cogwheel key:generate`)", len(key))
	}
	encKey, err := hkdf.Key(sha256.New, key, nil, "cogwheel encryption", 32)
	if err != nil {
		return keySet{}, err
	}
	macKey, err := hkdf.Key(sha256.New, key, nil, "cogwheel signing", 32)
	if err != nil {
		return keySet{}, err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return keySet{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return keySet{}, err
	}
	return keySet{aead: aead, mac: macKey}, nil
}

// New creates an Encrypter from a 32-byte key. previous keys still decrypt and
// verify, so data made before a key rotation stays readable.
func New(key []byte, previous ...[]byte) (*Encrypter, error) {
	e := &Encrypter{}
	for _, k := range append([][]byte{key}, previous...) {
		ks, err := newKeySet(k)
		if err != nil {
			return nil, err
		}
		e.keys = append(e.keys, ks)
	}
	return e, nil
}

// ParseKey decodes an APP_KEY value: "base64:..." or a raw 32-character string.
func ParseKey(appKey string) ([]byte, error) {
	appKey = strings.TrimSpace(appKey)
	if appKey == "" {
		return nil, errors.New("crypt: APP_KEY is not set (run `cogwheel key:generate`)")
	}
	if rest, ok := strings.CutPrefix(appKey, "base64:"); ok {
		k, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return nil, fmt.Errorf("crypt: APP_KEY is not valid base64: %w", err)
		}
		return k, nil
	}
	return []byte(appKey), nil
}

// FromAppKey creates an Encrypter from APP_KEY, with previous keys (for example
// from APP_PREVIOUS_KEYS) accepted for decryption.
func FromAppKey(appKey string, previous ...string) (*Encrypter, error) {
	key, err := ParseKey(appKey)
	if err != nil {
		return nil, err
	}
	var prev [][]byte
	for _, p := range previous {
		if strings.TrimSpace(p) == "" {
			continue
		}
		k, err := ParseKey(p)
		if err != nil {
			return nil, err
		}
		prev = append(prev, k)
	}
	return New(key, prev...)
}

// Encrypt seals plaintext and returns URL-safe base64 text. additionalData, if
// given, must be supplied again to decrypt; it binds the ciphertext to a context
// (such as a cookie name) without being stored in it.
func (e *Encrypter) Encrypt(plaintext []byte, additionalData ...[]byte) (string, error) {
	ks := e.keys[0]
	nonce := make([]byte, ks.aead.NonceSize(), ks.aead.NonceSize()+len(plaintext)+ks.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := ks.aead.Seal(nonce, nonce, plaintext, join(additionalData))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt opens a value made by Encrypt with the current or a previous key.
func (e *Encrypter) Decrypt(token string, additionalData ...[]byte) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, ErrInvalid
	}
	ad := join(additionalData)
	for _, ks := range e.keys {
		n := ks.aead.NonceSize()
		if len(raw) < n+ks.aead.Overhead() {
			return nil, ErrInvalid
		}
		if plain, err := ks.aead.Open(nil, raw[:n], raw[n:], ad); err == nil {
			return plain, nil
		}
	}
	return nil, ErrInvalid
}

// EncryptString encrypts a string.
func (e *Encrypter) EncryptString(s string) (string, error) { return e.Encrypt([]byte(s)) }

// DecryptString decrypts a value made by EncryptString.
func (e *Encrypter) DecryptString(token string) (string, error) {
	b, err := e.Decrypt(token)
	return string(b), err
}

// Sign returns an HMAC-SHA256 signature of data, URL-safe base64.
func (e *Encrypter) Sign(data []byte) string {
	m := hmac.New(sha256.New, e.keys[0].mac)
	m.Write(data)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Verify reports whether sig is a valid signature of data, in constant time.
func (e *Encrypter) Verify(data []byte, sig string) bool {
	want, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	for _, ks := range e.keys {
		m := hmac.New(sha256.New, ks.mac)
		m.Write(data)
		if hmac.Equal(m.Sum(nil), want) {
			return true
		}
	}
	return false
}

func join(parts [][]byte) []byte {
	switch len(parts) {
	case 0:
		return nil
	case 1:
		return parts[0]
	}
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
		out = append(out, 0)
	}
	return out
}
