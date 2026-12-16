package handlers

import (
	"net/url"
	"strconv"
	"time"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
)

// The words the templates say are site strings, which editors translate in
// the admin (Strings in content/content.go). What is left here is how a
// date is written in each language.
//
// To add a language, add it to Locales in content/content.go, then its
// month names here, and its strings in the admin.

// months are the names of the months as a date writes them, by language;
// English, and a language missing here, uses Go's ("9 December 2026").
// Some languages write them differently in a date than in a heading, such
// as German's "9. Dezember" beside a genitive in others.
var months = map[string][12]string{}

// text returns a site string in the page's language (Strings in
// content/content.go): what an editor wrote in the admin, or else its
// English default. args fill its placeholders, a name and a value each.
// Templates use {{str "name"}} instead.
func text(r *web.Request, name string, args ...any) (string, error) {
	return pannier.From(r).Site().StringIn(r, name, Locale(r), args...)
}

// monthNames are the months as a heading names them, by language;
// English, and a language missing here, uses Go's ("December").
var monthNames = map[string][12]string{}

// monthName names a month in the page's language, for the archive.
func monthName(m time.Month, locale string) string {
	if names, ok := monthNames[locale]; ok {
		return names[m-1]
	}
	return m.String()
}

// urlQuery escapes a value for a query string.
func urlQuery(s string) string { return url.QueryEscape(s) }

func formatDate(t time.Time, locale string) string {
	t = t.UTC()
	if names, ok := months[locale]; ok {
		return strconv.Itoa(t.Day()) + " " + names[t.Month()-1] + " " + strconv.Itoa(t.Year())
	}
	return t.Format("2 January 2006")
}
