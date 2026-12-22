package pannier

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"

	"github.com/panniercms/pannier/schema"
)

// The seed format, version 1 (ADR 0037, docs/starters.md):
//
//	seed/
//	  seed.json             {"format": 1, "name": …, "order": [collections], "users": […]}
//	  media/media.json      [{"file", "alt", "caption", "focal_point", "folder", "source", "author", "licence", …}]
//	  media/*               the images, and any file of the library's types
//	  content/<name>.json   [records]; long rich text in content/<name>/*.md
//
// This file reads and checks the files; seed.go writes what they say.

// seedFormat is the version of the seed format this Pannier reads.
const seedFormat = 1

// seedManifest is seed.json.
type seedManifest struct {
	Format int        `json:"format"`
	Name   string     `json:"name"`
	Order  []string   `json:"order"`
	Users  []seedUser `json:"users"`
	// Calendars are calendars the seed's lanes import (ADR 0050, calendar
	// sync), each with a last good copy, so a demo shows blocked dates
	// without fetching anything.
	Calendars []seedCalendar `json:"calendars"`
}

// seedCalendar is a calendar a lane imports.
type seedCalendar struct {
	Handle     string `json:"handle"`
	Collection string `json:"collection"`
	// Lane is the lane record's handle.
	Lane string `json:"lane"`
	Name string `json:"name"`
	// URL is the calendar's address; one starting with / is the site's
	// own, resolved against APP_URL when the seed runs. Without one the
	// calendar is never fetched until someone gives it its address on
	// Calendar sync, as a site's own seed does with a booking site's
	// address, whose token must not be in the repository.
	URL string `json:"url"`
	// Events are its last good copy: days, relative ("+3d") or dates.
	Events []struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"events"`
}

// seedUser is a demo account, made by pannier:seed --users.
type seedUser struct {
	Handle string          `json:"handle"`
	Name   string          `json:"name"`
	Email  string          `json:"email"`
	Role   json.RawMessage `json:"role"`
	// role is Role read: a role's name, or a role to create.
	role    string
	newRole *seedRole
}

// seedRole is a role a demo user needs that the site does not have.
type seedRole struct {
	Name        string              `json:"name"`
	Label       string              `json:"label"`
	Description string              `json:"description"`
	Allow       map[string][]string `json:"allow"`
	Locales     []string            `json:"locales"`
}

// seedText is a text of media/media.json: one text, the default locale's,
// or with locales an object keyed by locale, {"en": "…", "el": "…"}.
type seedText struct {
	one      *string
	byLocale map[string]*string
}

func (t *seedText) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*t = seedText{}
		return nil
	}
	var one string
	if err := json.Unmarshal(data, &one); err == nil {
		t.one = &one
		return nil
	}
	var byLocale map[string]*string
	if err := json.Unmarshal(data, &byLocale); err != nil {
		return errors.New("a text, or an object of texts keyed by locale, such as {\"en\": \"…\"}")
	}
	t.byLocale = byLocale
	return nil
}

// problem says what is wrong with an object's locales, or "".
func (t seedText) problem(reg *schema.Registry) string {
	if t.byLocale == nil {
		return ""
	}
	if len(reg.Locales()) == 0 {
		return "is an object keyed by locale, but the site has no locales; give one text"
	}
	for _, code := range slices.Sorted(maps.Keys(t.byLocale)) {
		if _, ok := reg.Locale(code); !ok {
			return fmt.Sprintf("names the locale %q, which is not one of the site's (%s)", code, strings.Join(reg.LocaleCodes(), ", "))
		}
	}
	return ""
}

// in returns the text in locale, trimmed: one text is the default
// locale's.
func (t seedText) in(locale string) string {
	if t.byLocale == nil {
		if t.one == nil {
			return ""
		}
		return strings.TrimSpace(*t.one)
	}
	if v := t.byLocale[locale]; v != nil {
		return strings.TrimSpace(*v)
	}
	return ""
}

// value is the text as the media library takes it: nil, one text, or
// with locales every locale's, nil where the seed gives none, so a second
// run clears a text the files no longer have.
func (t seedText) value(reg *schema.Registry) any {
	if t.byLocale == nil {
		if s := t.in(""); s != "" {
			return s
		}
		return nil
	}
	out := map[string]any{}
	for _, code := range reg.LocaleCodes() {
		if s := t.in(code); s != "" {
			out[code] = s
		} else {
			out[code] = nil
		}
	}
	return out
}

// set reports whether the seed gives the text at all.
func (t seedText) set() bool { return t.one != nil || t.byLocale != nil }

// seedMediaEntry is one file of media/media.json: an image, or a file of
// another type the media library accepts, such as a video.
type seedMediaEntry struct {
	File string `json:"file"`
	// Alt and Caption are one text, the default locale's, or an object
	// keyed by locale (ADR 0055, section 6).
	Alt        seedText        `json:"alt"`
	Caption    seedText        `json:"caption"`
	Decorative bool            `json:"decorative"`
	FocalPoint *seedFocalPoint `json:"focal_point"`
	// Folder is the path of the library's folder the image goes in, such
	// as "Covers" (ADR 0044); it is made when missing.
	Folder  string `json:"folder"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	Author  string `json:"author"`
	Licence string `json:"licence"`
	Notes   string `json:"notes"`
	Checked string `json:"checked"`

	line     int
	size     int64
	checksum string
	mime     string
	ext      string
}

type seedFocalPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// seedLicences are the licences a seed's media may have (ADR 0037): public
// domain (the Public Domain Mark) and CC0, which anyone may reuse without
// credit, and Apache-2.0 for a project's own drawings. A site's own seed
// (Seed.Own) may give any licence, or none.
var seedLicences = []string{"PDM", "CC0-1.0", "Apache-2.0"}

// seedEntry is one record of content/<collection>.json.
type seedEntry struct {
	collection *schema.Collection
	file       string // content/articles.json
	line       int
	raw        []byte
	values     map[string]any
	handle     string
}

func (e *seedEntry) where() string { return fmt.Sprintf("%s:%d", e.file, e.line) }

// seedFiles is a seed read and checked against the collections.
type seedFiles struct {
	name     string
	own      bool
	fsys     fs.FS
	manifest seedManifest
	media    []*seedMediaEntry
	// entries are the records, collection by collection in the order
	// seed.json gives.
	entries []*seedEntry
}

// seedError is a mistake in a seed's files, with where it is.
type seedError struct{ msg string }

func (e *seedError) Error() string { return e.msg }

func seedErrorf(format string, args ...any) error {
	return &seedError{msg: fmt.Sprintf(format, args...)}
}

// seedRoot returns the directory of s.Files that holds seed.json: the root,
// or a "seed" directory in it, as //go:embed seed gives.
func seedRoot(s Seed) (fs.FS, error) {
	if _, err := fs.Stat(s.Files, "seed.json"); err == nil {
		return s.Files, nil
	}
	if _, err := fs.Stat(s.Files, "seed/seed.json"); err == nil {
		return fs.Sub(s.Files, "seed")
	}
	return nil, seedErrorf("seed %s: no seed.json in its files, or in a seed directory in them", s.Name)
}

// seedLimits are the media library's: the types it accepts and the
// largest file, which a seed's media are checked against as an upload is.
type seedLimits struct {
	types   []string
	maxSize int64
}

// readSeed reads a seed's files and checks them against the collections
// and the media library's limits.
func readSeed(reg *schema.Registry, s Seed, limits seedLimits) (*seedFiles, error) {
	fsys, err := seedRoot(s)
	if err != nil {
		return nil, err
	}
	sf := &seedFiles{name: s.Name, own: s.Own, fsys: fsys}
	data, err := fs.ReadFile(fsys, "seed.json")
	if err != nil {
		return nil, err
	}
	if err := strictJSON(data, &sf.manifest); err != nil {
		return nil, seedErrorf("seed.json: %v", err)
	}
	m := &sf.manifest
	switch {
	case m.Format != seedFormat:
		return nil, seedErrorf("seed.json: format is %d; this Pannier reads format %d", m.Format, seedFormat)
	case m.Name != "" && m.Name != s.Name:
		return nil, seedErrorf("seed.json: name is %q, but the application registers the seed as %q", m.Name, s.Name)
	}
	for _, name := range m.Order {
		if reg.Collection(name) == nil {
			return nil, seedErrorf("seed.json: order names %q, which is not a collection", name)
		}
	}
	if err := sf.readUsers(); err != nil {
		return nil, err
	}
	if err := sf.readMedia(reg, limits); err != nil {
		return nil, err
	}
	files, _ := fs.ReadDir(fsys, "content")
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if f.IsDir() || !ok {
			continue
		}
		if !slices.Contains(m.Order, name) {
			return nil, seedErrorf("content/%s: %s is not in seed.json's order; add it there, after the collections it points to", f.Name(), name)
		}
	}
	for _, name := range m.Order {
		if err := sf.readCollection(reg.Collection(name), reg); err != nil {
			return nil, err
		}
	}
	if err := sf.readCalendars(reg); err != nil {
		return nil, err
	}
	return sf, nil
}

// readCalendars checks the calendars the seed's lanes import.
func (sf *seedFiles) readCalendars(reg *schema.Registry) error {
	seen := map[string]bool{}
	for i, cal := range sf.manifest.Calendars {
		where := fmt.Sprintf("seed.json: calendars[%d]", i)
		c := reg.Collection(cal.Collection)
		switch {
		case cal.Handle == "" || cal.Lane == "" || cal.Name == "":
			return seedErrorf("%s: give a handle, a collection, a lane and a name (and a url, unless someone gives it on Calendar sync)", where)
		case seen[cal.Handle]:
			return seedErrorf("%s: the handle %q is used twice", where, cal.Handle)
		case c == nil || !c.ImportsCalendars():
			return seedErrorf("%s: %q is not a collection whose timeline imports calendars (schema.CalendarImports)", where, cal.Collection)
		case !slices.Contains(sf.manifest.Order, c.Field(c.TimelineOf().Lanes).Target):
			return seedErrorf("%s: its lane is a record of %s, which seed.json's order does not name", where, c.Field(c.TimelineOf().Lanes).Target)
		}
		seen[cal.Handle] = true
		for j, e := range cal.Events {
			_, _, ok1 := seedTime(e.Start, time.Time{})
			_, _, ok2 := seedTime(e.End, time.Time{})
			if !ok1 || !ok2 {
				return seedErrorf("%s: events[%d]: give a start and an end as days, \"+3d\" or 2026-12-19", where, j)
			}
		}
	}
	return nil
}

func (sf *seedFiles) readUsers() error {
	seen := map[string]bool{}
	for i := range sf.manifest.Users {
		u := &sf.manifest.Users[i]
		where := fmt.Sprintf("seed.json: users[%d]", i)
		switch {
		case u.Handle == "" || u.Email == "" || u.Name == "":
			return seedErrorf("%s: give a handle, a name and an email", where)
		case seen[u.Handle]:
			return seedErrorf("%s: the handle %q is used twice", where, u.Handle)
		}
		seen[u.Handle] = true
		if err := json.Unmarshal(u.Role, &u.role); err == nil {
			continue
		}
		u.newRole = &seedRole{}
		if err := strictJSON(u.Role, u.newRole); err != nil || u.newRole.Name == "" {
			return seedErrorf("%s: role is a role's name, or a role with a name, label, allow and locales", where)
		}
		u.role = u.newRole.Name
	}
	return nil
}

func (sf *seedFiles) readMedia(reg *schema.Registry, limits seedLimits) error {
	const list = "media/media.json"
	data, err := fs.ReadFile(sf.fsys, list)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := jsonEntries(data)
	if err != nil {
		return seedErrorf("%s: %v", list, err)
	}
	listed := map[string]bool{}
	for _, raw := range entries {
		m := &seedMediaEntry{line: raw.line}
		if err := strictJSON(raw.data, m); err != nil {
			return seedErrorf("%s:%d: %v", list, raw.line, err)
		}
		where := fmt.Sprintf("%s:%d", list, raw.line)
		switch {
		case m.File == "" || path.Base(m.File) != m.File:
			return seedErrorf("%s: file must be a file name in media/", where)
		case listed[m.File]:
			return seedErrorf("%s: %s is listed twice", where, m.File)
		case m.Alt.problem(reg) != "":
			return seedErrorf("%s: alt %s", where, m.Alt.problem(reg))
		case m.Caption.problem(reg) != "":
			return seedErrorf("%s: caption %s", where, m.Caption.problem(reg))
		case m.Alt.in(reg.DefaultLocale()) == "" && !m.Decorative:
			if m.Alt.byLocale != nil {
				return seedErrorf("%s: %s needs alt text in %s, the default locale; mark an image that only decorates with \"decorative\": true", where, m.File, reg.DefaultLocale())
			}
			return seedErrorf("%s: %s needs alt text; mark an image that only decorates with \"decorative\": true", where, m.File)
		case !sf.own && !slices.Contains(seedLicences, m.Licence):
			return seedErrorf("%s: %s has the licence %q; a seed's media must be %s (a site's own content is a seed with Own: true)", where, m.File, m.Licence, strings.Join(seedLicences, ", "))
		case !sf.own && m.Licence != "Apache-2.0" && (m.Source == "" || m.Author == ""):
			return seedErrorf("%s: %s needs its source and author", where, m.File)
		case m.Folder != "" && !validFolderPath(m.Folder):
			return seedErrorf("%s: folder %q must be folder names with / between them, at most %d deep, each 1 to %d characters", where, m.Folder, schema.MediaFolderMaxDepth, schema.MediaFolderNameMax)
		case m.FocalPoint != nil && (m.FocalPoint.X < 0 || m.FocalPoint.X > 1 || m.FocalPoint.Y < 0 || m.FocalPoint.Y > 1):
			return seedErrorf("%s: a focal point is x and y from 0 to 1", where)
		}
		listed[m.File] = true
		if err := sf.checkMediaFile(m, compactJSON(raw.data), limits); err != nil {
			return seedErrorf("%s: %v", where, err)
		}
		if m.FocalPoint != nil && !strings.HasPrefix(m.mime, "image/") {
			return seedErrorf("%s: %s is %s; only an image has a focal point", where, m.File, m.mime)
		}
		sf.media = append(sf.media, m)
	}
	files, _ := fs.ReadDir(sf.fsys, "media")
	for _, f := range files {
		if !f.IsDir() && f.Name() != "media.json" && !strings.HasPrefix(f.Name(), ".") && !listed[f.Name()] {
			if sf.own {
				return seedErrorf("media/%s is not listed in %s, with its alt text", f.Name(), list)
			}
			return seedErrorf("media/%s is not listed in %s, with its source, author and licence", f.Name(), list)
		}
	}
	return nil
}

// checkMediaFile checks a seed's file as the media library checks an
// upload: its type from its bytes, which the library must accept, and its
// size. It reads the file as a stream, so a large video is never held in
// memory, and sums the entry and the file for the checksum.
func (sf *seedFiles) checkMediaFile(m *seedMediaEntry, entry []byte, limits seedLimits) error {
	name := "media/" + m.File
	f, err := sf.fsys.Open(name)
	if err != nil {
		return fmt.Errorf("%s is not in media/", m.File)
	}
	defer func() { _ = f.Close() }() // Read-only.
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return fmt.Errorf("%s is not in media/", m.File)
	}
	m.size = info.Size()
	if limits.maxSize > 0 && m.size > limits.maxSize {
		return fmt.Errorf("%s is %s; the media library takes files up to %s (Config.MediaMaxSize)", m.File, sizeText(m.size), sizeText(limits.maxSize))
	}
	sum := sha256.New()
	sum.Write(entry)
	// The type from the file's first bytes, as an upload's is, while the
	// whole file goes through the checksum.
	head := &bytes.Buffer{}
	if _, err := io.Copy(io.MultiWriter(sum, &limitedWriter{w: head, n: mimetypeHead}), f); err != nil {
		return fmt.Errorf("%s could not be read: %w", m.File, err)
	}
	m.checksum = hex.EncodeToString(sum.Sum(nil))
	detected := mimetype.Detect(head.Bytes())
	m.mime, _, _ = strings.Cut(detected.String(), ";")
	m.ext = strings.TrimPrefix(detected.Extension(), ".")
	if len(limits.types) > 0 && !slices.Contains(limits.types, m.mime) {
		return fmt.Errorf("%s is %s; the media library takes %s (Config.MediaTypes)", m.File, m.mime, strings.Join(limits.types, ", "))
	}
	return nil
}

// mimetypeHead is how much of a file mimetype reads to tell its type, its
// default limit.
const mimetypeHead = 4096

// limitedWriter keeps the first n bytes written to it and drops the rest.
type limitedWriter struct {
	w io.Writer
	n uint32
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(uint32(len(p)), l.n)
		if _, err := l.w.Write(p[:k]); err != nil {
			return 0, err
		}
		l.n -= k
	}
	return len(p), nil
}

// sizeText writes a size in bytes as the media library's messages do:
// "16 MB", "1.5 MB".
func sizeText(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MB", n>>20)
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// seedKeys are the keys an entry may have besides its fields.
var seedKeys = []string{"_handle", "_publish", "_locales", "_schedule", "_history"}

func (sf *seedFiles) readCollection(c *schema.Collection, reg *schema.Registry) error {
	file := "content/" + c.Name + ".json"
	data, err := fs.ReadFile(sf.fsys, file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	raws, err := jsonEntries(data)
	if err != nil {
		return seedErrorf("%s: %v", file, err)
	}
	if c.Single && len(raws) > 1 {
		return seedErrorf("%s: %s is a single collection, so it has one entry", file, c.Name)
	}
	handles := map[string]bool{}
	for _, raw := range raws {
		e := &seedEntry{collection: c, file: file, line: raw.line, raw: compactJSON(raw.data)}
		dec := json.NewDecoder(bytes.NewReader(raw.data))
		dec.UseNumber()
		if err := dec.Decode(&e.values); err != nil || e.values == nil {
			return seedErrorf("%s: an entry is an object of field values", e.where())
		}
		e.handle, _ = e.values["_handle"].(string)
		switch {
		case e.handle == "":
			return seedErrorf("%s: give the entry a _handle, unique in %s", e.where(), c.Name)
		case handles[e.handle]:
			return seedErrorf("%s: the handle %q is used twice in %s", e.where(), e.handle, c.Name)
		}
		handles[e.handle] = true
		for key, v := range e.values {
			if err := checkSeedKey(c, key, v, false); err != nil {
				return seedErrorf("%s: %v", e.where(), err)
			}
		}
		if locales, ok := e.values["_locales"].(map[string]any); ok {
			for code, v := range locales {
				values, ok := v.(map[string]any)
				switch {
				case !ok:
					return seedErrorf("%s: _locales.%s is an object of field values", e.where(), code)
				case !slices.Contains(reg.LocaleCodes(), code) || code == reg.DefaultLocale():
					return seedErrorf("%s: _locales names %q, which is not a locale other than the default", e.where(), code)
				}
				for key, v := range values {
					if err := checkSeedKey(c, key, v, true); err != nil {
						return seedErrorf("%s: _locales.%s: %v", e.where(), code, err)
					}
				}
			}
		} else if _, set := e.values["_locales"]; set {
			return seedErrorf("%s: _locales is an object, by locale code", e.where())
		}
		if h, set := e.values["_history"]; set {
			list, ok := h.([]any)
			if !ok {
				return seedErrorf("%s: _history is a list of earlier values", e.where())
			}
			for i, v := range list {
				values, ok := v.(map[string]any)
				if !ok {
					return seedErrorf("%s: _history[%d] is an object of field values", e.where(), i)
				}
				for key, v := range values {
					if err := checkSeedKey(c, key, v, false); err != nil || strings.HasPrefix(key, "_") {
						return seedErrorf("%s: _history[%d]: %s is not a field of %s", e.where(), i, key, c.Name)
					}
				}
			}
		}
		if _, set := e.values["_schedule"]; set && !c.Drafts {
			return seedErrorf("%s: _schedule needs a collection with drafts; %s has none", e.where(), c.Name)
		}
		sf.entries = append(sf.entries, e)
	}
	return nil
}

// checkSeedKey checks one key of an entry. In a locale's values only
// localized fields may be given.
func checkSeedKey(c *schema.Collection, key string, _ any, locale bool) error {
	if strings.HasPrefix(key, "_") {
		if locale {
			if key == "_publish" {
				return fmt.Errorf("give _publish at the top of the entry; it publishes every locale")
			}
			return fmt.Errorf("%s does not go in a locale's values", key)
		}
		if !slices.Contains(seedKeys, key) {
			return fmt.Errorf("%s is not a seed key; use %s", key, strings.Join(seedKeys, ", "))
		}
		return nil
	}
	f := c.Field(key)
	if f == nil {
		return fmt.Errorf("%s is not a field of %s", key, c.Name)
	}
	if locale && !f.Localized {
		return fmt.Errorf("%s is not localized: it is the same in every locale, so give it at the top of the entry", key)
	}
	return nil
}

// jsonEntry is one value of a JSON array, with its line.
type jsonEntry struct {
	data []byte
	line int
}

// jsonEntries reads a JSON array, keeping the line each entry starts on.
func jsonEntries(data []byte) ([]jsonEntry, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, fmt.Errorf("the file is a JSON array of entries")
	}
	var out []jsonEntry
	for dec.More() {
		start := int(dec.InputOffset())
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineAt(data, start), err)
		}
		for start < len(data) && strings.IndexByte(" \t\r\n,", data[start]) >= 0 {
			start++
		}
		out = append(out, jsonEntry{data: raw, line: lineAt(data, start)})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return out, nil
}

func lineAt(data []byte, offset int) int {
	return bytes.Count(data[:min(offset, len(data))], []byte("\n")) + 1
}

// strictJSON decodes data into v, refusing keys v does not have.
func strictJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func compactJSON(data []byte) []byte {
	var b bytes.Buffer
	if json.Compact(&b, data) != nil {
		return data
	}
	return b.Bytes()
}

var relativeTime = regexp.MustCompile(`^([+-])(\d{1,6})([mhdw])$`)

// seedTime reads a date or date-time from a seed: relative to now ("-12d",
// "+3h", "-2w", "-30m") or absolute. ok is false for text that is
// neither, which is passed on for the field to check.
func seedTime(s string, now time.Time) (t time.Time, relative, ok bool) {
	if m := relativeTime.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[2])
		unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[3]]
		d := time.Duration(n) * unit
		if m[1] == "-" {
			d = -d
		}
		return now.Add(d).Truncate(time.Minute), true, true
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, false, true
		}
	}
	return time.Time{}, false, false
}

// validFolderPath reports whether a seed's folder is a path the media
// library takes.
func validFolderPath(p string) bool {
	_, err := schema.SplitFolderPath(p)
	return err == nil
}
