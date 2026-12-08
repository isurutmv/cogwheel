package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/crypt"
	thttp "github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/signedurl"
)

// suite checks the behavior every driver shares.
func suite(t *testing.T, s *Storage) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Put(ctx, "docs/readme.txt", []byte("hello")))
	must(s.PutStream(ctx, "docs/sub/deep.json", strings.NewReader(`{"a":1}`)))
	must(s.PutStream(ctx, "top.bin", bytes.NewReader([]byte{1, 2, 3}), PutOptions{Size: 3}))

	if b, err := s.Read(ctx, "docs/readme.txt"); err != nil || string(b) != "hello" {
		t.Errorf("read = %q %v", b, err)
	}
	if ok, _ := s.Exists(ctx, "docs/readme.txt"); !ok {
		t.Error("exists")
	}
	if ok, err := s.Exists(ctx, "nope.txt"); ok || err != nil {
		t.Errorf("missing exists = %v %v", ok, err)
	}
	if _, err := s.Read(ctx, "nope.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing read = %v", err)
	}
	if n, _ := s.Size(ctx, "docs/sub/deep.json"); n != 7 {
		t.Errorf("size = %d", n)
	}
	if mod, _ := s.LastModified(ctx, "top.bin"); time.Since(mod) > time.Minute {
		t.Errorf("last modified = %v", mod)
	}
	must(s.Put(ctx, "docs/readme.txt", []byte("replaced")))
	if b, _ := s.Read(ctx, "docs/readme.txt"); string(b) != "replaced" {
		t.Errorf("overwrite = %q", b)
	}

	files, err := s.Files(ctx, "docs")
	must(err)
	if len(files) != 1 || files[0].Path != "docs/readme.txt" || files[0].Size != 8 {
		t.Errorf("files = %+v", files)
	}
	all, err := s.AllFiles(ctx, "")
	must(err)
	var names []string
	for _, f := range all {
		names = append(names, f.Path)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "docs/readme.txt,docs/sub/deep.json,top.bin" {
		t.Errorf("all files = %v", names)
	}

	must(s.Copy(ctx, "top.bin", "copies/top.bin"))
	must(s.Move(ctx, "copies/top.bin", "moved/top.bin"))
	if ok, _ := s.Exists(ctx, "copies/top.bin"); ok {
		t.Error("move left the source")
	}
	if b, _ := s.Read(ctx, "moved/top.bin"); !bytes.Equal(b, []byte{1, 2, 3}) {
		t.Errorf("moved = %v", b)
	}
	must(s.Delete(ctx, "moved/top.bin", "never-existed"))
	must(s.DeleteDirectory(ctx, "docs"))
	if left, _ := s.AllFiles(ctx, ""); len(left) != 1 {
		t.Errorf("left after deletes = %+v", left)
	}

	for _, bad := range []string{"../escape.txt", "a/../../escape.txt", ""} {
		if err := s.Put(ctx, bad, []byte("x")); err == nil {
			t.Errorf("path %q should be refused", bad)
		}
	}
}

func TestLocal(t *testing.T) {
	dir := t.TempDir()
	d, err := NewLocal(filepath.Join(dir, "public"), "/storage", "public", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New("public", d)
	suite(t, s)

	if u, _ := s.URL("avatars/my photo.jpg"); u != "/storage/avatars/my%20photo.jpg" {
		t.Errorf("url = %s", u)
	}
	if _, err := s.TemporaryURL(context.Background(), "x", time.Minute); err == nil {
		t.Error("temporary URLs need a signer")
	}
	// A symlink pointing outside the disk can't be followed.
	secret := filepath.Join(dir, "secret.txt")
	os.WriteFile(secret, []byte("top secret"), 0o600)
	if err := os.Symlink(secret, filepath.Join(dir, "public", "link.txt")); err == nil {
		if b, err := s.Read(context.Background(), "link.txt"); err == nil {
			t.Errorf("read through a symlink out of the disk: %q", b)
		}
	}
}

// fakeS3 is an in-memory S3 that checks requests are signed.
type fakeS3 struct {
	t       *testing.T
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/") || r.Header.Get("X-Amz-Content-Sha256") == "" {
		w.WriteHeader(403)
		fmt.Fprint(w, "<Error><Code>AccessDenied</Code><Message>unsigned</Message></Error>")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rest := strings.TrimPrefix(r.URL.Path, "/bucket")
	key := strings.TrimPrefix(rest, "/")
	switch {
	case r.Method == http.MethodGet && key == "":
		prefix, delim := r.URL.Query().Get("prefix"), r.URL.Query().Get("delimiter")
		var keys []string
		for k := range f.objects {
			if strings.HasPrefix(k, prefix) && (delim == "" || !strings.Contains(k[len(prefix):], delim)) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		start := 0
		if tok := r.URL.Query().Get("continuation-token"); tok != "" {
			fmt.Sscan(tok, &start)
		}
		end := min(start+2, len(keys)) // pages of two, to exercise continuation
		type content struct {
			Key          string
			Size         int
			LastModified string
		}
		res := struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			Contents              []content
			IsTruncated           bool
			NextContinuationToken string
		}{IsTruncated: end < len(keys), NextContinuationToken: fmt.Sprint(end)}
		for _, k := range keys[start:end] {
			res.Contents = append(res.Contents, content{k, len(f.objects[k]), time.Now().UTC().Format("2006-01-02T15:04:05.000Z")})
		}
		xml.NewEncoder(w).Encode(res)
	case r.Method == http.MethodPut:
		if src := r.Header.Get("X-Amz-Copy-Source"); src != "" {
			from := strings.TrimPrefix(src, "/bucket/")
			data, ok := f.objects[from]
			if !ok {
				w.WriteHeader(404)
				return
			}
			f.objects[key] = append([]byte(nil), data...)
			fmt.Fprint(w, "<CopyObjectResult/>")
			return
		}
		b, _ := io.ReadAll(r.Body)
		if int64(len(b)) != r.ContentLength {
			w.WriteHeader(400)
			return
		}
		f.objects[key], f.types[key] = b, r.Header.Get("Content-Type")
	case r.Method == http.MethodGet, r.Method == http.MethodHead:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		if r.Method == http.MethodGet {
			w.Write(data)
		}
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(204)
	}
}

func TestS3(t *testing.T) {
	f := &fakeS3{t: t, objects: map[string][]byte{}, types: map[string]string{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	d, err := NewS3(DiskConfig{Bucket: "bucket", Region: "auto", Endpoint: srv.URL, Key: "key", Secret: "secret", URL: "https://cdn.acme.test"})
	if err != nil {
		t.Fatal(err)
	}
	s := New("s3", d)
	suite(t, s)

	ctx := context.Background()
	_ = s.Put(ctx, "img/logo.png", []byte("png"))
	if f.types["img/logo.png"] != "image/png" {
		t.Errorf("content type = %q", f.types["img/logo.png"])
	}
	if u, _ := s.URL("img/logo.png"); u != "https://cdn.acme.test/img/logo.png" {
		t.Errorf("url = %s", u)
	}
	tmp, err := s.TemporaryURL(ctx, "img/logo.png", 10*time.Minute)
	if err != nil || !strings.HasPrefix(tmp, srv.URL+"/bucket/img/logo.png?") || !strings.Contains(tmp, "X-Amz-Expires=600") || !strings.Contains(tmp, "X-Amz-Signature=") {
		t.Errorf("temporary url = %s %v", tmp, err)
	}
	if _, err := s.TemporaryURL(ctx, "x", 8*24*time.Hour); err == nil {
		t.Error("more than 7 days should fail")
	}

	// A prefix scopes the disk to a folder.
	pd, _ := NewS3(DiskConfig{Bucket: "bucket", Endpoint: srv.URL, Key: "key", Secret: "secret", Prefix: "tenant-1"})
	ps := New("p", pd)
	_ = ps.Put(ctx, "a.txt", []byte("a"))
	if _, ok := f.objects["tenant-1/a.txt"]; !ok {
		t.Error("prefix not applied")
	}
	if files, _ := ps.AllFiles(ctx, ""); len(files) != 1 || files[0].Path != "a.txt" {
		t.Errorf("prefixed listing = %+v", files)
	}

	// AWS default: virtual-hosted URLs.
	aws, _ := NewS3(DiskConfig{Bucket: "photos", Region: "eu-west-1"})
	if u, _ := aws.URL("a b.jpg"); u != "https://photos.s3.eu-west-1.amazonaws.com/a%20b.jpg" {
		t.Errorf("aws url = %s", u)
	}
	bad, _ := NewS3(DiskConfig{Bucket: "bucket", Endpoint: srv.URL, Key: "wrong", Secret: "x"})
	if err := bad.Put(ctx, "x", strings.NewReader("x"), PutOptions{}); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("an S3 error should surface: %v", err)
	}
}

func uploadHeader(t *testing.T, name, content string) *multipart.FileHeader {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("file", name)
	part.Write([]byte(content))
	w.Close()
	r, _ := http.NewRequest("POST", "/", &buf)
	r.Header.Set("Content-Type", w.FormDataContentType())
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}
	return r.MultipartForm.File["file"][0]
}

func TestUploadsServingAndTemporaryURLs(t *testing.T) {
	ctx := context.Background()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	enc, _ := crypt.New(key)
	signer := signedurl.New(enc)
	m := NewManager(Config{Default: "local", Disks: map[string]DiskConfig{
		"local":  {Driver: "local", Root: t.TempDir()},
		"public": {Driver: "local", Root: t.TempDir(), URL: "/storage"},
		"weird":  {Driver: "ftp"},
	}}, WithTemporaryURLs(func(disk, p string, exp time.Time) (string, error) {
		return signer.Sign("/storage-temp/"+disk+"/"+p, exp)
	}))
	Use(m)
	t.Cleanup(func() { Use(nil) })

	p, err := Disk().PutUpload(ctx, "invoices", uploadHeader(t, "Invoice.PDF", "%PDF data"))
	if err != nil || !strings.HasPrefix(p, "invoices/") || !strings.HasSuffix(p, ".pdf") {
		t.Fatalf("upload = %s %v", p, err)
	}
	if b, _ := Disk("local").Read(ctx, p); string(b) != "%PDF data" {
		t.Errorf("uploaded = %q", b)
	}
	if p2, _ := Disk("public").PutUploadAs(ctx, "", "avatar.png", uploadHeader(t, "x.png", "png")); p2 != "avatar.png" {
		t.Errorf("upload as = %s", p2)
	}
	for _, name := range []string{"weird", "missing"} {
		if _, err := m.Disk(name); err == nil {
			t.Errorf("disk %q should fail", name)
		}
	}

	r := thttp.NewRouter()
	r.Middleware(signer.Middleware()).Get("/storage-temp/{disk}/{path...}", TemporaryHandler(m))
	r.Get("/download", func(c *thttp.Context) error { return Disk().Serve(c, p, "invoice.pdf") })
	r.Build()
	get := func(u string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		return w
	}
	link, err := Disk().TemporaryURL(ctx, p, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(link); w.Code != 200 || w.Body.String() != "%PDF data" || w.Header().Get("Content-Type") != "application/pdf" {
		t.Errorf("temporary link = %d %q %s", w.Code, w.Body.String(), w.Header().Get("Content-Type"))
	}
	if w := get(strings.Replace(link, "invoices", "other", 1)); w.Code != 403 {
		t.Errorf("tampered link = %d", w.Code)
	}
	if w := get("/download"); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), `filename=invoice.pdf`) {
		t.Errorf("download = %d %v", w.Code, w.Header())
	}
}
