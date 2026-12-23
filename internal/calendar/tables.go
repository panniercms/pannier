package calendar

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// The tables: a feed per lane (or for the whole collection) with its
// token's hash, and the calendars each lane imports with their state. The
// blocked ranges are the store's (store.BlocksTable).

var (
	// FeedsTable holds the feeds.
	FeedsTable = brand.Table("calendar_feeds")
	// ImportsTable holds the imported calendars.
	ImportsTable = brand.Table("calendar_imports")
)

// Migration creates both tables.
var Migration = db.Migration{
	Name: "2026_12_17_000010_create_pannier_calendar_tables",
	Run: func(ctx context.Context) error {
		if err := schema.Create(ctx, FeedsTable, func(table *schema.Blueprint) {
			table.String("id").Length(36).Primary()
			table.String("collection").Length(64)
			// The lane's record, or "" for the whole collection.
			table.String("lane").Length(36).Default("")
			table.String("reads_as").Length(64)
			// SHA-256 of the token, hex; the token is shown once.
			table.String("token_hash").Length(64).Unique()
			// The token's last four characters, to tell addresses apart.
			table.String("hint").Length(8)
			table.Timestamp("created_at")
			table.Timestamp("rotated_at").Nullable()
			table.Timestamp("last_read_at").Nullable()
			table.Unique("collection", "lane")
		}); err != nil {
			return err
		}
		return schema.Create(ctx, ImportsTable, func(table *schema.Blueprint) {
			table.String("id").Length(36).Primary()
			table.String("collection").Length(64)
			table.String("lane").Length(36)
			table.String("name").Length(80)
			// The address, encrypted with APP_KEY: booking sites put a
			// token in it. url_masked is what the admin shows.
			table.Text("url")
			table.String("url_masked").Length(255)
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
			// The last attempt, and the last good copy.
			table.Timestamp("fetched_at").Nullable()
			table.Timestamp("copied_at").Nullable()
			table.String("error").Length(32).Nullable()
			table.String("error_detail").Length(255).Nullable()
			table.String("etag").Length(255).Nullable()
			table.String("last_modified").Length(64).Nullable()
			// What the last good copy held.
			table.Integer("events").Default(0)
			table.Integer("recurring").Default(0)
			table.Integer("skipped").Default(0)
			table.Index("collection", "lane")
		})
	},
}

// StateMigration adds what a fetch keeps besides its copy (the review of
// 2026-12-18): generation, which each fetch claims so that only the newest
// stores its result; failing_since and failing_notified_at, so a calendar
// failing for FailingFor is reported once; and unknown_zone, the events
// read in the site's zone for want of theirs. It also shortens the
// addresses the admin and the versions show to their scheme and host.
var StateMigration = db.Migration{
	Name: "2026_12_18_000010_add_fetch_state_to_pannier_calendar_imports",
	Run: func(ctx context.Context) error {
		if err := schema.Alter(ctx, ImportsTable, func(table *schema.Blueprint) {
			table.Integer("generation").Default(0)
			table.Timestamp("failing_since").Nullable()
			table.Timestamp("failing_notified_at").Nullable()
			table.Integer("unknown_zone").Default(0)
		}); err != nil {
			return err
		}
		var rows []struct {
			ID     string `db:"id"`
			Masked string `db:"url_masked"`
		}
		if err := db.Table(ImportsTable).Select("id", "url_masked").GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			if masked := MaskURL(r.Masked); masked != r.Masked {
				if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{"url_masked": masked}); err != nil {
					return err
				}
			}
		}
		var versions []struct {
			ID       string                  `db:"id"`
			Snapshot db.JSON[map[string]any] `db:"snapshot"`
		}
		if err := db.Table(version.Table).Select("id", "snapshot").WhereEq("subject", access.CalendarImports).GetInto(ctx, &versions); err != nil {
			return err
		}
		for _, v := range versions {
			raw, _ := v.Snapshot.V["url"].(string)
			if raw == "" || MaskURL(raw) == raw {
				continue
			}
			snap := v.Snapshot.V
			snap["url"] = MaskURL(raw)
			if _, err := db.Table(version.Table).WhereEq("id", v.ID).Update(ctx, db.Values{"snapshot": db.NewJSON(snap)}); err != nil {
				return err
			}
		}
		return nil
	},
}

// UpgradeMigration puts right what rows made before the second review
// (2026-12-18) may hold: a lane's ID in another case than lower, which
// PostgreSQL reads as the same lane but the calendar tables, holding text,
// do not (store.CanonicalID); and a failed fetch's detail that is a whole
// address (a redirect's target, with its path and query, where booking
// sites put tokens), shortened to its scheme and host as new ones are.
var UpgradeMigration = db.Migration{
	Name: store.CanonicalLanesMigration,
	Run: func(ctx context.Context) error {
		return db.Transaction(ctx, upgrade)
	},
}

func upgrade(ctx context.Context) error {
	// Feeds first: a lane has one feed, so a feed whose lowered lane
	// has one already is revoked rather than made a second.
	var fs []struct {
		ID         string `db:"id"`
		Collection string `db:"collection"`
		Lane       string `db:"lane"`
		ReadsAs    string `db:"reads_as"`
		Hint       string `db:"hint"`
	}
	if err := db.Table(FeedsTable).Select("id", "collection", "lane", "reads_as", "hint").OrderBy("created_at").OrderBy("id").GetInto(ctx, &fs); err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, f := range fs {
		if f.Lane == strings.ToLower(f.Lane) {
			taken[f.Collection+"\x00"+f.Lane] = true
		}
	}
	for _, f := range fs {
		lower := strings.ToLower(f.Lane)
		if f.Lane == lower {
			continue
		}
		if taken[f.Collection+"\x00"+lower] {
			if _, err := db.Table(FeedsTable).WhereEq("id", f.ID).Delete(ctx); err != nil {
				return err
			}
			snap := map[string]any{"collection": f.Collection, "lane": lower, "name": lower, "reads_as": f.ReadsAs, "hint": f.Hint}
			if _, err := version.Append(ctx, access.SystemPrincipal("Calendar sync"), access.CalendarFeeds, f.ID, version.Deleted, nil, snap); err != nil {
				return err
			}
			continue
		}
		taken[f.Collection+"\x00"+lower] = true
		if _, err := db.Table(FeedsTable).WhereEq("id", f.ID).Update(ctx, db.Values{"lane": lower}); err != nil {
			return err
		}
	}
	for _, table := range []string{ImportsTable, store.BlocksTable} {
		if ok, err := schema.HasTable(ctx, table); err != nil {
			return err
		} else if !ok {
			continue
		}
		if _, err := db.Table(table).WhereRaw("lane <> LOWER(lane)").Update(ctx, db.Values{"lane": db.Raw("LOWER(lane)")}); err != nil {
			return err
		}
	}
	var rows []struct {
		ID     string  `db:"id"`
		Code   *string `db:"error"`
		Detail *string `db:"error_detail"`
	}
	if err := db.Table(ImportsTable).Select("id", "error", "error_detail").WhereNotNull("error_detail").GetInto(ctx, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		if clean := cleanDetail(deref(r.Code), *r.Detail); clean != *r.Detail {
			if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{"error_detail": nullable(clean)}); err != nil {
				return err
			}
		}
	}
	return nil
}

// cleanDetail is a stored failure's detail as fetches now write it, chosen
// by the failure's code: a redirect's target as its scheme and host, kept
// only when both can be read (the first fetcher kept the raw Location,
// which may be relative, "private-token.ics", and all secret); a status as
// its number; a refused address as an IP address (and port). Any other
// detail is dropped: no other code ever had one.
func cleanDetail(code, detail string) string {
	detail = strings.TrimSpace(detail)
	switch code {
	case ErrRedirect:
		if u, err := url.Parse(detail); err == nil && u.Host != "" && u.Scheme != "" {
			return u.Scheme + "://" + u.Host
		}
	case ErrStatus:
		if n, err := strconv.Atoi(detail); err == nil && n >= 100 && n <= 999 && strconv.Itoa(n) == detail {
			return detail
		}
	case ErrAddress:
		if a, err := netip.ParseAddr(detail); err == nil {
			return a.String()
		}
		if ap, err := netip.ParseAddrPort(detail); err == nil {
			return ap.String()
		}
	}
	return ""
}

// Tables is how far calendar sync's tables are made.
type Tables int

const (
	// TablesAbsent: neither table exists; there is nothing of calendar
	// sync to clean up or move.
	TablesAbsent Tables = iota
	// TablesPending: the tables exist in part, without StateMigration's
	// columns, or before Laravel Go's migrations table records
	// UpgradeMigration: rows may exist that the code cannot handle as it
	// should.
	TablesPending
	// TablesReady: every table and column.
	TablesReady
)

// TablesState reports how far calendar sync's tables are made; an error is
// a database that could not say, which callers treat as neither absent
// nor ready.
func TablesState(ctx context.Context) (Tables, error) {
	feedsOK, err := schema.HasTable(ctx, FeedsTable)
	if err != nil {
		return TablesPending, err
	}
	importsOK, err := schema.HasTable(ctx, ImportsTable)
	if err != nil {
		return TablesPending, err
	}
	switch {
	case !feedsOK && !importsOK:
		return TablesAbsent, nil
	case !feedsOK || !importsOK:
		return TablesPending, nil
	}
	ok, err := schema.HasColumns(ctx, ImportsTable, "generation", "failing_since", "failing_notified_at", "unknown_zone")
	if err != nil {
		return TablesPending, err
	}
	if !ok {
		return TablesPending, nil
	}
	// The columns are not enough: UpgradeMigration's data (lane IDs lower
	// case, old details cut) is put right only when Laravel Go records it.
	ran, err := store.MigrationRan(ctx, UpgradeMigration.Name)
	if err != nil {
		return TablesPending, err
	}
	if !ran {
		return TablesPending, nil
	}
	return TablesReady, nil
}

// Ready reports whether the tables exist, with StateMigration's columns,
// and UpgradeMigration has run.
func Ready(ctx context.Context) bool {
	st, err := TablesState(ctx)
	return err == nil && st == TablesReady
}

// namedWhilePending reports whether a feed or an imported calendar names
// lane, compared without regard to case (the migration that lower-cases
// stored lane IDs may not have run), in whichever of the tables exist.
func namedWhilePending(ctx context.Context, lane string) (bool, error) {
	for _, table := range []string{FeedsTable, ImportsTable} {
		ok, err := schema.HasTable(ctx, table)
		if err != nil {
			return false, fmt.Errorf("calendar: its tables could not be checked: %w", err)
		}
		if !ok {
			continue
		}
		n, err := db.Table(table).WhereRaw("lower(lane) = ?", lane).Count(ctx)
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

// errPending refuses what cannot be done safely while calendar sync's
// migrations are incomplete.
func errPending() error {
	return store.NewConflictError(i18n.M("server.calendars.notMigrated"))
}

// ensure returns nil when the tables are ready, nothing (absent) when
// they do not exist at all and absentOK, and otherwise an error: the
// database's, or a refusal while the migrations are incomplete.
func ensure(ctx context.Context, absentOK bool) (bool, error) {
	st, err := TablesState(ctx)
	switch {
	case err != nil:
		return false, fmt.Errorf("calendar: its tables could not be checked: %w", err)
	case st == TablesReady:
		return true, nil
	case st == TablesAbsent && absentOK:
		return false, nil
	}
	return false, errPending()
}

// FeedRow is a stored feed.
type FeedRow struct {
	ID         string     `db:"id" json:"id"`
	Collection string     `db:"collection" json:"collection"`
	Lane       string     `db:"lane" json:"lane"`
	ReadsAs    string     `db:"reads_as" json:"readsAs"`
	TokenHash  string     `db:"token_hash" json:"-"`
	Hint       string     `db:"hint" json:"hint"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	RotatedAt  *time.Time `db:"rotated_at" json:"rotatedAt"`
	LastReadAt *time.Time `db:"last_read_at" json:"lastReadAt"`
}

// ImportRow is a stored imported calendar, its address sealed.
type ImportRow struct {
	ID           string     `db:"id" json:"id"`
	Collection   string     `db:"collection" json:"collection"`
	Lane         string     `db:"lane" json:"lane"`
	Name         string     `db:"name" json:"name"`
	URL          string     `db:"url" json:"-"`
	URLMasked    string     `db:"url_masked" json:"urlMasked"`
	CreatedAt    time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt    time.Time  `db:"updated_at" json:"updatedAt"`
	FetchedAt    *time.Time `db:"fetched_at" json:"fetchedAt"`
	CopiedAt     *time.Time `db:"copied_at" json:"copiedAt"`
	Error        *string    `db:"error" json:"error"`
	ErrorDetail  *string    `db:"error_detail" json:"errorDetail"`
	ETag         *string    `db:"etag" json:"-"`
	LastModified *string    `db:"last_modified" json:"-"`
	Events       int        `db:"events" json:"events"`
	Recurring    int        `db:"recurring" json:"recurring"`
	Skipped      int        `db:"skipped" json:"skipped"`
	UnknownZone  int        `db:"unknown_zone" json:"unknownZone"`
	// Generation is the last fetch claimed (claim): a fetch stores its
	// result only while it is still the newest.
	Generation int `db:"generation" json:"-"`
	// FailingSince is when the fetches started failing after the last
	// good one, and FailingNotifiedAt when that was reported.
	FailingSince      *time.Time `db:"failing_since" json:"failingSince"`
	FailingNotifiedAt *time.Time `db:"failing_notified_at" json:"-"`
}

// HasAddress reports whether the calendar has an address to fetch: a
// seed's may be made without one (ADR 0055), for someone to give on
// Calendar sync.
func (r ImportRow) HasAddress() bool { return r.URL != "" }

// errNoRow is a row that does not exist.
var errNoRow = errors.New("calendar: not found")

func feeds(ctx context.Context, collection string) ([]FeedRow, error) {
	var out []FeedRow
	err := db.Table(FeedsTable).WhereEq("collection", collection).OrderBy("lane").GetInto(ctx, &out)
	return out, err
}

func findFeed(ctx context.Context, id string, lock bool) (FeedRow, error) {
	var out []FeedRow
	q := db.Table(FeedsTable).WhereEq("id", id).Limit(1)
	if lock {
		q = q.LockForUpdate()
	}
	if err := q.GetInto(ctx, &out); err != nil {
		return FeedRow{}, err
	}
	if len(out) == 0 {
		return FeedRow{}, errNoRow
	}
	return out[0], nil
}

func feedByHash(ctx context.Context, hash string) (FeedRow, error) {
	var out []FeedRow
	if err := db.Table(FeedsTable).WhereEq("token_hash", hash).Limit(1).GetInto(ctx, &out); err != nil {
		return FeedRow{}, err
	}
	if len(out) == 0 {
		return FeedRow{}, errNoRow
	}
	return out[0], nil
}

func imports(ctx context.Context, collection string) ([]ImportRow, error) {
	var out []ImportRow
	q := db.Table(ImportsTable).OrderBy("lane").OrderBy("name").OrderBy("id")
	if collection != "" {
		q = q.WhereEq("collection", collection)
	}
	err := q.GetInto(ctx, &out)
	return out, err
}

func findImport(ctx context.Context, id string, lock bool) (ImportRow, error) {
	var out []ImportRow
	q := db.Table(ImportsTable).WhereEq("id", id).Limit(1)
	if lock {
		q = q.LockForUpdate()
	}
	if err := q.GetInto(ctx, &out); err != nil {
		return ImportRow{}, err
	}
	if len(out) == 0 {
		return ImportRow{}, errNoRow
	}
	return out[0], nil
}

// Address returns the imported calendar's address in the clear.
func (r ImportRow) Address(ctx context.Context) (string, error) {
	return crypt.DecryptString(ctx, r.URL)
}

// --- Tokens ----------------------------------------------------------------------

// TokenPrefix starts every feed's token, so a secret scanner can tell one;
// the digit is the format's version.
const TokenPrefix = brand.Slug + "_cal_1_"

// newToken returns a token and its hash.
func newToken() (token, hash string, err error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", "", err
	}
	token = TokenPrefix + base64.RawURLEncoding.EncodeToString(secret)
	return token, digest(token), nil
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func hintOf(token string) string { return token[len(token)-4:] }

// Redact writes a feed's token as logs may keep it: its prefix and its
// last four characters, as the admin shows them.
func Redact(token string) string {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) < len(TokenPrefix)+8 {
		return TokenPrefix + "…"
	}
	return TokenPrefix + "…" + hintOf(token)
}
