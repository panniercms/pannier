package store

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/validation"

	"github.com/panniercms/pannier/schema"
)

// Reverse fields (ADR 0041, schema.Reverse) are computed on read, never
// stored. A record's reverse field reads as an object:
//
//	{"total": 23, "items": ["0193…", …], "more": "/api/v1/articles?filter[author]=0193…&sort=-date"}
//
// items holds the IDs of the first records (records with expand), and more
// is the address of the target collection's ordinary list with the filter
// that gives the rest, so pagination, sorting and permissions are the
// list's.
//
// A Get computes every reverse field the reader may see unless ReadOptions
// Fields leaves them out; a List only those that fields or expand names.
// Either way it costs one query per reverse field for the whole page: a
// window function numbers each record's referrers and counts them.
//
// Only records the reader may read count, from the copies the read reads:
// a read of drafts counts the target collection's working copies, other
// reads its published copies, as the list that more names does. A reader
// who may not read the target collection, or for whom the field it follows
// is private, does not get the field.

// ReverseAPIPath is where more points: the REST API's collection routes.
const ReverseAPIPath = "/api/v1/"

// reverseShape is one reverse field a read computes.
type reverseShape struct {
	f, via *schema.Field
	// src is the target collection's copies that count.
	src source
	fv  *fieldView
	// child is the shape of the records with expand, or nil for IDs.
	child *shape
}

// query returns what the list more names needs besides the filter and
// sort: the working copies when the read counts them, and the locale.
func (rs *reverseShape) query() ReverseOptions {
	o := ReverseOptions{Draft: !rs.src.published && rs.src.c.Drafts}
	if v := rs.src.view; v != nil && !v.all() {
		o.Locale = v.code
	}
	return o
}

// reverseNamed returns the planned reverse field called name, or nil.
func (sh *shape) reverseNamed(name string) *reverseShape {
	for _, rs := range sh.reverse {
		if rs.f.Name == name {
			return rs
		}
	}
	return nil
}

// planReverse adds the reverse field rf of root's collection to the read.
// Asked for by name (quiet is false), a target collection the reader may
// not read is a DeniedError and a private field a problem under key; a Get
// that computes every reverse field (quiet) leaves such a field out.
func (s *Store) planReverse(ctx context.Context, dec *decisions, root *shape, rf *schema.Field, key string, quiet bool, errs *validation.Errors) (*reverseShape, error) {
	if rs := root.reverseNamed(rf.Name); rs != nil {
		return rs, nil
	}
	target := s.reg.Collection(rf.Target)
	via := s.reg.ReverseVia(rf)
	if target == nil || via == nil {
		return nil, nil
	}
	fv, err := dec.allowRead(ctx, target.Name)
	if err != nil {
		if quiet {
			return nil, nil
		}
		return nil, err
	}
	// A reverse field is hidden like a field of its own, and whenever the
	// field it follows is hidden in the other collection (ADR 0043).
	if root.fv.hides(rf) || !fv.usable(via) {
		if !quiet {
			errs.Add(key, noField(root.c, rf.Name))
		}
		return nil, nil
	}
	rs := &reverseShape{f: rf, via: via, src: dec.source(target), fv: fv}
	root.reverse = append(root.reverse, rs)
	return rs, nil
}

// planAllReverse adds every reverse field of root's collection that the
// reader may see, for a Get without fields.
func (s *Store) planAllReverse(ctx context.Context, dec *decisions, root *shape) error {
	if root.fields != nil || root.c == nil {
		return nil
	}
	for _, rf := range root.c.ReverseFields() {
		if _, err := s.planReverse(ctx, dec, root, rf, "", true, nil); err != nil {
			return err
		}
	}
	return nil
}

// reverseRow is one row of the grouped query: a record (id) that points
// at parent, and how many do.
type reverseRow struct {
	Parent string `db:"_parent"`
	ID     string `db:"id"`
	Total  int    `db:"_total"`
}

// fillReverse sets the planned reverse fields of records, with one query
// per field.
func (s *Store) fillReverse(ctx context.Context, sh *shape, records []Record) error {
	if len(sh.reverse) == 0 || len(records) == 0 {
		return nil
	}
	ids := make([]string, 0, len(records))
	for _, r := range records {
		if id, ok := r["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	for _, rs := range sh.reverse {
		var rows []reverseRow
		if err := s.reverseQuery(ctx, sh.c, rs, ids).GetInto(ctx, &rows); err != nil {
			return err
		}
		totals := map[string]int{}
		items := map[string][]string{}
		var all []string
		for _, row := range rows {
			totals[row.Parent] = row.Total
			items[row.Parent] = append(items[row.Parent], row.ID)
			all = append(all, row.ID)
		}
		var found map[string]Record
		if rs.child != nil {
			var err error
			if found, err = s.expandTargets(ctx, rs.child, all); err != nil {
				return err
			}
		}
		for _, r := range records {
			id, _ := r["id"].(string)
			list := make([]any, 0, len(items[id]))
			for _, item := range items[id] {
				switch {
				case rs.child == nil:
					list = append(list, item)
				case found[item] != nil:
					list = append(list, found[item])
				}
			}
			r[rs.f.Name] = map[string]any{
				schema.ReverseTotalKey: totals[id],
				schema.ReverseItemsKey: list,
				schema.ReverseMoreKey:  ReverseMore(sh.c, rs.f, rs.via, id, rs.query()),
			}
		}
	}
	return nil
}

// reverseQuery is the grouped query of a reverse field for the records
// with these IDs (parents): each referring record with its parent, its
// place in the field's order and the parent's total, keeping the first
// ReverseLimit per parent. One query whatever the number of parents, on
// SQLite and PostgreSQL alike (window functions).
func (s *Store) reverseQuery(ctx context.Context, c *schema.Collection, rs *reverseShape, parents []string) *db.Query {
	quote := func(s string) string { return `"` + s + `"` }
	t := rs.src.table
	q := rs.src.from()
	var parent string
	switch rs.via.Kind {
	case schema.KindRelation:
		parent = quote(t) + "." + quote(rs.via.Name)
		q = q.WhereIn(t+"."+rs.via.Name, parents)
	case schema.KindRelations:
		parent = quote("_l") + "." + quote("target_id")
		if v := rs.src.view; rs.via.Localized && v.joins() {
			q = joinLocalizedLinks(q, rs.src, rs.via, parents)
			break
		}
		q = q.Join(rs.src.link(rs.via)+" as _l", "_l.record_id", "=", t+".id").WhereIn("_l.target_id", parents)
	case schema.KindLink:
		// Links are in the references index (ADR 0040).
		parent = quote("_r") + "." + quote("target_id")
		q = q.Join(ReferencesTable+" as _r", "_r.record_id", "=", t+".id").
			WhereEq("_r.collection", rs.src.c.Name).WhereEq("_r.published", rs.src.published).
			WhereEq("_r.path", rs.via.Name).WhereEq("_r.target", c.Name).WhereIn("_r.target_id", parents)
	}
	sort, desc := strings.CutPrefix(rs.f.SortOrder(), "-")
	if column, system := schema.SystemColumn(sort); system {
		sort = column
	}
	order := quote(t) + "." + quote(sort)
	if f := rs.src.c.Field(sort); f != nil && f.Kind == schema.KindDecimal && isSQLite(ctx) {
		// Decimals are text on SQLite; sort them as numbers, as a list does.
		order = "cast(" + order + " as real)"
	}
	// A record that points at a parent twice (a many-to-many field may)
	// counts once.
	inner := q.SelectRaw(fmt.Sprintf("%s as _parent, %s.%s as id, %s as _sort", parent, quote(t), quote("id"), order)).Distinct()
	direction := ""
	if desc {
		direction = " desc"
	}
	numbered := db.TableSub(inner, "_referrers").Select("_parent", "id").SelectRaw(
		"row_number() over (partition by _parent order by _sort" + direction + ", id) as _rn, count(*) over (partition by _parent) as _total")
	return db.TableSub(numbered, "_reverse").Select("_parent", "id", "_total").
		Where("_rn", "<=", rs.f.Limit()).OrderBy("_parent").OrderBy("_rn")
}

// joinLocalizedLinks joins q, a query on src.from(), to the links of the
// localized many-to-many field f as a read in src's locale resolves them
// (whereLinked): those of the first locale in the chain that has a list of
// its own, else the default locale's. The links of every locale are one
// derived table, _l, keyed by locale ("" for the default's).
func joinLocalizedLinks(q *db.Query, src source, f *schema.Field, parents []string) *db.Query {
	v, t := src.view, src.table
	all := db.Table(src.sideLink(f)).Select("record_id", "target_id", "locale").
		UnionAll(db.Table(src.link(f)).Select("record_id", "target_id").SelectRaw("'' as locale"))
	return q.JoinSub(all, "_l", "_l.record_id", "=", t+".id").WhereIn("_l.target_id", parents).
		WhereGroup(func(w *db.Query) *db.Query {
			for i, code := range v.chain {
				w = w.OrWhereGroup(func(w *db.Query) *db.Query {
					for j := range i {
						w = w.WhereNull(t + "." + rawColumn(f, j))
					}
					return w.WhereNotNull(t+"."+rawColumn(f, i)).WhereEq("_l.locale", code)
				})
			}
			if !v.main {
				return w
			}
			// No locale in the chain has a list of its own.
			return w.OrWhereGroup(func(w *db.Query) *db.Query {
				for j := range v.chain {
					w = w.WhereNull(t + "." + rawColumn(f, j))
				}
				return w.WhereEq("_l.locale", "")
			})
		})
}

// ReverseFilter is the filter of the target collection's list that gives
// every record a reverse field of c lists for the record id: the field it
// follows holds id (a link: "<collection>:<id>").
func ReverseFilter(c *schema.Collection, via *schema.Field, id string) Filter {
	if via.Kind == schema.KindLink {
		return Filter{Path: via.Name, Values: []string{c.Name + ":" + id}}
	}
	return Filter{Path: via.Name, Values: []string{id}}
}

// ReverseOptions are what a reverse field's list needs besides its filter
// and sort: the working copies (draft=true), and the locale the read was in.
type ReverseOptions struct {
	Draft  bool
	Locale string
}

// ReverseQuery is the query string of the list a reverse field's more
// names, without the path: its filter and sort, then draft and locale.
func ReverseQuery(c *schema.Collection, rf, via *schema.Field, id string, o ReverseOptions) string {
	f := ReverseFilter(c, via, id)
	// Written by hand to stay readable, as the API's documentation writes
	// it: the names and IDs need no escaping.
	q := f.Param() + "=" + url.QueryEscape(f.Values[0]) + "&sort=" + url.QueryEscape(rf.SortOrder())
	if o.Draft {
		q += "&draft=true"
	}
	if o.Locale != "" {
		q += "&locale=" + url.QueryEscape(o.Locale)
	}
	return strings.ReplaceAll(q, "%3A", ":")
}

// ReverseMore is the address a reverse field's more holds: the target
// collection's list, filtered to what points at id.
func ReverseMore(c *schema.Collection, rf, via *schema.Field, id string, o ReverseOptions) string {
	return ReverseAPIPath + rf.Target + "?" + ReverseQuery(c, rf, via, id, o)
}
