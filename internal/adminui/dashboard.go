package adminui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The figures of the home page's widgets (ADR 0022, ADR 0047): how much was saved and published
// lately, what waits to be published, what is scheduled, what needs
// attention, who did the most, and the media library's size.
//
// Every figure is an aggregate query over tables Pannier already keeps (the
// versions, the working copies, the schedules and the media library), a
// handful per page whatever the number of records, on SQLite and
// PostgreSQL alike. Each one only counts what the user may see:
//   - activity and contributors come from the versions of the collections
//     whose history the user may read (preview for a collection with
//     drafts, read for any other), as the activity list does;
//   - the publishing pipeline, schedules and stale drafts only cover
//     collections with drafts that the user may preview;
//   - media figures need read access to the media library.
//
// Days are UTC days.

// dashboardRanges are the periods the activity chart offers, in days.
var dashboardRanges = []int{7, 30, 90}

const (
	defaultRange = 30
	// staleAfter is how long a draft may sit untouched before home says so.
	staleAfter = 30 * 24 * time.Hour
	// upcomingLimit is how many schedules "Coming up" lists, and how many
	// failed ones it lists above them.
	upcomingLimit = 5
	// contributorLimit is how many people "Top contributors" lists.
	contributorLimit = 5
)

// dashboardRange reads the chart's period from ?days=, one of
// dashboardRanges, defaulting to 30.
func dashboardRange(r *web.Request) int {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || !slices.Contains(dashboardRanges, days) {
		return defaultRange
	}
	return days
}

// dayExpr is the SQL for the UTC day of a timestamp column, as YYYY-MM-DD
// text. SQLite keeps timestamps as UTC text that starts with the day.
func dayExpr(ctx context.Context, column string) string {
	d := db.From(ctx).Dialect()
	if d == db.SQLite {
		return "substr(" + d.Quote(column) + ", 1, 10)"
	}
	return "to_char(" + d.Quote(column) + ", 'YYYY-MM-DD')"
}

func quote(ctx context.Context, name string) string {
	return db.From(ctx).Dialect().Quote(name)
}

// activitySeries counts saves (creates and edits) and publishes per day
// from since, one entry per day, the days without any included.
func activitySeries(ctx context.Context, subjects []string, since time.Time, days int) (map[string]any, error) {
	byDay := map[string][2]int{}
	if len(subjects) > 0 {
		var rows []struct {
			Day string `db:"day"`
			Op  string `db:"op"`
			N   int    `db:"n"`
		}
		day := dayExpr(ctx, "created_at")
		sql := fmt.Sprintf(
			"select %[1]s as day, op, count(*) as n from %[2]s"+
				" where subject in (?) and op in (?) and created_at >= ?"+
				" group by %[1]s, op",
			day, quote(ctx, version.Table))
		ops := []string{string(version.Created), string(version.Updated), string(version.Published)}
		if err := db.SelectInto(ctx, &rows, sql, db.In(subjects), db.In(ops), since); err != nil {
			return nil, fmt.Errorf("dashboard: activity: %w", err)
		}
		for _, r := range rows {
			counts := byDay[r.Day]
			if r.Op == string(version.Published) {
				counts[1] += r.N
			} else {
				counts[0] += r.N
			}
			byDay[r.Day] = counts
		}
	}
	series := make([]map[string]any, days)
	saves, publishes := 0, 0
	for i := range days {
		day := since.AddDate(0, 0, i).Format(time.DateOnly)
		counts := byDay[day]
		series[i] = map[string]any{"day": day, "saves": counts[0], "publishes": counts[1]}
		saves += counts[0]
		publishes += counts[1]
	}
	return map[string]any{"series": series, "saves": saves, "publishes": publishes}, nil
}

// topContributors are the people with the most saves since since.
func topContributors(ctx context.Context, subjects []string, since time.Time) ([]map[string]any, error) {
	out := []map[string]any{}
	if len(subjects) == 0 {
		return out, nil
	}
	var rows []struct {
		Name string `db:"actor_name"`
		Kind string `db:"actor_kind"`
		N    int    `db:"n"`
	}
	sql := fmt.Sprintf(
		"select actor_name, actor_kind, count(*) as n from %s"+
			" where subject in (?) and op in (?) and created_at >= ?"+
			" group by actor_kind, actor_name order by n desc, actor_name limit %d",
		quote(ctx, version.Table), contributorLimit)
	ops := []string{string(version.Created), string(version.Updated)}
	if err := db.SelectInto(ctx, &rows, sql, db.In(subjects), db.In(ops), since); err != nil {
		return nil, fmt.Errorf("dashboard: contributors: %w", err)
	}
	for _, r := range rows {
		out = append(out, map[string]any{"name": r.Name, "kind": r.Kind, "saves": r.N})
	}
	return out, nil
}

// pipeline counts, for each collection with drafts, its records that were
// never published (or were unpublished), those changed since they were
// published, those with a schedule waiting, and the drafts nobody touched
// for staleAfter. One query per collection, and one for every schedule.
func (h *Handlers) pipeline(ctx context.Context, collections []*schema.Collection, now time.Time, lb labeller) ([]map[string]any, error) {
	out := []map[string]any{}
	if len(collections) == 0 {
		return out, nil
	}
	scheduled := map[string]int{}
	var counts []struct {
		Subject string `db:"subject"`
		N       int    `db:"n"`
	}
	names := make([]string, len(collections))
	for i, c := range collections {
		names[i] = c.Name
	}
	err := db.SelectInto(ctx, &counts, fmt.Sprintf(
		"select subject, count(distinct subject_id) as n from %s where subject in (?) and failed_at is null group by subject",
		quote(ctx, store.ScheduleTable)), db.In(names))
	if err != nil {
		return nil, fmt.Errorf("dashboard: schedules: %w", err)
	}
	for _, c := range counts {
		scheduled[c.Subject] = c.N
	}

	published := quote(ctx, store.PublishedVersionKey)
	for _, c := range collections {
		// A record is changed when a save came after the one it published.
		sql := fmt.Sprintf(
			"select"+
				" coalesce(sum(case when w.%[1]s is null then 1 else 0 end), 0) as drafts,"+
				" coalesce(sum(case when w.%[1]s is null and w.updated_at < ? then 1 else 0 end), 0) as stale,"+
				" coalesce(sum(case when w.%[1]s is not null and exists ("+
				"select 1 from %[2]s v where v.subject = ? and v.subject_id = w.id and v.op in (?) and v.number > w.%[1]s"+
				") then 1 else 0 end), 0) as changed"+
				" from %[3]s w",
			published, quote(ctx, version.Table), quote(ctx, c.Name))
		var row struct {
			Drafts  int `db:"drafts"`
			Stale   int `db:"stale"`
			Changed int `db:"changed"`
		}
		saves := []string{string(version.Created), string(version.Updated)}
		if err := db.SelectOneInto(ctx, &row, sql, now.Add(-staleAfter), c.Name, db.In(saves)); err != nil {
			return nil, fmt.Errorf("dashboard: pipeline of %s: %w", c.Name, err)
		}
		out = append(out, map[string]any{
			"collection": c.Name, "label": lb.plural(c), "singular": lb.singular(c), "single": c.Single,
			"drafts": row.Drafts, "changed": row.Changed, "scheduled": scheduled[c.Name], "stale": row.Stale,
		})
	}
	return out, nil
}

// schedules returns the next schedules due, soonest first, and the ones
// that failed, latest first, with the titles of their records.
func (h *Handlers) schedules(ctx context.Context, p access.Principal, collections []*schema.Collection, lb labeller) (upcoming, failed []map[string]any, err error) {
	upcoming, failed = []map[string]any{}, []map[string]any{}
	if len(collections) == 0 {
		return upcoming, failed, nil
	}
	names := make([]string, len(collections))
	for i, c := range collections {
		names[i] = c.Name
	}
	type row struct {
		Subject   string     `db:"subject"`
		SubjectID string     `db:"subject_id"`
		Action    string     `db:"action"`
		RunAt     time.Time  `db:"run_at"`
		ActorName string     `db:"actor_name"`
		ActorKind string     `db:"actor_kind"`
		FailedAt  *time.Time `db:"failed_at"`
		Error     *string    `db:"error"`
		ErrorText *string    `db:"error_text"`
	}
	columns := "subject, subject_id, action, run_at, actor_name, actor_kind, failed_at, error, error_text"
	var next, broken []row
	err = db.SelectInto(ctx, &next, fmt.Sprintf(
		"select %s from %s where subject in (?) and failed_at is null order by run_at, subject, subject_id limit %d",
		columns, quote(ctx, store.ScheduleTable), upcomingLimit), db.In(names))
	if err != nil {
		return nil, nil, fmt.Errorf("dashboard: upcoming: %w", err)
	}
	err = db.SelectInto(ctx, &broken, fmt.Sprintf(
		"select %s from %s where subject in (?) and failed_at is not null order by failed_at desc, subject, subject_id limit %d",
		columns, quote(ctx, store.ScheduleTable), upcomingLimit), db.In(names))
	if err != nil {
		return nil, nil, fmt.Errorf("dashboard: failed schedules: %w", err)
	}

	// The titles, one query per collection that has any.
	ids := map[string][]string{}
	for _, r := range slices.Concat(next, broken) {
		ids[r.Subject] = append(ids[r.Subject], r.SubjectID)
	}
	titles := map[string]any{}
	for name, list := range ids {
		c := h.Store.Registry().Collection(name)
		if c == nil || c.TitleField == "" {
			continue
		}
		// A private title stays hidden from someone who reads the
		// collection only through the Public role.
		if f := c.Field(c.TitleField); f.Private && store.HidesPrivate(p, h.Store.Can(ctx, p, access.Read, c.Name)) {
			continue
		}
		var rows []struct {
			ID    string `db:"id"`
			Title any    `db:"title"`
		}
		sql := fmt.Sprintf("select id, %s as title from %s where id in (?)", quote(ctx, c.TitleField), quote(ctx, c.Name))
		if err := db.SelectInto(ctx, &rows, sql, db.In(list)); err != nil {
			return nil, nil, fmt.Errorf("dashboard: titles of %s: %w", name, err)
		}
		var untitled []string
		for _, r := range rows {
			if b, ok := r.Title.([]byte); ok {
				r.Title = string(b)
			}
			titles[name+":"+r.ID] = r.Title
			if r.Title == nil || r.Title == "" {
				untitled = append(untitled, r.ID)
			}
		}
		// A record without a title in the default locale shows its title
		// in another one (ADR 0029).
		if f := c.Field(c.TitleField); f.Localized && len(untitled) > 0 {
			var others []struct {
				ID     string `db:"record_id"`
				Locale string `db:"locale"`
				Title  any    `db:"title"`
			}
			sql := fmt.Sprintf("select record_id, locale, %s as title from %s where record_id in (?) and %[1]s is not null",
				quote(ctx, c.TitleField), quote(ctx, schema.LocalesTable(c)))
			if err := db.SelectInto(ctx, &others, sql, db.In(untitled)); err != nil {
				return nil, nil, fmt.Errorf("dashboard: titles of %s in other locales: %w", name, err)
			}
			byRecord := map[string]map[string]any{}
			for _, o := range others {
				if b, ok := o.Title.([]byte); ok {
					o.Title = string(b)
				}
				if byRecord[o.ID] == nil {
					byRecord[o.ID] = map[string]any{}
				}
				byRecord[o.ID][o.Locale] = o.Title
			}
			for id, values := range byRecord {
				titles[name+":"+id], _ = h.Store.ValueIn(values, "")
			}
		}
	}

	entry := func(r row) map[string]any {
		c := h.Store.Registry().Collection(r.Subject)
		label := r.Subject
		if c != nil {
			label = lb.plural(c)
		}
		e := map[string]any{
			"collection": r.Subject, "collectionLabel": label, "id": r.SubjectID, "title": titles[r.Subject+":"+r.SubjectID],
			"action": r.Action, "at": r.RunAt.UTC(), "actor": strings.TrimSpace(r.ActorName), "actorKind": r.ActorKind,
		}
		if r.FailedAt != nil {
			e["failedAt"] = r.FailedAt.UTC()
		}
		if r.Error != nil {
			e["error"] = *r.Error
		}
		if m, ok := store.ScheduleReason(r.ErrorText); ok && lb.langs != nil {
			e["error"] = lb.message(m)
		}
		return e
	}
	for _, r := range next {
		upcoming = append(upcoming, entry(r))
	}
	for _, r := range broken {
		failed = append(failed, entry(r))
	}
	return upcoming, failed, nil
}

// mediaFigures counts the media library's files, the bytes they take, and
// its images without alternative text.
func mediaFigures(ctx context.Context) (map[string]any, error) {
	var row struct {
		Files      int   `db:"files"`
		Bytes      int64 `db:"bytes"`
		MissingAlt int   `db:"missing_alt"`
	}
	sql := fmt.Sprintf(
		"select count(*) as files, coalesce(sum(size), 0) as bytes,"+
			" coalesce(sum(case when mime_type like 'image/%%' and (alt is null or alt = '') then 1 else 0 end), 0) as missing_alt"+
			" from %s", quote(ctx, store.MediaTable))
	if err := db.SelectOneInto(ctx, &row, sql); err != nil {
		return nil, fmt.Errorf("dashboard: media: %w", err)
	}
	return map[string]any{"files": row.Files, "bytes": row.Bytes, "missingAlt": row.MissingAlt}, nil
}
