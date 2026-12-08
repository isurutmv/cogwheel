package devtools

import (
	"encoding/json"
	"html/template"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/http"
)

// tab is a page of the dashboard.
type tab struct {
	Type, Title, Path string
}

func (r *Recorder) tabs() []tab {
	p := r.cfg.Prefix
	return []tab{
		{TypeRequest, "Requests", p},
		{TypeQuery, "Queries", p + "/queries"},
		{TypeJob, "Jobs", p + "/jobs"},
		{TypeMail, "Mail", p + "/mail"},
		{TypeLog, "Logs", p + "/logs"},
		{TypeCache, "Cache", p + "/cache"},
	}
}

// Routes serves the dashboard under the configured prefix.
func (r *Recorder) Routes(router *http.Router) {
	for _, t := range r.tabs() {
		r.listRoute(router, t)
	}
	router.Get(r.cfg.Prefix+"/entries/{id}", r.show).Undocumented()
	router.Post(r.cfg.Prefix+"/clear", func(c *http.Context) error {
		r.store.clear()
		return c.Redirect(r.cfg.Prefix, http.StatusSeeOther)
	}).Undocumented()
	router.Get(r.cfg.Prefix+"/entries.json", func(c *http.Context) error {
		return c.JSON(http.StatusOK, r.store.list(c.Query("type")))
	}).Undocumented()
}

func (r *Recorder) listRoute(router *http.Router, t tab) {
	router.Get(t.Path, func(c *http.Context) error {
		entries := r.store.list(t.Type)
		if q := strings.ToLower(c.Query("q")); q != "" {
			kept := entries[:0]
			for _, e := range entries {
				if strings.Contains(strings.ToLower(e.Summary), q) || strings.Contains(strings.ToLower(e.Status), q) {
					kept = append(kept, e)
				}
			}
			entries = kept
		}
		if c.Query("warn") == "1" {
			kept := entries[:0]
			for _, e := range entries {
				if e.Warn {
					kept = append(kept, e)
				}
			}
			entries = kept
		}
		data := r.page(c, t.Type, t.Title)
		data["Entries"] = entries
		data["Query"] = c.Query("q")
		data["WarnOnly"] = c.Query("warn") == "1"
		return r.render(c, "list", data)
	}).Undocumented()
}

func (r *Recorder) page(c *http.Context, current, title string) map[string]any {
	return map[string]any{"Prefix": r.cfg.Prefix, "Tabs": r.tabs(), "Current": current, "Title": title,
		"Counts": r.store.counts(), "Fragment": c.Query("fragment") == "1"}
}

func (r *Recorder) show(c *http.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return http.ErrNotFound
	}
	e, ok := r.store.find(id)
	if !ok {
		return http.NewError(http.StatusNotFound, "That entry is no longer kept.")
	}
	data := r.page(c, e.Type, e.Summary)
	data["Entry"] = e
	keys := make([]string, 0, len(e.Data))
	for k := range e.Data {
		if k != "headers" && k != "n_plus_one" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	data["Keys"] = keys
	if e.Batch != "" && (e.Type == TypeRequest || e.Type == TypeJob) {
		related := map[string][]Entry{}
		for _, x := range r.store.batch(e.Batch) {
			if x.ID != e.ID {
				related[x.Type] = append(related[x.Type], x)
			}
		}
		data["Related"] = related
	}
	return r.render(c, "show", data)
}

func (r *Recorder) render(c *http.Context, name string, data map[string]any) error {
	var b strings.Builder
	if err := pages.ExecuteTemplate(&b, name, data); err != nil {
		return err
	}
	return c.HTML(http.StatusOK, b.String())
}

var funcs = template.FuncMap{
	"ago": func(t time.Time) string {
		d := time.Since(t)
		switch {
		case d < time.Minute:
			return strconv.Itoa(int(d.Seconds())) + "s ago"
		case d < time.Hour:
			return strconv.Itoa(int(d.Minutes())) + "m ago"
		case d < 24*time.Hour:
			return strconv.Itoa(int(d.Hours())) + "h ago"
		}
		return t.Format("Jan 2 15:04")
	},
	"ms": func(d time.Duration) string {
		if d == 0 {
			return ""
		}
		if d < time.Millisecond {
			return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64) + " ms"
		}
		return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64) + " ms"
	},
	"json": func(v any) string {
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b)
	},
	"str": func(v any) string {
		if s, ok := v.(string); ok {
			return s
		}
		b, _ := json.Marshal(v)
		return string(b)
	},
	"statusClass": func(s string) string {
		switch {
		case strings.HasPrefix(s, "5"), s == "failed", s == "error", s == "slow":
			return "bad"
		case strings.HasPrefix(s, "4"), s == "warn", s == "miss":
			return "meh"
		case strings.HasPrefix(s, "2"), s == "done", s == "sent", s == "hit":
			return "good"
		}
		return ""
	},
	"title": func(t string) string {
		switch t {
		case TypeRequest:
			return "Requests"
		case TypeQuery:
			return "Queries"
		case TypeJob:
			return "Jobs"
		case TypeMail:
			return "Mail"
		case TypeLog:
			return "Logs"
		case TypeCache:
			return "Cache"
		}
		return t
	},
	"types": func() []string { return types },
}

var pages = template.Must(template.New("devtools").Funcs(funcs).Parse(`
{{define "head"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · Cogwheel dashboard</title>
<style>
:root{--bg:#f8fafc;--card:#fff;--text:#0f172a;--muted:#64748b;--border:#e2e8f0;--accent:#ff5a36;--good:#15803d;--meh:#b45309;--bad:#dc2626;--code:#f1f5f9}
@media (prefers-color-scheme:dark){:root{--bg:#0d0f13;--card:#151820;--text:#e2e8f0;--muted:#94a3b8;--border:#262b36;--code:#1c2029;--good:#4ade80;--meh:#fbbf24;--bad:#f87171}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--text);font:14px/1.5 ui-sans-serif,system-ui,-apple-system,"Segoe UI",sans-serif}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
header{display:flex;align-items:center;gap:24px;padding:12px 24px;border-bottom:1px solid var(--border);background:var(--card);position:sticky;top:0}
header strong{font-size:15px}header nav{display:flex;gap:4px;flex-wrap:wrap}
header nav a{padding:6px 10px;border-radius:6px;color:var(--muted)}header nav a.on{background:var(--code);color:var(--text)}
header nav a span{font-size:11px;color:var(--muted);margin-left:4px}header .right{margin-left:auto;display:flex;gap:16px;align-items:center;color:var(--muted)}
main{padding:20px 24px;max-width:1280px;margin:0 auto}
.bar{display:flex;gap:12px;align-items:center;margin-bottom:12px}.bar input[type=search]{flex:1;max-width:360px;padding:7px 10px;border:1px solid var(--border);border-radius:6px;background:var(--card);color:var(--text)}
.bar label{color:var(--muted);display:flex;gap:6px;align-items:center}
table{width:100%;border-collapse:collapse;background:var(--card);border:1px solid var(--border);border-radius:8px;overflow:hidden}
th,td{text-align:left;padding:8px 12px;border-bottom:1px solid var(--border);vertical-align:top}th{font-weight:600;color:var(--muted);font-size:12px;text-transform:uppercase;letter-spacing:.03em}
tr:last-child td{border-bottom:0}tr.warn td:first-child{box-shadow:inset 3px 0 var(--bad)}
td.sum{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:13px;word-break:break-all}td.num,td.when{white-space:nowrap;color:var(--muted)}
.tag{display:inline-block;padding:1px 7px;border-radius:999px;font-size:12px;background:var(--code)}.good{color:var(--good)}.meh{color:var(--meh)}.bad{color:var(--bad)}
.empty{padding:48px;text-align:center;color:var(--muted);background:var(--card);border:1px dashed var(--border);border-radius:8px}
pre{background:var(--code);padding:12px;border-radius:6px;overflow:auto;font-size:12.5px}
dl{display:grid;grid-template-columns:160px 1fr;gap:6px 16px;background:var(--card);border:1px solid var(--border);border-radius:8px;padding:16px;margin:0 0 20px}
dt{color:var(--muted)}dd{margin:0;word-break:break-all;font-family:ui-monospace,Menlo,monospace;font-size:13px}
h1{font-size:18px;margin:0 0 4px;word-break:break-all;font-family:ui-monospace,Menlo,monospace}h2{font-size:15px;margin:24px 0 8px}.lead{color:var(--muted);margin:0 0 16px}
.alert{border:1px solid var(--bad);color:var(--bad);border-radius:8px;padding:12px 16px;margin-bottom:16px;background:var(--card)}
button.link{background:none;border:0;color:var(--muted);cursor:pointer;font:inherit;padding:0}button.link:hover{color:var(--text)}
</style>
</head>
<body>
<header>
  <strong>Cogwheel</strong>
  <nav>{{range .Tabs}}<a href="{{.Path}}" class="{{if eq .Type $.Current}}on{{end}}">{{.Title}}<span>{{index $.Counts .Type}}</span></a>{{end}}</nav>
  <div class="right">
    <a href="/_cogwheel/mail">Mail preview</a><a href="/_cogwheel/docs">API docs</a>
    <form method="POST" action="{{.Prefix}}/clear"><button class="link" title="Forget everything recorded">Clear</button></form>
  </div>
</header>
<main>{{end}}

{{define "foot"}}</main></body></html>{{end}}

{{define "rows"}}{{if .Entries}}
<table id="entries">
  <thead><tr><th>{{if eq .Current "request"}}Request{{else if eq .Current "query"}}SQL{{else if eq .Current "job"}}Job{{else if eq .Current "mail"}}Subject{{else if eq .Current "log"}}Message{{else}}Key{{end}}</th>
  <th>Status</th>{{if eq .Current "request"}}<th>Queries</th>{{end}}<th>Duration</th><th>When</th></tr></thead>
  <tbody>
  {{range .Entries}}<tr class="{{if .Warn}}warn{{end}}">
    <td class="sum"><a href="{{$.Prefix}}/entries/{{.ID}}">{{.Summary}}</a>{{if .Data.n_plus_one}} <span class="tag bad">N+1</span>{{end}}{{if .Data.error}} <span class="tag bad">error</span>{{end}}</td>
    <td><span class="tag {{statusClass .Status}}">{{.Status}}</span></td>
    {{if eq $.Current "request"}}<td class="num">{{.Data.queries}}</td>{{end}}
    <td class="num">{{ms .Duration}}</td>
    <td class="when" title="{{.Time.Format "2006-01-02 15:04:05.000"}}">{{ago .Time}}</td>
  </tr>{{end}}
  </tbody>
</table>
{{else}}<div class="empty" id="entries">Nothing recorded yet. Use the app and this page fills in.</div>{{end}}{{end}}

{{define "list"}}{{if .Fragment}}{{template "rows" .}}{{else}}{{template "head" .}}
<form class="bar" method="GET">
  <input type="search" name="q" value="{{.Query}}" placeholder="Filter...">
  <label><input type="checkbox" name="warn" value="1" {{if .WarnOnly}}checked{{end}} onchange="this.form.submit()"> Problems only</label>
  <label><input type="checkbox" id="live" checked> Live</label>
</form>
<div id="list">{{template "rows" .}}</div>
<script>
setInterval(function () {
  if (!document.getElementById("live").checked || document.hidden) return;
  var u = new URL(location.href); u.searchParams.set("fragment", "1");
  fetch(u).then(function (r) { return r.text(); }).then(function (html) { document.getElementById("list").innerHTML = html; });
}, 2000);
</script>
{{template "foot" .}}{{end}}{{end}}

{{define "show"}}{{template "head" .}}
{{with .Entry}}
<h1>{{.Summary}}</h1>
<p class="lead"><span class="tag {{statusClass .Status}}">{{.Status}}</span> · {{.Time.Format "2006-01-02 15:04:05.000"}}{{if .Duration}} · {{ms .Duration}}{{end}}</p>
{{if .Data.error}}<div class="alert">{{.Data.error}}</div>{{end}}
{{if .Data.n_plus_one}}<div class="alert"><strong>Likely N+1 queries.</strong> These ran again and again in this request; load the relation with With() instead:
  {{range .Data.n_plus_one}}<pre>{{str .count}}× {{str .sql}}</pre>{{end}}</div>{{end}}
{{end}}
<dl>{{range .Keys}}<dt>{{.}}</dt><dd>{{str (index $.Entry.Data .)}}</dd>{{end}}</dl>
{{if .Entry.Data.headers}}<h2>Headers</h2><pre>{{json .Entry.Data.headers}}</pre>{{end}}
{{if .Related}}{{range types}}{{$list := index $.Related .}}{{if $list}}
<h2>{{title .}} <span class="tag">{{len $list}}</span></h2>
<table><tbody>{{range $list}}<tr class="{{if .Warn}}warn{{end}}"><td class="sum"><a href="{{$.Prefix}}/entries/{{.ID}}">{{.Summary}}</a></td><td><span class="tag {{statusClass .Status}}">{{.Status}}</span></td><td class="num">{{ms .Duration}}</td></tr>{{end}}</tbody></table>
{{end}}{{end}}{{end}}
{{template "foot" .}}{{end}}
`))
