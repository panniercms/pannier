// Package seeders fills a development database with sample content.
package seeders

import (
	"context"
	"errors"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/store"

	"app/content"
)

// All lists the seeders that db:seed runs, after Pannier's own seeder (which
// creates a development admin account).
var All = []laravel.Seeder{
	{Name: "sample-content", Run: sampleContent},
	{Name: "site-settings", Run: siteSettings},
	{Name: "sample-page", Run: samplePage},
	{Name: "sample-subpage", Run: sampleSubpage},
	{Name: "translated-article", Run: translatedArticle},
	{Name: "main-menu", Run: mainMenu},
	{Name: "translated-strings", Run: translatedStrings},
	{Name: "contact-form", Run: contactForm},
	{Name: "newsletter-form", Run: newsletterForm},
	{Name: "job-application-form", Run: jobApplicationForm},
}

// contactForm adds a contact form, a Contact page that shows it, and two
// sample submissions, in a local environment, once (ADR 0034). The
// submissions go through the same write path as a visitor's.
func contactForm(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	g := content.Pannier
	s := g.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, forms.Name, store.ListOptions{Limit: 1, Draft: true})
	if err != nil || existing.Total > 0 {
		return err
	}
	text := func(s string) map[string]any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": s}}}}}
	}
	form, err := s.Create(ctx, seeder, forms.Name, map[string]any{
		"title": "Contact us", "slug": "contact", "submit_label": "Send message", "_publish": true,
		"confirmation_message": text("Thank you. We read every message and reply within a few days."),
		// In a local environment without mail settings, the notification
		// goes to the log and the email log (ADR 0035).
		"notifications": []any{map[string]any{"to": "team@example.com", "subject": "{form}: {name}"}},
		"fields": []any{
			map[string]any{"_type": "form_text", "name": "name", "label": "Your name", "required": true, "autocomplete": "name"},
			map[string]any{"_type": "form_email", "name": "email", "label": "Email", "required": true, "help": "We only use it to reply."},
			map[string]any{"_type": "form_select", "name": "topic", "label": "Topic", "display": "radio", "required": true,
				"options": []any{map[string]any{"value": "question", "label": "A question"}, map[string]any{"value": "feedback", "label": "Feedback"}}},
			map[string]any{"_type": "form_textarea", "name": "message", "label": "Message", "required": true},
			map[string]any{"_type": "form_consent", "name": "privacy", "label": "I agree", "required": true,
				"text": text("We keep your message for six months, then delete it.")},
		},
	})
	if err != nil {
		return err
	}
	if _, err := s.Create(ctx, seeder, content.Pages.Name, map[string]any{
		"title": "Contact", "slug": "contact", "_publish": true,
		"sections": []any{
			map[string]any{"_type": "text", "body": "Questions about the Gazette, or a story to suggest? Write to us."},
			map[string]any{"_type": "form", "form": form["id"]},
		},
	}); err != nil {
		return err
	}
	def, err := g.Forms().Definition(ctx, form["id"].(string), "")
	if err != nil {
		return err
	}
	for _, answers := range []map[string]any{
		{"name": "Grace Hopper", "email": "grace@example.com", "topic": "feedback", "message": "The article on the moth was a delight.", "privacy": true},
		{"name": "Alan Turing", "email": "alan@example.com", "topic": "question", "message": "Do you take articles on computable numbers?", "privacy": true},
	} {
		if _, err := s.Submit(ctx, access.GuestPrincipal(), store.SubmitInput{
			Form: def, Answers: answers, Locale: "en", Page: "/pages/contact",
			Check: forms.Check{Messages: forms.DefaultMessages, Chain: []string{"en"}},
			// The notifications are sent at once, so the Mail tool's Log tab
			// has rows (ADR 0035); without mail settings a local site writes
			// them to the log.
			Written: func(ctx context.Context, _ store.Submission, mail []string) error {
				for _, id := range mail {
					if err := queue.DispatchSync(ctx, pannier.SendSubmissionMail{ID: id}); err != nil {
						return err
					}
				}
				return nil
			},
		}); err != nil {
			return err
		}
	}
	return nil
}

// newsletterForm adds a newsletter sign-up whose Captcha box is ticked,
// and a Newsletter page that shows it, in a local environment, once (ADR
// 0034, phase 3). With TURNSTILE_SITE_KEY and TURNSTILE_SECRET set, the
// page shows Cloudflare Turnstile; without them the form has no captcha.
func newsletterForm(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, forms.Name, store.ListOptions{Limit: 1, Draft: true, Filters: []store.Filter{{Path: "slug", Values: []string{"newsletter"}}}})
	if err != nil || existing.Total > 0 {
		return err
	}
	text := func(s string) map[string]any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": s}}}}}
	}
	form, err := s.Create(ctx, seeder, forms.Name, map[string]any{
		"title": "Newsletter", "slug": "newsletter", "submit_label": "Sign up", "captcha": true, "_publish": true,
		"confirmation_message": text("Thank you. The next issue is on its way to you."),
		"fields": []any{
			map[string]any{"_type": "form_email", "name": "email", "label": "Email", "required": true},
			map[string]any{"_type": "form_consent", "name": "privacy", "label": "I agree", "required": true,
				"text": text("We use your address for the newsletter only.")},
		},
	})
	if err != nil {
		return err
	}
	_, err = s.Create(ctx, seeder, content.Pages.Name, map[string]any{
		"title": "Newsletter", "slug": "newsletter", "_publish": true,
		"sections": []any{
			map[string]any{"_type": "text", "body": "The Gazette's best articles, once a month."},
			map[string]any{"_type": "form", "form": form["id"]},
		},
	})
	return err
}

// jobApplicationForm adds a job application, whose visitors attach a CV
// and, if they like, up to three samples of their work, and a Careers page
// that shows it, in a local environment, once (ADR 0034, phase 4). The
// files go to the private forms disk; the tests and the browser tests
// send them.
func jobApplicationForm(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, forms.Name, store.ListOptions{Limit: 1, Draft: true, Filters: []store.Filter{{Path: "slug", Values: []string{"jobs"}}}})
	if err != nil || existing.Total > 0 {
		return err
	}
	text := func(s string) map[string]any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": s}}}}}
	}
	form, err := s.Create(ctx, seeder, forms.Name, map[string]any{
		"title": "Job application", "slug": "jobs", "submit_label": "Apply", "_publish": true,
		"confirmation_message": text("Thank you for applying. We read every application and reply within two weeks."),
		"notifications":        []any{map[string]any{"to": "jobs@example.com", "subject": "{form}: {name}"}},
		"fields": []any{
			map[string]any{"_type": "form_text", "name": "name", "label": "Your name", "required": true, "autocomplete": "name"},
			map[string]any{"_type": "form_email", "name": "email", "label": "Email", "required": true},
			map[string]any{"_type": "form_select", "name": "role", "label": "Role", "required": true,
				"options": []any{map[string]any{"value": "writer", "label": "Staff writer"}, map[string]any{"value": "editor", "label": "Sub-editor"}}},
			map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "required": true, "accept": []any{"pdf", "docx", "odt"},
				"help": "Your CV as a document."},
			map[string]any{"_type": "form_file", "name": "samples", "label": "Samples of your work", "accept": []any{"pdf", "png", "jpeg"},
				"max_files": 3},
			map[string]any{"_type": "form_textarea", "name": "message", "label": "Why the Gazette?"},
			map[string]any{"_type": "form_consent", "name": "privacy", "label": "I agree", "required": true,
				"text": text("We keep your application and its files for six months, then delete them.")},
		},
		"retention_days": 183,
	})
	if err != nil {
		return err
	}
	_, err = s.Create(ctx, seeder, content.Pages.Name, map[string]any{
		"title": "Careers", "slug": "careers", "_publish": true,
		"sections": []any{
			map[string]any{"_type": "text", "body": "The Gazette is looking for a staff writer and a sub-editor."},
			map[string]any{"_type": "form", "form": form["id"]},
		},
	})
	return err
}

// siteSettings creates the site settings in a local environment when there
// are none. Settings is a single collection, so it holds at most this one
// record.
func siteSettings(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, content.Settings.Name, store.ListOptions{Limit: 1})
	if err != nil || existing.Total > 0 {
		return err
	}
	_, err = s.Create(ctx, seeder, content.Settings.Name, map[string]any{
		"site_name": "The Pannier Gazette", "tagline": "Notes on content, versioned.",
		"brand_colour": "#3b5bdb", "github": "https://github.com/panniercms/pannier",
	})
	return err
}

// sampleContent adds a few authors and articles in a local environment,
// once. Writes go through Pannier's store, so they are validated and
// versioned like any other.
func sampleContent(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, "authors", store.ListOptions{Limit: 1})
	if err != nil || existing.Total > 0 {
		return err
	}

	ada, err := s.Create(ctx, seeder, "authors", map[string]any{
		"name": "Ada Lovelace", "email": "ada@example.com",
		"bio":       "Wrote the first published algorithm intended for a machine.",
		"expertise": []any{"writing", "databases"},
	})
	if err != nil {
		return err
	}
	grace, err := s.Create(ctx, seeder, "authors", map[string]any{
		"name": "Grace Hopper", "email": "grace@example.com", "expertise": []any{"go", "writing"},
	})
	if err != nil {
		return err
	}
	history, err := s.Create(ctx, seeder, content.Tags.Name, map[string]any{"name": "History"})
	if err != nil {
		return err
	}
	// Articles have drafts: "_publish" saves and publishes in one go, and
	// the third stays a draft. The date is the one the site shows and
	// sorts by; an article without one shows when it was published.
	articles := []map[string]any{
		{"title": "Notes on the Analytical Engine", "_publish": true, "author": ada["id"], "date": "2026-11-02T09:00:00Z",
			"tags": []any{history["id"]}, "audience": []any{"developers", "editors"},
			"body": "The engine weaves algebraic patterns just as the Jacquard loom weaves flowers and leaves."},
		{"title": "A short history of the compiler", "_publish": true, "author": grace["id"], "date": "2026-11-20T09:00:00Z",
			"tags": []any{history["id"]}, "audience": []any{"beginners"},
			"before_you_start": "Nothing: no programming needed.",
			"body":             "Programs should be written in a language people can read."},
		{"title": "What we learned from a moth", "author": grace["id"],
			"body": "Draft: the first actual case of a bug being found."},
	}
	for _, a := range articles {
		if _, err := s.Create(ctx, seeder, "articles", a); err != nil {
			return err
		}
	}
	return nil
}

// articleTranslations are the first sample article in the site's other
// languages: only the localized fields (title, slug, body) and the name of
// the tag it is filed under. The author and the date are shared.
var articleTranslations = []struct {
	locale, title, slug, body, tag string
}{
	{"fr", "Notes sur la machine analytique", "notes-sur-la-machine-analytique",
		"La machine tisse des motifs algébriques, comme le métier Jacquard tisse des fleurs et des feuilles.", "Histoire"},
	{"de", "Anmerkungen zur Analytischen Maschine", "anmerkungen-zur-analytischen-maschine",
		"Die Maschine webt algebraische Muster, so wie der Jacquard-Webstuhl Blumen und Blätter webt.", "Geschichte"},
	{"es", "Notas sobre la máquina analítica", "notas-sobre-la-maquina-analitica",
		"La máquina teje dibujos algebraicos, igual que el telar de Jacquard teje flores y hojas.", "Historia"},
}

// translatedArticle translates the first sample article into French,
// German and Spanish in a local environment, once per language. Only the
// localized fields (title, slug, body, tags) take a value in each; the
// author is shared. Each translation is tagged with a tag in its own
// language, created when there is none.
func translatedArticle(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	for _, tr := range articleTranslations {
		found, err := s.List(ctx, seeder, content.Articles.Name, store.ListOptions{Limit: 1, Draft: true, Filters: []store.Filter{
			{Path: "slug", Values: []string{"notes-on-the-analytical-engine"}},
			{Path: "_locales", Op: "none", Values: []string{tr.locale}},
		}})
		if err != nil {
			return err
		}
		if len(found.Items) == 0 {
			continue
		}
		tags, err := s.List(ctx, seeder, content.Tags.Name, store.ListOptions{Limit: 1, Filters: []store.Filter{
			{Path: "name", Values: []string{tr.tag}},
		}})
		if err != nil {
			return err
		}
		var tag store.Record
		if len(tags.Items) > 0 {
			tag = tags.Items[0]
		} else if tag, err = s.Create(ctx, seeder, content.Tags.Name, map[string]any{"name": tr.tag}); err != nil {
			return err
		}
		if _, err := s.UpdateIn(ctx, seeder, content.Articles.Name, found.Items[0]["id"].(string), tr.locale, map[string]any{
			"title": tr.title,
			"slug":  tr.slug,
			"body":  tr.body,
			"tags":  []any{tag["id"]},
			// Publishing publishes every locale together.
			"_publish": true,
		}); err != nil {
			return err
		}
	}
	return nil
}

// stringTranslations are the site strings (ADR 0040) in the site's other
// languages.
var stringTranslations = map[string]map[string]any{
	"fr": {
		"articles":           "Articles",
		"tagged":             "Articles avec l’étiquette {tag}",
		"all_articles":       "Tous les articles",
		"by_author":          "Par {author}",
		"not_dated":          "Pas encore daté",
		"no_articles":        "Aucun article pour le moment.",
		"no_tagged_articles": "Aucun article avec cette étiquette pour le moment.",
		"newer":              "Articles plus récents",
		"older":              "Articles plus anciens",
		"page_of":            "Page {page} sur {pages}",
		"pages":              "Pages",
		"site_menu":          "Site",
		"questions":          "Questions",
		"preview_notice":     "Aperçu : cette page montre la copie de travail, qui n’est peut-être pas encore publiée.",
		"credit":             "Écrit, versionné et publié avec Pannier.",
	},
	"de": {
		"articles":           "Artikel",
		"tagged":             "Artikel mit dem Schlagwort {tag}",
		"all_articles":       "Alle Artikel",
		"by_author":          "Von {author}",
		"not_dated":          "Noch nicht datiert",
		"no_articles":        "Noch keine Artikel.",
		"no_tagged_articles": "Noch keine Artikel mit diesem Schlagwort.",
		"newer":              "Neuere Artikel",
		"older":              "Ältere Artikel",
		"page_of":            "Seite {page} von {pages}",
		"pages":              "Seiten",
		"site_menu":          "Website",
		"questions":          "Fragen",
		"preview_notice":     "Vorschau: Diese Seite zeigt die Arbeitskopie, die vielleicht noch nicht veröffentlicht ist.",
		"credit":             "Geschrieben, versioniert und veröffentlicht mit Pannier.",
	},
	"es": {
		"articles":           "Artículos",
		"tagged":             "Artículos con la etiqueta {tag}",
		"all_articles":       "Todos los artículos",
		"by_author":          "Por {author}",
		"not_dated":          "Aún sin fecha",
		"no_articles":        "Todavía no hay artículos.",
		"no_tagged_articles": "Todavía no hay artículos con esta etiqueta.",
		"newer":              "Artículos más recientes",
		"older":              "Artículos más antiguos",
		"page_of":            "Página {page} de {pages}",
		"pages":              "Páginas",
		"site_menu":          "Sitio",
		"questions":          "Preguntas",
		"preview_notice":     "Vista previa: esta página muestra la copia de trabajo, que quizá aún no se ha publicado.",
		"credit":             "Escrito, versionado y publicado con Pannier.",
	},
}

// translatedStrings writes the site strings in French, German and Spanish
// (ADR 0040) in a local environment when nobody has saved them yet.
// English is left empty, so the site shows the defaults in content.Strings.
func translatedStrings(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, content.Strings.Name, store.ListOptions{Limit: 1})
	if err != nil || existing.Total > 0 {
		return err
	}
	created, err := s.Create(ctx, seeder, content.Strings.Name, map[string]any{})
	if err != nil {
		return err
	}
	for _, locale := range []string{"fr", "de", "es"} {
		if _, err := s.UpdateIn(ctx, seeder, content.Strings.Name, created["id"].(string), locale, stringTranslations[locale]); err != nil {
			return err
		}
	}
	return nil
}

// samplePage adds an About page built from sections, with an FAQ, in a
// local environment when there are no pages. Items are sent without _key:
// Pannier gives each one.
func samplePage(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, content.Pages.Name, store.ListOptions{Limit: 1})
	if err != nil || existing.Total > 0 {
		return err
	}
	articles, err := s.List(ctx, seeder, content.Articles.Name, store.ListOptions{Limit: 2, Sort: "title"}) // published ones
	if err != nil {
		return err
	}
	sections := []any{
		map[string]any{"_type": "hero", "heading": "A small kitchen for content",
			"text": "The Pannier Gazette is written, versioned and published with Pannier."},
		map[string]any{"_type": "text",
			"body": "We write about the history of computing, one short article at a time."},
	}
	if len(articles.Items) > 0 {
		ids := make([]any, 0, len(articles.Items))
		for _, a := range articles.Items {
			ids = append(ids, a["id"])
		}
		sections = append(sections, map[string]any{"_type": "featured", "heading": "Start here", "articles": ids})
	}
	_, err = s.Create(ctx, seeder, content.Pages.Name, map[string]any{
		"title": "About", "_publish": true, "sections": sections,
		"faq": []any{
			map[string]any{"question": "Who writes the Gazette?", "answer": "Ada and Grace, mostly."},
			map[string]any{"question": "How often is it published?", "answer": "Whenever an article is ready."},
		},
	})
	return err
}

// mainMenu adds the menu the layout renders (key "main") in a local
// environment when there is none: the About page, with the first article
// and the source code under it, and the draft article, which stays off the
// site until it is published. Entries without a label show their page's
// title, in the page's language.
func mainMenu(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	existing, err := s.List(ctx, seeder, menus.Name, store.ListOptions{Limit: 1})
	if err != nil || existing.Total > 0 {
		return err
	}
	find := func(collection, slug string) (any, error) {
		found, err := s.List(ctx, seeder, collection, store.ListOptions{Limit: 1, Draft: true, Filters: []store.Filter{{Path: "slug", Values: []string{slug}}}})
		if err != nil || len(found.Items) == 0 {
			return nil, err
		}
		return found.Items[0]["id"], nil
	}
	link := func(collection, slug string) (map[string]any, error) {
		id, err := find(collection, slug)
		if err != nil || id == nil {
			return nil, err
		}
		return map[string]any{"type": "record", "collection": collection, "id": id}, nil
	}
	about, err := link(content.Pages.Name, "about")
	if err != nil || about == nil {
		return err
	}
	engine, err := link(content.Articles.Name, "notes-on-the-analytical-engine")
	if err != nil {
		return err
	}
	moth, err := link(content.Articles.Name, "what-we-learned-from-a-moth")
	if err != nil {
		return err
	}
	children := []any{}
	if engine != nil {
		children = append(children, map[string]any{"link": engine})
	}
	children = append(children, map[string]any{
		"link": map[string]any{"type": "url", "url": "https://github.com/panniercms/pannier", "label": "Source code", "new_tab": true}})
	items := []any{map[string]any{"link": about, "children": children}}
	if moth != nil {
		items = append(items, map[string]any{"link": moth})
	}
	_, err = s.Create(ctx, seeder, menus.Name, map[string]any{"title": "Main menu", "key": "main", "items": items})
	return err
}

// sampleSubpage adds a page under About, in a local environment, once:
// pages are a tree (ADR 0040), so it lives at /pages/about/team.
func sampleSubpage(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	s := content.Pannier.Store()
	seeder := access.SystemPrincipal("Sample content")
	about, err := s.AtPath(ctx, seeder, content.Pages.Name, "/about")
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.AtPath(ctx, seeder, content.Pages.Name, "/about/team"); !errors.Is(err, store.ErrNotFound) {
		return err
	}
	_, err = s.Create(ctx, seeder, content.Pages.Name, map[string]any{
		"title": "Team", "parent": about["id"], "_publish": true,
		"sections": []any{
			map[string]any{"_type": "text",
				"body": "Ada writes about engines and numbers; Grace about compilers and the people who use them."},
		},
	})
	return err
}
