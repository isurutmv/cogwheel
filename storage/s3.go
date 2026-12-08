package storage

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/internal/sigv4"
)

// S3 stores files in an S3-compatible bucket over the S3 REST API, signed
// with AWS Signature V4. It works with Amazon S3, Cloudflare R2, MinIO,
// DigitalOcean Spaces, Backblaze B2 and Google Cloud Storage (HMAC keys, with
// Endpoint https://storage.googleapis.com).
type S3 struct {
	bucket, region, endpoint, publicURL, prefix string
	pathStyle                                   bool
	creds                                       sigv4.Credentials
	client                                      *http.Client
}

// NewS3 returns an S3 driver for the disk configuration.
func NewS3(dc DiskConfig) (*S3, error) {
	if dc.Bucket == "" {
		return nil, errors.New("storage: an s3 disk needs a Bucket")
	}
	s := &S3{bucket: dc.Bucket, region: dc.Region, endpoint: strings.TrimRight(dc.Endpoint, "/"),
		publicURL: strings.TrimRight(dc.URL, "/"), prefix: strings.Trim(dc.Prefix, "/"),
		creds:  sigv4.Credentials{AccessKey: dc.Key, SecretKey: dc.Secret, SessionToken: dc.SessionToken},
		client: &http.Client{Timeout: 5 * time.Minute}}
	if s.region == "" {
		s.region = "us-east-1"
	}
	s.pathStyle = s.endpoint != ""
	if dc.PathStyle != nil {
		s.pathStyle = *dc.PathStyle
	}
	if s.endpoint == "" {
		s.endpoint = "https://s3." + s.region + ".amazonaws.com"
	}
	return s, nil
}

func (s *S3) key(p string) (string, error) {
	c, err := Clean(p)
	if err != nil {
		return "", err
	}
	if s.prefix != "" {
		c = s.prefix + "/" + c
	}
	return c, nil
}

// objectURL returns the URL of a key (or of the bucket for key "").
func (s *S3) objectURL(key string) string {
	if s.pathStyle {
		return s.endpoint + "/" + s.bucket + "/" + sigv4.EscapePath(key)
	}
	u, _ := url.Parse(s.endpoint)
	return u.Scheme + "://" + s.bucket + "." + u.Host + "/" + sigv4.EscapePath(key)
}

func (s *S3) do(ctx context.Context, method, rawURL string, body io.Reader, size int64, hash string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if size >= 0 && body != nil {
		req.ContentLength = size
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if hash == "" {
		hash = sigv4.HashHex(nil)
	}
	req.Header.Set("X-Amz-Content-Sha256", hash)
	sigv4.Sign(req, s.creds, s.region, "s3", hash, time.Now())
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrNotFound
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		var e struct {
			Code    string
			Message string
		}
		if xml.Unmarshal(b, &e) == nil && e.Code != "" {
			return nil, fmt.Errorf("storage: s3 %s %s: %s: %s", method, req.URL.Path, e.Code, e.Message)
		}
		return nil, fmt.Errorf("storage: s3 %s %s answered %d", method, req.URL.Path, resp.StatusCode)
	}
	return resp, nil
}

// Put implements Driver. A body of unknown size is read into memory first,
// since S3 needs the length; pass PutOptions.Size to stream large files.
func (s *S3) Put(ctx context.Context, p string, r io.Reader, opts PutOptions) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	size, hash := opts.Size, sigv4.UnsignedPayload
	if size <= 0 {
		b, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		r, size, hash = bytes.NewReader(b), int64(len(b)), sigv4.HashHex(b)
	}
	resp, err := s.do(ctx, http.MethodPut, s.objectURL(key), r, size, hash,
		map[string]string{"Content-Type": contentType(p, opts.ContentType)})
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Get implements Driver.
func (s *S3) Get(ctx context.Context, p string) (io.ReadCloser, error) {
	key, err := s.key(p)
	if err != nil {
		return nil, err
	}
	resp, err := s.do(ctx, http.MethodGet, s.objectURL(key), nil, -1, "", nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Stat implements Driver.
func (s *S3) Stat(ctx context.Context, p string) (File, error) {
	key, err := s.key(p)
	if err != nil {
		return File{}, err
	}
	resp, err := s.do(ctx, http.MethodHead, s.objectURL(key), nil, -1, "", nil)
	if err != nil {
		return File{}, err
	}
	resp.Body.Close()
	size, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	mod, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	c, _ := Clean(p)
	return File{Path: c, Size: size, LastModified: mod}, nil
}

// Delete implements Driver.
func (s *S3) Delete(ctx context.Context, p string) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	resp, err := s.do(ctx, http.MethodDelete, s.objectURL(key), nil, -1, "", nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

type listResult struct {
	Contents []struct {
		Key          string
		Size         int64
		LastModified time.Time
	}
	IsTruncated           bool
	NextContinuationToken string
}

// List implements Driver.
func (s *S3) List(ctx context.Context, dir string, recursive bool) ([]File, error) {
	prefix := strings.Trim(dir, "/")
	if s.prefix != "" {
		prefix = strings.Trim(s.prefix+"/"+prefix, "/")
	}
	if prefix != "" {
		prefix += "/"
	}
	var files []File
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if !recursive {
			q.Set("delimiter", "/")
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		base := s.objectURL("")
		resp, err := s.do(ctx, http.MethodGet, base+"?"+q.Encode(), nil, -1, "", nil)
		if err != nil {
			return nil, err
		}
		var res listResult
		err = xml.NewDecoder(resp.Body).Decode(&res)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("storage: decoding the s3 listing: %w", err)
		}
		for _, c := range res.Contents {
			if strings.HasSuffix(c.Key, "/") {
				continue // a "folder" placeholder
			}
			key := c.Key
			if s.prefix != "" {
				key = strings.TrimPrefix(key, s.prefix+"/")
			}
			files = append(files, File{Path: key, Size: c.Size, LastModified: c.LastModified})
		}
		if !res.IsTruncated || res.NextContinuationToken == "" {
			return files, nil
		}
		token = res.NextContinuationToken
	}
}

// Copy implements Driver.
func (s *S3) Copy(ctx context.Context, from, to string) error {
	src, err := s.key(from)
	if err != nil {
		return err
	}
	dst, err := s.key(to)
	if err != nil {
		return err
	}
	resp, err := s.do(ctx, http.MethodPut, s.objectURL(dst), nil, -1, "",
		map[string]string{"X-Amz-Copy-Source": "/" + s.bucket + "/" + sigv4.EscapePath(src)})
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// URL implements Driver: the disk's URL (a CDN, or the bucket's public
// address) followed by the key.
func (s *S3) URL(p string) (string, error) {
	key, err := s.key(p)
	if err != nil {
		return "", err
	}
	if s.publicURL != "" {
		return s.publicURL + "/" + sigv4.EscapePath(key), nil
	}
	return s.objectURL(key), nil
}

// TemporaryURL implements Driver with a presigned GET URL (at most 7 days).
func (s *S3) TemporaryURL(ctx context.Context, p string, expires time.Duration) (string, error) {
	key, err := s.key(p)
	if err != nil {
		return "", err
	}
	if expires > 7*24*time.Hour {
		return "", errors.New("storage: S3 temporary URLs last at most 7 days")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return "", err
	}
	return sigv4.Presign(req, s.creds, s.region, "s3", expires, time.Now()), nil
}
