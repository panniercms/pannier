package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Laravel Go scans query results into structs. A collection's fields are
// only known at runtime, so rowType builds a struct type for each collection
// when the store starts: one exported field per column, each tagged with its
// column name. The struct is an implementation detail; callers only ever see
// a Record map.
//
// For an articles collection the type is equivalent to:
//
//	struct {
//		ID        string    `db:"id"`
//		Version   int64     `db:"version"`
//		...
//		F0        *string   `db:"title"`
//		F1        *string   `db:"slug"`
//	}
//
// It also has a field for each column that drafts add (see
// source.metaColumns); a query selects those its table has.
func rowType(c *schema.Collection) reflect.Type {
	var fields []reflect.StructField
	for i, col := range systemColumns {
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("S%d", i),
			Type: col.typ,
			Tag:  reflect.StructTag(fmt.Sprintf(`db:"%s"`, col.name)),
		})
	}
	for i, col := range metaColumns {
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("M%d", i),
			Type: col.typ,
			Tag:  reflect.StructTag(fmt.Sprintf(`db:"%s"`, col.name)),
		})
	}
	for i, f := range columnFields(c) {
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("F%d", i),
			Type: goType(f),
			Tag:  reflect.StructTag(fmt.Sprintf(`db:"%s"`, f.Name)),
		})
	}
	return reflect.StructOf(fields)
}

// query runs q, a query on src's table, and converts each row to a Record.
func (s *Store) query(ctx context.Context, src source, q *db.Query) ([]Record, error) {
	return s.queryFields(ctx, src, q, nil)
}

// queryFields is query that reads only the columns and links of the fields
// in keep, and id. A nil keep reads every field. The fields left out are
// still in each Record, empty, for the caller to remove. The columns drafts
// add to src's table are always read.
func (s *Store) queryFields(ctx context.Context, src source, q *db.Query, keep map[string]bool) ([]Record, error) {
	c := src.c
	rows := reflect.New(reflect.SliceOf(s.types[c.Name]))
	stored := columnFields(c)
	columns := make([]string, 0, len(systemColumns)+len(stored)+len(metaColumns))
	for _, col := range systemColumns {
		if keep == nil || keep[col.key] || col.name == "id" {
			columns = append(columns, col.name)
		}
	}
	meta := src.metaColumns()
	columns = append(columns, meta...)
	for _, f := range stored {
		if keep == nil || keep[f.Name] {
			columns = append(columns, f.Name)
		}
	}
	if err := q.Select(columns...).GetInto(ctx, rows.Interface()); err != nil {
		return nil, err
	}

	slice := rows.Elem()
	records := make([]Record, slice.Len())
	for i := range slice.Len() {
		records[i] = toRecord(c, slice.Index(i), meta)
	}
	if err := loadLinks(ctx, src, records, keep); err != nil {
		return nil, err
	}
	if err := resolveLinks(ctx, src, records, keep); err != nil {
		return nil, err
	}
	return records, nil
}

// columnFields returns the fields stored in the collection's own table, in
// order.
func columnFields(c *schema.Collection) []*schema.Field {
	fields := make([]*schema.Field, 0, len(c.Fields))
	for _, f := range c.Fields {
		if f.HasColumn() {
			fields = append(fields, f)
		}
	}
	return fields
}

// linkColumn is the column of f's link table that holds a link's target,
// or for a multi-select (ADR 0041) one of its values.
func linkColumn(f *schema.Field) string {
	if f.Kind == schema.KindMultiSelect {
		return "value"
	}
	return "target_id"
}

// inOptionOrder returns a multi-select's values in the order of its
// options, which may have changed since they were written; values no
// longer among them go last, until the planner takes them out. Other
// lists are returned as they are.
func inOptionOrder(f *schema.Field, values []string) []string {
	if f.Kind != schema.KindMultiSelect || len(values) < 2 {
		return values
	}
	rank := func(v string) int {
		if i := slices.Index(f.Options, v); i >= 0 {
			return i
		}
		return len(f.Options)
	}
	slices.SortStableFunc(values, func(a, b string) int { return rank(a) - rank(b) })
	return values
}

// link is one row of a many-to-many field's link table.
type link struct {
	RecordID string `db:"record_id"`
	TargetID string `db:"target_id"`
}

// loadLinks fills each many-to-many field of records with the linked IDs,
// in order, using one query per field. A non-nil keep skips the fields it
// leaves out.
func loadLinks(ctx context.Context, src source, records []Record, keep map[string]bool) error {
	c := src.c
	if len(records) == 0 {
		return nil
	}
	ids := make([]string, len(records))
	for i, r := range records {
		ids[i] = r["id"].(string)
	}
	for _, f := range c.Fields {
		if f.HasColumn() || (keep != nil && !keep[f.Name]) {
			continue
		}
		var links []link
		err := db.Table(src.link(f)).Select("record_id", linkColumn(f)+" as target_id").
			WhereIn("record_id", ids).OrderBy("record_id").OrderBy("position").GetInto(ctx, &links)
		if err != nil {
			return err
		}
		byRecord := map[string][]string{}
		for _, l := range links {
			byRecord[l.RecordID] = append(byRecord[l.RecordID], l.TargetID)
		}
		for _, r := range records {
			linked := byRecord[r["id"].(string)]
			if linked == nil {
				linked = []string{}
			}
			r[f.Name] = inOptionOrder(f, linked)
		}
	}
	return nil
}

// writeLinks replaces the links of the record's many-to-many fields that
// values sets, in src's link tables.
func writeLinks(ctx context.Context, src source, id string, values schema.Values) error {
	for _, f := range src.c.Fields {
		value, ok := values[f.Name]
		if f.HasColumn() || !ok {
			continue
		}
		table := src.link(f)
		if _, err := db.Table(table).WhereEq("record_id", id).Delete(ctx); err != nil {
			return err
		}
		targets, _ := value.([]string)
		for i, target := range targets {
			row := db.Values{"record_id": id, linkColumn(f): target, "position": int64(i)}
			if err := db.Table(table).Insert(ctx, row); err != nil {
				return err
			}
		}
	}
	return nil
}

// columnValues returns the values stored in the collection's own table.
func columnValues(c *schema.Collection, values schema.Values) db.Values {
	row := db.Values{}
	for name, value := range values {
		if f := c.Field(name); f != nil && f.HasColumn() {
			row[name] = columnValue(value)
		}
	}
	return row
}

// columnValue converts a validated value to what its column stores. A rich
// text document and a list of items are stored as their JSON; an empty
// list as NULL, so filter[sections][null]=true finds it.
func columnValue(value any) any {
	if raw, ok := value.(json.RawMessage); ok {
		return string(raw)
	}
	if items, ok := value.([]map[string]any); ok {
		if len(items) == 0 {
			return nil
		}
		data, err := json.Marshal(items)
		if err == nil {
			return string(data)
		}
	}
	if doc, ok := value.(*richtext.Node); ok && doc != nil {
		data, err := json.Marshal(doc)
		if err == nil {
			return string(data)
		}
	}
	if link, ok := value.(map[string]any); ok {
		// A link (ADR 0040): its keys sorted, so equal links are stored
		// alike.
		if len(link) == 0 {
			return nil
		}
		data, err := json.Marshal(link)
		if err == nil {
			return string(data)
		}
	}
	return value
}

// canonicalJSON returns data with its object keys in order and no spaces, so
// that two spellings of one value compare equal.
func canonicalJSON(data []byte) string {
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(data)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return string(data)
	}
	return string(out)
}

// sameValue compares two field values. A many-to-many value is a list, and
// an empty list equals no value. Rich text documents compare by their JSON.
func sameValue(a, b any) bool {
	aItems, aList := a.([]map[string]any)
	bItems, bList := b.([]map[string]any)
	if aList || bList {
		// A list of items compares by its JSON; no items equals no value.
		if (!aList && a != nil) || (!bList && b != nil) {
			return false
		}
		return itemsJSON(aItems) == itemsJSON(bItems)
	}
	aJSON, aIsJSON := a.(json.RawMessage)
	bJSON, bIsJSON := b.(json.RawMessage)
	if aIsJSON || bIsJSON {
		return aIsJSON && bIsJSON && canonicalJSON(aJSON) == canonicalJSON(bJSON)
	}
	aLink, aIsLink := a.(map[string]any)
	bLink, bIsLink := b.(map[string]any)
	if aIsLink || bIsLink {
		return columnValue(schema.StoredLink(aLink)) == columnValue(schema.StoredLink(bLink)) && (aIsLink || a == nil) && (bIsLink || b == nil)
	}
	_, aDoc := a.(*richtext.Node)
	_, bDoc := b.(*richtext.Node)
	if aDoc || bDoc {
		return columnValue(a) == columnValue(b)
	}
	as, aList := a.([]string)
	bs, bList := b.([]string)
	if aList || bList {
		if (!aList && a != nil) || (!bList && b != nil) {
			return false
		}
		return slices.Equal(as, bs)
	}
	return a == b
}

func toRecord(c *schema.Collection, row reflect.Value, meta []string) Record {
	r := Record{}
	for i, col := range systemColumns {
		r[col.key] = plain(row.Field(i).Interface())
	}
	for i, col := range metaColumns {
		if slices.Contains(meta, col.name) {
			r[col.name] = plain(row.Field(len(systemColumns) + i).Interface())
		}
	}
	first := len(systemColumns) + len(metaColumns)
	for i, f := range columnFields(c) {
		r[f.Name] = present(f, plain(row.Field(first+i).Interface()))
	}
	return r
}

// itemsJSON returns a list's JSON in a canonical form, or "" for no items.
func itemsJSON(items []map[string]any) string {
	if len(items) == 0 {
		return ""
	}
	data, err := json.Marshal(items)
	if err != nil {
		return ""
	}
	return canonicalJSON(data)
}

// present formats a stored value the way the API sends it. Drivers return
// dates, times and decimals in their own formats: SQLite may return a decimal
// as a float ("19.9") and PostgreSQL a date as a time at midnight. A list of
// items is never nil: no items is an empty list.
func present(f *schema.Field, v any) any {
	if f.IsList() {
		return f.ReadItems(v)
	}
	s, ok := v.(string)
	if !ok {
		return v
	}
	switch f.Kind {
	case schema.KindDecimal:
		var r big.Rat
		if _, ok := r.SetString(s); ok {
			return r.FloatString(f.Places)
		}
	case schema.KindDate:
		if t, ok := parseStoredTime(s); ok {
			return t.Format(time.DateOnly)
		}
	case schema.KindDateTime:
		if t, ok := parseStoredTime(s); ok {
			return t.UTC().Format(time.RFC3339)
		}
	case schema.KindJSON:
		if json.Valid([]byte(s)) {
			return json.RawMessage(s)
		}
		return nil
	case schema.KindLink:
		if link := schema.ReadLink(s); link != nil {
			return link
		}
		return nil
	case schema.KindRichText:
		doc, err := richtext.Parse([]byte(s))
		if err != nil {
			if json.Valid([]byte(s)) {
				// Keep a document a newer format wrote rather than lose it.
				return json.RawMessage(s)
			}
			// Plain text, from a long text field that became rich text.
			if doc := richtext.FromText(s); doc != nil {
				return doc
			}
			return nil
		}
		if doc == nil {
			return nil
		}
		return doc
	}
	return s
}

// storedTimeLayouts are the formats drivers return dates and times in.
var storedTimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	time.DateOnly,
}

func parseStoredTime(s string) (time.Time, bool) {
	for _, layout := range storedTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// plain dereferences pointers and formats times, so a Record holds only
// strings, int64s, bools and nils.
func plain(v any) any {
	switch v := v.(type) {
	case *string:
		if v == nil {
			return nil
		}
		return *v
	case *bool:
		if v == nil {
			return nil
		}
		return *v
	case *int64:
		if v == nil {
			return nil
		}
		return *v
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	case *time.Time:
		if v == nil {
			return nil
		}
		return v.UTC().Format(time.RFC3339Nano)
	}
	return v
}
