// Package sitestrings is the site's strings (ADR 0040, phase 4): the short
// texts a site's templates show, such as "Read more" or the footer's line,
// kept in a localized single collection Pannier provides, so editors
// translate and change them with the content. Each string and its default
// are declared in Go; a string nobody has written reads as its default, in
// every language, and _fallback says "default" for it. See docs/strings.md.
//
// Add the collection to the site's configuration:
//
//	sitestrings.Collection(
//		sitestrings.String("read_more", "Read more"),
//		sitestrings.String("cookie_notice", "We use one cookie to remember your language.", sitestrings.Long),
//	)
//
// Templates read a string with {{str "read_more"}}; Go code with pannier's
// Content.String.
package sitestrings

import (
	"fmt"

	internalsitestrings "github.com/panniercms/pannier/internal/sitestrings"
	"github.com/panniercms/pannier/schema"
)

// Name is the name of the collection Collection returns, unless the
// application renames it.
const Name = "strings"

// Entry is one string of the site, made with String.
type Entry struct{ f *schema.Field }

// Long makes a string several lines long: a long text field, without the
// 255 characters' limit of a short one.
var Long schema.Option = func(f *schema.Field) { f.Kind = schema.KindLongText }

// String declares a site string: its name, which templates ask for
// ({{str "read_more"}}), and its default, the English the site shows
// until an editor writes it. Options are those of a field: Long for
// several lines, schema.Label and schema.Help for what editors see, and
// schema.Section to put strings in cards. The label is the name in
// sentence case unless given ("Read more"), and a translation file
// (ADR 0036) gives it in the admin's other languages, under
// "strings.<name>".
//
// A default may hold placeholders in braces, {name}, which a template
// fills in: {{str "by_author" "author" .Name}}.
func String(name, value string, options ...schema.Option) Entry {
	f := schema.Text(name, options...)
	if f.Required || f.Unique {
		panic(fmt.Sprintf("sitestrings: the string %q cannot be required or unique; an empty string reads as its default", name))
	}
	f.Localized = true
	f.ReadDefault = value
	return Entry{f: f}
}

// Collection returns the site's strings as a collection (ADR 0040): add it
// to Config.Collections.
//
//	sitestrings.Collection(
//		sitestrings.String("read_more", "Read more"),
//		sitestrings.String("cookie_notice", "We use one cookie to remember your language.", sitestrings.Long),
//	)
//
// It is a single named "strings" with a localized text field per string.
// The admin edits it like any single, with each default as its input's
// placeholder. Templates read a string with {{str "read_more"}}, Go code
// with Content.String, and front ends elsewhere with
// GET /api/v1/strings?locale=el. Removing a string from Go removes its
// field, a destructive step of pannier:migrate.
func Collection(list ...Entry) *schema.Collection {
	fields := make([]*schema.Field, len(list))
	for i, s := range list {
		if s.f == nil {
			panic("sitestrings: Collection was given an Entry not made with sitestrings.String")
		}
		fields[i] = s.f
	}
	c := &schema.Collection{
		Name:  Name,
		Icon:  "languages",
		Label: "Site strings",
		// One record, so one name; SiteStrings in generated types.
		Singular: "Site strings",
		Single:   true,
		Fields:   fields,
	}
	internalsitestrings.Provide(c)
	return c
}
