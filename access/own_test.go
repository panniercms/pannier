package access_test

import (
	"testing"

	"github.com/panniercms/pannier/access"
)

// Ownership is used on a collection while a role reaches some of its
// records only as their owner (ADR 0043): an own grant on it, or on every
// collection. A grant on every record, or none, does not count.
func TestOwnGranted(t *testing.T) {
	if p := access.NewPolicy(access.DefaultRoles()...); p.OwnGranted("articles") {
		t.Fatal("the default roles hold no own grants")
	}
	p := access.NewPolicy(append(access.DefaultRoles(),
		access.RoleDef{Name: "writer", Label: "Writer", Permissions: map[string][]access.Action{
			"articles": {access.Read, access.Create, access.Own(access.Update)},
			// The own form beside the action on every record adds nothing.
			"pages": {access.Update, access.Own(access.Update)},
		}},
	)...)
	for subject, want := range map[string]bool{"articles": true, "pages": false, "bookings": false, access.Media: false} {
		if got := p.OwnGranted(subject); got != want {
			t.Errorf("%s: got %v, want %v", subject, got, want)
		}
	}
	every := access.NewPolicy(access.RoleDef{Name: "helper", Label: "Helper", Permissions: map[string][]access.Action{
		access.AllCollections: {access.Read, access.Own(access.Delete)},
	}})
	if !every.OwnGranted("bookings") {
		t.Fatal("an own grant on every collection uses ownership on each")
	}
}
