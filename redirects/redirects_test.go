package redirects

import (
	"context"
	"testing"

	internalredirects "github.com/panniercms/pannier/internal/redirects"
)

func TestCollectionIsKnownByItsName(t *testing.T) {
	c := Collection()
	if c.Name != Name || Name != internalredirects.Name || !internalredirects.Provided(c) {
		t.Errorf("Collection() = %q, provided %v; want %q, provided", c.Name, internalredirects.Provided(c), Name)
	}
	if internalredirects.AutoSkipped(context.Background()) || !internalredirects.AutoSkipped(WithoutAuto(context.Background())) {
		t.Error("WithoutAuto does not mark the context")
	}
}
