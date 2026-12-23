package store

import (
	"context"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/schema"
)

// View is what one principal may do with one collection (ADR 0043, section
// 3): which fields it may not change or see, and which records each action
// reaches, each with its reason. Code that serves records outside the
// store, such as a future GraphQL layer, and the admin's "View as" use it
// instead of pairing HidesPrivate with Can.
type View struct {
	Collection string
	// Fields are the paths the principal may not change, in form order:
	// read-only or hidden, by the role or by the application
	// (access.FieldAuthorizer).
	Fields []FieldLimit
	// Records says, for each action on records (read, update, delete, and
	// publish and preview in a collection with drafts), which records it
	// reaches.
	Records []RecordReach
}

// FieldLimit is one field path the principal may not change.
type FieldLimit struct {
	Path  string
	State access.FieldState
	// Application says the application's rules decide it, not the role's.
	Application bool
	// Reason says why, naming the role or the site's rules.
	Reason i18n.Message
}

// RecordReach is which records an action reaches.
type RecordReach struct {
	Action access.Action
	// Decision allows or refuses the action, with its reason.
	Decision access.Decision
	// Reach is none, own records only, or every record as the roles say.
	Reach access.Reach
	// Rule is the application's record rule (access.RecordAuthorizer),
	// which narrows the action further, or nil. Outside says why a record
	// outside it is refused.
	Rule    *schema.Rule
	Outside access.Decision
}

// Rules returns the view's field rules, by path.
func (v View) Rules() access.FieldRules {
	out := access.FieldRules{}
	for _, f := range v.Fields {
		out[f.Path] = f.State
	}
	return out
}

// Reason returns why path may not be changed, or the zero Message.
func (v View) Reason(path string) i18n.Message {
	for _, f := range v.Fields {
		if f.Path == path {
			return f.Reason
		}
	}
	return i18n.Message{}
}

// Reach returns the record reach of action, or one that refuses.
func (v View) Reach(action access.Action) RecordReach {
	for _, r := range v.Records {
		if r.Action == action {
			return r
		}
	}
	return RecordReach{Action: action}
}

// View returns what p may do with collection: the field rules that apply
// when it writes or reads the working copies (the roles' and the
// application's) and the records each action reaches, each with its reason
// (ADR 0043).
func (s *Store) View(ctx context.Context, p access.Principal, collection string) (View, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return View{}, ErrUnknownCollection
	}
	out := View{Collection: c.Name}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return View{}, err
	}
	for _, path := range fv.lockedPaths() {
		out.Fields = append(out.Fields, FieldLimit{Path: path, State: fv.state(path), Application: fv.byApp(path), Reason: fv.reason(path)})
	}
	actions := []access.Action{access.Read, access.Update, access.Delete}
	if c.Drafts {
		actions = append(actions, access.Publish, access.Preview)
	}
	for _, action := range actions {
		d, rule, err := s.reach(ctx, p, action, c.Name)
		if err != nil {
			return View{}, err
		}
		r := RecordReach{Action: action, Decision: d}
		switch {
		case !d.Allowed:
			r.Reach = access.ReachNone
		case rule != nil && rule.rule != nil:
			r.Reach = access.ReachOwn
		default:
			r.Reach = access.ReachAll
		}
		if rule != nil && rule.app != nil {
			r.Rule, r.Outside = rule.app, rule.refused(action, c)
		}
		out.Records = append(out.Records, r)
	}
	return out, nil
}
