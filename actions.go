package pannier

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/actions"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/openapi"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Record actions (ADR 0050, section 3): buttons an application declares on
// a collection's records, such as "Check in" or "Mark shipped", described
// in Go and drawn by the admin as it draws widgets (ADR 0047). An action
// ships no JavaScript. See docs/applications.md.
//
//	pannier.Config{
//		Actions: []pannier.Action{{
//			ID:         "guesthouse.check-in",
//			Collection: "bookings",
//			Label:      "Check in",
//			Icon:       "log-in",
//			Tone:       pannier.ActionPrimary,
//			When: func(ctx context.Context, c *pannier.Content, rec store.Record) bool {
//				return rec["status"] == "confirmed"
//			},
//			Run: func(ctx context.Context, c *pannier.Content, rec store.Record, in pannier.ActionInput) (pannier.ActionResult, error) {
//				_, err := c.Collection("bookings").Update(ctx, rec["id"].(string), map[string]any{"status": "checked_in"})
//				return pannier.ActionResult{Message: "Checked in"}, err
//			},
//		}},
//	}
//
// Running one goes: the @actions grant of the person's role, the record
// read as them, When, the form's values checked, then Run inside one
// transaction that Pannier opens, so an action whose writes are refused
// fails whole. Its writes share a changeset whose origin is Via "action"
// with the action and the person, and each run is an "action.run" audit
// event.

// Action is a record action an application registers in Config.Actions.
type Action struct {
	// ID names the action in roles (as "@actions/<ID>"), the API's path
	// and the audit log: a prefix of the application's and a dot, then
	// lowercase letters, digits and dashes, such as "shop.mark-shipped".
	// Changing it takes the action away from the roles that grant it.
	ID string
	// Collection is the collection whose records the action is on.
	Collection string
	// Label is the button's text, in English; the application's
	// translation files give it under "_action.<ID>.label". End it with
	// "…" when the action asks something before it runs.
	Label string
	// Icon is a Lucide icon's name, such as "log-in": one of
	// schema.ActionIcons or schema.Icons, or none.
	Icon string
	// Tone places the action: ActionPrimary may take the editor's main
	// button, ActionDanger goes last in the danger colour.
	Tone ActionTone
	// When reports whether the action applies to rec, read as the person:
	// an action that does not apply is neither shown nor run. c is the
	// content as they see it. Nil applies to every record.
	When func(ctx context.Context, c *Content, rec store.Record) bool
	// Confirm, when set, is asked before the action runs, with {field}
	// replaced by the record's value and {relation.field} by the related
	// record's, such as "Check {guest_name} in to {room.name}?";
	// translated under "_action.<ID>.confirm".
	Confirm string
	// Ask, when set, returns a question to ask before the action runs on
	// rec, or "" to ask nothing more: for a warning that holds for some
	// records only, such as "This stay starts on 19 December. Check in
	// now?" while the stay starts on another day. Its question takes
	// Confirm's place for that record; Confirm is asked when it returns
	// "". Write it in the language ctx carries (i18n.LanguageOf), as Run's
	// message. c is the content as the person sees it. A selection is
	// asked once, in the admin's words, before the action runs on it.
	Ask func(ctx context.Context, c *Content, rec store.Record) string
	// Fields are a small form the person fills in before the action runs,
	// such as a reason, given to Run as ActionInput. Text, long text,
	// email, number, boolean, select and date fields; each label is
	// translated under "_action.<ID>.<field>".
	Fields []*schema.Field
	// Bulk offers the action for the table's selection too: it runs on
	// each record on its own, and those it does not apply to are reported.
	Bulk bool
	// Done is said after a run whose result has no Message, such as
	// "Booking cancelled"; translated under "_action.<ID>.done".
	Done string
	// Run does the action. c acts as the person who ran it, so every write
	// goes through their permissions, validation, rules and history; write
	// as the system with c.System(name), which keeps the person in the
	// changeset's origin. ctx joins the transaction Pannier opened, and
	// carries the person's language (i18n.LanguageOf). An error rolls back
	// every write the run made.
	Run func(ctx context.Context, c *Content, rec store.Record, in ActionInput) (ActionResult, error)
}

// ActionTone is where an action sits and how it looks.
type ActionTone string

// The tones of an action.
const (
	// ActionDefault is an action in the menu.
	ActionDefault ActionTone = ""
	// ActionPrimary may take the editor's main button: the first one that
	// applies does, for a collection without drafts (Publish keeps it
	// otherwise).
	ActionPrimary ActionTone = "primary"
	// ActionDanger destroys or cancels: last in its menu, in the danger
	// colour, after a separator.
	ActionDanger ActionTone = "danger"
)

// ActionInput is the values of an action's form, checked against its
// Fields.
type ActionInput map[string]any

// String returns a value as text, "" when it is not set.
func (in ActionInput) String(name string) string {
	switch v := in[name].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

// Bool returns a boolean value, false when it is not set.
func (in ActionInput) Bool(name string) bool {
	b, _ := in[name].(bool)
	return b
}

// ActionResult is what a run answers with.
type ActionResult struct {
	// Message is shown to the person who ran the action, such as "Checked
	// in", as written: write it in ctx's language for other languages.
	// Empty says the action's Done, or a sentence of Pannier's.
	Message string
}

// System returns the content as the system sees it, under name, as
// Pannier.System does. In an action's Run, the writes it makes keep the
// person who ran the action in their changeset's origin.
func (c *Content) System(name string) *Content {
	return &Content{g: c.g, p: access.SystemPrincipal(name), err: c.err}
}

// --- Registration ----------------------------------------------------------

var actionIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

// actionFieldKinds are the kinds an action's form may hold.
var actionFieldKinds = []schema.Kind{
	schema.KindText, schema.KindLongText, schema.KindEmail, schema.KindInteger, schema.KindDecimal,
	schema.KindBoolean, schema.KindSelect, schema.KindDate,
}

// checkActions checks the application's actions when Pannier starts and
// makes their forms: an ID with a prefix and a dot, registered once; a
// collection that exists and is not single; a label, a tone, a Run; a
// form of simple fields.
func checkActions(list []Action, reg *schema.Registry) (map[string]*schema.Collection, error) {
	forms := map[string]*schema.Collection{}
	seen := map[string]bool{}
	for _, a := range list {
		if !actionIDPattern.MatchString(a.ID) || len(a.ID) > audit.MaxAction {
			return nil, fmt.Errorf("pannier: Actions: the action ID %q needs a prefix and a dot, such as \"shop.mark-shipped\": lowercase letters, digits and dashes", a.ID)
		}
		if seen[a.ID] {
			return nil, fmt.Errorf("pannier: Actions: the action %q is registered twice", a.ID)
		}
		seen[a.ID] = true
		c := reg.Collection(a.Collection)
		switch {
		case c == nil:
			return nil, fmt.Errorf("pannier: Actions: the action %q is on %q, which is not a collection", a.ID, a.Collection)
		case c.Single:
			return nil, fmt.Errorf("pannier: Actions: the action %q is on %q, a single collection; actions are on collections of records", a.ID, a.Collection)
		case strings.TrimSpace(a.Label) == "":
			return nil, fmt.Errorf("pannier: Actions: the action %q has no Label", a.ID)
		case a.Run == nil:
			return nil, fmt.Errorf("pannier: Actions: the action %q has no Run", a.ID)
		case !schema.ActionIcon(a.Icon):
			return nil, fmt.Errorf("pannier: Actions: the action %q has the Icon %q, which Pannier does not ship; see docs/applications.md for the list", a.ID, a.Icon)
		case a.Tone != ActionDefault && a.Tone != ActionPrimary && a.Tone != ActionDanger:
			return nil, fmt.Errorf("pannier: Actions: the action %q has an unknown Tone %q", a.ID, a.Tone)
		}
		if len(a.Fields) == 0 {
			continue
		}
		for _, f := range a.Fields {
			if f == nil || !slices.Contains(actionFieldKinds, f.Kind) {
				return nil, fmt.Errorf("pannier: Actions: the action %q has a field of a kind its form cannot hold; use text, long text, email, number, boolean, select or date fields", a.ID)
			}
		}
		form, err := schema.Form("_action."+a.ID, a.Fields)
		if err != nil {
			return nil, fmt.Errorf("pannier: Actions: the form of the action %q: %w", a.ID, err)
		}
		forms[a.ID] = form
	}
	return forms, nil
}

// actionLabel is a label of an action, translated under key.
func actionLabel(a Action, part, text string) i18n.Label {
	if text == "" {
		return i18n.Label{}
	}
	return i18n.Label{Key: "_action." + a.ID + "." + part, Text: text}
}

// actionLabels are the labels of the application's actions, for its
// translation files: label, confirmation, done, and each field.
func (g *Pannier) actionLabels() []schema.LabelText {
	var out []schema.LabelText
	for _, a := range g.cfg.Actions {
		for _, part := range [][2]string{{"label", a.Label}, {"confirm", a.Confirm}, {"done", a.Done}} {
			if part[1] != "" {
				l := actionLabel(a, part[0], part[1])
				out = append(out, schema.LabelText{Key: l.Key, Text: l.Text})
			}
		}
		if form := g.actionForms[a.ID]; form != nil {
			// Its fields' labels, help and options, not the form's own
			// names, which nobody sees.
			for _, l := range form.Labels() {
				if l.Key != form.Name && l.Key != form.Name+".singular" {
					out = append(out, l)
				}
			}
		}
	}
	return out
}

// appLabels are the labels the application writes in Go beyond its
// collections: its widgets' and its actions'.
func (g *Pannier) appLabels() []schema.LabelText {
	return append(g.widgetLabels(), g.actionLabels()...)
}

// --- The service the admin and the API use --------------------------------

// actionService runs g's actions for the admin and the REST API.
type actionService struct{ g *Pannier }

var _ actions.Service = actionService{}

func (g *Pannier) action(id string) (Action, bool) {
	for _, a := range g.cfg.Actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// described is a as the admin draws it.
func (g *Pannier) described(a Action) actions.Action {
	return actions.Action{
		ID: a.ID, Collection: a.Collection, Label: actionLabel(a, "label", a.Label), Icon: a.Icon,
		Tone: string(a.Tone), Bulk: a.Bulk, Confirm: actionLabel(a, "confirm", a.Confirm),
		Done: actionLabel(a, "done", a.Done), Form: g.actionForms[a.ID], Asks: a.Ask != nil,
	}
}

func (s actionService) Of(ctx context.Context, p access.Principal, collection string) []actions.Action {
	var out []actions.Action
	for _, a := range s.g.cfg.Actions {
		if a.Collection == collection && s.g.store.Can(ctx, p, access.Run, access.RecordActionOf(a.ID)).Allowed {
			out = append(out, s.g.described(a))
		}
	}
	return out
}

func (s actionService) Available(ctx context.Context, p access.Principal, d actions.Action, rec store.Record) bool {
	a, ok := s.g.action(d.ID)
	return ok && s.g.applies(ctx, p, a, rec)
}

// applies runs a's When for rec as p; a panic is reported and counts as
// false.
func (g *Pannier) applies(ctx context.Context, p access.Principal, a Action, rec store.Record) (ok bool) {
	if a.When == nil {
		return true
	}
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "pannier: an action's When panicked", "action", a.ID, "panic", r)
			ok = false
		}
	}()
	return a.When(ctx, g.As(p), rec)
}

func (s actionService) Ask(ctx context.Context, p access.Principal, d actions.Action, rec store.Record) string {
	a, ok := s.g.action(d.ID)
	if !ok || a.Ask == nil {
		return ""
	}
	return s.g.ask(ctx, p, a, rec)
}

// ask runs a's Ask for rec as p; a panic is reported and asks nothing, as
// the action is still refused or allowed by When and its rules.
func (g *Pannier) ask(ctx context.Context, p access.Principal, a Action, rec store.Record) (question string) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "pannier: an action's Ask panicked", "action", a.ID, "panic", r)
			question = ""
		}
	}()
	return strings.TrimSpace(a.Ask(ctx, g.As(p), rec))
}

// confirmPlaceholder is a {field} or {relation.field} of a confirmation.
var confirmPlaceholder = regexp.MustCompile(`\{([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)?)\}`)

func (s actionService) Confirmation(ctx context.Context, p access.Principal, d actions.Action, rec store.Record, template string) string {
	c := s.g.store.Registry().Collection(d.Collection)
	related := map[string]store.Record{}
	return confirmPlaceholder.ReplaceAllStringFunc(template, func(m string) string {
		path := m[1 : len(m)-1]
		name, sub, nested := strings.Cut(path, ".")
		v := rec[name]
		if nested {
			r, ok := related[name]
			if !ok {
				r = s.g.relatedRecord(ctx, p, c, name, v)
				related[name] = r
			}
			v = r[sub]
		}
		return placeholderText(v)
	})
}

// relatedRecord reads the record a relation field of c holds in v, as p,
// or nil.
func (g *Pannier) relatedRecord(ctx context.Context, p access.Principal, c *schema.Collection, name string, v any) store.Record {
	if m, ok := v.(map[string]any); ok {
		return m // already expanded
	}
	id, _ := v.(string)
	if c == nil || id == "" {
		return nil
	}
	f := c.Field(name)
	if f == nil || f.Kind != schema.KindRelation {
		return nil
	}
	r, err := g.store.Get(ctx, p, f.Target, id, store.ReadOptions{})
	if err != nil {
		return nil
	}
	return r
}

// placeholderText writes a value in a confirmation.
func placeholderText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case time.Time:
		return x.Format(time.DateOnly)
	case *time.Time:
		if x == nil {
			return ""
		}
		return x.Format(time.DateOnly)
	case bool:
		return strconv.FormatBool(x)
	case map[string]any, []any:
		return ""
	}
	return fmt.Sprint(v)
}

func (s actionService) Run(ctx context.Context, p access.Principal, collection, recordID, id string, input map[string]any) (actions.Result, error) {
	return s.g.runAction(ctx, p, collection, recordID, id, input)
}

// RunAction runs the record action id on a record of collection as p, as
// the admin and the API do: the @actions grant, the record read as p,
// the action's When, its form's values, then its Run in one transaction,
// recorded as an "action.run" event. It returns the action's message. A
// refusal is a *store.DeniedError, *store.ConflictError or
// *store.InvalidError; an unknown action or record is store.ErrNotFound.
func (g *Pannier) RunAction(ctx context.Context, p access.Principal, collection, recordID, id string, input map[string]any) (string, error) {
	res, err := g.runAction(ctx, p, collection, recordID, id, input)
	return res.Message, err
}

func (g *Pannier) runAction(ctx context.Context, p access.Principal, collection, recordID, id string, input map[string]any) (actions.Result, error) {
	a, ok := g.action(id)
	if !ok || a.Collection != collection {
		return actions.Result{}, store.ErrNotFound
	}
	c := g.store.Registry().Collection(collection)
	if c == nil {
		return actions.Result{}, store.ErrNotFound
	}
	// Every write of the run belongs to one changeset that names the
	// action and the person, whoever writes it.
	o, _ := audit.OriginOf(ctx)
	if o.Via == "" {
		o.Via = audit.Local
	}
	by := p
	o.Via, o.ActionID, o.ActionBy = audit.Action, a.ID, &by
	ctx = version.WithChangeset(audit.WithOrigin(ctx, o))

	event := audit.Event{Event: audit.ActionRun, Subject: collection, SubjectID: recordID,
		ChangesetID: version.ChangesetOf(ctx), Data: map[string]any{"action": a.ID, "label": a.Label}}.Actor(audit.ActorFor(ctx, p))
	refused := func(err error) (actions.Result, error) {
		event.Outcome = audit.Failed
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			event.Outcome = audit.Denied
		}
		if !errors.Is(err, store.ErrNotFound) {
			event.Data["reason"] = actionRefusal(err)
			if reason, _ := event.Data["reason"].(string); strings.HasPrefix(reason, actionServerError) {
				// The details stay in the server's log, out of the audit
				// log that every reader of the activity sees.
				slog.ErrorContext(ctx, "pannier: an action failed", "action", a.ID, "error", err)
			}
			if _, auditErr := audit.Record(context.WithoutCancel(ctx), event); auditErr != nil {
				slog.ErrorContext(ctx, "pannier: could not record an action's run", "action", a.ID, "error", auditErr)
			}
		}
		return actions.Result{}, err
	}

	if d := g.store.Can(ctx, p, access.Run, access.RecordActionOf(a.ID)); !d.Allowed {
		if d.Text.IsZero() || d.Reason == "" {
			d.Text = i18n.M("server.actions.notAllowed", "action", access.ActionLabel(a.ID))
			d.Reason = i18n.English(d.Text)
		}
		return refused(&store.DeniedError{Decision: d})
	}
	var values ActionInput = map[string]any{}
	if form := g.actionForms[a.ID]; form != nil {
		checked, problems := form.Validate(input, schema.Create, nil)
		if len(problems) > 0 {
			return refused(store.NewInvalidError(problems))
		}
		values = ActionInput(checked)
	}

	var message string
	rec, err := db.TransactionValue(ctx, func(ctx context.Context) (store.Record, error) {
		// Lock the record first, so a second run of the action waits for
		// this one and its When sees what this Run wrote.
		if err := g.store.LockRecord(ctx, c.Name, recordID); err != nil {
			return nil, err
		}
		rec, err := g.actionRecord(ctx, p, c, recordID)
		if err != nil {
			return nil, err
		}
		if title := rec[c.TitleField]; title != nil {
			event.Data["title"] = placeholderText(title)
		}
		if !g.applies(ctx, p, a, rec) {
			return nil, store.NewConflictError(i18n.M("server.actions.notAvailable",
				"action", access.ActionLabel(a.ID), "title", placeholderText(rec[c.TitleField])))
		}
		res, err := g.callRun(ctx, p, a, rec, values)
		if err != nil {
			return nil, err
		}
		message = res.Message
		event.Data["message"] = message
		// Recorded in the run's transaction: kept only if it commits.
		if _, err := audit.Record(ctx, event); err != nil {
			return nil, err
		}
		// The record after the run, or nil when it is deleted or out of
		// the person's sight now.
		after, _ := g.actionRecord(ctx, p, c, recordID)
		return after, nil
	})
	if err != nil {
		return refused(err)
	}
	return actions.Result{Message: message, Record: rec}, nil
}

// actionServerError is what the audit log records as the reason of a run
// that failed for any reason other than a refusal.
const actionServerError = "server error"

// actionRefusal is the reason an action.run event records for err: the
// message of a refusal (a permission, a conflict, a field's problem, from
// a Run or a collection rule), the name of a rule that failed, or
// actionServerError for anything else, whose text may hold what the audit
// log should not (SQL, paths, values).
func actionRefusal(err error) string {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
		rule     *store.RuleError
	)
	switch {
	case errors.As(err, &invalid):
		for _, e := range invalid.Errors {
			if len(e.Messages) > 0 {
				return e.Messages[0]
			}
		}
		return err.Error()
	case errors.As(err, &denied), errors.As(err, &conflict):
		return err.Error()
	case errors.As(err, &rule):
		// A rule that failed rather than refused: its name, not its error.
		return fmt.Sprintf("%s: the rule %q failed", actionServerError, rule.Rule)
	}
	return actionServerError
}

// actionRecord reads the record an action runs on, as p: the working copy
// of a collection with drafts when p may read it, else what is published.
func (g *Pannier) actionRecord(ctx context.Context, p access.Principal, c *schema.Collection, id string) (store.Record, error) {
	if c.Drafts {
		rec, err := g.store.Get(ctx, p, c.Name, id, store.ReadOptions{Draft: true})
		var denied *store.DeniedError
		if !errors.As(err, &denied) {
			return rec, err
		}
	}
	return g.store.Get(ctx, p, c.Name, id, store.ReadOptions{})
}

// callRun runs a's Run, turning a panic into an error so the transaction
// rolls back.
func (g *Pannier) callRun(ctx context.Context, p access.Principal, a Action, rec store.Record, in ActionInput) (res ActionResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pannier: the action %q panicked: %v", a.ID, r)
		}
	}()
	return a.Run(ctx, g.As(p), rec, in)
}

// openAPIActions are the actions as the OpenAPI document describes them.
func (g *Pannier) openAPIActions() []openapi.Action {
	out := make([]openapi.Action, len(g.cfg.Actions))
	for i, a := range g.cfg.Actions {
		out[i] = openapi.Action{ID: a.ID, Collection: a.Collection, Label: a.Label, Confirm: a.Confirm, Fields: a.Fields}
	}
	return out
}
