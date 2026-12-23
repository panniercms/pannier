package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Writes to a collection with localized fields (ADR 0029). A write names a
// locale: its localized values go to that locale (the default locale's to
// the collection's own columns, the others to its locales table), and its
// shared values change for every locale. With schema.AllLocales a
// localized field takes an object keyed by locale code. One write is one
// version, whatever locales it touches; the version's snapshot holds every
// locale.

// writeLocale returns the locale a write to c is made in: the default
// locale's code for "", or an InvalidError for a code that is not a locale.
func (s *Store) writeLocale(c *schema.Collection, code string) (string, error) {
	if code == "" || code == schema.AllLocales {
		return cmpOr(code, s.reg.DefaultLocale()), nil
	}
	if _, ok := s.reg.Locale(code); !ok {
		if len(s.reg.Locales()) == 0 && !c.IsLocalized() {
			return "", nil // No locales: ignored, as by reads.
		}
		return "", invalidField("locale", unknownLocale(s.reg, code))
	}
	return code, nil
}

// writeView returns the view a write in locale code returns its record in.
func (s *Store) writeView(code string) *localeView {
	v, _ := s.viewOf(code, true)
	return v
}

// eventLocale is Event.Locale for a write in locale code.
func eventLocale(code string) string {
	if code == schema.AllLocales {
		return ""
	}
	return code
}

// touched returns the locales a write changes, for the permission check:
// the default locale for a create and for shared fields, and each locale
// that gets values.
func (s *Store) touched(lw localeWrite, create bool) []string {
	var codes []string
	if create || len(lw.main) > 0 {
		codes = append(codes, s.reg.DefaultLocale())
	}
	for _, code := range slices.Sorted(maps.Keys(lw.side)) {
		if len(lw.side[code]) > 0 {
			codes = append(codes, code)
		}
	}
	return codes
}

// allowLocales returns a DeniedError unless p may perform action on c in
// each of the locales, as the authorizer's DecideLocale says.
func (s *Store) allowLocales(ctx context.Context, p access.Principal, c *schema.Collection, action access.Action, codes []string) error {
	la, ok := s.auth.(access.LocaleAuthorizer)
	if !ok || !c.IsLocalized() {
		return nil
	}
	for _, code := range codes {
		d := la.DecideLocale(ctx, p, action, c.Name, access.ContentLocale{Code: code, Label: s.reg.LocaleLabel(code)})
		if !d.Allowed {
			return &DeniedError{Decision: d}
		}
	}
	return nil
}

// noFallback reports whether a locale has no fallback, so Required applies
// in it.
func (s *Store) noFallback(code string) bool {
	l, ok := s.reg.Locale(code)
	return ok && l.Fallback == schema.NoFallback
}

// findAll returns a record of src and its rows in src's locales table.
func (s *Store) findAll(ctx context.Context, src source, id string) (Record, map[string]Record, error) {
	record, err := s.find(ctx, src, id)
	if err != nil {
		return nil, nil, err
	}
	side, err := s.loadSide(ctx, src, []string{id})
	if err != nil {
		return nil, nil, err
	}
	return record, side[id], nil
}

// prepareLocalized is prepare for a localized collection: it validates the
// default locale's and shared values (main) and each other locale's, runs
// the BeforeWrite hooks with the write's values, validates again if a hook
// changed them, and checks the database.
func (s *Store) prepareLocalized(ctx context.Context, e *Event, lw localeWrite, splitErrs i18n.Problems, pr prep) (schema.Values, map[string]schema.Values, error) {
	c := e.Collection
	def := s.reg.DefaultLocale()
	run := func(lw localeWrite) (schema.Values, map[string]schema.Values, i18n.Problems) {
		var errs i18n.Problems
		// Rules read the record as it is in each locale after the write
		// (ADR 0041): a shared field shows when its rule holds in any.
		resolved := func(chain []string, f *schema.Field, main schema.Values) any {
			for _, code := range chain {
				if code == def {
					return main[f.Name]
				}
				if v := s.sideValue(lw, pr, code, f); v != nil {
					return v
				}
			}
			return nil
		}
		inLocale := func(main schema.Values, chain []string) schema.Values {
			view := maps.Clone(main)
			for _, f := range c.Fields {
				if f.Localized {
					view[f.Name] = resolved(chain, f, main)
				}
			}
			return view
		}
		views := func(main schema.Values) []schema.Values {
			var out []schema.Values
			for _, code := range s.reg.LocaleCodes() {
				if code != def {
					out = append(out, inLocale(main, s.reg.Chain(code, true)))
				}
			}
			return out
		}
		main, mainErrs := c.ValidateWith(lw.main, pr.mode, pr.current, schema.Check{Draft: pr.draft, Stored: pr.stored, Views: views})
		s.mergeErrors(c, lw, def, mainErrs, &errs)
		after := schema.Values{}
		if pr.mode == schema.Update {
			maps.Copy(after, pr.current)
		}
		maps.Copy(after, main)
		side := map[string]schema.Values{}
		for _, code := range slices.Sorted(maps.Keys(lw.side)) {
			var current schema.Values
			if row, ok := pr.side[code]; ok {
				current = row
			}
			var rest []string
			if chain := s.reg.Chain(code, true); len(chain) > 1 {
				rest = chain[1:]
			}
			fallback := inLocale(after, rest)
			values, localeErrs := c.ValidateLocaleWith(lw.side[code], current, !pr.draft && s.noFallback(code),
				schema.LocaleCheck{Stored: pr.stored, Fallback: fallback})
			s.mergeErrors(c, lw, code, localeErrs, &errs)
			side[code] = values
		}
		return main, side, errs
	}
	main, side, errs := run(lw)
	errs = append(errs, sequenceProblems(c, lw.main, main, pr)...)
	if len(errs) == 0 && len(splitErrs) == 0 && pr.fields != nil {
		if err := pr.fields.checkLocked(lw.main, main, pr.current, pr.mode == schema.Create); err != nil {
			return nil, nil, err
		}
		for _, code := range slices.Sorted(maps.Keys(side)) {
			if err := pr.fields.checkLocked(lw.side[code], side[code], pr.side[code], false); err != nil {
				return nil, nil, err
			}
		}
	}
	errs = append(errs, splitErrs...)
	if len(errs) > 0 {
		if err := s.checkLocalizedDatabase(ctx, c, lw, pr, main, side, &errs); err != nil {
			return nil, nil, err
		}
		return nil, nil, NewInvalidError(errs)
	}
	if err := s.fillSequences(ctx, c, main, pr); err != nil {
		return nil, nil, err
	}
	given := s.eventValues(c, lw, main, side)
	e.Values = maps.Clone(given)
	if pr.current != nil {
		e.Previous = s.viewRecord(c, pr.current, pr.side, pr.view)
	}
	if pr.previous != nil {
		e.Previous = pr.previous
	}
	if err := s.before(ctx, e); err != nil {
		return nil, nil, err
	}
	errs = i18n.Problems{}
	if e.Values != nil && !sameEventValues(e.Values, given) {
		again, splitErrs := s.splitInput(c, e.Values, lw.locale)
		main, side, errs = run(again)
		errs = append(errs, splitErrs...)
	}
	if err := s.checkLocalizedDatabase(ctx, c, lw, pr, main, side, &errs); err != nil {
		return nil, nil, err
	}
	if len(errs) > 0 {
		return nil, nil, NewInvalidError(errs)
	}
	if err := s.checkWriteRules(ctx, e.Principal, c, main, pr); err != nil {
		return nil, nil, err
	}
	return main, side, nil
}

// sideValue is the value localized field f has in locale code (not the
// default) after write lw: the input's, as validation will read it, or
// the stored one; nil when the locale has none, so it falls back.
func (s *Store) sideValue(lw localeWrite, pr prep, code string, f *schema.Field) any {
	if raw, ok := lw.side[code][f.Name]; ok {
		if f.IsList() {
			return raw // Rules only ask whether a list is empty.
		}
		v, err := f.Normalize(raw)
		if err != nil {
			return nil
		}
		return v
	}
	if row, ok := pr.side[code]; ok {
		return row[f.Name]
	}
	return nil
}

// sameEventValues compares Event.Values, whose localized fields may be
// objects keyed by locale.
func sameEventValues(a, b schema.Values) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok {
			return false
		}
		vm, vIsMap := v.(map[string]any)
		wm, wIsMap := w.(map[string]any)
		if vIsMap || wIsMap {
			if !vIsMap || !wIsMap || !sameEventValues(vm, wm) {
				return false
			}
			continue
		}
		if !sameValue(v, w) {
			return false
		}
	}
	return true
}

// checkLocalizedDatabase is checkDatabase for every locale of a write:
// related records and files exist in each locale's values, and unique
// values stay unique in every locale, compared as reads resolve them.
func (s *Store) checkLocalizedDatabase(ctx context.Context, c *schema.Collection, lw localeWrite, pr prep, main schema.Values, side map[string]schema.Values, errs *i18n.Problems) error {
	def := s.reg.DefaultLocale()
	var mainErrs i18n.Problems
	if err := s.checkDatabase(ctx, c, main, pr.id, &mainErrs); err != nil {
		return err
	}
	s.mergeErrors(c, lw, def, mainErrs, errs)
	for _, code := range slices.Sorted(maps.Keys(side)) {
		var localeErrs i18n.Problems
		if err := s.checkValues(ctx, c, side[code], pr.id, &localeErrs, false); err != nil {
			return err
		}
		s.mergeErrors(c, lw, code, localeErrs, errs)
	}
	return s.checkLocalizedUnique(ctx, c, lw, pr, main, side, errs)
}

// checkLocalizedUnique checks a localized unique field in every locale but
// the default (whose values checkDatabase compares) whose resolved value the
// write changes: another record, working or published copy, must not read
// the same value in that locale. Because of fallback, a German slug that
// equals another record's English slug would make two records answer
// filter[slug]=x&locale=de.
func (s *Store) checkLocalizedUnique(ctx context.Context, c *schema.Collection, lw localeWrite, pr prep, main schema.Values, side map[string]schema.Values, errs *i18n.Problems) error {
	def := s.reg.DefaultLocale()
	after := func(f *schema.Field) (any, map[string]Record) {
		value, ok := main[f.Name]
		if !ok {
			value = pr.current[f.Name]
		}
		rows := map[string]Record{}
		for code, row := range pr.side {
			rows[code] = maps.Clone(row)
		}
		for code, values := range side {
			if v, ok := values[f.Name]; ok {
				if rows[code] == nil {
					rows[code] = Record{}
				}
				rows[code][f.Name] = v
			}
		}
		return value, rows
	}
	for _, f := range c.LocalizedFields() {
		if !f.Unique {
			continue
		}
		_, inMain := main[f.Name]
		touched := inMain
		for _, values := range side {
			_, ok := values[f.Name]
			touched = touched || ok
		}
		if !touched {
			continue
		}
		mainAfter, sideAfter := after(f)
		for _, code := range s.reg.LocaleCodes() {
			if code == def {
				continue
			}
			view := s.writeView(code)
			value, _ := s.lookup(view, f, mainAfter, sideAfter)
			if value == nil {
				continue
			}
			if pr.current != nil {
				if before, _ := s.lookup(view, f, pr.current[f.Name], pr.side); sameValue(before, value) {
					continue
				}
			}
			taken := false
			for _, src := range copiesOf(c) {
				in := src.in(view)
				q := whereLocalizedEq(in, in.from(), f, []any{value})
				if pr.id != "" {
					q = q.WhereNe("id", pr.id)
				}
				found, err := q.Exists(ctx)
				if err != nil {
					return err
				}
				taken = taken || found
			}
			if !taken {
				continue
			}
			key := s.pathFor(c, lw, f.Name, code)
			message := i18n.M("server.store.taken", "field", c.FieldLabel(f).InSentence())
			if lw.locale != code && lw.locale != schema.AllLocales {
				message = i18n.M("server.store.takenIn", "field", c.FieldLabel(f).InSentence(), "locale", s.reg.LocaleLabel(code))
			}
			if !slices.Contains(errs.Messages(key), i18n.English(message)) {
				errs.Add(key, message)
			}
		}
	}
	return nil
}

// sameSide compares two values of a locales table, where a missing value
// differs from an empty list.
func sameSide(a, b any) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return sameValue(a, b)
}

// writeSide writes each locale's values in side to src's locales table for
// record id, creating the locale's row when needed and deleting a row left
// without any value, and returns by locale the fields whose values changed.
func (s *Store) writeSide(ctx context.Context, src source, id string, p access.Principal, side map[string]schema.Values, current map[string]Record) (map[string][]string, error) {
	changed := map[string][]string{}
	table := src.sideTable()
	localized := src.c.LocalizedFields()
	for _, code := range slices.Sorted(maps.Keys(side)) {
		values := side[code]
		cur, exists := current[code]
		var names []string
		for name, v := range values {
			if (!exists && v != nil) || (exists && !sameSide(cur[name], v)) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		slices.Sort(names)
		empty := true
		for _, f := range localized {
			v, ok := values[f.Name]
			if !ok {
				v = cur[f.Name]
			}
			empty = empty && v == nil
		}
		row := db.Values{"updated_at": time.Now().UTC(), "updated_by": actorRef(p)}
		var err error
		switch {
		case empty && exists:
			if err := deleteSideLinks(ctx, src, id, code); err != nil {
				return nil, err
			}
			_, err = db.Table(table).WhereEq("record_id", id).WhereEq("locale", code).Delete(ctx)
		case empty:
			continue
		case !exists:
			row["record_id"], row["locale"] = id, code
			for name, v := range values {
				row[name] = sideColumnValue(src.c.Field(name), v)
			}
			err = db.Table(table).Insert(ctx, row)
		default:
			for _, name := range names {
				row[name] = sideColumnValue(src.c.Field(name), values[name])
			}
			_, err = db.Table(table).WhereEq("record_id", id).WhereEq("locale", code).Update(ctx, row)
		}
		if err != nil {
			return nil, uniqueConflict(err)
		}
		if !empty {
			for _, name := range names {
				if f := src.c.Field(name); !f.HasColumn() {
					if err := writeSideLinks(ctx, src, f, id, code, values[name]); err != nil {
						return nil, err
					}
				}
			}
		}
		changed[code] = names
	}
	return changed, nil
}

// writeSideLinks replaces the links of record id in locale code of a
// localized many-to-many field with value's, in src's locales link table.
// A nil value, a missing translation, has none.
func writeSideLinks(ctx context.Context, src source, f *schema.Field, id, code string, value any) error {
	table := src.sideLink(f)
	if _, err := db.Table(table).WhereEq("record_id", id).WhereEq("locale", code).Delete(ctx); err != nil {
		return err
	}
	for i, target := range linkedIDs(value) {
		row := db.Values{"record_id": id, "locale": code, linkColumn(f): target, "position": int64(i)}
		if err := db.Table(table).Insert(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// deleteSideLinks deletes record id's links in src's locales link tables:
// in locale code, or in every locale for "".
func deleteSideLinks(ctx context.Context, src source, id, code string) error {
	for _, f := range localizedLinks(src.c) {
		q := db.Table(src.sideLink(f)).WhereEq("record_id", id)
		if code != "" {
			q = q.WhereEq("locale", code)
		}
		if _, err := q.Delete(ctx); err != nil {
			return err
		}
	}
	return nil
}

// replaceSide replaces every row of record id in src's locales table with
// the locales in side, as publishing copies them. updated says when and by
// whom each locale's values were last saved.
func (s *Store) replaceSide(ctx context.Context, src source, id string, side map[string]schema.Values, updated map[string]Record, p access.Principal) error {
	table := src.sideTable()
	if err := deleteSideLinks(ctx, src, id, ""); err != nil {
		return err
	}
	if _, err := db.Table(table).WhereEq("record_id", id).Delete(ctx); err != nil {
		return err
	}
	for _, code := range slices.Sorted(maps.Keys(side)) {
		values := side[code]
		if !slices.ContainsFunc(slices.Collect(maps.Values(values)), func(v any) bool { return v != nil }) {
			continue
		}
		row := db.Values{"record_id": id, "locale": code, "updated_at": time.Now().UTC(), "updated_by": actorRef(p)}
		if u, ok := updated[code]; ok {
			row["updated_at"], row["updated_by"] = parseTime(u["updated_at"]), u["updated_by"]
		}
		for name, v := range values {
			row[name] = sideColumnValue(src.c.Field(name), v)
		}
		if err := db.Table(table).Insert(ctx, row); err != nil {
			return uniqueConflict(err)
		}
		for name, v := range values {
			if f := src.c.Field(name); !f.HasColumn() && v != nil {
				if err := writeSideLinks(ctx, src, f, id, code, v); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// changedNames lists what a write changed, as Changed records it: shared
// fields by name, localized ones with their locale ("title.de").
func (s *Store) changedNames(c *schema.Collection, main []string, side map[string][]string) []string {
	var out []string
	for _, name := range main {
		out = append(out, changedName(c.Field(name), s.reg.DefaultLocale()))
	}
	for code, names := range side {
		for _, name := range names {
			out = append(out, name+"."+code)
		}
	}
	slices.Sort(out)
	return out
}

// createLocalized is create for a collection with localized fields.
func (s *Store) createLocalized(ctx context.Context, p access.Principal, c *schema.Collection, input map[string]any, id string, restored int64, locale, copyOf string, fv *fieldView) (Record, error) {
	code, err := s.writeLocale(c, locale)
	if err != nil {
		return nil, err
	}
	lw, splitErrs := s.splitInput(c, input, code)
	if err := s.allowLocales(ctx, p, c, access.Create, s.touched(lw, true)); err != nil {
		return nil, err
	}
	view := s.writeView(code)
	event := Event{Op: version.Created, Collection: c, Principal: p, ID: id, RestoredFrom: restored, Locale: eventLocale(code), CopyOf: copyOf}
	main, side, err := s.prepareLocalized(ctx, &event, lw, splitErrs, prep{mode: schema.Create, id: id, draft: c.Drafts, view: view, stored: restored > 0, fields: fv})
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
		"id": id, "version": number, "created_at": now, "updated_at": now,
		"created_by": actorRef(p), "updated_by": actorRef(p),
		ownerColumn: newOwner(ctx, p),
	}
	maps.Copy(row, columnValues(c, main))
	if err := db.Table(c.Name).Insert(ctx, row); err != nil {
		return nil, uniqueConflict(err)
	}
	if err := writeLinks(ctx, working(c), id, main); err != nil {
		return nil, err
	}
	changedSide, err := s.writeSide(ctx, working(c), id, p, side, nil)
	if err != nil {
		return nil, err
	}
	record, rows, err := s.findAll(ctx, working(c), id)
	if err != nil {
		return nil, err
	}
	if err := writeAllReferences(ctx, working(c), id, record, rows); err != nil {
		return nil, err
	}
	changed := s.changedNames(c, slices.Collect(maps.Keys(main)), changedSide)
	v, err := version.Append(causedBy(ctx, &event, changed), p, c.Name, id, version.Created, changed, historySnapshot(c, s.fullSnapshot(c, record, rows)))
	if err != nil {
		return nil, err
	}
	event.ID, event.Record = id, s.viewRecord(c, record, rows, view)
	return event.Record, s.finish(ctx, &event, v)
}

// updateLocalized is update for a collection with localized fields, once
// the record is found and its _version checked.
func (s *Store) updateLocalized(ctx context.Context, p access.Principal, c *schema.Collection, id string, current Record, input map[string]any, restored int64, locale string, fv *fieldView) (Record, error) {
	code, err := s.writeLocale(c, locale)
	if err != nil {
		return nil, err
	}
	loaded, err := s.loadSide(ctx, working(c), []string{id})
	if err != nil {
		return nil, err
	}
	currentSide := loaded[id]
	if input, err = s.admitInput(fv, input, code, s.storedIn(current, currentSide)); err != nil {
		return nil, err
	}
	lw, splitErrs := s.splitInput(c, input, code)
	if err := s.allowLocales(ctx, p, c, access.Update, s.touched(lw, false)); err != nil {
		return nil, err
	}
	view := s.writeView(code)
	event := Event{Op: version.Updated, Collection: c, Principal: p, ID: id, RestoredFrom: restored, Locale: eventLocale(code)}
	main, side, err := s.prepareLocalized(ctx, &event, lw, splitErrs,
		prep{mode: schema.Update, current: current, id: id, draft: c.Drafts, view: view, side: currentSide, stored: restored > 0, fields: fv})
	if err != nil {
		return nil, err
	}
	changes := schema.Values{}
	for name, value := range main {
		if !sameValue(current[name], value) {
			changes[name] = value
		}
	}
	sideChanged := false
	for code, values := range side {
		cur, exists := currentSide[code]
		for name, v := range values {
			sideChanged = sideChanged || (!exists && v != nil) || (exists && !sameSide(cur[name], v))
		}
	}
	if len(changes) == 0 && !sideChanged {
		return s.viewRecord(c, current, currentSide, view), nil
	}
	row := columnValues(c, changes)
	row["version"] = current[schema.VersionKey].(int64) + 1
	row["updated_at"] = time.Now().UTC()
	row["updated_by"] = actorRef(p)
	if _, err := db.Table(c.Name).WhereEq("id", id).Update(ctx, row); err != nil {
		return nil, uniqueConflict(err)
	}
	if err := writeLinks(ctx, working(c), id, changes); err != nil {
		return nil, err
	}
	changedSide, err := s.writeSide(ctx, working(c), id, p, side, currentSide)
	if err != nil {
		return nil, err
	}
	record, rows, err := s.findAll(ctx, working(c), id)
	if err != nil {
		return nil, err
	}
	if err := writeAllReferences(ctx, working(c), id, record, rows); err != nil {
		return nil, err
	}
	changed := s.changedNames(c, slices.Collect(maps.Keys(changes)), changedSide)
	v, err := version.Append(causedBy(ctx, &event, changed), p, c.Name, id, version.Updated, changed, historySnapshot(c, s.fullSnapshot(c, record, rows)))
	if err != nil {
		return nil, err
	}
	event.Record = s.viewRecord(c, record, rows, view)
	return event.Record, s.finish(ctx, &event, v)
}

// DeleteLocale removes a record's values in one locale other than the
// default, so its localized fields fall back again, and returns the record
// as read in that locale. It is an update: it needs the update action and
// the locale, appends a version and runs the hooks with Event.Locale set.
// A record without values in the locale is ErrNotFound.
func (s *Store) DeleteLocale(ctx context.Context, p access.Principal, collection, id, locale string) (Record, error) {
	c, err := s.allow(ctx, p, access.Update, collection)
	if err != nil {
		return nil, err
	}
	if !c.IsLocalized() {
		return nil, invalidField("locale", i18n.M("server.locale.none", "collection", c.PluralLabel()))
	}
	if _, ok := s.reg.Locale(locale); !ok {
		return nil, invalidField("locale", unknownLocale(s.reg, locale))
	}
	if locale == s.reg.DefaultLocale() {
		return nil, invalidField("locale", i18n.M("server.locale.default", "locale", s.reg.LocaleLabel(locale)))
	}
	input := map[string]any{}
	for _, f := range c.LocalizedFields() {
		input[f.Name] = nil
	}
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		current, rows, err := s.findAll(ctx, working(c), id)
		if err != nil {
			return nil, err
		}
		if _, ok := rows[locale]; !ok {
			return nil, ErrNotFound
		}
		fv, err := s.writeFields(ctx, p, c)
		if err != nil {
			return nil, err
		}
		// Removing a translation removes its values of locked fields too.
		for _, path := range fv.lockedPaths() {
			if f := c.Field(path); f != nil && f.Localized && rows[locale][f.Name] != nil {
				return nil, fv.deniedField(f.Name)
			}
		}
		// The version says which translation went (ADR 0052).
		ctx = noteCause(ctx, c.Name, id, version.Cause{RemovedLocale: locale})
		return s.updateLocalized(ctx, p, c, id, current, input, 0, locale, nil)
	})
	if err != nil {
		return nil, err
	}
	return s.decorated(ctx, p, c, record)
}

// localizedInput returns a record's values as a write of every locale
// takes them, as JSON decoding would give them, from its default copy and
// its other locales. A field localized after the snapshot was taken
// (plain in unlisted) takes the default locale's value only.
func (s *Store) localizedInput(c *schema.Collection, main Record, side map[string]Record, every bool) (map[string]any, error) {
	values := map[string]any{}
	for _, f := range c.Fields {
		if !f.Localized {
			values[f.Name] = main[f.Name]
			continue
		}
		by := map[string]any{s.reg.DefaultLocale(): main[f.Name]}
		if every {
			for _, code := range s.reg.LocaleCodes() {
				if code != s.reg.DefaultLocale() {
					by[code] = side[code][f.Name]
				}
			}
		}
		values[f.Name] = by
	}
	data, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	var input map[string]any
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, err
	}
	return input, nil
}

// restoredInput returns the input that restores a localized record to a
// version: every locale as the snapshot holds it, a locale it lacks
// removed, when localized; else the default locale's values only.
func (s *Store) restoredInput(c *schema.Collection, old Record, side map[string]Record, localized bool) (Record, error) {
	for _, f := range c.Fields {
		if _, ok := old[f.Name]; !ok && f.RenamedFrom != "" {
			// A snapshot from before the field was renamed.
			value := old[f.RenamedFrom]
			if f.IsList() {
				value = f.ReadItems(value)
			}
			old[f.Name] = value
		}
	}
	return s.localizedInput(c, old, side, localized)
}

// snapshotOf reads a version of a record of c as its default copy and its
// other locales' values, converted as reads have them.
func (s *Store) snapshotOf(c *schema.Collection, v version.Version, err error, fv *fieldView) (Record, map[string]Record, bool, error) {
	record, err := snapshot(c, v, err, fv)
	if err != nil || !c.IsLocalized() || !snapshotLocalized(v.Snapshot) {
		return record, nil, false, err
	}
	main, side := s.splitSnapshot(c, v.Snapshot)
	for _, f := range c.LocalizedFields() {
		if _, ok := record[f.Name]; ok || fv == nil {
			record[f.Name] = snapshotValue(f, main[f.Name])
		}
		for _, row := range side {
			row[f.Name] = snapshotValue(f, row[f.Name])
		}
	}
	fv.omit(record)
	for _, row := range side {
		fv.omit(row)
	}
	return record, side, true, nil
}
