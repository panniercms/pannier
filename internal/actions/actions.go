// Package actions is what the admin and the REST API know of the record
// actions an application declares (ADR 0050, section 3): pannier.Action
// described for drawing, and a Service that runs them. Package pannier
// implements the Service; this package keeps the HTTP layers from
// importing it.
package actions

import (
	"context"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// The tones of an action.
const (
	// Default is an action in the menu.
	Default = ""
	// Primary is an action that may take the main button.
	Primary = "primary"
	// Danger is an action that destroys or cancels: last in its menu, in
	// the danger colour, after a separator.
	Danger = "danger"
)

// Action is one record action as the admin draws it.
type Action struct {
	ID         string
	Collection string
	Label      i18n.Label
	Icon       string
	Tone       string
	Bulk       bool
	// Confirm is the confirmation's template, with {field} placeholders,
	// or the zero Label for none. Service.Confirmation fills it in.
	Confirm i18n.Label
	// Asks says the action may ask a question of its own for a record,
	// which Service.Ask computes.
	Asks bool
	// Done is said after a run whose result has no message, or the zero
	// Label.
	Done i18n.Label
	// Form holds the action's fields, labelled under "_action.<ID>", or
	// is nil without a form.
	Form *schema.Collection
}

// Result is what a run did.
type Result struct {
	// Message is the action's answer, such as "Checked in", in the
	// language of the run's ctx, or "" for none.
	Message string
	// Record is the record after the run, read as the person who ran it,
	// or nil when they may no longer read it.
	Record store.Record
}

// Service runs an application's record actions.
type Service interface {
	// Of lists the actions of collection p may run, by their @actions
	// grant, in the order the application declared them. It does not ask
	// their When.
	Of(ctx context.Context, p access.Principal, collection string) []Action
	// Available reports whether a's When allows it on rec, read as p.
	Available(ctx context.Context, p access.Principal, a Action, rec store.Record) bool
	// Confirmation fills in a confirmation's template from rec, read as
	// p: {field} with its value, {relation.field} from the related
	// record.
	Confirmation(ctx context.Context, p access.Principal, a Action, rec store.Record, template string) string
	// Ask is the question a asks before it runs on rec, read as p, or ""
	// for none: computed by the application for that record, in the
	// language ctx carries. It takes the confirmation's place.
	Ask(ctx context.Context, p access.Principal, a Action, rec store.Record) string
	// Run runs the action id on the record of collection as p, in one
	// transaction, with input checked against the action's form. A
	// refusal is a *store.DeniedError (no grant), a *store.ConflictError
	// (When does not allow it), a *store.InvalidError (the form or a
	// write's validation) or store.ErrNotFound (no such record or action).
	Run(ctx context.Context, p access.Principal, collection, recordID, id string, input map[string]any) (Result, error)
}
