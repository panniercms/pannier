package feature_test

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// Each page is at an address of its own in each language, says which it is
// in, and links to itself in the others, for people and search engines.
func TestEveryPageIsInThreeLanguages(t *testing.T) {
	client := tests.Seeded(t)
	for _, page := range []struct {
		en, fr, de string
		want       [3]string
	}{
		{"/", "/fr", "/de", [3]string{"Stay a while by the river Ashe", "Posez vos valises au bord de l’Ashe", "Bleiben Sie eine Weile am Fluss Ashe"}},
		{"/rooms", "/fr/rooms", "/de/rooms", [3]string{"<h1>Our rooms</h1>", "<h1>Nos chambres</h1>", "<h1>Unsere Zimmer</h1>"}},
		{"/rooms/mill", "/fr/rooms/mill", "/de/rooms/mill", [3]string{"King and a single", "Un lit king size et un lit simple", "Kingsize- und Einzelbett"}},
		{"/breakfast", "/fr/petit-dejeuner", "/de/fruehstueck", [3]string{"What there is", "Ce qu’il y a", "Was es gibt"}},
		{"/the-village", "/fr/le-village", "/de/das-dorf", [3]string{"Walks from the door", "Balades au départ de la maison", "Wandern ab der Haustür"}},
		{"/privacy", "/fr/confidentialite", "/de/datenschutz", [3]string{"When you book", "Quand vous réservez", "Wenn Sie buchen"}},
	} {
		at := map[string]string{"en": page.en, "fr": page.fr, "de": page.de}
		for i, lang := range []string{"en", "fr", "de"} {
			res := client.Get(at[lang]).AssertOK().AssertSee(`<html lang="` + lang + `">`).AssertSee(page.want[i])
			for _, other := range []string{"en", "fr", "de"} {
				res.AssertSee(`hreflang="` + other + `" href="http://example.com` + at[other] + `"`)
				if other != lang {
					res.AssertSee(`<a href="` + at[other] + `" hreflang="` + other + `"`)
				}
			}
		}
	}
	// A page's address is its language's: the English one is nowhere in
	// French, and a page that is not there says so in the address's language.
	client.Get("/fr/breakfast").AssertNotFound().AssertSee("Page introuvable")
	client.Get("/de/nirgendwo").AssertNotFound().AssertSee("Seite nicht gefunden")
	client.Get("/en/rooms").AssertNotFound()
}

// Every phrase of the templates, and every field a reader sees in the demo
// content, is written in French and German: nothing falls back to English.
func TestNothingIsLeftInEnglish(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	cms := pannier.From(ctx).System("Feature test")
	data, err := os.ReadFile("../../seed/content/strings.json")
	if err != nil {
		t.Skip("no demo content in seed/")
	}
	var seeded []struct {
		Locales map[string]map[string]string `json:"_locales"`
	}
	if err := json.Unmarshal(data, &seeded); err != nil {
		t.Fatal(err)
	}
	placeholder := regexp.MustCompile(`\{\w+\}`)
	for _, f := range content.Strings.Fields {
		for _, lang := range []string{"fr", "de"} {
			said := seeded[0].Locales[lang][f.Name]
			if said == "" {
				t.Errorf("the string %s has no %s", f.Name, lang)
				continue
			}
		}
		// A placeholder lost in translation is a price or a name lost.
		fr, de := placeholder.FindAllString(seeded[0].Locales["fr"][f.Name], -1), placeholder.FindAllString(seeded[0].Locales["de"][f.Name], -1)
		slices.Sort(fr)
		slices.Sort(de)
		if !slices.Equal(fr, de) {
			t.Errorf("the string %s has %v in French and %v in German", f.Name, fr, de)
		}
	}
	for _, name := range []string{"home", "rooms_page", "pages", "rooms", "settings", "menus"} {
		for _, lang := range []string{"fr", "de"} {
			for rec, err := range cms.Collection(name).Locale(lang).All(ctx) {
				if err != nil {
					t.Fatal(err)
				}
				left, _ := rec["_fallback"].(map[string]string)
				delete(left, "seo_title_template") // "{title} · {site}" in any language
				if len(left) > 0 {
					t.Errorf("%s %v falls back to English in %s: %v", name, rec["id"], lang, left)
				}
			}
		}
	}
}

// A guest who books in French stays in French: the steps, the signed page,
// what the payment is for, the prices and dates, and the email with its link.
func TestABookingInFrench(t *testing.T) {
	client := tests.Seeded(t)
	sent := mailtest.New(client)
	q := "check_in=" + day(40) + "&check_out=" + day(42) + "&guests=2"
	client.Get("/fr/book/rooms?" + q).AssertOK().
		AssertSee("Choisissez une chambre").AssertSee("290\u00a0£</b> pour 2 nuits").
		AssertSee(`action="/fr/book/details"`).
		// The same step, with the stay so far, in the other languages.
		AssertSee(`<a href="/de/book/rooms?` + strings.ReplaceAll(q, "&", "&amp;") + `" hreflang="de"`)
	client.Get("/fr/book/details?" + q + "&room=orchard").AssertOK().AssertSee(`action="/fr/book"`).AssertSee("Votre nom")
	client.Post("/fr/book", url.Values{"check_in": {day(40)}, "check_out": {day(42)}, "guests": {"2"}, "room": {"orchard"}, "key": {"in-french-key-000000"}}).
		AssertStatus(http.StatusUnprocessableEntity).AssertSee("Indiquez votre nom.")

	form := details("orchard", day(40), day(42), "2", "in-french-key-000001")
	res := client.WithoutRedirects().Post("/fr/book", form).AssertStatus(http.StatusSeeOther)
	page := res.Header.Get("Location")
	if u, err := url.Parse(page); err != nil || !strings.HasPrefix(u.Path, "/fr/book/stay/") {
		t.Fatalf("the booking's page is at %q, want one under /fr", page)
	}
	client.Get(page).AssertOK().AssertSee("Votre chambre est retenue, Ada Lovelace").AssertSee("145\u00a0£").
		AssertDontSee(`class="langs"`) // a signed address is in one language
	back := payOn(t, client, page, true)
	if !strings.Contains(back, "/fr/book/stay/") {
		t.Errorf("the payment sends the guest to %q, want their page in French", back)
	}
	in, _ := time.Parse(time.DateOnly, day(40))
	on := content.Date("fr", in, i18n.DateFull)
	client.Get(page).AssertOK().AssertSee("Votre chambre est réservée").AssertSee("le " + on)

	sent.AssertSent(func(m content.Confirmation, e *mail.Email) bool {
		body := html.UnescapeString(e.HTML)
		return m.Language == "fr" && strings.HasPrefix(e.Subject, "Votre séjour à Fernhallow House") &&
			strings.Contains(body, `<html lang="fr">`) && strings.Contains(body, on) && strings.Contains(body, "290\u00a0£") &&
			strings.Contains(body, "à partir de 15 h") && strings.Contains(body, "/fr/book/stay/") && !strings.Contains(body, "Your")
	})
}

// The English site answers as it did, and a booking made in the admin is in
// English until someone says otherwise.
func TestABookingsLanguage(t *testing.T) {
	client := tests.Seeded(t)
	ref, _ := hold(t, client, details("mill", day(40), day(42), "2", "in-english-key-00001"))
	if lang := booking(t, client, ref)["language"]; lang != "en" {
		t.Errorf("a booking on the English site is in %v", lang)
	}
}

func TestPoundsDatesAndQuotations(t *testing.T) {
	for _, c := range []struct{ lang, amount, want string }{
		{"en", "145.00", "£145"}, {"en", "1450.5", "£1,450.50"}, {"en", "92.50", "£92.50"}, {"en", "", ""}, {"en", "-20.00", "-£20"},
		{"fr", "145.00", "145\u00a0£"}, {"fr", "1450.50", "1\u202f450,50\u00a0£"},
		{"de", "1450.50", "1.450,50\u00a0£"}, {"de", "1234567.00", "1.234.567\u00a0£"},
	} {
		if got := content.Pounds(c.lang, c.amount); got != c.want {
			t.Errorf("Pounds(%s, %s) = %q, want %q", c.lang, c.amount, got, c.want)
		}
	}
	d := time.Date(2026, 5, 22, 0, 0, 0, 0, time.UTC)
	for lang, want := range map[string]string{"en": "Friday, 22 May 2026", "fr": "vendredi 22 mai 2026", "de": "Freitag, 22. Mai 2026"} {
		if got := content.Date(lang, d, i18n.DateFull); got != want {
			t.Errorf("Date(%s) = %q, want %q", lang, got, want)
		}
	}
	for lang, want := range map[string]string{"en": "“so”", "fr": "«\u00a0so\u00a0»", "de": "„so“"} {
		if got := content.Quoted(lang, "so"); got != want {
			t.Errorf("Quoted(%s) = %q, want %q", lang, got, want)
		}
	}
}
