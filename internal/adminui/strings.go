package adminui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/sitestrings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// String translation (ADR 0046): the site strings (ADR 0040) as a table,
// one row per string, with its source and its text in the language being
// translated, edited in place and saved together as one save of the
// strings record, through the store like any other. Files in and out are
// JSON objects of one language, {"name": "text"}.
//
// The strings' own record, versions and API are as before; the screen
// adds only the source hashes of internal/sitestrings, which say when a
// translation's source has changed since it was saved.

// stringsImportLimit is the largest file the import reads, in bytes.
const stringsImportLimit = 1 << 20

// stringsHistory is how many of the record's latest saves the screen
// summarises.
const stringsHistory = 8

// stringsOf returns the site's strings collection, or nil without one.
func (h *Handlers) stringsOf() *schema.Collection {
	if h.Strings == "" {
		return nil
	}
	return h.Store.Registry().Collection(h.Strings)
}

// isStrings reports whether c is the site's strings collection.
func (h *Handlers) isStrings(c *schema.Collection) bool {
	return c != nil && h.Strings != "" && c.Name == h.Strings
}

// stringsURL is the string screen, in locale when not empty.
func (h *Handlers) stringsURL(locale string) string {
	if locale == "" {
		return h.Path + "/strings"
	}
	return h.Path + "/strings?locale=" + url.QueryEscape(locale)
}

// stringsState is what every request of the screen reads first: the
// record, what is written in it, and what the user's role may see.
type stringsState struct {
	c       *schema.Collection
	id      string
	latest  int64
	written sitestrings.Written
	view    store.View
	rules   access.FieldRules
	// locale is the language translated: a locale's code, the default
	// locale's on a site with one, or "" without locales.
	locale string
}

// visible lists the strings the role may see, in the order Go declares
// them.
func (s *stringsState) visible() []*schema.Field {
	out := make([]*schema.Field, 0, len(s.c.Fields))
	for _, f := range s.c.Fields {
		if s.rules.State(f.Name) != access.FieldHidden {
			out = append(out, f)
		}
	}
	return out
}

// field returns the string name, or nil when there is none the role may
// see.
func (s *stringsState) field(name string) *schema.Field {
	f := s.c.Field(name)
	if f == nil || s.rules.State(name) == access.FieldHidden {
		return nil
	}
	return f
}

// writeLocale is the locale to give the store's writes: "" for a
// collection without localized fields.
func (s *stringsState) writeLocale() string {
	if !s.c.IsLocalized() {
		return ""
	}
	return s.locale
}

// loadStrings reads the strings record as the user, for the locale the
// request names (?locale=, or locale in a JSON body, given as code).
func (h *Handlers) loadStrings(ctx context.Context, r *web.Request, code string) (*stringsState, error) {
	c := h.stringsOf()
	if c == nil {
		return nil, store.ErrUnknownCollection
	}
	p := principal(r)
	page, err := h.Store.List(ctx, p, c.Name, store.ListOptions{Limit: 1})
	if err != nil {
		return nil, err
	}
	s := &stringsState{c: c}
	if len(page.Items) > 0 {
		s.id, _ = page.Items[0]["id"].(string)
		s.latest, _ = page.Items[0][schema.VersionKey].(int64)
	}
	if s.view, err = h.Store.View(ctx, p, c.Name); err != nil {
		return nil, err
	}
	s.rules = s.view.Rules()
	if s.written, err = sitestrings.Read(ctx, h.Store, p, c, s.id); err != nil {
		return nil, err
	}
	s.locale = s.written.Default
	if h.localesOn() {
		if _, ok := h.Store.Registry().Locale(code); ok {
			s.locale = code
		} else {
			s.locale = h.firstTarget(r, c)
		}
	}
	return s, nil
}

// firstTarget is the language the screen opens in without ?locale=: the
// first besides the default that the user may edit, as translators are
// who it is for; else the default.
func (h *Handlers) firstTarget(r *web.Request, c *schema.Collection) string {
	reg := h.Store.Registry()
	for _, l := range reg.Locales() {
		if l.Code != reg.DefaultLocale() && h.canEditLocale(r, c, l.Code).Allowed {
			return l.Code
		}
	}
	return reg.DefaultLocale()
}

// canEditStrings is whether the user may write the strings in locale: the
// update permission and the role's languages, or create while there is no
// record yet.
func (h *Handlers) canEditStrings(r *web.Request, s *stringsState) access.Decision {
	if s.id == "" {
		d := h.Store.Can(r, principal(r), access.Create, s.c.Name)
		if !d.Allowed || !s.c.IsLocalized() {
			return d
		}
	}
	return h.canEditLocale(r, s.c, s.locale)
}

// status is a string's state in locale: "missing" when nothing is written,
// "changed" when its source changed since the translation was saved, else
// "translated". A translation saved before Pannier kept source hashes
// counts as translated.
func status(s *stringsState, f *schema.Field, locale string, hashes map[string]string) string {
	if s.written.Text(locale, f.Name) == "" {
		return "missing"
	}
	if kept, ok := hashes[f.Name]; ok && kept != sitestrings.Hash(s.written.Source(f, locale)) {
		return "changed"
	}
	return "translated"
}

// --- The screen ------------------------------------------------------------------

func (h *Handlers) stringsPage(r *web.Request) *web.Response {
	s, err := h.loadStrings(r, r, r.URL.Query().Get("locale"))
	if err != nil {
		return h.fail(r, err)
	}
	lb := h.labels(r)
	reg := h.Store.Registry()
	hashes, err := sitestrings.AllSources(r)
	if err != nil {
		return h.fail(r, err)
	}
	fields := s.visible()
	rows := make([]map[string]any, 0, len(fields))
	for _, f := range fields {
		source := s.written.Source(f, s.locale)
		row := map[string]any{
			"name": f.Name, "label": lb.text(s.c.FieldLabel(f)), "help": lb.text(s.c.FieldHelp(f)),
			"section": lb.text(s.c.SectionLabel(f.Section)), "long": f.Kind == schema.KindLongText,
			"maxLength": f.MaxLen(), "default": f.ReadDefault, "source": source,
			// The source is the default from Go, not a written text.
			"sourceIsDefault": s.locale == s.written.Default || s.written.Text(s.written.Default, f.Name) == "",
			"text":            s.written.Text(s.locale, f.Name),
			"status":          status(s, f, s.locale, hashes[s.locale]),
		}
		if s.rules.State(f.Name) == access.FieldReadOnly {
			row["locked"], row["lockedReason"] = true, h.text(r, s.view.Reason(f.Name))
		}
		rows = append(rows, row)
	}
	// Each language's progress: how many strings it has written, and how
	// many of those stand on a source that has changed since.
	progress := func(code string) map[string]any {
		done, changed := 0, 0
		for _, f := range fields {
			switch status(s, f, code, hashes[code]) {
			case "translated":
				done++
			case "changed":
				done++
				changed++
			}
		}
		return map[string]any{"translated": done, "changed": changed, "total": len(fields)}
	}
	locales := []map[string]any{}
	if h.localesOn() {
		for _, l := range reg.Locales() {
			d := h.canEditLocale(r, s.c, l.Code)
			if s.id == "" {
				d = h.Store.Can(r, principal(r), access.Create, s.c.Name)
			}
			entry := map[string]any{
				"code": l.Code, "label": l.Label, "default": l.Code == reg.DefaultLocale(), "dir": direction(l.Code),
				"canEdit": d.Allowed, "reason": h.reason(r, d),
			}
			for k, v := range progress(l.Code) {
				entry[k] = v
			}
			locales = append(locales, entry)
		}
	}
	d := h.canEditStrings(r, s)
	history, err := h.stringsHistory(r, s, lb)
	if err != nil {
		return h.fail(r, err)
	}
	props := inertia.Props{
		"collection": map[string]any{"name": s.c.Name, "label": lb.plural(s.c)},
		"id":         nullable(s.id), "version": s.latest,
		"locale":   s.locale,
		"source":   map[string]any{"code": s.written.Default, "label": reg.LocaleLabel(s.written.Default), "dir": direction(s.written.Default)},
		"locales":  locales,
		"progress": progress(s.locale),
		"strings":  rows,
		"can":      map[string]any{"edit": d.Allowed, "reason": h.reason(r, d)},
		"history":  history,
		"limit":    stringsImportLimit,
	}
	return inertia.Render("Strings", props)
}

// stringsHistory summarises the record's latest saves: who, when, and how
// many strings each changed in each language, rather than every string.
func (h *Handlers) stringsHistory(r *web.Request, s *stringsState, lb labeller) ([]map[string]any, error) {
	out := []map[string]any{}
	if s.id == "" {
		return out, nil
	}
	versions, err := h.Store.History(r, principal(r), s.c.Name, s.id)
	if err != nil {
		return nil, err
	}
	reg := h.Store.Registry()
	for _, v := range versions[:min(len(versions), stringsHistory)] {
		counts := map[string]int{}
		var order []string
		for _, entry := range v.Changed {
			name, code := entry, s.written.Default
			if s.c.IsLocalized() {
				var ok bool
				if name, code, ok = strings.Cut(entry, "."); !ok {
					continue
				}
			}
			if s.field(name) == nil {
				continue
			}
			if _, ok := counts[code]; !ok {
				order = append(order, code)
			}
			counts[code]++
		}
		changes := make([]map[string]any, 0, len(order))
		for _, code := range order {
			changes = append(changes, map[string]any{"locale": code, "label": reg.LocaleLabel(code), "count": counts[code]})
		}
		out = append(out, map[string]any{
			"number": v.Number, "op": v.Op, "actor": v.ActorName, "actorKind": v.ActorKind,
			"createdAt": v.CreatedAt, "changes": changes,
			"href": fmt.Sprintf("%s/collections/%s/%s/versions/%d", h.Path, s.c.Name, s.id, v.Number),
		})
	}
	return out, nil
}

// --- Saving ------------------------------------------------------------------------

// stringsInput is one save of the screen: the strings changed in a
// language, an empty text for one left to its source, and those marked as
// still correct after their source changed.
type stringsInput struct {
	Locale  string            `json:"locale"`
	Version int64             `json:"_version"`
	Values  map[string]string `json:"values"`
	Confirm []string          `json:"confirm"`
}

func (h *Handlers) saveStrings(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[stringsInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	s, err := h.loadStrings(r, r, in.Locale)
	if err != nil {
		return h.fail(r, err)
	}
	if err := h.writeStrings(r, s, in.Values, in.Confirm, in.Version); err != nil {
		return h.fail(r, err)
	}
	switch {
	case len(in.Values) > 0:
		h.flash(r, i18n.M("server.strings.saved", "count", len(in.Values)))
	case len(in.Confirm) > 0:
		h.flash(r, i18n.M("server.strings.confirmed", "count", len(in.Confirm)))
	}
	return web.Redirect(h.stringsURL(in.Locale))
}

// writeStrings saves values in s.locale as one save of the strings record
// (a create while there is none), and keeps the current source of each
// string in confirm, in one transaction. An empty text removes the
// string's text in the language, so it reads as its source again.
func (h *Handlers) writeStrings(r *web.Request, s *stringsState, values map[string]string, confirm []string, expect int64) error {
	if d := h.canEditStrings(r, s); !d.Allowed {
		return &store.DeniedError{Decision: d}
	}
	input := map[string]any{}
	for name, text := range values {
		if s.field(name) == nil {
			return invalidString(name, i18n.M("server.strings.unknown", "name", name))
		}
		switch {
		case text != "":
			input[name] = text
		case s.c.IsLocalized():
			input[name] = nil
		default:
			input[name] = ""
		}
	}
	for _, name := range confirm {
		if s.field(name) == nil || s.rules.State(name) == access.FieldReadOnly {
			return invalidString(name, i18n.M("server.strings.unknown", "name", name))
		}
	}
	p := principal(r)
	return db.Transaction(r, func(ctx context.Context) error {
		if len(input) > 0 {
			var err error
			if s.id == "" {
				var record store.Record
				record, err = h.Store.CreateIn(ctx, p, s.c.Name, s.writeLocale(), input)
				if err == nil {
					s.id, _ = record["id"].(string)
				}
			} else {
				input["_version"] = expect
				_, err = h.Store.UpdateIn(ctx, p, s.c.Name, s.id, s.writeLocale(), input)
			}
			if err != nil {
				return err
			}
		}
		if len(confirm) == 0 {
			return nil
		}
		written, err := sitestrings.Read(ctx, h.Store, p, s.c, s.id)
		if err != nil {
			return err
		}
		sources := map[string]string{}
		for _, name := range confirm {
			if written.Text(s.locale, name) != "" {
				sources[name] = written.Source(s.c.Field(name), s.locale)
			}
		}
		if err := sitestrings.Remember(ctx, s.locale, sources); err != nil || len(sources) == 0 {
			return err
		}
		// Confirming clears the "outdated" mark, so who did it is recorded.
		names := slices.Sorted(maps.Keys(sources))
		_, err = audit.Record(ctx, audit.Event{Event: audit.StringsConfirmed, Subject: s.c.Name, SubjectID: s.id,
			Data: map[string]any{
				"collection": s.c.Name, "locale": s.locale, "locale_label": h.Store.Registry().LocaleLabel(s.locale),
				"names": names, "count": len(names),
			}}.Actor(p))
		return err
	})
}

// --- Files ---------------------------------------------------------------------------

// exportStrings downloads one language's strings as a JSON object, in the
// order Go declares them. Every string the role may see is in it, with an
// empty text where nothing is written, so a translator sees what is left
// to do; importing an empty text changes nothing.
func (h *Handlers) exportStrings(r *web.Request) *web.Response {
	s, err := h.loadStrings(r, r, r.URL.Query().Get("locale"))
	if err != nil {
		return h.fail(r, err)
	}
	var buf bytes.Buffer
	buf.WriteString("{")
	for i, f := range s.visible() {
		if i > 0 {
			buf.WriteString(",")
		}
		k, _ := json.Marshal(f.Name)
		v, _ := json.Marshal(s.written.Text(s.locale, f.Name))
		buf.WriteString("\n  ")
		buf.Write(k)
		buf.WriteString(": ")
		buf.Write(v)
	}
	buf.WriteString("\n}\n")
	name := "strings.json"
	if s.locale != "" {
		name = "strings-" + s.locale + ".json"
	}
	return web.StreamDownload(name, func(w io.Writer) error {
		_, err := w.Write(buf.Bytes())
		return err
	}).WithHeader("Content-Type", "application/json; charset=utf-8")
}

// importInput is an uploaded file, as text, for a language.
type importInput struct {
	Locale  string `json:"locale"`
	File    string `json:"file"`
	Version int64  `json:"_version"`
}

// importChange is a string an import would change.
type importChange struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Section string   `json:"section"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	Missing []string `json:"missing"`
	Unknown []string `json:"unknown"`
}

// importNamed is a string the preview names: its name and label.
type importNamed struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// importTooLong is a text longer than its string allows.
type importTooLong struct {
	importNamed
	Length int `json:"length"`
	Max    int `json:"max"`
}

// importPlan is what an import would do. Only Changes are saved; the
// others are listed so nothing is dropped without a word.
type importPlan struct {
	Changes   []importChange  `json:"changes"`
	Unchanged []importNamed   `json:"unchanged"`
	Empty     []importNamed   `json:"empty"`
	Locked    []importNamed   `json:"locked"`
	TooLong   []importTooLong `json:"tooLong"`
	// Unknown are keys that name no string the role may see, Invalid keys
	// whose value is not text.
	Unknown []string `json:"unknown"`
	Invalid []string `json:"invalid"`
}

// planImport reads file, a JSON object of name and text, against s.
func (h *Handlers) planImport(r *web.Request, s *stringsState, file string) (importPlan, error) {
	plan := importPlan{
		Changes: []importChange{}, Unchanged: []importNamed{}, Empty: []importNamed{}, Locked: []importNamed{},
		TooLong: []importTooLong{}, Unknown: []string{}, Invalid: []string{},
	}
	invalid := func(key string) error {
		return invalidString("file", i18n.M(key))
	}
	if len(file) > stringsImportLimit {
		return plan, invalid("server.strings.importTooLarge")
	}
	var raw map[string]any
	dec := json.NewDecoder(strings.NewReader(file))
	if err := dec.Decode(&raw); err != nil || raw == nil {
		return plan, invalid("server.strings.importNotObject")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return plan, invalid("server.strings.importNotObject")
	}
	lb := h.labels(r)
	for _, f := range s.visible() {
		v, ok := raw[f.Name]
		if !ok {
			continue
		}
		delete(raw, f.Name)
		named := importNamed{Name: f.Name, Label: lb.text(s.c.FieldLabel(f))}
		text, isText := v.(string)
		current := s.written.Text(s.locale, f.Name)
		switch {
		case !isText:
			plan.Invalid = append(plan.Invalid, f.Name)
		case text == "":
			plan.Empty = append(plan.Empty, named)
		case text == current:
			plan.Unchanged = append(plan.Unchanged, named)
		case s.rules.State(f.Name) == access.FieldReadOnly:
			plan.Locked = append(plan.Locked, named)
		case f.MaxLen() > 0 && utf8.RuneCountInString(text) > f.MaxLen():
			plan.TooLong = append(plan.TooLong, importTooLong{importNamed: named, Length: utf8.RuneCountInString(text), Max: f.MaxLen()})
		default:
			missing, unknown := sitestrings.PlaceholderProblems(s.written.Source(f, s.locale), text)
			plan.Changes = append(plan.Changes, importChange{
				Name: f.Name, Label: named.Label, Section: lb.text(s.c.SectionLabel(f.Section)),
				From: current, To: text, Missing: orEmpty(missing), Unknown: orEmpty(unknown),
			})
		}
	}
	// What is left names no string the role may see; a hidden string is
	// listed with them, as if it did not exist.
	plan.Unknown = slices.Sorted(func(yield func(string) bool) {
		for k := range raw {
			if !yield(k) {
				return
			}
		}
	})
	return plan, nil
}

// previewImport answers the import's preview, in JSON: nothing is saved.
func (h *Handlers) previewImport(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[importInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	s, err := h.loadStrings(r, r, in.Locale)
	if err != nil {
		return h.jsonFailure(r, err)
	}
	if d := h.canEditStrings(r, s); !d.Allowed {
		return noStore(web.JSON(map[string]any{"message": h.reason(r, d)}).WithStatus(http.StatusForbidden))
	}
	plan, err := h.planImport(r, s, in.File)
	if err != nil {
		return h.jsonFailure(r, err)
	}
	return noStore(web.JSON(map[string]any{"plan": plan, "version": s.latest}))
}

// applyImport saves what the preview listed as changes, as one save.
func (h *Handlers) applyImport(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[importInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	s, err := h.loadStrings(r, r, in.Locale)
	if err != nil {
		return h.fail(r, err)
	}
	plan, err := h.planImport(r, s, in.File)
	if err != nil {
		return h.fail(r, err)
	}
	values := make(map[string]string, len(plan.Changes))
	for _, c := range plan.Changes {
		values[c.Name] = c.To
	}
	if len(values) == 0 {
		h.flash(r, i18n.M("server.strings.importNothing"))
		return web.Redirect(h.stringsURL(in.Locale))
	}
	if err := h.writeStrings(r, s, values, nil, in.Version); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.strings.imported", "count", len(values)))
	return web.Redirect(h.stringsURL(in.Locale))
}

// jsonFailure answers a JSON request's failure with a message, and the
// field errors of a validation failure.
func (h *Handlers) jsonFailure(r *web.Request, err error) *web.Response {
	var (
		invalid *store.InvalidError
		denied  *store.DeniedError
	)
	switch {
	case errors.Is(err, store.ErrUnknownCollection), errors.Is(err, store.ErrNotFound):
		return noStore(web.JSON(map[string]any{"message": http.StatusText(http.StatusNotFound)}).WithStatus(http.StatusNotFound))
	case errors.As(err, &denied):
		return noStore(web.JSON(map[string]any{"message": h.reason(r, denied.Decision)}).WithStatus(http.StatusForbidden))
	case errors.As(err, &invalid):
		errs := h.fieldErrors(r, invalid)
		message := ""
		for _, e := range errs {
			if len(e.Messages) > 0 {
				message = e.Messages[0]
				break
			}
		}
		return noStore(web.JSON(map[string]any{"message": message}).WithStatus(http.StatusUnprocessableEntity))
	}
	return web.Fail(err)
}

// invalidString is a validation failure of one string, or of the file.
func invalidString(field string, m i18n.Message) *store.InvalidError {
	var p i18n.Problems
	p.Add(field, m)
	return store.NewInvalidError(p)
}

// nullable is s, or nil when it is empty.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
