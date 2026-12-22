package handlers

import (
	"net/url"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
)

// The words the templates say are site strings, which editors translate in
// the admin (Strings in content/content.go), and dates are written in the
// page's language by i18n.FormatDate (Layout.Date).
//
// To add a language, add it to Locales in content/content.go, and its
// strings in the admin.

// text returns a site string in the page's language (Strings in
// content/content.go): what an editor wrote in the admin, or else its
// English default. args fill its placeholders, a name and a value each.
// Templates use {{str "name"}} instead.
func text(r *web.Request, name string, args ...any) (string, error) {
	return pannier.From(r).Site().StringIn(r, name, pannier.LocaleOf(r), args...)
}

// urlQuery escapes a value for a query string.
func urlQuery(s string) string { return url.QueryEscape(s) }
