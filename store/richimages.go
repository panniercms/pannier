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
func (s *Store) withImageFiles(ctx context.Context, c *schema.Collection, records []Record) error {
	if c == nil || len(records) == 0 || len(c.ImageFields()) == 0 {
		return nil
	}
	var images []richtext.Image
	add := func(v any) {
		if doc, ok := v.(*richtext.Node); ok {
			images = append(images, richtext.Images(doc)...)
		}
	}
	for _, r := range records {
		for _, f := range c.Fields {
			values := []any{r[f.Name]}
			if by, ok := r[f.Name].(ByLocale); ok {
				values = slices.Collect(maps.Values(by))
			}
			for _, v := range values {
				if f.Kind == schema.KindRichText && f.Images {
					add(v)
				}
				if f.IsList() {
					schema.WalkItems(f, v, f.Name, func(sf *schema.Field, item map[string]any, _, _ string) {
						if sf.Kind == schema.KindRichText && sf.Images {
							add(item[sf.Name])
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
	found, err := s.mediaSummaries(ctx, slices.Compact(ids), nil)
	if err != nil {
		return err
	}
	for _, img := range images {
		if file, ok := found[img.Media()]; ok {
			img.Node.Attrs["file"] = file
		} else {
			img.Node.Attrs["file"] = nil
		}
	}
	return nil
}
