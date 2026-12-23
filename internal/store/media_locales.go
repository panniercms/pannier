package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Alt text and captions per language (ADR 0055, section 6; ADR 0029,
// phase 3). A library item's alt text and caption in the default locale
// stay in the media table's own columns; every other locale is a row of
// MediaLocalesTable, as a collection's other locales are rows of its
// locales table. NULL there means "not translated": a read in that locale
// falls back along its chain, each text on its own.
//
// Writes take "alt" and "caption" as one text, which is the default
// locale's, or as an object keyed by locale ({"en": "…", "de": "…"}), where
// null clears a locale and so brings its fallback back. A read in a locale
// (ReadOptions.Locale, MediaQuery.Locale) gives each in that locale; a read
// with schema.AllLocales gives both as objects keyed by every locale, null
// where a locale has none. Versions hold that shape, and name what changed
// "alt.en" or "caption.de", when the site has locales.

// MediaLocalesTable holds the media library's alt text and captions in the
// locales other than the default.
var MediaLocalesTable = brand.Table("media_locales")

// maxMediaCaption is the longest caption a library item takes, in
// characters, as a rich text image's own caption.
const maxMediaCaption = 500

// MediaLocalesMigration adds the caption to the media table and creates
// the table of alt text and captions in other locales. Existing alt texts
// stay where they are, as the default locale's.
var MediaLocalesMigration = db.Migration{
	Name: "2026_12_22_000100_add_captions_and_locales_to_pannier_media",
	Run: func(ctx context.Context) error {
		if err := schema.Alter(ctx, MediaTable, func(t *schema.Blueprint) {
			t.String("caption").Length(maxMediaCaption).Nullable()
		}); err != nil {
			return err
		}
		return schema.Create(ctx, MediaLocalesTable, func(t *schema.Blueprint) {
			t.UUID("media_id")
			t.String("locale").Length(pannierschema.MaxLocaleLength)
			t.String("alt").Length(500).Nullable()
			t.String("caption").Length(maxMediaCaption).Nullable()
			t.Timestamp("updated_at")
			t.String("updated_by").Length(100).Nullable()
			t.Primary("media_id", "locale")
			t.Index("locale")
			t.Foreign("media_id").References(MediaTable, "id").CascadeOnDelete()
		})
	},
}

// The texts a library item has per locale.
var mediaTextKeys = []string{"alt", "caption"}

// mediaTextRow is a row of MediaLocalesTable.
type mediaTextRow struct {
	MediaID string  `db:"media_id"`
	Locale  string  `db:"locale"`
	Alt     *string `db:"alt"`
	Caption *string `db:"caption"`
}

func (r mediaTextRow) text(key string) *string {
	if key == "caption" {
		return r.Caption
	}
	return r.Alt
}

// mediaTexts holds items' rows in MediaLocalesTable, by item and locale.
type mediaTexts map[string]map[string]mediaTextRow

// localizedMedia reports whether the library's texts have locales: the
// site has locales configured.
func (s *Store) localizedMedia() bool { return len(s.reg.Locales()) > 0 }

// loadMediaTexts reads the other locales' texts of the items with ids, in
// one query for up to 500 items. Without locales it reads nothing.
func (s *Store) loadMediaTexts(ctx context.Context, ids []string) (mediaTexts, error) {
	out := mediaTexts{}
	if !s.localizedMedia() || len(ids) == 0 {
		return out, nil
	}
	for chunk := range slices.Chunk(ids, 500) {
		var rows []mediaTextRow
		if err := db.Table(MediaLocalesTable).WhereIn("media_id", chunk).GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			if _, ok := s.reg.Locale(r.Locale); !ok {
				continue // a locale no longer configured, which the plan deletes
			}
			if out[r.MediaID] == nil {
				out[r.MediaID] = map[string]mediaTextRow{}
			}
			out[r.MediaID][r.Locale] = r
		}
	}
	return out, nil
}

// textsOf loads the other locales' texts of rows when v needs them.
func (s *Store) textsOf(ctx context.Context, rows []mediaRow, v *localeView) (mediaTexts, error) {
	if v == nil {
		return mediaTexts{}, nil
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return s.loadMediaTexts(ctx, ids)
}

// mediaText returns an item's text in the default locale.
func (r mediaRow) text(key string) *string {
	if key == "caption" {
		return r.Caption
	}
	return r.Alt
}

// localizeMedia sets an item's alt text and caption as a read through v
// gives them: in its locale along the chain, each on its own, or every
// locale's for schema.AllLocales. nil is the default locale, which rec
// already holds.
func (s *Store) localizeMedia(rec Record, r mediaRow, texts mediaTexts, v *localeView) {
	if v == nil || !s.localizedMedia() {
		return
	}
	rows := texts[r.ID]
	for _, key := range mediaTextKeys {
		if v.all() {
			byLocale := ByLocale{}
			for _, code := range s.reg.LocaleCodes() {
				if code == s.reg.DefaultLocale() {
					byLocale[code] = plain(r.text(key))
				} else {
					byLocale[code] = plain(rows[code].text(key))
				}
			}
			rec[key] = byLocale
			continue
		}
		var value *string
		for _, code := range v.chain {
			if t := rows[code].text(key); t != nil {
				value = t
				break
			}
		}
		if value == nil && v.main {
			value = r.text(key)
		}
		rec[key] = plain(value)
	}
}

// mediaSnapshotTexts writes an item's texts into its version's snapshot in
// every locale, as a read with schema.AllLocales gives them, when the site
// has locales.
func (s *Store) mediaSnapshotTexts(ctx context.Context, rec Record, r mediaRow) error {
	if !s.localizedMedia() {
		return nil
	}
	texts, err := s.loadMediaTexts(ctx, []string{r.ID})
	if err != nil {
		return err
	}
	s.localizeMedia(rec, r, texts, &localeView{code: pannierschema.AllLocales, main: true})
	for _, key := range mediaTextKeys {
		if by, ok := rec[key].(ByLocale); ok {
			rec[key] = map[string]any(by)
		}
	}
	return nil
}

// mediaText parses one text of an item's details: a string, trimmed, at
// most limit characters, "" or null for none.
func mediaText(key string, raw any, errs *i18n.Problems) (*string, bool) {
	if raw == nil {
		return nil, true
	}
	s, ok := raw.(string)
	if !ok {
		errs.Add(key, mediaTextMessage(key, false))
		return nil, false
	}
	s = strings.TrimSpace(s)
	limit := 500
	if key == "caption" {
		limit = maxMediaCaption
	}
	if utf8.RuneCountInString(s) > limit {
		errs.Add(key, mediaTextMessage(key, true))
		return nil, false
	}
	if s == "" {
		return nil, true
	}
	return &s, true
}

func mediaTextMessage(key string, tooLong bool) i18n.Message {
	switch {
	case key == "caption" && tooLong:
		return i18n.M("server.media.captionTooLong")
	case key == "caption":
		return i18n.M("server.media.captionText")
	case tooLong:
		return i18n.M("server.media.altTooLong")
	}
	return i18n.M("server.media.altText")
}

// mediaTextValue parses "alt" or "caption" as a write gives it: one text,
// the default locale's, or with locales an object keyed by locale. It
// returns nil or a string for one text, and a map[string]any of nil or
// strings for an object.
func (s *Store) mediaTextValue(key string, raw any, errs *i18n.Problems) (any, bool) {
	byLocale, isMap := raw.(map[string]any)
	if b, ok := raw.(ByLocale); ok {
		byLocale, isMap = b, true
	}
	if !isMap {
		t, ok := mediaText(key, raw, errs)
		if !ok {
			return nil, false
		}
		return plain(t), true
	}
	if !s.localizedMedia() {
		errs.Add(key, mediaTextMessage(key, false))
		return nil, false
	}
	out := map[string]any{}
	good := true
	for _, code := range slices.Sorted(maps.Keys(byLocale)) {
		if _, ok := s.reg.Locale(code); !ok {
			errs.Add(key+"."+code, unknownLocale(s.reg, code))
			good = false
			continue
		}
		var sub i18n.Problems
		t, ok := mediaText(key, byLocale[code], &sub)
		if !ok {
			for _, fm := range sub {
				errs.Add(key+"."+code, fm.Message)
			}
			good = false
			continue
		}
		out[code] = plain(t)
	}
	return out, good
}

// mediaTextWrite is what a write changes of an item's texts: the default
// locale's, in the media table's own columns (main), and the others', by
// locale (side), each a nil or a string.
type mediaTextWrite struct {
	main map[string]any
	side map[string]map[string]any
}

// splitMediaTexts sorts the alt text and caption in values by where they
// are stored, taking them out of values.
func (s *Store) splitMediaTexts(values map[string]any) mediaTextWrite {
	w := mediaTextWrite{main: map[string]any{}, side: map[string]map[string]any{}}
	def := s.reg.DefaultLocale()
	for _, key := range mediaTextKeys {
		raw, ok := values[key]
		if !ok {
			continue
		}
		delete(values, key)
		byLocale, isMap := raw.(map[string]any)
		if !isMap {
			w.main[key] = raw
			continue
		}
		for code, v := range byLocale {
			if code == def {
				w.main[key] = v
				continue
			}
			if w.side[code] == nil {
				w.side[code] = map[string]any{}
			}
			w.side[code][key] = v
		}
	}
	return w
}

// codes lists the locales the write touches, the default first, for the
// role's locales to allow (ADR 0029).
func (w mediaTextWrite) codes(def string) []string {
	var out []string
	if len(w.main) > 0 && def != "" {
		out = append(out, def)
	}
	return append(out, slices.Sorted(maps.Keys(w.side))...)
}

// allowMediaLocales returns a DeniedError unless p may change the
// library's texts in each locale the write touches, as the authorizer's
// DecideLocale says for records (ADR 0029). The file's other details are
// shared and need no locale.
func (s *Store) allowMediaLocales(ctx context.Context, p access.Principal, action access.Action, w mediaTextWrite) error {
	la, ok := s.auth.(access.LocaleAuthorizer)
	if !ok || !s.localizedMedia() {
		return nil
	}
	for _, code := range w.codes(s.reg.DefaultLocale()) {
		d := la.DecideLocale(ctx, p, action, access.Media, access.ContentLocale{Code: code, Label: s.reg.LocaleLabel(code)})
		if !d.Allowed {
			return &DeniedError{Decision: d}
		}
	}
	return nil
}

// writeMediaTexts writes the other locales' texts of item id, and returns
// the keys that changed, such as "alt.de". A row left with no text is
// deleted.
func (s *Store) writeMediaTexts(ctx context.Context, p access.Principal, id string, w mediaTextWrite, now time.Time) ([]string, error) {
	if len(w.side) == 0 {
		return nil, nil
	}
	have, err := s.loadMediaTexts(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, code := range slices.Sorted(maps.Keys(w.side)) {
		row, exists := have[id][code]
		next := map[string]*string{"alt": row.Alt, "caption": row.Caption}
		for _, key := range mediaTextKeys {
			v, ok := w.side[code][key]
			if !ok {
				continue
			}
			var t *string
			if str, isString := v.(string); isString {
				t = &str
			}
			if plain(t) == plain(next[key]) {
				continue
			}
			next[key] = t
			changed = append(changed, key+"."+code)
		}
		switch {
		case next["alt"] == nil && next["caption"] == nil:
			if exists {
				if _, err := db.Table(MediaLocalesTable).WhereEq("media_id", id).WhereEq("locale", code).Delete(ctx); err != nil {
					return nil, err
				}
			}
		case exists:
			if _, err := db.Table(MediaLocalesTable).WhereEq("media_id", id).WhereEq("locale", code).Update(ctx, db.Values{
				"alt": plain(next["alt"]), "caption": plain(next["caption"]), "updated_at": now, "updated_by": actorRef(p),
			}); err != nil {
				return nil, err
			}
		default:
			if err := db.Table(MediaLocalesTable).Insert(ctx, db.Values{
				"media_id": id, "locale": code, "alt": plain(next["alt"]), "caption": plain(next["caption"]),
				"updated_at": now, "updated_by": actorRef(p),
			}); err != nil {
				return nil, err
			}
		}
	}
	return changed, nil
}

// mediaChangedKey names a change to the default locale's text: "alt", or
// "alt.en" when the site has locales, as a localized field's change is
// named (ADR 0029).
func (s *Store) mediaChangedKey(key string) string {
	if slices.Contains(mediaTextKeys, key) && s.localizedMedia() {
		return key + "." + s.reg.DefaultLocale()
	}
	return key
}

// whereMediaText narrows q to items whose file name, alt text or caption
// contains pattern, in any locale.
func (s *Store) whereMediaText(q *db.Query, pattern string) *db.Query {
	localized := s.localizedMedia()
	return q.WhereGroupOn(func(conn *db.DB, w *db.Query) *db.Query {
		d := conn.Dialect()
		for i, column := range []string{"filename", "alt", "caption"} {
			if i == 0 {
				w = w.WhereRaw(foldedLike(d, d.Quote(column)), pattern)
			} else {
				w = w.OrWhereRaw(foldedLike(d, d.Quote(column)), pattern)
			}
		}
		if localized {
			w = w.OrWhereGroup(func(w *db.Query) *db.Query {
				return w.WhereIn("id", whereLike(db.Table(MediaLocalesTable).Select("media_id"), pattern, "alt", "caption"))
			})
		}
		return w
	})
}

// mediaLocaleSteps are the planner's steps for the library's texts, as
// for a collection's locales table (locales_plan.go): a locale removed
// from the locales deletes its rows, and a new default locale swaps the
// texts of the items that have any in it with the old default's.
func mediaLocaleSteps(ctx context.Context, reg *pannierschema.Registry, have map[string]bool, oldDefault string) ([]Step, error) {
	if !have[MediaLocalesTable] || !have[MediaTable] {
		return nil, nil
	}
	counts, _, err := countPerLocale(ctx, MediaLocalesTable, "")
	if err != nil {
		return nil, err
	}
	var steps []Step
	for _, code := range slices.Sorted(maps.Keys(counts)) {
		if _, ok := reg.Locale(code); ok {
			continue
		}
		steps = append(steps, Step{
			Risk:    Destructive,
			Summary: fmt.Sprintf("Delete the alt text and captions of %d media item(s) in locale %s, which is no longer one of the locales", counts[code], code),
			apply: func(ctx context.Context) error {
				_, err := db.Table(MediaLocalesTable).WhereEq("locale", code).Delete(ctx)
				return err
			},
		})
	}
	def := reg.DefaultLocale()
	n := counts[def]
	if oldDefault == "" || def == "" || oldDefault == def || n == 0 {
		// With no texts in the new default, every item keeps the old
		// default's as its own.
		return steps, nil
	}
	steps = append(steps, Step{
		Risk: Risky,
		Summary: fmt.Sprintf("Change the default locale of the media library's alt text and captions from %s to %s: swap the texts of %d item(s) that have texts in %s; the others keep their %s texts as the default",
			oldDefault, def, n, def, oldDefault),
		apply: func(ctx context.Context) error { return swapMediaDefault(ctx, oldDefault, def) },
	})
	return steps, nil
}

// swapMediaDefault carries out the swap mediaLocaleSteps plans: for each
// item with texts in def, they move to the media table, each text that def
// lacks keeping the old default's, and the old default's texts move to a
// row under old.
func swapMediaDefault(ctx context.Context, old, def string) error {
	var rows []mediaTextRow
	if err := db.Table(MediaLocalesTable).WhereEq("locale", def).GetInto(ctx, &rows); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, r := range rows {
		current, err := findMedia(ctx, r.MediaID)
		if err != nil {
			return err
		}
		main := db.Values{}
		for _, key := range mediaTextKeys {
			next := r.text(key)
			if next == nil {
				next = current.text(key)
			}
			main[key] = plain(next)
		}
		if _, err := db.Table(MediaTable).WhereEq("id", r.MediaID).Update(ctx, main); err != nil {
			return err
		}
		if _, err := db.Table(MediaLocalesTable).WhereEq("media_id", r.MediaID).WhereIn("locale", []string{def, old}).Delete(ctx); err != nil {
			return err
		}
		if current.Alt == nil && current.Caption == nil {
			continue
		}
		if err := db.Table(MediaLocalesTable).Insert(ctx, db.Values{
			"media_id": r.MediaID, "locale": old, "alt": plain(current.Alt), "caption": plain(current.Caption), "updated_at": now,
		}); err != nil {
			return err
		}
	}
	return nil
}
