package content

import (
	"context"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
)

// SitePages lists the pages that are not records, the home page and the
// lists, for the sitemap and llms.txt. Search is left out: it has nothing of
// its own. Add yours here, such as a page you wrote a handler for.
func SitePages(ctx context.Context) ([]seo.Page, error) {
	site := pannier.From(ctx).Site()
	locales := pannier.From(ctx).Registry().LocaleCodes()
	if len(locales) == 0 {
		locales = []string{""}
	}
	var out []seo.Page
	for _, locale := range locales {
		defaults, err := pannier.From(ctx).SiteSEO(ctx, locale)
		if err != nil {
			return nil, err
		}
		name := defaults.Name
		out = append(out, seo.Page{Path: "/", Title: name, Locale: locale, Locales: locales})
		for _, p := range []struct{ path, title, intro string }{
			{"/articles", "articles", ""},
			{"/tags", "topics", "topics_intro"},
			{"/authors", "authors", "authors_intro"},
			{"/archive", "archive", "archive_intro"},
		} {
			page := seo.Page{Path: p.path, Locale: locale, Locales: locales}
			if page.Title, err = site.StringIn(ctx, p.title, locale); err != nil {
				return nil, err
			}
			if p.intro != "" {
				if page.Description, err = site.StringIn(ctx, p.intro, locale, "site", name); err != nil {
					return nil, err
				}
			}
			out = append(out, page)
		}
	}
	return out, nil
}
