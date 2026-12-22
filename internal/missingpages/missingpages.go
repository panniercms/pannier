// Package missingpages is the log of missing pages (ADR 0033, note of
// 2026-12-20, section 2): which paths of the rendered site answered 404,
// how often, and where from, so that after a move the owner sees which old
// addresses people and search engines still ask for. It is a table Pannier
// owns, not a collection: a count needs no versions, history or API.
//
// A 404 costs no database write: the Counter adds hits up in memory, and
// a tick writes them once a minute in one transaction. Its memory is
// bounded however many new paths a flood asks for. pannier/redirects holds
// the public limits; the root package counts requests and serves the admin.
package missingpages

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	internalredirects "github.com/panniercms/pannier/internal/redirects"
)

// Table is the log's table.
const Table = "pannier_missing_pages"

// The limits (pannier/redirects gives them to sites under their own names).
const (
	// MaxPath is the longest path kept, in bytes, as stored (percent-encoded).
	MaxPath = 512
	// MaxRows is how many rows the log holds; past it, new paths are
	// dropped and pannier:doctor says the log is full.
	MaxRows = 5000
	// Retention is how long a row is kept after it was last seen.
	Retention = 90 * 24 * time.Hour
	// PruneAbove is the size past which the prune also deletes the rows
	// seen once and not in the last SeenOnceFor.
	PruneAbove  = 4000
	SeenOnceFor = 7 * 24 * time.Hour
	// NewPerMinute is how many new paths the site logs a minute, and
	// NewPerAddress how many one client address may add a minute.
	NewPerMinute  = 60
	NewPerAddress = 10
	// RecentFor is the window the redirects table's "Missing pages" button
	// counts.
	RecentFor = 7 * 24 * time.Hour
)

// Bounds of the counter's memory, past which hits of new paths are dropped.
const (
	// maxPending is how many paths one flush carries at most: every row the
	// log may hold, and a minute's new ones.
	maxPending = MaxRows + NewPerMinute
	// maxKnown is how many paths of the table a server remembers.
	maxKnown = MaxRows + 4*NewPerMinute
	// maxClients is how many client addresses a minute's limit remembers;
	// past it, a new path from another address is dropped for that minute.
	maxClients = 4096
	// maxHost is the longest referrer host kept.
	maxHost = 255
)

// Migration creates the table. Pannier runs it for a site whose
// collections include redirects.Collection().
var Migration = db.Migration{
	Name: "2026_12_22_000100_create_pannier_missing_pages_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, Table, func(t *lschema.Blueprint) {
			t.String("id").Length(64).Primary()
			// The decoded path as redirects store From: no trailing slash,
			// percent-encoding canonical (so plain ASCII), no query string.
			t.String("path").Length(MaxPath)
			// The request's locale, as redirects work it out; "" on a site
			// without locales.
			t.String("locale").Length(internalredirects.MaxLocale).Default("")
			t.BigInteger("hits").Default(0)
			t.Timestamp("first_seen_at")
			t.Timestamp("last_seen_at").Index()
			// The last referrer that was another site, as its host; the last
			// one on the site's own hosts, as its path without its query.
			t.String("referrer_host").Length(maxHost).Nullable()
			t.String("referrer_path").Length(MaxPath).Nullable()
			// Ignore: kept, so the path is not logged again, and hidden.
			t.Timestamp("ignored_at").Nullable()
			t.Unique("path", "locale")
			t.Index("hits")
		})
	},
}

// --- What is logged ------------------------------------------------------------

// Path returns the path a request for decoded (r.URL.Path) is logged under:
// as redirects store From, without the trailing slash, percent-encoded. It
// reports false for a path that is not logged: longer than MaxPath, one of
// the probes no Pannier site serves, or one that looks private.
func Path(decoded string) (string, bool) {
	if decoded == "" || decoded[0] != '/' {
		return "", false
	}
	p := internalredirects.CanonicalPath(decoded)
	if len(p) > MaxPath || Probe(decoded) || Private(decoded) {
		return "", false
	}
	return p, true
}

// probePrefixes are paths bots ask every site for, which no Pannier site
// serves (question 3 of the note): they would fill the log on any public
// site.
var probePrefixes = []string{"/wp-admin", "/wp-includes", "/.git", "/cgi-bin"}

// Probe reports whether a decoded path is one of the probes the log leaves
// out: a .php file other than /index.php, /wp-admin/…, /wp-includes/…,
// /.env, /.git/… and /cgi-bin/…. Old upload addresses such as
// /wp-content/uploads/2024/05/pool.jpg are kept: they are what a move most
// needs to find.
func Probe(decoded string) bool {
	p := strings.ToLower(strings.TrimRight(decoded, "/"))
	if p == "/.env" || strings.HasPrefix(p, "/.env.") {
		return true
	}
	for _, prefix := range probePrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	if p == "/index.php" {
		return false
	}
	for segment := range strings.SplitSeq(p, "/") {
		if strings.HasSuffix(segment, ".php") {
			return true
		}
	}
	return false
}

// tokenRun is how long a run of letters and digits, holding both, makes a
// path look like it carries a secret.
const tokenRun = 20

// uuidIn finds a UUID anywhere in a path, whose hyphens keep it from being
// a run.
var uuidIn = regexp.MustCompile(`(?i)[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

// Private reports whether a decoded path looks like it holds something
// personal, which the log never keeps: an email address or a handle (any
// "@"), a token, a run of at least 20 letters and digits that holds both,
// as in /reset/3f9a0c…, /unsubscribe/<base64> or a hash, or a UUID, as a
// person's own link to a booking or an order has. Such paths are one
// person's, so a redirect would not help with them either. Slugs (words
// joined by "-") and dates are not runs.
func Private(decoded string) bool {
	if strings.ContainsRune(decoded, '@') || uuidIn.MatchString(decoded) {
		return true
	}
	run, letters, digits := 0, false, false
	check := func() bool { return run >= tokenRun && letters && digits }
	for _, r := range decoded {
		switch {
		case r >= '0' && r <= '9':
			run, digits = run+1, true
		case r < utf8.RuneSelf && unicode.IsLetter(r):
			run, letters = run+1, true
		default:
			if check() {
				return true
			}
			run, letters, digits = 0, false, false
		}
	}
	return check()
}

// Shown returns a stored path as the admin shows it, and as Create
// redirect fills a redirect's From with it: decoded, unless that would show
// something other than what the path is (invalid UTF-8, control or
// bidirectional characters, spaces) or change what a From means ("?", "#"
// and "%"), in which case it stays percent-encoded. Either way it is text,
// never markup, and a From saved from it is stored as the path is.
func Shown(stored string) string {
	decoded, err := url.PathUnescape(stored)
	if err != nil || !utf8.ValidString(decoded) || strings.ContainsAny(decoded, "?#%") {
		return stored
	}
	for _, r := range decoded {
		if !unicode.IsGraphic(r) || unicode.IsSpace(r) || unicode.Is(unicode.Bidi_Control, r) {
			return stored
		}
	}
	return decoded
}

// Host returns a referrer's host as stored: lower case, without its port,
// or "" when it is too long.
func Host(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if len(host) > maxHost {
		return ""
	}
	return host
}

// --- Counting ---------------------------------------------------------------------

// Key is a row of the log: a path, as Path gives it, in a locale.
type Key struct {
	Path   string
	Locale string
}

// Hit is one 404.
type Hit struct {
	At time.Time
	// ReferrerHost is another site's host; ReferrerPath a path on the
	// site's own hosts, as Path gives it. At most one is set.
	ReferrerHost string
	ReferrerPath string
	// Client is the client's address, for the limits on new paths only. It
	// is never written to the table.
	Client string
}

type entry struct {
	hits             int64
	first, last      time.Time
	refHost, refPath string
	// known says the path was in the table when the hit came; a new one
	// keeps the first client that asked for it, for the shared limits.
	known  bool
	client string
}

// Counter adds hits up in memory until Flush writes them. Its memory is
// bounded: the paths of the table it remembers (Load), at most a flush's
// worth of pending paths, and a minute's client addresses.
type Counter struct {
	mu      sync.Mutex
	pending map[Key]*entry
	known   map[Key]struct{}
	loaded  bool
	// The minute's limits on new paths, on this server: when the window
	// began, how many new paths it took, and how many each address added.
	window  time.Time
	fresh   int
	clients map[string]int
}

// NewCounter returns an empty counter.
func NewCounter() *Counter {
	return &Counter{pending: map[Key]*entry{}, known: map[Key]struct{}{}, clients: map[string]int{}}
}

// Add counts a hit on k. It reports false when the hit was dropped: a new
// path past this server's limits for the minute (NewPerMinute,
// NewPerAddress per client address), or past the counter's bound. A path
// already in the log, or already pending, always counts.
func (c *Counter) Add(k Key, h Hit) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.pending[k]; e != nil {
		e.add(h)
		return true
	}
	if len(c.pending) >= maxPending {
		return false
	}
	_, known := c.known[k]
	if !known {
		if h.At.Sub(c.window) >= time.Minute || h.At.Before(c.window) {
			c.window, c.fresh = h.At, 0
			clear(c.clients)
		}
		n, seen := c.clients[h.Client]
		if c.fresh >= NewPerMinute || n >= NewPerAddress || (!seen && len(c.clients) >= maxClients) {
			return false
		}
		c.fresh++
		c.clients[h.Client] = n + 1
	}
	e := &entry{first: h.At, known: known}
	if !known {
		e.client = h.Client
	}
	e.add(h)
	c.pending[k] = e
	return true
}

func (e *entry) add(h Hit) {
	e.hits++
	if h.At.After(e.last) {
		e.last = h.At
	}
	if h.At.Before(e.first) {
		e.first = h.At
	}
	if h.ReferrerHost != "" {
		e.refHost = h.ReferrerHost
	}
	if h.ReferrerPath != "" {
		e.refPath = h.ReferrerPath
	}
}

// Pending reports how many paths wait for the next flush.
func (c *Counter) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// Load reads which paths the table holds, so their hits count past the
// limits on new paths. Flush calls it after writing.
func (c *Counter) Load(ctx context.Context) error {
	var rows []struct {
		Path   string `db:"path"`
		Locale string `db:"locale"`
	}
	if err := db.Table(Table).Select("path", "locale").OrderByDesc("last_seen_at").Limit(maxKnown).GetInto(ctx, &rows); err != nil {
		return err
	}
	known := make(map[Key]struct{}, len(rows))
	for _, r := range rows {
		known[Key{Path: r.Path, Locale: r.Locale}] = struct{}{}
	}
	c.mu.Lock()
	c.known, c.loaded = known, true
	c.mu.Unlock()
	return nil
}

// Admit is asked, before the flush's transaction, whether a new path from
// client may be added: the limits every server shares (the rate-limit
// store). It runs outside the transaction, since that store may be the
// database's.
type Admit func(ctx context.Context, client string) bool

// Flushed is what a flush did.
type Flushed struct {
	Updated, Added, Dropped int
}

// Flush writes the pending hits in one transaction: hits = hits + n and the
// later last_seen_at for the paths the table holds, and a row for each new
// one that admit lets in, while the table has room (MaxRows). Two servers
// flushing the same path add both counts. It then reloads which paths the
// table holds. The pending hits are taken first, so hits that come during
// the flush wait for the next one; a flush that fails loses its minute.
func (c *Counter) Flush(ctx context.Context, admit Admit) (Flushed, error) {
	c.mu.Lock()
	batch, loaded := c.pending, c.loaded
	c.pending = map[Key]*entry{}
	c.mu.Unlock()
	var out Flushed
	if len(batch) == 0 {
		if !loaded {
			// The first tick, as the server starts: learn the table's paths.
			return out, c.Load(ctx)
		}
		return out, nil
	}
	type item struct {
		k Key
		e *entry
	}
	// A path the counter took for new may be in the table already: logged
	// by another server, or before this one learnt the table's paths. It
	// counts as known, past the limits and the cap.
	if err := markExisting(ctx, batch); err != nil {
		return out, err
	}
	var known, fresh []item
	for _, k := range sortedKeys(batch) {
		e := batch[k]
		switch {
		case e.known:
			known = append(known, item{k, e})
		case admit == nil || admit(ctx, e.client):
			fresh = append(fresh, item{k, e})
		default:
			out.Dropped++
		}
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		for _, it := range known {
			values := db.Values{
				"hits":         db.Raw("hits + ?", it.e.hits),
				"last_seen_at": db.Raw("case when last_seen_at < ? then ? else last_seen_at end", it.e.last.UTC(), it.e.last.UTC()),
			}
			if it.e.refHost != "" {
				values["referrer_host"] = it.e.refHost
			}
			if it.e.refPath != "" {
				values["referrer_path"] = it.e.refPath
			}
			n, err := db.Table(Table).WhereEq("path", it.k.Path).WhereEq("locale", it.k.Locale).Update(ctx, values)
			if err != nil {
				return err
			}
			if n == 0 {
				// Removed since: logged again, as a path asked for still.
				fresh = append(fresh, it)
				continue
			}
			out.Updated++
		}
		if len(fresh) == 0 {
			return nil
		}
		rows, err := db.Table(Table).Count(ctx)
		if err != nil {
			return err
		}
		// The most asked for first, while there is room.
		slices.SortStableFunc(fresh, func(a, b item) int { return int(b.e.hits - a.e.hits) })
		if room := max(MaxRows-rows, 0); len(fresh) > room {
			out.Dropped += len(fresh) - room
			fresh = fresh[:room]
		}
		for _, it := range fresh {
			_, err := db.Table(Table).UpsertSet(ctx, []db.Values{{
				"id": uuid.Must(uuid.NewV7()).String(), "path": it.k.Path, "locale": it.k.Locale, "hits": it.e.hits,
				"first_seen_at": it.e.first.UTC(), "last_seen_at": it.e.last.UTC(),
				"referrer_host": nullable(it.e.refHost), "referrer_path": nullable(it.e.refPath),
			}}, []string{"path", "locale"}, db.Values{
				// Another server logged it first: its count, and ours.
				"hits":          db.Raw(Table+".hits + ?", db.Excluded("hits")),
				"last_seen_at":  db.Raw("case when "+Table+".last_seen_at < ? then ? else "+Table+".last_seen_at end", db.Excluded("last_seen_at"), db.Excluded("last_seen_at")),
				"referrer_host": db.Raw("coalesce(?, "+Table+".referrer_host)", db.Excluded("referrer_host")),
				"referrer_path": db.Raw("coalesce(?, "+Table+".referrer_path)", db.Excluded("referrer_path")),
			})
			if err != nil {
				return err
			}
			out.Added++
		}
		return nil
	})
	if err != nil {
		return Flushed{}, err
	}
	return out, c.Load(ctx)
}

// markExisting marks the entries of batch whose paths the table holds as
// known, reading the table for the others, 500 paths at a time.
func markExisting(ctx context.Context, batch map[Key]*entry) error {
	var paths []string
	for k, e := range batch {
		if !e.known {
			paths = append(paths, k.Path)
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	for chunk := range slices.Chunk(paths, 500) {
		var rows []struct {
			Path   string `db:"path"`
			Locale string `db:"locale"`
		}
		if err := db.Table(Table).Select("path", "locale").WhereIn("path", chunk).GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			if e := batch[Key{Path: r.Path, Locale: r.Locale}]; e != nil {
				e.known = true
			}
		}
	}
	return nil
}

func sortedKeys(m map[Key]*entry) []Key {
	keys := make([]Key, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b Key) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Locale, b.Locale)
	})
	return keys
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// --- Reading and changing the log ----------------------------------------------------

// Row is a row of the log.
type Row struct {
	ID           string     `db:"id"`
	Path         string     `db:"path"`
	Locale       string     `db:"locale"`
	Hits         int64      `db:"hits"`
	FirstSeenAt  time.Time  `db:"first_seen_at"`
	LastSeenAt   time.Time  `db:"last_seen_at"`
	ReferrerHost *string    `db:"referrer_host"`
	ReferrerPath *string    `db:"referrer_path"`
	IgnoredAt    *time.Time `db:"ignored_at"`
}

// Sorts of List.
const (
	ByHits   = "hits"
	ByRecent = "recent"
)

// Query is what List shows.
type Query struct {
	// Search keeps the paths that hold it as the admin shows them
	// (decoded), or as stored when it is written percent-encoded.
	Search string
	// Sort is ByHits (the default) or ByRecent.
	Sort string
	// Ignored lists the ignored rows instead of the others.
	Ignored bool
	Offset  int
	Limit   int
}

// List returns a page of the log and how many rows match.
func List(ctx context.Context, q Query) ([]Row, int, error) {
	base := func() *db.Query {
		g := db.Table(Table)
		if q.Ignored {
			g = g.WhereNotNull("ignored_at")
		} else {
			g = g.WhereNull("ignored_at")
		}
		if term := strings.TrimSpace(q.Search); term != "" {
			// Paths are stored percent-encoded: the term is too, so "café"
			// and "100%" find what the admin shows. A term written encoded
			// ("caf%C3%A9") is also looked for as written.
			patterns := []string{(&url.URL{Path: term}).EscapedPath()}
			if decoded, err := url.PathUnescape(term); err == nil && decoded != term {
				patterns = append(patterns, term)
			}
			g = g.WhereGroup(func(w *db.Query) *db.Query {
				for i, p := range patterns {
					like := "%" + escapeLike(strings.ToLower(p)) + "%"
					if i == 0 {
						w = w.WhereRaw(`lower(path) like ? escape '\'`, like)
					} else {
						w = w.OrWhereRaw(`lower(path) like ? escape '\'`, like)
					}
				}
				return w
			})
		}
		return g
	}
	total, err := base().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	g := base()
	if q.Sort == ByRecent {
		g = g.OrderByDesc("last_seen_at").OrderByDesc("hits")
	} else {
		g = g.OrderByDesc("hits").OrderByDesc("last_seen_at")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	var rows []Row
	err = g.OrderBy("path").OrderBy("locale").Offset(q.Offset).Limit(limit).GetInto(ctx, &rows)
	return rows, total, err
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Recent counts the rows not ignored that were seen since.
func Recent(ctx context.Context, since time.Time) (int, error) {
	return db.Table(Table).WhereNull("ignored_at").WhereGt("last_seen_at", since.UTC()).Count(ctx)
}

// Count counts every row.
func Count(ctx context.Context) (int, error) { return db.Table(Table).Count(ctx) }

// Ignore sets (or with ignore false clears) ignored_at on the rows ids.
func Ignore(ctx context.Context, ids []string, ignore bool, now time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var at any
	if ignore {
		at = now.UTC()
	}
	g := db.Table(Table).WhereIn("id", ids)
	if ignore {
		g = g.WhereNull("ignored_at")
	} else {
		g = g.WhereNotNull("ignored_at")
	}
	return g.Update(ctx, db.Values{"ignored_at": at})
}

// Remove deletes the rows ids.
func Remove(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return db.Table(Table).WhereIn("id", ids).Delete(ctx)
}

// DeleteAt deletes the row for path (as Path gives it) in locale, or in
// every locale when every is set: a rule saved for that path, or a page
// published at it, which is no longer missing. One indexed delete.
func DeleteAt(ctx context.Context, path, locale string, every bool) error {
	g := db.Table(Table).WhereEq("path", path)
	if !every {
		g = g.WhereEq("locale", locale)
	}
	_, err := g.Delete(ctx)
	return err
}

// Pruned is what Prune deleted, by rule.
type Pruned struct {
	Old, SeenOnce, Redirected int64
}

// Total is every row Prune deleted.
func (p Pruned) Total() int64 { return p.Old + p.SeenOnce + p.Redirected }

// Prune deletes the rows not seen for Retention; when the log holds more
// than PruneAbove rows, those seen once and not in the last SeenOnceFor;
// and the rows a redirect rule now matches (redirected, given the decoded
// path and the locale).
func Prune(ctx context.Context, now time.Time, redirected func(decoded, locale string) bool) (Pruned, error) {
	var out Pruned
	var err error
	if out.Old, err = db.Table(Table).WhereLt("last_seen_at", now.Add(-Retention).UTC()).Delete(ctx); err != nil {
		return out, err
	}
	n, err := Count(ctx)
	if err != nil {
		return out, err
	}
	if n > PruneAbove {
		if out.SeenOnce, err = db.Table(Table).WhereEq("hits", 1).WhereLt("last_seen_at", now.Add(-SeenOnceFor).UTC()).Delete(ctx); err != nil {
			return out, err
		}
	}
	if redirected == nil {
		return out, nil
	}
	var rows []struct {
		ID     string `db:"id"`
		Path   string `db:"path"`
		Locale string `db:"locale"`
	}
	if err := db.Table(Table).Select("id", "path", "locale").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return out, err
	}
	var gone []string
	for _, r := range rows {
		decoded, err := url.PathUnescape(r.Path)
		if err == nil && redirected(decoded, r.Locale) {
			gone = append(gone, r.ID)
		}
	}
	for chunk := range slices.Chunk(gone, 500) {
		n, err := Remove(ctx, chunk)
		if err != nil {
			return out, err
		}
		out.Redirected += n
	}
	return out, nil
}
