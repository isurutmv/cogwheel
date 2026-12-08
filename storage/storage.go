// Package storage reads and writes files on disks: a local directory, or an
// S3-compatible bucket (Amazon S3, Cloudflare R2, MinIO, DigitalOcean Spaces,
// Google Cloud Storage with HMAC keys).
//
//	path, err := storage.Disk("public").PutUpload(ctx, "avatars", fileHeader)
//	url, _ := storage.Disk("public").URL(path)
//	link, _ := storage.Disk("s3").TemporaryURL(ctx, "reports/q3.pdf", 10*time.Minute)
package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"path"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned for files that don't exist.
var ErrNotFound = errors.New("storage: file not found")

// File describes a stored file.
type File struct {
	Path         string
	Size         int64
	LastModified time.Time
}

// PutOptions are optional settings for a write.
type PutOptions struct {
	ContentType string // default: from the extension
	// Size, when known, lets S3 stream the body instead of buffering it.
	Size int64
}

// Driver is a disk's backend.
type Driver interface {
	Put(ctx context.Context, path string, r io.Reader, opts PutOptions) error
	Get(ctx context.Context, path string) (io.ReadCloser, error)
	Stat(ctx context.Context, path string) (File, error)
	Delete(ctx context.Context, path string) error
	// List returns files under dir: directly in it, or everywhere below it.
	List(ctx context.Context, dir string, recursive bool) ([]File, error)
	Copy(ctx context.Context, from, to string) error
	// URL returns a public address for the file, if the disk has one.
	URL(path string) (string, error)
	// TemporaryURL returns an address that works until it expires.
	TemporaryURL(ctx context.Context, path string, expires time.Duration) (string, error)
}

// Clean validates a file path: slash-separated, relative, without "..".
func Clean(p string) (string, error) {
	p = strings.ReplaceAll(p, "\\", "/")
	c := path.Clean("/" + p)[1:]
	if c == "" || c == "." {
		return "", fmt.Errorf("storage: empty path")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("storage: %q leaves the disk", p)
		}
	}
	return c, nil
}

// Storage is a disk: a driver with helpers.
type Storage struct {
	Driver
	name string
}

// New wraps a driver.
func New(name string, d Driver) *Storage { return &Storage{Driver: d, name: name} }

// Name returns the disk's name.
func (s *Storage) Name() string { return s.name }

func contentType(p, given string) string {
	if given != "" {
		return given
	}
	if t := mime.TypeByExtension(path.Ext(p)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// Put writes data to path, replacing any file there.
func (s *Storage) Put(ctx context.Context, p string, data []byte) error {
	return s.Driver.Put(ctx, p, bytes.NewReader(data), PutOptions{ContentType: contentType(p, ""), Size: int64(len(data))})
}

// PutStream writes from a reader.
func (s *Storage) PutStream(ctx context.Context, p string, r io.Reader, opts ...PutOptions) error {
	var o PutOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.ContentType = contentType(p, o.ContentType)
	return s.Driver.Put(ctx, p, r, o)
}

// PutUpload stores an uploaded file under dir with a random name (keeping its
// extension) and returns the path.
func (s *Storage) PutUpload(ctx context.Context, dir string, fh *multipart.FileHeader) (string, error) {
	return s.PutUploadAs(ctx, dir, randomName()+strings.ToLower(path.Ext(fh.Filename)), fh)
}

// PutUploadAs stores an uploaded file at dir/name.
func (s *Storage) PutUploadAs(ctx context.Context, dir, name string, fh *multipart.FileHeader) (string, error) {
	f, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	p := strings.Trim(dir, "/") + "/" + name
	if dir == "" {
		p = name
	}
	ct := fh.Header.Get("Content-Type")
	if ct == "" || ct == "application/octet-stream" {
		ct = contentType(name, "")
	}
	return p, s.Driver.Put(ctx, p, f, PutOptions{ContentType: ct, Size: fh.Size})
}

func randomName() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Read returns a file's contents.
func (s *Storage) Read(ctx context.Context, p string) ([]byte, error) {
	r, err := s.Get(ctx, p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// Exists reports whether a file exists.
func (s *Storage) Exists(ctx context.Context, p string) (bool, error) {
	_, err := s.Stat(ctx, p)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Size returns a file's size in bytes.
func (s *Storage) Size(ctx context.Context, p string) (int64, error) {
	f, err := s.Stat(ctx, p)
	return f.Size, err
}

// LastModified returns when a file last changed.
func (s *Storage) LastModified(ctx context.Context, p string) (time.Time, error) {
	f, err := s.Stat(ctx, p)
	return f.LastModified, err
}

// Delete deletes files; missing files are not an error.
func (s *Storage) Delete(ctx context.Context, paths ...string) error {
	var errs []error
	for _, p := range paths {
		if err := s.Driver.Delete(ctx, p); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Move moves a file.
func (s *Storage) Move(ctx context.Context, from, to string) error {
	if err := s.Copy(ctx, from, to); err != nil {
		return err
	}
	return s.Driver.Delete(ctx, from)
}

// Files lists the files directly in dir.
func (s *Storage) Files(ctx context.Context, dir string) ([]File, error) {
	return s.List(ctx, dir, false)
}

// AllFiles lists every file below dir.
func (s *Storage) AllFiles(ctx context.Context, dir string) ([]File, error) {
	return s.List(ctx, dir, true)
}

// DeleteDirectory deletes every file below dir.
func (s *Storage) DeleteDirectory(ctx context.Context, dir string) error {
	files, err := s.AllFiles(ctx, dir)
	if err != nil {
		return err
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	return s.Delete(ctx, paths...)
}

// ---- disks -------------------------------------------------------------------------------

// DiskConfig configures one named disk.
type DiskConfig struct {
	// Driver is "local" or "s3".
	Driver string
	// Root is the local driver's directory.
	Root string
	// URL is the public address files are served from: "/storage" for a local
	// disk served by the app, a CDN for a bucket.
	URL string

	// S3.
	Bucket       string
	Region       string // "auto" for R2
	Endpoint     string // for R2, MinIO, Spaces, GCS (https://storage.googleapis.com)
	Key          string
	Secret       string
	SessionToken string
	// PathStyle puts the bucket in the path (endpoint/bucket/key), as MinIO
	// needs; it is the default when Endpoint is set.
	PathStyle *bool
	// Prefix scopes every path to a folder of the bucket.
	Prefix string
}

// Config lists the disks.
type Config struct {
	Default string
	Disks   map[string]DiskConfig
}

// Manager builds named disks on first use.
type Manager struct {
	cfg    Config
	signer TemporaryURLSigner
	mu     sync.Mutex
	disks  map[string]*Storage
}

// Option configures a Manager.
type Option func(*Manager)

// WithTemporaryURLs lets local disks make temporary URLs, signed by signer
// (new projects pass one that signs URLs for the /storage-temp route).
func WithTemporaryURLs(signer TemporaryURLSigner) Option {
	return func(m *Manager) { m.signer = signer }
}

// NewManager returns a manager for cfg.
func NewManager(cfg Config, opts ...Option) *Manager {
	if cfg.Default == "" {
		cfg.Default = "local"
	}
	m := &Manager{cfg: cfg, disks: map[string]*Storage{}}
	for _, o := range opts {
		o(m)
	}
	return m
}

// Disk returns the named disk ("" for the default).
func (m *Manager) Disk(name string) (*Storage, error) {
	if name == "" {
		name = m.cfg.Default
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.disks[name]; ok {
		return d, nil
	}
	dc, ok := m.cfg.Disks[name]
	if !ok {
		return nil, fmt.Errorf("storage: no disk named %q", name)
	}
	var d Driver
	var err error
	switch dc.Driver {
	case "local":
		d, err = NewLocal(dc.Root, dc.URL, name, m.signer)
	case "s3":
		d, err = NewS3(dc)
	default:
		err = fmt.Errorf("storage: disk %q has unknown driver %q (use local or s3)", name, dc.Driver)
	}
	if err != nil {
		return nil, err
	}
	s := New(name, d)
	m.disks[name] = s
	return s, nil
}

// Set replaces a disk, such as with a temporary one in tests.
func (m *Manager) Set(name string, s *Storage) {
	m.mu.Lock()
	m.disks[name] = s
	m.mu.Unlock()
}

// MustDisk is Disk that panics.
func (m *Manager) MustDisk(name string) *Storage {
	d, err := m.Disk(name)
	if err != nil {
		panic(err)
	}
	return d
}

var (
	defMu sync.RWMutex
	def   *Manager
)

// Use sets the default manager.
func Use(m *Manager) {
	defMu.Lock()
	def = m
	defMu.Unlock()
}

// Default returns the default manager (nil until Use).
func Default() *Manager {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Disk returns a disk of the default manager; it panics when storage isn't
// configured or the disk doesn't exist, as that is a setup error.
func Disk(name ...string) *Storage {
	m := Default()
	if m == nil {
		panic("storage: no default manager; new projects set one in AppServiceProvider (storage.Use)")
	}
	n := ""
	if len(name) > 0 {
		n = name[0]
	}
	return m.MustDisk(n)
}
