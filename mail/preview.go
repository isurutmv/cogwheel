package mail

import (
	"encoding/json"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/http"
)

var previewID = regexp.MustCompile(`^[0-9]+(-[a-z0-9-]*)?$`)

type previewItem struct {
	ID      string
	Message Message
	Sent    time.Time
}

func loadPreviews(dir string) []previewItem {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var items []previewItem
	for _, f := range files {
		id := strings.TrimSuffix(filepath.Base(f), ".json")
		if item, ok := loadPreview(dir, id); ok {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Sent.After(items[j].Sent) })
	return items
}

func loadPreview(dir, id string) (previewItem, bool) {
	if !previewID.MatchString(id) {
		return previewItem{}, false
	}
	data, err := os.ReadFile(filepath.Join(dir, id+".json")) //nolint:gosec // id is validated
	if err != nil {
		return previewItem{}, false
	}
	var msg Message
	if json.Unmarshal(data, &msg) != nil {
		return previewItem{}, false
	}
	ns, _ := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
	return previewItem{ID: id, Message: msg, Sent: time.Unix(0, ns)}, true
}

var previewPage = template.Must(template.New("preview").Funcs(template.FuncMap{
	"addrs": joinAddrs,
	"ago":   func(t time.Time) string { return time.Since(t).Round(time.Second).String() + " ago" },
}).Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>Mail preview</title>
<style>
body{font:14px/1.5 system-ui,sans-serif;margin:0;display:flex;height:100vh;color:#0f172a}
nav{width:340px;border-right:1px solid #e2e8f0;overflow:auto;background:#f8fafc}
nav h1{font-size:15px;margin:0;padding:14px 16px;border-bottom:1px solid #e2e8f0}
nav a{display:block;padding:10px 16px;border-bottom:1px solid #e2e8f0;color:inherit;text-decoration:none}
nav a.on,nav a:hover{background:#fff}
nav small{color:#64748b;display:block}
main{flex:1;display:flex;flex-direction:column}
header{padding:14px 20px;border-bottom:1px solid #e2e8f0}
header dl{display:grid;grid-template-columns:max-content 1fr;gap:2px 12px;margin:0}
dt{color:#64748b}
iframe{flex:1;border:0;width:100%}
pre{flex:1;margin:0;padding:20px;overflow:auto;white-space:pre-wrap}
.empty{margin:auto;color:#64748b}
</style></head><body>
<nav><h1>Mail preview ({{len .Items}})</h1>
{{range .Items}}<a href="{{$.Prefix}}/{{.ID}}" {{if eq .ID $.Current.ID}}class="on"{{end}}>
<strong>{{.Message.Subject}}</strong><small>{{addrs .Message.To}} · {{ago .Sent}}</small></a>{{end}}
</nav>
<main>
{{with .Current.ID}}
<header><dl>
<dt>From</dt><dd>{{$.Current.Message.From}}</dd>
<dt>To</dt><dd>{{addrs $.Current.Message.To}}</dd>
{{with $.Current.Message.Cc}}<dt>Cc</dt><dd>{{addrs .}}</dd>{{end}}
{{with $.Current.Message.Bcc}}<dt>Bcc</dt><dd>{{addrs .}}</dd>{{end}}
<dt>Subject</dt><dd>{{$.Current.Message.Subject}}</dd>
{{with $.Current.Message.Attachments}}<dt>Attachments</dt><dd>{{range .}}{{.Filename}} {{end}}</dd>{{end}}
<dt></dt><dd><a href="{{$.Prefix}}/{{.}}/eml">Download .eml</a>{{if $.Current.Message.HTML}} · <a href="?text=1">Text version</a> · <a href="{{$.Prefix}}/{{.}}/html" target="_blank">Open in a tab</a>{{end}}</dd>
</dl></header>
{{if and $.Current.Message.HTML (not $.Text)}}<iframe sandbox {{$.HTMLDoc}}></iframe>{{else}}<pre>{{$.Current.Message.Text}}</pre>{{end}}
{{else}}<p class="empty">{{if .Items}}Pick a message.{{else}}No mail yet. Messages sent with MAIL_MAILER=preview show up here.{{end}}</p>{{end}}
</main></body></html>`))

// PreviewRoutes serves the messages the preview transport wrote to dir, at
// prefix (new projects use /_cogwheel/mail when APP_ENV=local).
func PreviewRoutes(r *http.Router, prefix, dir string) {
	render := func(c *http.Context, current previewItem) error {
		var b strings.Builder
		err := previewPage.Execute(&b, map[string]any{
			"Prefix": prefix, "Items": loadPreviews(dir), "Current": current, "Text": c.Query("text") != "",
			// The message's own HTML, shown in a sandboxed frame (no scripts,
			// an opaque origin), as a mail client would.
			"HTMLDoc": template.HTMLAttr(`srcdoc="` + template.HTMLEscapeString(current.Message.HTML) + `"`), //nolint:gosec // escaped, and shown in a sandboxed iframe
		})
		if err != nil {
			return err
		}
		return c.HTML(http.StatusOK, b.String())
	}
	r.Get(prefix, func(c *http.Context) error {
		items := loadPreviews(dir)
		if len(items) > 0 {
			return render(c, items[0])
		}
		return render(c, previewItem{})
	})
	r.Get(prefix+"/{id}", func(c *http.Context) error {
		item, ok := loadPreview(dir, c.Param("id"))
		if !ok {
			return http.ErrNotFound
		}
		return render(c, item)
	})
	r.Get(prefix+"/{id}/html", func(c *http.Context) error {
		item, ok := loadPreview(dir, c.Param("id"))
		if !ok {
			return http.ErrNotFound
		}
		c.SetHeader("Content-Security-Policy", "default-src 'none'; img-src * data:; style-src 'unsafe-inline'")
		return c.HTML(http.StatusOK, item.Message.HTML)
	})
	r.Get(prefix+"/{id}/eml", func(c *http.Context) error {
		id := c.Param("id")
		if !previewID.MatchString(id) {
			return http.ErrNotFound
		}
		return c.Attachment(filepath.Join(dir, id+".eml"), id+".eml")
	})
}
