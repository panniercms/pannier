package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Data collections (ADR 0050, section 1): history that keeps only which
// fields changed, write rules checked in the transaction, and sequences.

// historySnapshot returns what a version of a record of c keeps: snap for
// a collection with full history, nil for one that keeps changes only.
func historySnapshot(c *pannierschema.Collection, snap map[string]any) map[string]any {
	if !c.KeepsSnapshots() {
		return nil
	}
	return snap
}

// changesOnly is the refusal to read, compare or restore version n of a
// record whose version keeps no values (schema.ChangesOnly).
func changesOnly(n int64) error {
	return NewConflictError(i18n.M("server.store.changesOnly", "version", n))
}

// CurrentTitle returns the title record id of c has now, in the default
// locale, or "" when it has none or no longer exists: what History,
// Activity and Home show for a version that keeps changes only.
func (s *Store) CurrentTitle(ctx context.Context, c *pannierschema.Collection, id string) string {
	f := c.Field(c.TitleField)
	if f == nil || !f.HasColumn() || !looksLikeUUID(id) {
		return ""
	}
	records, err := s.query(ctx, working(c), db.Table(c.Name).Select("id", f.Name).WhereEq("id", id).Limit(1))
	if err != nil || len(records) == 0 {
		return ""
	}
	v, _ := s.ValueIn(records[0][f.Name], "")
	title, _ := v.(string)
	return title
}

// --- Sequences -------------------------------------------------------------

// SequencesTable holds the counters of sequence fields: one row per
// collection, field and, for a pattern with a year, year.
var SequencesTable = brand.Table("sequences")

// SequencesMigration creates the counters' table.
var SequencesMigration = db.Migration{
	Name: "2026_12_14_000010_create_pannier_sequences_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, SequencesTable, func(table *schema.Blueprint) {
			table.String("name").Length(200).Primary()
			table.BigInteger("value")
			table.Timestamp("updated_at")
		})
	},
}

// nextNumber takes the next number of the counter name, in the write's
// transaction: the row stays locked until the transaction ends, and a
// rollback gives the number back.
func nextNumber(ctx context.Context, name string) (int64, error) {
	if !db.InTransaction(ctx) {
		return 0, errors.New("store: a sequence's number is taken inside the write's transaction")
	}
	var row struct {
		Value int64 `db:"value"`
	}
	sql := "insert into " + SequencesTable + " (name, value, updated_at) values (?, 1, ?)" +
		" on conflict (name) do update set value = " + SequencesTable + ".value + 1, updated_at = excluded.updated_at" +
		" returning value"
	if err := db.SelectOneInto(ctx, &row, sql, name, time.Now().UTC()); err != nil {
		return 0, fmt.Errorf("store: next number of %s: %w", name, err)
	}
	return row.Value, nil
}

// sequenceProblems returns the problems of input that sets a sequence
// field: on a create, any value, unless the create restores a deleted
// record, which keeps its reference; on an update, a value other than the
// stored one.
func sequenceProblems(c *pannierschema.Collection, input map[string]any, values pannierschema.Values, pr prep) i18n.Problems {
	var errs i18n.Problems
	for _, f := range c.SequenceFields() {
		if _, given := input[f.Name]; !given {
			continue
		}
		switch {
		case pr.mode == pannierschema.Create && pr.stored:
		case pr.mode == pannierschema.Create && values[f.Name] == nil:
		case pr.mode == pannierschema.Update && sameValue(values[f.Name], pr.current[f.Name]):
		default:
			errs.Add(f.Name, i18n.M("server.store.sequenceSet", "field", c.FieldLabel(f).InSentence()))
		}
	}
	return errs
}

// actionFieldProblems returns the problems of a person's input that
// changes a field set by actions (schema.SetByActions) or by the
// application's code (schema.SetByCode): through the admin, the REST API
// or an agent, on a create a value other than the field's default, and on
// an update one other than the stored. An action's run, a hook, the
// application's own code, the seed, commands and the copy of a stored
// record (a publish or a restore) may change it. input is checked before
// the hooks run, so a hook may still fill the field in.
func actionFieldProblems(ctx context.Context, c *pannierschema.Collection, input map[string]any, values pannierschema.Values, pr prep) i18n.Problems {
	fields := append(c.ActionFields(), c.CodeFields()...)
	if len(fields) == 0 || pr.stored {
		return nil
	}
	if o, _ := audit.OriginOf(ctx); o.Via != audit.Admin && o.Via != audit.API && o.Via != audit.Agent {
		return nil
	}
	var errs i18n.Problems
	for _, f := range fields {
		if _, given := input[f.Name]; !given {
			continue
		}
		was := f.Default
		if pr.mode == pannierschema.Update {
			was = pr.current[f.Name]
		}
		if sameValue(values[f.Name], was) {
			continue
		}
		key := "server.store.setByActions"
		if f.SetByCode {
			key = "server.store.setByCode"
		}
		errs.Add(f.Name, i18n.M(key, "field", c.FieldLabel(f).InSentence()))
	}
	return errs
}

// fillSequences gives a new record each sequence field's next value. A
// restored record keeps the value it had; one from before the field
// existed gets a new one.
func (s *Store) fillSequences(ctx context.Context, c *pannierschema.Collection, values pannierschema.Values, pr prep) error {
	if pr.mode != pannierschema.Create {
		return nil
	}
	now := time.Now().UTC()
	for _, f := range c.SequenceFields() {
		if v, ok := values[f.Name].(string); ok && v != "" && pr.stored {
			continue
		}
		n, err := nextNumber(ctx, c.SequenceCounter(f, now))
		if err != nil {
			return err
		}
		values[f.Name] = f.SequenceValue(n, now)
	}
	return nil
}

// --- Rules -----------------------------------------------------------------

// RuleError is an error from a collection's CheckFunc rule that the store
// has no response for: anything but Invalid, Deny and Conflict, which pass
// through unchanged. A panic becomes one too. The API answers it as a
// server error.
type RuleError struct {
	// Rule is the rule's name.
	Rule string
	Err  error
}

func (e *RuleError) Error() string {
	return fmt.Sprintf("store: the rule %q failed: %v", e.Rule, e.Err)
}

func (e *RuleError) Unwrap() error { return e.Err }

// checkWriteRules runs c's rules on a write that passed validation, the
// BeforeWrite hooks and the database checks, in its transaction. values
// are the validated values; for an update they hold the fields the input
// named.
func (s *Store) checkWriteRules(ctx context.Context, p access.Principal, c *pannierschema.Collection, values pannierschema.Values, pr prep) error {
	if len(c.Rules) == 0 {
		return nil
	}
	row := pannierschema.Row{Collection: c, Mode: pr.mode, ID: pr.id, Values: pannierschema.Values{}}
	if pr.mode == pannierschema.Update && pr.current != nil {
		row.Previous = pannierschema.Values{}
		for _, f := range c.Fields {
			if v, ok := pr.current[f.Name]; ok {
				row.Previous[f.Name] = v
				row.Values[f.Name] = v
			}
		}
	}
	maps.Copy(row.Values, values)
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if row.Previous == nil || !sameValue(values[name], row.Previous[name]) {
			if row.Previous == nil && values[name] == nil {
				continue
			}
			row.Changed = append(row.Changed, name)
		}
	}
	for _, r := range c.Rules {
		if o := r.Overlap(); o != nil {
			if pr.mode == pannierschema.Update && !slices.ContainsFunc(o.Fields(), func(name string) bool { return slices.Contains(row.Changed, name) }) {
				continue
			}
			if err := s.checkOverlap(ctx, p, c, o, row); err != nil {
				return err
			}
			continue
		}
		if err := runRule(ctx, r, row); err != nil {
			return err
		}
	}
	return nil
}

// runRule calls a CheckFunc rule, turning a panic or an error the store
// has no response for into a RuleError.
func runRule(ctx context.Context, r pannierschema.WriteRule, row pannierschema.Row) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = &RuleError{Rule: r.Name(), Err: fmt.Errorf("panic: %v", p)}
		}
	}()
	err = r.Func()(ctx, row)
	var (
		invalidErr *InvalidError
		denied     *DeniedError
		conflict   *ConflictError
	)
	if err == nil || errors.As(err, &invalidErr) || errors.As(err, &denied) || errors.As(err, &conflict) || errors.Is(err, ErrHookDepth) {
		return err
	}
	return &RuleError{Rule: r.Name(), Err: err}
}

// checkOverlap refuses a write that gives row a range overlapping another
// record's with the same group value. It locks the group first: the
// related record's row, or for a plain value an advisory lock on
// PostgreSQL; SQLite runs one writer at a time already. The refusal names
// the other record, its range and the group only when p may read them;
// otherwise it says the group is taken.
func (s *Store) checkOverlap(ctx context.Context, p access.Principal, c *pannierschema.Collection, o *pannierschema.Overlap, row pannierschema.Row) error {
	group, start, end := row.Values[o.Group], row.Values[o.Start], row.Values[o.End]
	if group == nil || start == nil || end == nil {
		return nil
	}
	if o.Unless != nil && o.Unless.Holds(c.Fields, row.Values, nil, nil) {
		return nil
	}
	startField, endField := c.Field(o.Start), c.Field(o.End)
	if compareRange(endField, end, start) <= 0 {
		return invalidField(o.End, i18n.M("server.rules.rangeOrder",
			"end", c.FieldLabel(endField), "start", c.FieldLabel(startField).InSentence()))
	}
	if err := s.lockGroup(ctx, c, o, group); err != nil {
		return err
	}
	t := filterTable{src: working(c)}
	q := db.Table(c.Name)
	for _, cond := range []struct {
		field, op string
		value     any
	}{{o.Group, "eq", group}, {o.Start, "lt", end}, {o.End, "gt", start}} {
		raw, err := ruleRaw("eq", cond.value)
		if err != nil {
			return err
		}
		next, problem := condition(t, q, cond.field, cond.op, raw)
		if problem != "" {
			return fmt.Errorf("store: rule %s: %s", o.Group, problem)
		}
		q = next
	}
	if row.ID != "" {
		q = q.WhereNe("id", row.ID)
	}
	if o.Unless != nil {
		next, err := compileApp(q, "id", working(c), pannierschema.Not(o.Unless), "", 0)
		if err != nil {
			return fmt.Errorf("store: rule %s: %w", o.Group, err)
		}
		q = next
	}
	others, err := s.query(ctx, working(c), q.Select("id").OrderBy(o.Start).Limit(1))
	if err != nil {
		return err
	}
	if len(others) == 0 {
		// Dates blocked by a calendar the lane imports are in the way as
		// a record would be.
		return s.checkBlocks(ctx, p, c, o, group, start, end)
	}
	otherID, _ := others[0]["id"].(string)
	if msg, ok := s.overlapNamed(ctx, p, c, o, otherID, group); ok {
		return invalidField(o.Start, msg)
	}
	return invalidField(o.Start, i18n.M("server.rules.overlapHidden", "group", c.FieldLabel(c.Field(o.Group))))
}

// overlapNamed is the refusal that names the record in the way, its range
// and the group, read as p with its field rules; false when p may not read
// one of them.
func (s *Store) overlapNamed(ctx context.Context, p access.Principal, c *pannierschema.Collection, o *pannierschema.Overlap, id string, group any) (i18n.Message, bool) {
	fields := []string{o.Start, o.End}
	if c.TitleField != "" {
		fields = append(fields, c.TitleField)
	}
	other, err := s.Get(ctx, p, c.Name, id, ReadOptions{Draft: c.Drafts, Fields: fields})
	if err != nil {
		return i18n.Message{}, false
	}
	title, _ := other["id"].(string)
	if c.TitleField != "" {
		title, _ = other[c.TitleField].(string)
	}
	start, end := other[o.Start], other[o.End]
	if title == "" || start == nil || end == nil {
		return i18n.Message{}, false
	}
	groupName, ok := s.groupTitle(ctx, p, c, o, group)
	if !ok {
		return i18n.Message{}, false
	}
	return i18n.M("server.rules.overlap", "group", groupName, "start", rangeParam(c.Field(o.Start), start), "end", rangeParam(c.Field(o.End), end), "record", title), true
}

// rangeParam is a NoOverlap range's bound as a message parameter: a date
// or date-time as an i18n.Date, which the admin writes in the reader's
// locale, and anything else as rangeText writes it.
func rangeParam(f *pannierschema.Field, v any) any {
	if f != nil && (f.Kind == pannierschema.KindDate || f.Kind == pannierschema.KindDateTime) {
		return i18n.Date(rangeText(v))
	}
	return rangeText(v)
}

// lockGroup locks the group of a NoOverlap rule until the transaction
// ends, so two writes to the same group check one after the other.
func (s *Store) lockGroup(ctx context.Context, c *pannierschema.Collection, o *pannierschema.Overlap, group any) error {
	f := c.Field(o.Group)
	if f.Kind == pannierschema.KindRelation {
		var rows []struct {
			ID string `db:"id"`
		}
		return db.Table(f.Target).Select("id").WhereEq("id", group).LockForUpdate().GetInto(ctx, &rows)
	}
	if db.From(ctx).Dialect() != db.Postgres {
		return nil
	}
	key := fmt.Sprintf("%s.%s.%v", c.Name, o.Group, group)
	_, err := db.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended(?, 0))", key)
	return err
}

// groupTitle names a NoOverlap rule's group value in its refusal: the
// related record's title as p reads it, or the value. False when p may not
// read the related record or its title.
func (s *Store) groupTitle(ctx context.Context, p access.Principal, c *pannierschema.Collection, o *pannierschema.Overlap, group any) (string, bool) {
	f := c.Field(o.Group)
	if f.Kind != pannierschema.KindRelation {
		return rangeText(group), true
	}
	target := s.reg.Collection(f.Target)
	id, _ := group.(string)
	if target == nil || id == "" {
		return "", false
	}
	var fields []string
	if target.TitleField != "" {
		fields = []string{target.TitleField}
	}
	record, err := s.Get(ctx, p, target.Name, id, ReadOptions{Draft: target.Drafts, Fields: fields})
	if err != nil {
		return "", false
	}
	if target.TitleField == "" {
		return id, true
	}
	title, ok := record[target.TitleField].(string)
	return title, ok && title != ""
}

// compareRange compares two values of a range's field: dates and times as
// their text in UTC, which sorts as they do, numbers as numbers.
func compareRange(f *pannierschema.Field, a, b any) int {
	if f.Kind == pannierschema.KindInteger {
		x, _ := asInt(a)
		y, _ := asInt(b)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	x, y := rangeText(a), rangeText(b)
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

// rangeText writes a range's value, or a group's plain value, as text.
func rangeText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// LockRecord locks a record of collection until the caller's transaction
// ends, so two transactions that read it and then decide on what they read
// (an action's When) run one after the other: the working copy's row, FOR
// UPDATE on PostgreSQL; SQLite runs one writer at a time already. A record
// that does not exist locks nothing.
func (s *Store) LockRecord(ctx context.Context, collection, id string) error {
	c := s.reg.Collection(collection)
	if c == nil || !looksLikeUUID(id) {
		return ErrNotFound
	}
	var rows []struct {
		ID string `db:"id"`
	}
	return db.Table(c.Name).Select("id").WhereEq("id", id).LockForUpdate().GetInto(ctx, &rows)
}
