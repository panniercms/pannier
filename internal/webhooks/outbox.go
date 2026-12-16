package webhooks

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
)

// Event is a row of the outbox: what happened, without permissions or a
// body, written in the write's transaction.
type Event struct {
	ID   string `db:"id"`
	Type string `db:"type"`
	// Subject is a collection or access.Media; SubjectID the record or
	// item.
	Subject   string `db:"subject"`
	SubjectID string `db:"subject_id"`
	Version   int64  `db:"version"`
	Changeset string `db:"changeset_id"`
	RawActor  string `db:"actor"`
	RawLocale string `db:"locales"`
	RawFields string `db:"changed_fields"`
	RawData   string `db:"data"`
	// Drafts marks an event about a working copy, delivered only to
	// webhooks that include draft changes and whose role may preview.
	Drafts     bool      `db:"drafts"`
	OccurredAt time.Time `db:"occurred_at"`
}

// Actor is who caused an event, as the payload names them.
type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// ActorOf decodes the event's actor.
func (e Event) ActorOf() Actor {
	var a Actor
	_ = json.Unmarshal([]byte(e.RawActor), &a)
	return a
}

// Locales are the locales the event touches.
func (e Event) Locales() []string { return jsonList(e.RawLocale) }

// ChangedFields are the fields the event changed.
func (e Event) ChangedFields() []string { return jsonList(e.RawFields) }

// Data holds the event's other details, by key.
func (e Event) Data() map[string]any {
	out := map[string]any{}
	_ = json.Unmarshal([]byte(e.RawData), &out)
	return out
}

var eventColumns = []string{"id", "type", "subject", "subject_id", "version", "changeset_id", "actor", "locales", "changed_fields", "data", "drafts", "occurred_at"}

// NewEvent is what Record writes.
type NewEvent struct {
	Type          string
	Subject       string
	SubjectID     string
	Version       int64
	Changeset     string
	Actor         Actor
	Locales       []string
	ChangedFields []string
	Data          map[string]any
	Drafts        bool
	OccurredAt    time.Time
}

// Record writes an event to the outbox, in ctx's transaction, and returns
// its ID.
func Record(ctx context.Context, e NewEvent) (string, error) {
	id := uuid.Must(uuid.NewV7()).String()
	data := e.Data
	if data == nil {
		data = map[string]any{}
	}
	err := db.Table(EventsTable).Insert(ctx, db.Values{
		"id": id, "type": e.Type, "subject": e.Subject, "subject_id": e.SubjectID, "version": e.Version,
		"changeset_id": e.Changeset, "actor": db.NewJSON(e.Actor), "locales": db.NewJSON(nonNil(e.Locales)),
		"changed_fields": db.NewJSON(nonNil(e.ChangedFields)), "data": db.NewJSON(data), "drafts": e.Drafts,
		"occurred_at": utc(e.OccurredAt),
	})
	return id, err
}

// ClaimEvents takes up to limit events no runner holds, oldest first, for
// d, and returns them.
func ClaimEvents(ctx context.Context, now time.Time, d time.Duration, limit int) ([]Event, error) {
	var rows []Event
	if err := db.Table(EventsTable).Select(eventColumns...).WhereGroup(func(q *db.Query) *db.Query {
		return q.WhereNull("locked_until").OrWhereLe("locked_until", utc(now))
	}).OrderBy("occurred_at").OrderBy("id").Limit(limit).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, e := range rows {
		n, err := db.Table(EventsTable).WhereEq("id", e.ID).WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereNull("locked_until").OrWhereLe("locked_until", utc(now))
		}).Update(ctx, db.Values{"locked_until": utc(now.Add(d))})
		if err != nil {
			return nil, err
		}
		if n == 1 {
			e.OccurredAt = e.OccurredAt.UTC()
			out = append(out, e)
		}
	}
	return out, nil
}

// Complete inserts an event's messages and deletes the event, in one
// transaction.
func Complete(ctx context.Context, eventID string, messages []NewMessage) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		for _, m := range messages {
			if err := insertMessage(ctx, m); err != nil {
				return err
			}
		}
		_, err := db.Table(EventsTable).WhereEq("id", eventID).Delete(ctx)
		return err
	})
}

// --- What could match ---------------------------------------------------------

// filter is what the outbox checks of an enabled webhook, without a query.
type filter struct {
	events      []string
	collections []string
}

// cache holds the enabled webhooks' filters for a short while, per
// database, so a write on a site without webhooks pays one map lookup, and
// a site with them one query every few seconds. Changes made in this
// process clear it at once; other processes see them within cacheFor.
var cache struct {
	sync.Mutex
	entries map[any]cached
	gen     int
}

type cached struct {
	filters []filter
	at      time.Time
}

// cacheFor is how long the filters are trusted.
const cacheFor = 5 * time.Second

func invalidate() {
	cache.Lock()
	cache.entries = nil
	cache.gen++
	cache.Unlock()
}

// Invalidate forgets the cached filters, as a change to a webhook does.
func Invalidate() { invalidate() }

// CouldMatch reports whether an enabled webhook's event and collection
// filters could match an event of this type about subject (a collection,
// access.Media, or "" for none). It reads the webhooks at most every few
// seconds.
func CouldMatch(ctx context.Context, eventType, subject string) (bool, error) {
	filters, err := enabledFilters(ctx)
	if err != nil {
		return false, err
	}
	for _, f := range filters {
		if MatchesFilter(f.events, f.collections, eventType, subject) {
			return true, nil
		}
	}
	return false, nil
}

// MatchesFilter reports whether a webhook with these event and collection
// filters could receive an event of this type about subject: what the
// outbox checks before writing a row.
func MatchesFilter(events, collections []string, eventType, subject string) bool {
	if !MatchesEvent(events, eventType) {
		return false
	}
	return subject == "" || len(collections) == 0 || slices.Contains(collections, subject) || strings.HasPrefix(subject, "@")
}

func cacheKey(ctx context.Context) (key any) {
	defer func() {
		if recover() != nil {
			key = nil
		}
	}()
	return db.From(ctx)
}

func enabledFilters(ctx context.Context) ([]filter, error) {
	key := cacheKey(ctx)
	cache.Lock()
	if e, ok := cache.entries[key]; ok && key != nil && time.Since(e.at) < cacheFor {
		cache.Unlock()
		return e.filters, nil
	}
	gen := cache.gen
	cache.Unlock()
	var rows []struct {
		Events      string `db:"events"`
		Collections string `db:"collections"`
	}
	if err := db.Table(Table).WhereEq("status", Enabled).Select("events", "collections").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	filters := make([]filter, 0, len(rows))
	for _, r := range rows {
		filters = append(filters, filter{events: jsonList(r.Events), collections: jsonList(r.Collections)})
	}
	cache.Lock()
	if cache.gen == gen && key != nil {
		if cache.entries == nil {
			cache.entries = map[any]cached{}
		}
		cache.entries[key] = cached{filters: filters, at: time.Now()}
	}
	cache.Unlock()
	return filters, nil
}

// MatchesEvent reports whether a webhook's event list selects name: the
// name itself, or its family ("record.*"). webhook.test is never matched.
func MatchesEvent(events []string, name string) bool {
	if name == TestEvent {
		return false
	}
	for _, e := range events {
		if e == name {
			return true
		}
		if prefix, ok := strings.CutSuffix(e, ".*"); ok && strings.HasPrefix(name, prefix+".") {
			return true
		}
	}
	return false
}

// TestEvent is the event Send test sends.
const TestEvent = "webhook.test"
