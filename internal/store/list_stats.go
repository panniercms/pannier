package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/schema"
)

// The store times its own lists and suggests schema.Indexed for fields
// that are often slow to sort or filter by (ADR 0049). The counts live in
// memory and start again when the server restarts.

// Uses of a field that an index on it could serve.
const (
	UseSort   = "sort"
	UseFilter = "filter"
)

// The default thresholds of a suggestion (ADR 0049).
const (
	slowList    = 20 * time.Millisecond
	minLists    = 20
	minRows     = 1000
	maxExamples = 100
)

// indexedOps are the filter operators an index on the field can serve.
var indexedOps = []string{"eq", "in", "lt", "lte", "gt", "gte"}

type statKey struct{ collection, field, use string }

type stat struct {
	lists, slow int
	total       time.Duration
}

// listStats counts the lists a store ran, by collection, field and use.
// The keys are bounded by the collections' fields.
type listStats struct {
	mu    sync.Mutex
	since time.Time
	stats map[statKey]*stat
	// The thresholds; tests lower them.
	slow     time.Duration
	minLists int
	minRows  int
}

func newListStats() *listStats {
	return &listStats{since: time.Now(), stats: map[statKey]*stat{}, slow: slowList, minLists: minLists, minRows: minRows}
}

func (ls *listStats) record(k statKey, took time.Duration) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	st := ls.stats[k]
	if st == nil {
		st = &stat{}
		ls.stats[k] = st
	}
	st.lists++
	st.total += took
	if took >= ls.slow {
		st.slow++
	}
}

// recordList counts one list of c: the sort field with the time of the
// query that fetched the page, and each indexable filter with the time of
// the count and the fetch, both of which it narrows.
func (ls *listStats) recordList(c *schema.Collection, sort string, filters []Filter, counted, fetched time.Duration) {
	if f := c.Field(sort); f != nil {
		ls.record(statKey{c.Name, f.Name, UseSort}, fetched)
	}
	seen := map[string]bool{}
	for _, flt := range filters {
		f := c.Field(flt.Path)
		if f == nil || seen[f.Name] || !slices.Contains(indexedOps, cmpOr(flt.Op, "eq")) {
			continue
		}
		seen[f.Name] = true
		ls.record(statKey{c.Name, f.Name, UseFilter}, counted+fetched)
	}
}

// IndexSuggestion is a field that lists often sorted or filtered by and
// were often slow, on a collection big enough for an index to matter.
type IndexSuggestion struct {
	Collection string `json:"collection"`
	Field      string `json:"field"`
	// The labels the schema gives them.
	CollectionLabel string `json:"collectionLabel"`
	FieldLabel      string `json:"fieldLabel"`
	// Use is UseSort or UseFilter.
	Use string `json:"use"`
	// Lists is how many lists used the field since Since, and Slow how
	// many of them took at least the slow threshold.
	Lists int `json:"lists"`
	Slow  int `json:"slow"`
	// Average is the lists' mean time in milliseconds.
	Average float64 `json:"averageMs"`
	// Records is how many records the collection's table holds.
	Records int `json:"records"`
}

// IndexSuggestions is what the store has counted since Since.
type IndexSuggestions struct {
	Since time.Time `json:"since"`
	// SlowMs and MinRecords are the thresholds: the time a slow list
	// takes, and the records a collection needs for a suggestion.
	SlowMs      int64             `json:"slowMs"`
	MinRecords  int               `json:"minRecords"`
	Suggestions []IndexSuggestion `json:"suggestions"`
}

// IndexSuggestions suggests schema.Indexed for the fields that at least
// minLists lists used, at least half of them slowly, on a collection with
// at least minRows records, when the field takes the option, has no index
// already and no index on its table starts with it. It reads the
// database's catalog and counts the records of the collections it names.
func (s *Store) IndexSuggestions(ctx context.Context) (IndexSuggestions, error) {
	ls := s.listStats
	ls.mu.Lock()
	type candidate struct {
		statKey
		stat
	}
	var candidates []candidate
	for k, st := range ls.stats {
		if st.lists >= ls.minLists && st.slow*2 >= st.lists {
			candidates = append(candidates, candidate{k, *st})
		}
	}
	minRecords := ls.minRows
	out := IndexSuggestions{Since: ls.since, SlowMs: ls.slow.Milliseconds(), MinRecords: minRecords, Suggestions: []IndexSuggestion{}}
	ls.mu.Unlock()

	// A field sorted and filtered by is one suggestion: the busier use.
	slices.SortFunc(candidates, func(a, b candidate) int {
		return cmp.Or(strings.Compare(a.collection, b.collection), strings.Compare(a.field, b.field), b.lists-a.lists, strings.Compare(a.use, b.use))
	})
	records := map[string]int{}
	indexed := map[string]map[string]bool{}
	for i, cd := range candidates {
		if i > 0 && candidates[i-1].collection == cd.collection && candidates[i-1].field == cd.field {
			continue
		}
		c := s.reg.Collection(cd.collection)
		if c == nil {
			continue
		}
		f := c.Field(cd.field)
		if f == nil || !c.CanIndex(f) || f.Indexed || f.Unique || f.Kind == schema.KindRelation || f.Kind == schema.KindMedia {
			continue
		}
		if indexed[c.Name] == nil {
			starts, err := leadingColumns(ctx, c.Name)
			if err != nil {
				return IndexSuggestions{}, err
			}
			indexed[c.Name] = starts
		}
		if indexed[c.Name][f.Name] {
			continue
		}
		n, seen := records[c.Name]
		if !seen {
			var err error
			if n, err = db.Table(c.Name).Count(ctx); err != nil {
				return IndexSuggestions{}, err
			}
			records[c.Name] = n
		}
		if n < minRecords {
			continue
		}
		out.Suggestions = append(out.Suggestions, IndexSuggestion{
			Collection: c.Name, Field: f.Name, CollectionLabel: c.Label, FieldLabel: f.Label, Use: cd.use, Lists: cd.lists, Slow: cd.slow,
			Average: float64(cd.total.Microseconds()) / float64(cd.lists) / 1000, Records: n,
		})
		if len(out.Suggestions) == maxExamples {
			break
		}
	}
	// The slowest first.
	slices.SortStableFunc(out.Suggestions, func(a, b IndexSuggestion) int {
		return cmp.Or(cmp.Compare(b.Average, a.Average), strings.Compare(a.Collection, b.Collection), strings.Compare(a.Field, b.Field))
	})
	return out, nil
}

// leadingColumns are the columns some index on table starts with.
func leadingColumns(ctx context.Context, table string) (map[string]bool, error) {
	indexes, err := lschema.Indexes(ctx, table)
	if err != nil {
		return nil, err
	}
	starts := map[string]bool{}
	for _, ix := range indexes {
		if len(ix.Columns) > 0 {
			starts[ix.Columns[0]] = true
		}
	}
	return starts, nil
}
