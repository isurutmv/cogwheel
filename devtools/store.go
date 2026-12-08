package devtools

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Entry is something the dashboard recorded: a request, a query, a job, a
// message, a log record or a cache operation.
type Entry struct {
	ID       int64          `json:"id"`
	Type     string         `json:"type"`
	Batch    string         `json:"batch,omitempty"` // the request or job it happened in
	Time     time.Time      `json:"time"`
	Duration time.Duration  `json:"duration,omitempty"`
	Summary  string         `json:"summary"`
	Status   string         `json:"status,omitempty"`
	Warn     bool           `json:"warn,omitempty"` // shown highlighted: errors, slow queries, N+1
	Data     map[string]any `json:"data,omitempty"`
}

// Entry types.
const (
	TypeRequest = "request"
	TypeQuery   = "query"
	TypeJob     = "job"
	TypeMail    = "mail"
	TypeLog     = "log"
	TypeCache   = "cache"
)

var types = []string{TypeRequest, TypeQuery, TypeJob, TypeMail, TypeLog, TypeCache}

// store keeps the newest entries of each type, in memory and, with a file,
// across restarts (cogwheel dev restarts the app on every change).
type store struct {
	mu       sync.Mutex
	next     int64
	byType   map[string][]Entry
	capacity int
	file     string
	appended int
}

func newStore(dir string, capacity int) *store {
	s := &store{byType: map[string][]Entry{}, capacity: capacity}
	if dir != "" {
		s.file = filepath.Join(dir, "entries.jsonl")
		s.load()
	}
	return s
}

func (s *store) limit(typ string) int {
	if typ == TypeQuery || typ == TypeLog || typ == TypeCache {
		return s.capacity * 4
	}
	return s.capacity
}

func (s *store) add(e Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	e.ID = s.next
	s.put(e)
	s.persist(e)
}

func (s *store) put(e Entry) {
	s.byType[e.Type] = append(s.byType[e.Type], e)
	if list, n := s.byType[e.Type], s.limit(e.Type); len(list) > n {
		s.byType[e.Type] = append([]Entry(nil), list[len(list)-n:]...)
	}
}

// list returns a type's entries, newest first.
func (s *store) list(typ string) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.byType[typ]
	out := make([]Entry, len(src))
	for i, e := range src {
		out[len(src)-1-i] = e
	}
	return out
}

func (s *store) find(id int64) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, list := range s.byType {
		for _, e := range list {
			if e.ID == id {
				return e, true
			}
		}
	}
	return Entry{}, false
}

// batch returns the entries of a batch, oldest first.
func (s *store) batch(batch string) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Entry
	for _, list := range s.byType {
		for _, e := range list {
			if e.Batch == batch {
				out = append(out, e)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *store) counts() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for t, list := range s.byType {
		out[t] = len(list)
	}
	return out
}

func (s *store) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byType = map[string][]Entry{}
	if s.file != "" {
		_ = os.Remove(s.file)
	}
	s.appended = 0
}

// ---- the file ------------------------------------------------------------------------------

func (s *store) load() {
	f, err := os.Open(s.file)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		s.put(e)
		s.next = max(s.next, e.ID)
		s.appended++
	}
}

func (s *store) persist(e Entry) {
	if s.file == "" {
		return
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	// Rewrite the file with only what is kept once it has grown well past that.
	if s.appended > 4*6*s.capacity {
		s.rewrite()
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil { //nolint:gosec // a dev-only directory under storage/
		return
	}
	f, err := os.OpenFile(s.file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
	s.appended++
}

func (s *store) rewrite() {
	var all []Entry
	for _, list := range s.byType {
		all = append(all, list...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	tmp := s.file + ".tmp"
	f, err := os.Create(tmp) //nolint:gosec // a dev-only file under storage/
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, e := range all {
		if raw, err := json.Marshal(e); err == nil {
			_, _ = w.Write(append(raw, '\n'))
		}
	}
	_ = w.Flush()
	_ = f.Close()
	if os.Rename(tmp, s.file) == nil {
		s.appended = len(all)
	}
}
