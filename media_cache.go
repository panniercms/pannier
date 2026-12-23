package pannier

import (
	"net/http"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"
)

// mediaCache lets browsers and proxies keep the media library's files for a
// day, where Laravel Go's disk sends only Last-Modified. A file's address is
// its ID, and another file never takes it, so a kept copy is never wrong; a day,
// rather than the year its resized copies get, is how long a deleted file may
// still be shown.
type mediaCache struct{ prefix string }

func (c mediaCache) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil || !strings.HasPrefix(r.URL.Path, c.prefix) || res.Status >= http.StatusBadRequest || res.Header.Get("Cache-Control") != "" {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("Cache-Control", "public, max-age=86400")
	return res
}

// mediaPath is where this application serves the media library's files, such
// as "/storage/media/", or empty when their disk is not a public one on this
// server.
func mediaPath(cfg *config.Config, disk string) string {
	local, ok := cfg.Filesystems.Disks[disk].(config.LocalDisk)
	if !ok || !local.Public || local.Mount == "" {
		return ""
	}
	return "/" + strings.Trim(local.Mount, "/") + "/media/"
}
