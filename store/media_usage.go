package store

import (
	"context"
	"slices"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// mediaRefs names where rc's records may point at a media item: its
// top-level media fields, and the references table when it has media
// fields inside groups and blocks, images in rich text, or link fields that
// may point at a file.
func (s *Store) mediaRefs(rc *schema.Collection) ([]*schema.Field, bool) {
	var fields []*schema.Field
	for _, f := range rc.Fields {
		if f.Kind == schema.KindMedia {
			fields = append(fields, f)
		}
	}
	inItems := len(rc.ImageFields()) > 0 ||
		slices.ContainsFunc(rc.ItemReferences(), func(it schema.ItemField) bool { return it.Field.Kind == schema.KindMedia }) ||
		slices.ContainsFunc(rc.LinkFields(), func(it schema.ItemField) bool { return it.Field.AllowsLink(schema.LinkMedia) })
	return fields, inItems
}

// MediaUsedBy lists the records that use the media item id, as UsedByIn
// does for a record: up to limit of them, the most recently updated first,
// and how many there are in all. Only the records p may read count, so the
// total can be lower than what makes a delete refuse.
func (s *Store) MediaUsedBy(ctx context.Context, p access.Principal, id, locale string, limit int) (UsedBy, error) {
	if _, err := s.readMedia(ctx, p); err != nil {
		return UsedBy{Records: []Referrer{}}, err
	}
	if !looksLikeUUID(id) {
		return UsedBy{Records: []Referrer{}}, nil
	}
	return s.usedBy(ctx, p, access.Media, id, locale, limit, s.mediaRefs)
}

// MediaUseCounts returns, for each of the media item IDs that some record
// uses, how many records use it, counted as MediaUsedBy counts them. It
// costs a few queries per collection that can point at media, whatever the
// number of IDs, so a page of the library can show every count.
func (s *Store) MediaUseCounts(ctx context.Context, p access.Principal, ids []string) (map[string]int, error) {
	out := map[string]int{}
	if _, err := s.readMedia(ctx, p); err != nil {
		return out, err
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	if len(ids) == 0 {
		return out, nil
	}
	// The records that use each item, by collection and ID.
	users := map[string]map[string]bool{}
	add := func(media, collection, record string) {
		if users[media] == nil {
			users[media] = map[string]bool{}
		}
		users[media][collection+"\x00"+record] = true
	}
	for _, rc := range s.reg.Collections() {
		fields, inItems := s.mediaRefs(rc)
		if len(fields) == 0 && !inItems {
			continue
		}
		src, fv, ok, err := s.referrerSource(ctx, p, rc)
		if err != nil {
			return out, err
		}
		if !ok {
			continue
		}
		fields = slices.DeleteFunc(fields, func(f *schema.Field) bool { return !fv.usable(f) })
		// The IDs of the records the reader reaches, for the side tables.
		reached := func(q *db.Query) *db.Query {
			if src.rule == nil {
				return q
			}
			return q.WhereIn("record_id", src.rule.where(db.Table(src.table).Select("id"), src.table))
		}
		for _, f := range fields {
			var rows []struct {
				ID    string  `db:"id"`
				Media *string `db:"media"`
			}
			q := src.rule.where(db.Table(src.table), src.table).
				Select("id", f.Name+" as media").WhereIn(f.Name, ids)
			if err := q.GetInto(ctx, &rows); err != nil {
				return out, err
			}
			for _, r := range rows {
				if r.Media != nil {
					add(*r.Media, rc.Name, r.ID)
				}
			}
			if !f.Localized {
				continue
			}
			// In any other locale (ADR 0029).
			var side []struct {
				RecordID string  `db:"record_id"`
				Media    *string `db:"media"`
			}
			q = reached(db.Table(src.sideTable()).Select("record_id", f.Name+" as media").WhereIn(f.Name, ids))
			if err := q.GetInto(ctx, &side); err != nil {
				return out, err
			}
			for _, r := range side {
				if r.Media != nil {
					add(*r.Media, rc.Name, r.RecordID)
				}
			}
		}
		if !inItems {
			continue
		}
		var refs []struct {
			RecordID string `db:"record_id"`
			TargetID string `db:"target_id"`
		}
		q := reached(db.Table(ReferencesTable).Select("record_id", "target_id").
			WhereEq("collection", rc.Name).WhereEq("published", src.published).
			WhereEq("target", access.Media).WhereIn("target_id", ids))
		if err := q.GetInto(ctx, &refs); err != nil {
			return out, err
		}
		for _, r := range refs {
			add(r.TargetID, rc.Name, r.RecordID)
		}
	}
	for id, set := range users {
		out[id] = len(set)
	}
	return out, nil
}
