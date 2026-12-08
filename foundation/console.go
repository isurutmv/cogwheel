package foundation

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/schedule"
)

// Version is the Cogwheel framework version.
const Version = "1.0.0"

// WithCommands registers console commands, available as `./app <name>`.
func (a *Application) WithCommands(cmds ...console.Command) *Application {
	a.commands = append(a.commands, cmds...)
	return a
}

// Execute runs a command line (without the program name) and returns the exit
// status. It is what a project's main function calls:
//
//	os.Exit(bootstrap.App().Execute(os.Args[1:]))
//
// The application boots before any command runs, so commands can use services from
// the container. Ctrl+C or SIGTERM cancels the command's context.
func (a *Application) Execute(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return a.Console().Run(ctx, args)
}

// Console returns a console application holding the built-in and registered
// commands.
func (a *Application) Console() *console.Application {
	con := console.NewApplication("Cogwheel Framework", Version)
	con.SetContainer(a.container)
	con.Before = func(cmd console.Command) error {
		if _, ok := cmd.(interface{ skipBoot() }); ok {
			return nil
		}
		return a.Boot()
	}
	con.Add(
		&serveCommand{app: a},
		&aboutCommand{app: a},
		&routeListCommand{app: a},
		&keyGenerateCommand{app: a},
		&downCommand{app: a},
		&upCommand{app: a},
	)
	for _, p := range a.providers {
		if cp, ok := p.(CommandProvider); ok {
			con.Add(cp.Commands(a)...)
		}
	}
	con.Add(a.commands...)
	if a.schedule != nil {
		s := schedule.New(
			schedule.WithCommandRunner(func(ctx context.Context, args []string) error {
				if code := con.Run(ctx, args); code != 0 {
					return fmt.Errorf("%s exited with status %d", strings.Join(args, " "), code)
				}
				return nil
			}),
		)
		s.PauseWhen(a.IsDownForMaintenance)
		a.schedule(s)
		a.sched = s
		con.Add(schedule.Commands(s)...)
	}
	return con
}

// ---- serve --------------------------------------------------------------------

type serveCommand struct{ app *Application }

func (*serveCommand) Signature() string {
	return `serve
		{--addr= : The address to listen on (default: APP_ADDR or :8000)}
		{--queue : Also run a queue worker in this process (for development)}
		{--schedule : Also run the scheduler in this process (for development)}`
}
func (*serveCommand) Description() string { return "Serve the application over HTTP" }
func (*serveCommand) skipBoot()           {}

func (s *serveCommand) Handle(c *console.Context) error {
	if addr := c.Option("addr"); addr != "" {
		s.app.config.Server.Addr = addr
	}
	if c.Flag("queue") || c.Flag("schedule") {
		if err := s.app.Boot(); err != nil {
			return err
		}
	}
	if c.Flag("queue") {
		if q := queue.Default(); q.DefaultConnection() != "sync" {
			go func() {
				if err := q.Work(c.Context(), queue.WorkerOptions{Concurrency: 2}); err != nil {
					s.app.logger.Error("queue worker stopped", "error", err)
				}
			}()
		}
	}
	if c.Flag("schedule") && s.app.sched != nil {
		go func() { _ = s.app.sched.Work(c.Context()) }()
	}
	err := s.app.Serve(c.Context())
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// ---- about --------------------------------------------------------------------

type aboutCommand struct{ app *Application }

func (*aboutCommand) Signature() string {
	return "about {--json : Output the information as JSON}"
}
func (*aboutCommand) Description() string { return "Display basic information about your application" }

func (cmd *aboutCommand) Handle(c *console.Context) error {
	a := cmd.app
	cfg := a.config
	enabled := func(on bool) string {
		if on {
			return c.Yellow("ENABLED")
		}
		return c.Green("OFF")
	}
	sections := []struct {
		title string
		rows  [][2]string
	}{
		{"Environment", [][2]string{
			{"Application Name", cfg.Name},
			{"Cogwheel Version", Version},
			{"Go Version", runtime.Version()},
			{"Platform", runtime.GOOS + "/" + runtime.GOARCH},
			{"Environment", cfg.Env},
			{"Debug Mode", enabled(cfg.Debug)},
			{"URL", cfg.URL},
			{"Address", cfg.Server.Addr},
			{"Application Key", map[bool]string{true: c.Green("SET"), false: c.Red("MISSING")}[cfg.Key != ""]},
		}},
		{"Application", [][2]string{
			{"Routes", strconv.Itoa(len(a.router.Routes()))},
			{"Service Providers", strconv.Itoa(len(a.providers))},
			{"Commands", strconv.Itoa(len(a.commands))},
			{"Log Channel", cfg.Log.Default},
		}},
	}

	if c.Flag("json") {
		out := map[string]map[string]string{}
		for _, s := range sections {
			m := map[string]string{}
			for _, r := range s.rows {
				m[r[0]] = stripANSI(r[1])
			}
			out[strings.ToLower(s.title)] = m
		}
		enc := json.NewEncoder(c.Writer())
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	width := min(console.TerminalWidth(), 100)
	for i, s := range sections {
		if i > 0 {
			c.Println("")
		}
		c.Dotted(c.Green(c.Bold(s.title)), "", width)
		for _, r := range s.rows {
			c.Dotted(r[0], r[1], width)
		}
	}
	return nil
}

// ---- route:list ---------------------------------------------------------------

type routeListCommand struct{ app *Application }

func (*routeListCommand) Signature() string {
	return `route:list
		{--method= : Only show routes for this HTTP method}
		{--name= : Only show routes whose name contains this text}
		{--path= : Only show routes whose path contains this text}
		{--json : Output the routes as JSON}`
}
func (*routeListCommand) Description() string { return "List all registered routes" }

func (cmd *routeListCommand) Handle(c *console.Context) error {
	method := strings.ToUpper(c.Option("method"))
	var routes []http.RouteInfo
	for _, rt := range cmd.app.router.Routes() {
		if method != "" && !slices.Contains(rt.Methods, method) {
			continue
		}
		if n := c.Option("name"); n != "" && !strings.Contains(rt.Name, n) {
			continue
		}
		if p := c.Option("path"); p != "" && !strings.Contains(rt.Pattern, p) {
			continue
		}
		routes = append(routes, rt)
	}
	slices.SortStableFunc(routes, func(x, y http.RouteInfo) int { return strings.Compare(x.Pattern, y.Pattern) })

	if c.Flag("json") {
		if routes == nil {
			routes = []http.RouteInfo{}
		}
		enc := json.NewEncoder(c.Writer())
		enc.SetIndent("", "  ")
		return enc.Encode(routes)
	}
	if len(routes) == 0 {
		c.Error("Your application doesn't have any routes matching the given criteria.")
		return nil
	}

	width := console.TerminalWidth()
	c.Println("")
	for _, rt := range routes {
		methods := displayMethods(rt.Methods)
		left := c.Bold(colorMethods(c, methods)) + strings.Repeat(" ", max(1, 11-len(methods))) + colorPath(c, rt.Pattern)
		right := c.Dim(rt.Handler)
		if rt.Name != "" {
			right = rt.Name + c.Dim(" › ") + right
		}
		c.Dotted(left, right, width)
	}
	c.Println("")
	c.Println("%s", padLeft(c.Dim(fmt.Sprintf("Showing [%d] routes", len(routes))), width-2))
	return nil
}

func displayMethods(ms []string) string {
	if slices.Contains(ms, http.MethodGet) && slices.Contains(ms, http.MethodHead) {
		rest := slices.DeleteFunc(slices.Clone(ms), func(m string) bool { return m == http.MethodGet || m == http.MethodHead })
		return strings.Join(append([]string{"GET|HEAD"}, rest...), "|")
	}
	return strings.Join(ms, "|")
}

func colorMethods(c *console.Context, methods string) string {
	parts := strings.Split(methods, "|")
	for i, m := range parts {
		switch m {
		case "GET", "HEAD":
			parts[i] = c.Blue(m)
		case "POST", "PUT", "PATCH":
			parts[i] = c.Yellow(m)
		case "DELETE":
			parts[i] = c.Red(m)
		default:
			parts[i] = c.Dim(m)
		}
	}
	return strings.Join(parts, c.Dim("|"))
}

func colorPath(c *console.Context, pattern string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(pattern, '{')
		if i < 0 {
			b.WriteString(pattern)
			return b.String()
		}
		j := strings.IndexByte(pattern[i:], '}')
		if j < 0 {
			b.WriteString(pattern)
			return b.String()
		}
		b.WriteString(pattern[:i])
		b.WriteString(c.Yellow(pattern[i : i+j+1]))
		pattern = pattern[i+j+1:]
	}
}

func padLeft(s string, width int) string {
	n := width - len(stripANSI(s))
	if n <= 0 {
		return s
	}
	return strings.Repeat(" ", n) + s
}

func stripANSI(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		switch {
		case r == '\x1b':
			esc = true
		case esc:
			if r == 'm' {
				esc = false
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- key:generate -------------------------------------------------------------

type keyGenerateCommand struct{ app *Application }

func (*keyGenerateCommand) Signature() string {
	return `key:generate
		{--show : Display the key instead of writing it to .env}
		{--force : Replace an existing key without asking}`
}
func (*keyGenerateCommand) Description() string { return "Set the application key" }
func (*keyGenerateCommand) skipBoot()           {}

// GenerateKey returns a new random application key in the "base64:..." format.
func GenerateKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms
	return "base64:" + base64.StdEncoding.EncodeToString(b)
}

func (cmd *keyGenerateCommand) Handle(c *console.Context) error {
	key := GenerateKey()
	if c.Flag("show") {
		c.Println("%s", c.Yellow(key))
		return nil
	}

	path := cmd.app.BasePath(".env")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no .env file at %s; copy .env.example to .env first", path)
	}
	if err != nil {
		return err
	}

	lines := strings.Split(string(data), "\n")
	found := false
	for i, line := range lines {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.TrimSpace(strings.TrimPrefix(k, "export ")) != "APP_KEY" {
			continue
		}
		found = true
		if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" && !c.Flag("force") {
			c.Warn("An application key already exists. Replacing it invalidates encrypted data, sessions and signed URLs.")
			if !c.Confirm("Replace the existing key?", false) {
				c.Info("Key unchanged.")
				return nil
			}
		}
		lines[i] = "APP_KEY=" + key
		break
	}
	if !found {
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = append(lines[:n-1], "APP_KEY="+key, "")
		} else {
			lines = append(lines, "APP_KEY="+key)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil { //nolint:gosec // the app's own .env
		return err
	}
	_ = os.Setenv("APP_KEY", key)
	cmd.app.config.Key = key
	c.Success("Application key set successfully.")
	return nil
}
