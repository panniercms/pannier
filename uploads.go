package pannier

import (
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/brand"
)

// uploadRoutes are Pannier's only routes that take files: the media
// uploads, behind sign-in or a token.
var uploadRoutes = map[string]bool{
	brand.Slug + ".admin.media.store": true,
	brand.Slug + ".api.media.upload":  true,
}

// takesNoFiles refuses files on every other route of Pannier's, before
// anything reads the body.
//
// Laravel Go reads a multipart body on any route it matches, whatever the
// method, before the handler runs (and the CSRF check reads it earlier
// still, for a request without Sec-Fetch-Site), and copies each file to the
// temporary directory as it goes. Its defaults allow 20 files and 16 MiB a
// request (Limits.Files, Limits.Uploads), and a route's Limits cannot lower
// Files to 0, which there means "inherit". So this sets the request's limits
// itself, first in the web and API groups and on Pannier's bare routes: no
// file, and no more multipart body than the route's body limit. A file is
// then a 413 before its first byte is written.
//
// The application's own routes keep Laravel Go's limits.
type takesNoFiles struct{}

func (takesNoFiles) Handle(r *web.Request, next web.Next) *web.Response {
	if name := r.Route().Name; strings.HasPrefix(name, brand.Slug+".") && !uploadRoutes[name] {
		limits := r.Limits()
		limits.Files = 0
		if limits.Body >= 0 && (limits.Uploads < 0 || limits.Uploads > limits.Body) {
			limits.Uploads = limits.Body
		}
		r.SetLimits(limits)
	}
	return next(r)
}

// bare registers routes outside the web and API groups behind takesNoFiles,
// which those groups put first.
func bare(routes func(*routing.Router, *config.Config)) func(*routing.Router, *config.Config) {
	return func(route *routing.Router, cfg *config.Config) {
		routes(route.Middleware(takesNoFiles{}), cfg)
	}
}
