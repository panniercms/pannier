package sitestrings

import (
	"testing"

	internalsitestrings "github.com/panniercms/pannier/internal/sitestrings"
	"github.com/panniercms/pannier/schema"
)

func TestCollectionHoldsTheStrings(t *testing.T) {
	c := Collection(String("read_more", "Read more"), String("footer", "Made with care.", Long))
	if c.Name != Name || !c.Single || !internalsitestrings.Provided(c) {
		t.Fatalf("Collection() = %+v, provided %v", c, internalsitestrings.Provided(c))
	}
	if f := c.Field("footer"); f.Kind != schema.KindLongText || !f.Localized || f.ReadDefault != "Made with care." {
		t.Errorf("footer = %+v", f)
	}
}

func TestAStringCannotBeRequired(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("String with schema.Required did not panic")
		}
	}()
	String("x", "X", schema.Required)
}
