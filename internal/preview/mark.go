package preview

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/panniercms/pannier/internal/brand"
)

// Attribute marks an element of a previewed page as showing a field, for
// click-to-edit (ADR 0032, phase 2):
//
//	<h1 data-pannier="articles:0193…#title">
//	<section data-pannier="pages:0194…#sections.b7Kq2mXa">
//
// Its value is a Mark.
const Attribute = "data-" + brand.Slug

var (
	markCollection = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	markID         = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// A path's parts are field names (snake_case) and item keys
	// (schema's keyPattern).
	markPart = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Mark returns the value of Attribute for the field at path in a record:
// "collection:id#path", the path's parts joined with dots. An item of a
// group or blocks field is named by its _key, never its position, so a mark
// survives reordering: sections.b7Kq2mXa.heading.
func Mark(collection, id string, path []string) (string, error) {
	if !markCollection.MatchString(collection) {
		return "", fmt.Errorf("%q is not a collection name", collection)
	}
	if !markID.MatchString(id) {
		return "", fmt.Errorf("%q is not a record ID", id)
	}
	if len(path) == 0 {
		return "", errors.New("name the field the element shows")
	}
	for _, p := range path {
		if !markPart.MatchString(p) {
			return "", fmt.Errorf("%q is not a field name or an item's _key", p)
		}
	}
	return collection + ":" + id + "#" + strings.Join(path, "."), nil
}
