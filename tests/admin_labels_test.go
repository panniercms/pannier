package tests

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Labels a developer writes, in the editor's language (ADR 0036, phase 3):
// the application's translation files (Config.AdminTranslations) give the
// collections' and fields' labels in Greek; a label a file lacks is shown
// as written. The Greek of Pannier's own words comes from the committed
// admin build.

// greekLabels translates some of the test collections' labels, and leaves
// others out on purpose ("slug", "articles.status.option.published").
var greekLabels = fstest.MapFS{"lang/el.json": {Data: []byte(`{
  "articles": "Άρθρα",
  "articles.singular": "Άρθρο",
  "articles.title": "Τίτλος",
  "articles.title.help": "Ο τίτλος του άρθρου.",
  "articles.status": "Κατάσταση",
  "articles.status.option.draft": "Πρόχειρο",
  "articles.author": "Συγγραφέας",
  "articles.section.Details": "Λεπτομέρειες",
  "articles.tab.More": "Περισσότερα",
  "articles.sections": "Ενότητες",
  "articles.sections.quote": "Παράθεμα",
  "articles.sections.quote.text": "Κείμενο",
  "articles.links": "Σύνδεσμοι",
  "articles.links.url": "Διεύθυνση",
  "authors": "Συγγραφείς",
  "authors.singular": "Συγγραφέας"
}`)}}

// withLabels gives the test application layout, blocks, a group, search
// engine fields and the Greek translations.
func withLabels(cfg *pannier.Config) {
	for _, c := range cfg.Collections {
		if c.Name != "articles" {
			continue
		}
		c.Field("title").Help = "The article's title."
		c.Field("status").Section = "Details"
		c.Field("website").Tab = "More"
		c.Fields = append(c.Fields,
			schema.Blocks("sections", []*schema.Block{{Name: "quote", Fields: []*schema.Field{schema.Text("text", schema.Required)}}}),
			schema.Group("links", []*schema.Field{schema.URL("url")}),
		)
		c.SEO = &schema.SEO{}
	}
	cfg.AdminTranslations = greekLabels
}

func TestAdminLabelsInTheEditorsLanguage(t *testing.T) {
	client := newClientWith(t, withLabels)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	id := newArticle(t, ada, "Hello")

	// The sidebar and the command palette.
	ada.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.collections.0.label", "Συγγραφείς").
			Equals("pannier.collections.1.label", "Άρθρα").
			Equals("pannier.collections.1.singular", "Άρθρο").Etc()
	})

	// The table: the collection, its columns and filters, and the labels
	// of a select's options; an option without one has none.
	ada.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.label", "Άρθρα").
			Equals("collection.fields.0.label", "Τίτλος").
			Equals("collection.fields.2.label", "Κατάσταση").
			Equals("collection.fields.2.optionLabels", map[string]any{"draft": "Πρόχειρο"}).
			Equals("collection.fields.2.options", []any{"draft", "published"}).Etc()
	})

	// The editor: help, a section, a tab, a block type and its sub-field, a
	// group's sub-field, and a label the file lacks, as written.
	ada.Get("/admin/collections/articles/" + id).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.0.help", "Ο τίτλος του άρθρου.").
			Equals("collection.fields.1.label", "Slug").
			Equals("collection.fields.2.section", "Λεπτομέρειες").
			Equals("collection.fields.8.tab", "Περισσότερα").
			Equals("collection.fields.11.label", "Ενότητες").
			Equals("collection.fields.11.blocks.0.label", "Παράθεμα").
			Equals("collection.fields.11.blocks.0.fields.0.label", "Κείμενο").
			Equals("collection.fields.12.fields.0.label", "Διεύθυνση").
			// Pannier's own fields are translated from the admin's catalogue.
			Equals("collection.fields.13.name", "seo_title").
			Equals("collection.fields.13.label", "Τίτλος αναζήτησης").Etc()
	})

	// Messages that name a label: a flash, field errors, a label the file
	// lacks (written in lower case as in English), and an error inside a
	// block.
	ada.From("/admin/collections/articles/"+id).PatchJSON("/admin/collections/articles/"+id, map[string]any{"title": "Γεια"}).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Αποθηκεύτηκε: Άρθρο.").Etc()
		})
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "", "status": "archived"}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "Το πεδίο «Τίτλος» είναι υποχρεωτικό.").
		AssertJSONPath("errors.status.0", "Το πεδίο «Κατάσταση» πρέπει να είναι ένα από τα εξής: draft, published.")
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "Γεια", "slug": "hello"}).AssertUnprocessable().
		AssertJSONPath("errors.slug.0", "Η τιμή του πεδίου «slug» χρησιμοποιείται ήδη.")
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "Γεια", "sections": []any{map[string]any{"_type": "quote"}}}).AssertUnprocessable().
		AssertJSONPath("message", "Το πεδίο «Κείμενο» είναι υποχρεωτικό.")

	// A refusal names the collection by its label.
	viewer := browser(t, client, "vera@example.com", "viewer")
	viewer.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	viewer.Get("/admin/collections/articles/" + id).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.can.delete.reason", "Ο ρόλος Viewer δεν μπορεί να διαγράψει Άρθρα.").Etc()
	})

	// In English, everything is as written.
	en := browser(t, client, "eve@example.com", "admin")
	en.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.label", "Articles").
			Equals("collection.fields.0.label", "Title").
			Equals("collection.fields.13.label", "Search title").
			Missing("collection.fields.2.optionLabels").Etc()
	})
	en.PostJSON("/admin/collections/articles", map[string]any{"title": ""}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "The title field is required.")

	// The API answers as the developer wrote it, whatever the language.
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "admin")).WithHeader("Accept-Language", "el")
	api.PostJSON("/api/v1/articles", map[string]any{"title": ""}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "The title field is required.")
}

// An English file may give a select's options labels, in English.
func TestAdminOptionLabelsInEnglish(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.AdminTranslations = fstest.MapFS{"en.json": {Data: []byte(`{"articles.status.option.draft": "Not yet published"}`)}}
	})
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/collections/articles").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.2.optionLabels", map[string]any{"draft": "Not yet published"}).Etc()
	})
}

// A hook refuses in the editor's language with pannier.Language(ctx); the
// API is English.
func TestHookRefusesInTheEditorsLanguage(t *testing.T) {
	var seen []string
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Hooks = append(cfg.Hooks, pannier.Hook{
			Name: "no shouting", Collection: "articles",
			BeforeWrite: func(ctx context.Context, e *store.Event) error {
				seen = append(seen, pannier.Language(ctx))
				if e.Values["title"] != "SHOUTING" {
					return nil
				}
				if pannier.Language(ctx) == "el" {
					return store.Invalid("title", "Ο τίτλος δεν γράφεται με κεφαλαία.")
				}
				return store.Invalid("title", "The title must not be in capitals.")
			},
		})
	})
	ada := browser(t, client, "ada@example.com", "admin")
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "SHOUTING"}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "The title must not be in capitals.")
	ada.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "SHOUTING"}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "Ο τίτλος δεν γράφεται με κεφαλαία.")

	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "admin")).WithHeader("Accept-Language", "el")
	api.PostJSON("/api/v1/articles", map[string]any{"title": "SHOUTING"}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "The title must not be in capitals.")
	if strings.Join(seen, " ") != "en el en" {
		t.Errorf("languages the hook saw = %v, want en el en", seen)
	}
}

// pannier:translations writes a file for a translator, adds the keys it
// lacks without losing what was translated, and --check lists what is
// missing and stale.
func TestTranslationsCommand(t *testing.T) {
	client := newClientWith(t, withLabels)
	dir := t.TempDir()
	client.Command("pannier:translations --lang el --dir " + dir).AssertSuccessful().AssertErrorOutputContains("in English")
	data, err := os.ReadFile(filepath.Join(dir, "el.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := string(data)
	for _, want := range []string{
		`"articles": "Articles"`, `"articles.singular": "Article"`, `"articles.title.help": "The article's title."`,
		`"articles.status.option.draft": "draft"`, `"articles.section.Details": "Details"`, `"articles.tab.More": "More"`,
		`"articles.sections.quote": "Quote"`, `"articles.sections.quote.text": "Text"`, `"articles.links.url": "Url"`,
	} {
		if !strings.Contains(file, want) {
			t.Errorf("el.json lacks %s:\n%s", want, file)
		}
	}
	// Pannier translates its own fields; the file leaves them out.
	if strings.Contains(file, "seo_title") {
		t.Errorf("el.json has Pannier's own fields:\n%s", file)
	}

	// A translation and a stale key survive; a missing key comes back.
	edited := strings.Replace(file, `"articles": "Articles"`, `"articles": "Άρθρα"`, 1)
	edited = strings.Replace(edited, `  "articles.singular": "Article",`+"\n", "", 1)
	edited = strings.Replace(edited, "{\n", "{\n  \"articles.subtitle\": \"Υπότιτλος\",\n", 1)
	if err := os.WriteFile(filepath.Join(dir, "el.json"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	client.Command("pannier:translations --lang el --dir " + dir).AssertSuccessful().AssertErrorOutputContains("Added 1 missing label")
	data, _ = os.ReadFile(filepath.Join(dir, "el.json"))
	for _, want := range []string{`"articles": "Άρθρα"`, `"articles.singular": "Article"`, `"articles.subtitle": "Υπότιτλος"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("updated el.json lacks %s:\n%s", want, data)
		}
	}

	// --check reads the files the application embeds.
	out := client.Command("pannier:translations --check")
	out.AssertFailed()
	out.AssertErrorOutputContains("articles.slug is missing")
}

func TestTranslationsCheckPassesWhenComplete(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{{Name: "notes", Fields: []*schema.Field{schema.Text("title")}}}
		cfg.AdminTranslations = fstest.MapFS{"el.json": {Data: []byte(`{"notes": "Σημειώσεις", "notes.singular": "Σημείωση", "notes.title": "Τίτλος"}`)}}
	})
	client.Command("pannier:translations --check").AssertSuccessful().AssertErrorOutputContains("translates all 3 labels")
}

func TestAdminTranslationsMustBeReadable(t *testing.T) {
	for name, file := range map[string]string{
		"greek.json": `{}`,
		"el.json":    `{"articles": 3}`,
	} {
		_, err := pannier.New(pannier.Config{
			Collections:       []*schema.Collection{{Name: "notes", Fields: []*schema.Field{schema.Text("title")}}},
			AdminTranslations: fstest.MapFS{name: {Data: []byte(file)}},
		})
		if err == nil {
			t.Errorf("%s %s: no error", name, file)
		}
	}
}

// The sidebar's groups (schema.Collection's Group): each collection says
// which it is in, in the developer's order, with the group's label in the
// editor's language; the default group, Content, is "" (the admin names it).
func TestAdminSidebarGroups(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "authors" {
				c.Group = "People"
				c.Icon = "users-round"
			}
		}
		cfg.AdminTranslations = fstest.MapFS{"el.json": {Data: []byte(`{"_group.People": "Άνθρωποι"}`)}}
	})
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.collections.0.name", "authors").
			Equals("pannier.collections.0.group", "People").
			Equals("pannier.collections.0.groupLabel", "People").
			Equals("pannier.collections.1.name", "articles").
			Equals("pannier.collections.1.group", "").
			Equals("pannier.collections.1.groupLabel", "").Etc()
	})
	// The collection's icon (schema.Collection.Icon), "" when the admin
	// picks one from the name.
	ada.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.collections.0.icon", "users-round").
			Equals("pannier.collections.1.icon", "").Etc()
	})
	ada.Get("/admin/collections/authors").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.icon", "users-round").Etc()
	})
	ada.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	ada.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.collections.0.groupLabel", "Άνθρωποι").Etc()
	})
}
