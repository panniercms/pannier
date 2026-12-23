package pannier

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.laravel.com/web"

	internalsitestrings "github.com/panniercms/pannier/internal/sitestrings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Site strings (ADR 0040, phase 4): what reads and renders the collection
// sitestrings.Collection returns (package pannier/sitestrings). See
// docs/strings.md.

// isStrings reports whether c is a collection sitestrings.Collection
// returned.
func isStrings(c *schema.Collection) bool { return internalsitestrings.Provided(c) }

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
			return "", fmt.Errorf("pannier: Collections lists sitestrings.Collection() twice (%s and %s); a site has one set of strings", name, c.Name)
		}
		if len(c.Fields) == 0 {
			return "", errors.New("pannier: sitestrings.Collection() needs at least one sitestrings.String")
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
			return internalsitestrings.AfterSave(ctx, g.store, e)
		},
	})}
}

// --- Reading strings ----------------------------------------------------------

// String returns the site string name as this content's reader sees it, in
// ctx's language (LocaleOf: on a page, the locale of its address; in a job,
// the one it was dispatched in; set another with lang.WithLocale), or the
// default language when that is none of the site's:
// what an editor wrote in that language, else in the languages it falls
// back to, else the default from Go. args fill the string's placeholders,
// a name and a value each:
//
//	title, err := pannier.From(r).Site().String(r, "tag_title", "tag", name)
//
// In a request, the strings are read once per language and reader, however
// many a page shows. A name that is not a declared string is an error.
func (c *Content) String(ctx context.Context, name string, args ...any) (string, error) {
	return c.StringIn(ctx, name, c.g.localeOf(ctx), args...)
}

// StringIn is String in the language locale.
func (c *Content) StringIn(ctx context.Context, name, locale string, args ...any) (string, error) {
	values, err := c.strings(ctx, locale)
	if err != nil {
		return "", err
	}
	text, ok := values[name]
	if !ok {
		return "", fmt.Errorf("pannier: there is no site string %q; declare it with sitestrings.String in sitestrings.Collection", name)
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
		return nil, errors.New("pannier: site strings need sitestrings.Collection() in Config.Collections")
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
