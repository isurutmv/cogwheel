// Package sigv4 signs HTTP requests with AWS Signature Version 4, for the SES
// mail transport and S3-compatible storage (AWS, R2, MinIO...).
package sigv4

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Credentials are an access key pair, with a session token for temporary
// credentials.
type Credentials struct {
	AccessKey    string
	SecretKey    string
	SessionToken string
}

// UnsignedPayload is the body hash for requests whose body isn't hashed (S3
// presigned URLs).
const UnsignedPayload = "UNSIGNED-PAYLOAD"

// HashHex returns the hex SHA-256 of b.
func HashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// escape encodes a URI component the way SigV4 requires (RFC 3986 unreserved
// characters stay as they are).
func escape(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// EscapePath encodes an object key for a URL path, keeping slashes.
func EscapePath(p string) string { return escape(p, true) }

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, escape(k, false)+"="+escape(v, false))
		}
	}
	return strings.Join(parts, "&")
}

func scope(t time.Time, region, service string) string {
	return t.Format("20060102") + "/" + region + "/" + service + "/aws4_request"
}

func signingKey(secret string, t time.Time, region, service string) []byte {
	k := hmacSHA256([]byte("AWS4"+secret), t.Format("20060102"))
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, service)
	return hmacSHA256(k, "aws4_request")
}

// canonicalRequest builds the canonical request for the given headers to sign.
func canonicalRequest(r *http.Request, signed []string, payloadHash string) string {
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	var headers strings.Builder
	for _, h := range signed {
		v := r.Header.Get(h)
		if h == "host" {
			v = r.Host
			if v == "" {
				v = r.URL.Host
			}
		}
		headers.WriteString(h + ":" + strings.Join(strings.Fields(v), " ") + "\n")
	}
	return strings.Join([]string{r.Method, path, canonicalQuery(r.URL.Query()), headers.String(),
		strings.Join(signed, ";"), payloadHash}, "\n")
}

func signedHeaders(r *http.Request) []string {
	signed := []string{"host"}
	for k := range r.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || lk == "content-md5" || strings.HasPrefix(lk, "x-amz-") {
			signed = append(signed, lk)
		}
	}
	sort.Strings(signed)
	return signed
}

// Sign adds the X-Amz-Date (and session token) headers and the Authorization
// header to r. payloadHash is HashHex(body), or UnsignedPayload.
func Sign(r *http.Request, c Credentials, region, service, payloadHash string, now time.Time) {
	now = now.UTC()
	r.Header.Set("X-Amz-Date", now.Format("20060102T150405Z"))
	if c.SessionToken != "" {
		r.Header.Set("X-Amz-Security-Token", c.SessionToken)
	}
	signed := signedHeaders(r)
	sc := scope(now, region, service)
	toSign := "AWS4-HMAC-SHA256\n" + now.Format("20060102T150405Z") + "\n" + sc + "\n" +
		HashHex([]byte(canonicalRequest(r, signed, payloadHash)))
	sig := hex.EncodeToString(hmacSHA256(signingKey(c.SecretKey, now, region, service), toSign))
	r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+sc+
		", SignedHeaders="+strings.Join(signed, ";")+", Signature="+sig)
}

// Presign returns r's URL with a query-string signature valid for expires
// (S3 GET links).
func Presign(r *http.Request, c Credentials, region, service string, expires time.Duration, now time.Time) string {
	now = now.UTC()
	q := r.URL.Query()
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", c.AccessKey+"/"+scope(now, region, service))
	q.Set("X-Amz-Date", now.Format("20060102T150405Z"))
	q.Set("X-Amz-Expires", strconv.Itoa(int(expires/time.Second)))
	q.Set("X-Amz-SignedHeaders", "host")
	if c.SessionToken != "" {
		q.Set("X-Amz-Security-Token", c.SessionToken)
	}
	r.URL.RawQuery = canonicalQuery(q)
	toSign := "AWS4-HMAC-SHA256\n" + now.Format("20060102T150405Z") + "\n" + scope(now, region, service) + "\n" +
		HashHex([]byte(canonicalRequest(r, []string{"host"}, UnsignedPayload)))
	sig := hex.EncodeToString(hmacSHA256(signingKey(c.SecretKey, now, region, service), toSign))
	return r.URL.String() + "&X-Amz-Signature=" + sig
}
