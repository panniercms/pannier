package schema

import (
	"fmt"
	"slices"
)

// Registry holds every collection of an application. It is built once at
// startup and is read-only afterwards, so it is safe to share between
// goroutines.
type Registry struct {
	collections []*Collection
	// locales are the content locales, the default first in Config order
	// (ADR 0029); empty when the application has none.
	locales       []Locale
	defaultLocale string
}

// NewRegistry checks the collections and returns a registry holding them. It
// fails on the first invalid definition, naming the collection and field, so
// mistakes surface when the application starts rather than on first use.
func NewRegistry(collections ...*Collection) (*Registry, error) {
	return NewRegistryWith(LocaleSettings{}, collections...)
}

// NewRegistryWith is NewRegistry for an application with content locales
// (ADR 0029): it checks the locales, and the fields marked Localized
// against them.
func NewRegistryWith(locales LocaleSettings, collections ...*Collection) (*Registry, error) {
	r := &Registry{}
	if err := r.setLocales(locales); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	for _, c := range collections {
		if c == nil {
			return nil, fmt.Errorf("schema: nil collection")
		}
		if r.Collection(c.Name) != nil {
			return nil, fmt.Errorf("schema: collection %q is defined twice", c.Name)
		}
		if c.Name == MediaName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the media library uses that name", c.Name)
		}
		if c.Name == auditName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the activity log uses that name", c.Name)
		}
		if c.Name == submissionsName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the forms' submissions use that name", c.Name)
		}
		if c.Name == workflowsName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the review workflows use that name", c.Name)
		}
		if c.Name == releasesName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the releases use that name", c.Name)
		}
		if c.Name == webhooksName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the webhooks use that name", c.Name)
		}
		if c.Name == calendarsName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the calendar feeds use that name", c.Name)
		}
		if c.Name == seoName {
			return nil, fmt.Errorf("schema: a collection cannot be called %q; the search engine endpoints use that name", c.Name)
		}
		if err := c.check(); err != nil {
			return nil, fmt.Errorf("schema: %w", err)
		}
		if other := r.SiteSEO(); other != nil && c.SiteSEO != nil {
			return nil, fmt.Errorf("schema: collections %q and %q both have SiteSEO; the site's defaults live in one", other.Name, c.Name)
		}
		if err := r.checkLocalized(c); err != nil {
			return nil, fmt.Errorf("schema: %w", err)
		}
		r.collections = append(r.collections, c)
	}
	if err := checkBlockNames(r.collections); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	if err := r.fillLinkTargets(); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	for _, c := range r.collections {
		if err := r.checkReverse(c); err != nil {
			return nil, fmt.Errorf("schema: %w", err)
		}
		if err := r.checkViewTargets(c); err != nil {
			return nil, fmt.Errorf("schema: %w", err)
		}
		for _, f := range c.Fields {
			if (f.Kind == KindRelation || f.Kind == KindRelations) && r.Collection(f.Target) == nil {
				return nil, fmt.Errorf("schema: collection %q, field %q: target collection %q does not exist", c.Name, f.Name, f.Target)
			}
		}
		if err := r.checkSEOPath(c); err != nil {
			return nil, fmt.Errorf("schema: %w", err)
		}
		for _, it := range c.ItemFields() {
			if (it.Field.Kind == KindRelation || it.Field.Kind == KindRelations) && r.Collection(it.Field.Target) == nil {
				return nil, fmt.Errorf("schema: collection %q, field %q: target collection %q does not exist", c.Name, it.Path, it.Field.Target)
			}
		}
	}
	return r, nil
}

// fillLinkTargets gives link fields without Targets every collection but
// the data collections, whose records are not pages (ADR 0050), and checks
// the Targets of the others.
func (r *Registry) fillLinkTargets() error {
	all := make([]string, 0, len(r.collections))
	for _, c := range r.collections {
		if !c.IsData() {
			all = append(all, c.Name)
		}
	}
	for _, c := range r.collections {
		for _, it := range c.LinkFields() {
			f := it.Field
			if len(f.Targets) == 0 || f.defaultTargets {
				f.Targets, f.defaultTargets = slices.Clone(all), true
				continue
			}
			for _, name := range f.Targets {
				if r.Collection(name) == nil {
					return fmt.Errorf("collection %q, field %q: link target %q is not a collection", c.Name, it.Path, name)
				}
			}
		}
	}
	return nil
}

// RouteLinks narrows the link fields that name no Targets to the
// collections whose records are pages on the site (ADR 0040): routed, in
// registry order. With none routed they keep every collection, for a
// headless site that builds its URLs itself. The root package calls it
// once, at startup, before the registry is shared.
func (r *Registry) RouteLinks(routed func(name string) bool) {
	var names []string
	for _, c := range r.collections {
		if routed(c.Name) {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	for _, c := range r.collections {
		for _, it := range c.LinkFields() {
			if it.Field.defaultTargets {
				it.Field.Targets = slices.Clone(names)
			}
		}
	}
}

// LinksTo returns the link fields, across all collections and at every
// depth, that may point at target: a collection's name, or MediaName for
// the media library.
func (r *Registry) LinksTo(target string) []LinkReference {
	var out []LinkReference
	for _, c := range r.collections {
		for _, it := range c.LinkFields() {
			if target == MediaName && it.Field.AllowsLink(LinkMedia) ||
				target != MediaName && it.Field.AllowsLink(LinkRecord) && slices.Contains(it.Field.Targets, target) {
				out = append(out, LinkReference{Collection: c, ItemField: it})
			}
		}
	}
	return out
}

// LinkReference is a link field together with its collection.
type LinkReference struct {
	Collection *Collection
	ItemField
}

// Collection returns the collection with the given name, or nil.
func (r *Registry) Collection(name string) *Collection {
	for _, c := range r.collections {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Collections returns every collection in the order they were registered.
func (r *Registry) Collections() []*Collection {
	return slices.Clone(r.collections)
}

// ReferencesTo returns the relation fields, across all collections, that
// point at the named collection. Only top-level fields, whose values are in
// a column or link table named after them: fields inside the items of a
// group or blocks field are listed by Collection.ItemReferences.
func (r *Registry) ReferencesTo(target string) []Reference {
	var refs []Reference
	for _, c := range r.collections {
		for _, f := range c.Fields {
			if (f.Kind == KindRelation || f.Kind == KindRelations) && f.Target == target {
				refs = append(refs, Reference{Collection: c, Field: f})
			}
		}
	}
	return refs
}

// MediaName is the name the media library is served under, which no
// collection may use.
const MediaName = "media"

// auditName is the name the activity log is served under in the API
// (/api/v1/audit, ADR 0031), which no collection may use.
const auditName = "audit"

// submissionsName is the name the forms' submissions are served under
// (ADR 0034), which no collection may use: they are Pannier's own tables,
// not a collection.
const submissionsName = "submissions"

// workflowsName is the name the review workflows are served under in the
// API (/api/v1/workflows, ADR 0031), which no collection may use.
const workflowsName = "workflows"

// releasesName is the name the releases are served under in the API
// (/api/v1/releases, ADR 0031), which no collection may use.
const releasesName = "releases"

// webhooksName is the name the webhooks are served under in the API
// (/api/v1/webhooks, ADR 0045 phase 4), which no collection may use.
const webhooksName = "webhooks"

// MediaFields returns every top-level media field, with its collection.
// Media fields inside the items of a group or blocks field are listed by
// Collection.ItemReferences.
func (r *Registry) MediaFields() []Reference {
	var refs []Reference
	for _, c := range r.collections {
		for _, f := range c.Fields {
			if f.Kind == KindMedia {
				refs = append(refs, Reference{Collection: c, Field: f})
			}
		}
	}
	return refs
}

// Reference is a relation field together with the collection it belongs to.
type Reference struct {
	Collection *Collection
	Field      *Field
}
