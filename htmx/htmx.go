// Package htmx helps handlers answer htmx (https://htmx.org) requests: read
// what htmx sent, render just the part of the page it swaps, and steer it with
// response headers.
//
//	func (ctl *PostController) Index(c *http.Context) error {
//		posts, err := loadPosts(c)
//		if err != nil {
//			return err
//		}
//		// The whole page normally; only the list when htmx asks.
//		return htmx.View(c, "posts/index", "post-list", http.Map{"posts": posts})
//	}
package htmx

import (
	"encoding/json"
	"net/url"

	"github.com/isurutmv/cogwheel/http"
)

// ---- request -------------------------------------------------------------------------

// IsRequest reports whether htmx made the request (HX-Request).
func IsRequest(c *http.Context) bool { return c.Header("HX-Request") == "true" }

// IsBoosted reports whether the request comes from an hx-boost link or form;
// boosted requests want the whole page.
func IsBoosted(c *http.Context) bool { return c.Header("HX-Boosted") == "true" }

// IsPartial reports whether htmx wants part of a page: an htmx request that
// isn't boosted or a history restore.
func IsPartial(c *http.Context) bool {
	return IsRequest(c) && !IsBoosted(c) && !IsHistoryRestore(c)
}

// IsHistoryRestore reports whether htmx is restoring history after a cache miss
// (it needs the whole page).
func IsHistoryRestore(c *http.Context) bool { return c.Header("HX-History-Restore-Request") == "true" }

// Target returns the id of the element being swapped (HX-Target).
func Target(c *http.Context) string { return c.Header("HX-Target") }

// Trigger returns the id of the element that triggered the request (HX-Trigger).
func Trigger(c *http.Context) string { return c.Header("HX-Trigger") }

// TriggerName returns the name of the element that triggered the request.
func TriggerName(c *http.Context) string { return c.Header("HX-Trigger-Name") }

// CurrentURL returns the browser's URL when the request was made.
func CurrentURL(c *http.Context) string { return c.Header("HX-Current-URL") }

// Prompt returns the user's answer to hx-prompt.
func Prompt(c *http.Context) string {
	v := c.Header("HX-Prompt")
	if u, err := url.QueryUnescape(v); err == nil {
		return u
	}
	return v
}

// ---- rendering ----------------------------------------------------------------------------

// View renders the whole page, or only one of its blocks for partial htmx
// requests. Responses vary on HX-Request so caches keep both apart.
func View(c *http.Context, page, block string, data any) error {
	return ViewStatus(c, http.StatusOK, page, block, data)
}

// ViewStatus is View with a status.
func ViewStatus(c *http.Context, code int, page, block string, data any) error {
	c.Response().Header().Add("Vary", "HX-Request")
	if IsPartial(c) {
		return c.ViewBlock(code, page, block, data)
	}
	return c.ViewStatus(code, page, data)
}

// Pick returns partial for partial htmx requests and full otherwise, for templ
// components: c.Render(200, htmx.Pick(c, components.PostList(posts), pages.Posts(posts))).
func Pick[T any](c *http.Context, partial, full T) T {
	c.Response().Header().Add("Vary", "HX-Request")
	if IsPartial(c) {
		return partial
	}
	return full
}

// ---- response headers ------------------------------------------------------------------------

// Redirect makes htmx navigate to url with a full page load (HX-Redirect). For
// requests not made by htmx it is an ordinary redirect.
func Redirect(c *http.Context, url string) error {
	if !IsRequest(c) {
		return c.Redirect(url, http.StatusSeeOther)
	}
	c.SetHeader("HX-Redirect", url)
	return c.NoContent(http.StatusOK)
}

// Location makes htmx load url without a full page reload, like a boosted link
// (HX-Location).
func Location(c *http.Context, url string) error {
	if !IsRequest(c) {
		return c.Redirect(url, http.StatusSeeOther)
	}
	c.SetHeader("HX-Location", url)
	return c.NoContent(http.StatusOK)
}

// Refresh makes the browser reload the page (HX-Refresh).
func Refresh(c *http.Context) error {
	c.SetHeader("HX-Refresh", "true")
	return c.NoContent(http.StatusOK)
}

// PushURL adds url to the browser history (HX-Push-Url).
func PushURL(c *http.Context, url string) { c.SetHeader("HX-Push-Url", url) }

// ReplaceURL replaces the current history entry with url (HX-Replace-Url).
func ReplaceURL(c *http.Context, url string) { c.SetHeader("HX-Replace-Url", url) }

// Retarget swaps the response into another element (HX-Retarget, a CSS
// selector), for example an error message area.
func Retarget(c *http.Context, selector string) { c.SetHeader("HX-Retarget", selector) }

// Reswap changes how the response is swapped (HX-Reswap: "outerHTML",
// "beforeend", "none"...).
func Reswap(c *http.Context, style string) { c.SetHeader("HX-Reswap", style) }

// Reselect picks part of the response to swap (HX-Reselect, a CSS selector).
func Reselect(c *http.Context, selector string) { c.SetHeader("HX-Reselect", selector) }

// StopPolling answers with status 286, which stops hx-trigger="every 2s"
// polling.
func StopPolling(c *http.Context) error { return c.NoContent(286) }

func addTrigger(c *http.Context, header, event string, detail any) {
	events := map[string]any{}
	if cur := c.Response().Header().Get(header); cur != "" {
		_ = json.Unmarshal([]byte(cur), &events)
	}
	events[event] = detail
	b, _ := json.Marshal(events)
	c.SetHeader(header, string(b))
}

// TriggerEvent fires an event in the browser when the response arrives
// (HX-Trigger); detail is passed as event.detail (nil for none). Calls add up.
func TriggerEvent(c *http.Context, event string, detail any) {
	addTrigger(c, "HX-Trigger", event, detail)
}

// TriggerAfterSwap fires an event after the swap (HX-Trigger-After-Swap).
func TriggerAfterSwap(c *http.Context, event string, detail any) {
	addTrigger(c, "HX-Trigger-After-Swap", event, detail)
}

// TriggerAfterSettle fires an event after the settle step
// (HX-Trigger-After-Settle).
func TriggerAfterSettle(c *http.Context, event string, detail any) {
	addTrigger(c, "HX-Trigger-After-Settle", event, detail)
}
