package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/internal/ormgen"
)

type devCommand struct{}

func (*devCommand) Signature() string {
	return `dev
		{--addr= : Address to serve on (default: APP_ADDR from .env, or :8000)}
		{--no-proxy : Run the app directly on the address, without live reload}
		{--interval=300ms : How often to check files for changes}`
}

func (*devCommand) Description() string {
	return "Run the application with hot reload and live browser refresh"
}

func (*devCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	interval, err := time.ParseDuration(c.Option("interval"))
	if err != nil || interval < 50*time.Millisecond {
		return fmt.Errorf("invalid --interval %q (use a duration such as 300ms)", c.Option("interval"))
	}
	dotenv := readDotEnv(p.path(".env"))
	addr := c.Option("addr")
	if addr == "" {
		addr = dotenv["APP_ADDR"]
	}
	if addr == "" {
		addr = ":8000"
	}
	s := &devServer{
		p:            p,
		c:            c,
		addr:         addr,
		proxy:        !c.Flag("no-proxy"),
		interval:     interval,
		assetsOnDisk: dotenv["APP_ENV"] == "local",
		clients:      map[chan struct{}]struct{}{},
	}
	return s.run(c.Context())
}

func readDotEnv(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return map[string]string{}
	}
	defer f.Close()
	vals, err := env.Parse(f)
	if err != nil {
		return map[string]string{}
	}
	return vals
}

// devServer rebuilds and restarts the app when files change.
type devServer struct {
	p            *project
	c            *console.Context
	addr         string // address users open
	appAddr      string // where the app process listens
	proxy        bool
	interval     time.Duration
	assetsOnDisk bool // APP_ENV=local: views and public files are read from disk
	vite         bool // the Vite dev server runs alongside and owns JS/CSS changes
	templWarned  bool

	busy atomic.Bool // a build or restart is in progress

	mu        sync.Mutex
	proc      *appProcess
	buildErr  string
	clients   map[chan struct{}]struct{}
	transport *http.Transport
}

type appProcess struct {
	cmd      *exec.Cmd
	done     chan struct{}
	stopping atomic.Bool
}

func (s *devServer) run(ctx context.Context) error {
	c := s.c
	bin, next := s.p.devBin("app"), s.p.devBin("app.next")

	if s.proxy {
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", s.addr)
		if err != nil {
			return fmt.Errorf("cannot listen on %s: %w (is another server running? pick another with --addr)", s.addr, err)
		}
		appLn, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
		if err != nil {
			ln.Close()
			return err
		}
		s.appAddr = appLn.Addr().String()
		appLn.Close()

		srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(ln) }()
		defer srv.Close()
	} else {
		s.appAddr = s.addr
	}

	c.Println("")
	c.Println("  %s %s", c.Bold("Cogwheel dev server"), c.Dim(foundation.Version))
	c.Println("")
	c.Println("  %s App:       %s", c.Green("➜"), c.Cyan(displayURL(s.addr)))
	if src, err := os.ReadFile(s.p.path("app", "providers", "infrastructure_service_provider.go")); err == nil && strings.Contains(string(src), "devtools.Install") {
		c.Println("  %s Dashboard: %s", c.Green("➜"), c.Cyan(strings.TrimRight(displayURL(s.addr), "/")+"/_cogwheel/dashboard"))
	}
	c.Println("  %s Watching:  %s", c.Green("➜"), c.Dim(s.p.root))
	if s.proxy {
		c.Println("  %s Reload:    %s", c.Green("➜"), c.Dim("browser refreshes on save"))
	}
	if cfg := s.p.viteConfig(); cfg != "" {
		if _, err := exec.LookPath("npm"); err == nil {
			sc, err := startSidecar(s.p.root, c.Magenta("vite"), os.Stdout, "npm", "run", "dev")
			if err != nil {
				c.Warn("Could not start Vite: %v", err)
			} else {
				s.vite = true
				defer sc.stop()
				c.Println("  %s Vite:      %s", c.Green("➜"), c.Dim("npm run dev ("+cfg+")"))
			}
		}
	}
	c.Println("  %s Stop:      %s", c.Green("➜"), c.Dim("Ctrl+C"))
	c.Println("")

	snap := snapshot(s.p.root)
	s.record(snap, s.rebuild(ctx, bin, next, ""))

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			c.Println("")
			c.Println("  %s", c.Dim("Stopping..."))
			s.stop()
			return nil
		case <-ticker.C:
		}
		cur := snapshot(s.p.root)
		if len(diffSnapshots(snap, cur)) == 0 {
			continue
		}
		time.Sleep(150 * time.Millisecond) // let editors finish writing related files
		cur = snapshot(s.p.root)
		changed := diffSnapshots(snap, cur)
		snap = cur
		if s.vite {
			changed = slices.DeleteFunc(changed, viteOwned)
		}

		switch classify(changed, s.assetsOnDisk) {
		case actionRestart:
			s.record(snap, s.rebuild(ctx, bin, next, describeChanges(changed)))
		case actionReload:
			c.Println("  %s %s %s", c.Cyan("↻"), describeChanges(changed), c.Dim("(browser reloaded)"))
			s.broadcast()
		}
	}
}

// record updates snap with files the ORM generator wrote (or removed), so its own
// writes don't trigger another rebuild. Other changes made meanwhile still do.
func (s *devServer) record(snap map[string]fileState, files []string) {
	for _, f := range files {
		rel, err := filepath.Rel(s.p.root, f)
		if err != nil {
			continue
		}
		key := filepath.ToSlash(rel)
		if info, err := os.Stat(f); err == nil {
			snap[key] = fileState{mod: info.ModTime(), size: info.Size()}
		} else {
			delete(snap, key)
		}
	}
}

// rebuild regenerates ORM code, compiles and restarts the app. It returns the
// files the generator wrote.
func (s *devServer) rebuild(ctx context.Context, bin, next, reason string) (generated []string) {
	c := s.c
	s.busy.Store(true)
	defer s.busy.Store(false)

	if reason != "" {
		c.Println("  %s %s, %s", c.Yellow("↻"), reason, c.Dim("rebuilding..."))
	}
	start := time.Now()
	var out []byte
	templFiles, err := s.p.generateTempl(ctx)
	generated = append(generated, templFiles...)
	if errors.Is(err, errNoTempl) {
		if !s.templWarned {
			c.Warn("%v", err)
			s.templWarned = true
		}
		err = nil
	}
	if err == nil {
		var res *ormgen.Result
		res, err = s.p.generateModels()
		if res != nil {
			generated = append(append(generated, res.Written...), res.Removed...)
		}
		if err != nil {
			err = fmt.Errorf("cogwheel generate: %w", err)
		}
	}
	if err != nil {
		out = []byte(err.Error())
	} else {
		out, err = s.p.goBuild(ctx, next)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		s.setBuildErr(msg)
		c.Println("  %s %s", c.Red("✗"), c.Bold("Build failed. The last working version keeps running in the terminal; the browser shows the error."))
		for _, line := range strings.Split(msg, "\n") {
			c.Println("    %s", c.Red(line))
		}
		s.broadcast()
		return
	}
	s.setBuildErr("")
	built := time.Since(start)

	s.stop()
	if err := os.Rename(next, bin); err != nil {
		c.Error("Could not replace the app binary: %v", err)
		return
	}
	if err := s.start(bin); err != nil {
		c.Error("Could not start the app: %v", err)
		return
	}
	if s.waitReady(ctx, 15*time.Second) {
		c.Println("  %s Built in %s, app ready", c.Green("✓"), built.Round(time.Millisecond))
	} else {
		c.Println("  %s Built in %s, but the app is not accepting connections yet", c.Yellow("!"), built.Round(time.Millisecond))
	}
	if s.transport != nil {
		s.transport.CloseIdleConnections()
	}
	s.broadcast()
	return generated
}

func (s *devServer) start(bin string) error {
	// The dev server manages the app's lifetime itself (graceful stop, then kill).
	// The app's own worker and scheduler run inside the dev server, so queued
	// jobs and scheduled tasks work without more terminals.
	cmd := exec.Command(bin, "serve", "--queue", "--schedule") //nolint:noctx // see stop()
	cmd.Dir = s.p.root
	cmd.Env = append(os.Environ(), "APP_ADDR="+s.appAddr)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	p := &appProcess{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		if !p.stopping.Load() {
			s.c.Println("  %s The app exited (%v). Waiting for changes...", s.c.Red("✗"), err)
		}
		close(p.done)
	}()
	s.mu.Lock()
	s.proc = p
	s.mu.Unlock()
	return nil
}

// stop shuts the app down gracefully (SIGINT), killing it after 5 seconds.
func (s *devServer) stop() {
	s.mu.Lock()
	p := s.proc
	s.proc = nil
	s.mu.Unlock()
	if p == nil {
		return
	}
	p.stopping.Store(true)
	select {
	case <-p.done:
		return
	default:
	}
	if runtime.GOOS == "windows" {
		_ = p.cmd.Process.Kill()
	} else {
		_ = p.cmd.Process.Signal(os.Interrupt)
	}
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// waitReady polls the app's address until it accepts connections.
func (s *devServer) waitReady(ctx context.Context, timeout time.Duration) bool {
	addr := dialAddr(s.appAddr)
	deadline := time.Now().Add(timeout)
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	dialer := net.Dialer{Timeout: 200 * time.Millisecond}
	for time.Now().Before(deadline) {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-p.done:
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return false
}

func (s *devServer) setBuildErr(msg string) {
	s.mu.Lock()
	s.buildErr = msg
	s.mu.Unlock()
}

func (s *devServer) currentBuildErr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buildErr
}

// ---- Live reload clients -----------------------------------------------------

func (s *devServer) subscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.clients[ch] = struct{}{}
	s.mu.Unlock()
	return ch
}

func (s *devServer) unsubscribe(ch chan struct{}) {
	s.mu.Lock()
	delete(s.clients, ch)
	s.mu.Unlock()
}

func (s *devServer) broadcast() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.clients {
		select {
		case ch <- struct{}{}:
		default: // a reload is already pending for this client
		}
	}
}

// ---- File watching -------------------------------------------------------------

type fileState struct {
	mod  time.Time
	size int64
}

var ignoredDirs = map[string]bool{
	"node_modules": true, "vendor": true, "storage": true, "bin": true,
	"tmp": true, "dist": true, "testdata": true,
}

func ignoredFile(name string) bool {
	return strings.HasSuffix(name, "~") || strings.HasSuffix(name, ".swp") || strings.HasSuffix(name, ".swx") ||
		strings.HasSuffix(name, ".sqlite") || strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm") ||
		strings.HasSuffix(name, "-journal") ||
		strings.HasSuffix(name, ".tmp") || strings.HasPrefix(name, ".#") || strings.HasPrefix(name, "#") ||
		name == "4913" || name == ".DS_Store" || strings.HasSuffix(name, "_test.go")
}

// snapshot records the modification time and size of every watched file.
func snapshot(root string) map[string]fileState {
	files := map[string]fileState{}
	// Unreadable entries are skipped rather than aborting the walk.
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip it
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (ignoredDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if ignoredFile(name) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // the file vanished; skip it
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil //nolint:nilerr // outside root; skip it
		}
		files[filepath.ToSlash(rel)] = fileState{mod: info.ModTime(), size: info.Size()}
		return nil
	})
	return files
}

// diffSnapshots lists files added, removed or modified between two snapshots.
func diffSnapshots(before, after map[string]fileState) []string {
	var changed []string
	for path, st := range after {
		if prev, ok := before[path]; !ok || prev != st {
			changed = append(changed, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			changed = append(changed, path)
		}
	}
	sort.Strings(changed)
	return changed
}

type action int

const (
	actionNone action = iota
	actionReload
	actionRestart
)

// classify decides what a set of changes requires. Go code, go.mod/go.sum and .env
// need a rebuild; views and public files only need a browser reload when they are
// read from disk (APP_ENV=local), and a rebuild otherwise because they are embedded.
func classify(changed []string, assetsOnDisk bool) action {
	result := actionNone
	for _, p := range changed {
		switch {
		case strings.HasSuffix(p, ".go"), strings.HasSuffix(p, ".templ"), p == "go.mod", p == "go.sum", p == ".env":
			return actionRestart
		case strings.HasPrefix(p, "public/"), strings.HasPrefix(p, "resources/"):
			if !assetsOnDisk {
				return actionRestart
			}
			result = actionReload
		}
	}
	return result
}

func describeChanges(changed []string) string {
	switch len(changed) {
	case 0:
		return "files changed"
	case 1:
		return changed[0] + " changed"
	case 2, 3:
		return strings.Join(changed, ", ") + " changed"
	default:
		return fmt.Sprintf("%s and %d more files changed", strings.Join(changed[:2], ", "), len(changed)-2)
	}
}

func displayURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func dialAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
