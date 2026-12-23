package calendar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The service: what the admin's Calendar sync page, the feed's address,
// the scheduler and the seeds call. Reading needs read on access.Calendars
// and on the collection, every change update on access.Calendars, and a
// feed or calendar of a lane needs that lane to be one the person may
// read. A change runs permission, validation, the database checks, the
// write and a version under access.CalendarFeeds or access.CalendarImports
// in one transaction; fetching, which reaches the network, runs outside
// it. A feed's address holds its token, which is shown once, when the feed
// is made or rotated, and stored only as a hash.

// Limits.
const (
	maxName = 80
	maxURL  = 2000
	// FeedPast and FeedAhead are the records a feed holds: those ending
	// after FeedPast ago and starting before FeedAhead from now.
	FeedPast  = 90 * 24 * time.Hour
	FeedAhead = 2 * 366 * 24 * time.Hour
	// Every is how often the scheduler fetches each imported calendar.
	Every = 15 * time.Minute
	// FailingFor is how long a calendar fails, since its last good fetch
	// (or since it was added), before pannier:doctor reports it and the
	// people who may manage calendars are told, once until it recovers.
	FailingFor = 24 * time.Hour
)

// FeedMax is how many events a feed holds at most. It is a variable only
// so that tests can lower it.
var FeedMax = 5000

// Service is calendar sync.
type Service struct {
	Store   *store.Store
	Fetcher *Fetcher
	// Local is the site's time zone, the server's: dates of all-day
	// events and floating times are read in it.
	Local *time.Location
	// FeedURL is a feed's address for its token.
	FeedURL func(ctx context.Context, token string) string
}

func (s *Service) loc() *time.Location {
	if s.Local != nil {
		return s.Local
	}
	return time.Local
}

// collection returns the collection with a timeline that offers what
// want asks: feeds, imports, or either ("").
func (s *Service) collection(name, want string) (*schema.Collection, error) {
	c := s.Store.Registry().Collection(name)
	if c == nil || c.TimelineOf() == nil {
		return nil, store.ErrNotFound
	}
	t := c.TimelineOf()
	switch {
	case want == "feeds" && t.Feeds == nil, want == "imports" && !t.Imports, want == "" && t.Feeds == nil && !t.Imports:
		return nil, store.ErrNotFound
	}
	return c, nil
}

// allow checks action on access.Calendars and read on the collection.
func (s *Service) allow(ctx context.Context, p access.Principal, action access.Action, c *schema.Collection) error {
	if d := s.Store.Can(ctx, p, action, access.Calendars); !d.Allowed {
		return &store.DeniedError{Decision: d}
	}
	if d := s.Store.Can(ctx, p, access.Read, c.Name); !d.Allowed {
		return &store.DeniedError{Decision: d}
	}
	return nil
}

// Offers reports whether the collection has feeds or imports.
func (s *Service) Offers(name string) bool {
	_, err := s.collection(name, "")
	return err == nil
}

// MayRead reports whether p may open the collection's Calendar sync page.
func (s *Service) MayRead(ctx context.Context, p access.Principal, name string) bool {
	c, err := s.collection(name, "")
	return err == nil && s.allow(ctx, p, access.Read, c) == nil
}

// Overview is what the Calendar sync page shows of a collection.
type Overview struct {
	Feeds   []FeedRow
	Imports []ImportRow
	// Roles are the roles p may choose for a feed, and DefaultRole the
	// one the collection names, when p may choose it.
	Roles       []access.RoleDef
	DefaultRole string
	CanUpdate   bool
}

// Overview returns the collection's feeds and imported calendars, those of
// lanes p may not read left out.
func (s *Service) Overview(ctx context.Context, p access.Principal, name string) (Overview, error) {
	c, err := s.collection(name, "")
	if err != nil {
		return Overview{}, err
	}
	if err := s.allow(ctx, p, access.Read, c); err != nil {
		return Overview{}, err
	}
	var out Overview
	out.CanUpdate = s.Store.Can(ctx, p, access.Update, access.Calendars).Allowed
	if ok, err := ensure(ctx, true); err != nil || !ok {
		return out, err
	}
	lanes := laneCache{}
	if c.CalendarFeedsOf() != nil {
		all, err := feeds(ctx, c.Name)
		if err != nil {
			return out, err
		}
		for _, f := range all {
			if s.mayLane(ctx, p, c, f.Lane, lanes) {
				out.Feeds = append(out.Feeds, f)
			}
		}
		if out.CanUpdate {
			out.Roles, err = s.rolesFor(ctx, p)
			if err != nil {
				return out, err
			}
			want := c.CalendarFeedsOf().FeedRoleOf()
			for _, r := range out.Roles {
				if string(r.Name) == want {
					out.DefaultRole = want
				}
			}
		}
	}
	if c.ImportsCalendars() {
		all, err := imports(ctx, c.Name)
		if err != nil {
			return out, err
		}
		for _, r := range all {
			if s.mayLane(ctx, p, c, r.Lane, lanes) {
				out.Imports = append(out.Imports, r)
			}
		}
	}
	return out, nil
}

// rolesFor are the roles p may give a feed: those its role covers, but
// never a full-access one.
func (s *Service) rolesFor(ctx context.Context, p access.Principal) ([]access.RoleDef, error) {
	policy, err := accounts.LoadPolicy(ctx)
	if err != nil {
		return nil, err
	}
	mine, mok := policy.Role(p.Role)
	var out []access.RoleDef
	for _, r := range policy.Roles() {
		if r.Super || r.Name == access.Public {
			continue
		}
		if p.Kind == access.System || (mok && mine.Covers(r)) {
			out = append(out, r)
		}
	}
	return out, nil
}

// mayGive reports whether p may give a feed the role name, as rolesFor
// decides.
func (s *Service) mayGive(ctx context.Context, p access.Principal, name string) (bool, error) {
	roles, err := s.rolesFor(ctx, p)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(roles, func(r access.RoleDef) bool { return string(r.Name) == name }), nil
}

// laneCache keeps, within one request, which lanes p may read.
type laneCache map[string]laneSeen

type laneSeen struct {
	title string
	ok    bool
}

// lane reads lane, a record of the lanes' collection, as p would see it
// on the timeline: its draft when p may preview it, its published copy
// otherwise. It returns the lane's title (its ID when it has none), and
// false when p may not read it or it does not exist.
func (s *Service) lane(ctx context.Context, p access.Principal, c *schema.Collection, lane string) (string, bool) {
	target := s.Store.Registry().Collection(c.Field(c.TimelineOf().Lanes).Target)
	if target == nil || lane == "" {
		return "", false
	}
	draft := false
	if target.Drafts {
		ok, err := s.Store.Reaches(ctx, p, access.Preview, target.Name, lane)
		draft = err == nil && ok
	}
	rec, err := s.Store.Get(ctx, p, target.Name, lane, store.ReadOptions{Draft: draft, Fields: []string{target.TitleField}})
	if err != nil {
		return "", false
	}
	title := text(rec[target.TitleField])
	if title == "" {
		title = lane
	}
	return title, true
}

// mayLane reports whether p may read lane; "" (the whole collection) is
// the collection's, which allow checks.
func (s *Service) mayLane(ctx context.Context, p access.Principal, c *schema.Collection, lane string, cache laneCache) bool {
	if lane == "" {
		return true
	}
	if seen, ok := cache[lane]; ok {
		return seen.ok
	}
	title, ok := s.lane(ctx, p, c, lane)
	if cache != nil {
		cache[lane] = laneSeen{title: title, ok: ok}
	}
	return ok
}

// checkLane checks that lane is a record of the lanes' collection p may
// read, as the page's list offers it, and returns its title.
func (s *Service) checkLane(ctx context.Context, p access.Principal, c *schema.Collection, lane string, errs *i18n.Problems) string {
	title, ok := s.lane(ctx, p, c, lane)
	if !ok {
		errs.Add("lane", i18n.M("server.calendars.unknownLane"))
		return ""
	}
	return title
}

// lockLane locks lane's row of the lanes' collection until the current
// transaction ends, as a lane's deletion (whose hook removes the lane's
// feeds and calendars) and NoOverlap lock it, and reports whether it
// exists: a feed or calendar made for a lane being deleted either waits
// for the deletion and finds no lane, or is made first and removed with
// it. On SQLite, which runs one write at a time, the lock is the write.
func (s *Service) lockLane(ctx context.Context, c *schema.Collection, lane string) (bool, error) {
	if !isID(lane) {
		return false, nil // not an ID, so no lane
	}
	var found []struct {
		ID string `db:"id"`
	}
	if err := db.Table(c.Field(c.TimelineOf().Lanes).Target).Select("id").WhereEq("id", lane).LockForUpdate().GetInto(ctx, &found); err != nil {
		return false, err
	}
	return len(found) > 0, nil
}

// isID reports whether s is a record's ID as the store writes it.
func isID(s string) bool { return len(s) == 36 && uuid.Validate(s) == nil }

// delegable refuses a feed of lane ("" for the whole collection) that p
// may not make or rotate because the application reads less to p than
// p's role says (store.Store.Narrowed): a feed reads as a role, through
// the role's permissions, and RoleDef.Covers compares only those, so a
// person whose own grants, record rules or field rules narrow what they
// read could otherwise hand on, through the feed, what is hidden from
// them. With a lane, the lane's own record rules do not matter (the lane
// is one p reads, and the feed holds only its records); for the whole
// collection they do, since the feed names every lane.
func (s *Service) delegable(ctx context.Context, p access.Principal, c *schema.Collection, lane string) error {
	if p.Kind == access.System {
		return nil
	}
	target := s.Store.Registry().Collection(c.Field(c.TimelineOf().Lanes).Target)
	records, fields, err := s.Store.Narrowed(ctx, p, c.Name)
	if err != nil {
		return err
	}
	if records || fields {
		return store.NewConflictError(i18n.M("server.calendars.narrowed", "collection", c.Label))
	}
	laneRecords, laneFields, err := s.Store.Narrowed(ctx, p, target.Name)
	if err != nil {
		return err
	}
	if laneFields || (lane == "" && laneRecords) {
		return store.NewConflictError(i18n.M("server.calendars.narrowed", "collection", target.Label))
	}
	return nil
}

// laneTitle names a lane in versions, as p, who changes it, reads it.
func (s *Service) laneTitle(ctx context.Context, p access.Principal, c *schema.Collection, lane string) string {
	if lane == "" {
		return c.Label
	}
	if title, ok := s.lane(ctx, p, c, lane); ok {
		return title
	}
	return lane
}

// --- Feeds -----------------------------------------------------------------------

// FeedInput is a feed to make: its lane ("" for the whole collection) and
// the role it reads as ("" for the collection's).
type FeedInput struct {
	Lane    string `json:"lane"`
	ReadsAs string `json:"reads_as"`
}

func feedSnapshot(f FeedRow, name string) map[string]any {
	return map[string]any{"collection": f.Collection, "lane": f.Lane, "name": name, "reads_as": f.ReadsAs, "hint": f.Hint}
}

// CreateFeed makes a feed and returns it with its address, shown this
// once. A lane has one feed; asking again is a conflict.
func (s *Service) CreateFeed(ctx context.Context, p access.Principal, name string, in FeedInput) (FeedRow, string, error) {
	c, err := s.collection(name, "feeds")
	if err != nil {
		return FeedRow{}, "", err
	}
	if _, err := ensure(ctx, false); err != nil {
		return FeedRow{}, "", err
	}
	token, hash, err := newToken()
	if err != nil {
		return FeedRow{}, "", err
	}
	f, err := db.TransactionValue(ctx, func(ctx context.Context) (FeedRow, error) {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return FeedRow{}, err
		}
		var errs i18n.Problems
		in.Lane = store.CanonicalID(strings.TrimSpace(in.Lane))
		in.ReadsAs = strings.TrimSpace(in.ReadsAs)
		if in.ReadsAs == "" {
			in.ReadsAs = c.CalendarFeedsOf().FeedRoleOf()
		}
		// The lane and the role first, locked in the order their deletions
		// take them, so neither is deleted between these checks and the
		// feed's row: their deletions remove the feeds of either.
		title := c.Label
		if in.Lane != "" {
			found, err := s.lockLane(ctx, c, in.Lane)
			if err != nil {
				return FeedRow{}, err
			}
			if found {
				title = s.checkLane(ctx, p, c, in.Lane, &errs)
			} else {
				errs.Add("lane", i18n.M("server.calendars.unknownLane"))
			}
		}
		roleFound, err := accounts.LockRole(ctx, in.ReadsAs)
		if err != nil {
			return FeedRow{}, err
		}
		ok := false
		if roleFound {
			if ok, err = s.mayGive(ctx, p, in.ReadsAs); err != nil {
				return FeedRow{}, err
			}
		}
		if !ok {
			errs.Add("reads_as", i18n.M("server.calendars.role", "role", in.ReadsAs))
		}
		if ok {
			// A role that may not read the dates or the lane would make an
			// address that never works.
			f, err := s.feedHides(ctx, c, in.ReadsAs, in.Lane)
			if err != nil {
				return FeedRow{}, err
			}
			if f != nil {
				errs.Add("reads_as", i18n.M("server.calendars.roleFields", "role", in.ReadsAs, "field", c.FieldLabel(f)))
			}
		}
		if len(errs) > 0 {
			return FeedRow{}, store.NewInvalidError(errs)
		}
		if err := s.delegable(ctx, p, c, in.Lane); err != nil {
			return FeedRow{}, err
		}
		n, err := db.Table(FeedsTable).WhereEq("collection", c.Name).WhereEq("lane", in.Lane).Count(ctx)
		if err != nil {
			return FeedRow{}, err
		}
		if n > 0 {
			return FeedRow{}, store.NewConflictError(i18n.M("server.calendars.feedExists"))
		}
		f := FeedRow{
			ID: uuid.Must(uuid.NewV7()).String(), Collection: c.Name, Lane: in.Lane, ReadsAs: in.ReadsAs,
			TokenHash: hash, Hint: hintOf(token), CreatedAt: clock.Now(ctx).UTC(),
		}
		if err := db.Table(FeedsTable).Insert(ctx, db.Values{
			"id": f.ID, "collection": f.Collection, "lane": f.Lane, "reads_as": f.ReadsAs,
			"token_hash": f.TokenHash, "hint": f.Hint, "created_at": f.CreatedAt,
		}); err != nil {
			return FeedRow{}, err
		}
		snap := feedSnapshot(f, title)
		_, err = version.Append(ctx, p, access.CalendarFeeds, f.ID, version.Created, slices.Sorted(maps.Keys(snap)), snap)
		return f, err
	})
	if err != nil {
		return FeedRow{}, "", err
	}
	return f, s.FeedURL(ctx, token), nil
}

// lockedFeed locks feed id of c in the current transaction, for p to
// change: it must be of a lane p may read.
func (s *Service) lockedFeed(ctx context.Context, p access.Principal, c *schema.Collection, id string) (FeedRow, error) {
	f, err := findFeed(ctx, id, true)
	if err != nil || f.Collection != c.Name || !s.mayLane(ctx, p, c, f.Lane, nil) {
		return FeedRow{}, store.ErrNotFound
	}
	return f, nil
}

// RotateFeed gives a feed a new token, and returns its new address, shown
// this once. The old address stops at once. Only someone who could make
// the feed may rotate it: the role it reads as must be one theirs covers,
// or the new address would show them what their role hides.
func (s *Service) RotateFeed(ctx context.Context, p access.Principal, name, id string) (string, error) {
	c, err := s.collection(name, "feeds")
	if err != nil {
		return "", err
	}
	token, hash, err := newToken()
	if err != nil {
		return "", err
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return err
		}
		f, err := s.lockedFeed(ctx, p, c, id)
		if err != nil {
			return err
		}
		ok, err := s.mayGive(ctx, p, f.ReadsAs)
		if err != nil {
			return err
		}
		if !ok {
			return store.NewConflictError(i18n.M("server.calendars.roleRotate", "role", f.ReadsAs))
		}
		hidden, err := s.feedHides(ctx, c, f.ReadsAs, f.Lane)
		if err != nil {
			return err
		}
		if hidden != nil {
			return store.NewConflictError(i18n.M("server.calendars.roleFieldsRotate", "role", f.ReadsAs, "field", c.FieldLabel(hidden)))
		}
		if err := s.delegable(ctx, p, c, f.Lane); err != nil {
			return err
		}
		now := clock.Now(ctx).UTC()
		if _, err := db.Table(FeedsTable).WhereEq("id", id).Update(ctx, db.Values{
			"token_hash": hash, "hint": hintOf(token), "rotated_at": now, "last_read_at": nil,
		}); err != nil {
			return err
		}
		f.Hint = hintOf(token)
		_, err = version.Append(ctx, p, access.CalendarFeeds, id, version.Updated, []string{"hint", "token"}, feedSnapshot(f, s.laneTitle(ctx, p, c, f.Lane)))
		return err
	})
	if err != nil {
		return "", err
	}
	return s.FeedURL(ctx, token), nil
}

// RevokeFeed deletes a feed: its address stops at once. Anyone who may
// manage calendars and read the lane may revoke it, whatever role it reads
// as, since that only stops it.
func (s *Service) RevokeFeed(ctx context.Context, p access.Principal, name, id string) error {
	c, err := s.collection(name, "feeds")
	if err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return err
		}
		f, err := s.lockedFeed(ctx, p, c, id)
		if err != nil {
			return err
		}
		if _, err := db.Table(FeedsTable).WhereEq("id", id).Delete(ctx); err != nil {
			return err
		}
		_, err = version.Append(ctx, p, access.CalendarFeeds, id, version.Deleted, nil, feedSnapshot(f, s.laneTitle(ctx, p, c, f.Lane)))
		return err
	})
}

// ErrNoFeed is a token that names no feed, or a feed of a collection that
// no longer offers them, or one whose role no longer reads it or the
// fields it needs (its start, end and lane).
var ErrNoFeed = errors.New("calendar: no such feed")

// Rendered is a feed's iCal body.
type Rendered struct {
	Body []byte
	// Modified is when the newest of its records last changed, or when
	// the feed was made or rotated, whichever is later.
	Modified time.Time
	Name     string
}

// feedPrincipal is who a feed reads as.
func feedPrincipal(f FeedRow) access.Principal {
	return access.Principal{Kind: access.User, Name: "Calendar feed", Role: access.Role(f.ReadsAs)}
}

// feedHides returns the first of the fields a feed of lane ("" for the
// whole collection) filters or sorts on, the timeline's start and end and,
// for a lane's feed, its lane, that the role may not read, or nil: the
// feed's list would be refused (the 0.3 final review, medium 4). A role
// that may not read the collection at all hides none; its feed is empty.
// Other fields, such as the title, are left blank when hidden.
func (s *Service) feedHides(ctx context.Context, c *schema.Collection, role, lane string) (*schema.Field, error) {
	t := c.TimelineOf()
	need := []string{t.Start, t.End}
	if lane != "" {
		need = append(need, t.Lanes)
	}
	hidden, err := s.Store.HiddenFields(ctx, feedPrincipal(FeedRow{ReadsAs: role}), c.Name, need...)
	var denied *store.DeniedError
	if errors.As(err, &denied) {
		return nil, nil
	}
	if err != nil || len(hidden) == 0 {
		return nil, err
	}
	return c.Field(hidden[0]), nil
}

// Feed returns the feed a token opens, rendered. It notes when the feed
// was last read, at most once an hour. A feed whose role is gone, has
// full access or is Public is refused: its role is looked up by name
// each time, so one promoted since, or deleted and made again, must not
// widen what an old address shows.
func (s *Service) Feed(ctx context.Context, token string) (Rendered, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return Rendered{}, ErrNoFeed
	}
	// Fail closed: no feed is served while the tables are incomplete.
	st, err := TablesState(ctx)
	if err != nil {
		return Rendered{}, err
	}
	if st != TablesReady {
		return Rendered{}, ErrNoFeed
	}
	f, err := feedByHash(ctx, digest(token))
	if errors.Is(err, errNoRow) {
		return Rendered{}, ErrNoFeed
	}
	if err != nil {
		return Rendered{}, err
	}
	c, err := s.collection(f.Collection, "feeds")
	if err != nil {
		return Rendered{}, ErrNoFeed
	}
	if err := s.stillReads(ctx, f); err != nil {
		return Rendered{}, err
	}
	// A role that may no longer read the dates or the lane, as when a
	// field rule hid one after the feed was made, answers as no feed, not
	// as an error of the server.
	if hidden, err := s.feedHides(ctx, c, f.ReadsAs, f.Lane); err != nil {
		return Rendered{}, err
	} else if hidden != nil {
		slog.WarnContext(ctx, "pannier: a calendar feed's role may not read a field the feed needs; the feed is refused", "feed", f.ID, "role", f.ReadsAs, "field", hidden.Name)
		return Rendered{}, ErrNoFeed
	}
	out, err := s.render(ctx, c, f)
	if err != nil {
		return Rendered{}, err
	}
	// Again once rendered: the records were read with the policy of their
	// own moment, so a role promoted, or a feed revoked, while they were
	// read must not see its body go out.
	if err := s.stillReads(ctx, f); err != nil {
		return Rendered{}, err
	}
	now := clock.Now(ctx).UTC()
	if f.LastReadAt == nil || now.Sub(*f.LastReadAt) > time.Hour {
		if _, err := db.Table(FeedsTable).WhereEq("id", f.ID).Update(ctx, db.Values{"last_read_at": now}); err != nil {
			slog.WarnContext(ctx, "pannier: could not note a calendar feed's read", "error", err)
		}
	}
	return out, nil
}

// stillReads checks that f may still be read: it exists with the same
// token, and its role exists, has no full access and is not Public.
func (s *Service) stillReads(ctx context.Context, f FeedRow) error {
	now, err := feedByHash(ctx, f.TokenHash)
	if errors.Is(err, errNoRow) || (err == nil && now.ID != f.ID) {
		return ErrNoFeed
	}
	if err != nil {
		return err
	}
	policy, err := accounts.LoadPolicy(ctx)
	if err != nil {
		return err
	}
	if role, ok := policy.Role(access.Role(f.ReadsAs)); !ok || role.Super || role.Name == access.Public {
		slog.WarnContext(ctx, "pannier: a calendar feed's role is gone or has full access; the feed is refused", "feed", f.ID, "role", f.ReadsAs)
		return ErrNoFeed
	}
	return nil
}

// render reads the feed's records through the ordinary list query as its
// role, leaves out those that leave their lane free (a cancelled booking),
// and writes at most FeedMax of the others.
//
// What a role reads is not all a feed may show: a field may be private
// (shown to signed-in roles, never to the public) and still readable by
// the feed's role. The start, end and lane fields are checked not to be
// private when the application starts; the record's title stands in for
// an empty FeedTitle only when it is not private, and the lanes' titles
// name the events' LOCATION and the calendar only when theirs is not.
func (s *Service) render(ctx context.Context, c *schema.Collection, f FeedRow) (Rendered, error) {
	t := c.TimelineOf()
	spec := t.Feeds
	p := feedPrincipal(f)
	now := clock.Now(ctx).UTC()
	startField := c.Field(t.Start)
	allDay := startField.Kind == schema.KindDate
	bound := func(at time.Time) string { return store.BlockValue(startField.Kind, at, time.UTC) }
	opts := store.ListOptions{
		Limit: 100, Sort: t.Start,
		Filters: []store.Filter{
			{Path: t.Start, Op: "lt", Values: []string{bound(now.Add(FeedAhead))}},
			{Path: t.End, Op: "gt", Values: []string{bound(now.Add(-FeedPast))}},
		},
	}
	if f.Lane != "" {
		opts.Filters = append(opts.Filters, store.Filter{Path: t.Lanes, Op: "eq", Values: []string{f.Lane}})
	}
	// Pages are filtered as they are read, so records that leave their
	// lane free do not count toward FeedMax.
	var items []store.Record
	for len(items) < FeedMax {
		page, err := s.Store.List(ctx, p, c.Name, opts)
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			break // the role reads nothing: an empty feed
		}
		var invalid *store.InvalidError
		if errors.As(err, &invalid) {
			// A field rule changed since Feed checked the role's fields.
			return Rendered{}, ErrNoFeed
		}
		if err != nil {
			return Rendered{}, err
		}
		ids := make([]string, 0, len(page.Items))
		for _, it := range page.Items {
			if id, ok := it["id"].(string); ok {
				ids = append(ids, id)
			}
		}
		holding, err := s.Store.Holding(ctx, c.Name, ids)
		if err != nil {
			return Rendered{}, err
		}
		for _, it := range page.Items {
			if id, _ := it["id"].(string); id != "" && holding[id] && len(items) < FeedMax {
				items = append(items, it)
			}
		}
		if len(page.Items) < opts.Limit {
			break
		}
		opts.Offset += opts.Limit
	}
	lanes := s.laneTitles(ctx, p, c)
	modified := f.CreatedAt
	if f.RotatedAt != nil && f.RotatedAt.After(modified) {
		modified = *f.RotatedAt
	}
	feed := Feed{Name: c.Label}
	if title := lanes[f.Lane]; f.Lane != "" && title != "" {
		feed.Name = c.Label + ": " + title
	}
	neutral := c.SingularLabel().String()
	titleField := c.Field(c.TitleField)
	titleOK := titleField != nil && !titleField.Private
	for _, it := range items {
		id, _ := it["id"].(string)
		start, ok1 := parseValue(it[t.Start])
		end, ok2 := parseValue(it[t.End])
		if !ok1 || !ok2 || !end.After(start) {
			continue
		}
		stamp, ok := parseValue(it["_updated_at"])
		if !ok {
			stamp = f.CreatedAt
		}
		if stamp.After(modified) {
			modified = stamp
		}
		var summary string
		switch {
		case spec.Title != "":
			// The pattern, or nothing else: a field it names that the
			// role may not read leaves it empty, and falling back to
			// the title could show what the pattern was chosen to avoid.
			summary = strings.TrimSpace(fill(c, it, spec.Title))
		case titleOK:
			summary = strings.TrimSpace(text(it[c.TitleField]))
		}
		if summary == "" {
			summary = neutral
		}
		e := Event{
			UID: id + "@" + c.Name + ".pannier", Start: start, End: end, AllDay: allDay, Stamp: stamp,
			Summary:  summary,
			Location: lanes[idOf(it[t.Lanes])],
		}
		if spec.Description != "" {
			e.Description = strings.TrimSpace(fill(c, it, spec.Description))
		}
		feed.Events = append(feed.Events, e)
	}
	return Rendered{Body: Write(feed), Modified: modified, Name: feed.Name}, nil
}

// laneTitles reads the lanes' titles as p, for each event's LOCATION and
// the calendar's name; lanes p may not read have none, and none has one
// when the lanes' title field is private.
func (s *Service) laneTitles(ctx context.Context, p access.Principal, c *schema.Collection) map[string]string {
	target := s.Store.Registry().Collection(c.Field(c.TimelineOf().Lanes).Target)
	out := map[string]string{}
	if f := target.Field(target.TitleField); f == nil || f.Private {
		return out
	}
	opts := store.ListOptions{Limit: 100, Fields: []string{target.TitleField}}
	for range 10 {
		page, err := s.Store.List(ctx, p, target.Name, opts)
		if err != nil {
			break
		}
		for _, rec := range page.Items {
			if id, ok := rec["id"].(string); ok {
				out[id] = text(rec[target.TitleField])
			}
		}
		if len(page.Items) < opts.Limit {
			break
		}
		opts.Offset += opts.Limit
	}
	return out
}

// fill fills a pattern from a record as the feed's role read it: a hidden
// field is empty, a select its option's label.
func fill(c *schema.Collection, rec store.Record, pattern string) string {
	return schema.FillPattern(pattern, func(name string) string {
		f, v := c.Field(name), rec[name]
		if f == nil || v == nil {
			return ""
		}
		if f.Kind == schema.KindSelect {
			if s, ok := v.(string); ok {
				return c.OptionLabel(f, s).Text
			}
		}
		if f.Kind == schema.KindDecimal {
			if r, ok := v.(*big.Rat); ok {
				return r.FloatString(f.Places)
			}
		}
		return text(v)
	})
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "yes"
		}
		return "no"
	case fmt.Stringer:
		return x.String()
	case map[string]any:
		if t, ok := x["title"].(string); ok {
			return t
		}
		id, _ := x["id"].(string)
		return id
	}
	return fmt.Sprint(v)
}

func idOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		id, _ := x["id"].(string)
		return id
	}
	return ""
}

// parseValue reads a date ("2026-12-19", as midnight UTC) or a date-time.
func parseValue(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x.UTC(), true
	case string:
		if t, err := time.Parse(time.DateOnly, x); err == nil {
			return t, true
		}
		if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// --- Imports ---------------------------------------------------------------------

// ImportInput is a calendar a lane imports.
type ImportInput struct {
	Lane string `json:"lane"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

func importSnapshot(r ImportRow, lane string) map[string]any {
	return map[string]any{"collection": r.Collection, "lane": r.Lane, "lane_title": lane, "name": r.Name, "url": r.URLMasked}
}

// AddImport adds a calendar to a lane, then fetches it once.
func (s *Service) AddImport(ctx context.Context, p access.Principal, name string, in ImportInput) (ImportRow, error) {
	c, err := s.collection(name, "imports")
	if err != nil {
		return ImportRow{}, err
	}
	r, err := s.insertImport(ctx, p, c, in, false)
	if err != nil {
		return ImportRow{}, err
	}
	return s.fetch(ctx, r.ID, nil)
}

// insertImport validates and stores an imported calendar, with its
// version. seeded skips the address checks, for a seed's own sample, and
// allows none: a calendar without an address is never fetched until
// someone gives it one (UpdateImport).
func (s *Service) insertImport(ctx context.Context, p access.Principal, c *schema.Collection, in ImportInput, seeded bool) (ImportRow, error) {
	if _, err := ensure(ctx, false); err != nil {
		return ImportRow{}, err
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (ImportRow, error) {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return ImportRow{}, err
		}
		var errs i18n.Problems
		in.Lane, in.Name, in.URL = store.CanonicalID(strings.TrimSpace(in.Lane)), strings.TrimSpace(in.Name), strings.TrimSpace(in.URL)
		// The lane first, locked, so it is not deleted between this check
		// and the calendar's row: its deletion removes its calendars.
		var lane string
		found, err := s.lockLane(ctx, c, in.Lane)
		if err != nil {
			return ImportRow{}, err
		}
		if found {
			lane = s.checkLane(ctx, p, c, in.Lane, &errs)
		} else {
			errs.Add("lane", i18n.M("server.calendars.unknownLane"))
		}
		switch {
		case in.Name == "":
			errs.Add("name", i18n.M("server.calendars.nameRequired"))
		case utf8.RuneCountInString(in.Name) > maxName:
			errs.Add("name", i18n.M("server.calendars.nameLong", "max", maxName))
		}
		address := in.URL
		switch {
		case in.URL == "" && seeded:
		case in.URL == "":
			errs.Add("url", i18n.M("server.calendars.urlRequired"))
		case len(in.URL) > maxURL:
			errs.Add("url", i18n.M("server.calendars.urlLong", "max", maxURL))
		case !seeded:
			var code string
			if address, code = NormalizeURL(in.URL); code != "" {
				errs.Add("url", i18n.M("server.calendars.url."+code))
			}
		}
		if len(errs) > 0 {
			return ImportRow{}, store.NewInvalidError(errs)
		}
		sealed, err := seal(ctx, address)
		if err != nil {
			return ImportRow{}, err
		}
		now := clock.Now(ctx).UTC()
		r := ImportRow{
			ID: uuid.Must(uuid.NewV7()).String(), Collection: c.Name, Lane: in.Lane, Name: in.Name,
			URL: sealed, URLMasked: MaskURL(address), CreatedAt: now, UpdatedAt: now,
		}
		if err := db.Table(ImportsTable).Insert(ctx, db.Values{
			"id": r.ID, "collection": r.Collection, "lane": r.Lane, "name": r.Name, "url": r.URL,
			"url_masked": r.URLMasked, "created_at": now, "updated_at": now,
		}); err != nil {
			return ImportRow{}, err
		}
		snap := importSnapshot(r, lane)
		_, err = version.Append(ctx, p, access.CalendarImports, r.ID, version.Created, slices.Sorted(maps.Keys(snap)), snap)
		return r, err
	})
}

// seal encrypts an address with APP_KEY; no address stays empty.
func seal(ctx context.Context, address string) (string, error) {
	if address == "" {
		return "", nil
	}
	return crypt.EncryptString(ctx, address)
}

// UpdateImport changes an imported calendar's name and address, such as
// the address a seed's calendar was made without (ADR 0055), then fetches
// it once, as AddImport does.
func (s *Service) UpdateImport(ctx context.Context, p access.Principal, name, id string, in ImportInput) (ImportRow, error) {
	c, err := s.collection(name, "imports")
	if err != nil {
		return ImportRow{}, err
	}
	if _, err := ensure(ctx, false); err != nil {
		return ImportRow{}, err
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return err
		}
		r, err := findImport(ctx, id, true)
		if err != nil || r.Collection != c.Name || !s.mayLane(ctx, p, c, r.Lane, nil) {
			return store.ErrNotFound
		}
		var errs i18n.Problems
		in.Name, in.URL = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL)
		switch {
		case in.Name == "":
			errs.Add("name", i18n.M("server.calendars.nameRequired"))
		case utf8.RuneCountInString(in.Name) > maxName:
			errs.Add("name", i18n.M("server.calendars.nameLong", "max", maxName))
		}
		address := in.URL
		switch {
		case in.URL == "":
			errs.Add("url", i18n.M("server.calendars.urlRequired"))
		case len(in.URL) > maxURL:
			errs.Add("url", i18n.M("server.calendars.urlLong", "max", maxURL))
		default:
			var code string
			if address, code = NormalizeURL(in.URL); code != "" {
				errs.Add("url", i18n.M("server.calendars.url."+code))
			}
		}
		if len(errs) > 0 {
			return store.NewInvalidError(errs)
		}
		sealed, err := seal(ctx, address)
		if err != nil {
			return err
		}
		now := clock.Now(ctx).UTC()
		r.Name, r.URL, r.URLMasked, r.UpdatedAt = in.Name, sealed, MaskURL(address), now
		// A new address starts afresh: the validators and failures were
		// the old one's. The last good copy stays until a fetch reads.
		if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{
			"name": r.Name, "url": r.URL, "url_masked": r.URLMasked, "updated_at": now,
			"etag": nil, "last_modified": nil, "error": nil, "error_detail": nil,
			"failing_since": nil, "failing_notified_at": nil,
		}); err != nil {
			return err
		}
		snap := importSnapshot(r, s.laneTitle(ctx, p, c, r.Lane))
		_, err = version.Append(ctx, p, access.CalendarImports, r.ID, version.Updated, []string{"name", "url"}, snap)
		return err
	})
	if err != nil {
		return ImportRow{}, err
	}
	return s.fetch(ctx, id, nil)
}

// RemoveImport deletes an imported calendar and its blocked ranges.
func (s *Service) RemoveImport(ctx context.Context, p access.Principal, name, id string) error {
	c, err := s.collection(name, "imports")
	if err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return err
		}
		r, err := findImport(ctx, id, true)
		if err != nil || r.Collection != c.Name || !s.mayLane(ctx, p, c, r.Lane, nil) {
			return store.ErrNotFound
		}
		return removeImport(ctx, p, r, s.laneTitle(ctx, p, c, r.Lane))
	})
}

// removeImport deletes r and its ranges, with its version, in the
// current transaction.
func removeImport(ctx context.Context, p access.Principal, r ImportRow, laneTitle string) error {
	if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Delete(ctx); err != nil {
		return err
	}
	if err := store.DeleteBlocks(ctx, r.ID); err != nil {
		return err
	}
	_, err := version.Append(ctx, p, access.CalendarImports, r.ID, version.Deleted, nil, importSnapshot(r, laneTitle))
	return err
}

// FetchNow fetches one imported calendar at once. Who asks is checked
// inside the transaction that claims the fetch, with the calendar locked.
// A calendar without an address is refused, on its url.
func (s *Service) FetchNow(ctx context.Context, p access.Principal, name, id string) (ImportRow, error) {
	c, err := s.collection(name, "imports")
	if err != nil {
		return ImportRow{}, err
	}
	return s.fetch(ctx, id, func(ctx context.Context, r ImportRow) error {
		if err := s.allow(ctx, p, access.Update, c); err != nil {
			return err
		}
		if r.Collection != c.Name || !s.mayLane(ctx, p, c, r.Lane, nil) {
			return store.ErrNotFound
		}
		if !r.HasAddress() {
			var errs i18n.Problems
			errs.Add("url", i18n.M("server.calendars.noAddress"))
			return store.NewInvalidError(errs)
		}
		return nil
	})
}

// errNoAddress is a calendar without an address, which is never fetched.
var errNoAddress = errors.New("calendar: no address yet")

// seedingKey marks the claim SeedImport makes to store a seed's copy,
// which fetches nothing.
type seedingKey struct{}

func seeding(ctx context.Context) bool { return ctx.Value(seedingKey{}) != nil }

// errNotDue is a calendar the scheduler finds fetched meanwhile.
var errNotDue = errors.New("calendar: fetched meanwhile")

// FetchAll fetches every imported calendar not fetched for Every, for the
// scheduler. A calendar that fails keeps its last good copy; one without
// an address is never fetched. While the calendar tables are incomplete
// it fetches nothing and says so.
func (s *Service) FetchAll(ctx context.Context) error {
	if ok, err := ensure(ctx, true); err != nil || !ok {
		return err
	}
	all, err := imports(ctx, "")
	if err != nil {
		return err
	}
	now := clock.Now(ctx).UTC()
	due := func(r ImportRow) bool { return r.FetchedAt == nil || now.Sub(*r.FetchedAt) >= Every-time.Minute }
	for _, r := range all {
		if c := s.Store.Registry().Collection(r.Collection); c == nil || !c.ImportsCalendars() {
			continue
		}
		if !due(r) || !r.HasAddress() {
			continue
		}
		// Again under the claim's lock: a Fetch now since the list was
		// read has made it not due.
		_, err := s.fetch(ctx, r.ID, func(_ context.Context, r ImportRow) error {
			if !due(r) {
				return errNotDue
			}
			return nil
		})
		if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, errNotDue) {
			slog.WarnContext(ctx, "pannier: an imported calendar could not be stored", "calendar", r.Name, "error", err)
		}
	}
	return nil
}

// errStale is a fetch that another, newer one overtook, or whose calendar
// or lane was removed while it waited: its result is dropped.
var errStale = errors.New("calendar: a newer fetch, or a removal, overtook this one")

// claim takes the next generation of import id for a fetch about to
// start, when check (if not nil) allows it, with the calendar's row
// locked; only the newest claim may store a result. A calendar without an
// address is never claimed for a fetch: errNoAddress. It returns the row as
// it locked it, with the new generation: the fetch sends that row's
// address and validators, never those of a list read earlier, which a
// fetch stored meanwhile may have replaced.
func claim(ctx context.Context, id string, check func(ctx context.Context, r ImportRow) error) (ImportRow, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (ImportRow, error) {
		r, err := findImport(ctx, id, true)
		if errors.Is(err, errNoRow) {
			return ImportRow{}, store.ErrNotFound
		}
		if err != nil {
			return ImportRow{}, err
		}
		if check != nil {
			if err := check(ctx, r); err != nil {
				return ImportRow{}, err
			}
		}
		if !r.HasAddress() && !seeding(ctx) {
			return ImportRow{}, errNoAddress
		}
		r.Generation++
		_, err = db.Table(ImportsTable).WhereEq("id", id).Update(ctx, db.Values{"generation": r.Generation})
		return r, err
	})
}

// current locks import id in the current transaction and checks that gen
// is still its newest fetch.
func current(ctx context.Context, id string, gen int) (ImportRow, error) {
	r, err := findImport(ctx, id, true)
	if errors.Is(err, errNoRow) {
		return ImportRow{}, errStale
	}
	if err != nil {
		return ImportRow{}, err
	}
	if r.Generation != gen {
		return ImportRow{}, errStale
	}
	return r, nil
}

// fetch fetches import id and, when it reads, replaces its blocked ranges
// with what it holds. A failure keeps the last good copy and records the
// error. It claims a generation first (when check allows it) and stores
// nothing once a newer fetch has claimed one, or once the calendar is
// gone. The error returned is check's, a database's, or store.ErrNotFound
// for a calendar removed meanwhile; a failed fetch is in the row.
func (s *Service) fetch(ctx context.Context, id string, check func(ctx context.Context, r ImportRow) error) (ImportRow, error) {
	r, err := claim(ctx, id, check)
	if err != nil {
		return ImportRow{}, err
	}
	gen := r.Generation
	now := clock.Now(ctx).UTC()
	settled := func(err error) (ImportRow, error) {
		if errors.Is(err, errStale) {
			// Whatever the newer fetch or the removal left.
			latest, ferr := findImport(ctx, r.ID, false)
			if errors.Is(ferr, errNoRow) {
				return r, store.ErrNotFound
			}
			return latest, ferr
		}
		if err != nil {
			return r, err
		}
		return findImport(ctx, r.ID, false)
	}
	address, err := r.Address(ctx)
	if err != nil {
		return settled(s.fail(ctx, r, gen, now, ErrUnreadURL, ""))
	}
	got, err := s.Fetcher.Fetch(ctx, address, deref(r.ETag), deref(r.LastModified))
	if err != nil {
		var fe *FetchError
		if errors.As(err, &fe) {
			return settled(s.fail(ctx, r, gen, now, fe.Code, fe.Detail))
		}
		return settled(s.fail(ctx, r, gen, now, ErrNetwork, ""))
	}
	if got.NotModified && r.CopiedAt != nil {
		return settled(db.Transaction(ctx, func(ctx context.Context) error {
			if _, err := current(ctx, r.ID, gen); err != nil {
				return err
			}
			_, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{
				"fetched_at": now, "copied_at": now, "error": nil, "error_detail": nil,
				"failing_since": nil, "failing_notified_at": nil,
			})
			return err
		}))
	}
	pctx, cancel := context.WithTimeout(ctx, ParseTimeout)
	parsed, err := Parse(pctx, bytes.NewReader(got.Body), s.loc())
	cancel()
	if err != nil {
		code := ErrNotICal
		switch {
		case errors.Is(err, ErrMalformed):
			code = ErrDamaged
		case errors.Is(err, ErrTooManyEvents):
			code = ErrTooMany
		case errors.Is(err, context.DeadlineExceeded):
			code = ErrTimeout
		}
		return settled(s.fail(ctx, r, gen, now, code, ""))
	}
	err = s.store(ctx, r, gen, parsed, now, got.ETag, got.LastModified)
	if err != nil && !errors.Is(err, errStale) {
		// The copy was read but not stored (its transaction rolled back):
		// say so, so the page does not show the old copy as current.
		slog.WarnContext(ctx, "pannier: an imported calendar was read but could not be stored", "calendar", r.Name, "error", err)
		if ferr := s.fail(ctx, r, gen, now, ErrNotSaved, ""); ferr != nil && !errors.Is(ferr, errStale) {
			return r, errors.Join(err, ferr)
		}
		return settled(nil)
	}
	return settled(err)
}

// fail records a failed fetch of r, keeping its last good copy, when gen
// is still its newest. A calendar without a good fetch for FailingFor
// (since its last good copy, or since it was added) is told, once, to the
// people who may manage it.
func (s *Service) fail(ctx context.Context, r ImportRow, gen int, now time.Time, code, detail string) error {
	detail = bounded(detail, maxDetail)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		cur, err := current(ctx, r.ID, gen)
		if err != nil {
			return err
		}
		since := cur.CreatedAt.UTC()
		switch {
		case cur.FailingSince != nil:
			since = cur.FailingSince.UTC()
		case cur.CopiedAt != nil:
			since = cur.CopiedAt.UTC()
		}
		if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{
			"fetched_at": now, "error": code, "error_detail": nullable(detail), "failing_since": since,
		}); err != nil {
			return err
		}
		if now.Sub(since) < FailingFor || cur.FailingNotifiedAt != nil {
			return nil
		}
		// The marker and the notification are written together, under
		// this generation's lock, so a good fetch cannot come between
		// them; in a savepoint, so a notification that cannot be written,
		// or that reached no one (no one may manage the calendar today),
		// leaves the marker unset, for a later failure to try again,
		// without undoing the failure itself.
		err = db.Transaction(ctx, func(ctx context.Context) error {
			if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{"failing_notified_at": now}); err != nil {
				return err
			}
			told, err := s.tellFailing(ctx, cur)
			if err == nil && told == 0 {
				return errNobody
			}
			return err
		})
		if err != nil && !errors.Is(err, errNobody) {
			slog.WarnContext(ctx, "pannier: could not tell that an imported calendar keeps failing", "calendar", r.Name, "error", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// The code only: a detail comes from the calendar's server.
	slog.WarnContext(ctx, "pannier: an imported calendar could not be fetched; its last good copy is kept", "calendar", r.Name, "error", code)
	return nil
}

// errNobody is a failure notice no one could be given.
var errNobody = errors.New("calendar: no one may manage the calendar")

// tellFailing notifies the people who may manage r as Overview lists it
// (update on calendar sync, read on the collection and on r's lane) that r
// keeps failing, and returns how many were told.
func (s *Service) tellFailing(ctx context.Context, r ImportRow) (int, error) {
	c := s.Store.Registry().Collection(r.Collection)
	if c == nil || c.TimelineOf() == nil {
		return 0, nil
	}
	n := &notifications.Notifier{Store: s.Store}
	return n.CalendarFailing(ctx, r.ID, r.Collection, func(p access.Principal) bool {
		return s.allow(ctx, p, access.Update, c) == nil && s.mayLane(ctx, p, c, r.Lane, nil)
	})
}

// store keeps parsed as r's last good copy, when gen is still its newest
// fetch and r and its lane still exist.
func (s *Service) store(ctx context.Context, r ImportRow, gen int, parsed Parsed, at time.Time, etag, lastModified string) error {
	c := s.Store.Registry().Collection(r.Collection)
	if c == nil || c.TimelineOf() == nil {
		return store.ErrNotFound
	}
	t := c.TimelineOf()
	kind := c.Field(t.Start).Kind
	blocks := s.blocksOf(parsed, kind)
	lanes := c.Field(t.Lanes).Target
	return db.Transaction(ctx, func(ctx context.Context) error {
		// The lane first, as NoOverlap and a lane's deletion lock it,
		// then the calendar.
		var found []struct {
			ID string `db:"id"`
		}
		if err := db.Table(lanes).Select("id").WhereEq("id", r.Lane).LockForUpdate().GetInto(ctx, &found); err != nil {
			return err
		}
		if len(found) == 0 {
			return errStale
		}
		if _, err := current(ctx, r.ID, gen); err != nil {
			return err
		}
		if err := store.ReplaceBlocks(ctx, r.ID, r.Name, r.Collection, lanes, r.Lane, blocks); err != nil {
			return err
		}
		_, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{
			"fetched_at": at, "copied_at": at, "error": nil, "error_detail": nil,
			"etag": nullable(etag), "last_modified": nullable(lastModified),
			"events": len(blocks), "recurring": parsed.Recurring, "skipped": parsed.Skipped,
			"unknown_zone": parsed.UnknownZone, "failing_since": nil, "failing_notified_at": nil,
		})
		return err
	})
}

// blocksOf writes the busy times as ranges of a field of kind: with dates,
// an all-day event keeps its dates and a timed one takes every day it
// touches in the site's zone; with date-times, an all-day event runs from
// midnight to midnight in the site's zone.
func (s *Service) blocksOf(parsed Parsed, kind schema.Kind) []store.Block {
	loc := s.loc()
	out := make([]store.Block, 0, len(parsed.Busy))
	for _, b := range parsed.Busy {
		var start, end string
		switch {
		case kind == schema.KindDate && b.AllDay:
			start, end = b.Start.Format(time.DateOnly), b.End.Format(time.DateOnly)
		case kind == schema.KindDate:
			first := b.Start.In(loc)
			last := b.End.In(loc)
			after := time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, time.UTC)
			if !last.Equal(time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, loc)) {
				after = after.AddDate(0, 0, 1)
			}
			start, end = first.Format(time.DateOnly), after.Format(time.DateOnly)
		case b.AllDay:
			at := func(d time.Time) time.Time { return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc) }
			start, end = at(b.Start).UTC().Format(time.RFC3339), at(b.End).UTC().Format(time.RFC3339)
		default:
			start, end = b.Start.UTC().Format(time.RFC3339), b.End.UTC().Format(time.RFC3339)
		}
		if end > start {
			out = append(out, store.Block{Start: start, End: end})
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// --- Lanes and roles that go -----------------------------------------------------

// LaneDeleted removes, inside the transaction that deletes a record, the
// feeds and imported calendars of the lane that record was, with their
// blocked ranges, each with a version by whoever deleted it, so no old
// address keeps working, no calendar is fetched for a lane that is gone,
// and restoring the lane from its history brings back the lane alone. It
// is a store hook (BeforeCommit) on every collection, not only those some
// timeline with calendar sync names as lanes today: one whose options were
// taken out keeps its rows, which would come back with the options. A
// lane's ID is a UUID, so the rows are found by it alone.
func (s *Service) LaneDeleted(ctx context.Context, e store.Event) error {
	if e.ID == "" {
		return nil
	}
	if slices.Contains(LaneCollections(s.Store.Registry()), e.Collection.Name) {
		// Without the tables there is nothing to remove; with them in
		// part, or a database that cannot say, a lane's deletion is
		// refused rather than leaving a feed or calendar behind to come
		// back with the lane.
		if ok, err := ensure(ctx, true); err != nil || !ok {
			return err
		}
	} else if !Ready(ctx) {
		// A record no timeline names as a lane: its deletion is not held
		// up by calendar sync's migrations, unless rows of calendar sync
		// still name it (a timeline taken out while the migrations are
		// incomplete). Those cannot be removed safely yet, and left
		// behind they would come back with the lane: refused until
		// pannier:migrate has run.
		named, err := namedWhilePending(ctx, store.CanonicalID(e.ID))
		if err != nil {
			return err
		}
		if named {
			return errPending()
		}
		return nil
	}
	lane := store.CanonicalID(e.ID)
	title := lane
	if v := text(e.Record[e.Collection.TitleField]); v != "" {
		title = v
	}
	var fs []FeedRow
	if err := db.Table(FeedsTable).WhereEq("lane", lane).LockForUpdate().GetInto(ctx, &fs); err != nil {
		return err
	}
	for _, f := range fs {
		if _, err := db.Table(FeedsTable).WhereEq("id", f.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := version.Append(ctx, e.Principal, access.CalendarFeeds, f.ID, version.Deleted, nil, feedSnapshot(f, title)); err != nil {
			return err
		}
	}
	var rs []ImportRow
	if err := db.Table(ImportsTable).WhereEq("lane", lane).LockForUpdate().GetInto(ctx, &rs); err != nil {
		return err
	}
	for _, r := range rs {
		if err := removeImport(ctx, e.Principal, r, title); err != nil {
			return err
		}
	}
	return nil
}

// LaneCollections are the collections whose records are some timeline's
// lanes, with calendar sync or without (its options may have been taken
// out with rows left behind): their deletion waits for calendar sync's
// migrations.
func LaneCollections(reg *schema.Registry) []string {
	var out []string
	for _, c := range reg.Collections() {
		if t := c.TimelineOf(); t != nil {
			if target := c.Field(t.Lanes).Target; !slices.Contains(out, target) {
				out = append(out, target)
			}
		}
	}
	return out
}

func init() {
	// A role deleted takes the feeds that read as it with it, so a role
	// made again under its name, perhaps with more permissions, is never
	// what an old address reads as.
	accounts.OnRoleDeleted(func(ctx context.Context, actor access.Principal, name string) error {
		// As LaneDeleted: refused while the tables are incomplete.
		if ok, err := ensure(ctx, true); err != nil || !ok {
			return err
		}
		var fs []FeedRow
		if err := db.Table(FeedsTable).WhereEq("reads_as", name).LockForUpdate().GetInto(ctx, &fs); err != nil {
			return err
		}
		for _, f := range fs {
			if _, err := db.Table(FeedsTable).WhereEq("id", f.ID).Delete(ctx); err != nil {
				return err
			}
			// The name the feed's versions knew it by.
			title := f.Lane
			if vs, err := version.List(ctx, access.CalendarFeeds, f.ID); err == nil && len(vs) > 0 {
				if n, _ := vs[0].Snapshot["name"].(string); n != "" {
					title = n
				}
			}
			if _, err := version.Append(ctx, actor, access.CalendarFeeds, f.ID, version.Deleted, nil, feedSnapshot(f, title)); err != nil {
				return err
			}
		}
		return nil
	})
}

// --- Seeds -----------------------------------------------------------------------

// SeedImport adds an imported calendar for a seed, as actor, with a
// last good copy of busy taken now, so a demo shows blocked dates without
// fetching. A relative address (one starting with /) is the site's own,
// and stays as given; the scheduler's fetches refuse it on a private
// address, keeping the copy. Without an address the calendar is never
// fetched, and keeps busy, if any, until someone gives it one. When the lane has a calendar of that name
// already it adds nothing and returns that one's ID with created false:
// it is not the seed's, so removing the seed must not remove it.
func (s *Service) SeedImport(ctx context.Context, actor access.Principal, name string, in ImportInput, busy []Busy) (string, bool, error) {
	c, err := s.collection(name, "imports")
	if err != nil {
		return "", false, err
	}
	in.Lane = store.CanonicalID(strings.TrimSpace(in.Lane))
	var found []ImportRow
	if err := db.Table(ImportsTable).WhereEq("collection", c.Name).WhereEq("lane", in.Lane).WhereEq("name", in.Name).Limit(1).GetInto(ctx, &found); err != nil {
		return "", false, err
	}
	if len(found) > 0 {
		return found[0].ID, false, nil
	}
	r, err := s.insertImport(ctx, actor, c, in, true)
	if err != nil {
		return "", false, err
	}
	if !r.HasAddress() && len(busy) == 0 {
		// No address and no copy: nothing to store until it has one.
		return r.ID, true, nil
	}
	claimed, err := claim(context.WithValue(ctx, seedingKey{}, true), r.ID, nil)
	if err != nil {
		return "", false, err
	}
	return r.ID, true, s.store(ctx, claimed, claimed.Generation, Parsed{Busy: busy}, clock.Now(ctx).UTC(), "", "")
}

// DeleteSeeded removes an imported calendar a seed made, as actor, with its
// blocked ranges and a version, and reports whether there was one to
// remove. It does not ask whether the collection still offers imports: a
// timeline whose imports were taken out keeps the rows, which would block
// dates again when they come back.
func (s *Service) DeleteSeeded(ctx context.Context, actor access.Principal, id string) (bool, error) {
	removed := false
	err := db.Transaction(ctx, func(ctx context.Context) error {
		r, err := findImport(ctx, id, true)
		if errors.Is(err, errNoRow) {
			return nil
		}
		if err != nil {
			return err
		}
		removed = true
		return removeImport(ctx, actor, r, r.Lane)
	})
	return removed, err
}

// SeededExists reports whether the imported calendar a seed made is still
// there, for a dry run of pannier:seed --forget.
func (s *Service) SeededExists(ctx context.Context, id string) (bool, error) {
	_, err := findImport(ctx, id, false)
	if errors.Is(err, errNoRow) {
		return false, nil
	}
	return err == nil, err
}
