// Package forms is the site's forms and submissions (ADR 0034). A form is
// a record of the collection Collection returns, edited and published like
// any other content: a title, a handle, its questions as blocks, what
// follows a submit, and who is emailed. A submission is a row in Pannier's
// own tables, private by default, never versioned, deleted on a schedule,
// and every read of it is recorded in the audit log. See docs/forms.md.
//
// Add the collection to the site's configuration, and set how forms take
// submissions in Config.Forms:
//
//	Collections: []*schema.Collection{Articles, Pages, forms.Collection()},
//	Forms:       forms.Config{Captcha: forms.Turnstile{}},
//
// A template renders a form with {{template "pannier::form" (form .form)}},
// which gives it a Form; Go code reads one with pannier's
// Pannier.Forms().Get. Front ends elsewhere read GET
// /api/v1/forms/{slug}/definition, a Definition.
//
// The root package keeps what runs forms: the endpoints, the web route,
// the mail jobs (pannier.SendSubmissionMail), Pannier.Forms and
// Pannier.PruneSubmissions.
package forms

import (
	"github.com/panniercms/pannier/internal/brand"
	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/schema"
)

// CollectionOption changes the collection Collection returns.
type CollectionOption struct{ localized bool }

// Localized gives each language its own title, button, messages and list
// of fields (ADR 0034, section 9). The list of fields is localized as a
// whole; publishing checks that every language has the same fields, names
// and rules, so a submission reads the same in any language.
var Localized = CollectionOption{localized: true}

// Collection returns the forms collection: add it to Config.Collections
// to let editors build forms that visitors fill in.
//
//	Collections: []*schema.Collection{Articles, Pages, forms.Collection()},
//
// A page shows a form with a relation or a block that holds one, and a
// template renders it with {{template "pannier::form" (form .form)}}.
// Front ends elsewhere read GET /api/v1/forms/{slug}/definition and post
// to /api/v1/forms/{slug}/submissions.
func Collection(options ...CollectionOption) *schema.Collection {
	localized := false
	for _, o := range options {
		localized = localized || o.localized
	}
	c := internalforms.Collection(localized)
	c.Icon = "clipboard-list"
	internalforms.Provide(c)
	return c
}

// PruneTask names the scheduled task that applies the submissions'
// retention, and the command that does the same by hand.
const PruneTask = brand.Slug + ":forms prune"
