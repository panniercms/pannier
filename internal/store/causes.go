package store

import (
	"context"
	"slices"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// CauseTitles name what the causes of a record's versions refer to (ADR
// 0052), as people know them, for Activity and History to say.
type CauseTitles struct {
	// Releases are the titles of the releases the causes name, by ID, as
	// the releases are titled now. A release since deleted is left out.
	Releases map[string]string
	// Originals are the titles of the records the causes copy, by ID: the
	// ones that still exist and that the reader may open. A title the
	// reader may not see is "".
	Originals map[string]string
}

// CauseTitles returns what the causes of versions of collection refer to,
// as p may see them: the versions History returns.
func (s *Store) CauseTitles(ctx context.Context, p access.Principal, collection string, versions []version.Version) (CauseTitles, error) {
	c, fv, rule, err := s.allowHistory(ctx, p, collection)
	if err != nil {
		return CauseTitles{}, err
	}
	var within *db.Query
	if rule != nil {
		within = rule.where(db.Table(c.Name).Select("id"), c.Name)
	}
	causes := make([]version.Cause, len(versions))
	for i, v := range versions {
		causes[i] = v.Cause
	}
	return s.causeTitles(ctx, c, fv, within, causes)
}

// causeTitles reads the titles for causes of versions of c, read through
// fv, narrowed to the records within selects when it is not nil.
func (s *Store) causeTitles(ctx context.Context, c *schema.Collection, fv *fieldView, within *db.Query, causes []version.Cause) (CauseTitles, error) {
	out := CauseTitles{Releases: map[string]string{}, Originals: map[string]string{}}
	var releases, originals []string
	for _, cause := range causes {
		if cause.Release != "" && !slices.Contains(releases, cause.Release) {
			releases = append(releases, cause.Release)
		}
		if looksLikeUUID(cause.CopyOf) && !slices.Contains(originals, cause.CopyOf) {
			originals = append(originals, cause.CopyOf)
		}
	}
	if len(releases) > 0 && releasesReady(ctx) {
		var rows []struct {
			ID    string `db:"id"`
			Title string `db:"title"`
		}
		if err := db.Table(ReleaseTable).Select("id", "title").WhereIn("id", releases).GetInto(ctx, &rows); err != nil {
			return CauseTitles{}, err
		}
		for _, r := range rows {
			out.Releases[r.ID] = r.Title
		}
	}
	if len(originals) > 0 {
		columns := []string{"id"}
		title := c.Field(c.TitleField)
		shown := title != nil && title.HasColumn() && !fv.hides(title)
		if shown {
			columns = append(columns, title.Name)
		}
		q := db.Table(c.Name).Select(columns...).WhereIn("id", originals)
		if within != nil {
			q = q.WhereIn("id", within)
		}
		records, err := s.query(ctx, working(c), q)
		if err != nil {
			return CauseTitles{}, err
		}
		for _, r := range records {
			id, _ := r["id"].(string)
			text := ""
			if shown {
				v, _ := s.ValueIn(r[title.Name], "")
				text, _ = v.(string)
			}
			out.Originals[id] = text
		}
	}
	return out, nil
}
