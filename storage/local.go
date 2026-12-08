package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/http"
)

// TemporaryURLSigner makes a signed URL for a file of a local disk, valid until
// expires.
type TemporaryURLSigner func(disk, path string, expires time.Time) (string, error)

// Local stores files under a directory. Every operation goes through
// os.Root, so no path (or symlink) can reach outside it. The root is opened
// per operation rather than held open, so the directory can be removed or
// replaced (Windows refuses to delete a directory with an open handle).
type Local struct {
	dir    string
	url    string
	disk   string
	signer TemporaryURLSigner
}

// NewLocal returns a local driver for dir, creating it if needed. url is the
// public base address ("" if the files aren't public).
func NewLocal(dir, url, disk string, signer TemporaryURLSigner) (*Local, error) {
	if dir == "" {
		return nil, errors.New("storage: a local disk needs a Root directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // the app's own storage directory
		return nil, err
	}
	return &Local{dir: dir, url: strings.TrimRight(url, "/"), disk: disk, signer: signer}, nil
}

// open opens the disk's directory as an os.Root; callers close it. Files
// opened through it stay usable after it is closed.
func (l *Local) open() (*os.Root, error) {
	if err := os.MkdirAll(l.dir, 0o755); err != nil { //nolint:gosec // the app's own storage directory
		return nil, err
	}
	return os.OpenRoot(l.dir)
}

func notFound(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

// Put implements Driver. The file is written to a temporary name and renamed,
// so readers never see half a file.
func (l *Local) Put(_ context.Context, p string, r io.Reader, _ PutOptions) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	root, err := l.open()
	if err != nil {
		return err
	}
	defer root.Close()
	if dir := path.Dir(p); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := p + ".tmp-" + randomName()[:12]
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		_ = root.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return root.Rename(tmp, p)
}

// Get implements Driver.
func (l *Local) Get(_ context.Context, p string) (io.ReadCloser, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	root, err := l.open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(p)
	if err != nil {
		return nil, notFound(err)
	}
	if st, err := f.Stat(); err == nil && st.IsDir() {
		f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

// Stat implements Driver.
func (l *Local) Stat(_ context.Context, p string) (File, error) {
	p, err := Clean(p)
	if err != nil {
		return File{}, err
	}
	root, err := l.open()
	if err != nil {
		return File{}, err
	}
	defer root.Close()
	st, err := root.Stat(p)
	if err != nil {
		return File{}, notFound(err)
	}
	if st.IsDir() {
		return File{}, ErrNotFound
	}
	return File{Path: p, Size: st.Size(), LastModified: st.ModTime()}, nil
}

// Delete implements Driver.
func (l *Local) Delete(_ context.Context, p string) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	root, err := l.open()
	if err != nil {
		return err
	}
	defer root.Close()
	return notFound(root.Remove(p))
}

// List implements Driver.
func (l *Local) List(_ context.Context, dir string, recursive bool) ([]File, error) {
	start := "."
	if d := strings.Trim(dir, "/"); d != "" {
		c, err := Clean(d)
		if err != nil {
			return nil, err
		}
		start = c
	}
	root, err := l.open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files []File
	err = fs.WalkDir(root.FS(), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() {
			if p != start && !recursive {
				return fs.SkipDir
			}
			return nil
		}
		if strings.Contains(path.Base(p), ".tmp-") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files = append(files, File{Path: p, Size: info.Size(), LastModified: info.ModTime()})
		return nil
	})
	return files, err
}

// Copy implements Driver.
func (l *Local) Copy(ctx context.Context, from, to string) error {
	r, err := l.Get(ctx, from)
	if err != nil {
		return err
	}
	defer r.Close()
	return l.Put(ctx, to, r, PutOptions{})
}

// URL implements Driver.
func (l *Local) URL(p string) (string, error) {
	if l.url == "" {
		return "", fmt.Errorf("storage: disk %q has no public URL (set its URL)", l.disk)
	}
	p, err := Clean(p)
	if err != nil {
		return "", err
	}
	return l.url + "/" + escapePath(p), nil
}

// TemporaryURL implements Driver with a signed link to the app's
// /storage-temp route.
func (l *Local) TemporaryURL(_ context.Context, p string, expires time.Duration) (string, error) {
	if l.signer == nil {
		return "", fmt.Errorf("storage: temporary URLs for local disks need storage.WithTemporaryURLs")
	}
	p, err := Clean(p)
	if err != nil {
		return "", err
	}
	return l.signer(l.disk, p, clock.Now().Add(expires))
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = strings.ReplaceAll(urlEscape(s), "+", "%20")
	}
	return strings.Join(parts, "/")
}

func urlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || strings.IndexByte("-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// ---- serving files ------------------------------------------------------------------------

// Serve writes a file to the response, with its content type. A download name
// makes the browser save it instead of showing it.
func (s *Storage) Serve(c *http.Context, p string, downloadName ...string) error {
	st, err := s.Stat(c, p)
	if errors.Is(err, ErrNotFound) {
		return http.ErrNotFound
	}
	if err != nil {
		return err
	}
	r, err := s.Get(c, p)
	if err != nil {
		return err
	}
	defer r.Close()
	c.SetHeader("Content-Type", contentType(p, ""))
	c.SetHeader("Content-Length", strconv.FormatInt(st.Size, 10))
	c.SetHeader("Last-Modified", st.LastModified.UTC().Format(time.RFC1123))
	c.SetHeader("X-Content-Type-Options", "nosniff")
	if len(downloadName) > 0 && downloadName[0] != "" {
		c.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": downloadName[0]}))
	}
	return c.Stream(http.StatusOK, contentType(p, ""), r)
}

// TemporaryHandler serves /storage-temp/{disk}/{path...} for local disks'
// temporary URLs. Put it behind a middleware that checks the signature.
func TemporaryHandler(m *Manager) http.HandlerFunc {
	return func(c *http.Context) error {
		d, err := m.Disk(c.Param("disk"))
		if err != nil {
			return http.ErrNotFound
		}
		return d.Serve(c, c.Param("path"))
	}
}
