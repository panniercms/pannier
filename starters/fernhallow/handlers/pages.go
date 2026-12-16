package handlers

import (
	"errors"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
)

// homePaths are what the home page needs read with it: its pictures.
var homePaths = []string{"image", "around.image"}

// HomePage is the data of the home page: the welcome, the booking's first
// step (BookPage), the rooms and the cards "around the house".
type HomePage struct {
	BookPage
	Home  store.Record
	Rooms []store.Record
}

// Home shows the home page: the welcome, the rooms and the cards "around
// the house". Someone signed in to the admin may add ?preview to see the
// working copy.
func Home(r *web.Request) *web.Response {
	c, preview := pannier.From(r).Reader(r)
	home, err := c.Single("home").Expand(homePaths...).Draft(preview).Get(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return failed(r, err)
	}
	s, _ := home[pannier.SEOKey].(*pannier.SEO)
	if s == nil {
		if s, err = seoPage(r, "", "/", false); err != nil {
			return web.Fail(err)
		}
	}
	data := HomePage{Home: home}
	if data.BookPage, err = newBookPage(r, 1, "", Ask{}); err != nil {
		return web.Fail(err)
	}
	if data.Layout, err = newLayout(r, s, preview); err != nil {
		return web.Fail(err)
	}
	data.Section = "home"
	if data.Rooms, err = allRooms(r); err != nil {
		return web.Fail(err)
	}
	return web.View("home", data)
}

// allRooms returns every published room, in their order, with its first
// photograph.
func allRooms(r *web.Request) ([]store.Record, error) {
	page, err := pannier.From(r).Site().Collection("rooms").
		Fields("id", "name", "slug", "_url", "summary", "photo", "sleeps", "beds", "nightly_rate", "features", "position").
		Expand("photo").Sort("position").Limit(50).List(r)
	return page.Items, err
}

// around reads the cards "around the house" from the published home page,
// for the booking pages.
func around(r *web.Request) []any {
	home, err := pannier.From(r).Site().Single("home").Expand("around.image").Fields("around").Get(r)
	if err != nil {
		return nil
	}
	items, _ := home["around"].([]any)
	if items == nil {
		if m, ok := home["around"].([]map[string]any); ok {
			for _, x := range m {
				items = append(items, x)
			}
		}
	}
	return items
}

// RoomsPage is the data of the list of rooms.
type RoomsPage struct {
	Layout
	Rooms []store.Record
}

// Rooms lists the rooms.
func Rooms(r *web.Request) *web.Response {
	title, err := text(r, "rooms_title")
	if err != nil {
		return web.Fail(err)
	}
	s, err := seoPage(r, title, "/rooms", false)
	if err != nil {
		return web.Fail(err)
	}
	data := RoomsPage{}
	if data.Layout, err = newLayout(r, s, false); err != nil {
		return web.Fail(err)
	}
	data.Section = "rooms"
	if data.Rooms, err = allRooms(r); err != nil {
		return web.Fail(err)
	}
	return web.View("rooms", data)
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
	room, err := c.Collection("rooms").Where("slug", pannier.Eq, r.PathValue("slug")).Expand("photo", "gallery.image").Draft(preview).First(r)
	if err != nil {
		return failed(r, err)
	}
	s, _ := room[pannier.SEOKey].(*pannier.SEO)
	data := RoomPage{Room: room}
	if data.Layout, err = newLayout(r, s, preview); err != nil {
		return web.Fail(err)
	}
	data.Section = "rooms"
	others, err := pannier.From(r).Site().Collection("rooms").Where("id", pannier.Ne, room["id"]).
		Fields("id", "name", "_url", "summary", "photo", "sleeps", "nightly_rate").Expand("photo").Sort("position").Limit(3).List(r)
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
	data.Crumbs = []seo.Crumb{{Name: home, URL: "/"}, {Name: rooms, URL: "/rooms"}, {Name: name}}
	data.CrumbsLD = seo.BreadcrumbList{Items: []seo.Crumb{
		{Name: home, URL: r.Root() + "/"}, {Name: rooms, URL: r.Root() + "/rooms"}, {Name: name, URL: url},
	}}
	return web.View("room", data)
}

// PagePage is the data of a page, such as Breakfast or Privacy.
type PagePage struct {
	Layout
	Page store.Record
}

// Page shows a page at its slug: /breakfast, /privacy. It is the site's
// fallback route, so every other address that is not a page gets the 404
// page.
func Page(r *web.Request) *web.Response {
	slug := strings.Trim(r.URL.Path, "/")
	if slug == "" || strings.Contains(slug, "/") {
		return NotFound(r)
	}
	c, preview := pannier.From(r).Reader(r)
	page, err := c.Collection("pages").Where("slug", pannier.Eq, slug).Expand("image").Draft(preview).First(r)
	if err != nil {
		return failed(r, err)
	}
	s, _ := page[pannier.SEOKey].(*pannier.SEO)
	data := PagePage{Page: page}
	if data.Layout, err = newLayout(r, s, preview); err != nil {
		return web.Fail(err)
	}
	return web.View("page", data)
}
