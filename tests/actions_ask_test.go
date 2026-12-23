package tests

import (
	"context"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// arrivals have a status their actions set (schema.SetByActions), a key the
// site's code asks for (schema.UsedInCode), and an action whose question
// depends on the record (Action.Ask, ADR 0050).
var arrivals = &schema.Collection{
	Name: "arrivals", Singular: "Arrival", Kind: schema.Data, TitleField: "guest",
	Fields: []*schema.Field{
		schema.Text("guest", schema.Required),
		schema.Select("status", []string{"expected", "arrived"}, schema.Default("expected"), schema.Required, schema.SetByActions),
		schema.Text("day"),
		schema.Text("code", schema.UsedInCode),
	},
}

func arrivalsApp(cfg *pannier.Config) {
	cfg.Collections = append(cfg.Collections, arrivals)
	cfg.Actions = []pannier.Action{
		{
			ID: "test.arrive", Collection: "arrivals", Label: "Arrive", Icon: "log-in", Tone: pannier.ActionPrimary, Bulk: true,
			When: func(_ context.Context, _ *pannier.Content, rec store.Record) bool { return rec["status"] == "expected" },
			// Asked only for a visit on another day than today.
			Ask: func(_ context.Context, _ *pannier.Content, rec store.Record) string {
				switch rec["day"] {
				case "today", nil:
					return ""
				case "boom":
					panic("boom")
				}
				return "This visit is on " + rec["day"].(string) + ". Arrive now?"
			},
			Run: func(ctx context.Context, c *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
				_, err := c.Collection("arrivals").Update(ctx, rec["id"].(string), map[string]any{"status": "arrived"})
				return pannier.ActionResult{}, err
			},
		},
	}
}

func TestActionsAskForSomeRecordsAndOwnTheirFields(t *testing.T) {
	client, g := newApp(t, arrivalsApp, nil)
	ctx := client.Context()
	ada := browser(t, client, "ada@example.com", "admin")
	newArrival := func(guest string, day any) string {
		t.Helper()
		rec, err := g.System("Test").Collection("arrivals").Create(ctx, map[string]any{"guest": guest, "day": day})
		if err != nil {
			t.Fatal(err)
		}
		return rec["id"].(string)
	}
	today, later, broken := newArrival("Ada", "today"), newArrival("Grace", "Friday"), newArrival("Alan", "boom")

	// The editor asks only when Ask has a question for its record; a
	// panic asks nothing.
	ada.Get("/admin/collections/arrivals/" + today).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.actions.0.id", "test.arrive").Equals("document.actions.0.confirm", false).
			Missing("document.actions.0.confirmText").Etc()
	})
	ada.Get("/admin/collections/arrivals/" + later).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.actions.0.confirm", true).
			Equals("document.actions.0.confirmText", "This visit is on Friday. Arrive now?").Etc()
	})
	ada.Get("/admin/collections/arrivals/" + broken).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.actions.0.confirm", false).Etc()
	})
	// The table: the action may ask; each row's question is its own.
	ada.Get("/admin/collections/arrivals").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.actions.0.confirm", true).
			Where("list.actionConfirms", func(confirms map[string]any) bool {
				q, _ := confirms[later].(map[string]any)
				_, asksToday := confirms[today]
				return q["test.arrive"] == "This visit is on Friday. Arrive now?" && !asksToday
			}).Etc()
	})

	// The status is the actions': described locked, with where to change
	// it; the code is a key the site's code uses.
	ada.Get("/admin/collections/arrivals/" + today).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.1.name", "status").Equals("collection.fields.1.setByActions", true).
			Equals("collection.fields.1.locked", true).
			Equals("collection.fields.1.lockedReason", "Changed by actions, from the button beside Save.").
			Equals("collection.fields.3.usedInCode", true).Etc()
	})
	// Editing it is refused; the action sets it.
	ada.From("/admin/collections/arrivals/"+today).PatchJSON("/admin/collections/arrivals/"+today, map[string]any{"status": "arrived"}).
		AssertUnprocessable().
		AssertJSONPath("errors.status.0", "The status changes only through the actions that set it, such as those beside Save. Run one of them instead.")
	ada.PostJSON("/admin/collections/arrivals", map[string]any{"guest": "Edsger", "status": "arrived"}).AssertUnprocessable()
	ada.PostJSON("/admin/collections/arrivals/"+today+"/actions/test.arrive", map[string]any{}).AssertOK()
	rec, err := g.System("Test").Collection("arrivals").Get(ctx, today)
	if err != nil || rec["status"] != "arrived" {
		t.Fatalf("got %v, %v", rec, err)
	}
}
