package pannier

import (
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// The site strings' names before they moved to package pannier/sitestrings
// (ADR 0054, step 2). They go in the next release. go fix -inline ./...
// rewrites a site's uses of them, but Long, a variable, which it leaves
// alone: write sitestrings.Long instead. See docs/upgrading.md.

// StringsCollection is the name of the collection Strings returns.
//
// Deprecated: use sitestrings.Name.
//
//go:fix inline
const StringsCollection = sitestrings.Name

// SiteString is one string of the site, made with String.
//
// Deprecated: use sitestrings.Entry.
//
//go:fix inline
type SiteString = sitestrings.Entry

// Long makes a string several lines long.
//
// Deprecated: use sitestrings.Long. go fix does not rewrite a variable.
var Long = sitestrings.Long

// String declares a site string.
//
// Deprecated: use sitestrings.String.
//
//go:fix inline
func String(name, value string, options ...schema.Option) sitestrings.Entry {
	return sitestrings.String(name, value, options...)
}

// Strings returns the site's strings as a collection.
//
// Deprecated: use sitestrings.Collection.
//
//go:fix inline
func Strings(list ...sitestrings.Entry) *schema.Collection {
	return sitestrings.Collection(list...)
}
