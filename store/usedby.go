package store

import (
	"context"
	"slices"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// Referrer is a record whose relations point at another record.
type Referrer struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	// Title is the value of its collection's title field, or nil when that
	// field is private and hidden from the caller.
	Title any `json:"title"`
}

// UsedBy is what points at a record: up to a limit of the referring
// records, and how many there are in all.
type UsedBy struct {
	Records []Referrer `json:"records"`
	Total   int        `json:"total"`
}

// UsedBy lists the records whose relations point at the record id of
// collection: through relation columns, link tables and, inside the items
// of groups and blocks and in link fields (ADR 0040), the references table. These are what make a delete
// refuse (Store.Delete). It returns at most limit records, the most
// recently updated first, and the total.
//
// Only collections the principal may read count. Of a collection with
// drafts, the working copies count when the principal may preview it, as
// in the delete check; otherwise the published copies, which are what the
// principal can open. It costs one count, and one read when there is
// anything to show, per referring collection.
//
// A localized title is the default locale's, or another locale's when the
// record has none there (Store.ValueIn); UsedByIn names the locale.
func (s *Store) UsedBy(ctx context.Context, p access.Principal, collection, id string, limit int) (UsedBy, error) {
	return s.UsedByIn(ctx, p, collection, id, "", limit)
}

// UsedByIn is UsedBy with the referring records' titles in locale, as
// Store.ValueIn picks them (ADR 0029).
func (s *Store) UsedByIn(ctx context.Context, p access.Principal, collection, id, locale string, limit int) (UsedBy, error) {
	out := UsedBy{Records: []Referrer{}}
	c := s.reg.Collection(collection)
	if c == nil {
		return out, ErrUnknownCollection
	}
	d, rule, err := s.reach(ctx, p, access.Read, collection)
	if err != nil {
		return out, err
	}
	if !d.Allowed {
		return out, &DeniedError{Decision: d}
	}
	if !looksLikeUUID(id) {
		return out, nil
	}
	// Someone else's record, for a role that reads only its own (ADR 0043).
	if err := s.reachesRecord(ctx, c, rule, id); err != nil {
		return out, err
	}
	return s.usedBy(ctx, p, c.Name, id, locale, limit, func(rc *schema.Collection) ([]*schema.Field, bool) {
		var fields []*schema.Field
		for _, ref := range s.reg.ReferencesTo(c.Name) {
			if ref.Collection == rc {
				fields = append(fields, ref.Field)
			}
		}
		inItems := false
		for _, it := range rc.ItemReferences() {
			if it.Field.Kind != schema.KindMedia && it.Field.Target == c.Name {
				inItems = true
			}
		}
		for _, l := range s.reg.LinksTo(c.Name) {
			// Links count as references (ADR 0040).
			inItems = inItems || l.Collection == rc
		}
		return fields, inItems
	})
}

// usedBy finds the records that point at id of target, collection by
// collection: through the fields refs names, and through the references
// table when it reports items (or links) that may point there.
func (s *Store) usedBy(ctx context.Context, p access.Principal, target, id, locale string, limit int,
	refs func(rc *schema.Collection) (fields []*schema.Field, inItems bool),
) (UsedBy, error) {
	out := UsedBy{Records: []Referrer{}}
	for _, rc := range s.reg.Collections() {
		fields, inItems := refs(rc)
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
		// A field the reader cannot see does not count (ADR 0043).
		fields = slices.DeleteFunc(fields, func(f *schema.Field) bool { return !fv.usable(f) })
		if len(fields) == 0 && !inItems {
			continue
		}
		// Only the referring records the reader reaches count (ADR 0043).
		q := src.rule.where(db.Table(src.table), src.table).WhereGroup(func(q *db.Query) *db.Query {
			for _, f := range fields {
				switch {
				case f.Localized && !f.HasColumn():
					// In any locale (ADR 0029).
					side := db.Table(src.sideLink(f)).Select("record_id").WhereEq("target_id", id)
					q = q.OrWhereGroup(func(q *db.Query) *db.Query { return q.WhereIn("id", side) })
				case f.Localized:
					side := db.Table(src.sideTable()).Select("record_id").WhereEq(f.Name, id)
					q = q.OrWhereGroup(func(q *db.Query) *db.Query { return q.WhereIn("id", side) })
				}
				if f.HasColumn() {
					q = q.OrWhereEq(f.Name, id)
					continue
				}
				link := db.Table(src.link(f)).Select("record_id").WhereEq("target_id", id)
				q = q.OrWhereGroup(func(q *db.Query) *db.Query { return q.WhereIn("id", link) })
			}
			if inItems {
				refs := db.Table(ReferencesTable).Select("record_id").WhereEq("collection", rc.Name).
					WhereEq("published", src.published).WhereEq("target", target).WhereEq("target_id", id)
				q = q.OrWhereGroup(func(q *db.Query) *db.Query { return q.WhereIn("id", refs) })
			}
			return q
		})
		n, err := q.Count(ctx)
		if err != nil {
			return out, err
		}
		out.Total += n
		room := limit - len(out.Records)
		if n == 0 || room <= 0 {
			continue
		}
		keep := map[string]bool{}
		title := rc.Field(rc.TitleField)
		if title != nil && fv.usable(title) {
			keep[title.Name] = true
		}
		rows, err := s.queryFields(ctx, src, q.OrderByDesc("updated_at").OrderBy("id").Limit(room), keep)
		if err != nil {
			return out, err
		}
		var side sideRows
		if keep[rc.TitleField] && title.Localized {
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r["id"].(string)
			}
			if side, err = s.loadSide(ctx, src, ids); err != nil {
				return out, err
			}
		}
		for _, r := range rows {
			ref := Referrer{Collection: rc.Name, ID: r["id"].(string)}
			if keep[rc.TitleField] {
				ref.Title = r[rc.TitleField]
				if title.Localized {
					ref.Title, _ = s.ValueIn(s.byLocale(title, r[rc.TitleField], side[ref.ID]), locale)
				}
			}
			out.Records = append(out.Records, ref)
		}
	}
	return out, nil
}

// referrerSource returns which copies of c count as pointing somewhere for
// p, and p's field view of them; ok is false when p may not read c at all.
func (s *Store) referrerSource(ctx context.Context, p access.Principal, c *schema.Collection) (source, *fieldView, bool, error) {
	if c.Drafts {
		d, rule, err := s.reach(ctx, p, access.Preview, c.Name)
		if err != nil {
			return source{}, nil, false, err
		}
		if d.Allowed {
			fv, err := s.viewOfDecision(ctx, p, d, c, false)
			return working(c).reaching(rule), fv, err == nil, err
		}
	}
	d, rule, err := s.reach(ctx, p, access.Read, c.Name)
	if err != nil || !d.Allowed {
		return source{}, nil, false, err
	}
	fv, err := s.viewOfDecision(ctx, p, d, c, true)
	return readSource(c, false).reaching(rule), fv, err == nil, err
}
