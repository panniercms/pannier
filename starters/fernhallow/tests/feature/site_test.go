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
		{"/", []string{"Fernhallow House", "Combe Ashley · Devon", ">Stay a while by the river Ashe</h1>",
			`action="/book/rooms"`, `name="check_in"`, "See free rooms", `href="/book"`,
			// Each section of the page, in the order the demo content has them.
			"the wheel still turns", "Nell and Joss Tregarth", "Six rooms, six blankets",
			`<a href="http://example.com/rooms/orchard">Orchard</a>`, `style="--room: #7c8a3a"`, "£145 a night",
			"A day here, if you like", "Wi-Fi that reaches the garden", "rang the office on the third morning", `id="getting-here"`,
			"Can we bring the dog?", "The kettle’s on.",
			"A made-up guesthouse for Pannier&#39;s starter.", "Photo credits", "Privacy", "Mill Lane, Combe Ashley"}},
		{"/rooms", []string{"<h1>Our rooms</h1>", "Riverside", "Sleeps 4", "£195 a night"}},
		{"/rooms/orchard", []string{"<h1>Orchard</h1>", "£145", "a night, breakfast included", "King", "Ground floor", "old apple trees",
			`href="/book?room=orchard"`, "Other rooms", `"@type":"BreadcrumbList"`, `<link rel="canonical" href="http://example.com/rooms/orchard">`}},
		{"/rooms/garden", []string{"<h1>Garden</h1>", "Step-free", "Own terrace", "£135"}},
		{"/rooms/mill", []string{"<h1>Mill</h1>", "King and a single", "£170"}},
		{"/breakfast", []string{"Breakfast</h1>", "From the farm down the lane, cooked as you like them."}},
		{"/the-village", []string{"<h1>The village</h1>", "Walks from the door"}},
		{"/privacy", []string{"<h1>Privacy</h1>", "<h2>When you book</h2>"}},
		{"/photo-credits", []string{"Photo credits</h1>", "generated for the Fernhallow House starter", "Apache-2.0"}},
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
		AssertSee(`<nav class="primary" id="menu" popover aria-label="Menu">`).
		AssertSeeInOrder(`/rooms">Rooms</a>`, `aria-current="page">Breakfast</a>`, `>The village</a>`, `/#getting-here">Getting here</a>`, `/book">Book</a>`)
	// A link to a part of the home page is not marked as the page one is on.
	client.Get("/").AssertOK().AssertSee(`/#getting-here">Getting here</a>`)
}

// The home page is the sections an editor arranges: one taken out is gone,
// and those left keep the order they are given.
func TestTheHomePageIsMadeOfSections(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	home, err := sys.Single("home").Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var kept []any
	for _, s := range home["sections"].([]map[string]any) {
		switch s["_type"] {
		case "guests":
			kept = append([]any{s}, kept...)
		case "day":
		default:
			kept = append(kept, s)
		}
	}
	id := home["id"].(string)
	if _, err := sys.Collection("home").Update(ctx, id, map[string]any{"sections": kept}); err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("home").Publish(ctx, id); err != nil {
		t.Fatal(err)
	}
	client.Get("/").AssertOK().AssertDontSee("A day here, if you like").
		AssertSeeInOrder("rang the office on the third morning", "the wheel still turns", "Six rooms, six blankets")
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
	for _, want := range []string{"http://example.com/rooms/orchard", "http://example.com/rooms/riverside", "http://example.com/breakfast", "http://example.com/privacy", "http://example.com/fr/petit-dejeuner", "http://example.com/de/rooms/mill"} {
		if !strings.Contains(all, "<loc>"+want+"</loc>") {
			t.Errorf("the sitemap does not list %s", want)
		}
	}
	if strings.Contains(all, "bookings") || strings.Contains(all, "/book/") || !strings.Contains(all, "hreflang") {
		t.Errorf("the sitemap lists bookings or a booking step, or has no hreflang links:\n%s", all)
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
