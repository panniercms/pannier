package access

import (
	"reflect"
	"testing"
)

func TestFieldRulesState(t *testing.T) {
	rules := FieldRules{"sections": FieldReadOnly, "sections.note": FieldHidden, "slug": FieldReadOnly}
	for path, want := range map[string]FieldState{
		"slug": FieldReadOnly, "title": "", "sections": FieldReadOnly, "sections.note": FieldHidden,
		"sections.caption": FieldReadOnly, "body.quote.source": "",
	} {
		if got := rules.State(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if got := (FieldRules{"body": FieldHidden}).State("body.quote.source"); got != FieldHidden {
		t.Errorf("a hidden list hides its sub-fields: %q", got)
	}
}

func TestNormalizeFields(t *testing.T) {
	r := RoleDef{Name: "author", Fields: map[string]FieldRules{
		"articles": {"slug": FieldReadOnly, "notes": FieldHidden, "x": "write", "": FieldHidden},
		"*":        {"title": FieldHidden},
		"@media":   {"alt": FieldHidden},
		"pages":    {},
	}}.Normalize()
	want := map[string]FieldRules{"articles": {"slug": FieldReadOnly, "notes": FieldHidden}}
	if !reflect.DeepEqual(r.Fields, want) {
		t.Errorf("fields = %v", r.Fields)
	}
	public := RoleDef{Name: Public, Fields: map[string]FieldRules{"articles": {"slug": FieldReadOnly, "notes": FieldHidden}}}.Normalize()
	if !reflect.DeepEqual(public.Fields, map[string]FieldRules{"articles": {"notes": FieldHidden}}) {
		t.Errorf("Public keeps hidden rules only: %v", public.Fields)
	}
	if super := (RoleDef{Name: "boss", Super: true, Fields: want}).Normalize(); super.Fields != nil {
		t.Errorf("a super role has no rules: %v", super.Fields)
	}
}

func TestCoversWithFields(t *testing.T) {
	perms := map[string][]Action{"articles": {Read, Update}}
	open := RoleDef{Name: "a", Permissions: perms}
	locked := RoleDef{Name: "b", Permissions: perms, Fields: map[string]FieldRules{"articles": {"slug": FieldReadOnly}}}
	hidden := RoleDef{Name: "c", Permissions: perms, Fields: map[string]FieldRules{"articles": {"slug": FieldHidden}}}
	listHidden := RoleDef{Name: "d", Permissions: perms, Fields: map[string]FieldRules{"articles": {"sections": FieldHidden}}}
	subLocked := RoleDef{Name: "e", Permissions: perms, Fields: map[string]FieldRules{"articles": {"sections.note": FieldReadOnly}}}
	for _, tc := range []struct {
		r, other RoleDef
		want     bool
	}{
		{open, locked, true},
		{locked, open, false},
		{locked, hidden, true},
		{hidden, locked, false},
		{locked, locked, true},
		{subLocked, listHidden, true},
		{listHidden, subLocked, false},
		// A role that cannot touch the collection is not limited by it.
		{locked, RoleDef{Name: "f", Permissions: map[string][]Action{"pages": {Read}}}, false},
		{RoleDef{Name: "g", Permissions: map[string][]Action{"articles": {Read, Update}, "pages": {Read}}, Fields: locked.Fields},
			RoleDef{Name: "h", Permissions: map[string][]Action{"pages": {Read}}}, true},
		// Own grants reach the collection too (security review M3).
		{hidden, RoleDef{Name: "i", Permissions: map[string][]Action{"articles": {Own(Read)}}}, false},
		{hidden, RoleDef{Name: "j", Permissions: map[string][]Action{AllCollections: {Own(Update)}}}, false},
		{hidden, RoleDef{Name: "k", Permissions: map[string][]Action{"articles": {Own(Read)}}, Fields: hidden.Fields}, true},
	} {
		if got := tc.r.Covers(tc.other); got != tc.want {
			t.Errorf("%s covers %s: %v, want %v", tc.r.Name, tc.other.Name, got, tc.want)
		}
	}
}

func TestFieldsFor(t *testing.T) {
	author := RoleDef{Name: "author", Label: "Author", Permissions: map[string][]Action{"articles": {Read, Update}},
		Fields: map[string]FieldRules{"articles": {"cost": FieldHidden, "notes": FieldHidden, "slug": FieldReadOnly}}}
	public := PublicRole()
	public.Permissions = map[string][]Action{"articles": {Read}}
	public.Fields = map[string]FieldRules{"articles": {"notes": FieldHidden}}
	p := NewPolicy(append(DefaultRoles(), author, public)...)
	mary := Principal{Kind: User, ID: "1", Role: "author"}

	rules, label := p.FieldsFor(mary, "articles", false, false)
	if label != "Author" || !reflect.DeepEqual(rules, author.Fields["articles"]) {
		t.Errorf("drafts and history: %v %q", rules, label)
	}
	// Published: hidden only when Public hides it too; cost is shown (and
	// cannot be written in a read anyway).
	rules, _ = p.FieldsFor(mary, "articles", false, true)
	if want := (FieldRules{"cost": FieldReadOnly, "notes": FieldHidden, "slug": FieldReadOnly}); !reflect.DeepEqual(rules, want) {
		t.Errorf("published: %v", rules)
	}
	if rules, label := p.FieldsFor(GuestPrincipal(), "articles", true, true); label != "Public" || !reflect.DeepEqual(rules, public.Fields["articles"]) {
		t.Errorf("guest: %v %q", rules, label)
	}
	if rules, _ := p.FieldsFor(mary, "articles", true, true); !reflect.DeepEqual(rules, public.Fields["articles"]) {
		t.Errorf("via Public: %v", rules)
	}
	if rules, _ := p.FieldsFor(Principal{Kind: User, Role: Admin}, "articles", false, false); rules != nil {
		t.Errorf("admin: %v", rules)
	}
	if rules, _ := p.FieldsFor(SystemPrincipal("x"), "articles", false, false); rules != nil {
		t.Errorf("system: %v", rules)
	}
}
