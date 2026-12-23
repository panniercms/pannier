// Package store reads and writes records, and keeps the database schema in
// line with the models.
//
// Every write goes through Store: it checks permissions, validates input,
// writes the row and appends a version, all in one transaction. Nothing else
// in Pannier writes to collection tables, which is what lets the version
// history be trusted.
//
// The store uses Laravel Go's database packages (go.laravel.com/db and
// go.laravel.com/schema) for queries and schema changes, so the same code runs
// on SQLite and PostgreSQL. It does not use any HTTP or framework packages.
package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/validation"
	"golang.org/x/sync/singleflight"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Record is one record's values by field name, including the system fields
// (id, _version, _created_at, _updated_at, _created_by, _updated_by; see
// schema.SystemFields). Times are RFC 3339 strings in UTC, so a Record is
// exactly what the API returns. A version snapshot holds the same values,
// with the system fields under their column names (see clean).
type Record = map[string]any

// Store reads and writes the records of a registry's collections.
type Store struct {
	reg *schema.Registry
	// listStats counts the lists the store runs, for index suggestions
	// (ADR 0049, list_stats.go).
	listStats *listStats
	types     map[string]reflect.Type
	// sideTypes are the row types of the locales tables (locales.go).
	sideTypes  map[string]reflect.Type
	auth       access.Authorizer
	hooks      []hook
	dispatch   func(context.Context, Event) error
	media      *MediaOptions
	clock      func(context.Context) time.Time
	principals PrincipalLookup
	// itemTargets lists what references inside items can point at:
	// collection names and access.Media.
	itemTargets map[string]bool
	// workers holds a slot for each variant being made, and flight joins
	// requests for the same variant (ADR 0026).
	workers chan struct{}
	flight  singleflight.Group
	// computer works out computed keys such as _url (computed.go).
	computer Computer
	// spamRetention is how long submissions kept as spam stay
	// (submissions.go).
	spamRetention time.Duration
	// released queues the notifications of submissions taken out of spam.
	released func(context.Context, []Submission) error
	// files is the disk of the files visitors send with forms
	// (submission_files.go), or nil.
	files *submissionFiles
	// erased hears of the submissions an erasure deleted (submissions.go).
	erased func(context.Context, []string) error
	// commented hears of new and edited comments (the root package's
	// notifications.go), and resolved of threads resolved and reopened.
	commented func(context.Context, CommentChange) error
	resolved  func(context.Context, ThreadChange) error
	// reviewed hears of stage moves and reviews (notifications.go).
	reviewed  func(context.Context, ReviewChange) error
	onRelease func(context.Context, ReleaseChange) error
	// inner is the authorizer as given, before Scoped wraps it, and roles
	// loads the roles whose field rules apply (fields.go).
	inner access.Authorizer
	roles func(context.Context) (access.Policy, error)
}

// Option configures a Store.
type Option func(*Store)

// WithAuthorizer makes the store ask a for every permission decision. The
// default is a policy with access.DefaultRoles.
func WithAuthorizer(a access.Authorizer) Option {
	return func(s *Store) { s.auth = a }
}

// WithClock makes the store read the current time from now when it
// decides whether a schedule lies in the future. The default is time.Now;
// Pannier passes Laravel Go's clock, which tests can move.
func WithClock(now func(context.Context) time.Time) Option {
	return func(s *Store) { s.clock = now }
}

// New returns a store for the collections in reg.
func New(reg *schema.Registry, options ...Option) *Store {
	s := &Store{
		reg: reg, types: map[string]reflect.Type{}, sideTypes: map[string]reflect.Type{}, auth: access.NewPolicy(access.DefaultRoles()...),
		clock:       func(context.Context) time.Time { return time.Now() },
		itemTargets: itemTargets(reg),
		listStats:   newListStats(),
	}
	for _, c := range reg.Collections() {
		s.types[c.Name] = rowType(c)
		if c.IsLocalized() {
			s.sideTypes[c.Name] = sideType(c)
		}
	}
	for _, o := range options {
		o(s)
	}
	// A token's scopes narrow whatever the authorizer allows (ADR 0031).
	s.inner = s.auth
	s.auth = access.Scoped(s.auth)
	return s
}

// Authorizer returns the authorizer the store asks.
func (s *Store) Authorizer() access.Authorizer { return s.auth }

// Can asks the store's authorizer whether p may perform action on subject.
func (s *Store) Can(ctx context.Context, p access.Principal, action access.Action, subject string) access.Decision {
	return s.auth.Decide(ctx, p, action, subject)
}

// Registry returns the collections the store serves.
func (s *Store) Registry() *schema.Registry { return s.reg }

// Errors returned by the store. Use errors.Is and errors.As to tell them
// apart; the HTTP layer maps each one to a status code.
//
// ErrNotFound, InvalidError, DeniedError and ConflictError also have a
// StatusCode method (404, 422, 403 and 409), so an application handler that
// fails with one through Laravel Go's web.Fail answers with that status
// (ADR 0030). The method returns a plain int: the store imports nothing from
// the HTTP layer.
var (
	ErrUnknownCollection = errors.New("store: unknown collection")
	// ErrNotFound is a value of an unexported type, so that it can have a
	// StatusCode method; errors.Is works with it as with any sentinel.
	ErrNotFound error = notFoundError{}
	// ErrDeactivated is returned by a PrincipalLookup for a user who is
	// deactivated (ADR 0038): a schedule they set fails when due.
	ErrDeactivated = errors.New("store: the user is deactivated")
	// ErrNoDrafts is returned when publishing, unpublishing or scheduling
	// a record of a collection without drafts, whose saves are all
	// published already.
	ErrNoDrafts = errors.New("store: the collection has no drafts")
)

// notFoundError is ErrNotFound's type.
type notFoundError struct{}

func (notFoundError) Error() string { return "store: record not found" }

// StatusCode returns 404, Not Found.
func (notFoundError) StatusCode() int { return 404 }

// InvalidError reports input that failed validation.
type InvalidError struct {
	// Errors are the messages by field, in English: the API answers with
	// them.
	Errors validation.Errors
	// Problems are the same messages with their keys, which the admin
	// writes in the editor's language (ADR 0036). They are nil for errors
	// a developer wrote, such as a hook's Invalid, which are shown as
	// written.
	Problems i18n.Problems
}

// NewInvalidError returns the InvalidError of problems: their English as
// Errors, and the problems themselves.
func NewInvalidError(problems i18n.Problems) *InvalidError {
	var errs validation.Errors
	for _, p := range problems {
		errs.Add(p.Field, i18n.English(p.Message))
	}
	return &InvalidError{Errors: errs, Problems: problems}
}

// invalidField is NewInvalidError for one problem.
func invalidField(field string, m i18n.Message) *InvalidError {
	var p i18n.Problems
	p.Add(field, m)
	return NewInvalidError(p)
}

// Error names the first field and its first message, and how many more
// messages follow: "store: title: The title field is required. (and 1
// more)". Messages name fields and rules, never the values sent, so the
// text is safe to log. Without fields it is "store: the given data was
// invalid".
func (e *InvalidError) Error() string {
	field, first, found, more := "", "", false, 0
	for name, messages := range e.Errors.All() {
		for _, m := range messages {
			if !found {
				field, first, found = name, m, true
				continue
			}
			more++
		}
	}
	if !found {
		return "store: the given data was invalid"
	}
	text := "store: " + first
	if field != "" {
		text = "store: " + field + ": " + first
	}
	if more > 0 {
		text += fmt.Sprintf(" (and %d more)", more)
	}
	return text
}

// StatusCode returns 422, Unprocessable Content.
func (e *InvalidError) StatusCode() int { return 422 }

// DeniedError reports a permission check that failed.
type DeniedError struct {
	Decision access.Decision
}

func (e *DeniedError) Error() string { return e.Decision.Reason }

// StatusCode returns 403, Forbidden.
func (e *DeniedError) StatusCode() int { return 403 }

// ConflictError reports a write that would break another record, such as
// deleting an author that articles still point to.
type ConflictError struct {
	// Message says what is in the way, in English: the API answers with it.
	Message string
	// Text is Message with its key, which the admin writes in the
	// editor's language (ADR 0036); the zero Message for a conflict a
	// developer wrote, such as a hook's Conflict, which is shown as
	// written.
	Text i18n.Message
}

// NewConflictError returns the ConflictError of m.
func NewConflictError(m i18n.Message) *ConflictError {
	return &ConflictError{Message: i18n.English(m), Text: m}
}

func (e *ConflictError) Error() string { return e.Message }

// StatusCode returns 409, Conflict.
func (e *ConflictError) StatusCode() int { return 409 }

// ListOptions narrows and orders a list of records.
type ListOptions struct {
	// Limit caps the number of records returned: 1 to 100, default 25.
	Limit int
	// Offset skips that many records.
	Offset int
	// Sort names a field or system field to order by. A leading "-" sorts
	// in descending order. The default is "-_created_at". A collection with
	// drafts may also sort by _first_published_at, and a read of its
	// published copies by _published_at. Records with the same value keep
	// the order of their IDs.
	Sort string
	// Search keeps records whose title field contains this text, ignoring
	// case: the title in Locale, or for schema.AllLocales in any locale.
	Search string
	// Filters keep the records that match every one of them, at most
	// MaxFilters.
	Filters []Filter
	// Expand and Fields shape each record, as in ReadOptions.
	Expand []string
	Fields []string
	// Draft reads working copies, as in ReadOptions.
	Draft bool
	// Locale and NoFallback read localized fields in a locale, as in
	// ReadOptions. Filters, sorting and search compare the values in it.
	Locale     string
	NoFallback bool
	// Release reads through a release, as in ReadOptions.
	Release string
	// Status keeps the working copies with any of these publishing
	// states: StatusDraft, StatusPublished, StatusChanged or
	// StatusScheduled. It needs Draft and a collection with drafts. The
	// admin's table filters with it; the REST API does not offer it.
	Status []string
}

// Page is one page of records.
type Page struct {
	Items  []Record `json:"data"`
	Total  int      `json:"total"`
	Limit  int      `json:"limit"`
	Offset int      `json:"offset"`
}

// List returns one page of records.
//
// Mistakes in the options (an unknown field, an operator a field does not
// take, a value of the wrong type) are reported together in an
// InvalidError keyed by the query parameter: "sort", "filter[body]",
// "expand" or "fields". Filtering through or expanding into a collection the
// principal may not read is a DeniedError.
//
// For a collection with drafts, List returns published copies unless
// opts.Draft asks for the working copies, which needs the preview action.
func (s *Store) List(ctx context.Context, p access.Principal, collection string, opts ListOptions) (page Page, err error) {
	dec := s.decisions(p, opts.Draft)
	if dec.view, err = s.viewOf(opts.Locale, !opts.NoFallback); err != nil {
		return Page{}, err
	}
	if !opts.Draft {
		if err := s.checkRelease(ctx, p, opts.Release); err != nil {
			return Page{}, err
		}
		dec.release = opts.Release
	}
	c, fv, err := s.allowWith(ctx, dec, collection)
	if err != nil {
		return Page{}, err
	}
	src := dec.source(c)
	opts.Limit = min(max(opts.Limit, 0), 100)
	if opts.Limit == 0 {
		opts.Limit = 25
	}
	opts.Offset = max(opts.Offset, 0)

	var errs validation.Errors
	q := src.from()
	if opts.Search != "" && c.TitleField != "" && !fv.usable(c.Field(c.TitleField)) {
		return Page{}, &InvalidError{Errors: invalid("search", fmt.Sprintf("%s cannot be searched.", c.Label))}
	}
	if opts.Search != "" && c.TitleField != "" {
		q = whereSearch(src, q, c.TitleField, "%"+escapeLike(opts.Search)+"%")
	}
	q, err = s.applyFilters(ctx, dec, src, fv, q, opts.Filters, &errs)
	if err != nil {
		return Page{}, err
	}
	q = whereStatus(src, q, opts.Status, &errs)
	sort, desc := strings.CutPrefix(cmpOr(opts.Sort, "-"+schema.CreatedAtKey), "-")
	column, system := schema.SystemColumn(sort)
	switch {
	case sort == PublishedAtKey && src.published:
		// Published copies, which every one has, sort by when they were
		// last published.
		column, system = publishedAtColumn, true
	case sort == FirstPublishedAtKey && c.Drafts:
		// Both tables of a collection with drafts have the column.
		column, system = firstPublishedAtColumn, true
	}
	if f := c.Field(sort); (f == nil || !f.Sortable() || !fv.usable(f)) && (!system || !systemUsable(sort, fv) || sort == schema.OwnerKey) {
		errs.Add("sort", fmt.Sprintf("Records cannot be sorted by %s.", sort))
	}
	if system {
		sort = column
	}
	sh, err := s.planRead(ctx, dec, src, fv, ReadOptions{Expand: opts.Expand, Fields: opts.Fields}, &errs)
	if err != nil {
		return Page{}, err
	}
	if len(errs) > 0 {
		return Page{}, &InvalidError{Errors: errs}
	}
	s.planComputed(sh, false)

	counter := q
	switch f := c.Field(sort); {
	case f != nil && f.Kind == schema.KindDecimal && isSQLite(ctx):
		// Decimals are text on SQLite; sort them as numbers.
		order := "cast(" + db.SQLite.Quote(sort) + " as real)"
		if desc {
			order += " desc"
		}
		q = q.OrderByRaw(order)
	case desc:
		q = q.OrderByDesc(sort)
	default:
		q = q.OrderBy(sort)
	}
	records, err := s.fetch(ctx, sh, q.OrderBy("id").Limit(opts.Limit).Offset(opts.Offset))
	if err != nil {
		return Page{}, err
	}
	// A first page with room to spare holds every record, so it is the
	// total without a count: a list by IDs, as a page's share images and
	// the sitemap read, is one query.
	total, counted := len(records), time.Duration(0)
	if opts.Offset > 0 || len(records) == opts.Limit {
		started := time.Now()
		if total, err = counter.Count(ctx); err != nil {
			return Page{}, err
		}
		counted = time.Since(started)
	}
	if !src.view.joins() {
		// Localized reads join their translations; an index on the
		// collection's own column does not serve them.
		s.listStats.recordList(c, sort, opts.Filters, counted, sh.fetched)
	}
	if err := s.resolveLinks(ctx, dec, sh, records); err != nil {
		return Page{}, err
	}
	if err := s.compute(ctx, sh, records); err != nil {
		return Page{}, err
	}
	if err := s.fillReverse(ctx, sh, records); err != nil {
		return Page{}, err
	}
	s.fillDefaults(sh, records, !opts.NoFallback)
	return Page{Items: records, Total: total, Limit: opts.Limit, Offset: opts.Offset}, nil
}

// Get returns one record. Options, when given, expand and narrow it.
//
// For a collection with drafts, Get returns the published copy, and
// ErrNotFound for a record that is not published, unless the options ask
// for the working copy (ReadOptions.Draft).
func (s *Store) Get(ctx context.Context, p access.Principal, collection, id string, opts ...ReadOptions) (Record, error) {
	dec := s.decisions(p, len(opts) > 0 && opts[0].Draft)
	if len(opts) > 0 {
		view, err := s.viewOf(opts[0].Locale, !opts[0].NoFallback)
		if err != nil {
			return nil, err
		}
		dec.view = view
		if !opts[0].Draft {
			if err := s.checkRelease(ctx, p, opts[0].Release); err != nil {
				return nil, err
			}
			dec.release = opts[0].Release
		}
	}
	c, fv, err := s.allowWith(ctx, dec, collection)
	if err != nil {
		return nil, err
	}
	src := dec.source(c)
	sh, err := s.planReadOptions(ctx, dec, src, fv, opts)
	if err != nil {
		return nil, err
	}
	if !looksLikeUUID(id) {
		return nil, ErrNotFound
	}
	if err := s.planAllReverse(ctx, dec, sh); err != nil {
		return nil, err
	}
	s.planComputed(sh, true)
	records, err := s.fetch(ctx, sh, src.from().WhereEq("id", id).Limit(1))
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	if err := s.resolveLinks(ctx, dec, sh, records); err != nil {
		return nil, err
	}
	if err := s.compute(ctx, sh, records); err != nil {
		return nil, err
	}
	if err := s.fillReverse(ctx, sh, records); err != nil {
		return nil, err
	}
	s.fillDefaults(sh, records, len(opts) == 0 || !opts[0].NoFallback)
	return records[0], nil
}

// planReadOptions checks the options a single read was given, of which it
// uses the first.
func (s *Store) planReadOptions(ctx context.Context, dec *decisions, src source, fv *fieldView, opts []ReadOptions) (*shape, error) {
	if len(opts) == 0 {
		opts = []ReadOptions{{}}
	}
	var errs validation.Errors
	sh, err := s.planRead(ctx, dec, src, fv, opts[0], &errs)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return nil, &InvalidError{Errors: errs}
	}
	return sh, nil
}

// Create validates input and inserts a new record.
//
// In a collection with drafts the record starts as a draft: Required is not
// checked until it is published. Input with "_publish": true also publishes
// it, in the same transaction and changeset, which needs permission to
// publish too.
func (s *Store) Create(ctx context.Context, p access.Principal, collection string, input map[string]any) (Record, error) {
	return s.CreateIn(ctx, p, collection, "", input)
}

// CreateIn is Create in a locale (ADR 0029): the values of localized
// fields in input are that locale's, or, for schema.AllLocales, objects
// keyed by locale code. Empty is the default locale. The record is
// returned as read in the locale. Collections without localized fields
// ignore locale.
func (s *Store) CreateIn(ctx context.Context, p access.Principal, collection, locale string, input map[string]any) (Record, error) {
	c, err := s.allow(ctx, p, access.Create, collection)
	if err != nil {
		return nil, err
	}
	return s.createIn(ctx, p, c, locale, input, nil)
}

// createSteps run in a create's transaction: before ahead of the write,
// after with the record written.
type createSteps struct {
	before func(context.Context) error
	after  func(context.Context, Record) error
}

// createIn is CreateIn once the permission to create is checked, with
// steps, when set, in its transaction.
func (s *Store) createIn(ctx context.Context, p access.Principal, c *schema.Collection, locale string, input map[string]any, steps *createSteps) (Record, error) {
	if _, err := s.writeLocale(c, locale); err != nil {
		return nil, err
	}
	input, publish, bypass, err := s.takePublish(ctx, p, c, input)
	if err != nil {
		return nil, err
	}
	if publish {
		ctx = version.InChangeset(withBypass(ctx, bypass))
	}
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		if steps != nil {
			if err := steps.before(ctx); err != nil {
				return nil, err
			}
		}
		record, err := s.create(ctx, p, c, input, "", 0, locale, "")
		if err != nil {
			return nil, err
		}
		if steps != nil {
			if err := steps.after(ctx, record); err != nil {
				return nil, err
			}
		}
		if !publish {
			return record, nil
		}
		return s.publishToo(ctx, p, c, record["id"].(string), locale, bypass)
	})
	if err != nil {
		return nil, err
	}
	return s.decorated(ctx, p, c, record)
}

// create inserts a record, in a transaction the caller started. A non-empty
// id recreates a deleted record under its old ID, continuing its version
// numbers, as a restore of version restored. copyOf is the ID of the
// record a duplicate copies (Event.CopyOf).
func (s *Store) create(ctx context.Context, p access.Principal, c *schema.Collection, input map[string]any, id string, restored int64, locale, copyOf string) (Record, error) {
	event := Event{Op: version.Created, Collection: c, Principal: p, ID: id, RestoredFrom: restored, CopyOf: copyOf}
	if taken, err := singleTaken(ctx, c); err != nil {
		return nil, err
	} else if taken && id == "" {
		return nil, invalidField(schema.CollectionKey, i18n.M("server.store.singleExists", "collection", c.PluralLabel()))
	} else if taken {
		return nil, NewConflictError(i18n.M("server.store.singleExistsRestore", "collection", c.PluralLabel()))
	}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return nil, err
	}
	// Who owns the new record (ADR 0043): its creator's user, or whom
	// _owner names when the creator may update every record.
	if ctx, input, err = s.createOwner(ctx, p, c, input); err != nil {
		return nil, err
	}
	if input, err = s.admitInput(fv, input, locale, nil); err != nil {
		return nil, err
	}
	if c.IsLocalized() {
		return s.createLocalized(ctx, p, c, input, id, restored, locale, copyOf, fv)
	}
	values, err := s.prepare(ctx, &event, input, prep{mode: schema.Create, id: id, draft: c.Drafts, stored: restored > 0, fields: fv})
	if err != nil {
		return nil, err
	}

	number := int64(1)
	if id == "" {
		id = uuid.Must(uuid.NewV7()).String()
	} else {
		history, err := version.List(ctx, c.Name, id)
		if err != nil {
			return nil, err
		}
		number = int64(len(history) + 1)
	}
	now := time.Now().UTC()
	row := db.Values{
		"id":         id,
		"version":    number,
		"created_at": now,
		"updated_at": now,
		"created_by": actorRef(p),
		"updated_by": actorRef(p),
		ownerColumn:  newOwner(ctx, p),
	}
	maps.Copy(row, columnValues(c, values))
	if err := db.Table(c.Name).Insert(ctx, row); err != nil {
		return nil, uniqueConflict(err)
	}
	if err := writeLinks(ctx, working(c), id, values); err != nil {
		return nil, err
	}

	record, err := s.find(ctx, working(c), id)
	if err != nil {
		return nil, err
	}
	if err := writeReferences(ctx, working(c), id, record); err != nil {
		return nil, err
	}
	changed := slices.Sorted(maps.Keys(values))
	v, err := version.Append(causedBy(ctx, &event, changed), p, c.Name, id, version.Created, changed, historySnapshot(c, clean(record)))
	if err != nil {
		return nil, err
	}
	event.ID, event.Record = id, record
	return record, s.finish(ctx, &event, v)
}

// Update applies a partial change to a record. Fields the input leaves out
// keep their values. A change that alters nothing writes nothing and
// records no version.
//
// When input has a "_version" key, the update applies only if the record
// is still at that version; otherwise it fails with a ConflictError, so an
// editor working on an old copy cannot overwrite someone else's change. In
// a collection with drafts, only a newer save makes the copy stale: a
// publish or unpublish since does not.
//
// In a collection with drafts, Update changes the working copy only, and
// does not check Required. Input with "_publish": true also publishes the
// result, in the same transaction and changeset, which needs permission to
// publish too.
func (s *Store) Update(ctx context.Context, p access.Principal, collection, id string, input map[string]any) (Record, error) {
	return s.updateRestoring(ctx, p, collection, id, input, 0, "")
}

// UpdateIn is Update in a locale (ADR 0029): the values of localized
// fields in input are that locale's, or, for schema.AllLocales, objects
// keyed by locale code, where a locale left out keeps its values. Shared
// fields change for every locale. A null value removes a localized
// field's translation, so it falls back. Empty is the default locale. The
// record is returned as read in the locale. Collections without localized
// fields ignore locale.
func (s *Store) UpdateIn(ctx context.Context, p access.Principal, collection, id, locale string, input map[string]any) (Record, error) {
	return s.updateRestoring(ctx, p, collection, id, input, 0, locale)
}

// updateRestoring is Update, as a restore of version restored when it is
// not zero.
func (s *Store) updateRestoring(ctx context.Context, p access.Principal, collection, id string, input map[string]any, restored int64, locale string) (Record, error) {
	// Update may reach only own records (ADR 0043): update checks the
	// record itself.
	c, err := s.allowSome(ctx, p, access.Update, collection)
	if err != nil {
		return nil, err
	}
	if _, err := s.writeLocale(c, locale); err != nil {
		return nil, err
	}
	input, publish, bypass, err := s.takePublish(ctx, p, c, input)
	if err != nil {
		return nil, err
	}
	input, owner, setOwner, err := s.takeOwner(ctx, input)
	if err != nil {
		return nil, err
	}
	if publish || setOwner {
		ctx = version.InChangeset(withBypass(ctx, bypass))
	}
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		if setOwner {
			// Sending the owner back unchanged is fine; changing it needs
			// update on every record, so nobody gives a record away or
			// takes one.
			current, err := s.findForWrite(ctx, c, id)
			if err != nil {
				return nil, err
			}
			if err := s.ownerCheck(ctx, p, access.Update, c, current); err != nil {
				return nil, err
			}
			if !sameValue(current[schema.OwnerKey], owner) {
				if err := s.mayOwn(ctx, p, c); err != nil {
					return nil, err
				}
			} else {
				setOwner = false
			}
		}
		record, err := s.update(ctx, p, c, id, input, restored, locale)
		if err != nil {
			return nil, err
		}
		if setOwner {
			if _, err := s.setOwner(ctx, p, c, id, owner); err != nil {
				return nil, err
			}
			if record, err = s.find(ctx, working(c), id); err != nil {
				return nil, err
			}
			if c.IsLocalized() {
				main, rows, err := s.findAll(ctx, working(c), id)
				if err != nil {
					return nil, err
				}
				record = s.viewRecord(c, main, rows, s.writeView(cmpOr(locale, s.reg.DefaultLocale())))
			}
		}
		if !publish {
			return record, nil
		}
		return s.publishToo(ctx, p, c, id, locale, bypass)
	})
	if err != nil {
		return nil, err
	}
	return s.decorated(ctx, p, c, record)
}

// update changes a record, in a transaction the caller started. A change
// that alters nothing writes nothing, and runs no hook after BeforeWrite.
func (s *Store) update(ctx context.Context, p access.Principal, c *schema.Collection, id string, input map[string]any, restored int64, locale string) (Record, error) {
	event := Event{Op: version.Updated, Collection: c, Principal: p, ID: id, RestoredFrom: restored}
	current, err := s.findForWrite(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if err := s.ownerCheck(ctx, p, access.Update, c, current); err != nil {
		return nil, err
	}
	if expected, ok := input["_version"]; ok {
		n, ok := asInt(expected)
		stale := !ok
		if ok {
			if stale, err = s.stale(ctx, c, current, n); err != nil {
				return nil, err
			}
		}
		if stale {
			return nil, NewConflictError(i18n.M("server.store.stale",
				"document", c.SingularLabel().InSentence(), "version", current[schema.VersionKey].(int64)))
		}
		input = maps.Clone(input)
		delete(input, "_version")
	}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return nil, err
	}
	if c.IsLocalized() {
		return s.updateLocalized(ctx, p, c, id, current, input, restored, locale, fv)
	}
	if input, err = s.admitInput(fv, input, locale, s.storedIn(current, nil)); err != nil {
		return nil, err
	}
	values, err := s.prepare(ctx, &event, input, prep{mode: schema.Update, current: current, id: id, draft: c.Drafts, stored: restored > 0, fields: fv})
	if err != nil {
		return nil, err
	}

	changes := schema.Values{}
	for name, value := range values {
		if !sameValue(current[name], value) {
			changes[name] = value
		}
	}
	if len(changes) == 0 {
		return current, nil
	}
	next := current[schema.VersionKey].(int64) + 1
	row := columnValues(c, changes)
	row["version"] = next
	row["updated_at"] = time.Now().UTC()
	row["updated_by"] = actorRef(p)
	if _, err := db.Table(c.Name).WhereEq("id", id).Update(ctx, row); err != nil {
		return nil, uniqueConflict(err)
	}
	if err := writeLinks(ctx, working(c), id, changes); err != nil {
		return nil, err
	}

	record, err := s.find(ctx, working(c), id)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(c.Fields, func(f *schema.Field) bool { _, ok := changes[f.Name]; return ok && holdsRefs(f) }) {
		if err := writeReferences(ctx, working(c), id, record); err != nil {
			return nil, err
		}
	}
	changed := slices.Sorted(maps.Keys(changes))
	v, err := version.Append(causedBy(ctx, &event, changed), p, c.Name, id, version.Updated, changed, historySnapshot(c, clean(record)))
	if err != nil {
		return nil, err
	}
	event.Record = record
	return record, s.finish(ctx, &event, v)
}

// stale reports whether an editor who last saw version n of current would
// overwrite a newer change. In a collection with drafts, publish and
// unpublish versions do not count: only a create or update newer than n
// does (ADR 0024).
func (s *Store) stale(ctx context.Context, c *schema.Collection, current Record, n int64) (bool, error) {
	at := current[schema.VersionKey].(int64)
	if !c.Drafts || n > at {
		return n != at, nil
	}
	id := current["id"].(string)
	saves, err := version.LatestSaves(ctx, c.Name, []string{id})
	if err != nil {
		return false, err
	}
	return saves[id] > n, nil
}

// takePublish removes "_publish" from input and reports whether it asks to
// publish. In a collection without drafts every save is published, so it
// is accepted and changes nothing. Publishing needs its own permission.
//
// In a collection with a review workflow (ADR 0031), the publish needs the
// saved version approved, which a new save never is: "_bypass_reason"
// beside "_publish" publishes without approval, for a full-access role,
// and is stored as the changeset's note. takePublish returns the reason;
// the caller puts it into the context with withBypass.
func (s *Store) takePublish(ctx context.Context, p access.Principal, c *schema.Collection, input map[string]any) (map[string]any, bool, string, error) {
	raw, ok := input[publishKey]
	rawReason, hasReason := input[bypassKey]
	if !ok && !hasReason {
		return input, false, "", nil
	}
	input = maps.Clone(input)
	delete(input, publishKey)
	delete(input, bypassKey)
	reason := ""
	if hasReason && rawReason != nil {
		text, isText := rawReason.(string)
		if !isText {
			return nil, false, "", invalidField(bypassKey, i18n.M("server.workflows.bypassText"))
		}
		var err error
		if reason, err = checkBypass(text); err != nil {
			return nil, false, "", err
		}
	}
	publish, isBool := raw.(bool)
	if !isBool && raw != nil {
		return nil, false, "", invalidField(publishKey, i18n.M("server.store.publishFlag"))
	}
	if reason != "" && !publish {
		return nil, false, "", invalidField(bypassKey, i18n.M("server.workflows.bypassWithoutPublish"))
	}
	if !publish || !c.Drafts {
		return input, false, "", nil
	}
	// Publish may reach only own records (ADR 0043): publish checks the
	// record itself.
	if _, err := s.allowSome(ctx, p, access.Publish, c.Name); err != nil {
		return nil, false, "", err
	}
	if reason != "" {
		if d := s.BypassDecision(ctx, p); !d.Allowed {
			return nil, false, "", &DeniedError{Decision: d}
		}
	}
	return input, true, reason, nil
}

// publishKey asks a create or update to publish the record too.
const publishKey = "_publish"

// publishToo publishes the working copy a create or update just wrote and
// returns it as it now is.
func (s *Store) publishToo(ctx context.Context, p access.Principal, c *schema.Collection, id, locale, bypass string) (Record, error) {
	if _, err := s.publish(ctx, p, c, id, PublishOptions{Bypass: bypass}); err != nil {
		return nil, err
	}
	if !c.IsLocalized() {
		return s.find(ctx, working(c), id)
	}
	record, rows, err := s.findAll(ctx, working(c), id)
	if err != nil {
		return nil, err
	}
	return s.viewRecord(c, record, rows, s.writeView(cmpOr(locale, s.reg.DefaultLocale()))), nil
}

// Delete removes a record. It refuses while other records still point to
// it. The last state of the record stays in its version history.
//
// In a collection with drafts, deleting a published record also removes
// its published copy, which takes it off the site, so it needs permission
// to publish as well. Its schedules are cancelled.
func (s *Store) Delete(ctx context.Context, p access.Principal, collection, id string) error {
	c, err := s.allowSome(ctx, p, access.Delete, collection)
	if err != nil {
		return err
	}
	if err := s.allowLocales(ctx, p, c, access.Delete, []string{s.reg.DefaultLocale()}); err != nil {
		return err
	}
	event := Event{Op: version.Deleted, Collection: c, Principal: p, ID: id}
	return db.Transaction(ctx, func(ctx context.Context) error {
		current, err := s.findForWrite(ctx, c, id)
		if err != nil {
			return err
		}
		if err := s.ownerCheck(ctx, p, access.Delete, c, current); err != nil {
			return err
		}
		if c.Drafts && current[PublishedVersionKey] != nil {
			var denied *DeniedError
			if err := s.ownerCheck(ctx, p, access.Publish, c, current); errors.As(err, &denied) {
				d := denied.Decision
				d.Reason = fmt.Sprintf("Deleting a published %s takes it off the site, which needs permission to publish. %s",
					strings.ToLower(c.Singular), d.Reason)
				return &DeniedError{Decision: d}
			} else if err != nil {
				return err
			}
		}
		event.Previous, event.Record = current, current
		if err := s.before(ctx, &event); err != nil {
			return err
		}
		for _, ref := range s.reg.ReferencesTo(c.Name) {
			// Working copies only: a published copy that still points
			// here reads the relation as empty once this is gone.
			q := db.Table(ref.Collection.Name).WhereEq(ref.Field.Name, id)
			if !ref.Field.HasColumn() {
				q = db.Table(schema.LinkTable(ref.Collection, ref.Field)).WhereEq("target_id", id)
			}
			if ref.Field.Localized && !ref.Field.HasColumn() {
				// In any locale: the default's links, or another's.
				q = db.Table(ref.Collection.Name).WhereGroup(func(w *db.Query) *db.Query {
					return w.WhereIn("id", db.Table(schema.LinkTable(ref.Collection, ref.Field)).Select("record_id").WhereEq("target_id", id)).
						OrWhereGroup(func(w *db.Query) *db.Query {
							return w.WhereIn("id", db.Table(schema.LocalesLinkTable(ref.Collection, ref.Field)).Select("record_id").WhereEq("target_id", id))
						})
				})
			} else if ref.Field.Localized {
				// In any locale.
				q = db.Table(ref.Collection.Name).WhereGroup(func(w *db.Query) *db.Query {
					return w.WhereEq(ref.Field.Name, id).OrWhereGroup(func(w *db.Query) *db.Query {
						return w.WhereIn("id", db.Table(schema.LocalesTable(ref.Collection)).Select("record_id").WhereEq(ref.Field.Name, id))
					})
				})
			}
			n, err := q.Count(ctx)
			if err != nil {
				return err
			}
			if n > 0 {
				return NewConflictError(i18n.M("server.store.usedBy",
					"document", c.SingularLabel().InSentence(), "count", n, "collection", ref.Collection.PluralLabel()))
			}
		}
		// References inside the items of groups and blocks, working copies
		// only, as above.
		if err := s.inUseInItems(ctx, c.Name, id, c.SingularLabel().InSentence(), false); err != nil {
			return err
		}
		if c.Drafts {
			if err := deleteRow(ctx, published(c), id); err != nil {
				return err
			}
			if err := deleteSchedules(ctx, c, id, ""); err != nil {
				return err
			}
		}
		snap := clean(current)
		if c.IsLocalized() {
			rows, err := s.loadSide(ctx, working(c), []string{id})
			if err != nil {
				return err
			}
			snap = s.fullSnapshot(c, current, rows[id])
		}
		if err := deleteRow(ctx, working(c), id); err != nil {
			return err
		}
		v, err := version.Append(ctx, p, c.Name, id, version.Deleted, nil, historySnapshot(c, snap))
		if err != nil {
			return err
		}
		return s.finish(ctx, &event, v)
	})
}

// deleteRow deletes a record's row, links and references from src.
func deleteRow(ctx context.Context, src source, id string) error {
	if err := deleteReferences(ctx, src, id); err != nil {
		return err
	}
	for _, f := range src.c.Fields {
		if !f.HasColumn() {
			if _, err := db.Table(src.link(f)).WhereEq("record_id", id).Delete(ctx); err != nil {
				return err
			}
		}
	}
	if src.c.IsLocalized() {
		if err := deleteSideLinks(ctx, src, id, ""); err != nil {
			return err
		}
		if _, err := db.Table(src.sideTable()).WhereEq("record_id", id).Delete(ctx); err != nil {
			return err
		}
	}
	_, err := db.Table(src.table).WhereEq("id", id).Delete(ctx)
	return err
}

// Restore brings a record back to how it was at version n, as a new
// version. A deleted record is created again with the same ID. Restoring
// needs permission to update the record, or to create it when it was
// deleted.
//
// In a collection with drafts, Restore changes the working copy only, and a
// deleted record comes back as a draft. Restoring needs the preview action
// there, because it reads the history.
//
// A field the role may not change (ADR 0043) keeps its current value;
// RestoreVersion says which.
func (s *Store) Restore(ctx context.Context, p access.Principal, collection, id string, n int64) (Record, error) {
	r, err := s.RestoreVersion(ctx, p, collection, id, n)
	return r.Record, err
}

// Restored is what RestoreVersion did.
type Restored struct {
	Record Record
	// Kept lists the field paths that kept their current value because
	// the role may not change them (ADR 0043), in form order; Message
	// says so in a sentence for each, or is empty.
	Kept    []string
	Message i18n.Sentences
}

// RestoreVersion is Restore that also reports the fields it could not
// restore: a role that may not change a field (read-only or hidden) keeps
// its current value, and the rest of the version comes back.
func (s *Store) RestoreVersion(ctx context.Context, p access.Principal, collection, id string, n int64) (Restored, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return Restored{}, ErrUnknownCollection
	}
	// Restoring copies every field back, private ones included, so the
	// version is read whole; Update and recreate check the write.
	if _, _, rule, err := s.allowHistory(ctx, p, collection); err != nil {
		return Restored{}, err
	} else if err := s.reachesRecord(ctx, c, rule, id); err != nil {
		return Restored{}, err
	}
	v, err := version.Get(ctx, c.Name, id, n)
	old, side, localized, err := s.snapshotOf(c, v, err, nil)
	if err != nil {
		return Restored{}, err
	}
	locale := ""
	if c.IsLocalized() {
		// Every locale comes back as it was; a snapshot from before the
		// collection was localized holds the default locale's values only.
		if old, err = s.restoredInput(c, old, side, localized); err != nil {
			return Restored{}, err
		}
		locale = schema.AllLocales
	}
	values := map[string]any{}
	for _, f := range c.Fields {
		value, ok := old[f.Name]
		if !ok && f.RenamedFrom != "" {
			// A snapshot from before the field was renamed.
			value = old[f.RenamedFrom]
			if f.IsList() {
				value = f.ReadItems(value)
			}
		}
		values[f.Name] = value
	}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return Restored{}, err
	}
	current, err := s.find(ctx, working(c), id)
	if errors.Is(err, ErrNotFound) {
		current = nil
	} else if err != nil {
		return Restored{}, err
	}
	var currentSide map[string]Record
	if current != nil && c.IsLocalized() {
		rows, err := s.loadSide(ctx, working(c), []string{id})
		if err != nil {
			return Restored{}, err
		}
		currentSide = rows[id]
	}
	kept := s.keepLocked(fv, values, current, currentSide)
	out := Restored{Kept: kept}
	for _, path := range kept {
		out.Message = append(out.Message, i18n.M("server.fields.notRestored", "role", fv.role, "field", fieldLabel(c, path)))
	}
	if current == nil {
		out.Record, err = s.recreate(ctx, p, c, id, values, n, locale)
	} else {
		out.Record, err = s.updateRestoring(ctx, p, collection, id, values, n, locale)
	}
	return out, err
}

// recreate inserts a deleted record again under its old ID, continuing its
// version numbers, as a restore of version restored.
func (s *Store) recreate(ctx context.Context, p access.Principal, c *schema.Collection, id string, input map[string]any, restored int64, locale string) (Record, error) {
	if _, err := s.allow(ctx, p, access.Create, c.Name); err != nil {
		return nil, err
	}
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		return s.create(ctx, p, c, input, id, restored, locale, "")
	})
	if err != nil {
		return nil, err
	}
	return s.decorated(ctx, p, c, record)
}

// History returns every version of a record, newest first. It works for
// deleted records too. In a collection with drafts it needs the preview
// action, since versions hold working copies.
func (s *Store) History(ctx context.Context, p access.Principal, collection, id string) ([]version.Version, error) {
	c, fv, rule, err := s.allowHistory(ctx, p, collection)
	if err != nil {
		return nil, err
	}
	if err := s.reachesRecord(ctx, c, rule, id); err != nil {
		return nil, err
	}
	versions, err := version.List(ctx, c.Name, id)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	recordVersions(versions)
	for i := range versions {
		omitVersion(fv, &versions[i])
	}
	return versions, nil
}

// Activity returns the latest changes to the collections p may read,
// newest first, at most limit of them. Deleted records appear too, so their
// last version can be opened and restored.
func (s *Store) Activity(ctx context.Context, p access.Principal, limit int) ([]version.Version, error) {
	if p.Kind == access.Guest {
		return nil, &DeniedError{Decision: guestHistory}
	}
	var readable []string
	views := map[string]*fieldView{}
	policy, ok, err := s.policy(ctx)
	if err != nil {
		return nil, err
	}
	within := map[string]*db.Query{}
	for _, c := range s.reg.Collections() {
		d, rule, err := s.reach(ctx, p, historyAction(c), c.Name)
		if err != nil {
			return nil, err
		}
		if d.Allowed {
			readable = append(readable, c.Name)
			views[c.Name] = s.fieldViewOf(ctx, policy, ok, p, d, c, false)
			if rule != nil {
				// Only the records it reaches (ADR 0043), by their IDs.
				within[c.Name] = rule.where(db.Table(c.Name).Select("id"), c.Name)
			}
		}
	}
	versions, err := version.RecentWithin(ctx, readable, within, limit)
	recordVersions(versions)
	for i, v := range versions {
		omitVersion(views[v.Subject], &versions[i])
	}
	return versions, err
}

// GetVersion returns a record as it was at version number n. Options,
// when given, expand and narrow it; expanded records are as they are now.
// In a collection with drafts it needs the preview action, and expanded
// records are working copies.
func (s *Store) GetVersion(ctx context.Context, p access.Principal, collection, id string, n int64, opts ...ReadOptions) (Record, error) {
	return s.getSnapshot(ctx, p, collection, opts, func(c *schema.Collection) (version.Version, error) {
		return version.Get(ctx, c.Name, id, n)
	})
}

// GetAt returns a record as it was at time t. Options, when given, expand
// and narrow it; expanded records are as they are now.
func (s *Store) GetAt(ctx context.Context, p access.Principal, collection, id string, t time.Time, opts ...ReadOptions) (Record, error) {
	return s.getSnapshot(ctx, p, collection, opts, func(c *schema.Collection) (version.Version, error) {
		return version.At(ctx, c.Name, id, t)
	})
}

func (s *Store) getSnapshot(ctx context.Context, p access.Principal, collection string, opts []ReadOptions, get func(*schema.Collection) (version.Version, error)) (Record, error) {
	if p.Kind == access.Guest {
		_, _, _, err := s.allowHistory(ctx, p, collection)
		return nil, err
	}
	// History holds working copies, so it is read as drafts are.
	dec := s.decisions(p, true)
	dec.history = true
	if len(opts) > 0 {
		view, err := s.viewOf(opts[0].Locale, !opts[0].NoFallback)
		if err != nil {
			return nil, err
		}
		dec.view = view
	}
	c, fv, err := s.allowWith(ctx, dec, collection)
	if err != nil {
		return nil, err
	}
	sh, err := s.planReadOptions(ctx, dec, working(c).in(dec.view), fv, opts)
	if err != nil {
		return nil, err
	}
	v, err := get(c)
	if err == nil {
		err = s.reachesRecord(ctx, c, dec.rules[c.Name], v.SubjectID)
	}
	record, side, _, err := s.snapshotOf(c, v, err, fv)
	if err != nil {
		return nil, err
	}
	if c.IsLocalized() {
		record = s.viewRecord(c, record, side, sh.src.view)
	}
	if !sh.plain() {
		if err := s.reshape(ctx, sh, []Record{record}); err != nil {
			return nil, err
		}
	}
	return record, s.withImageFiles(ctx, c, []Record{record}, sh.src.view)
}

// snapshot returns a version's record. A snapshot is stored as JSON, so rich
// text comes back as a map (or, from before a field became rich text, a
// string); it is decoded into a document as the live record has it. A list
// of items is read as the schema is now (schema.Field.ReadItems): renamed
// sub-fields and block types under their new names, removed ones left out.
func snapshot(c *schema.Collection, v version.Version, err error, fv *fieldView) (Record, error) {
	if errors.Is(err, version.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if v.Snapshot == nil {
		// A version that keeps changes only (ADR 0050) has no values.
		return nil, changesOnly(v.Number)
	}
	record := fromSnapshot(v.Snapshot)
	for _, f := range c.Fields {
		if f.IsList() {
			if value, ok := record[f.Name]; ok {
				record[f.Name] = f.ReadItems(value)
			}
			continue
		}
		if f.Kind != schema.KindRichText || record[f.Name] == nil {
			continue
		}
		if doc, err := richtext.Decode(record[f.Name]); err == nil && doc != nil {
			record[f.Name] = doc
		}
	}
	fv.omit(record)
	return record, nil
}

// allowWith is allowRead that remembers the decision for the rest of the
// call.
func (s *Store) allowWith(ctx context.Context, dec *decisions, collection string) (*schema.Collection, *fieldView, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, nil, ErrUnknownCollection
	}
	fv, err := dec.allowRead(ctx, collection)
	if err != nil {
		return nil, nil, err
	}
	return c, fv, nil
}

// allow returns the collection when p may perform action on it.
func (s *Store) allow(ctx context.Context, p access.Principal, action access.Action, collection string) (*schema.Collection, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, ErrUnknownCollection
	}
	if d := s.decide(ctx, p, action, collection); !d.Allowed {
		return nil, &DeniedError{Decision: d}
	}
	return c, nil
}

// guestHistory is the decision for a guest asking for earlier versions.
var guestHistory = access.Deny(i18n.M("server.access.guestHistory"))

// allowHistory allows reading earlier versions, which guests never see.
// In a collection with drafts, versions hold working copies, so reading
// them needs the preview action.
//
// The record rule it returns narrows that to own records (ADR 0043): check
// the record with reachesRecord.
func (s *Store) allowHistory(ctx context.Context, p access.Principal, collection string) (*schema.Collection, *fieldView, *recordRule, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, nil, nil, ErrUnknownCollection
	}
	if p.Kind == access.Guest {
		return nil, nil, nil, &DeniedError{Decision: guestHistory}
	}
	d, rule, err := s.reach(ctx, p, historyAction(c), collection)
	if err != nil {
		return nil, nil, nil, err
	}
	if !d.Allowed {
		return nil, nil, nil, &DeniedError{Decision: d}
	}
	fv, err := s.viewOfDecision(ctx, p, d, c, false)
	if err != nil {
		return nil, nil, nil, err
	}
	return c, fv, rule, nil
}

// historyAction is the action that reads c's working copies and history:
// preview for a collection with drafts, read for any other.
func historyAction(c *schema.Collection) access.Action {
	if c.Drafts {
		return access.Preview
	}
	return access.Read
}

// decide asks the authorizer, but never lets a guest write, whatever an
// application's own authorizer says: writes without a token need rate
// limits and spam checks that Pannier does not have yet.
func (s *Store) decide(ctx context.Context, p access.Principal, action access.Action, subject string) access.Decision {
	if p.Kind == access.Guest && action != access.Read {
		return access.Deny(i18n.M("server.access.guestReadOnly", "action", access.ActionText(action), "subject", access.SubjectText(subject)))
	}
	return s.auth.Decide(ctx, p, action, subject)
}

// HidesPrivate reports whether a read that d allowed must leave private
// fields out: always for a guest, and for anyone whose permission to read
// comes only from the Public role. Code that serves records outside the
// store, such as a future GraphQL layer, uses it with Store.Can.
func HidesPrivate(p access.Principal, d access.Decision) bool {
	return p.Kind == access.Guest || d.ViaPublic || d.HidePrivate
}

// systemUsable reports whether a caller may see, sort by or choose the
// system field key, given its field view: who made a record is hidden like
// a private field, and treated like a key that does not exist.
func systemUsable(key string, fv *fieldView) bool {
	return !fv.hidesPrivate() || !slices.Contains(schema.AuthorKeys, key)
}

// checkDatabase adds the validation errors that need a query: unique values
// and relations that point to records that exist, also inside the items of
// groups and blocks.
func (s *Store) checkDatabase(ctx context.Context, c *schema.Collection, values schema.Values, id string, errs *i18n.Problems) error {
	return s.checkValues(ctx, c, values, id, errs, true)
}

// checkValues is checkDatabase that compares unique values only when
// unique is true: not for a localized collection's values in a locale
// other than the default, which checkLocalizedUnique compares.
func (s *Store) checkValues(ctx context.Context, c *schema.Collection, values schema.Values, id string, errs *i18n.Problems, unique bool) error {
	if err := s.checkItemRefs(ctx, c, values, errs); err != nil {
		return err
	}
	for _, f := range c.Fields {
		value, ok := values[f.Name]
		if !ok || value == nil || errs.Messages(f.Name) != nil {
			continue
		}
		if f.Unique && unique {
			// In a collection with drafts a value is taken when another
			// record's working copy or published copy holds it, so
			// publishing never meets a duplicate.
			taken := false
			for _, src := range copiesOf(c) {
				q := db.Table(src.table).WhereEq(f.Name, value)
				if id != "" {
					q = q.WhereNe("id", id)
				}
				found, err := q.Exists(ctx)
				if err != nil {
					return err
				}
				taken = taken || found
			}
			if taken {
				errs.Add(f.Name, i18n.M("server.store.taken", "field", c.FieldLabel(f).InSentence()))
			}
		}
		if ids, ok := value.([]string); ok && f.Kind == schema.KindRelations && len(ids) > 0 {
			found, err := db.Table(f.Target).WhereIn("id", ids).Count(ctx)
			if err != nil {
				return err
			}
			if found != len(ids) {
				target := s.reg.Collection(f.Target)
				errs.Add(f.Name, i18n.M("server.store.relationsGone", "field", c.FieldLabel(f).InSentence(), "collection", target.PluralLabel().InSentence()))
			}
		}
		if id, ok := value.(string); ok && f.Kind == schema.KindMedia {
			if err := checkMedia(ctx, c, f, id, errs); err != nil {
				return err
			}
		}
		if f.Kind == schema.KindRelation {
			found, err := db.Table(f.Target).WhereEq("id", value).Exists(ctx)
			if err != nil {
				return err
			}
			if !found {
				target := s.reg.Collection(f.Target)
				errs.Add(f.Name, i18n.M("server.store.relationGone", "field", c.FieldLabel(f).InSentence(), "collection", target.PluralLabel().InSentence()))
			}
		}
	}
	return nil
}

// singleTaken reports whether c is a single collection that already holds
// its record. It runs inside the write's transaction. On PostgreSQL it first
// locks the table against other writes until the transaction ends, so two
// creates at the same moment cannot both find it empty; plain reads are not
// blocked. SQLite needs no lock: it takes its write lock when a transaction
// begins, so writers already run one at a time.
func singleTaken(ctx context.Context, c *schema.Collection) (bool, error) {
	if !c.Single {
		return false, nil
	}
	if d := db.From(ctx).Dialect(); d == db.Postgres {
		if _, err := db.Exec(ctx, "lock table "+d.Quote(c.Name)+" in share row exclusive mode"); err != nil {
			return false, err
		}
	}
	return db.Table(c.Name).Exists(ctx)
}

// copiesOf returns the tables that hold c's records: its own, and its
// published table when it has drafts.
func copiesOf(c *schema.Collection) []source {
	if c.Drafts {
		return []source{working(c), published(c)}
	}
	return []source{working(c)}
}

// findForWrite locks a record's working row until the transaction ends,
// then reads its working copy, or returns ErrNotFound. Each write that
// works out a change from the record as it is (update, delete, publish,
// unpublish, a new owner) reads it so before anything else of it: on
// PostgreSQL a second write of the record waits here for the first to
// commit, then reads what the first wrote, so two writes never both work
// out their change from the same record (its next version, or a hook's
// value counted from e.Previous). SQLite runs one write at a time and takes
// no lock.
func (s *Store) findForWrite(ctx context.Context, c *schema.Collection, id string) (Record, error) {
	if !looksLikeUUID(id) {
		return nil, ErrNotFound
	}
	var rows []struct {
		ID string `db:"id"`
	}
	if err := db.Table(c.Name).Select("id").WhereEq("id", id).LockForUpdate().GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return s.find(ctx, working(c), id)
}

// recordKey names a record for lockRecords.
type recordKey struct{ collection, id string }

// lockRecords locks the working rows of several records until the
// transaction ends, in one order whatever order they are given in: by
// collection name, then by ID. A write that touches several records it
// knows up front (PublishAll, a release, a transfer) locks them all so
// before it reads or writes any, so two such writes, or one and a write of
// a single record, wait for each other instead of each holding a row the
// other needs (docs/hooks.md, "Locks"). Records that do not exist, and
// collections the registry does not know, lock nothing. SQLite runs one
// write at a time and takes no lock.
func (s *Store) lockRecords(ctx context.Context, keys []recordKey) error {
	if isSQLite(ctx) {
		return nil
	}
	byCollection := map[string][]string{}
	for _, k := range keys {
		if s.reg.Collection(k.collection) != nil && looksLikeUUID(k.id) {
			byCollection[k.collection] = append(byCollection[k.collection], k.id)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byCollection)) {
		ids := slices.Compact(slices.Sorted(slices.Values(byCollection[name])))
		for chunk := range slices.Chunk(ids, 500) {
			var rows []struct {
				ID string `db:"id"`
			}
			// ORDER BY under FOR UPDATE: PostgreSQL locks the rows as it
			// returns them, in this order.
			if err := db.Table(name).Select("id").WhereIn("id", chunk).OrderBy("id").LockForUpdate().GetInto(ctx, &rows); err != nil {
				return err
			}
		}
	}
	return nil
}

// find returns one record of src, or ErrNotFound.
func (s *Store) find(ctx context.Context, src source, id string) (Record, error) {
	if !looksLikeUUID(id) {
		return nil, ErrNotFound
	}
	records, err := s.query(ctx, src, db.Table(src.table).WhereEq("id", id).Limit(1))
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	return records[0], nil
}

func actorRef(p access.Principal) string {
	if p.ID == "" {
		return string(p.Kind)
	}
	return string(p.Kind) + ":" + p.ID
}

func uniqueConflict(err error) error {
	if db.IsUniqueViolation(err) {
		return NewConflictError(i18n.M("server.store.uniqueRace"))
	}
	return err
}

func invalid(field, message string) validation.Errors {
	var errs validation.Errors
	errs.Add(field, message)
	return errs
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func looksLikeUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil && len(s) == 36
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
