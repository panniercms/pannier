package store

import "github.com/panniercms/pannier/schema"

// Read defaults (ADR 0040, site strings). A field with a ReadDefault reads
// as it while it has no value in the locale read, nor in any locale that
// one falls back to: the default sits at the end of the fallback chain.
// The record's _fallback names FallbackDefault for the field, in a
// collection with localized fields, so a reader can tell a written value
// from the developer's default.
//
// Only reads in one locale, with fallback, of the records a Get or List
// returns get defaults: a read of every locale (?locale=*) shows what is
// written in each, and a read with fallback off what is written in the
// locale; neither the records a read expands to nor the record a write
// returns get them.

// FallbackDefault is the value _fallback gives a field that reads as its
// ReadDefault.
const FallbackDefault = "default"

// fillDefaults gives the fields of records that have a ReadDefault and no
// value their default. fallback says the read falls back.
func (s *Store) fillDefaults(sh *shape, records []Record, fallback bool) {
	if sh == nil || sh.c == nil || !fallback || sh.src.view.all() {
		return
	}
	var fields []*schema.Field
	for _, f := range sh.c.Fields {
		if f.ReadDefault != nil {
			fields = append(fields, f)
		}
	}
	if len(fields) == 0 {
		return
	}
	for _, r := range records {
		for _, f := range fields {
			v, kept := r[f.Name]
			if !kept || (v != nil && v != "") {
				continue
			}
			r[f.Name] = f.ReadDefault
			// A record of a localized collection says where each value
			// came from; one without locales has no _fallback to say it in.
			if from, ok := r[FallbackKey].(map[string]string); ok {
				from[f.Name] = FallbackDefault
			}
		}
	}
}
