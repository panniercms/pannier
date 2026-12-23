package pannier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math/big"
	"reflect"
	"time"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Typed records (ADR 0030, phase 3). pannier:generate --go writes a Go struct
// for each collection, and Of reads records into it:
//
//	article, err := pannier.Of[content.Article](cms.Site()).
//		Where("slug", pannier.Eq, slug).
//		Expand("author").
//		First(ctx)
//	// article.Title is a string; article.Author.Value is a *content.Author
//
// The types below are what generated code is made of. Records stay maps
// inside Pannier (ADR 0003): REST, the admin, hooks and templates that read
// {{.title}} use store.Record, and need no generation step.

// Typed is a record type that pannier:generate --go wrote: a struct that
// names the collection its records are read from.
type Typed interface {
	CollectionName() string
}

// Meta holds the system fields every record has. Generated record types
// embed it, so article.ID and article.UpdatedAt read them. In JSON every
// key but id starts with an underscore (_version, _updated_at), as REST
// returns them.
type Meta struct {
	ID        string    `json:"id"`
	Version   int64     `json:"_version"`
	CreatedAt time.Time `json:"_created_at"`
	UpdatedAt time.Time `json:"_updated_at"`
	// CreatedBy and UpdatedBy name who made and last changed the record.
	// They are nil when that is not known, and in a read as a visitor
	// (Public, or Viewer with nobody signed in), which leaves them out.
	CreatedBy *string `json:"_created_by,omitempty"`
	UpdatedBy *string `json:"_updated_by,omitempty"`
	// Owner is the user who owns the record (ADR 0043), as "user:<id>", or
	// nil for nobody, or when it is left out like CreatedBy. Written back as
	// JSON it is null then, since a record nobody owns says so.
	Owner *string `json:"_owner"`
}

// Drafted holds what a record of a collection with drafts says about
// publishing. Generated record types of such collections embed it.
//
// A read of published copies fills PublishedAt and FirstPublishedAt only. A
// read of working copies (Draft(true)) and every write fill all five;
// written back as JSON, a typed record leaves out _status,
// _published_version and _schedule when they are empty. A field of the
// collection with the same Go name, such as published_at, hides PublishedAt
// here: read it as record.Drafted.PublishedAt.
type Drafted struct {
	// Status is store.StatusDraft, StatusPublished or StatusChanged.
	Status string `json:"_status,omitempty"`
	// PublishedVersion is the number of the version whose content is
	// published, or nil.
	PublishedVersion *int64 `json:"_published_version,omitempty"`
	// PublishedAt is when the record was last published, or nil when it
	// has not been.
	PublishedAt *time.Time `json:"_published_at"`
	// FirstPublishedAt is when the record was first published, or nil when
	// it never was. Publishing again does not change it, and it stays after
	// an unpublish.
	FirstPublishedAt *time.Time `json:"_first_published_at"`
	// Schedule is the record's planned publish and unpublish, or nil.
	Schedule *ScheduleSummary `json:"_schedule,omitempty"`
}

// ScheduleSummary is a working copy's planned publish and unpublish. A
// schedule that failed keeps its error until it is set again or cancelled.
type ScheduleSummary struct {
	PublishAt *time.Time `json:"publish_at,omitempty"`
	// Version is the version that will be published.
	Version     int64      `json:"version,omitempty"`
	UnpublishAt *time.Time `json:"unpublish_at,omitempty"`
	Error       string     `json:"error,omitempty"`
}

// Link is the value of a link field (ADR 0040, docs/links.md): a record, an
// address or a file, with an optional label. A read adds ResolvedURL and
// ResolvedLabel, which are nil when the target is not there for the
// reader, such as a page that is not published:
//
//	{{with .CTA}}{{with .ResolvedURL}}<a href="{{.}}">{{$.CTA.Text}}</a>{{end}}{{end}}
type Link struct {
	// Type is "record", "url" or "media".
	Type string `json:"type"`
	// Collection and ID name the record of a record link; ID the media
	// item of a media link.
	Collection string `json:"collection,omitempty"`
	ID         string `json:"id,omitempty"`
	// Fragment is an anchor on the target page, without the #.
	Fragment string `json:"fragment,omitempty"`
	// URL is the address of an address link.
	URL    string `json:"url,omitempty"`
	Label  string `json:"label,omitempty"`
	NewTab bool   `json:"new_tab,omitempty"`
	// ResolvedURL and ResolvedLabel are _url and _label: where the link
	// goes and what it says, for the reader. Writes ignore them.
	ResolvedURL   *string `json:"_url,omitempty"`
	ResolvedLabel *string `json:"_label,omitempty"`
	// State is "draft" or "missing" when a link does not resolve, for
	// readers who may preview drafts.
	State string `json:"_state,omitempty"`
}

// Href returns where the link goes for the reader, or "" when it does not
// resolve.
func (l *Link) Href() string {
	if l == nil || l.ResolvedURL == nil {
		return ""
	}
	return *l.ResolvedURL
}

// Text returns what the link says: its label, else the target's title,
// else its address.
func (l *Link) Text() string {
	if l == nil || l.ResolvedLabel == nil {
		if l != nil {
			return l.Label
		}
		return ""
	}
	return *l.ResolvedLabel
}

// Ref is the value of a relation or media field: the ID of what it points
// to, and when the read expanded the field, the record or media item
// itself. Both are empty when the field is.
//
//	{{with .Author.Value}}By {{.Name}}{{end}}
type Ref[T any] struct {
	ID string
	// Value is set when the field was expanded.
	Value *T
}

// IsZero reports whether the field is empty.
func (r Ref[T]) IsZero() bool { return r.ID == "" && r.Value == nil }

// Expanded reports whether the read expanded the field.
func (r Ref[T]) Expanded() bool { return r.Value != nil }

// String returns the ID, so a Ref may be a Where value.
func (r Ref[T]) String() string { return r.ID }

// MarshalJSON writes the record when the field was expanded, otherwise the
// ID, or null when the field is empty: what REST sends.
func (r Ref[T]) MarshalJSON() ([]byte, error) {
	switch {
	case r.Value != nil:
		return json.Marshal(r.Value)
	case r.ID != "":
		return json.Marshal(r.ID)
	}
	return []byte("null"), nil
}

// UnmarshalJSON reads an ID, an expanded record or null.
func (r *Ref[T]) UnmarshalJSON(data []byte) error {
	*r = Ref[T]{}
	data = bytes.TrimSpace(data)
	switch {
	case bytes.Equal(data, []byte("null")):
		return nil
	case len(data) > 0 && data[0] == '"':
		return json.Unmarshal(data, &r.ID)
	}
	var id struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	value := new(T)
	if err := json.Unmarshal(data, value); err != nil {
		return err
	}
	r.ID, r.Value = id.ID, value
	return nil
}

// Refs is the value of a many-to-many field: its links, in order.
type Refs[T any] []Ref[T]

// IDs returns the IDs the field links to, in order.
func (rs Refs[T]) IDs() []string {
	ids := make([]string, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	return ids
}

// Values returns the records the field links to, in order, when the read
// expanded it, and nil otherwise.
func (rs Refs[T]) Values() []*T {
	var out []*T
	for _, r := range rs {
		if r.Value != nil {
			out = append(out, r.Value)
		}
	}
	return out
}

// MarshalJSON writes the links as REST does: a list, empty when there are
// none.
func (rs Refs[T]) MarshalJSON() ([]byte, error) {
	if rs == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]Ref[T](rs))
}

// Reverse is the value of a reverse field (ADR 0041, schema.Reverse): how
// many records point at this one, the first of them, and More, the REST
// address of the list of them all. Items hold IDs, and records too when the
// read expanded the field. It is read-only: set the field it follows on
// each record instead.
type Reverse[T any] struct {
	Total int     `json:"total"`
	Items Refs[T] `json:"items"`
	More  string  `json:"more"`
}

// Date is a calendar date, the value of a date field, with no time of day
// and no time zone. It is written as "2006-01-02", as REST sends it, and may
// be a Where value.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf returns the date of t in t's location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// ParseDate reads a date written as "2006-01-02".
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, fmt.Errorf("pannier: %q is not a date such as 2026-03-01", s)
	}
	return DateOf(t), nil
}

// IsZero reports whether d is the zero Date.
func (d Date) IsZero() bool { return d == Date{} }

// In returns the start of the day d in loc.
func (d Date) In(loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// String returns the date as "2006-01-02", or "" for the zero Date.
func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return d.In(time.UTC).Format(time.DateOnly)
}

// MarshalJSON writes the date as "2006-01-02", or null for the zero Date.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.String())
}

// UnmarshalJSON reads "2006-01-02" or null.
func (d *Date) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*d = Date{}
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	parsed, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Decimal is the value of a decimal field: exact text such as "19.90", as
// REST sends it, never a float. "" is an empty field. Rat returns it as a
// number to calculate with.
type Decimal string

// String returns the decimal's text.
func (d Decimal) String() string { return string(d) }

// Rat returns the decimal as an exact rational number. It reports false
// for an empty field or text that is not a number.
func (d Decimal) Rat() (*big.Rat, bool) {
	if d == "" {
		return nil, false
	}
	return new(big.Rat).SetString(string(d))
}

// MarshalJSON writes the decimal as text, or null when it is empty.
func (d Decimal) MarshalJSON() ([]byte, error) {
	if d == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(d))
}

// UnmarshalJSON reads text, a JSON number (kept exactly as written) or
// null.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	switch {
	case bytes.Equal(data, []byte("null")):
		*d = ""
		return nil
	case len(data) > 0 && data[0] == '"':
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*d = Decimal(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return errors.New("pannier: a decimal must be text such as \"19.90\", a number or null")
	}
	*d = Decimal(n)
	return nil
}

// MarshalBlock writes one item of a blocks field as REST sends it: _key
// (left out when empty, for a new item), _type, then the block's fields.
// Generated code calls it; fields is a generated block struct, or nil.
func MarshalBlock(key, blockType string, fields any) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	if key != "" {
		k, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		buf.WriteString(`"_key":`)
		buf.Write(k)
		buf.WriteByte(',')
	}
	t, err := json.Marshal(blockType)
	if err != nil {
		return nil, err
	}
	buf.WriteString(`"_type":`)
	buf.Write(t)
	if fields != nil {
		data, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		data = bytes.TrimSpace(data)
		if len(data) > 2 && data[0] == '{' {
			buf.WriteByte(',')
			buf.Write(data[1 : len(data)-1])
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// TypedPage is one page of typed records.
type TypedPage[T any] struct {
	Items  []T `json:"data"`
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// Pages returns how many pages of Limit records the matches fill.
func (p TypedPage[T]) Pages() int {
	return Page{Total: p.Total, Limit: p.Limit}.Pages()
}

// HasMore reports whether more records match after this page.
func (p TypedPage[T]) HasMore() bool { return p.Offset+len(p.Items) < p.Total }

// TypedQuery is a Query whose reads return T, a type pannier:generate --go
// wrote. Make one with Of. Like Query, its methods return a new query and
// leave the one they are called on as it was.
type TypedQuery[T Typed] struct {
	q *Query
}

// Of returns a query on the collection that T names, as c sees it. T is a
// struct type that pannier:generate --go wrote, such as content.Article; its
// reads decode each record through its JSON form, so a typed record holds
// exactly what REST returns. Go methods cannot take type parameters, so this
// is a function rather than a method of Content.
//
//	articles, err := pannier.Of[content.Article](cms.Site()).Sort("-_published_at").Limit(10).List(ctx)
//
// A single collection's record is read with First.
func Of[T Typed](c *Content) *TypedQuery[T] {
	return &TypedQuery[T]{q: c.Collection(collectionOf[T]())}
}

// collectionOf returns the collection that T names. T may be a pointer to
// a generated struct.
func collectionOf[T Typed]() string {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Pointer {
		if named, ok := reflect.New(t.Elem()).Interface().(Typed); ok {
			return named.CollectionName()
		}
	}
	var zero T
	return zero.CollectionName()
}

func (t *TypedQuery[T]) with(q *Query) *TypedQuery[T] { return &TypedQuery[T]{q: q} }

// Where keeps the records that match, as Query.Where.
func (t *TypedQuery[T]) Where(path string, op Op, values ...any) *TypedQuery[T] {
	return t.with(t.q.Where(path, op, values...))
}

// Search keeps the records whose title contains text, as Query.Search.
func (t *TypedQuery[T]) Search(text string) *TypedQuery[T] { return t.with(t.q.Search(text)) }

// Expand fills Ref and Refs fields with what they point to, as
// Query.Expand.
func (t *TypedQuery[T]) Expand(paths ...string) *TypedQuery[T] {
	return t.with(t.q.Expand(paths...))
}

// Fields narrows each record to these fields, as Query.Fields; the others
// are left at their zero values.
func (t *TypedQuery[T]) Fields(names ...string) *TypedQuery[T] {
	return t.with(t.q.Fields(names...))
}

// Sort orders the records, as Query.Sort.
func (t *TypedQuery[T]) Sort(field string) *TypedQuery[T] { return t.with(t.q.Sort(field)) }

// Limit sets how many records List returns, as Query.Limit.
func (t *TypedQuery[T]) Limit(n int) *TypedQuery[T] { return t.with(t.q.Limit(n)) }

// Offset skips that many records, as Query.Offset.
func (t *TypedQuery[T]) Offset(n int) *TypedQuery[T] { return t.with(t.q.Offset(n)) }

// Draft reads working copies, as Query.Draft.
func (t *TypedQuery[T]) Draft(draft bool) *TypedQuery[T] { return t.with(t.q.Draft(draft)) }

// Locale reads the records in a locale, as Query.Locale.
func (t *TypedQuery[T]) Locale(code string) *TypedQuery[T] { return t.with(t.q.Locale(code)) }

// List returns one page of the records that match.
func (t *TypedQuery[T]) List(ctx context.Context) (TypedPage[T], error) {
	page, err := t.q.List(ctx)
	if err != nil {
		return TypedPage[T]{}, err
	}
	out := TypedPage[T]{Items: make([]T, len(page.Items)), Total: page.Total, Limit: page.Limit, Offset: page.Offset}
	for i, r := range page.Items {
		if out.Items[i], err = t.decode(r); err != nil {
			return TypedPage[T]{}, err
		}
	}
	return out, nil
}

// First returns the first record that matches, or an error that is
// store.ErrNotFound when none does. It reads a single collection's record.
func (t *TypedQuery[T]) First(ctx context.Context) (T, error) {
	return t.decoded(t.q.First(ctx))
}

// Get returns the record with this ID, as Query.Get.
func (t *TypedQuery[T]) Get(ctx context.Context, id string) (T, error) {
	return t.decoded(t.q.Get(ctx, id))
}

// AtPath returns the record of a tree collection at path, as Query.AtPath.
func (t *TypedQuery[T]) AtPath(ctx context.Context, path string) (T, error) {
	return t.decoded(t.q.AtPath(ctx, path))
}

// All returns every record that matches, as Query.All.
func (t *TypedQuery[T]) All(ctx context.Context) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for r, err := range t.q.All(ctx) {
			var v T
			if err == nil {
				v, err = t.decode(r)
			}
			if !yield(v, err) || err != nil {
				return
			}
		}
	}
}

// Create adds a record, as Query.Create, and returns it typed. Values are
// a map, as REST takes them, so a write names only the fields it sets; a
// value may be a generated type (a blocks item, a Date, a Decimal, a Ref),
// and is sent as its JSON form, with an expanded Ref as its ID.
//
//	pannier.Of[content.Page](cms.System("Import")).Create(ctx, map[string]any{
//		"title":    "Contact",
//		"sections": []content.PageSectionsItem{{Hero: &content.HeroBlock{Heading: "Write to us"}}},
//	})
func (t *TypedQuery[T]) Create(ctx context.Context, values map[string]any) (T, error) {
	in, err := t.writeValues(values)
	if err != nil {
		var zero T
		return zero, err
	}
	return t.decoded(t.q.Create(ctx, in))
}

// Update changes the fields in values, as Query.Update. Values are read as
// Create reads them.
func (t *TypedQuery[T]) Update(ctx context.Context, id string, values map[string]any) (T, error) {
	in, err := t.writeValues(values)
	if err != nil {
		var zero T
		return zero, err
	}
	return t.decoded(t.q.Update(ctx, id, in))
}

// writeValues returns values as the REST API would receive them: through
// their JSON form, with numbers kept exactly as written, and the record or
// media item of an expanded relation or media field replaced by its ID.
func (t *TypedQuery[T]) writeValues(values map[string]any) (map[string]any, error) {
	data, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if c := t.q.c.registry().Collection(t.q.collection); c != nil {
		linksAsIDs(c.Fields, out)
	}
	return out, nil
}

// linksAsIDs replaces expanded records in the relation, many-to-many and
// media fields among values, and inside their groups and blocks, with IDs.
func linksAsIDs(fields []*schema.Field, values map[string]any) {
	for _, f := range fields {
		v, ok := values[f.Name]
		if !ok {
			continue
		}
		list, _ := v.([]any)
		switch f.Kind {
		case schema.KindRelation, schema.KindMedia:
			values[f.Name] = idOf(v)
		case schema.KindRelations:
			for i := range list {
				list[i] = idOf(list[i])
			}
		case schema.KindGroup, schema.KindBlocks:
			for _, item := range list {
				if m, ok := item.(map[string]any); ok {
					if sub, known := f.ItemFieldsOf(m); known {
						linksAsIDs(sub, m)
					}
				}
			}
		}
	}
}

func idOf(v any) any {
	if m, ok := v.(map[string]any); ok {
		if id, ok := m["id"].(string); ok {
			return id
		}
	}
	return v
}

// Delete deletes the record with this ID, as Query.Delete.
func (t *TypedQuery[T]) Delete(ctx context.Context, id string) error { return t.q.Delete(ctx, id) }

// Publish publishes the record with this ID, as Query.Publish.
func (t *TypedQuery[T]) Publish(ctx context.Context, id string, opts ...store.PublishOptions) (T, error) {
	return t.decoded(t.q.Publish(ctx, id, opts...))
}

// Unpublish takes the record with this ID off the site, as Query.Unpublish.
func (t *TypedQuery[T]) Unpublish(ctx context.Context, id string) (T, error) {
	return t.decoded(t.q.Unpublish(ctx, id))
}

// Schedule sets when the record is published or unpublished, as
// Query.Schedule.
func (t *TypedQuery[T]) Schedule(ctx context.Context, id string, in store.ScheduleInput) ([]store.Schedule, error) {
	return t.q.Schedule(ctx, id, in)
}

// CancelSchedule removes the record's schedule, as Query.CancelSchedule.
func (t *TypedQuery[T]) CancelSchedule(ctx context.Context, id string, action store.ScheduleAction) error {
	return t.q.CancelSchedule(ctx, id, action)
}

// Restore makes the record what it was at version n, as Query.Restore.
func (t *TypedQuery[T]) Restore(ctx context.Context, id string, n int64) (T, error) {
	return t.decoded(t.q.Restore(ctx, id, n))
}

func (t *TypedQuery[T]) decoded(r store.Record, err error) (T, error) {
	if err != nil {
		var zero T
		return zero, err
	}
	return t.decode(r)
}

// decode reads r into a T through its JSON form. A field the type does not
// know (it was added after the types were generated) is ignored; a value
// that does not fit (a field's kind changed) is an error that says to
// generate the types again.
func (t *TypedQuery[T]) decode(r store.Record) (T, error) {
	var out T
	data, err := json.Marshal(r)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("pannier: a record of %s does not fit %T; run pannier:generate --go again: %w", t.q.collection, out, err)
	}
	return out, nil
}
