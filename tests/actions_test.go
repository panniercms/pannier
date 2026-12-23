package tests

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com/db"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Record actions (ADR 0050, section 3): declared in Go, run as the person
// who clicked in one transaction, granted per action in roles, recorded
// in the audit log and the changeset's origin.

// stays is a data collection the actions below are on.
var stays = &schema.Collection{
	Name: "stays", Singular: "Stay", Kind: schema.Data, TitleField: "guest",
	Fields: []*schema.Field{
		schema.Text("guest", schema.Required),
		schema.Select("status", []string{"held", "confirmed", "cancelled"}, schema.Default("held"), schema.Required),
		schema.Text("note", schema.Max(10)),
	},
}

// actionsApp declares the stays and their actions.
func actionsApp(cfg *pannier.Config) {
	cfg.Collections = append(cfg.Collections, stays)
	cfg.Actions = []pannier.Action{
		{
			ID: "test.confirm", Collection: "stays", Label: "Confirm", Icon: "check", Tone: pannier.ActionPrimary, Bulk: true,
			When: func(_ context.Context, _ *pannier.Content, rec store.Record) bool { return rec["status"] == "held" },
			Run: func(ctx context.Context, c *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
				_, err := c.Collection("stays").Update(ctx, rec["id"].(string), map[string]any{"status": "confirmed"})
				return pannier.ActionResult{Message: "Confirmed " + rec["guest"].(string)}, err
			},
		},
		{
			// Two writes, the second refused by validation: neither stays.
			ID: "test.cancel", Collection: "stays", Label: "Cancel…", Tone: pannier.ActionDanger,
			Confirm: "Cancel the stay of {guest}?", Done: "Stay cancelled",
			Fields: []*schema.Field{schema.Text("reason", schema.Required, schema.Max(40))},
			When: func(_ context.Context, _ *pannier.Content, rec store.Record) bool {
				return rec["status"] != "cancelled"
			},
			Run: func(ctx context.Context, c *pannier.Content, rec store.Record, in pannier.ActionInput) (pannier.ActionResult, error) {
				id := rec["id"].(string)
				if _, err := c.Collection("stays").Update(ctx, id, map[string]any{"status": "cancelled"}); err != nil {
					return pannier.ActionResult{}, err
				}
				// Written as the system: the person stays in the origin.
				_, err := c.System("Cancellations").Collection("stays").Update(ctx, id, map[string]any{"note": in.String("reason")})
				return pannier.ActionResult{}, err
			},
		},
		{
			ID: "test.boom", Collection: "stays", Label: "Boom",
			Run: func(context.Context, *pannier.Content, store.Record, pannier.ActionInput) (pannier.ActionResult, error) {
				panic("boom")
			},
		},
	}
	cfg.AdminTranslations = fstest.MapFS{"el.json": {Data: []byte(`{
  "_action.test.confirm.label": "Επιβεβαίωση",
  "_action.test.cancel.confirm": "Ακύρωση της διαμονής του {guest};"
}`)}}
}

func TestActionsAreCheckedAtStart(t *testing.T) {
	run := func(context.Context, *pannier.Content, store.Record, pannier.ActionInput) (pannier.ActionResult, error) {
		return pannier.ActionResult{}, nil
	}
	ok := pannier.Action{ID: "shop.ship", Collection: "stays", Label: "Ship", Run: run}
	with := func(change func(a *pannier.Action)) pannier.Action {
		a := ok
		change(&a)
		return a
	}
	cases := []struct {
		name    string
		actions []pannier.Action
		want    string
	}{
		{"registered twice", []pannier.Action{ok, ok}, `"shop.ship" is registered twice`},
		{"no prefix", []pannier.Action{with(func(a *pannier.Action) { a.ID = "ship" })}, "needs a prefix and a dot"},
		{"unknown collection", []pannier.Action{with(func(a *pannier.Action) { a.Collection = "orders" })}, "is not a collection"},
		{"no label", []pannier.Action{with(func(a *pannier.Action) { a.Label = "" })}, "has no Label"},
		{"no run", []pannier.Action{with(func(a *pannier.Action) { a.Run = nil })}, "has no Run"},
		{"unknown tone", []pannier.Action{with(func(a *pannier.Action) { a.Tone = "loud" })}, `unknown Tone "loud"`},
		{"a field its form cannot hold", []pannier.Action{with(func(a *pannier.Action) {
			a.Fields = []*schema.Field{schema.Media("photo")}
		})}, "cannot hold"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := pannier.New(pannier.Config{Collections: []*schema.Collection{stays}, Actions: c.actions})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one that says %q", err, c.want)
			}
		})
	}
}

// newStay creates a stay as the system and returns its ID.
func newStay(t *testing.T, g *pannier.Pannier, ctx context.Context, guest string) string {
	t.Helper()
	rec, err := g.System("Test").Collection("stays").Create(ctx, map[string]any{"guest": guest})
	if err != nil {
		t.Fatal(err)
	}
	return rec["id"].(string)
}

func stayOf(t *testing.T, g *pannier.Pannier, ctx context.Context, id string) store.Record {
	t.Helper()
	rec, err := g.System("Test").Collection("stays").Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestActionsThroughTheAPI(t *testing.T) {
	client, g := newApp(t, actionsApp, nil)
	ctx := client.Context()
	client.Command("pannier:role desk --label Desk --allow stays=read,update --allow @actions/test.confirm=run").AssertSuccessful()
	client.Command("pannier:role clerk --label Clerk --allow stays=read --allow @actions=run").AssertSuccessful()
	desk := client.WithToken(testkit.Token(t, client, "desk@example.com", "desk"))
	clerk := client.WithToken(testkit.Token(t, client, "clerk@example.com", "clerk"))
	editor := client.WithToken(testkit.Token(t, client, "ed@example.com", "editor"))

	id := newStay(t, g, ctx, "Ada")
	path := "/api/v1/stays/" + id + "/actions/"

	// Without the grant: refused, even with every collection ("*" does
	// not cover actions).
	editor.PostJSON(path+"test.confirm", nil).AssertForbidden()
	desk.PostJSON(path+"test.cancel", map[string]any{"input": map[string]any{"reason": "x"}}).AssertForbidden()
	desk.PostJSON(path+"test.nope", nil).AssertNotFound()

	// With it: the record changes, and the answer has the message and
	// the record.
	desk.PostJSON(path+"test.confirm", nil).AssertOK().
		AssertJSONPath("message", "Confirmed Ada").AssertJSONPath("data.status", "confirmed")
	// When no longer holds: refused as a conflict.
	desk.PostJSON(path+"test.confirm", nil).AssertStatus(409)

	// The grant on every action, but the role may not write stays: the
	// action's write is refused, so the run is.
	other := newStay(t, g, ctx, "Grace")
	clerk.PostJSON("/api/v1/stays/"+other+"/actions/test.confirm", nil).AssertForbidden()
	if got := stayOf(t, g, ctx, other)["status"]; got != "held" {
		t.Errorf("a refused run left the status %v", got)
	}

	// The audit event, the changeset's origin.
	var events []struct {
		Outcome   string `db:"outcome"`
		ActorName string `db:"actor_name"`
		SubjectID string `db:"subject_id"`
		Changeset string `db:"changeset_id"`
	}
	if err := db.Table("pannier_audit").Select("outcome", "actor_name", "subject_id", "changeset_id").
		WhereEq("event", "action.run").OrderBy("created_at").GetInto(ctx, &events); err != nil {
		t.Fatal(err)
	}
	outcomes := []string{}
	for _, e := range events {
		outcomes = append(outcomes, e.Outcome)
	}
	// editor denied, desk cancel denied, desk confirm ok, desk confirm
	// failed (When), clerk failed (its write refused).
	if strings.Join(outcomes, ",") != "denied,denied,ok,failed,denied" {
		t.Errorf("outcomes = %v", outcomes)
	}
	var sets []struct {
		Via    string  `db:"via"`
		Action *string `db:"action"`
		By     *string `db:"action_by_name"`
	}
	if err := db.Table("pannier_changesets").Select("via", "action", "action_by_name").WhereEq("id", events[2].Changeset).GetInto(ctx, &sets); err != nil || len(sets) != 1 {
		t.Fatalf("changesets %v, %v", sets, err)
	}
	if sets[0].Via != "action" || sets[0].Action == nil || *sets[0].Action != "test.confirm" || sets[0].By == nil || *sets[0].By != "API token" {
		t.Errorf("the changeset says %+v", sets[0])
	}
}

func TestAnActionFailsWhole(t *testing.T) {
	client, g := newApp(t, actionsApp, nil)
	ctx := client.Context()
	id := newStay(t, g, ctx, "Ada")
	ada := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	path := "/api/v1/stays/" + id + "/actions/test.cancel"

	// The form is checked first.
	ada.PostJSON(path, map[string]any{"input": map[string]any{}}).AssertInvalid("reason")
	ada.PostJSON(path, map[string]any{"other": 1}).AssertInvalid("other")

	// The reason fits the form (40) but not the note (10): the second
	// write is refused, and the first is rolled back with it.
	ada.PostJSON(path, map[string]any{"input": map[string]any{"reason": "the guest asked us to"}}).AssertInvalid("note")
	if got := stayOf(t, g, ctx, id)["status"]; got != "held" {
		t.Fatalf("the first write stayed: status %v", got)
	}

	// A panic rolls back too, and is a 500.
	ada.PostJSON("/api/v1/stays/"+id+"/actions/test.boom", nil).AssertStatus(500)

	// A run that succeeds: the system's write keeps the person.
	ada.PostJSON(path, map[string]any{"input": map[string]any{"reason": "ill"}}).AssertOK().AssertJSONPath("message", "")
	rec := stayOf(t, g, ctx, id)
	if rec["status"] != "cancelled" || rec["note"] != "ill" {
		t.Fatalf("got %v", rec)
	}
	var versions []struct {
		Actor     string `db:"actor_name"`
		Changeset string `db:"changeset_id"`
	}
	if err := db.Table("pannier_versions").Select("actor_name", "changeset_id").WhereEq("subject_id", id).
		OrderByDesc("number").Limit(2).GetInto(ctx, &versions); err != nil || len(versions) != 2 {
		t.Fatalf("versions %v, %v", versions, err)
	}
	if versions[0].Actor != "Cancellations" || versions[1].Actor != "API token" || versions[0].Changeset != versions[1].Changeset {
		t.Errorf("versions %+v", versions)
	}
	var sets []struct {
		Via string  `db:"via"`
		By  *string `db:"action_by_name"`
	}
	if err := db.Table("pannier_changesets").Select("via", "action_by_name").WhereEq("id", versions[0].Changeset).GetInto(ctx, &sets); err != nil || len(sets) != 1 {
		t.Fatal(sets, err)
	}
	if sets[0].Via != "action" || sets[0].By == nil || *sets[0].By != "API token" {
		t.Errorf("the changeset says %+v", sets[0])
	}

	// The local API runs them too, as the person.
	other := newStay(t, g, ctx, "Grace")
	msg, err := g.RunAction(ctx, g.System("Nightly").Principal(), "stays", other, "test.confirm", nil)
	if err != nil || msg != "Confirmed Grace" {
		t.Errorf("RunAction: %q, %v", msg, err)
	}
	_, err = g.RunAction(ctx, g.System("Nightly").Principal(), "stays", other, "test.confirm", nil)
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) {
		t.Errorf("a second confirm: %v", err)
	}
}

func TestActionsInTheAdmin(t *testing.T) {
	client, g := newApp(t, actionsApp, nil)
	ctx := client.Context()
	client.Command("pannier:role desk --label Desk --allow stays=read,update --allow @actions/test.confirm=run").AssertSuccessful()
	ada := browser(t, client, "ada@example.com", "admin")
	desk := browser(t, client, "desk@example.com", "desk")
	held := newStay(t, g, ctx, "Ada")
	second := newStay(t, g, ctx, "Grace")

	// The editor offers what applies and what the person may run, with
	// the confirmation filled in and the form's fields.
	ada.Get("/admin/collections/stays/" + held).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("document.actions", 3).
			Equals("document.actions.0.id", "test.confirm").Equals("document.actions.0.tone", "primary").
			Equals("document.actions.1.id", "test.cancel").Equals("document.actions.1.confirmText", "Cancel the stay of Ada?").
			Equals("document.actions.1.fields.0.name", "reason").Equals("document.actions.1.fields.0.required", true).Etc()
	})
	desk.Get("/admin/collections/stays/" + held).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("document.actions", 1).Equals("document.actions.0.id", "test.confirm").Etc()
	})
	// The table: the actions, and for each row those that apply.
	desk.Get("/admin/collections/stays").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.actions", 1).Equals("list.actions.0.bulk", true).
			Equals("list.actionsFor."+held+".0", "test.confirm").Etc()
	})

	// Run from the editor.
	desk.PostJSON("/admin/collections/stays/"+held+"/actions/test.confirm", map[string]any{}).AssertOK().
		AssertJSONPath("message", "Confirmed Ada")
	// Not theirs to run: why, in a sentence.
	desk.PostJSON("/admin/collections/stays/"+held+"/actions/test.cancel", map[string]any{"input": map[string]any{"reason": "x"}}).
		AssertForbidden().AssertJSONPath("message", "You may not run Cancel….")
	// The form's errors, by field; then a run with Done as its message.
	ada.PostJSON("/admin/collections/stays/"+held+"/actions/test.cancel", map[string]any{"input": map[string]any{}}).
		AssertStatus(422).AssertJSONPath("errors.reason.0", "The reason field is required.")
	ada.PostJSON("/admin/collections/stays/"+held+"/actions/test.cancel", map[string]any{"input": map[string]any{"reason": "ill"}}).
		AssertOK().AssertJSONPath("message", "Stay cancelled")
	// When hides it now.
	ada.Get("/admin/collections/stays/" + held).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("document.actions", 1).Equals("document.actions.0.id", "test.boom").Etc()
	})

	// A selection: each on its own, those it does not apply to reported.
	third := newStay(t, g, ctx, "Alan")
	desk.PostJSON("/admin/collections/stays/bulk", map[string]any{"action": "run", "run": "test.confirm", "ids": []string{held, second, third}}).
		AssertOK().AssertJSONPath("action", "run").AssertJSONPath("done", float64(2)).AssertJSONPath("refused.0.id", held)
	// Not bulk: refused whole.
	ada.PostJSON("/admin/collections/stays/bulk", map[string]any{"action": "run", "run": "test.cancel", "ids": []string{third}}).AssertForbidden()

	// Activity names the action and the person.
	ada.Get("/admin/activity").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("groups", func(groups []any) bool {
			for _, g := range groups {
				if g.(map[string]any)["actionLabel"] == "Confirm" {
					return true
				}
			}
			return false
		}).Etc()
	})

	// The roles screen lists every action and each one.
	ada.Get("/admin/roles").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("subjects", func(subjects []any) bool {
			names := map[string]bool{}
			for _, s := range subjects {
				names[s.(map[string]any)["name"].(string)] = true
			}
			return names["@actions"] && names["@actions/test.confirm"] && names["@actions/test.cancel"]
		}).Etc()
	})

	// Labels and confirmations in the person's language.
	ada.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	fourth := newStay(t, g, ctx, "Alan")
	ada.Get("/admin/collections/stays/" + fourth).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.actions.0.label", "Επιβεβαίωση").
			Equals("document.actions.1.confirmText", "Ακύρωση της διαμονής του Alan;").Etc()
	})
}
