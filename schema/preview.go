package schema

import (
	"fmt"
	"strings"
)

// checkPreview checks a block's Preview: empty, or an http(s) URL or a path.
// Any other scheme is refused; data: and javascript: URLs are a script risk.
func checkPreview(p string) error {
	if p == "" {
		return nil
	}
	t := strings.TrimSpace(p)
	if t == "" {
		return fmt.Errorf("preview is blank; leave it out or give an image URL or path")
	}
	if scheme := schemeOf(t); scheme != "" && scheme != "http" && scheme != "https" {
		return fmt.Errorf("preview must be an http(s) URL or a path your application serves, not a %s: URL", scheme)
	}
	return nil
}

// schemeOf returns the lower-case URL scheme of s, or "" for a path.
func schemeOf(s string) string {
	if i := strings.IndexAny(s, ":/?#"); i > 0 && s[i] == ':' {
		return strings.ToLower(s[:i])
	}
	return ""
}

// PreviewURL returns the block's Preview as the admin should load it: an
// absolute URL or a path from the site root. A relative path gets a leading
// slash, so it never resolves against the admin's path. It is empty without
// a Preview.
func (b *Block) PreviewURL() string {
	p := strings.TrimSpace(b.Preview)
	if p == "" || strings.HasPrefix(p, "/") || schemeOf(p) != "" {
		return p
	}
	return "/" + p
}
