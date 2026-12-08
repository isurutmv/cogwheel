package storage

import (
	"strings"
	"testing"
)

// FuzzClean checks that no path, however crafted, escapes a disk: a cleaned
// path is relative and never climbs out with "..".
func FuzzClean(f *testing.F) {
	for _, s := range []string{"avatars/1.png", "../etc/passwd", "a/../../b", "/abs/path", "a/./b", "..", "a\\..\\b", "a/\x00b", "C:\\x", "//x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		c, err := Clean(p)
		if err != nil {
			return
		}
		if strings.HasPrefix(c, "/") || c == ".." || strings.HasPrefix(c, "../") || strings.Contains(c, "/../") || strings.HasSuffix(c, "/..") {
			t.Fatalf("Clean(%q) = %q escapes the disk", p, c)
		}
	})
}
