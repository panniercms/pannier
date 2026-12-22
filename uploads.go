package pannier

import (
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/brand"
)

// uploadRoutes are Pannier's routes that take files whoever sends them:
// the media uploads, behind sign-in or a token. The forms' submit routes
// take a form's files (submitRoutes).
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
// The forms' submit routes are the exception (ADR 0034, phase 4): with
// forms set, they take the files of a form that has a file field, within
// that form's limits, and none for any other form (submitLimits).
//
// The application's own routes keep Laravel Go's limits.
type takesNoFiles struct {
	forms *Pannier
}

func (t takesNoFiles) Handle(r *web.Request, next web.Next) *web.Response {
	name := r.Route().Name
	switch {
	case submitRoutes[name] && t.forms != nil && t.forms.hasForms:
		r = t.forms.submitLimits(r)
	case strings.HasPrefix(name, brand.Slug+".") && !uploadRoutes[name]:
		r.SetLimits(noFiles(r.Limits()))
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
