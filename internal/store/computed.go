package store

import (
	"context"
	"slices"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// Computed keys (ADR 0033) are system keys a read works out instead of
// storing, such as a record's _url and _seo. They follow fields like the
// stored system keys: a read whose fields name one gets it, and a read
// without fields gets the keys the Computer gives by default. Only the
// records a read returns get them, not the records they expand to, and not
// the records a write returns: computing reads other data, which never
// happens inside a write.
//
// Records a read expands to get the keys a list gets by default, so an
// article's expanded author carries its _url, in the read's locale. Fields
// narrow them the same way: "author.name" leaves the author's _url out, and
// "author._url" asks for it. Old versions' expanded records get none.

// Computer works out computed keys. The root package provides the one for
// record URLs and search engine metadata.
type Computer interface {
	// Keys returns the computed keys records of c may have, and of those
	// the ones a read without fields gets: in a read of one record
	// (single), or of a page.
	Keys(c *schema.Collection, single bool) (all, byDefault []string)
	// Needs returns the fields computing key reads, which a read whose
	// fields leave them out still selects; all means every field.
	Needs(c *schema.Collection, key string) (fields []string, all bool)
	// Compute sets keys on the records of a read.
	Compute(ctx context.Context, in ComputeInput, records []Record) error
}

// ComputeInput describes the read that Computer.Compute finishes.
type ComputeInput struct {
	Collection *schema.Collection
	// Keys are the computed keys to set.
	Keys []string
	// Locale is the locale the records were read in: a locale's code, or
	// empty without locales.
	Locale string
	// Draft says the records are working copies.
	Draft bool
	// Principal is who the read is for. Computed keys that read other
	// records read them as Principal, so they show only what it may read.
	Principal access.Principal
}

// WithComputed makes reads add the computed keys that c works out.
func WithComputed(c Computer) Option {
	return func(s *Store) { s.computer = c }
}

// computedKeys returns the computed keys records of c may have: any of
// them at the top of a read, and in an expanded record (expanded) those a
// list gets by default.
func (s *Store) computedKeys(c *schema.Collection, expanded bool) []string {
	if s.computer == nil || c == nil {
		return nil
	}
	all, byDefault := s.computer.Keys(c, false)
	if expanded {
		return byDefault
	}
	return all
}

// planComputed decides which computed keys a read of sh's records sets,
// and those of the records it expands to, and adds to each shape the fields
// they need that its fields leave out. single says the read returns one
// record.
func (s *Store) planComputed(sh *shape, single bool) {
	if s.computer == nil || sh.src.view.all() {
		sh.computed = nil
		return
	}
	s.planShape(sh, single)
	for _, child := range sh.expand {
		if child.c != nil {
			s.planComputed(child, false)
		}
		for _, t := range child.targets {
			s.planComputed(t, false)
		}
	}
}

// planShape plans the computed keys of one shape's records.
func (s *Store) planShape(sh *shape, single bool) {
	if sh.fields == nil {
		_, sh.computed = s.computer.Keys(sh.c, single)
		return
	}
	for _, key := range sh.computed {
		needs, all := s.computer.Needs(sh.c, key)
		if all {
			needs = nil
			for _, f := range sh.c.Fields {
				needs = append(needs, f.Name)
			}
		}
		for _, name := range needs {
			if !sh.fields[name] {
				sh.fields[name] = true
				sh.extra = append(sh.extra, name)
			}
		}
	}
}

// compute sets the computed keys of a read on records, then removes the
// fields only they needed.
func (s *Store) compute(ctx context.Context, sh *shape, records []Record) error {
	if len(sh.computed) == 0 || len(records) == 0 {
		return nil
	}
	in := ComputeInput{Collection: sh.c, Keys: slices.Clone(sh.computed), Locale: s.viewCode(sh.src.view), Draft: !sh.src.published && sh.c.Drafts, Principal: sh.p}
	if len(s.reg.Locales()) == 0 {
		in.Locale = ""
	}
	if err := s.computer.Compute(ctx, in, records); err != nil {
		return err
	}
	for _, r := range records {
		for _, name := range sh.extra {
			delete(r, name)
		}
	}
	return nil
}
