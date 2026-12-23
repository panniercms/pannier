package pannier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/validation"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Op is a filter operator, as in the REST API's filter[<path>][<op>]
// (ADR 0023). Each field kind takes some of them; a wrong one is an
// InvalidError with the API's message.
type Op string

// The filter operators, one for each of store.FilterOperators.
const (
	Eq       Op = "eq"       // equal to the value
	Ne       Op = "ne"       // not equal; keeps records where the field is empty
	In       Op = "in"       // equal to one of the values
	Nin      Op = "nin"      // equal to none of the values; keeps empty ones
	Lt       Op = "lt"       // less than
	Lte      Op = "lte"      // less than or equal to
	Gt       Op = "gt"       // greater than
	Gte      Op = "gte"      // greater than or equal to
	Contains Op = "contains" // contains the text, ignoring case
	Starts   Op = "starts"   // starts with the text, ignoring case
	Null     Op = "null"     // empty (true) or set (false)
	Any      Op = "any"      // a many-to-many field links to any of the IDs
	All      Op = "all"      // links to all of them
	None     Op = "none"     // links to none of them
)

// Page is one page of records.
type Page struct {
	Items  []store.Record `json:"data"`
	Total  int            `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
}

// Pages returns how many pages of Limit records the matches fill.
func (p Page) Pages() int {
	if p.Limit <= 0 {
		return 0
	}
	return (p.Total + p.Limit - 1) / p.Limit
}

// HasMore reports whether more records match after this page.
func (p Page) HasMore() bool { return p.Offset+len(p.Items) < p.Total }

// Query reads, and writes, the records of one collection as one actor. Its
// methods return a new query and leave the one they are called on as it
// was, so a base query may be kept in a variable and shared between
// goroutines.
//
// The options are the REST API's: Where is filter[...], Expand is expand,
// Fields is fields, Sort is sort, Limit and Offset are limit and offset,
// Search is search, Draft is draft, Locale is locale and Fallback is
// fallback. They go to the same store code, so
// the same mistakes give the same *store.InvalidError, keyed by the query
// parameter the API would have used ("filter[tags.name]", "sort").
type Query struct {
	c          *Content
	collection string
	opts       store.ListOptions
	// problems are values Where could not use, keyed by the filter's
	// parameter.
	problems validation.Errors
}

// Where keeps the records whose field at path matches op and values. A
// path names a field ("slug"), the system fields id, _created_at or
// _updated_at, _first_published_at in a collection with drafts, or a field
// of what a relation, many-to-many or media field points to ("tags.name",
// "cover.mime_type").
//
// Values may be strings, integers, floats, booleans, time.Time (as UTC RFC
// 3339, or 2006-01-02 for a date field), anything with a String method, and
// slices of these for In, Nin, Any, All and None. Null takes true (empty) or
// false (set). Conditions are joined with AND; there is no OR, as in the
// API.
func (q *Query) Where(path string, op Op, values ...any) *Query {
	n := q.clone()
	f := store.Filter{Path: path, Op: string(op)}
	if op == Eq {
		// filter[slug]=x in the API; errors are keyed the same way.
		f.Op = ""
	}
	texts, problem := filterTexts(q.c.registry(), q.collection, path, values)
	if problem != "" {
		n.problems = slices.Clone(n.problems)
		n.problems.Add(f.Param(), problem)
		return n
	}
	f.Values = texts
	n.opts.Filters = append(slices.Clip(n.opts.Filters), f)
	return n
}

// Search keeps the records whose title field contains text, ignoring case,
// as the API's search parameter does.
func (q *Query) Search(text string) *Query {
	n := q.clone()
	n.opts.Search = text
	return n
}

// Expand replaces the IDs in relation, many-to-many and media fields with
// the records or media items they point to, as the API's expand does:
// "author", "room.photo.image" (three hops at most), "sections.image" (a field
// inside a group's or blocks field's items). The actor must be allowed to
// read each collection expanded into.
func (q *Query) Expand(paths ...string) *Query {
	n := q.clone()
	n.opts.Expand = append(slices.Clip(n.opts.Expand), paths...)
	return n
}

// Fields narrows each record to these fields, and id, as the API's fields
// does. "author.name" keeps only the name of the expanded author.
func (q *Query) Fields(names ...string) *Query {
	n := q.clone()
	n.opts.Fields = append(slices.Clip(n.opts.Fields), names...)
	return n
}

// Sort orders the records by a field or system field; a leading "-" sorts
// in descending order. The default is "-_created_at".
func (q *Query) Sort(field string) *Query {
	n := q.clone()
	n.opts.Sort = field
	return n
}

// Limit sets how many records List returns: 1 to 100, 25 by default.
func (q *Query) Limit(n int) *Query {
	c := q.clone()
	c.opts.Limit = n
	return c
}

// Offset skips that many records.
func (q *Query) Offset(n int) *Query {
	c := q.clone()
	c.opts.Offset = n
	return c
}

// Draft reads working copies of collections with drafts, records never
// published included, rather than their published copies. It needs the
// preview action ("Read drafts"): always allowed for System, refused for
// Site and Public.
func (q *Query) Draft(draft bool) *Query {
	n := q.clone()
	n.opts.Draft = draft
	return n
}

// Release reads published copies with this release laid over them (ADR
// 0031): what the site shows once it is published. It needs an actor that
// may read releases and preview the collections; it is ignored with Draft.
// "" reads the site as it is.
func (q *Query) Release(id string) *Query {
	n := q.clone()
	n.opts.Release = id
	return n
}

// Locale reads, and writes, the record in one locale (ADR 0029), such as
// "de": localized fields hold that locale's values, falling back along
// its chain to the default locale's, and each record has _locale, _locales
// and _fallback. "*" reads every locale, each localized field an object
// keyed by locale code (store.ByLocale), and writes them the same way. ""
// is the default locale. A write in a locale changes that locale's
// localized values and the shared fields, which are the same in every
// locale. A locale that is not configured is a *store.InvalidError keyed
// by "locale".
func (q *Query) Locale(code string) *Query {
	n := q.clone()
	n.opts.Locale = code
	return n
}

// Fallback(false) reads only the locale's own values: a localized field
// without one is nil rather than its fallback's. Fallback is on by default.
func (q *Query) Fallback(fallback bool) *Query {
	n := q.clone()
	n.opts.NoFallback = !fallback
	return n
}

func (q *Query) clone() *Query {
	n := *q
	return &n
}

// check returns the query's own problems, then the actor's.
func (q *Query) check() error {
	if err := q.c.canRead(q.opts.Draft); err != nil {
		return err
	}
	if len(q.problems) > 0 {
		return &store.InvalidError{Errors: slices.Clone(q.problems)}
	}
	return nil
}

// List returns one page of the records that match.
func (q *Query) List(ctx context.Context) (Page, error) {
	if q.scoped() {
		// A preview token reads one record; lists are published copies.
		return q.published().List(ctx)
	}
	if err := q.check(); err != nil {
		return Page{}, err
	}
	page, err := q.c.g.store.List(ctx, q.c.p, q.collection, q.opts)
	if err != nil {
		return Page{}, err
	}
	return Page{Items: page.Items, Total: page.Total, Limit: page.Limit, Offset: page.Offset}, nil
}

// First returns the first record that matches, or an error that is
// store.ErrNotFound when none does. It reads the record as Get does, so a
// record of a collection with SEO has its _seo, which a list leaves out.
func (q *Query) First(ctx context.Context) (store.Record, error) {
	if q.scoped() {
		return q.previewFirst(ctx)
	}
	if c := q.c.registry().Collection(q.collection); c != nil && c.SEO != nil && len(q.opts.Fields) == 0 {
		find := q.Limit(1)
		find.opts.Fields, find.opts.Expand = []string{"id"}, nil
		page, err := find.List(ctx)
		if err != nil {
			return nil, err
		}
		if len(page.Items) == 0 {
			return nil, store.ErrNotFound
		}
		return q.Get(ctx, page.Items[0]["id"].(string))
	}
	page, err := q.Limit(1).List(ctx)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return nil, store.ErrNotFound
	}
	return notePage(ctx, q.collection, q.opts.Draft)(page.Items[0], nil)
}

// Get returns the record with this ID, shaped by Expand and Fields and
// read from working copies when Draft is set. Where, Search, Sort, Limit
// and Offset do not apply. An unknown ID, or a record that is not published
// in a read of published copies, is store.ErrNotFound.
func (q *Query) Get(ctx context.Context, id string) (store.Record, error) {
	if q.scoped() {
		if q.previews(id) {
			return q.previewRead(ctx)
		}
		return q.published().Get(ctx, id)
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	return notePage(ctx, q.collection, q.opts.Draft)(q.c.g.store.Get(ctx, q.c.p, q.collection, id, q.readOptions()))
}

// AtPath returns the record of a tree collection (ADR 0040) at path, such
// as "/about/team", shaped and read as Get reads one: from working copies
// when Draft is set, in the query's locale. It is what a monolith's
// catch-all route calls:
//
//	page, err := cms.Collection("pages").AtPath(ctx, r.PathValue("path"))
//
// The path may be decoded or percent-encoded, with or without a trailing
// slash. A path no page has, or a page that is not on the site (an
// ancestor is not published), is store.ErrNotFound.
func (q *Query) AtPath(ctx context.Context, path string) (store.Record, error) {
	if q.scoped() {
		return q.previewAtPath(ctx, path)
	}
	if err := q.check(); err != nil {
		return nil, err
	}
	return notePage(ctx, q.collection, q.opts.Draft)(q.c.g.store.AtPath(ctx, q.c.p, q.collection, path, q.readOptions()))
}

// allPageSize is how many records All reads at a time.
const allPageSize = 100

// All returns every record that matches, reading a page of 100 at a time,
// for sitemaps, feeds and exports. Limit and Offset do not apply. It stops
// at the first error, which it yields with a nil record.
//
//	for article, err := range q.All(ctx) {
//		if err != nil {
//			return err
//		}
//		…
//	}
func (q *Query) All(ctx context.Context) iter.Seq2[store.Record, error] {
	return func(yield func(store.Record, error) bool) {
		for offset := 0; ; {
			page, err := q.Limit(allPageSize).Offset(offset).List(ctx)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, r := range page.Items {
				if !yield(r, nil) {
					return
				}
			}
			offset += len(page.Items)
			if len(page.Items) < allPageSize || offset >= page.Total {
				return
			}
		}
	}
}

func (q *Query) readOptions() store.ReadOptions {
	return store.ReadOptions{Expand: q.opts.Expand, Fields: q.opts.Fields, Draft: q.opts.Draft, Locale: q.opts.Locale, NoFallback: q.opts.NoFallback, Release: q.opts.Release}
}

// Create validates values and adds a record, as the API's create does. In
// a collection with drafts it starts as a draft; "_publish": true publishes
// it too.
//
// Options, when given, make a create from the site safe to repeat
// (IdempotencyKey) and name the record's owner (Owner), for example a
// booking made as the system for a guest (ADR 0050):
//
//	rec, err := pannier.From(r).System("Booking page").Collection("bookings").
//		Create(r, values, store.CreateOptions{IdempotencyKey: in.Key})
func (q *Query) Create(ctx context.Context, values map[string]any, opts ...store.CreateOptions) (store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	if len(opts) > 0 {
		return q.c.g.store.CreateWith(q.c.origin(ctx), q.c.p, q.collection, q.opts.Locale, values, opts[0])
	}
	return q.c.g.store.CreateIn(q.c.origin(ctx), q.c.p, q.collection, q.opts.Locale, values)
}

// Update changes the fields in values of the record with this ID.
func (q *Query) Update(ctx context.Context, id string, values map[string]any) (store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	return q.c.g.store.UpdateIn(q.c.origin(ctx), q.c.p, q.collection, id, q.opts.Locale, values)
}

// DeleteLocale removes the values of the record with this ID in one
// locale, which then reads its fallback's, and returns the record in that
// locale. The default locale cannot be removed; delete the record instead.
func (q *Query) DeleteLocale(ctx context.Context, id, locale string) (store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	return q.c.g.store.DeleteLocale(q.c.origin(ctx), q.c.p, q.collection, id, locale)
}

// Delete deletes the record with this ID. A record others still point to
// is a *store.ConflictError.
func (q *Query) Delete(ctx context.Context, id string) error {
	if err := q.c.canWrite(); err != nil {
		return err
	}
	return q.c.g.store.Delete(q.c.origin(ctx), q.c.p, q.collection, id)
}

// Publish publishes the record with this ID, in a collection with drafts.
// Options, when given, check the version the caller saw or publish an
// earlier version (store.PublishOptions).
func (q *Query) Publish(ctx context.Context, id string, opts ...store.PublishOptions) (store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	var o store.PublishOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return q.c.g.store.Publish(q.c.origin(ctx), q.c.p, q.collection, id, o)
}

// Unpublish takes the record with this ID off the site.
func (q *Query) Unpublish(ctx context.Context, id string) (store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	return q.c.g.store.Unpublish(q.c.origin(ctx), q.c.p, q.collection, id)
}

// Schedule sets when the record with this ID is published or unpublished,
// and returns its schedules (store.Store.SetSchedule).
func (q *Query) Schedule(ctx context.Context, id string, in store.ScheduleInput) ([]store.Schedule, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	return q.c.g.store.SetSchedule(q.c.origin(ctx), q.c.p, q.collection, id, in)
}

// CancelSchedule removes the record's schedule of one kind, or both when
// action is "".
func (q *Query) CancelSchedule(ctx context.Context, id string, action store.ScheduleAction) error {
	if err := q.c.canWrite(); err != nil {
		return err
	}
	return q.c.g.store.CancelSchedule(q.c.origin(ctx), q.c.p, q.collection, id, action)
}

// Versions returns every version of the record with this ID, newest first,
// as the API's /versions does: a deleted record's too. In a collection with
// drafts it needs the preview action, since versions hold working copies.
func (q *Query) Versions(ctx context.Context, id string) ([]version.Version, error) {
	if err := q.c.canRead(true); err != nil {
		return nil, err
	}
	return q.c.g.store.History(ctx, q.c.p, q.collection, id)
}

// Restore makes the record with this ID what it was at version n, as a new
// version.
func (q *Query) Restore(ctx context.Context, id string, n int64) (store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	return q.c.g.store.Restore(q.c.origin(ctx), q.c.p, q.collection, id, n)
}

// Comments returns the comment threads of the record with this ID (ADR
// 0031, phase 3a; store.Store.Threads). The site reader has none: comments
// are about working copies.
func (q *Query) Comments(ctx context.Context, id string, tq ...store.ThreadsQuery) ([]store.Thread, error) {
	if err := q.c.canRead(true); err != nil {
		return nil, err
	}
	var o store.ThreadsQuery
	if len(tq) > 0 {
		o = tq[0]
	}
	return q.c.g.store.Threads(ctx, q.c.p, q.collection, id, o)
}

// Comment starts a thread on the record with this ID, about the whole
// record or the field in.Path, and returns it.
func (q *Query) Comment(ctx context.Context, id string, in store.CommentInput) (store.Thread, error) {
	if err := q.c.canWrite(); err != nil {
		return store.Thread{}, err
	}
	return q.c.g.store.StartThread(q.c.origin(ctx), q.c.p, q.collection, id, in)
}

// Reply adds a comment to a thread of the record with this ID, and returns
// the thread.
func (q *Query) Reply(ctx context.Context, id, thread string, in store.CommentInput) (store.Thread, error) {
	if err := q.c.canWrite(); err != nil {
		return store.Thread{}, err
	}
	return q.c.g.store.Reply(q.c.origin(ctx), q.c.p, q.collection, id, thread, in)
}

// EditComment changes the text, and who is mentioned, of one of the
// actor's own comments.
func (q *Query) EditComment(ctx context.Context, id, comment string, in store.CommentInput) (store.Thread, error) {
	if err := q.c.canWrite(); err != nil {
		return store.Thread{}, err
	}
	return q.c.g.store.EditComment(q.c.origin(ctx), q.c.p, q.collection, id, comment, in)
}

// DeleteComment deletes a comment, or with a thread's first comment the
// thread.
func (q *Query) DeleteComment(ctx context.Context, id, comment string) error {
	if err := q.c.canWrite(); err != nil {
		return err
	}
	return q.c.g.store.DeleteComment(q.c.origin(ctx), q.c.p, q.collection, id, comment)
}

// ResolveThread resolves a thread of the record with this ID, and
// ReopenThread opens it again.
func (q *Query) ResolveThread(ctx context.Context, id, thread string) (store.Thread, error) {
	if err := q.c.canWrite(); err != nil {
		return store.Thread{}, err
	}
	return q.c.g.store.ResolveThread(q.c.origin(ctx), q.c.p, q.collection, id, thread)
}

// ReopenThread: see ResolveThread.
func (q *Query) ReopenThread(ctx context.Context, id, thread string) (store.Thread, error) {
	if err := q.c.canWrite(); err != nil {
		return store.Thread{}, err
	}
	return q.c.g.store.ReopenThread(q.c.origin(ctx), q.c.p, q.collection, id, thread)
}

// SingleQuery reads the one record of a single collection, such as site
// settings.
type SingleQuery struct {
	q Query
}

// Expand expands fields of the record, as Query.Expand.
func (s *SingleQuery) Expand(paths ...string) *SingleQuery {
	return &SingleQuery{q: *s.q.Expand(paths...)}
}

// Fields narrows the record, as Query.Fields.
func (s *SingleQuery) Fields(names ...string) *SingleQuery {
	return &SingleQuery{q: *s.q.Fields(names...)}
}

// Draft reads the working copy, as Query.Draft.
func (s *SingleQuery) Draft(draft bool) *SingleQuery {
	return &SingleQuery{q: *s.q.Draft(draft)}
}

// Locale reads the record in a locale, as Query.Locale.
func (s *SingleQuery) Locale(code string) *SingleQuery {
	return &SingleQuery{q: *s.q.Locale(code)}
}

// Fallback turns fallback off or on, as Query.Fallback.
func (s *SingleQuery) Fallback(fallback bool) *SingleQuery {
	return &SingleQuery{q: *s.q.Fallback(fallback)}
}

// Get returns the record, or an error that is store.ErrNotFound when it has
// not been made (or, with drafts, published) yet.
func (s *SingleQuery) Get(ctx context.Context) (store.Record, error) {
	if c := s.q.c.registry().Collection(s.q.collection); c != nil && !c.Single {
		return nil, fmt.Errorf("pannier: %s is not a single collection; read it with Collection", s.q.collection)
	}
	return s.q.First(ctx)
}

// Update changes the fields in values of the single's record, in the locale
// Locale chose, as Query.Update does: the same permission, validation and
// version. Expand, Fields, Draft and Fallback do not apply. A single whose
// record has not been made yet is store.ErrNotFound; make it with
// Collection(name).Create.
func (s *SingleQuery) Update(ctx context.Context, values map[string]any) (store.Record, error) {
	c := s.q.c.registry().Collection(s.q.collection)
	if c != nil && !c.Single {
		return nil, fmt.Errorf("pannier: %s is not a single collection; update it with Collection", s.q.collection)
	}
	if err := s.q.c.canWrite(); err != nil {
		return nil, err
	}
	// The record's working copy, which a single with drafts has before it
	// is first published.
	find := store.ListOptions{Limit: 1, Fields: []string{"id"}, Draft: c != nil && c.Drafts}
	page, err := s.q.c.g.store.List(ctx, s.q.c.p, s.q.collection, find)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return nil, store.ErrNotFound
	}
	id, _ := page.Items[0]["id"].(string)
	return s.q.Update(ctx, id, values)
}

// filterTexts writes a filter's values as the text the store parses, which
// is what the API receives, or returns why a value cannot be used.
func filterTexts(reg *schema.Registry, collection, path string, values []any) ([]string, string) {
	date := endsAtDate(reg, collection, path)
	texts := make([]string, 0, len(values))
	for _, v := range values {
		rv := reflect.ValueOf(v)
		if v != nil && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) && rv.Type().Elem().Kind() != reflect.Uint8 {
			for i := range rv.Len() {
				text, problem := filterText(rv.Index(i).Interface(), date)
				if problem != "" {
					return nil, problem
				}
				texts = append(texts, text)
			}
			continue
		}
		text, problem := filterText(v, date)
		if problem != "" {
			return nil, problem
		}
		texts = append(texts, text)
	}
	return texts, ""
}

// filterText writes one value. date says the path ends at a date field.
func filterText(v any, date bool) (string, string) {
	switch x := v.(type) {
	case nil:
		return "", "A filter value cannot be nil. Use pannier.Null with true to find empty values."
	case string:
		return x, ""
	case bool:
		return strconv.FormatBool(x), ""
	case time.Time:
		if date {
			return x.Format(time.DateOnly), ""
		}
		return x.UTC().Format(time.RFC3339Nano), ""
	case *time.Time:
		if x == nil {
			return filterText(nil, date)
		}
		return filterText(*x, date)
	case json.Number:
		return x.String(), ""
	case fmt.Stringer:
		return x.String(), ""
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), ""
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10), ""
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'f', -1, 64), ""
	case reflect.String:
		return rv.String(), ""
	case reflect.Bool:
		return strconv.FormatBool(rv.Bool()), ""
	case reflect.Pointer:
		if rv.IsNil() {
			return filterText(nil, date)
		}
		return filterText(rv.Elem().Interface(), date)
	}
	return "", fmt.Sprintf("A filter value cannot be a %T.", v)
}

// endsAtDate reports whether path ends at a date field of collection, or
// of the collection a relation in it points to.
func endsAtDate(reg *schema.Registry, collection, path string) bool {
	c := reg.Collection(collection)
	if c == nil {
		return false
	}
	head, rest, through := strings.Cut(path, ".")
	f := c.Field(head)
	if through {
		if f == nil || (f.Kind != schema.KindRelation && f.Kind != schema.KindRelations) {
			return false
		}
		if c = reg.Collection(f.Target); c == nil {
			return false
		}
		f = c.Field(rest)
	}
	return f != nil && f.Kind == schema.KindDate
}

// Reads with a preview token (ADR 0032). A Content made from a token
// (Pannier.Reader) reads the working copy of the token's one record, with
// the editor's unsaved values laid over it, when a query asks for drafts;
// every other record, and every list, is read as published, so a page
// shows the record being edited among what visitors see.

// scoped reports whether the query reads drafts with a preview token.
func (q *Query) scoped() bool { return q.c.pv != nil && q.opts.Draft }

// previews reports whether id is the record the token previews.
func (q *Query) previews(id string) bool {
	return q.collection == q.c.pv.Collection && id == q.c.pv.Record
}

// published returns the query reading published copies.
func (q *Query) published() *Query {
	n := q.clone()
	n.opts.Draft = false
	return n
}

// unscoped returns the query as the token's user, without the token's
// scope, for finding the record among the working copies.
func (q *Query) unscoped() *Query {
	n := q.clone()
	n.c = &Content{g: q.c.g, p: q.c.p}
	return n
}

// previewRead reads the token's record, shaped by the query.
func (q *Query) previewRead(ctx context.Context) (store.Record, error) {
	return notePage(ctx, q.collection, true)(q.c.g.readPreview(ctx, q.c.p, *q.c.pv, q.readOptions()))
}

// previewFirst returns the token's record when it matches the query's
// filters as saved, and otherwise the first published record that does.
func (q *Query) previewFirst(ctx context.Context) (store.Record, error) {
	if q.collection == q.c.pv.Collection {
		find := q.unscoped().Where("id", Eq, q.c.pv.Record).Limit(1)
		find.opts.Fields, find.opts.Expand = []string{"id"}, nil
		page, err := find.List(ctx)
		if err != nil {
			return nil, err
		}
		if len(page.Items) > 0 {
			return q.previewRead(ctx)
		}
	}
	return q.published().First(ctx)
}

// previewAtPath returns the token's record when it is the tree page at
// path, and otherwise the published page there.
func (q *Query) previewAtPath(ctx context.Context, path string) (store.Record, error) {
	if q.collection == q.c.pv.Collection {
		find := q.unscoped()
		find.opts.Fields, find.opts.Expand = []string{"id"}, nil
		r, err := find.AtPath(ctx, path)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if id, _ := r["id"].(string); id != "" && q.previews(id) {
			return q.previewRead(ctx)
		}
	}
	return q.published().AtPath(ctx, path)
}

// Duplicate copies the record with this ID, as the admin's Duplicate and
// POST /api/v1/{collection}/{id}/duplicate do (store.Store.Duplicate), and
// returns the copies, the record's first. In a collection with drafts
// they start as drafts. Options copy a tree page's subpages too, or write
// the copy's title another way; without CopyTitle, a localized title gets
// each locale's word ("About (copy)", "Σχετικά (αντίγραφο)") and one that
// is not localized the site's admin language's.
func (q *Query) Duplicate(ctx context.Context, id string, opts ...store.DuplicateOptions) ([]store.Record, error) {
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	var o store.DuplicateOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.CopyTitle == nil {
		o.CopyTitle = q.c.g.copyTitle("")
	}
	return q.c.g.store.Duplicate(q.c.origin(ctx), q.c.p, q.collection, id, o)
}
