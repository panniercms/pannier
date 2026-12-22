package store

import (
	"context"
	"maps"
	"slices"

	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// withImageFiles adds to each image in the rich text of records, a read of
// collection c, the media item it shows as the read-only attribute "file":
// the summary an expanded media field gives, or nil when the item is gone
// (ADR 0026). It costs one query for every image in every record. The
// stored documents hold only the item's ID, and Normalize drops "file", so
// a client may send a document back as it read it.
func (s *Store) withImageFiles(ctx context.Context, c *schema.Collection, records []Record, view ...*localeView) error {
	if c == nil || len(records) == 0 || len(c.ImageFields()) == 0 {
		return nil
	}
	// Each image, with the locale of the document it is in when the read
	// gives every locale's ("" otherwise).
	type placed struct {
		richtext.Image
		locale string
	}
	var images []placed
	add := func(v any, locale string) {
		if doc, ok := v.(*richtext.Node); ok {
			for _, img := range richtext.Images(doc) {
				images = append(images, placed{img, locale})
			}
		}
	}
	for _, r := range records {
		for _, f := range c.Fields {
			values := map[string]any{"": r[f.Name]}
			if by, ok := r[f.Name].(ByLocale); ok {
				values = by
			}
			for code, v := range values {
				if f.Kind == schema.KindRichText && f.Images {
					add(v, code)
				}
				if f.IsList() {
					schema.WalkItems(f, v, f.Name, func(sf *schema.Field, item map[string]any, _, _ string) {
						if sf.Kind == schema.KindRichText && sf.Images {
							add(item[sf.Name], code)
						}
					})
				}
			}
		}
	}
	if len(images) == 0 {
		return nil
	}
	ids := make([]string, 0, len(images))
	for _, img := range images {
		ids = append(ids, img.Media())
	}
	slices.Sort(ids)
	// An image without alt text of its own shows its file's, in the read's
	// locale; a decorative one (alt "") stays decorative in every locale.
	var v *localeView
	if len(view) > 0 {
		v = view[0]
	}
	found, err := s.mediaSummaries(ctx, slices.Compact(ids), nil, v)
	if err != nil {
		return err
	}
	for _, img := range images {
		file, ok := found[img.Media()]
		switch {
		case !ok:
			img.Node.Attrs["file"] = nil
		case v != nil && v.all():
			// A document is one language's, so its images' files have
			// that language's texts, as a read in it gives them.
			img.Node.Attrs["file"] = s.mediaTextsIn(file, img.locale)
		default:
			img.Node.Attrs["file"] = file
		}
	}
	return nil
}

// mediaTextsIn returns a copy of a summary read with schema.AllLocales
// whose alt text and caption are the locale's, along its fallback chain;
// the default locale's for "".
func (s *Store) mediaTextsIn(summary Record, locale string) Record {
	if locale == "" {
		locale = s.reg.DefaultLocale()
	}
	out := maps.Clone(summary)
	for _, key := range mediaTextKeys {
		byLocale, ok := summary[key].(ByLocale)
		if !ok {
			continue
		}
		out[key] = nil
		for _, code := range s.reg.Chain(locale, true) {
			if t := byLocale[code]; t != nil {
				out[key] = t
				break
			}
		}
	}
	return out
}
