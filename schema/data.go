package schema

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Data collections, history modes, write rules and sequences (ADR 0050,
// section 1; docs/applications.md). They are general building blocks: a
// booking, an order and an enquiry are all data collections, and any
// collection without drafts may have rules and sequences.

// CollectionKind says what a collection holds: content (the default) or
// data.
type CollectionKind string

const (
	// Content is the default kind: records that are pages or parts of
	// pages, with drafts, SEO, trees and the publishing tools on offer.
	Content CollectionKind = ""
	// Data marks records that are not content, such as bookings, orders
	// or enquiries. The boot check refuses Drafts, SEO, SiteSEO, Tree and
	// Single with it, and with them review workflows, releases, publish
	// schedules, live preview and comments; History defaults to
	// ChangesOnly. The REST API, the local API, OpenAPI, TypeScript,
	// webhooks, field rules and own grants work as for any collection.
	Data CollectionKind = "data"
)

// HistoryMode says what each version of a collection's records keeps.
type HistoryMode string

const (
	// FullHistory keeps a snapshot of the record with each version, so an
	// earlier version can be read, compared and restored. It is the
	// default for content.
	FullHistory HistoryMode = "full"
	// ChangesOnly keeps who changed the record, when, how, and the names
	// of the fields that changed, but not their values: the version's
	// snapshot is nil. Earlier versions cannot be read, compared or
	// restored. It is the default for data, whose records often hold
	// personal data that should not be copied into history for ever.
	ChangesOnly HistoryMode = "changes"
)

// IsData reports whether the collection holds data (Kind: Data).
func (c *Collection) IsData() bool { return c.Kind == Data }

// HistoryKept returns the collection's history mode: History, or the
// default of its kind.
func (c *Collection) HistoryKept() HistoryMode {
	if c.History != "" {
		return c.History
	}
	if c.IsData() {
		return ChangesOnly
	}
	return FullHistory
}

// KeepsSnapshots reports whether versions of the collection's records hold
// the record's values (FullHistory).
func (c *Collection) KeepsSnapshots() bool { return c.HistoryKept() == FullHistory }

// checkKind reports the first problem with Kind and History. It runs
// before Pannier adds the fields of SEO and Tree.
func (c *Collection) checkKind() error {
	switch c.Kind {
	case Content, Data:
	default:
		return fmt.Errorf("collection %q: unknown Kind %q; use schema.Content or schema.Data", c.Name, c.Kind)
	}
	switch c.History {
	case "", FullHistory, ChangesOnly:
	default:
		return fmt.Errorf("collection %q: unknown History %q; use schema.FullHistory or schema.ChangesOnly", c.Name, c.History)
	}
	if c.IsData() {
		refused := []struct {
			set  bool
			what string
		}{
			{c.Drafts, "Drafts"},
			{c.SEO != nil, "SEO"},
			{c.SiteSEO != nil, "SiteSEO"},
			{c.Tree, "Tree"},
			{c.Single, "Single"},
		}
		for _, r := range refused {
			if r.set {
				return fmt.Errorf("collection %q: a data collection (Kind: schema.Data) holds records that are not content, so it cannot have %s", c.Name, r.what)
			}
		}
	}
	if c.Drafts && c.History == ChangesOnly {
		return fmt.Errorf("collection %q: a collection with drafts publishes, schedules and releases earlier versions whole, so its History cannot be schema.ChangesOnly", c.Name)
	}
	return nil
}

// --- Write rules ---------------------------------------------------------------

// WriteRule is a rule a collection's writes must keep, checked by the
// store in the write's transaction, after the BeforeWrite hooks and the
// database checks, on every create, update and restore, for every caller
// (ADR 0050). Make one with NoOverlap or CheckFunc and list it in
// Collection.Rules.
type WriteRule struct {
	name    string
	overlap *Overlap
	check   func(ctx context.Context, row Row) error
}

// Overlap is a NoOverlap rule's description.
type Overlap struct {
	// Group names the field whose equal values may not overlap, such as a
	// booking's room: a relation or a field that holds one plain value.
	Group string
	// Start and End name the fields of the range [Start, End): dates,
	// times or whole numbers, both of one kind. A range ends before End,
	// so a stay from the 12th to the 15th and one from the 15th to the
	// 17th do not overlap.
	Start, End string
	// Unless leaves out the records it holds for, such as cancelled
	// bookings, from the check, and the record written too when it holds
	// for that.
	Unless *Rule
}

// OverlapOption changes a NoOverlap rule.
type OverlapOption func(*Overlap)

// Unless leaves the records for which rule holds out of a NoOverlap
// rule's check:
//
//	schema.NoOverlap("room", "check_in", "check_out",
//		schema.Unless(schema.Eq("status", "cancelled")))
func Unless(rule *Rule) OverlapOption { return func(o *Overlap) { o.Unless = rule } }

// NoOverlap refuses a write that would give two records with the same
// group value overlapping [start, end) ranges. The store locks the group
// (the related record's row, or on PostgreSQL an advisory lock for a
// plain value) before it looks for an overlap, so two writes at the same
// moment cannot both pass. A refusal is a field error on start that names
// the record in the way. It also refuses a range whose end is not after
// its start, as a field error on end.
func NoOverlap(group, start, end string, options ...OverlapOption) WriteRule {
	o := &Overlap{Group: group, Start: start, End: end}
	for _, option := range options {
		option(o)
	}
	return WriteRule{name: fmt.Sprintf("no overlap of %s to %s per %s", start, end, group), overlap: o}
}

// CheckFunc returns a rule that runs check in the write's transaction, at
// the same point as NoOverlap: queries made with its ctx join the
// transaction, and see the database checks done. Return
// store.Invalid(field, message) for a field error, store.Conflict for a
// clash with other records, store.Deny for a refusal; any other error
// stops the write as a server error. name says which rule this is in
// errors and in pannier:doctor.
//
//	schema.CheckFunc("guests fit the room", func(ctx context.Context, row schema.Row) error { … })
func CheckFunc(name string, check func(ctx context.Context, row Row) error) WriteRule {
	return WriteRule{name: name, check: check}
}

// Name says which rule this is.
func (r WriteRule) Name() string { return r.name }

// Overlap returns the rule's description when it is a NoOverlap rule, or
// nil.
func (r WriteRule) Overlap() *Overlap { return r.overlap }

// Func returns the function of a CheckFunc rule, or nil.
func (r WriteRule) Func() func(ctx context.Context, row Row) error { return r.check }

// Row is a write a CheckFunc rule checks.
type Row struct {
	// Collection is the collection written.
	Collection *Collection
	// Mode is Create or Update; a restore is one of them.
	Mode Mode
	// ID is the record's ID, or empty for a create.
	ID string
	// Values are the record's field values as they will be: for an
	// update, the stored values with the change applied.
	Values Values
	// Previous are the stored values before an update, or nil for a
	// create.
	Previous Values
	// Changed names the fields whose values the write changes.
	Changed []string
}

// Fields returns the names of the fields a rule reads, for the store to
// know whether an update touches them: a NoOverlap rule's fields, or nil
// for a CheckFunc, which runs on every write.
func (o *Overlap) Fields() []string {
	names := []string{o.Group, o.Start, o.End}
	if o.Unless != nil {
		names = append(names, o.Unless.names()...)
	}
	return names
}

// checkWriteRules reports the first problem with Rules. It runs after the
// fields are checked.
func (c *Collection) checkWriteRules() error {
	if len(c.Rules) > 0 && c.Drafts {
		return fmt.Errorf("collection %q: rules check records as they are saved, and a collection with drafts saves working copies the site does not show yet; Rules need a collection without Drafts", c.Name)
	}
	names := map[string]bool{}
	for i, r := range c.Rules {
		where := fmt.Sprintf("collection %q, rule %d", c.Name, i+1)
		switch {
		case r.overlap == nil && r.check == nil:
			return fmt.Errorf("%s: make rules with schema.NoOverlap or schema.CheckFunc", where)
		case strings.TrimSpace(r.name) == "":
			return fmt.Errorf("%s: a rule needs a name", where)
		case names[r.name]:
			return fmt.Errorf("%s: two rules are called %q", where, r.name)
		}
		names[r.name] = true
		if r.overlap != nil {
			if err := c.checkOverlap(r.overlap, where); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkOverlap checks a NoOverlap rule's fields.
func (c *Collection) checkOverlap(o *Overlap, where string) error {
	field := func(role, name string) (*Field, error) {
		f := c.Field(name)
		switch {
		case f == nil:
			return nil, fmt.Errorf("%s: its %s %q is not a field of the collection", where, role, name)
		case f.Localized:
			return nil, fmt.Errorf("%s: its %s %q is localized; a range and its group hold one value for every locale", where, role, name)
		case f.When != nil:
			return nil, fmt.Errorf("%s: its %s %q has a When rule; a range and its group are always shown", where, role, name)
		}
		return f, nil
	}
	group, err := field("group", o.Group)
	if err != nil {
		return err
	}
	switch group.Kind {
	case KindRelation, KindText, KindSelect, KindInteger, KindSlug, KindEmail:
	default:
		return fmt.Errorf("%s: its group %q is a %s field; use a relation or a field that holds one plain value", where, o.Group, group.Kind)
	}
	start, err := field("start", o.Start)
	if err != nil {
		return err
	}
	end, err := field("end", o.End)
	if err != nil {
		return err
	}
	if o.Start == o.End || o.Group == o.Start || o.Group == o.End {
		return fmt.Errorf("%s: its group, start and end must be three different fields", where)
	}
	if !slices.Contains([]Kind{KindDate, KindDateTime, KindInteger}, start.Kind) || start.Kind != end.Kind {
		return fmt.Errorf("%s: its start %q and end %q must both be date, both date and time, or both whole number fields", where, o.Start, o.End)
	}
	if o.Unless != nil {
		if err := checkRule(o.Unless, nil, c.Fields, nil, 0); err != nil {
			return fmt.Errorf("%s: Unless: %w", where, err)
		}
	}
	return nil
}

// --- Sequences -----------------------------------------------------------------

// Sequence returns a read-only text field that Pannier fills on create with
// the next number of a counter, written with pattern, such as references
// that guests, staff and payment providers quote:
//
//	schema.Sequence("reference", "BK-{yyyy}-{n:4}") // BK-2026-0001, BK-2026-0002 …
//
// The pattern holds {n} (the number) or {n:W} (padded with zeros to W
// digits), once, and may hold {yyyy} or {yy}, the year the record is
// created in (UTC); the counter then starts again at 1 each year. The
// counter is a row of pannier_sequences locked in the write's transaction,
// so two writes at the same moment never get the same number; a write
// that fails gives its number back, and a deleted record keeps its own, so
// numbers may have gaps. The field is unique. Input that sets it is
// refused; a restore of a deleted record keeps the reference it had.
func Sequence(name, pattern string, options ...Option) *Field {
	f := newField(name, KindText, options)
	f.Sequence = pattern
	f.Unique = true
	return f
}

// sequenceToken finds the placeholders of a sequence pattern.
var sequenceToken = regexp.MustCompile(`\{[^{}]*\}`)

// checkSequence checks a sequence field.
func (c *Collection) checkSequence(f *Field, where string, depth int) error {
	switch {
	case depth > 0:
		return fmt.Errorf("%s: a sequence numbers a collection's records, so it cannot be a sub-field", where)
	case f.Kind != KindText:
		return fmt.Errorf("%s: make a sequence with schema.Sequence", where)
	case c.Single:
		return fmt.Errorf("%s: a sequence numbers the records of a collection that holds many, not a single collection", where)
	case c.Drafts:
		return fmt.Errorf("%s: a sequence numbers records as they are created, which needs a collection without drafts", where)
	case f.Localized:
		return fmt.Errorf("%s: a sequence holds one value for every locale, so it cannot be localized", where)
	case f.Default != nil:
		return fmt.Errorf("%s: Pannier fills a sequence, so it cannot have a default", where)
	case f.When != nil || f.RequiredWhen != nil:
		return fmt.Errorf("%s: Pannier fills a sequence on every create, so it cannot have a rule", where)
	case !f.Unique:
		return fmt.Errorf("%s: a sequence is unique", where)
	}
	numbers := 0
	for _, token := range sequenceToken.FindAllString(f.Sequence, -1) {
		switch inner := token[1 : len(token)-1]; {
		case inner == "yyyy" || inner == "yy":
		case inner == "n":
			numbers++
		case strings.HasPrefix(inner, "n:"):
			w, err := strconv.Atoi(inner[2:])
			if err != nil || w < 1 || w > 12 {
				return fmt.Errorf("%s: sequence placeholder %s pads to 1 to 12 digits", where, token)
			}
			numbers++
		default:
			return fmt.Errorf("%s: sequence placeholder %s is not {n}, {n:W}, {yyyy} or {yy}", where, token)
		}
	}
	rest := sequenceToken.ReplaceAllString(f.Sequence, "")
	if strings.ContainsAny(rest, "{}") {
		return fmt.Errorf("%s: sequence pattern %q has a brace outside a placeholder", where, f.Sequence)
	}
	if numbers != 1 {
		return fmt.Errorf("%s: sequence pattern %q must hold {n} or {n:W} once", where, f.Sequence)
	}
	if strings.TrimSpace(f.Sequence) != f.Sequence {
		return fmt.Errorf("%s: sequence pattern %q has spaces around it", where, f.Sequence)
	}
	return nil
}

// SequenceCounter returns the name of the counter that numbers f's
// values for a record created at t: the collection's and field's names,
// and the year when the pattern holds one.
func (c *Collection) SequenceCounter(f *Field, t time.Time) string {
	name := c.Name + "." + f.Name
	if strings.Contains(f.Sequence, "{yyyy}") || strings.Contains(f.Sequence, "{yy}") {
		name += "." + strconv.Itoa(t.UTC().Year())
	}
	return name
}

// SequenceValue writes number n of a sequence field for a record created
// at t.
func (f *Field) SequenceValue(n int64, t time.Time) string {
	year := strconv.Itoa(t.UTC().Year())
	return sequenceToken.ReplaceAllStringFunc(f.Sequence, func(token string) string {
		switch inner := token[1 : len(token)-1]; inner {
		case "yyyy":
			return year
		case "yy":
			return year[len(year)-2:]
		case "n":
			return strconv.FormatInt(n, 10)
		default:
			w, _ := strconv.Atoi(strings.TrimPrefix(inner, "n:"))
			return fmt.Sprintf("%0*d", w, n)
		}
	})
}

// SequenceFields returns the collection's sequence fields.
func (c *Collection) SequenceFields() []*Field {
	var out []*Field
	for _, f := range c.Fields {
		if f.Sequence != "" {
			out = append(out, f)
		}
	}
	return out
}

// --- Fields set by actions, values used in code ----------------------------------

// checkOwnership checks SetByActions, SetByCode and UsedInCode: on a
// collection's own field; set by actions, not a sequence (Pannier fills
// that), in a collection of records, and with a Default when required,
// which a new record takes; set by code, not a sequence nor set by actions
// too, and with a Default when required; used in code, a text or slug
// field.
func (c *Collection) checkOwnership(f *Field, where string, depth int) error {
	if f.SetByActions {
		switch {
		case depth > 0:
			return fmt.Errorf("%s: SetByActions applies to a collection's own fields, not to a sub-field", where)
		case c.Single:
			return fmt.Errorf("%s: SetByActions needs a collection of records; record actions are not on a single", where)
		case f.Sequence != "":
			return fmt.Errorf("%s: a sequence is filled in by Pannier, so SetByActions does not apply", where)
		case f.Required && f.Default == nil:
			return fmt.Errorf("%s: a required field set by actions needs a Default, which a new record takes", where)
		}
	}
	if f.SetByCode {
		switch {
		case depth > 0:
			return fmt.Errorf("%s: SetByCode applies to a collection's own fields, not to a sub-field", where)
		case f.Sequence != "":
			return fmt.Errorf("%s: a sequence is filled in by Pannier, so SetByCode does not apply", where)
		case f.SetByActions:
			return fmt.Errorf("%s: a field is set by actions or by code, not both", where)
		case f.Required && f.Default == nil:
			return fmt.Errorf("%s: a required field set by code needs a Default, which a person's new record takes", where)
		}
	}
	if f.UsedInCode {
		switch {
		case depth > 0:
			return fmt.Errorf("%s: UsedInCode applies to a collection's own fields, not to a sub-field", where)
		case f.Kind != KindText && f.Kind != KindSlug:
			return fmt.Errorf("%s: UsedInCode applies to text and slug fields, not to %s fields", where, f.Kind)
		}
	}
	return nil
}

// CodeFields lists the fields of c that the application's code sets
// (SetByCode).
func (c *Collection) CodeFields() []*Field {
	var out []*Field
	for _, f := range c.Fields {
		if f.SetByCode {
			out = append(out, f)
		}
	}
	return out
}

// ActionFields lists the fields of c that its record actions set
// (SetByActions).
func (c *Collection) ActionFields() []*Field {
	var out []*Field
	for _, f := range c.Fields {
		if f.SetByActions {
			out = append(out, f)
		}
	}
	return out
}
