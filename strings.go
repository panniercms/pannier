package pannier

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/sitestrings"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// Site strings (ADR 0040, phase 4): the short texts a site's templates
// show, such as "Read more" or the footer's line, kept in a localized
// single collection Pannier provides, so editors translate and change them
// with the content. Each string and its default are declared in Go; a
// string nobody has written reads as its default, in every language, and
// _fallback says "default" for it. See docs/strings.md.

// StringsCollection is the name of the collection Strings returns.
const StringsCollection = "strings"

// SiteString is one string of the site, made with String.
type SiteString struct{ f *schema.Field }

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
func String(name, value string, options ...schema.Option) SiteString {
	f := schema.Text(name, options...)
	if f.Required || f.Unique {
		panic(fmt.Sprintf("pannier: the string %q cannot be required or unique; an empty string reads as its default", name))
	}
	f.Localized = true
	f.ReadDefault = value
	return SiteString{f: f}
}

// Strings returns the site's strings as a collection (ADR 0040): add it to
// Config.Collections.
//
//	pannier.Strings(
//		pannier.String("read_more", "Read more"),
//		pannier.String("cookie_notice", "We use one cookie to remember your language.", pannier.Long),
//	)
//
// It is a single named "strings" with a localized text field per string.
// The admin edits it like any single, with each default as its input's
// placeholder. Templates read a string with {{str "read_more"}}, Go code
// with Content.String, and front ends elsewhere with
// GET /api/v1/strings?locale=el. Removing a string from Go removes its
// field, a destructive step of pannier:migrate.
func Strings(list ...SiteString) *schema.Collection {
	fields := make([]*schema.Field, len(list))
	for i, s := range list {
		if s.f == nil {
			panic("pannier: Strings was given a SiteString not made with pannier.String")
		}
		fields[i] = s.f
	}
	c := &schema.Collection{
		Name:  StringsCollection,
		Icon:  "languages",
		Label: "Site strings",
		// One record, so one name; SiteStrings in generated types.
		Singular: "Site strings",
		Single:   true,
		Fields:   fields,
	}
	providedStrings.Store(c, true)
	return c
}

// providedStrings remembers the collections Strings returned, so an
// application may rename one and Pannier still knows it.
var providedStrings sync.Map

// isStrings reports whether c is a collection Strings returned.
func isStrings(c *schema.Collection) bool {
	if c == nil {
		return false
	}
	_, ok := providedStrings.Load(c)
	return ok
}

// prepareStrings readies the strings collection among collections before
// the registry checks them: without locales, a string is one text, not
// one per locale, so its fields lose Localized. It returns the
// collection's name, or "" without one.
func prepareStrings(collections []*schema.Collection, locales []schema.Locale) (string, error) {
	name := ""
	for _, c := range collections {
		if !isStrings(c) {
			continue
		}
		if name != "" {
			return "", fmt.Errorf("pannier: Collections lists pannier.Strings() twice (%s and %s); a site has one set of strings", name, c.Name)
		}
		if len(c.Fields) == 0 {
			return "", errors.New("pannier: pannier.Strings() needs at least one pannier.String")
		}
		name = c.Name
		for _, f := range c.Fields {
			f.Localized = len(locales) > 0
		}
	}
	return name, nil
}

// stringHooks returns the built-in hook of the strings collection, as a
// store option: every save of the strings keeps, per language and string,
// the source its translation stands on (ADR 0046), so the string screen
// can say "Source changed" when the default language's text, or the
// default in Go, moves on.
func (g *Pannier) stringHooks() []store.Option {
	if g.stringsName == "" {
		return nil
	}
	return []store.Option{store.WithHooks(g.stringsName, store.Hooks{
		Name: "pannier: string sources", Ops: []version.Op{version.Created, version.Updated},
		BeforeCommit: func(ctx context.Context, e store.Event) error {
			return sitestrings.AfterSave(ctx, g.store, e)
		},
	})}
}

// --- Reading strings ----------------------------------------------------------

// String returns the site string name as this content's reader sees it, in
// the language of the request ctx is (the locale whose address, host and
// path, it is on), or the default language when ctx is not a request:
// what an editor wrote in that language, else in the languages it falls
// back to, else the default from Go. args fill the string's placeholders,
// a name and a value each:
//
//	title, err := pannier.From(r).Site().String(r, "tag_title", "tag", name)
//
// In a request, the strings are read once per language and reader, however
// many a page shows. A name that is not a declared string is an error.
func (c *Content) String(ctx context.Context, name string, args ...any) (string, error) {
	return c.StringIn(ctx, name, c.g.contextLocale(ctx), args...)
}

// StringIn is String in the language locale.
func (c *Content) StringIn(ctx context.Context, name, locale string, args ...any) (string, error) {
	values, err := c.strings(ctx, locale)
	if err != nil {
		return "", err
	}
	text, ok := values[name]
	if !ok {
		return "", fmt.Errorf("pannier: there is no site string %q; declare it with pannier.String in pannier.Strings", name)
	}
	return fill(name, text, args)
}

// strings returns every string in locale, as this content's reader sees
// them, read once per request when ctx carries the cache Pannier's
// middleware keeps.
func (c *Content) strings(ctx context.Context, locale string) (map[string]string, error) {
	if c.err != nil {
		return nil, c.err
	}
	if c.g.stringsName == "" {
		return nil, errors.New("pannier: site strings need pannier.Strings() in Config.Collections")
	}
	cache, _ := ctx.Value(stringsKey{}).(*stringsCache)
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%t", c.p.Kind, c.p.ID, c.p.Name, locale, c.site)
	if cache != nil {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if values, ok := cache.reads[key]; ok {
			return values, nil
		}
	}
	q := c.Single(c.g.stringsName)
	if locale != "" {
		q = q.Locale(locale)
	}
	record, err := q.Get(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	sc := c.g.Registry().Collection(c.g.stringsName)
	values := make(map[string]string, len(sc.Fields))
	for _, f := range sc.Fields {
		text, _ := record[f.Name].(string)
		if text == "" {
			// No record yet: nobody has saved the strings.
			text, _ = f.ReadDefault.(string)
		}
		values[f.Name] = text
	}
	if cache != nil {
		cache.reads[key] = values
	}
	return values, nil
}

// fill replaces the placeholders of text, {name}, with args: a name and a
// value each. A placeholder without a value stays as written, so a
// translator's typo shows on the page rather than failing it.
func fill(key, text string, args []any) (string, error) {
	if len(args) == 0 {
		return text, nil
	}
	if len(args)%2 != 0 {
		return "", fmt.Errorf("pannier: the string %q was given %d arguments; give a name and a value for each placeholder", key, len(args))
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i < len(args); i += 2 {
		name, ok := args[i].(string)
		if !ok {
			return "", fmt.Errorf("pannier: the string %q was given %v as a placeholder's name; names are strings", key, args[i])
		}
		pairs = append(pairs, "{"+name+"}", fmt.Sprint(args[i+1]))
	}
	return strings.NewReplacer(pairs...).Replace(text), nil
}

// stringsKey is the context key under which a request keeps the strings
// it has read.
type stringsKey struct{}

// stringsCache holds the strings a request has read, by reader and
// language.
type stringsCache struct {
	mu    sync.Mutex
	reads map[string]map[string]string
}

// keepStrings is web middleware that gives each request a cache of the
// strings it reads, so a page that shows twenty reads them once.
type keepStrings struct{}

func (keepStrings) Handle(r *web.Request, next web.Next) *web.Response {
	cache := &stringsCache{reads: map[string]map[string]string{}}
	return next(r.WithContext(context.WithValue(r.Context(), stringsKey{}, cache)))
}

// strFunc is the str view function: {{str "read_more"}} is the string in
// the page's language as the site's visitors see it, with placeholders
// filled from name and value pairs: {{str "by_author" "author" .Name}}.
func (g *Pannier) strFunc(ctx context.Context) func(name string, args ...any) (string, error) {
	return func(name string, args ...any) (string, error) {
		return g.Site().String(ctx, name, args...)
	}
}
