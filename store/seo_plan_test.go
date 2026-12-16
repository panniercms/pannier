package store_test

import (
	"testing"

	"github.com/panniercms/pannier/schema"
)

// Turning on SEO (ADR 0033) adds the fields a collection lacks as a safe
// plan, and keeps the ones written by hand as they are, values and all.
func TestPlanAddsSEOFields(t *testing.T) {
	notes := func(seo *schema.SEO) []*schema.Collection {
		return []*schema.Collection{{Name: "notes", SEO: seo, Fields: []*schema.Field{
			schema.Text("title"),
			schema.Text("seo_title", schema.Max(70)),
			schema.LongText("seo_description", schema.Max(160)),
		}}}
	}
	ctx, s := setup(t, notes(nil)...)
	n := mustCreate(t, ctx, s, "notes", map[string]any{"title": "Spring menu", "seo_title": "Asparagus season", "seo_description": "What we cook in April."})

	p := planWith(t, ctx, schema.LocaleSettings{}, notes(&schema.SEO{})...)
	wantPlan(t, p,
		"[safe] Add column notes.seo_image (media)",
		"[safe] Add column notes.seo_canonical (url)",
		"[safe] Add column notes.seo_noindex (boolean)",
		"[safe] Add column notes.seo_nofollow (boolean)",
		"[safe] Record the shapes of notes.seo_canonical, notes.seo_image, notes.seo_nofollow, notes.seo_noindex, for the next plan to compare with",
	)
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	forgetStatements(ctx)
	if again := planWith(t, ctx, schema.LocaleSettings{}, notes(&schema.SEO{})...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}

	s = newStoreFor(t, schema.LocaleSettings{}, notes(&schema.SEO{}))
	got, err := s.Get(ctx, admin, "notes", n["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if got["seo_title"] != "Asparagus season" || got["seo_description"] != "What we cook in April." || got["seo_noindex"] != nil {
		t.Fatalf("after the plan = %v", got)
	}
}
