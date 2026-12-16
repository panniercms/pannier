package store

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/schema"
)

// Sitemaps (ADR 0033) list a collection's published records in ID order,
// in files of a fixed number of records. A file starts after an ID rather
// than at a page number: IDs are UUIDv7, so in creation order, and a new
// record changes only the last file. These queries find the records and
// the files; the root package turns them into XML.
//
// A record is listed when it is published (a collection with drafts is
// read from its published copies) and its seo_noindex is not set. A
// seo_noindex the application declared localized differs per locale, so
// it is left to the caller.

// SitemapItem is a record a sitemap lists.
type SitemapItem struct {
	ID string
	// LastMod is when what visitors see last changed: when the record was
	// last published in a collection with drafts, else last saved.
	LastMod time.Time
}

// SitemapFile is one file of a collection's sitemap.
type SitemapFile struct {
	// After is the ID the file starts after, or "" for the first file.
	After string
	// Count is how many records it holds.
	Count int
	// LastMod is the latest of its records' LastMod.
	LastMod time.Time
}

// sitemapSource returns the query of c's records a sitemap lists, and the
// column of their LastMod, when p may read c.
func (s *Store) sitemapSource(ctx context.Context, p access.Principal, collection string) (*db.Query, string, error) {
	c, err := s.allow(ctx, p, access.Read, collection)
	if err != nil {
		return nil, "", err
	}
	src := readSource(c, false)
	lastmod := "updated_at"
	if src.published {
		lastmod = publishedAtColumn
	}
	q := db.Table(src.table)
	if f := c.Field(schema.SEONoIndex); c.SEO != nil && f != nil && f.Kind == schema.KindBoolean && !f.Localized {
		q = q.WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereNull(schema.SEONoIndex).OrWhereEq(schema.SEONoIndex, false)
		})
	}
	return q, lastmod, nil
}

// SitemapFiles splits the records of collection a sitemap lists into files
// of size records, in one query.
func (s *Store) SitemapFiles(ctx context.Context, p access.Principal, collection string, size int) ([]SitemapFile, error) {
	if size < 1 {
		return nil, fmt.Errorf("store: a sitemap file holds at least one record, not %d", size)
	}
	q, lastmod, err := s.sitemapSource(ctx, p, collection)
	if err != nil {
		return nil, err
	}
	// Number the records in ID order, with the ID before each; a file
	// starts at every size-th record, after the one before it.
	numbered := q.Select("id").SelectRaw(quoteName(lastmod) + " as lastmod").
		SelectRaw("row_number() over (order by id) as rn").
		SelectRaw("lag(id) over (order by id) as prev")
	files := db.TableSub(numbered, "t").Select("prev").
		SelectRaw("rn").
		SelectRaw("count(*) over (partition by (rn - 1) / ?) as n", size).
		SelectRaw("max(lastmod) over (partition by (rn - 1) / ?) as lastmod", size)
	var rows []struct {
		Prev    *string `db:"prev"`
		N       int64   `db:"n"`
		LastMod any     `db:"lastmod"`
	}
	err = db.TableSub(files, "f").Select("prev", "n", "lastmod").
		WhereRaw("(rn - 1) % ? = 0", size).OrderBy("rn").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]SitemapFile, len(rows))
	for i, row := range rows {
		out[i] = SitemapFile{Count: int(row.N), LastMod: anyTime(row.LastMod)}
		if row.Prev != nil && i > 0 {
			out[i].After = *row.Prev
		}
	}
	return out, nil
}

// SitemapRange returns how many records the file of size records that
// starts after the ID after holds, and the latest of their LastMod: what
// a file's ETag is made from.
func (s *Store) SitemapRange(ctx context.Context, p access.Principal, collection, after string, size int) (int, time.Time, error) {
	q, lastmod, err := s.sitemapRange(ctx, p, collection, after, size)
	if err != nil {
		return 0, time.Time{}, err
	}
	var row struct {
		N       int64 `db:"n"`
		LastMod any   `db:"lastmod"`
	}
	err = db.TableSub(q.Select("id").SelectRaw(quoteName(lastmod)+" as lastmod"), "r").
		SelectRaw("count(*) as n").SelectRaw("max(lastmod) as lastmod").FirstInto(ctx, &row)
	if err != nil {
		return 0, time.Time{}, err
	}
	return int(row.N), anyTime(row.LastMod), nil
}

// SitemapItems returns up to limit of the records a sitemap of collection
// lists, in ID order, starting after the ID after ("" for the first).
func (s *Store) SitemapItems(ctx context.Context, p access.Principal, collection, after string, limit int) ([]SitemapItem, error) {
	q, lastmod, err := s.sitemapRange(ctx, p, collection, after, limit)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID      string `db:"id"`
		LastMod any    `db:"lastmod"`
	}
	if err := q.Select("id").SelectRaw(quoteName(lastmod)+" as lastmod").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]SitemapItem, len(rows))
	for i, row := range rows {
		out[i] = SitemapItem{ID: row.ID, LastMod: anyTime(row.LastMod)}
	}
	return out, nil
}

// sitemapRange returns the query of the first limit records a sitemap
// lists after the ID after.
func (s *Store) sitemapRange(ctx context.Context, p access.Principal, collection, after string, limit int) (*db.Query, string, error) {
	q, lastmod, err := s.sitemapSource(ctx, p, collection)
	if err != nil {
		return nil, "", err
	}
	if after != "" {
		if !looksLikeUUID(after) {
			return nil, "", &InvalidError{Errors: invalid("after", "Give the ID of a record, as the sitemap's links do.")}
		}
		q = q.WhereGt("id", after)
	}
	return q.OrderBy("id").Limit(max(limit, 1)), lastmod, nil
}

// quoteName quotes a column name for SQL that both databases read.
func quoteName(name string) string { return `"` + name + `"` }

// anyTime reads a time a driver returned for an expression, which SQLite
// gives as text.
func anyTime(v any) time.Time {
	switch v := v.(type) {
	case time.Time:
		return v.UTC()
	case *time.Time:
		if v != nil {
			return v.UTC()
		}
	case string:
		if t, ok := parseStoredTime(v); ok {
			return t.UTC()
		}
	case []byte:
		if t, ok := parseStoredTime(string(v)); ok {
			return t.UTC()
		}
	}
	return time.Time{}
}
