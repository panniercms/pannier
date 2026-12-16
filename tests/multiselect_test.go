package tests

import (
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Multi-selects (ADR 0041 phase 3) through REST and the admin.

func newMultiSelectClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return newClientWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "courses", Singular: "Course", Fields: []*schema.Field{
			schema.Text("name", schema.Required),
			schema.Select("days", []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, schema.Many, schema.MaxItems(3)),
			schema.Text("weekend_note", schema.When(schema.Any("days", "sat", "sun"))),
		}})
	})
}

func TestMultiSelectThroughRESTAndTheAdmin(t *testing.T) {
	client := newMultiSelectClient(t)
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))

	// Values come back in the options' order, without duplicates.
	created := api.PostJSON("/api/v1/courses", map[string]any{
		"name": "Pottery", "days": []any{"sat", "mon", "sat"}, "weekend_note": "Bring an apron",
	}).AssertCreated().
		AssertJSONPath("days", []any{"mon", "sat"}).
		AssertJSONPath("weekend_note", "Bring an apron").JSON[map[string]any]()
	id := created["id"].(string)
	api.PostJSON("/api/v1/courses", map[string]any{"name": "Yoga", "days": []any{"tue"}}).AssertCreated()
	api.PostJSON("/api/v1/courses", map[string]any{"name": "Chess"}).AssertCreated().AssertJSONPath("days", []any{})

	// Filters: any, all, none and null.
	api.GetJSON("/api/v1/courses?filter[days][any]=sat&filter[days][any]=sun").AssertOK().AssertJSONPath("total", float64(1))
	api.GetJSON("/api/v1/courses?filter[days][any]=sat&filter[days][any]=tue").AssertOK().AssertJSONPath("total", float64(2))
	api.GetJSON("/api/v1/courses?filter[days][all]=mon&filter[days][all]=sat").AssertOK().AssertJSONPath("total", float64(1))
	api.GetJSON("/api/v1/courses?filter[days][none]=mon").AssertOK().AssertJSONPath("total", float64(2))
	api.GetJSON("/api/v1/courses?filter[days][null]=true").AssertOK().AssertJSONPath("data.0.name", "Chess")
	// Refused: an option it does not have, too many, and sorting.
	api.GetJSON("/api/v1/courses?filter[days][any]=someday").AssertUnprocessable()
	api.PatchJSON("/api/v1/courses/"+id, map[string]any{"days": []any{"mon", "tue", "wed", "thu"}}).AssertUnprocessable().
		AssertJSONPath("errors.days.0", "The days field may hold at most 3 items.")
	api.GetJSON("/api/v1/courses?sort=days").AssertUnprocessable()

	// The admin gets the kind and its limits.
	ada := browser(t, client, "ada@example.com", "admin")
	ada.Get("/admin/collections/courses/new").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.1.kind", "multiselect").
			Equals("collection.fields.1.maxItems", float64(3)).
			Equals("collection.fields.1.minItems", float64(0)).
			Equals("collection.fields.2.when.field", "days").Etc()
	})

	// A copy keeps the values, in rows of its own.
	page := "/admin/collections/courses/" + id
	copied := opened(t, ada.From(page).Post(page+"/duplicate", nil).AssertRedirectContains("/admin/collections/courses/"))
	api.GetJSON("/api/v1/courses/"+copied).AssertOK().
		AssertJSONPath("days", []any{"mon", "sat"}).
		AssertJSONPath("weekend_note", "Bring an apron")
	// Changing the copy leaves the original alone, and taking the weekend
	// out clears the note the rule hides.
	api.PatchJSON("/api/v1/courses/"+copied, map[string]any{"days": []any{"wed"}}).AssertOK().
		AssertJSONPath("weekend_note", nil)
	api.GetJSON("/api/v1/courses/"+id).AssertJSONPath("days", []any{"mon", "sat"})
}
