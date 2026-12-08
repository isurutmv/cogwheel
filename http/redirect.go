package http

// IsLocalPath reports whether p is a path on this site, safe to redirect to
// when it came from a request, the session or a Referer: it starts with one
// slash, and isn't "//host" or "/\host", which browsers treat as another site,
// and has no control characters.
func IsLocalPath(p string) bool {
	if p == "" || p[0] != '/' {
		return false
	}
	if len(p) > 1 && (p[1] == '/' || p[1] == '\\') {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return false
		}
	}
	return true
}
