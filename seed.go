package pannier

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"
	"go.laravel.com/storage"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	internalredirects "github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Seed is content an application registers in Config.Seeds (ADR 0037):
// records, media and demo accounts, written as JSON and Markdown files. It
// is a starter's demo content, or with Own the site's own (ADR 0055).
// pannier:seed loads it through the local API as the system, named by
// ActorName ("Studio starter content"), so
// every record is validated and versioned, and keeps track of what it made
// in the pannier_seeds table, so a second run updates only what nobody has
// edited since and never brings back what someone deleted.
//
//	//go:embed seed
//	var seedFiles embed.FS
//
//	Seeds: []pannier.Seed{{Name: "journal", Files: seedFiles}},
//
// The format is in docs/starters.md.
type Seed struct {
	// Name identifies the seed in pannier:seed and in the History pane. It
	// is lower case: letters, digits and hyphens.
	Name string
	// Files holds seed.json, media/ and content/, at its root or in a seed
	// directory, as //go:embed seed gives. Large files, such as videos,
	// are better given with os.DirFS than embedded in the binary.
	Files fs.FS
	// Own marks the site's own content rather than demo content (ADR
	// 0055): its media need alt text but no free licence, pannier:doctor
	// does not report its records as demo content left in production, and
	// History names it "Fernhallow content". It is a promise the site
	// makes about its media, which Pannier cannot check. A starter's seed
	// is never Own.
	Own bool
}

// ActorName is who History and Activity say made the seed's records: the
// seed's name in words, "Studio starter content" for "studio", or
// "Fernhallow content" for an Own seed. A hook can compare a change's
// actor with it, to leave the seed's content alone.
func (s Seed) ActorName() string {
	words := strings.ReplaceAll(s.Name, "-", " ")
	suffix := " starter content"
	if s.Own {
		suffix = " content"
	}
	if words == "" {
		return strings.ToUpper(suffix[1:2]) + suffix[2:]
	}
	return strings.ToUpper(words[:1]) + words[1:] + suffix
}

var seedName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// checkSeeds checks the seeds' names; their files are read when they run.
func checkSeeds(seeds []Seed) error {
	seen := map[string]bool{}
	for _, s := range seeds {
		switch {
		case !seedName.MatchString(s.Name):
			return fmt.Errorf("pannier: the seed name %q must be lower case letters, digits and hyphens", s.Name)
		case seen[s.Name]:
			return fmt.Errorf("pannier: two seeds are named %q", s.Name)
		case s.Files == nil:
			return fmt.Errorf("pannier: the seed %q has no Files", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}

// seedsTable records what each seed made: one row per record, media item,
// user or role, by the seed's handle for it.
var seedsTable = brand.Table("seeds")

var seedsMigration = db.Migration{
	Name: "2026_12_09_000070_create_pannier_seeds_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, seedsTable, func(table *lschema.Blueprint) {
			table.String("seed").Length(100)
			// A collection's name, or @media, @users or @roles.
			table.String("subject").Length(100)
			table.String("handle").Length(191)
			table.String("subject_id").Length(64)
			// The number of the subject's latest save the seed wrote.
			table.BigInteger("version")
			// The SHA-256 of the entry and its files when last written.
			table.String("checksum").Length(64)
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
			table.Primary("seed", "subject", "handle")
			table.Index("subject", "subject_id")
		})
	},
}

// seedRow is a row of seedsTable.
type seedRow struct {
	Seed      string    `db:"seed"`
	Subject   string    `db:"subject"`
	Handle    string    `db:"handle"`
	SubjectID string    `db:"subject_id"`
	Version   int64     `db:"version"`
	Checksum  string    `db:"checksum"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

func seedRows(ctx context.Context, seed string) ([]seedRow, error) {
	var rows []seedRow
	err := db.Table(seedsTable).WhereEq("seed", seed).OrderBy("created_at").GetInto(ctx, &rows)
	return rows, err
}

// seedOptions are pannier:seed's flags.
type seedOptions struct {
	users, fresh, dryRun bool
}

// errSeedDryRun rolls back a --dry-run.
var errSeedDryRun = errors.New("pannier: dry run")

// seedReport says what a run did.
type seedReport struct {
	// reg names the collections in the summary.
	reg      *schema.Registry
	subjects []string
	counts   map[string]*seedCounts
	notes    []seedNote
	// sums write a group of notes as one line, such as "rooms: 12 kept as
	// they are, changed since by Room import".
	sums      map[string]func(n int) string
	passwords [][2]string // email, password
}

// seedNote is a line of the report. One in a group is summed with the
// others of its group (lines), unless pannier:seed -v lists each.
type seedNote struct {
	text, group string
}

type seedCounts struct{ created, updated, unchanged, kept, removed int }

func (r *seedReport) count(subject string) *seedCounts {
	if r.counts == nil {
		r.counts = map[string]*seedCounts{}
	}
	if r.counts[subject] == nil {
		r.counts[subject] = &seedCounts{}
		r.subjects = append(r.subjects, subject)
	}
	return r.counts[subject]
}

func (r *seedReport) note(format string, args ...any) {
	r.notes = append(r.notes, seedNote{text: fmt.Sprintf(format, args...)})
}

// noteIn adds a note of a group, which sum writes as one line for n of
// them.
func (r *seedReport) noteIn(group string, sum func(n int) string, format string, args ...any) {
	if r.sums == nil {
		r.sums = map[string]func(int) string{}
	}
	r.sums[group] = sum
	r.notes = append(r.notes, seedNote{text: fmt.Sprintf(format, args...), group: group})
}

// lines returns the notes: a group of more than one as one line, where
// its first note is, or every note when verbose.
func (r *seedReport) lines(verbose bool) []string {
	n := map[string]int{}
	for _, note := range r.notes {
		if note.group != "" {
			n[note.group]++
		}
	}
	var out []string
	done := map[string]bool{}
	for _, note := range r.notes {
		switch {
		case verbose || note.group == "" || n[note.group] == 1:
			out = append(out, note.text)
		case !done[note.group]:
			done[note.group] = true
			out = append(out, r.sums[note.group](n[note.group]))
		}
	}
	return out
}

// summary lists the counts, such as "created 12 articles, 3 authors".
func (r *seedReport) summary() []string {
	var lines []string
	for _, what := range []struct {
		verb string
		n    func(*seedCounts) int
	}{
		{"removed", func(c *seedCounts) int { return c.removed }},
		{"created", func(c *seedCounts) int { return c.created }},
		{"updated", func(c *seedCounts) int { return c.updated }},
		{"unchanged", func(c *seedCounts) int { return c.unchanged }},
		{"kept as they are", func(c *seedCounts) int { return c.kept }},
	} {
		var parts []string
		for _, s := range r.subjects {
			if n := what.n(r.counts[s]); n > 0 {
				parts = append(parts, r.subjectCount(s, n))
			}
		}
		if len(parts) > 0 {
			lines = append(lines, what.verb+": "+strings.Join(parts, ", "))
		}
	}
	return lines
}

// subjectLabel names a subject in notes such as "media items/engine".
func subjectLabel(subject string) string {
	switch subject {
	case access.Media:
		return "media items"
	case access.Users:
		return "users"
	case access.Roles:
		return "roles"
	case access.CalendarImports:
		return "imported calendars"
	}
	return subject
}

// subjectCount writes n records of subject: "1 media item", "3 users".
// A collection is named by its name, or for one record by its singular
// name when the collection gives one (Singular: "Page" makes "1 page"); a
// single collection by its name alone, as it has one record.
func (r *seedReport) subjectCount(subject string, n int) string {
	switch subject {
	case access.Media:
		return cli.Counted(n, "media item", "media items")
	case access.Users:
		return cli.Counted(n, "user", "users")
	case access.Roles:
		return cli.Counted(n, "role", "roles")
	case access.CalendarImports:
		return cli.Counted(n, "imported calendar", "imported calendars")
	}
	var c *schema.Collection
	if r.reg != nil {
		c = r.reg.Collection(subject)
	}
	switch {
	case c == nil:
		return cli.Counted(n, subject, subject)
	case c.Single:
		return subject
	case c.Singular != c.Label:
		return cli.Counted(n, strings.ToLower(c.Singular), subject)
	}
	return cli.Counted(n, subject, subject)
}

// seedRun is one run of a seed, inside one transaction.
type seedRun struct {
	g      *Pannier
	sf     *seedFiles
	sys    *Content
	now    time.Time
	rows   map[string]*seedRow
	ids    map[string]map[string]string
	gone   map[string]map[string]bool
	report *seedReport
	// written are the media files the run stored, removed again when the
	// transaction rolls back.
	written *[]string
	// deps are what the entry being resolved read besides its JSON: files
	// and the IDs its handles became. They are part of its checksum.
	deps []string
	// inFiles holds every entry's key, to tell a reference to an entry
	// later in the files from one to no entry.
	inFiles map[string]bool
	// states are what became of what the seed made before, read once.
	states map[string]seedChange
	// later says the entry being resolved points to an entry not made
	// yet, a reference left out until the second pass; wait, that the
	// entry cannot be written without it, so waits for the second pass.
	later, wait bool
}

func seedKey(subject, handle string) string { return subject + "\x00" + handle }

// runSeed loads a seed in one transaction: everything or nothing.
func (g *Pannier) runSeed(ctx context.Context, s Seed, opts seedOptions) (*seedReport, error) {
	limits := seedLimits{types: store.DefaultMediaTypes, maxSize: store.DefaultMediaMaxSize}
	if types, maxSize, ok := g.store.MediaLimits(); ok {
		limits = seedLimits{types: types, maxSize: maxSize}
	}
	sf, err := readSeed(g.Registry(), s, limits)
	if err != nil {
		return nil, err
	}
	report := &seedReport{reg: g.Registry()}
	// The summary names subjects in the order the seed writes them, also
	// after --fresh removes them in reverse.
	for _, subject := range append([]string{access.Roles, access.Users, access.Media}, sf.manifest.Order...) {
		report.count(subject)
	}
	if len(sf.manifest.Calendars) > 0 {
		report.count(access.CalendarImports)
	}
	var written []string
	err = db.Transaction(ctx, func(ctx context.Context) error {
		r := &seedRun{
			g: g, sf: sf, sys: g.System(s.ActorName()), now: clock.Now(ctx).UTC(),
			rows: map[string]*seedRow{}, ids: map[string]map[string]string{}, gone: map[string]map[string]bool{},
			report: report, written: &written, inFiles: map[string]bool{}, states: map[string]seedChange{},
		}
		for _, e := range sf.entries {
			r.inFiles[seedKey(e.collection.Name, e.handle)] = true
		}
		rows, err := seedRows(ctx, s.Name)
		if err != nil {
			return err
		}
		for i := range rows {
			r.rows[seedKey(rows[i].Subject, rows[i].Handle)] = &rows[i]
		}
		if opts.fresh {
			if err := r.removeAll(ctx); err != nil {
				return err
			}
		}
		if opts.users {
			if err := r.users(ctx); err != nil {
				return err
			}
		}
		for _, m := range sf.media {
			if err := r.mediaItem(ctx, m); err != nil {
				return fmt.Errorf("media/media.json:%d: %s: %w", m.line, m.File, err)
			}
		}
		// Two passes (ADR 0055): the first writes each entry with its
		// references to entries not made yet left out, the second writes
		// those entries again with them.
		// An entry that cannot be written without such a reference (a
		// redirect's page) waits, and is made first in the second pass.
		var again, waiting []*seedEntry
		for _, e := range sf.entries {
			later, err := r.entry(ctx, e)
			if err != nil {
				return entryError(e, err)
			}
			switch {
			case later && r.ids[e.collection.Name][e.handle] == "" && !r.gone[e.collection.Name][e.handle]:
				waiting = append(waiting, e)
			case later:
				again = append(again, e)
			}
		}
		for _, e := range waiting {
			later, err := r.entry(ctx, e)
			if err == nil && later {
				err = seedErrorf("%s: it points to an entry that waits for the second pass too; put one of them first", e.where())
			}
			if err != nil {
				return entryError(e, err)
			}
		}
		for _, e := range again {
			if err := r.entryAgain(ctx, e); err != nil {
				return entryError(e, err)
			}
		}
		if err := r.calendars(ctx); err != nil {
			return err
		}
		if opts.dryRun {
			return errSeedDryRun
		}
		return nil
	})
	if err != nil {
		// The rows are gone, so the files the run stored have no owner.
		if len(written) > 0 {
			disk := storage.Use(g.cfg.MediaDisk)
			for _, p := range written {
				_ = disk.Delete(context.WithoutCancel(ctx), p) // A file left behind is found by pannier:media prune.
			}
		}
		if errors.Is(err, errSeedDryRun) {
			return report, nil
		}
		return nil, err
	}
	return report, nil
}

// entryError says which entry an error is of, unless it says so already.
func entryError(e *seedEntry, err error) error {
	var se *seedError
	if errors.As(err, &se) {
		return err
	}
	return fmt.Errorf("%s: %s %q: %w", e.where(), e.collection.Name, e.handle, err)
}

// record writes the seed's row for a subject it made or updated.
func (r *seedRun) record(ctx context.Context, subject, handle, id string, v int64, checksum string) error {
	t := r.now
	key := seedKey(subject, handle)
	if row := r.rows[key]; row != nil {
		_, err := db.Table(seedsTable).WhereEq("seed", r.sf.name).WhereEq("subject", subject).WhereEq("handle", handle).
			Update(ctx, db.Values{"subject_id": id, "version": v, "checksum": checksum, "updated_at": t})
		row.SubjectID, row.Version, row.Checksum = id, v, checksum
		return err
	}
	row := &seedRow{Seed: r.sf.name, Subject: subject, Handle: handle, SubjectID: id, Version: v, Checksum: checksum, CreatedAt: t, UpdatedAt: t}
	r.rows[key] = row
	return db.Table(seedsTable).Insert(ctx, db.Values{
		"seed": r.sf.name, "subject": subject, "handle": handle, "subject_id": id,
		"version": v, "checksum": checksum, "created_at": t, "updated_at": t,
	})
}

func (r *seedRun) forgetRow(ctx context.Context, row *seedRow) error {
	delete(r.rows, seedKey(row.Subject, row.Handle))
	_, err := db.Table(seedsTable).WhereEq("seed", row.Seed).WhereEq("subject", row.Subject).WhereEq("handle", row.Handle).Delete(ctx)
	return err
}

func (r *seedRun) setID(subject, handle, id string) {
	if r.ids[subject] == nil {
		r.ids[subject] = map[string]string{}
	}
	r.ids[subject][handle] = id
}

func (r *seedRun) setGone(subject, handle string) {
	if r.gone[subject] == nil {
		r.gone[subject] = map[string]bool{}
	}
	r.gone[subject][handle] = true
}

// seedState is what became of something a seed made.
type seedState int

const (
	seedUnchanged seedState = iota
	seedEdited
	seedDeleted
)

// seedChange is what became of something a seed made: whether it was
// saved by someone else, or deleted, since the seed last wrote it, and if
// edited, by whom and when.
type seedChange struct {
	state seedState
	actor string
	at    time.Time
}

// who says who edited it: "edited by Maria on 3 May 2026".
func (c seedChange) who() string {
	return fmt.Sprintf("edited by %s on %s", c.actor, c.at.Format("2 January 2006"))
}

func seedStateOf(ctx context.Context, row *seedRow) (seedChange, error) {
	switch row.Subject {
	case access.Users:
		_, err := accounts.FindUser(ctx, row.SubjectID)
		if errors.Is(err, store.ErrNotFound) {
			return seedChange{state: seedDeleted}, nil
		}
		return seedChange{}, err
	case access.Roles:
		_, err := accounts.FindRole(ctx, row.Handle)
		if errors.Is(err, store.ErrNotFound) {
			return seedChange{state: seedDeleted}, nil
		}
		return seedChange{}, err
	}
	latest, saved, err := version.Newest(ctx, row.Subject, row.SubjectID)
	if err != nil {
		return seedChange{}, err
	}
	if latest == 0 {
		return seedChange{state: seedDeleted}, nil
	}
	last, err := version.Get(ctx, row.Subject, row.SubjectID, latest)
	if err != nil {
		return seedChange{}, err
	}
	if last.Op == version.Deleted {
		return seedChange{state: seedDeleted}, nil
	}
	if saved <= row.Version {
		return seedChange{}, nil
	}
	v, err := version.Get(ctx, row.Subject, row.SubjectID, saved)
	if err != nil {
		return seedChange{}, err
	}
	return seedChange{state: seedEdited, actor: v.ActorName, at: v.CreatedAt}, nil
}

// stateOf is seedStateOf, read once per run: a reference to an entry later
// in the files reads it before the entry does.
func (r *seedRun) stateOf(ctx context.Context, row *seedRow) (seedChange, error) {
	key := seedKey(row.Subject, row.Handle)
	if c, ok := r.states[key]; ok {
		return c, nil
	}
	c, err := seedStateOf(ctx, row)
	if err == nil {
		r.states[key] = c
	}
	return c, err
}

// existing checks a subject the seed made before. It returns whether to
// write it again (unchanged and its entry changed), and keeps the handle's
// ID for references unless it was deleted.
func (r *seedRun) existing(ctx context.Context, row *seedRow, checksum string) (write bool, err error) {
	change, err := r.stateOf(ctx, row)
	if err != nil {
		return false, err
	}
	counts := r.report.count(row.Subject)
	label := subjectLabel(row.Subject)
	switch change.state {
	case seedDeleted:
		r.setGone(row.Subject, row.Handle)
		counts.kept++
		r.report.noteIn("deleted\x00"+row.Subject, func(n int) string {
			return fmt.Sprintf("%s: %d were deleted since they were seeded; they are not made again.", label, n)
		}, "%s/%s was deleted since it was seeded; it is not made again.", label, row.Handle)
		return false, nil
	case seedEdited:
		r.setID(row.Subject, row.Handle, row.SubjectID)
		counts.kept++
		r.report.noteIn("edited\x00"+row.Subject+"\x00"+change.actor, func(n int) string {
			return fmt.Sprintf("%s: %d kept as they are, changed since by %s.", label, n, change.actor)
		}, "%s/%s is kept as it is: %s.", label, row.Handle, change.who())
		return false, nil
	}
	r.setID(row.Subject, row.Handle, row.SubjectID)
	if row.Checksum == checksum {
		counts.unchanged++
		return false, nil
	}
	return true, nil
}

// mediaItem uploads a file, or updates its alt text and focal point.
func (r *seedRun) mediaItem(ctx context.Context, m *seedMediaEntry) error {
	values := map[string]any{"alt": nil}
	if !m.Decorative {
		values["alt"] = m.Alt.value(r.g.Registry())
	} else if reg := r.g.Registry(); len(reg.Locales()) > 0 {
		// A decorative image has no alt text in any locale.
		none := map[string]any{}
		for _, code := range reg.LocaleCodes() {
			none[code] = nil
		}
		values["alt"] = none
	}
	if m.Caption.set() {
		values["caption"] = m.Caption.value(r.g.Registry())
	}
	var focal any
	if m.FocalPoint != nil {
		focal = map[string]any{"x": m.FocalPoint.X, "y": m.FocalPoint.Y}
	}
	p := r.sys.Principal()
	if row := r.rows[seedKey(access.Media, m.File)]; row != nil {
		write, err := r.existing(ctx, row, m.checksum)
		if err != nil || !write {
			return err
		}
		// The file stays; a new image gets a new file name. A caption the
		// files no longer give is cleared.
		values["focal_point"] = focal
		if !m.Caption.set() {
			values["caption"] = nil
		}
		if m.Folder != "" {
			folder, err := r.g.store.MediaFolderAt(r.sys.origin(ctx), p, m.Folder)
			if err != nil {
				return err
			}
			values["folder"] = folder["id"]
		}
		if _, err := r.g.store.UpdateMedia(r.sys.origin(ctx), p, row.SubjectID, values); err != nil {
			return err
		}
		r.report.count(access.Media).updated++
		return r.recordNewest(ctx, access.Media, m.File, row.SubjectID, m.checksum)
	}
	fsys, name := r.sf.fsys, "media/"+m.File
	file := store.MediaFile{
		Name: m.File, ContentType: m.mime, Extension: m.ext, Size: m.size,
		Open: func() (io.ReadSeekCloser, error) { return openSeekable(fsys, name) },
	}
	if m.Folder != "" {
		values["folder_path"] = m.Folder
	}
	rec, err := r.sys.Upload(ctx, file, values)
	if err != nil {
		return err
	}
	id, _ := rec["id"].(string)
	*r.written = append(*r.written, "media/"+id+"."+m.ext)
	if focal != nil {
		if _, err := r.g.store.UpdateMedia(r.sys.origin(ctx), p, id, map[string]any{"focal_point": focal}); err != nil {
			return err
		}
	}
	r.report.count(access.Media).created++
	return r.recordNewest(ctx, access.Media, m.File, id, m.checksum)
}

// openSeekable opens a seed's file to store it as a stream: os.DirFS's,
// embed.FS's and fstest.MapFS's files can seek. Another file system's are
// read into memory.
func openSeekable(fsys fs.FS, name string) (io.ReadSeekCloser, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	if rs, ok := f.(io.ReadSeekCloser); ok {
		return rs, nil
	}
	defer func() { _ = f.Close() }() // Read-only.
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return nopCloser{bytes.NewReader(data)}, nil
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

// recordNewest records the subject's latest save as the seed's.
func (r *seedRun) recordNewest(ctx context.Context, subject, handle, id, checksum string) error {
	_, saved, err := version.Newest(ctx, subject, id)
	if err != nil {
		return err
	}
	r.setID(subject, handle, id)
	return r.record(ctx, subject, handle, id, saved, checksum)
}

// seedValues are an entry's values resolved for the local API.
type seedValues struct {
	base     map[string]any
	history  []map[string]any
	locales  map[string]map[string]any
	publish  bool
	schedule *time.Time
	checksum string
	// later says a reference to an entry not made yet was left out, and
	// wait that the entry cannot be written without it.
	later, wait bool
}

// values resolves an entry's values and sums its checksum.
func (r *seedRun) values(ctx context.Context, e *seedEntry) (*seedValues, error) {
	c := e.collection
	r.deps, r.later, r.wait = nil, false, false
	v := &seedValues{locales: map[string]map[string]any{}}
	var err error
	if v.base, err = r.resolveValues(ctx, e, c.Fields, e.values, ""); err != nil {
		return nil, err
	}
	later := r.later
	if list, ok := e.values["_history"].([]any); ok {
		for i, item := range list {
			h, err := r.resolveValues(ctx, e, c.Fields, item.(map[string]any), fmt.Sprintf("_history[%d].", i))
			if err != nil {
				return nil, err
			}
			v.history = append(v.history, h)
		}
	}
	// An earlier state keeps a reference only to an entry made before it:
	// the second pass writes the entry's own values, not its history.
	r.later = later
	if list, ok := e.values["_locales"].(map[string]any); ok {
		// In one order: the files and handles they name go into the checksum.
		for _, code := range slices.Sorted(maps.Keys(list)) {
			l, err := r.resolveValues(ctx, e, c.Fields, list[code].(map[string]any), "_locales."+code+".")
			if err != nil {
				return nil, err
			}
			v.locales[code] = l
		}
	}
	v.later, v.wait = r.later || r.wait, r.wait
	if p, set := e.values["_publish"]; set {
		b, ok := p.(bool)
		if !ok {
			return nil, seedErrorf("%s: _publish is true or false", e.where())
		}
		v.publish = b && c.Drafts
	}
	if sv, set := e.values["_schedule"]; set {
		str, _ := sv.(string)
		t, _, ok := seedTime(str, r.now)
		if !ok {
			return nil, seedErrorf("%s: _schedule is when to publish: \"+3d\", or a date and time such as 2026-12-24T09:00:00Z", e.where())
		}
		v.schedule = &t
	}
	sum := sha256.New()
	sum.Write(e.raw)
	for _, d := range r.deps {
		sum.Write([]byte("\x00" + d))
	}
	v.checksum = hex.EncodeToString(sum.Sum(nil))
	return v, nil
}

// entry writes one record of a collection, and reports whether it left
// out a reference to an entry not made yet, for entryAgain to write.
func (r *seedRun) entry(ctx context.Context, e *seedEntry) (later bool, err error) {
	c := e.collection
	v, err := r.values(ctx, e)
	if err != nil {
		return false, err
	}
	base, history, checksum := v.base, v.history, v.checksum
	if v.wait {
		// Written in the second pass, once its references are made,
		// whether the seed made it before or not.
		return true, nil
	}

	q := r.sys.Collection(c.Name)
	counts := r.report.count(c.Name)
	var id string
	if row := r.rows[seedKey(c.Name, e.handle)]; row != nil {
		write, err := r.existing(ctx, row, checksum)
		if err != nil || !write {
			return false, err
		}
		id = row.SubjectID
		if _, err := q.Update(ctx, id, base); err != nil {
			return false, err
		}
		counts.updated++
	} else {
		if c.Single {
			page, err := q.Draft(c.Drafts).Fields("id").Limit(1).List(ctx)
			if err != nil {
				return false, err
			}
			if len(page.Items) > 0 {
				// The site has its own, which the seed leaves alone.
				r.setID(c.Name, e.handle, page.Items[0]["id"].(string))
				counts.kept++
				r.report.note("%s is kept as it is: the site has its own already.", c.Name)
				return false, nil
			}
		}
		first := base
		if len(history) > 0 {
			first = maps.Clone(base)
			maps.Copy(first, history[0])
			// A slug made from the final title, not an earlier one.
			for _, f := range c.Fields {
				if title, ok := base[f.Source].(string); ok && f.Kind == schema.KindSlug && base[f.Name] == nil {
					first[f.Name] = schema.Slugify(title)
				}
			}
		}
		rec, err := q.Create(ctx, first)
		if err != nil {
			return false, err
		}
		id = rec["id"].(string)
		if len(history) > 0 {
			for _, h := range history[1:] {
				if _, err := q.Update(ctx, id, h); err != nil {
					return false, err
				}
			}
			// Back to the entry's own values for what the history changed.
			final := map[string]any{}
			for _, h := range history {
				for key := range h {
					final[key] = base[key]
				}
			}
			if _, err := q.Update(ctx, id, final); err != nil {
				return false, err
			}
		}
		counts.created++
	}
	if err := r.finish(ctx, e, id, v); err != nil {
		return false, err
	}
	if v.schedule != nil {
		if _, err := q.Schedule(ctx, id, store.ScheduleInput{PublishAt: v.schedule}); err != nil {
			return false, fmt.Errorf("_schedule: %w", err)
		}
	}
	return v.later, r.recordNewest(ctx, c.Name, e.handle, id, checksum)
}

// finish writes an entry's other locales and publishes it.
func (r *seedRun) finish(ctx context.Context, e *seedEntry, id string, v *seedValues) error {
	q := r.sys.Collection(e.collection.Name)
	for _, code := range slices.Sorted(maps.Keys(v.locales)) {
		if _, err := q.Locale(code).Update(ctx, id, v.locales[code]); err != nil {
			return fmt.Errorf("_locales.%s: %w", code, err)
		}
	}
	if v.publish {
		if _, err := q.Publish(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// entryAgain is the second pass of an entry the first wrote without a
// reference to an entry not made yet. Every entry is made now, so it
// writes the entry's values again, with them; the checksum and the version
// the seed records are this write's, which a later run, finding the
// targets in the seeds table, sums the same.
func (r *seedRun) entryAgain(ctx context.Context, e *seedEntry) error {
	v, err := r.values(ctx, e)
	if err != nil {
		return err
	}
	if v.later {
		return seedErrorf("%s: a reference is to an entry that was not made", e.where())
	}
	id := r.ids[e.collection.Name][e.handle]
	if _, err := r.sys.Collection(e.collection.Name).Update(ctx, id, v.base); err != nil {
		return err
	}
	if err := r.finish(ctx, e, id, v); err != nil {
		return err
	}
	return r.recordNewest(ctx, e.collection.Name, e.handle, id, v.checksum)
}

// resolveValues turns an entry's values into what the local API takes:
// handles into IDs, file names into media, relative dates into dates and
// Markdown into rich text, by each field's kind.
func (r *seedRun) resolveValues(ctx context.Context, e *seedEntry, fields []*schema.Field, values map[string]any, at string) (map[string]any, error) {
	out := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if strings.HasPrefix(key, "_") {
			continue
		}
		f := fieldNamed(fields, key)
		if f == nil {
			return nil, seedErrorf("%s: %s%s is not a field", e.where(), at, key)
		}
		v, err := r.resolve(ctx, e, f, values[key], at+key)
		if err != nil {
			return nil, err
		}
		out[key] = v
	}
	return out, nil
}

func fieldNamed(fields []*schema.Field, name string) *schema.Field {
	for _, f := range fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func (r *seedRun) resolve(ctx context.Context, e *seedEntry, f *schema.Field, v any, at string) (any, error) {
	if v == nil {
		return nil, nil
	}
	fail := func(format string, args ...any) error {
		return seedErrorf("%s: %s: %s", e.where(), at, fmt.Sprintf(format, args...))
	}
	// A reference to an entry not made yet is left out until the second
	// pass, unless the field is required: the first write must be valid.
	later := func(handle string) error {
		if f.Required {
			return fail("%q is later in the files; a required field's record must come before the entry, which is first saved without it", handle)
		}
		r.later = true
		return nil
	}
	if f.Kind == schema.KindText && f.Name == internalredirects.FieldToRecord && internalredirects.Provided(e.collection) {
		return r.toRecord(ctx, v, fail)
	}
	switch f.Kind {
	case schema.KindRelation, schema.KindMedia:
		handle, ok := v.(string)
		if !ok {
			return nil, fail("give a handle as text")
		}
		target := f.Target
		if f.Kind == schema.KindMedia {
			target = access.Media
		}
		id, err := r.ref(ctx, target, handle)
		if errors.Is(err, errSeedGone) {
			return nil, nil
		}
		if errors.Is(err, errSeedLater) {
			return nil, later(handle)
		}
		if err != nil {
			return nil, fail("%v", err)
		}
		return id, nil
	case schema.KindLink:
		// A link names its record or file by handle (ADR 0040):
		// {"type": "record", "collection": "pages", "id": "about"}.
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fail("give a link as an object with a type")
		}
		out := maps.Clone(m)
		handle, _ := m["id"].(string)
		subject := ""
		switch m["type"] {
		case string(schema.LinkRecord):
			subject, _ = m["collection"].(string)
		case string(schema.LinkMedia):
			subject = access.Media
		}
		if subject == "" || handle == "" {
			return out, nil
		}
		id, err := r.ref(ctx, subject, handle)
		if errors.Is(err, errSeedGone) {
			return nil, nil
		}
		if errors.Is(err, errSeedLater) {
			return nil, later(handle)
		}
		if err != nil {
			return nil, fail("%v", err)
		}
		out["id"] = id
		return out, nil
	case schema.KindRelations:
		list, ok := v.([]any)
		if !ok {
			return nil, fail("give a list of handles")
		}
		ids := []any{}
		var waiting string
		for _, item := range list {
			handle, ok := item.(string)
			if !ok {
				return nil, fail("give a list of handles")
			}
			id, err := r.ref(ctx, f.Target, handle)
			if errors.Is(err, errSeedGone) {
				continue
			}
			if errors.Is(err, errSeedLater) {
				waiting = cmp.Or(waiting, handle)
				continue
			}
			if err != nil {
				return nil, fail("%v", err)
			}
			ids = append(ids, id)
		}
		switch {
		case waiting != "" && len(ids) == 0:
			// Left empty for now: refused when the field is required.
			if err := later(waiting); err != nil {
				return nil, err
			}
		case waiting != "":
			r.later = true
		}
		return ids, nil
	case schema.KindDate, schema.KindDateTime:
		s, ok := v.(string)
		if !ok {
			return v, nil
		}
		t, relative, ok := seedTime(s, r.now)
		if !ok || !relative {
			return v, nil
		}
		if f.Kind == schema.KindDate {
			return t.UTC().Format(time.DateOnly), nil
		}
		return t.UTC().Format(time.RFC3339), nil
	case schema.KindRichText:
		s, ok := v.(string)
		if !ok {
			return plainNumbers(v), nil
		}
		source := at
		if name, ok := strings.CutPrefix(s, "@"); ok {
			file := "content/" + e.collection.Name + "/" + name
			data, err := fs.ReadFile(r.sf.fsys, file)
			if err != nil {
				return nil, fail("%s is not in the seed's files", file)
			}
			r.deps = append(r.deps, file+"="+string(data))
			s, source = string(data), file
		}
		var image func(string) (string, error)
		if f.Images {
			image = func(src string) (string, error) {
				id, err := r.ref(ctx, access.Media, src)
				if errors.Is(err, errSeedGone) {
					return "", fmt.Errorf("was deleted from the media library")
				}
				return id, err
			}
		}
		doc, err := richtext.FromMarkdown(s, image)
		if err != nil {
			if source != at {
				return nil, seedErrorf("%s: %v (for %s, %s)", source, err, e.where(), at)
			}
			return nil, fail("%v", err)
		}
		if doc == nil {
			return nil, nil
		}
		return doc, nil
	case schema.KindGroup, schema.KindBlocks:
		list, ok := v.([]any)
		if !ok {
			return nil, fail("give a list of items")
		}
		items := []any{}
		for i, item := range list {
			values, ok := item.(map[string]any)
			if !ok {
				return nil, fail("item %d is an object of values", i)
			}
			fields := f.Fields
			if f.Kind == schema.KindBlocks {
				name, _ := values["_type"].(string)
				i := slices.IndexFunc(f.Blocks, func(b *schema.Block) bool { return b.Name == name })
				if i < 0 {
					return nil, fail("item %d: _type %q is not one of this field's blocks", len(items), name)
				}
				fields = f.Blocks[i].Fields
			}
			resolved, err := r.resolveValues(ctx, e, fields, values, fmt.Sprintf("%s[%d].", at, len(items)))
			if err != nil {
				return nil, err
			}
			if t, ok := values["_type"]; ok {
				resolved["_type"] = t
			}
			items = append(items, resolved)
		}
		return items, nil
	}
	return plainNumbers(v), nil
}

// errSeedGone is a handle whose record someone deleted: references to it
// are left out.
var errSeedGone = errors.New("pannier: deleted since it was seeded")

// errSeedLater is the handle of an entry later in the files that is not
// made yet: references to it wait for the second pass.
var errSeedLater = errors.New("pannier: not made yet")

// ref returns the ID a handle became in this run or, for an entry later in
// the files, the ID of the record an earlier run made of it.
func (r *seedRun) ref(ctx context.Context, subject, handle string) (string, error) {
	if s, h, ok := strings.Cut(handle, "/"); ok && subject != access.Media {
		if s != subject {
			return "", fmt.Errorf("%q names %s, but the field points to %s", handle, s, subject)
		}
		handle = h
	}
	if r.gone[subject][handle] {
		return "", errSeedGone
	}
	id, ok := r.ids[subject][handle]
	if !ok {
		key := seedKey(subject, handle)
		switch {
		case subject == access.Media:
			return "", fmt.Errorf("%s is not in media/media.json", handle)
		case !r.inFiles[key]:
			return "", fmt.Errorf("no %s entry has the handle %q", subject, handle)
		case r.rows[key] == nil:
			return "", errSeedLater
		}
		change, err := r.stateOf(ctx, r.rows[key])
		if err != nil {
			return "", err
		}
		if change.state == seedDeleted {
			return "", errSeedGone
		}
		id = r.rows[key].SubjectID
	}
	r.deps = append(r.deps, subject+"/"+handle+"="+id)
	return id, nil
}

// toRecord resolves a redirect's to_record (ADR 0055): "pages:about" names
// the record of pages with that handle and becomes "pages:<id>". A value
// whose second part is an ID already, or that names no collection, is
// kept as it is, for the field to check. A redirect before its page waits
// for the second pass.
func (r *seedRun) toRecord(ctx context.Context, v any, fail func(string, ...any) error) (any, error) {
	ref, ok := v.(string)
	if !ok {
		return v, nil
	}
	name, handle, ok := internalredirects.ParseRef(ref)
	if !ok || r.g.Registry().Collection(name) == nil || isRecordID(handle) {
		return v, nil
	}
	id, err := r.ref(ctx, name, handle)
	switch {
	case errors.Is(err, errSeedGone):
		return nil, nil
	case errors.Is(err, errSeedLater):
		// A redirect needs a page or a path, so it waits for its page
		// rather than being written without one.
		r.wait = true
		return nil, nil
	case err != nil:
		return nil, fail("%v", err)
	}
	return name + ":" + id, nil
}

// isRecordID reports whether s is a record's ID, a UUID.
func isRecordID(s string) bool { return len(s) == 36 && uuid.Validate(s) == nil }

// plainNumbers turns JSON numbers into int64 or float64, which the store
// takes.
func plainNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if n, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, v := range x {
			out[k] = plainNumbers(v)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = plainNumbers(v)
		}
		return out
	}
	return v
}

// users creates the demo accounts, and the roles they need, with random
// passwords that the command prints once.
func (r *seedRun) users(ctx context.Context) error {
	p := r.sys.Principal()
	for _, u := range r.sf.manifest.Users {
		if u.newRole == nil || r.ids[access.Roles][u.newRole.Name] != "" {
			continue
		}
		role := u.newRole
		if row := r.rows[seedKey(access.Roles, role.Name)]; row != nil {
			if _, err := r.existing(ctx, row, row.Checksum); err != nil {
				return err
			}
			continue
		}
		if _, err := accounts.FindRole(ctx, role.Name); err == nil {
			r.report.count(access.Roles).kept++
			r.report.note("The %s role is kept as it is: the site has a role with that name already.", role.Name)
			r.setID(access.Roles, role.Name, role.Name)
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		in := accounts.RoleInput{Name: role.Name, Label: role.Label, Description: role.Description, Locales: role.Locales, Permissions: map[string][]access.Action{}}
		if in.Label == "" {
			in.Label = role.Name
		}
		for subject, actions := range role.Allow {
			for _, a := range actions {
				in.Permissions[subject] = append(in.Permissions[subject], access.Action(a))
			}
		}
		rec, err := accounts.CreateRole(ctx, p, in)
		if err != nil {
			return fmt.Errorf("seed.json: role %s: %w", role.Name, err)
		}
		r.report.count(access.Roles).created++
		r.setID(access.Roles, role.Name, rec.ID)
		if err := r.record(ctx, access.Roles, role.Name, rec.ID, 0, ""); err != nil {
			return err
		}
	}
	for _, u := range r.sf.manifest.Users {
		if row := r.rows[seedKey(access.Users, u.Handle)]; row != nil {
			if _, err := r.existing(ctx, row, row.Checksum); err != nil {
				return err
			}
			continue
		}
		if _, err := accounts.FindUserByEmail(ctx, u.Email); err == nil {
			r.report.count(access.Users).kept++
			r.report.note("%s is kept as it is: an account with that email exists already.", u.Email)
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		password := cli.RandomPassword()
		user, err := accounts.CreateUser(ctx, p, accounts.NewUser{Name: u.Name, Email: u.Email, Password: password, Role: access.Role(u.role)})
		if err != nil {
			return fmt.Errorf("seed.json: user %s: %w", u.Handle, err)
		}
		r.report.count(access.Users).created++
		r.report.passwords = append(r.report.passwords, [2]string{u.Email, password})
		if err := r.record(ctx, access.Users, u.Handle, user.ID, 0, ""); err != nil {
			return err
		}
	}
	return nil
}

// removeAll deletes what the seed made, edited or not, before it seeds
// again (--fresh). Each delete is a version, so History can restore it. A
// record that a record the seed did not make still points to is kept; one
// that another of the seed's own points to is tried again once that is gone.
func (r *seedRun) removeAll(ctx context.Context) error {
	order := slices.Clone(r.sf.manifest.Order)
	slices.Reverse(order)
	// Where each record is in the files: a record may point to those
	// before it in its own file, as a page to its parent.
	place := map[string]int{}
	for i, e := range r.sf.entries {
		place[seedKey(e.collection.Name, e.handle)] = i
	}
	placeOf := func(row *seedRow) int {
		if i, ok := place[seedKey(row.Subject, row.Handle)]; ok {
			return i
		}
		return len(r.sf.entries) // no longer in the files: first
	}
	// The imported calendars first: they block their lanes' dates.
	var rows []*seedRow
	for _, subject := range append(append([]string{access.CalendarImports}, order...), access.Media, access.Users, access.Roles) {
		var of []*seedRow
		for _, row := range r.rows {
			if row.Subject == subject {
				of = append(of, row)
			}
		}
		// The newest first, so a record goes before those it points to.
		// One run gives its records the same time, so among those the last
		// in the files goes first.
		slices.SortFunc(of, func(a, b *seedRow) int {
			return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(placeOf(b), placeOf(a)), strings.Compare(a.Handle, b.Handle))
		})
		rows = append(rows, of...)
	}

	// A record may point to one after it in the files too, which is then
	// tried before the one that points to it: what is kept is tried again
	// for as long as that removes something.
	type keptRow struct {
		row *seedRow
		why string
	}
	for {
		var kept []keptRow
		for _, row := range rows {
			why, err := r.remove(ctx, row)
			if err != nil {
				return err
			}
			if why != "" {
				kept = append(kept, keptRow{row, why})
			}
		}
		if len(kept) > 0 && len(kept) < len(rows) {
			rows = rows[:0:0]
			for _, k := range kept {
				rows = append(rows, k.row)
			}
			continue
		}
		for _, k := range kept {
			r.report.count(k.row.Subject).kept++
			r.report.note("%s/%s is kept: %s", subjectLabel(k.row.Subject), k.row.Handle, k.why)
		}
		return nil
	}
}

// remove deletes what one row of the seeds table names, and the row. It
// returns why when something still uses it, and leaves both.
func (r *seedRun) remove(ctx context.Context, row *seedRow) (why string, err error) {
	p := r.sys.Principal()
	switch row.Subject {
	case access.Media:
		err = r.g.store.DeleteMedia(r.sys.origin(ctx), p, row.SubjectID)
	case access.Users:
		err = accounts.DeleteUser(ctx, p, row.SubjectID)
	case access.Roles:
		err = accounts.DeleteRole(ctx, p, row.Handle)
	case access.CalendarImports:
		_, err = r.g.calendars.DeleteSeeded(ctx, p, row.SubjectID)
	default:
		if r.g.Registry().Collection(row.Subject) == nil {
			return "", nil
		}
		err = r.sys.Collection(row.Subject).Delete(ctx, row.SubjectID)
	}
	var conflict *store.ConflictError
	switch {
	case errors.As(err, &conflict):
		return conflict.Message, nil
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return "", fmt.Errorf("remove %s/%s: %w", row.Subject, row.Handle, err)
	case err == nil:
		r.report.count(row.Subject).removed++
	}
	return "", r.forgetRow(ctx, row)
}

// seedEdited lists what a seed made that someone edited since, for --fresh
// to ask about.
func (g *Pannier) seedEdited(ctx context.Context, name string) ([]string, error) {
	rows, err := seedRows(ctx, name)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range rows {
		change, err := seedStateOf(ctx, &rows[i])
		if err != nil {
			return nil, err
		}
		if change.state == seedEdited {
			out = append(out, fmt.Sprintf("%s/%s, %s", subjectLabel(rows[i].Subject), rows[i].Handle, change.who()))
		}
	}
	return out, nil
}

// forgetSeed stops tracking what a seed made (--forget): the records stay
// and become the site's own, and it returns how many. The calendars the
// seed's lanes import are removed instead, and counted apart: they are the
// demo's (seed.json's calendars, such as one the demo's own code serves),
// and kept they would go on blocking their lanes' dates after the demo
// code is gone, from their last good copy. A site's own seed (Own) keeps
// them with its other records: they are the site's booking calendars.
//
// With dryRun it changes nothing and returns what it would do.
func (g *Pannier) forgetSeed(ctx context.Context, s Seed, dryRun bool) (forgot, removed int64, err error) {
	rows, err := seedRows(ctx, s.Name)
	if err != nil {
		return 0, 0, err
	}
	var imports int64
	for _, row := range rows {
		if row.Subject != access.CalendarImports || s.Own {
			continue
		}
		imports++
		if g.calendars == nil {
			continue
		}
		var there bool
		if dryRun {
			there, err = g.calendars.SeededExists(ctx, row.SubjectID)
		} else {
			there, err = g.calendars.DeleteSeeded(ctx, g.System(s.ActorName()).Principal(), row.SubjectID)
		}
		if err != nil {
			return 0, removed, fmt.Errorf("remove %s/%s: %w", row.Subject, row.Handle, err)
		}
		if there {
			removed++
		}
	}
	if dryRun {
		return int64(len(rows)) - imports, removed, nil
	}
	n, err := db.Table(seedsTable).WhereEq("seed", s.Name).Delete(ctx)
	return n - imports, removed, err
}

// seedPublished counts, by seed, the records a seed of demo content made
// that are on the site now, for pannier:doctor. A site's own seed (Own) is
// left out: its records are the site's content, not demo content.
func (g *Pannier) seedPublished(ctx context.Context) (map[string]int, error) {
	has, err := lschema.HasTable(ctx, seedsTable)
	if err != nil || !has {
		return nil, err
	}
	var rows []seedRow
	if err := db.Table(seedsTable).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, s := range g.cfg.Seeds {
		own[s.Name] = s.Own
	}
	ids := map[string]map[string][]string{} // seed → collection → IDs
	for _, row := range rows {
		if g.Registry().Collection(row.Subject) == nil || own[row.Seed] {
			continue
		}
		if ids[row.Seed] == nil {
			ids[row.Seed] = map[string][]string{}
		}
		ids[row.Seed][row.Subject] = append(ids[row.Seed][row.Subject], row.SubjectID)
	}
	out := map[string]int{}
	for seed, byCollection := range ids {
		for name, list := range byCollection {
			c := g.Registry().Collection(name)
			table := c.Name
			if c.Drafts {
				table = schema.PublishedTable(c)
			}
			for chunk := range slices.Chunk(list, 500) {
				n, err := db.Table(table).WhereIn("id", chunk).Count(ctx)
				if err != nil {
					return nil, err
				}
				out[seed] += n
			}
		}
	}
	return out, nil
}

// seeder is the Laravel Go seeder of a seed, which db:seed runs in a local
// environment, after the development admin's.
func (g *Pannier) seeder(s Seed) laravel.Seeder {
	return laravel.Seeder{Name: s.Name, Run: func(ctx context.Context) error {
		if config.From(ctx).App.Env != config.Local {
			return nil
		}
		report, err := g.runSeed(ctx, s, seedOptions{})
		if err != nil {
			return err
		}
		fmt.Printf("\n  Seed %s\n", s.Name)
		for _, line := range append(report.summary(), report.lines(false)...) {
			fmt.Printf("    %s\n", line)
		}
		fmt.Println()
		return nil
	}}
}

// calendars adds the calendars the seed's lanes import, each with its
// last good copy taken now (ADR 0050, calendar sync). One the seed made
// before is kept as it is, and so is one of the same name someone added
// to the lane, which the seed does not take as its own.
func (r *seedRun) calendars(ctx context.Context) error {
	for _, cal := range r.sf.manifest.Calendars {
		if row := r.rows[seedKey(access.CalendarImports, cal.Handle)]; row != nil {
			r.report.count(access.CalendarImports).kept++
			continue
		}
		c := r.g.Registry().Collection(cal.Collection)
		lane, err := r.ref(ctx, c.Field(c.TimelineOf().Lanes).Target, cal.Lane)
		if err != nil {
			return seedErrorf("seed.json: calendar %s: %v", cal.Handle, err)
		}
		// Without an address the calendar is made with none, and is never
		// fetched until someone gives it one on Calendar sync.
		address := cal.URL
		if strings.HasPrefix(address, "/") {
			address = appURLOf(ctx) + address
		}
		var busy []calendar.Busy
		// A relative day ("+2d") is a UTC date, as the seed writes date
		// fields and as the starters' booking pages count today, so the
		// blocked nights and the stays agree whatever the server's zone.
		day := func(s string) time.Time {
			t, _, _ := seedTime(s, r.now)
			t = t.UTC()
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		}
		for _, e := range cal.Events {
			busy = append(busy, calendar.Busy{Start: day(e.Start), End: day(e.End), AllDay: true})
		}
		id, created, err := r.g.calendars.SeedImport(ctx, r.sys.Principal(), c.Name, calendar.ImportInput{Lane: lane, Name: cal.Name, URL: address}, busy)
		if err != nil {
			return seedErrorf("seed.json: calendar %s: %v", cal.Handle, err)
		}
		if !created {
			// Someone added a calendar of that name to the lane: it is
			// theirs, so the seed neither owns nor, when removed,
			// deletes it.
			r.report.count(access.CalendarImports).kept++
			continue
		}
		r.report.count(access.CalendarImports).created++
		if err := r.record(ctx, access.CalendarImports, cal.Handle, id, 0, ""); err != nil {
			return err
		}
	}
	return nil
}
