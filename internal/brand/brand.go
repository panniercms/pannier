// Package brand holds the product name and the identifiers derived from it.
//
// Every user-facing name, table prefix, command prefix and token prefix comes
// from these constants. The Go module path is the one thing that cannot live
// here; see docs/adr/0013-name-in-one-place.md and
// docs/adr/0051-the-product-is-called-pannier.md.
package brand

const (
	// Name is the product name shown to people.
	Name = "Pannier"

	// Slug is the lower-case identifier used for command names
	// (pannier:migrate), view and asset namespaces, and route names.
	Slug = "pannier"

	// TablePrefix starts the name of every table Pannier owns, so its system
	// tables never collide with an application's own tables or collections.
	TablePrefix = "pannier_"

	// TokenPrefix starts every API token, so secret scanners can recognise a
	// leaked token. The digit after it is the token format version.
	TokenPrefix = "pannier_1_"
)

// Table returns the name of one of Pannier's own tables, such as
// pannier_versions.
func Table(name string) string {
	return TablePrefix + name
}
