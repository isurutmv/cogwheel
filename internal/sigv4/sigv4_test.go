package sigv4

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

var creds = Credentials{AccessKey: "AKIDEXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}

// The "get-vanilla" case of AWS's Signature Version 4 test suite.
func TestVanilla(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://example.amazonaws.com/", nil)
	now := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	Sign(r, creds, "us-east-1", "service", HashHex(nil), now)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := r.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization =\n%s\nwant\n%s", got, want)
	}
}

// The presigned GET example from the S3 documentation.
func TestPresignS3Example(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	got := Presign(r, Credentials{AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}, "us-east-1", "s3", 86400*time.Second, now)
	if !strings.HasSuffix(got, "X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404") {
		t.Errorf("presigned URL = %s", got)
	}
}

func TestEscape(t *testing.T) {
	if got := EscapePath("photos/my cat+dog.jpg"); got != "photos/my%20cat%2Bdog.jpg" {
		t.Errorf("EscapePath = %s", got)
	}
	if got := escape("a\x01b", false); got != "a%01b" {
		t.Errorf("escape = %s", got)
	}
}
