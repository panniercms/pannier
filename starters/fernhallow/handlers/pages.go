package handlers

import (
	"errors"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
)

// sectionPaths are what a page's sections need read with them: their
// pictures.
var sectionPaths = []string{"sections.image", "sections.second_image", "sections.moments.image", "sections.items.image"}

// SectionsPage is the data of a page made of sections: the home page, the
// rooms page and every other (resources/views/partials/sections.html).
type SectionsPage struct {
	BookPage
	// Page is the record, and Rooms every room when a section lists them.
	Page  store.Record
	Rooms []store.Record
}

// sectionsPage reads what a page's sections show beside the page itself.
func sectionsPage(r *web.Request, page store.Record, s *seo.Meta, preview bool) (SectionsPage, error) {
	data := SectionsPage{Page: page}
	var err error
	if data.Layout, err = newLayout(r, s, preview); err != nil {
		return data, err
	}
	for _, b := range records(page["sections"]) {
		if b["_type"] == content.RoomList.Name && data.Rooms == nil {
			if data.Rooms, err = allRooms(r); err != nil {
				return data, err
			}
		}
	}
	return data, nil
}

// Home shows the home page. Someone signed in to the admin may add ?preview
// to see the working copy.
func Home(r *web.Request) *web.Response {
	return single(r, content.Home.Name, "/", "home", func(data *SectionsPage) error {
		layout := data.Layout
		var err error
		if data.BookPage, err = newBookPage(r, 1, "", Ask{}); err != nil {
			return err
		}
		data.Layout = layout
		data.Section = "home"
		return nil
	})
}

// Rooms shows the rooms page.
func Rooms(r *web.Request) *web.Response {
	return single(r, content.RoomsHome.Name, "/rooms", "page", func(data *SectionsPage) error {
		data.Section = "rooms"
		return nil
	})
}

// paths are what a collection's page needs read with it: its own picture,
// when it has one, and its sections'.
func paths(name string) []string {
	if name == content.RoomsHome.Name {
		return sectionPaths
	}
	return append([]string{"image"}, sectionPaths...)
}

// single shows a page there is one of, with the view of that name.
func single(r *web.Request, name, path, view string, more func(*SectionsPage) error) *web.Response {
	c, preview := pannier.From(r).Reader(r)
	page, err := c.Single(name).Locale(pannier.LocaleOf(r)).Expand(paths(name)...).Draft(preview).Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return failed(r, err)
	}
	s, _ := page[pannier.SEOKey].(*seo.Meta)
	if s == nil {
		if s, err = seoPage(r, "", path, false); err != nil {
			return web.Fail(err)
		}
	}
	data, err := sectionsPage(r, page, s, preview)
	if err != nil {
		return web.Fail(err)
	}
	if err := more(&data); err != nil {
		return web.Fail(err)
	}
	return web.View(view, data)
}

// allRooms returns every published room, in their order and the page's
// language, with its first photograph.
func allRooms(r *web.Request) ([]store.Record, error) {
	page, err := pannier.From(r).Site().Collection("rooms").Locale(pannier.LocaleOf(r)).
		Fields("id", "name", "slug", "_url", "summary", "photo", "sleeps", "beds", "nightly_rate", "features", "colour", "position").
		Expand("photo").Sort("position").Limit(50).List(r)
	return page.Items, err
}

// RoomPage is the data of a room's page.
type RoomPage struct {
	Layout
	Room   store.Record
	Others []store.Record
	// Crumbs are the links above the title, and CrumbsLD the same for
	// search engines.
	Crumbs   []seo.Crumb
	CrumbsLD seo.BreadcrumbList
}

// Room shows one room, found by its slug. Someone signed in to the admin
// may add ?preview to see the working copy.
func Room(r *web.Request) *web.Response {
	c, preview := pannier.From(r).Reader(r)
	room, err := c.Collection("rooms").Locale(pannier.LocaleOf(r)).Where("slug", pannier.Eq, r.PathValue("slug")).Expand("photo", "gallery.image").Draft(preview).First(r)
	if err != nil {
		return failed(r, err)
	}
	s, _ := room[pannier.SEOKey].(*seo.Meta)
	data := RoomPage{Room: room}
	if data.Layout, err = newLayout(r, s, preview); err != nil {
		return web.Fail(err)
	}
	data.Section = "rooms"
	others, err := pannier.From(r).Site().Collection("rooms").Locale(pannier.LocaleOf(r)).Where("id", pannier.Ne, room["id"]).
		Fields("id", "name", "_url", "summary", "photo", "sleeps", "nightly_rate", "colour").Expand("photo").Sort("position").Limit(3).List(r)
	if err != nil {
		return web.Fail(err)
	}
	data.Others = others.Items
	home, err := text(r, "home")
	if err != nil {
		return web.Fail(err)
	}
	rooms, err := text(r, "rooms_crumb")
	if err != nil {
		return web.Fail(err)
	}
	name, _ := room["name"].(string)
	url := ""
	if s != nil {
		url = s.Canonical
	}
	data.Crumbs = []seo.Crumb{{Name: home, URL: sitePath(r, "/")}, {Name: rooms, URL: sitePath(r, "/rooms")}, {Name: name}}
	data.CrumbsLD = seo.BreadcrumbList{Items: []seo.Crumb{
		{Name: home, URL: r.Root() + sitePath(r, "/")}, {Name: rooms, URL: r.Root() + sitePath(r, "/rooms")}, {Name: name, URL: url},
	}}
	return web.View("room", data)
}

// Page shows a page at its slug in the page's language: /breakfast, or
// /de/fruehstueck. It is the site's fallback route, so every other address
// that is not a page gets the 404 page.
func Page(r *web.Request) *web.Response {
	slug := strings.Trim(strings.TrimPrefix(r.URL.Path, prefixOf(r, pannier.LocaleOf(r))), "/")
	if slug == "" || strings.Contains(slug, "/") {
		return NotFound(r)
	}
	c, preview := pannier.From(r).Reader(r)
	page, err := c.Collection("pages").Locale(pannier.LocaleOf(r)).Where("slug", pannier.Eq, slug).Expand(paths("pages")...).Draft(preview).First(r)
	if err != nil {
		return failed(r, err)
	}
	s, _ := page[pannier.SEOKey].(*seo.Meta)
	data, err := sectionsPage(r, page, s, preview)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("page", data)
}

// records are the items of a list of blocks or a group.
func records(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		var out []map[string]any
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}
