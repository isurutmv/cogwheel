package http

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed templates/debug.html
var debugTemplateSrc string

//go:embed templates/error.html
var errorTemplateSrc string

var (
	debugTemplate = sync.OnceValue(func() *template.Template {
		return template.Must(template.New("debug").Parse(debugTemplateSrc))
	})
	errorTemplate = sync.OnceValue(func() *template.Template {
		return template.Must(template.New("error").Parse(errorTemplateSrc))
	})
	mainModule = sync.OnceValue(func() string {
		if bi, ok := debug.ReadBuildInfo(); ok {
			return bi.Main.Path
		}
		return ""
	})
	workDir = sync.OnceValue(func() string {
		wd, _ := os.Getwd()
		return wd
	})
)

// Headers never shown on the debug page, even in development.
var redactedHeaders = []string{
	"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie",
	"X-Api-Key", "X-Auth-Token", "X-Csrf-Token", "X-Xsrf-Token",
}

type debugPageData struct {
	Status     int
	StatusText string
	Message    string
	Type       string
	Chain      []string
	Frames     []frameView
	Method     string
	URL        string
	Route      string
	RouteName  string
	RemoteAddr string
	RequestID  string
	Headers    []headerView
	GoVersion  string
	Platform   string
	Time       string
}

type frameView struct {
	Function  string
	File      string
	ShortFile string
	Line      int
	App       bool
	Open      bool
	Source    []sourceLine
}

type sourceLine struct {
	Number    int
	Text      string
	Highlight bool
}

type headerView struct{ Name, Value string }

// errorPageCache holds rendered pages for default messages (one per status code,
// so it stays small). 404s from crawlers are common and should be cheap.
var errorPageCache sync.Map // int -> []byte

func renderErrorPage(c *Context, code int, message string) {
	if renderCustomErrorPage(c, code, message) {
		return
	}
	cacheable := message == StatusText(code)
	if cacheable {
		if page, ok := errorPageCache.Load(code); ok {
			_ = c.write(code, ctHTML, page.([]byte))
			return
		}
	}
	var buf bytes.Buffer
	if err := errorTemplate().Execute(&buf, struct {
		Status  int
		Message string
	}{code, message}); err != nil {
		_ = c.String(code, message)
		return
	}
	if cacheable {
		errorPageCache.Store(code, bytes.Clone(buf.Bytes()))
	}
	_ = c.write(code, ctHTML, buf.Bytes())
}

func renderDebugPage(c *Context, code int, err error) {
	data := debugPageData{
		Status:     code,
		StatusText: StatusText(code),
		Message:    err.Error(),
		Type:       fmt.Sprintf("%T", rootCause(err)),
		Method:     c.req.Method,
		URL:        c.req.URL.String(),
		RemoteAddr: c.req.RemoteAddr,
		GoVersion:  runtime.Version(),
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
		Time:       time.Now().Format(time.RFC3339),
	}
	var pe *PanicError
	if errors.As(err, &pe) {
		data.Type = fmt.Sprintf("panic (%T)", pe.Value)
		data.Message = fmt.Sprint(pe.Value)
	}
	if c.route != nil {
		data.Route = c.route.pattern
		data.RouteName = c.route.name
	}
	if id, ok := c.Get(KeyRequestID); ok {
		data.RequestID = fmt.Sprint(id)
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		data.Chain = append(data.Chain, fmt.Sprintf("%T: %v", e, e))
	}
	if st, ok := asStackTracer(err); ok {
		data.Frames = buildFrames(st.StackTrace())
	}
	for name, values := range c.req.Header {
		v := strings.Join(values, ", ")
		if slices.Contains(redactedHeaders, name) {
			v = "[redacted]"
		}
		data.Headers = append(data.Headers, headerView{Name: name, Value: v})
	}
	slices.SortFunc(data.Headers, func(a, b headerView) int { return strings.Compare(a.Name, b.Name) })

	var buf bytes.Buffer
	if terr := debugTemplate().Execute(&buf, data); terr != nil {
		_ = c.String(code, err.Error())
		return
	}
	_ = c.HTML(code, buf.String())
}

func buildFrames(frames []runtime.Frame) []frameView {
	const maxSourceFrames = 25
	cache := map[string][]string{}
	out := make([]frameView, 0, len(frames))
	opened := false
	for i, f := range frames {
		fv := frameView{
			Function:  f.Function,
			File:      f.File,
			ShortFile: shortFile(f.File),
			Line:      f.Line,
			App:       isAppFrame(f.Function),
		}
		if i < maxSourceFrames {
			fv.Source = sourceAround(f.File, f.Line, cache)
		}
		if fv.App && !opened {
			fv.Open, opened = true, true
		}
		out = append(out, fv)
	}
	if !opened && len(out) > 0 {
		out[0].Open = true
	}
	return out
}

func isAppFrame(fn string) bool {
	if strings.HasPrefix(fn, "main.") {
		return true
	}
	mod := mainModule()
	return mod != "" && mod != "command-line-arguments" &&
		(strings.HasPrefix(fn, mod+"/") || strings.HasPrefix(fn, mod+"."))
}

func shortFile(file string) string {
	if wd := workDir(); wd != "" {
		if rel, err := filepath.Rel(wd, file); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	if i := strings.Index(file, "/pkg/mod/"); i >= 0 {
		return file[i+len("/pkg/mod/"):]
	}
	if i := strings.Index(file, "/src/"); i >= 0 {
		return file[i+len("/src/"):]
	}
	return file
}

func sourceAround(file string, line int, cache map[string][]string) []sourceLine {
	lines, ok := cache[file]
	if !ok {
		data, err := os.ReadFile(file)
		if err == nil {
			lines = strings.Split(string(data), "\n")
		}
		cache[file] = lines
	}
	if line <= 0 || line > len(lines) {
		return nil
	}
	start, end := max(1, line-6), min(len(lines), line+6)
	out := make([]sourceLine, 0, end-start+1)
	for n := start; n <= end; n++ {
		out = append(out, sourceLine{Number: n, Text: strings.ReplaceAll(lines[n-1], "\t", "    "), Highlight: n == line})
	}
	return out
}
