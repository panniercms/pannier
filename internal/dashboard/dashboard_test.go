package dashboard

import (
	"context"
	"testing"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
)

func load(context.Context, access.Principal, Settings) (any, error) { return nil, nil }

func TestRegisterRefusesBadWidgets(t *testing.T) {
	r := &Registry{}
	ok := Widget{ID: "notes", Sizes: []Size{Small}, Size: Small, Load: load}
	if err := r.Register(ok); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(Widget{ID: "shop.orders", Sizes: []Size{Small}, Size: Small, Load: load}); err != nil {
		t.Errorf("an application's prefixed ID: %v", err)
	}
	for name, w := range map[string]Widget{
		"taken":          ok,
		"bad ID":         {ID: "Notes", Sizes: []Size{Small}, Size: Small, Load: load},
		"no sizes":       {ID: "a", Size: Small, Load: load},
		"default absent": {ID: "b", Sizes: []Size{Wide}, Size: Small, Load: load},
		"unknown size":   {ID: "c", Sizes: []Size{"huge"}, Size: "huge", Load: load},
		"no load":        {ID: "d", Sizes: []Size{Small}, Size: Small},
	} {
		if err := r.Register(w); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
}

func TestResolveDropsWhatCannotBeShown(t *testing.T) {
	r := &Registry{}
	r.MustRegister(Widget{ID: "open", Sizes: []Size{Small, Wide}, Size: Wide, Load: load})
	r.MustRegister(Widget{ID: "secret", Sizes: []Size{Small}, Size: Small, Load: load,
		Allowed: func(_ context.Context, p access.Principal, _ Settings) bool { return p.Role == access.Admin }})
	r.MustRegister(Widget{ID: "note", Sizes: []Size{Small}, Size: Small, Load: load, Multiple: true,
		Settings: []Setting{{Name: "text", Kind: Text, Required: true, MaxLength: 5, Label: i18n.M("x")}}})

	in := Layout{Version: Version, Widgets: []Placement{
		{ID: "a", Widget: "open", Size: "huge"},
		{ID: "b", Widget: "open", Size: Small},
		{ID: "c", Widget: "secret", Size: Small},
		{ID: "d", Widget: "retired", Size: Small},
		{ID: "e", Widget: "note", Size: Small, Settings: Settings{"text": "hi"}},
		{ID: "f", Widget: "note", Size: Small, Settings: Settings{"text": "far too long"}},
		{ID: "e", Widget: "note", Size: Small, Settings: Settings{"text": "dup"}},
	}}
	got := r.Resolve(context.Background(), access.Principal{Kind: access.User, Role: access.Editor}, in)
	if len(got.Widgets) != 2 || got.Widgets[0].Size != Wide || got.Widgets[1].ID != "e" {
		t.Errorf("resolved for an editor: %+v", got.Widgets)
	}
	got = r.Resolve(context.Background(), access.Principal{Kind: access.User, Role: access.Admin}, in)
	if len(got.Widgets) != 3 || got.Widgets[1].Widget != "secret" {
		t.Errorf("resolved for an admin: %+v", got.Widgets)
	}
	if _, ok := migrate(Layout{Version: 99}); ok {
		t.Error("a layout from a newer Pannier was read")
	}
}
