package store

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// GetPreview reads one record as Get does, with values laid over it before
// it is expanded and computed: a live preview of an editor's unsaved
// changes (ADR 0032). values are in the shape a write takes ({"title":
// "…", "author": "<id>"}), and only top-level fields of the collection
// apply. Each value is normalised as a write would; one that does not
// normalise yet, such as half a date, keeps its saved value and its field
// is listed in the second result. Nothing is written, no hook runs and no
// version is made.
//
// Read the working copy with ReadOptions.Draft for a collection with
// drafts. The answer has exactly the shape of the same Get, so a site sees
// what it already renders.
func (s *Store) GetPreview(ctx context.Context, p access.Principal, collection, id string, values map[string]any, opts ...ReadOptions) (Record, []string, error) {
	dec := s.decisions(p, len(opts) > 0 && opts[0].Draft)
	if len(opts) > 0 {
		view, err := s.viewOf(opts[0].Locale, !opts[0].NoFallback)
		if err != nil {
			return nil, nil, err
		}
		dec.view = view
		if !opts[0].Draft {
			if err := s.checkRelease(ctx, p, opts[0].Release); err != nil {
				return nil, nil, err
			}
			dec.release = opts[0].Release
		}
	}
	c, fv, err := s.allowWith(ctx, dec, collection)
	if err != nil {
		return nil, nil, err
	}
	src := dec.source(c)
	sh, err := s.planReadOptions(ctx, dec, src, fv, opts)
	if err != nil {
		return nil, nil, err
	}
	if !looksLikeUUID(id) {
		return nil, nil, ErrNotFound
	}
	if err := s.planAllReverse(ctx, dec, sh); err != nil {
		return nil, nil, err
	}
	s.planComputed(sh, true)

	normalized, skipped := previewValues(c, values, fv)
	all := src.view != nil && src.view.all()
	sh.overlay = func(records []Record) {
		for _, r := range records {
			for name, v := range normalized {
				if _, kept := r[name]; !kept {
					continue // Left out by Fields, or private.
				}
				if all && c.Field(name).Localized {
					continue // Every locale's values: the form holds one.
				}
				r[name] = v
			}
		}
	}

	records, err := s.fetch(ctx, sh, src.from().WhereEq("id", id).Limit(1))
	if err != nil {
		return nil, nil, err
	}
	if len(records) == 0 {
		return nil, nil, ErrNotFound
	}
	if err := s.resolveLinks(ctx, dec, sh, records); err != nil {
		return nil, nil, err
	}
	if err := s.compute(ctx, sh, records); err != nil {
		return nil, nil, err
	}
	if err := s.fillReverse(ctx, sh, records); err != nil {
		return nil, nil, err
	}
	s.fillDefaults(sh, records, len(opts) == 0 || !opts[0].NoFallback)
	return records[0], skipped, nil
}

// previewValues normalises the values a preview lays over a record, and
// lists the fields whose value does not normalise. Keys that are not
// top-level fields with a value of their own (system keys, reverse fields)
// are ignored, as are fields the reader's view hides or may not change
// (ADR 0043): a read-only value sent with a preview is not laid over.
func previewValues(c *schema.Collection, values map[string]any, fv *fieldView) (map[string]any, []string) {
	out := make(map[string]any, len(values))
	var skipped []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		f := c.Field(name)
		if f == nil || strings.HasPrefix(name, "_") || f.Kind == schema.KindReverse || fv.locks(name) {
			continue
		}
		v, err := f.Normalize(values[name])
		if err != nil {
			skipped = append(skipped, name)
			continue
		}
		if v == nil && (f.Kind == schema.KindRelations || f.Kind == schema.KindMultiSelect) {
			v = []string{} // As a read gives an empty list.
		}
		out[name] = v
	}
	return out, skipped
}
