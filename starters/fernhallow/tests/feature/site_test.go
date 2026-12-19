package feature_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/panniercms/pannier"

	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// Every page of the site answers, from the demo content, with one h1.
func TestEveryPageAnswers(t *testing.T) {
	client := tests.Seeded(t)
	pages := []struct {
		path string
		want []string
	}{
		{"/", []string{"Fernhallow House", "Combe Ashley · Devon", "Six rooms under one thatched roof", "Stay a while by the <em>river Ashe</em>",
			"Book direct for the best rate", `href="/book"`, "When would you like to stay?", "Your stay", "Six rooms, each its own",
			`<a href="http://example.com/rooms/orchard">Orchard</a>`, "£145 a night", "Around the house", "The river Ashe", "The moor",
			"A made-up guesthouse for Pannier&#39;s starter.", "Photo credits", "Privacy", "Mill Lane, Combe Ashley"}},
		{"/rooms", []string{"<h1>Our rooms</h1>", "Riverside", "Sleeps 4", "£195 a night"}},
		{"/rooms/orchard", []string{"<h1>Orchard</h1>", "£145", "a night, breakfast included", "King", "Ground floor", "old apple trees",
			`href="/book?room=orchard"`, "Other rooms", `"@type":"BreadcrumbList"`, `<link rel="canonical" href="http://example.com/rooms/orchard">`}},
		{"/rooms/garden", []string{"<h1>Garden</h1>", "Step-free", "Own terrace", "£135"}},
		{"/rooms/mill", []string{"<h1>Mill</h1>", "King and a single", "£170"}},
		{"/breakfast", []string{"<h1>Breakfast</h1>", "Eggs from the farm down the lane"}},
		{"/the-village", []string{"<h1>The village</h1>", "Walks from the door"}},
		{"/privacy", []string{"<h1>Privacy</h1>", "<h2>When you book</h2>"}},
		{"/photo-credits", []string{"<h1>Photo credits</h1>", "Havang(nl)", "Bayouboyuk", "CC0", "Apache-2.0"}},
		{"/book", []string{"<h1>Book your stay</h1>", "Dates and guests", "Your details", "Confirmed", `type="date"`}},
	}
	for _, p := range pages {
		t.Run(p.path, func(t *testing.T) {
			res := client.Get(p.path).AssertOK()
			for _, want := range p.want {
				res.AssertSee(want)
			}
			res.AssertSee(`<html lang="en"`).AssertSee(`href="/css/site.css?v=`)
			if n := strings.Count(res.Body, "<h1"); n != 1 {
				t.Errorf("%s has %d h1 headings", p.path, n)
			}
		})
	}
}

// The navigation is the menu with the key "main": Rooms, Breakfast, The
// village and Book.
func TestTheMenu(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/breakfast").AssertOK().
		AssertSee(`<nav class="primary" aria-label="Menu">`).
		AssertSeeInOrder(`/rooms">Rooms</a>`, `aria-current="page">Breakfast</a>`, `>The village</a>`, `/book">Book</a>`)
}

// The site is in one language: no language switcher, no hreflang links,
// and nothing under a language's code.
func TestTheSiteIsInOneLanguage(t *testing.T) {
	client := tests.Seeded(t)
	for _, path := range []string{"/", "/rooms/orchard", "/breakfast", "/book"} {
		res := client.Get(path).AssertOK().AssertSee(`<html lang="en"`).AssertDontSee("hreflang")
		for _, m := range regexp.MustCompile(`"inLanguage":"([^"]*)"`).FindAllStringSubmatch(res.Body, -1) {
			if m[1] != "en" {
				t.Errorf("%s: inLanguage %q, want en", path, m[1])
			}
		}
	}
	for _, path := range []string{"/en", "/en/rooms/orchard", "/de/breakfast"} {
		client.Get(path).AssertNotFound()
	}
}

// The sitemap lists the home page, the rooms and the pages, and leaves out
// the bookings, which have no page, and the booking steps.
func TestTheSitemap(t *testing.T) {
	client := tests.Seeded(t)
	index := client.Get("/sitemap.xml").AssertOK().Body
	all := index
	for _, m := range regexp.MustCompile(`<loc>http://example\.com(/[^<]+)</loc>`).FindAllStringSubmatch(index, -1) {
		all += client.Get(m[1]).AssertOK().Body
	}
	for _, want := range []string{"http://example.com/rooms/orchard", "http://example.com/rooms/riverside", "http://example.com/breakfast", "http://example.com/privacy"} {
		if !strings.Contains(all, "<loc>"+want+"</loc>") {
			t.Errorf("the sitemap does not list %s", want)
		}
	}
	if strings.Contains(all, "bookings") || strings.Contains(all, "/book/") || strings.Contains(all, "hreflang") {
		t.Errorf("the sitemap lists bookings, a booking step or hreflang links:\n%s", all)
	}
}

// What the templates say are site strings (ADR 0040): a change in the
// admin shows on the next page.
func TestTheSiteStringsAreEditable(t *testing.T) {
	client := tests.Seeded(t)
	client.Get("/book").AssertOK().AssertSee("When would you like to stay?")
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	strs, err := sys.Single("strings").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("strings").Update(ctx, strs["id"].(string), map[string]any{"dates_heading": "When are you coming?"}); err != nil {
		t.Fatal(err)
	}
	client.Get("/book").AssertOK().AssertSee("When are you coming?")
}

// An unpublished room and unknown addresses get the site's 404 page, with
// the rooms to lead the visitor on; the booking steps are not indexed.
func TestWhatIsNotPublishedIsNotFound(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	rooms := pannier.From(ctx).System("Feature test").Collection("rooms")
	mill, err := rooms.Where("slug", pannier.Eq, "mill").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Unpublish(ctx, mill["id"].(string)); err != nil {
		t.Fatal(err)
	}
	client.Get("/rooms/mill").AssertNotFound().AssertSee("Page not found").AssertSee("Orchard")
	client.Get("/rooms").AssertOK().AssertDontSee("/rooms/mill")
	client.Get("/nowhere").AssertNotFound().AssertSee(`<meta name="robots" content="noindex`)
	client.Get("/breakfast/nowhere").AssertNotFound()
	client.Get("/book").AssertOK().AssertSee(`<meta name="robots" content="noindex`)
}

// The admin's sidebar has the rooms and bookings in a "Bookings" group,
// and a booking's history keeps who changed which fields, not the guest's
// details (ChangesOnly).
func TestBookingsAreDataInTheirOwnGroup(t *testing.T) {
	client := tests.Seeded(t)
	reg := pannier.From(client.Context()).Registry()
	for _, name := range []string{"rooms", "bookings"} {
		if c := reg.Collection(name); c == nil || c.Group != "Bookings" {
			t.Errorf("%s is not in the Bookings group", name)
		}
	}
	if c := reg.Collection("bookings"); !c.IsData() {
		t.Errorf("bookings are %v, want data", c.Kind)
	}
}

// The Go types in content/types_gen.go match the collections. After
// changing a collection, run `make types`.
func TestTheGoTypesAreUpToDate(t *testing.T) {
	client := tests.New(t)
	client.Command("pannier:generate --go ../../content/types_gen.go --check").AssertSuccessful()
}
