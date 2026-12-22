package handlers

import (
	"errors"
	"slices"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/studio/content"
)

// sectionPaths are what a page's blocks need read with them: their
// pictures, the services, testimonials and people they pick, and the
// people's portraits.
var sectionPaths = []string{
	"sections.image", "sections.images.image",
	"sections.services", "sections.testimonials", "sections.members", "sections.members.portrait",
}

// PagePage is the data of the home page and of every page built from
// blocks (resources/views/page.html and partials/blocks.html).
type PagePage struct {
	Layout
	// Page is the home or page record, with its blocks.
	Page store.Record
	// Lists are what blocks that pick nothing show: every service, the
	// first testimonials, everyone in the team.
	Lists Lists
	// Untranslated says the page has no text in the page's language, so
	// it shows the default language's.
	Untranslated bool
}

// Lists are the records a block shows when an editor picks none.
type Lists struct {
	Services, Testimonials, Team []store.Record
}

// Home shows the home page, a single record built from blocks. Someone
// signed in to the admin may add ?preview to see the working copy.
func Home(r *web.Request) *web.Response {
	c, preview := pannier.From(r).Reader(r)
	home, err := c.Single("home").Locale(pannier.LocaleOf(r)).Expand(sectionPaths...).Draft(preview).Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return failed(r, err)
	}
	s, _ := home[pannier.SEOKey].(*seo.Meta)
	if s == nil {
		if s, err = pannier.From(r).Site().SEOPage(r, seo.Page{Path: "/", Locale: pannier.LocaleOf(r), Locales: pannier.From(r).Registry().LocaleCodes()}); err != nil {
			return web.Fail(err)
		}
	}
	data, err := pageData(r, home, s, preview)
	if err != nil {
		return web.Fail(err)
	}
	return web.View(themed(r, "home", data.Theme), data)
}

// Page shows a page built from blocks, such as About, at its path in the
// tree of pages: /about, /about/team. It is the site's fallback route, so
// every other address that is not a page gets the 404 page.
func Page(r *web.Request) *web.Response {
	c, preview := pannier.From(r).Reader(r)
	path := r.URL.Path
	if locale := pannier.LocaleOf(r); locale != pannier.From(r).Registry().DefaultLocale() {
		path = strings.TrimPrefix(path, "/"+locale)
	}
	path = strings.Trim(path, "/")
	if path == "" {
		return NotFound(r)
	}
	page, err := c.Collection("pages").Locale(pannier.LocaleOf(r)).Expand(sectionPaths...).Draft(preview).AtPath(r, path)
	if err != nil {
		return failed(r, err)
	}
	s, _ := page[pannier.SEOKey].(*seo.Meta)
	data, err := pageData(r, page, s, preview)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("page", data)
}

// pageData reads what a page's blocks show beside the page itself.
func pageData(r *web.Request, page store.Record, s *seo.Meta, preview bool) (PagePage, error) {
	data := PagePage{Page: page}
	var err error
	if data.Layout, err = newLayout(r, s, preview); err != nil {
		return data, err
	}
	data.Untranslated = untranslated(r, s)
	used := map[string]bool{}
	for _, b := range records(page["sections"]) {
		t, _ := b["_type"].(string)
		used[t] = true
	}
	if used[content.ServiceList.Name] {
		if data.Lists.Services, err = allServices(r); err != nil {
			return data, err
		}
	}
	if used[content.Quotes.Name] {
		page, err := pannier.From(r).Site().Collection("testimonials").Locale(pannier.LocaleOf(r)).Sort("position").Limit(3).List(r)
		if err != nil {
			return data, err
		}
		data.Lists.Testimonials = page.Items
	}
	if used[content.People.Name] {
		page, err := pannier.From(r).Site().Collection("team").Locale(pannier.LocaleOf(r)).Expand("portrait").Sort("position").Limit(50).List(r)
		if err != nil {
			return data, err
		}
		data.Lists.Team = page.Items
	}
	return data, nil
}

// allServices returns every published service in the page's language, in
// their order.
func allServices(r *web.Request) ([]store.Record, error) {
	page, err := pannier.From(r).Site().Collection("services").Locale(pannier.LocaleOf(r)).
		Fields("id", "title", "slug", "_url", "summary", "icon", "featured", "position").
		Sort("position").Limit(50).List(r)
	return page.Items, err
}

// untranslated reports whether a page whose metadata is s is not written in
// the page's language: its hreflang links name each language it is written
// in, when there is more than one.
func untranslated(r *web.Request, s *seo.Meta) bool {
	locale := pannier.LocaleOf(r)
	if s == nil || locale == pannier.From(r).Registry().DefaultLocale() {
		return false
	}
	return !slices.ContainsFunc(s.Alternates, func(a seo.Alternate) bool { return a.HrefLang == locale })
}

// ServicePage is the data of a service's page.
type ServicePage struct {
	Layout
	// Service is a content.Service, the type pannier:generate --go wrote
	// into content/types_gen.go, so the view reads {{.Service.Title}}.
	Service content.Service
	// Others are the other services, in their order.
	Others []store.Record
	// Testimonials are about this service.
	Testimonials []store.Record
	// Contact is where the call to action leads: the header button's
	// address in Site settings.
	Contact string
	// Untranslated says the service has no text in the page's language.
	Untranslated bool
	// ServiceLD and CrumbsLD describe the service to search engines
	// (JSON-LD): a Service by the business, and the breadcrumbs.
	ServiceLD seo.Thing
	CrumbsLD  seo.BreadcrumbList
	// Crumbs are the links above the title.
	Crumbs []seo.Crumb
}

// Service shows one service, found by its slug in the page's language.
// Someone signed in to the admin may add ?preview to see the working copy.
func Service(r *web.Request) *web.Response {
	c, preview := pannier.From(r).Reader(r)
	locale := pannier.LocaleOf(r)
	svc, err := pannier.Of[content.Service](c).Locale(locale).
		Where("slug", pannier.Eq, r.PathValue("slug")).Expand("image").Draft(preview).First(r)
	if err != nil {
		return failed(r, err)
	}
	data := ServicePage{Service: svc}
	if data.Layout, err = newLayout(r, svc.SEO, preview); err != nil {
		return web.Fail(err)
	}
	data.Untranslated = untranslated(r, svc.SEO)
	site := pannier.From(r).Site()
	others, err := site.Collection("services").Locale(locale).Where("id", pannier.Ne, svc.ID).
		Fields("id", "title", "_url", "summary", "icon").Sort("position").Limit(4).List(r)
	if err != nil {
		return web.Fail(err)
	}
	data.Others = others.Items
	quotes, err := site.Collection("testimonials").Locale(locale).Where("service", pannier.Eq, svc.ID).Sort("position").Limit(3).List(r)
	if err != nil {
		return web.Fail(err)
	}
	data.Testimonials = quotes.Items
	if link, ok := data.Settings["header_link"].(map[string]any); ok {
		data.Contact, _ = link["_url"].(string)
	}
	home, err := text(r, "home")
	if err != nil {
		return web.Fail(err)
	}
	services, err := text(r, "services")
	if err != nil {
		return web.Fail(err)
	}
	root := absolute(r, data.Path("/"))
	data.Crumbs = []seo.Crumb{
		{Name: home, URL: data.Path("/")},
		{Name: services, URL: data.Path("/services")},
		{Name: svc.Title},
	}
	name, _ := data.Settings["site_name"].(string)
	url := ""
	if svc.SEO != nil {
		url = svc.SEO.Canonical
	}
	thing := seo.Thing{"@type": "Service", "name": svc.Title, "description": svc.Summary, "url": url,
		"provider": seo.Organization{Name: name, URL: root}}
	if area, _ := data.Settings["area"].(string); area != "" {
		thing["areaServed"] = area
	}
	data.ServiceLD = thing
	data.CrumbsLD = seo.BreadcrumbList{Items: []seo.Crumb{
		{Name: home, URL: root},
		{Name: services, URL: absolute(r, data.Path("/services"))},
		{Name: svc.Title, URL: url},
	}}
	return web.View("service", data)
}

// absolute returns a path of this site as a full URL, from APP_URL.
func absolute(r *web.Request, path string) string {
	return r.Root() + path
}
