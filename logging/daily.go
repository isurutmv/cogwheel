package logging

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const dateLayout = "2006-01-02"

// dailyWriter writes to one file per day ("cogwheel-2026-12-04.log") and removes
// files older than the retention period when it rotates.
type dailyWriter struct {
	mu   sync.Mutex
	dir  string
	base string // file name without extension
	ext  string
	days int
	now  func() time.Time

	date string
	f    *os.File
}

func newDailyWriter(path string, days int) *dailyWriter {
	ext := filepath.Ext(path)
	return &dailyWriter{
		dir:  filepath.Dir(path),
		base: strings.TrimSuffix(filepath.Base(path), ext),
		ext:  ext,
		days: days,
		now:  time.Now,
	}
}

func (w *dailyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if date := w.now().Format(dateLayout); date != w.date || w.f == nil {
		if err := w.rotate(date); err != nil {
			return 0, err
		}
	}
	return w.f.Write(p)
}

func (w *dailyWriter) filename(date string) string {
	return filepath.Join(w.dir, w.base+"-"+date+w.ext)
}

func (w *dailyWriter) rotate(date string) error {
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
	if err := os.MkdirAll(w.dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(w.filename(date), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	w.f, w.date = f, date
	w.prune()
	return nil
}

func (w *dailyWriter) prune() {
	if w.days <= 0 {
		return
	}
	cutoff := w.now().AddDate(0, 0, -w.days).Format(dateLayout)
	matches, _ := filepath.Glob(filepath.Join(w.dir, w.base+"-*"+w.ext))
	for _, m := range matches {
		date := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), w.base+"-"), w.ext)
		if _, err := time.Parse(dateLayout, date); err != nil {
			continue // not one of ours
		}
		if date < cutoff {
			os.Remove(m)
		}
	}
}

func (w *dailyWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}
