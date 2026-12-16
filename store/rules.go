package store

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	pannierschema "github.com/panniercms/pannier/schema"
)

// HiddenCount is how many records of a collection hold values that their
// rules hide (ADR 0041): values kept from before a rule was added, which
// the next save of each record clears.
type HiddenCount struct {
	Collection string
	// Records is the number of records with at least one such value.
	Records int
	// Fields counts the records per field, by top-level field name (a
	// value inside a list counts for its list).
	Fields map[string]int
}

// HiddenValueCounts counts, for every collection with rules, the working
// copies that hold values their rules hide, in the default locale. Clearing
// them is not automatic: it would write a version per record that nobody
// asked for. pannier:migrate --dry-run and pannier:doctor report the counts.
// Fields whose column does not exist yet (a migration not applied) are read
// as empty.
func (s *Store) HiddenValueCounts(ctx context.Context) ([]HiddenCount, error) {
	var out []HiddenCount
	for _, c := range s.reg.Collections() {
		if !hasAnyRule(c) {
			continue
		}
		exists, err := schema.HasTable(ctx, c.Name)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		columns, err := schema.Columns(ctx, c.Name)
		if err != nil {
			return nil, err
		}
		have := map[string]bool{}
		for _, col := range columns {
			have[col.Name] = true
		}
		keep := map[string]bool{}
		for _, f := range c.Fields {
			if f.HasColumn() && have[f.Name] {
				keep[f.Name] = true
			}
			if !f.HasColumn() {
				if ok, err := schema.HasTable(ctx, pannierschema.LinkTable(c, f)); err != nil {
					return nil, err
				} else if ok {
					keep[f.Name] = true
				}
			}
		}
		count := HiddenCount{Collection: c.Name, Fields: map[string]int{}}
		after := ""
		for {
			q := db.Table(c.Name).OrderBy("id").Limit(500)
			if after != "" {
				q = q.WhereGt("id", after)
			}
			records, err := s.queryFields(ctx, working(c), q, keep)
			if err != nil {
				return nil, err
			}
			for _, r := range records {
				after = r["id"].(string)
				paths := c.HiddenValues(r)
				if len(paths) == 0 {
					continue
				}
				count.Records++
				seen := map[string]bool{}
				for _, p := range paths {
					name := topName(p)
					if !seen[name] {
						seen[name] = true
						count.Fields[name]++
					}
				}
			}
			if len(records) < 500 {
				break
			}
		}
		if count.Records > 0 {
			out = append(out, count)
		}
	}
	return out, nil
}

// hasAnyRule reports whether c has a field or sub-field with When.
func hasAnyRule(c *pannierschema.Collection) bool {
	for _, f := range c.Fields {
		if f.When != nil {
			return true
		}
	}
	for _, it := range c.ItemFields() {
		if it.Field.When != nil {
			return true
		}
	}
	return false
}

// topName returns the top-level field of a value path ("sections.0.x").
func topName(path string) string {
	for i := range len(path) {
		if path[i] == '.' {
			return path[:i]
		}
	}
	return path
}
