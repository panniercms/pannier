package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Risk says how dangerous a migration step is.
type Risk int

const (
	// Safe steps only add things: a new table or a new nullable column.
	Safe Risk = iota
	// Risky steps keep data but can fail, such as a unique index on a
	// column that already holds duplicates.
	Risky
	// Destructive steps delete data, such as dropping a column.
	Destructive
	// Refused steps are changes Pannier does not make, such as a text field
	// that became a relation. A plan that holds one cannot be applied; the
	// step's summary says what to do instead.
	Refused
)

func (r Risk) String() string {
	return [...]string{"safe", "risky", "destructive", "refused"}[r]
}

// Step is one change the plan makes to the database.
type Step struct {
	Risk Risk
	// Summary describes the step in a sentence, such as "Add column
	// articles.subtitle (text)".
	Summary string
	apply   func(ctx context.Context) error
}

// Plan lists the steps that bring the database in line with the models.
//
// Pannier never guesses at renames. A field whose name changed must say so
// with schema.RenamedFrom, otherwise the plan drops the old column and adds
// an empty new one, and marks the drop as destructive.
type Plan struct {
	Steps []Step
	// Collections names the collections the plan adds, changes and no
	// longer finds, for the schema.applied webhook event (ADR 0045).
	Collections PlanCollections
}

// PlanCollections names collections by what a plan does to them, each list
// sorted. Removed are collections whose shapes the planner recorded and
// that are no longer declared; their tables stay.
type PlanCollections struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
}

// Empty reports whether the database already matches the models.
func (p Plan) Empty() bool { return len(p.Steps) == 0 }

// Destructive reports whether any step deletes data.
func (p Plan) Destructive() bool {
	return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Risk == Destructive })
}

// Refused reports whether any step is a change Pannier does not make.
func (p Plan) Refused() bool {
	return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Risk == Refused })
}

// String lists the steps, one per line, each starting with its risk.
func (p Plan) String() string {
	if p.Empty() {
		return "Nothing to migrate: the database matches the models.\n"
	}
	var b strings.Builder
	for _, s := range p.Steps {
		fmt.Fprintf(&b, "[%s] %s\n", s.Risk, s.Summary)
	}
	return b.String()
}

// ErrDestructive is returned by Apply when the plan would delete data and
// the caller did not allow it.
var ErrDestructive = fmt.Errorf("store: the plan deletes data; review it and allow destructive steps to apply it")

// Apply runs every step in one transaction. It refuses a plan that holds a
// refused step (ErrRefused), and a destructive plan unless allowDestructive
// is true (ErrDestructive).
//
// Foreign key checks are off while the steps run: SQLite rebuilds a table
// to drop or change a column, which it cannot do while a link table refers
// to it and the checks are on. Laravel Go checks every reference again
// before the transaction commits, and refuses a change that leaves a
// broken link, so a plan never does.
func (p Plan) Apply(ctx context.Context, allowDestructive bool) error {
	if p.Refused() {
		return ErrRefused
	}
	if p.Destructive() && !allowDestructive {
		return ErrDestructive
	}
	return schema.WithoutForeignKeyConstraints(ctx, func(ctx context.Context) error {
		for _, s := range p.Steps {
			if err := s.apply(ctx); err != nil {
				return fmt.Errorf("store: %s: %w", s.Summary, err)
			}
		}
		return nil
	})
}

// PlanMigration compares the models with the database and returns the steps
// needed to make the database match. It only reads the database.
//
// It detects new tables, new, renamed and removed columns, added or
// removed unique or declared field indexes and missing list indexes. It compares field
// kinds and settings with the shapes it recorded at the last migration:
// widenings are safe, conversions count the stored values they would clear,
// and changes with no sensible mapping are refused (see kinds_plan.go).
//
// A collection with drafts has a second table, its published table, and
// published link tables, kept in step with the first. Turning drafts on for
// a collection that has records publishes every one of them as it is,
// since all of them were live (a risky step). Turning drafts off drops the
// published tables, which makes every working copy live, drafts included
// (a destructive step that counts them).
//
// Groups and blocks (ADR 0025) are a JSON column each. The planner compares
// their item shapes with those it recorded when it last applied a plan:
// a sub-field or block type with RenamedFrom becomes a risky step that
// rewrites the stored items, and one that was removed a destructive step
// that strips it. Steps that move such items also update the index of
// references inside them, and a last step records the new shapes.
func PlanMigration(ctx context.Context, reg *pannierschema.Registry) (Plan, error) {
	// A collection whose tables would take one of Laravel Go's would take
	// that table for its own and drop its columns: the plan is refused
	// whole (FrameworkTable).
	if refused := frameworkSteps(ctx, reg); len(refused) > 0 {
		return Plan{Steps: refused}, nil
	}
	tables, err := schema.Tables(ctx)
	if err != nil {
		return Plan{}, err
	}
	tables = withoutFrameworkTables(ctx, tables)
	have := map[string]bool{}
	for _, t := range tables {
		have[t.Name] = true
	}
	recorded, canRecord, err := recordedShapes(ctx)
	if err != nil {
		return Plan{}, err
	}
	oldDefault, err := recordedLocales(ctx)
	if err != nil {
		return Plan{}, err
	}
	var plan Plan
	// Steps that copy or drop published tables come last, after the link
	// tables they fill or that point at them. The index of references
	// inside items is rebuilt after them.
	var last, rebuild []Step
	changed := map[string]bool{}
	added := map[string]bool{}
	for _, c := range reg.Collections() {
		before, lastBefore := len(plan.Steps), len(last)
		if !have[c.Name] {
			added[c.Name] = true
		}
		// touched says a step moves or removes stored values, so the index
		// of references inside items may need updating.
		touched := false
		var listIndexes []Step
		for _, src := range copiesOf(c) {
			// The locales table (ADR 0029) after the table it points at.
			side, err := sideSteps(ctx, reg, src, recorded[c.Name], have, oldDefault)
			if err != nil {
				return Plan{}, err
			}
			for _, st := range side {
				touched = touched || st.Risk != Safe
			}
			if !have[src.table] {
				plan.Steps = append(plan.Steps, createTable(src))
				for _, f := range c.Fields {
					if needsFieldIndex(f) {
						listIndexes = append(listIndexes, addFieldIndex(src.table, f.Name))
					}
				}
				plan.Steps = append(plan.Steps, side...)
				continue
			}
			steps, indexes, err := alterTable(ctx, src, recorded[c.Name])
			if err != nil {
				return Plan{}, err
			}
			listIndexes = append(listIndexes, indexes...)
			for _, st := range steps {
				touched = touched || st.Risk != Safe
			}
			plan.Steps = append(plan.Steps, steps...)
			plan.Steps = append(plan.Steps, side...)
		}
		steps, err := listSteps(ctx, c, recorded[c.Name])
		if err != nil {
			return Plan{}, err
		}
		touched = touched || len(steps) > 0
		plan.Steps = append(plan.Steps, steps...)
		pub := pannierschema.PublishedTable(c)
		switch {
		case c.Drafts && have[c.Name] && !have[pub]:
			step, err := publishExisting(ctx, c)
			if err != nil {
				return Plan{}, err
			}
			last = append(last, step)
			touched = true
		case !c.Drafts && have[pub] && !isLinkTable(c, pub):
			step, err := dropPublished(ctx, c, tables)
			if err != nil {
				return Plan{}, err
			}
			last = append(last, step)
			touched = true
		}
		if have[PathsTable] {
			step, err := pathsStep(ctx, reg, c, touched || len(plan.Steps) > before, have)
			if err != nil {
				return Plan{}, err
			}
			if step != nil {
				rebuild = append(rebuild, *step)
			}
		}
		if touched && have[ReferencesTable] {
			indexed := hasItemRefs(c)
			if !indexed {
				if indexed, err = db.Table(ReferencesTable).WhereEq("collection", c.Name).Exists(ctx); err != nil {
					return Plan{}, err
				}
			}
			if indexed {
				rebuild = append(rebuild, rebuildStep(c))
			}
		}
		// Adding indexes alone leaves page paths and references intact.
		plan.Steps = append(plan.Steps, listIndexes...)
		if len(plan.Steps) > before || len(last) > lastBefore {
			changed[c.Name] = true
		}
	}
	// Link tables come after the collections' tables: their foreign keys
	// need both collections' tables.
	steps, err := linkSteps(reg, tables, recorded)
	if err != nil {
		return Plan{}, err
	}
	plan.Steps = append(plan.Steps, steps...)
	// The media library's alt text and captions per locale (ADR 0055).
	media, err := mediaLocaleSteps(ctx, reg, have, oldDefault)
	if err != nil {
		return Plan{}, err
	}
	plan.Steps = append(plan.Steps, media...)
	// Relations that became many-to-many fill their new link tables, before
	// turning drafts on copies the links to the published ones.
	for _, c := range reg.Collections() {
		steps, err := manySteps(ctx, c, recorded[c.Name], have)
		if err != nil {
			return Plan{}, err
		}
		plan.Steps = append(plan.Steps, steps...)
	}
	plan.Steps = append(plan.Steps, last...)
	plan.Steps = append(plan.Steps, rebuild...)
	// Without the planner's table (a dry run before Pannier's own
	// migrations) there is nowhere to record; the real run creates it first.
	declared := declaredShapes(reg)
	// The release tables (ADR 0031) follow the collections' columns; they
	// hold copies of pinned versions, so they are rebuilt rather than
	// converted.
	releases, err := releaseSteps(ctx, reg, have, recorded)
	if err != nil {
		return Plan{}, err
	}
	plan.Steps = append(plan.Steps, releases...)
	if names := changedShapes(declared, recorded); canRecord && len(names) > 0 {
		plan.Steps = append(plan.Steps, recordShapes(declared, names))
		for _, name := range names {
			collection, _, _ := strings.Cut(name, ".")
			if _, ok := declared[collection]; ok {
				changed[collection] = true
			}
		}
	}
	for name := range recorded {
		if _, ok := declared[name]; !ok && canRecord && len(recorded[name]) > 0 {
			plan.Collections.Removed = append(plan.Collections.Removed, name)
		}
	}
	for name := range changed {
		if !added[name] {
			plan.Collections.Changed = append(plan.Collections.Changed, name)
		}
	}
	for name := range added {
		plan.Collections.Added = append(plan.Collections.Added, name)
	}
	slices.Sort(plan.Collections.Added)
	slices.Sort(plan.Collections.Changed)
	slices.Sort(plan.Collections.Removed)
	if def := reg.DefaultLocale(); canRecord && def != "" && def != oldDefault {
		plan.Steps = append(plan.Steps, recordLocalesStep(def))
	}
	return plan, nil
}

// frameworkSteps returns a refused step for each collection whose tables
// would take one of Laravel Go's (FrameworkTable).
func frameworkSteps(ctx context.Context, reg *pannierschema.Registry) []Step {
	var out []Step
	for _, e := range collisions(reg, FrameworkTablesOf(ctx)) {
		out = append(out, Step{Risk: Refused, Summary: e.Error()})
	}
	return out
}

// isLinkTable reports whether table is the link table of one of c's fields.
func isLinkTable(c *pannierschema.Collection, table string) bool {
	for _, f := range c.Fields {
		if !f.HasColumn() && pannierschema.LinkTable(c, f) == table {
			return true
		}
	}
	return false
}

// isPublishedTable reports whether table is c's published table or one of
// its published link tables, as a collection with drafts names them.
func isPublishedTable(c *pannierschema.Collection, table string) bool {
	pub := pannierschema.PublishedTable(c)
	return (table == pub || strings.HasPrefix(table, pub+"__")) && !isLinkTable(c, table)
}

// linkSteps creates, renames and drops the link tables of many-to-many
// fields, the published ones included.
func linkSteps(reg *pannierschema.Registry, tables []db.TableInfo, recorded fieldShapes) ([]Step, error) {
	have := map[string]bool{}
	for _, t := range tables {
		have[t.Name] = true
	}
	var steps []Step
	for _, c := range reg.Collections() {
		kept := map[string]bool{}
		for _, src := range copiesOf(c) {
			for _, f := range c.Fields {
				if f.HasColumn() {
					continue
				}
				table := src.link(f)
				kept[table] = true
				if have[table] {
					continue
				}
				old := ""
				if f.RenamedFrom != "" {
					old = src.table + "__" + f.RenamedFrom
				}
				if old != "" && have[old] {
					kept[old] = true
					steps = append(steps, Step{
						Risk:    Risky,
						Summary: fmt.Sprintf("Rename link table %s to %s", old, table),
						apply:   func(ctx context.Context) error { return schema.Rename(ctx, old, table) },
					})
					continue
				}
				steps = append(steps, createLinkTable(src, f))
			}
			// A localized many-to-many field's links in other locales.
			for _, f := range localizedLinks(c) {
				table := src.sideLink(f)
				kept[table] = true
				if !have[table] {
					steps = append(steps, createSideLinkTable(src, f))
				}
			}
		}
		for _, t := range tables {
			if !strings.HasPrefix(t.Name, c.Name+"__") || kept[t.Name] {
				continue
			}
			if src := sideLinkOwner(c, t.Name); src != nil && have[src.sideTable()] {
				continue // A locales link table: see sideSteps.
			}
			if !c.Drafts && isPublishedTable(c, t.Name) {
				continue // Dropped with the published table, by dropPublished.
			}
			if c.Drafts && t.Name == pannierschema.PublishedTable(c) {
				continue
			}
			if isReleaseTable(c, t.Name) {
				continue // See releaseSteps.
			}
			if isSideTable(c, t.Name) {
				continue // Its locales table: see sideSteps.
			}
			if refusedLink(c, recorded[c.Name], t.Name) {
				continue // Its field's kind change is refused.
			}
			name := t.Name
			steps = append(steps, Step{
				Risk:    Destructive,
				Summary: fmt.Sprintf("Drop link table %s and the links in it", name),
				apply:   func(ctx context.Context) error { return schema.Drop(ctx, name) },
			})
		}
	}
	return steps, nil
}

// createLinkTable stores a many-to-many field's links: which record links
// to which target, in what position. Deleting a record deletes its links;
// a target cannot be deleted while working copies link to it. A published
// link table has no foreign key to the target, because a published copy may
// still link to a record deleted since; reads leave such links out.
func createLinkTable(src source, f *pannierschema.Field) Step {
	table := src.link(f)
	if f.Kind == pannierschema.KindMultiSelect {
		return createValueTable(src, f, table, false)
	}
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Create link table %s for %s.%s (relations to %s)", table, src.table, f.Name, f.Target),
		apply: func(ctx context.Context) error {
			return schema.Create(ctx, table, func(t *schema.Blueprint) {
				t.UUID("record_id")
				t.UUID("target_id").Index()
				t.Integer("position")
				t.Primary("record_id", "target_id")
				t.Foreign("record_id").References(src.table, "id").CascadeOnDelete()
				if !src.published {
					t.Foreign("target_id").References(f.Target, "id").RestrictOnDelete()
				}
			})
		},
	}
}

// createSideLinkTable stores a localized many-to-many field's links in
// every locale but the default (ADR 0029): which record links to which
// target in which locale, in what position. It is a link table with a
// locale, and the same foreign keys.
func createSideLinkTable(src source, f *pannierschema.Field) Step {
	table := src.sideLink(f)
	if f.Kind == pannierschema.KindMultiSelect {
		return createValueTable(src, f, table, true)
	}
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Create link table %s for %s.%s in other locales than the default (relations to %s)", table, src.table, f.Name, f.Target),
		apply: func(ctx context.Context) error {
			return schema.Create(ctx, table, func(t *schema.Blueprint) {
				t.UUID("record_id")
				t.String("locale").Length(pannierschema.MaxLocaleLength)
				t.UUID("target_id").Index()
				t.Integer("position")
				t.Primary("record_id", "locale", "target_id")
				t.Foreign("record_id").References(src.table, "id").CascadeOnDelete()
				if !src.published {
					t.Foreign("target_id").References(f.Target, "id").RestrictOnDelete()
				}
			})
		},
	}
}

// createValueTable stores a multi-select's values (ADR 0041), as a link
// table stores links: one row per record and value (and locale, in a
// locales link table), unique, indexed on the value for filters, with the
// value's place in the list. Deleting a record deletes its values.
func createValueTable(src source, f *pannierschema.Field, table string, side bool) Step {
	summary := fmt.Sprintf("Create table %s for the values of %s.%s (multi-select)", table, src.table, f.Name)
	if side {
		summary = fmt.Sprintf("Create table %s for the values of %s.%s (multi-select) in other locales than the default", table, src.table, f.Name)
	}
	return Step{
		Risk:    Safe,
		Summary: summary,
		apply: func(ctx context.Context) error {
			return schema.Create(ctx, table, func(t *schema.Blueprint) {
				t.UUID("record_id")
				if side {
					t.String("locale").Length(pannierschema.MaxLocaleLength)
				}
				t.String("value").Length(f.MaxLen())
				t.Integer("position")
				if side {
					t.Primary("record_id", "locale", "value")
				} else {
					t.Primary("record_id", "value")
				}
				t.Index("value", "record_id")
				t.Foreign("record_id").References(src.table, "id").CascadeOnDelete()
			})
		},
	}
}

// sideLinkOwner returns the copy of c whose locales link table table is,
// or nil.
func sideLinkOwner(c *pannierschema.Collection, table string) *source {
	for _, src := range copiesOf(c) {
		if isSideLinkTable(src, table) {
			return &src
		}
	}
	return nil
}

func createTable(src source) Step {
	c := src.c
	summary := fmt.Sprintf("Create table %s with %d fields", src.table, len(columnFields(c)))
	if src.published {
		summary = fmt.Sprintf("Create table %s for the published copies of %s", src.table, c.Name)
	}
	return Step{
		Risk:    Safe,
		Summary: summary,
		apply: func(ctx context.Context) error {
			sqlite := isSQLite(ctx)
			return schema.Create(ctx, src.table, func(table *schema.Blueprint) {
				addSystemColumns(table)
				for _, column := range listIndexColumns(c) {
					addListIndex(table, src.table, column)
				}
				addMetaColumns(table, src)
				for _, f := range columnFields(c) {
					addFieldColumn(table, f, sqlite)
				}
			})
		},
	}
}

// List defaults to newest first, and the admin also offers last edited
// first. A timestamp index lets the page query read in order and sort
// only ties by id. Single documents have no pages.
func listIndexColumns(c *pannierschema.Collection) []string {
	if c.Single {
		return nil
	}
	return []string{"created_at", "updated_at"}
}

func addListIndex(t *schema.Blueprint, table, column string) {
	// Use Pannier's reserved prefix so a collection cannot take the name.
	// Keep long names distinct within PostgreSQL's 63-byte limit.
	name := brand.TablePrefix + column + "_" + table
	if len(name) > 63 {
		sum := sha256.Sum256([]byte(name))
		name = fmt.Sprintf("%s_%x", name[:63-1-16], sum[:8])
	}
	t.Index(column).Name(name)
}

// listIndexSteps upgrades existing tables, keeping any index the
// application already has that starts with the sort column.
func listIndexSteps(src source, indexes []db.IndexInfo) []Step {
	var steps []Step
	for _, column := range listIndexColumns(src.c) {
		if slices.ContainsFunc(indexes, func(ix db.IndexInfo) bool {
			return len(ix.Columns) > 0 && ix.Columns[0] == column
		}) {
			continue
		}
		steps = append(steps, Step{
			Risk:    Safe,
			Summary: fmt.Sprintf("Add an index on %s.%s for sorting records", src.table, column),
			apply: func(ctx context.Context) error {
				return schema.Alter(ctx, src.table, func(t *schema.Blueprint) {
					addListIndex(t, src.table, column)
				})
			},
		})
	}
	return steps
}

// addMetaColumns adds the columns drafts add to src's new table, if any.
func addMetaColumns(table *schema.Blueprint, src source) {
	for _, column := range src.metaColumns() {
		switch column {
		case publishedVersionColumn:
			table.BigInteger(publishedVersionColumn).Nullable()
		case publishedAtColumn:
			table.Timestamp(publishedAtColumn)
		case firstPublishedAtColumn:
			table.Timestamp(firstPublishedAtColumn).Nullable()
		}
	}
}

// publishExisting turns drafts on for a collection whose table exists: it
// copies every record and its links to the new published tables, since all
// of them were live, and marks each as published at its version. It runs
// after the published tables are created.
func publishExisting(ctx context.Context, c *pannierschema.Collection) (Step, error) {
	n, err := db.Table(c.Name).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	return Step{
		Risk:    Risky,
		Summary: fmt.Sprintf("Turn on drafts for %s: publish its %d existing record(s) as they are, since all of them were live", c.Name, n),
		apply: func(ctx context.Context) error {
			pub := published(c)
			columns := []string{}
			selected := []string{}
			for _, col := range systemColumns {
				columns = append(columns, col.name)
				selected = append(selected, col.name)
			}
			for _, f := range columnFields(c) {
				columns = append(columns, f.Name)
				selected = append(selected, f.Name)
			}
			quote := db.From(ctx).Dialect().Quote
			// Published at the last save, the moment it last went live,
			// and first published when it was created, since without drafts
			// a record is live from the start. A record published before
			// drafts were last turned off keeps when that was.
			first := db.Raw("coalesce(" + quote(firstPublishedAtColumn) + ", " + quote("created_at") + ")")
			if _, err := db.Table(c.Name).Update(ctx, db.Values{firstPublishedAtColumn: first}); err != nil {
				return err
			}
			columns = append(columns, publishedAtColumn, firstPublishedAtColumn)
			selected = append(selected, "updated_at", firstPublishedAtColumn)
			if _, err := db.Table(pub.table).InsertUsing(ctx, columns, db.Table(c.Name).Select(selected...)); err != nil {
				return err
			}
			for _, f := range c.Fields {
				if f.HasColumn() {
					continue
				}
				link := []string{"record_id", linkColumn(f), "position"}
				if _, err := db.Table(pub.link(f)).InsertUsing(ctx, link, db.Table(pannierschema.LinkTable(c, f)).Select(link...)); err != nil {
					return err
				}
			}
			if c.IsLocalized() {
				// The other locales, which were live too (ADR 0029).
				side := []string{"record_id", "locale", "updated_at", "updated_by"}
				for _, f := range c.LocalizedFields() {
					side = append(side, f.Name)
				}
				if ok, err := schema.HasTable(ctx, pannierschema.LocalesTable(c)); err != nil {
					return err
				} else if ok {
					if _, err := db.Table(pub.sideTable()).InsertUsing(ctx, side, db.Table(pannierschema.LocalesTable(c)).Select(side...)); err != nil {
						return err
					}
				}
				for _, f := range localizedLinks(c) {
					link := []string{"record_id", "locale", linkColumn(f), "position"}
					if ok, err := schema.HasTable(ctx, pannierschema.LocalesLinkTable(c, f)); err != nil {
						return err
					} else if ok {
						if _, err := db.Table(pub.sideLink(f)).InsertUsing(ctx, link, db.Table(pannierschema.LocalesLinkTable(c, f)).Select(link...)); err != nil {
							return err
						}
					}
				}
			}
			_, err := db.Table(c.Name).Update(ctx, db.Values{publishedVersionColumn: db.Raw(quote("version"))})
			return err
		},
	}, nil
}

// dropPublished turns drafts off: it drops the published link tables and
// the published table. Every working copy is then live, drafts included.
// The working table keeps its _published_version and _first_published_at
// columns, which nothing reads without drafts: SQLite would have to rebuild
// the table to drop them, which it cannot do in a transaction while link
// tables point at it. Turning drafts on again sets the first afresh and
// keeps the second where it is set.
func dropPublished(ctx context.Context, c *pannierschema.Collection, tables []db.TableInfo) (Step, error) {
	pub := pannierschema.PublishedTable(c)
	drafts := 0
	if ok, err := schema.HasColumn(ctx, c.Name, publishedVersionColumn); err != nil {
		return Step{}, err
	} else if ok {
		if drafts, err = db.Table(c.Name).WhereNull(publishedVersionColumn).Count(ctx); err != nil {
			return Step{}, err
		}
	}
	published, err := db.Table(pub).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	var links []string
	for _, t := range tables {
		if t.Name != pub && isPublishedTable(c, t.Name) {
			links = append(links, t.Name)
		}
	}
	return Step{
		Risk: Destructive,
		Summary: fmt.Sprintf("Turn off drafts for %s: drop %s (%d published copies) and its link tables; every working copy goes live as it is, including %d never published",
			c.Name, pub, published, drafts),
		apply: func(ctx context.Context) error {
			for _, t := range links {
				if err := schema.Drop(ctx, t); err != nil {
					return err
				}
			}
			return schema.Drop(ctx, pub)
		},
	}, nil
}

// alterTable compares src's table with the models and with recorded, the
// shapes of c's fields when the planner last applied a plan. List indexes
// run separately so changing only an index never rebuilds a page tree.
func alterTable(ctx context.Context, src source, recorded map[string]*fieldShape) (steps, listIndexes []Step, err error) {
	c, name := src.c, src.table
	columns, err := schema.Columns(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	have := map[string]bool{}
	declared := map[string]string{}
	for _, col := range columns {
		have[col.Name] = true
		declared[col.Name] = strings.ToLower(col.Type)
	}
	sqlite := isSQLite(ctx)

	indexes, err := schema.Indexes(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	listIndexes = listIndexSteps(src, indexes)
	kept := map[string]bool{}
	for _, system := range pannierschema.SystemColumns {
		kept[system] = true
	}
	// The columns drafts add. A working table keeps them while drafts are
	// turned off (see dropPublished).
	kept[publishedVersionColumn] = !src.published
	kept[firstPublishedAtColumn] = !src.published
	if !have[ownerColumn] {
		// Tables made before records had owners (ADR 0043).
		step, err := addOwnerStep(ctx, src)
		if err != nil {
			return nil, nil, err
		}
		steps = append(steps, step)
	}
	for _, meta := range src.metaColumns() {
		kept[meta] = true
		if have[meta] {
			continue
		}
		step, err := addMetaColumnStep(ctx, src, meta, have)
		if err != nil {
			return nil, nil, err
		}
		steps = append(steps, step)
	}
	for _, f := range c.Fields {
		kept[f.Name] = true
		old := recordedFor(recorded, f)
		if !f.HasColumn() {
			if old != nil && (old.Kind == string(pannierschema.KindRelation) || old.Kind == string(pannierschema.KindSelect)) && f.RenamedFrom != "" {
				kept[f.RenamedFrom] = true // Moved to the link table by manySteps.
			}
			continue
		}
		if old != nil && (old.Kind == string(pannierschema.KindRelations) || old.Kind == string(pannierschema.KindMultiSelect)) {
			// A many-to-many field or multi-select has no column to
			// change: refused.
			if ch, why := compareField(old, f); ch == refused && !src.published {
				steps = append(steps, refuseStep(c.Name+"."+f.Name, old.field(f.Name), f, why))
			}
			continue
		}
		column := f.Name
		if !have[column] && f.RenamedFrom != "" && have[f.RenamedFrom] {
			column = f.RenamedFrom
			kept[column] = true
			steps = append(steps, renameColumn(name, f))
		}
		if !have[column] {
			steps = append(steps, addColumn(name, f))
			if needsFieldIndex(f) {
				listIndexes = append(listIndexes, addFieldIndex(name, f.Name))
			}
			continue
		}
		if sqlite && f.Kind == pannierschema.KindDecimal && strings.HasPrefix(declared[column], "numeric") {
			steps = append(steps, decimalToText(name, f))
		}
		kinds, converting, err := columnKindSteps(ctx, src, f, old, column)
		if err != nil {
			return nil, nil, err
		}
		steps = append(steps, kinds...)
		if converting {
			// A conversion replaces the old column and all its indexes.
			if needsFieldIndex(f) {
				listIndexes = append(listIndexes, addFieldIndex(name, f.Name))
			}
			continue
		}
		steps = append(steps, uniqueSteps(name, column, f, indexes)...)
		changes, err := fieldIndexSteps(ctx, name, column, f, indexes)
		if err != nil {
			return nil, nil, err
		}
		listIndexes = append(listIndexes, changes...)
	}
	for _, col := range columns {
		if !kept[col.Name] {
			steps = append(steps, dropColumn(name, col.Name))
		}
	}
	return steps, listIndexes, nil
}

// addMetaColumnStep adds a column drafts add to an existing table: the
// working table of a collection whose drafts were just turned on, or a
// table made before the column existed. have lists the table's columns.
func addMetaColumnStep(ctx context.Context, src source, column string, have map[string]bool) (Step, error) {
	add := func(ctx context.Context) error {
		return schema.Alter(ctx, src.table, func(t *schema.Blueprint) {
			switch column {
			case publishedAtColumn:
				t.Timestamp(publishedAtColumn).Nullable()
			case publishedVersionColumn:
				t.BigInteger(publishedVersionColumn).Nullable()
			case firstPublishedAtColumn:
				t.Timestamp(firstPublishedAtColumn).Nullable()
			}
		})
	}
	if column != firstPublishedAtColumn {
		what := "when it was last published"
		if column == publishedVersionColumn {
			what = "which version is published"
		}
		return Step{Risk: Safe, Summary: fmt.Sprintf("Add column %s.%s (%s)", src.table, column, what), apply: add}, nil
	}
	// _first_published_at came after the tables of collections with
	// drafts: fill it in from history for the records published already.
	withPublished := src.published
	if !src.published {
		ok, err := schema.HasTable(ctx, published(src.c).table)
		if err != nil {
			return Step{}, err
		}
		withPublished = ok
	}
	fill := func(ctx context.Context) db.Expr { return firstPublishedFromHistory(ctx, src, have, withPublished) }
	expr := fill(ctx)
	filled, err := db.Table(src.table).WhereRaw("(?) is not null", expr).Count(ctx)
	if err != nil {
		return Step{}, err
	}
	return Step{
		Risk: Safe,
		Summary: fmt.Sprintf("Add column %s.%s (when each record was first published), filled in from history for %d record(s)",
			src.table, column, filled),
		apply: func(ctx context.Context) error {
			if err := add(ctx); err != nil {
				return err
			}
			_, err := db.Table(src.table).Update(ctx, db.Values{firstPublishedAtColumn: fill(ctx)})
			return err
		},
	}, nil
}

// firstPublishedFromHistory is the SQL that works out when each record of
// src's table was first published, for the records published before
// _first_published_at existed (ADR 0024, note of 2026-12-09): the time of
// the record's first publish version, or else, for a record that is
// published or was unpublished, its created_at. A record published when
// drafts were turned on has no publish version (turning drafts on writes
// none), and was live from its creation, since without drafts every record
// is. Any other record never was published, and gets null.
//
// A publish sets _published_at a moment before it appends its version, and
// sets _first_published_at to the same time when it is the first, so a
// record whose latest publish was its first gets its _published_at. That
// takes the published table, which withPublished says src's collection has.
// have lists src's columns: the working table of a collection whose drafts
// are being turned on has no _published_version yet, and no record of it is
// published.
func firstPublishedFromHistory(ctx context.Context, src source, have map[string]bool, withPublished bool) db.Expr {
	quote := db.From(ctx).Dialect().Quote
	table := quote(src.table)
	versions := quote(version.Table)
	ofRecord := func(op version.Op) db.Expr {
		return db.Raw(" from "+versions+" where "+versions+"."+quote("subject")+" = ? and "+
			versions+"."+quote("subject_id")+" = "+table+"."+quote("id")+" and "+versions+"."+quote("op")+" = ?",
			src.c.Name, string(op))
	}
	first := db.Raw("(select min("+versions+"."+quote("created_at")+")?)", ofRecord(version.Published))
	if withPublished {
		latest := db.Raw(table + "." + quote(publishedAtColumn))
		if !src.published {
			pub := quote(published(src.c).table)
			latest = db.Raw("(select " + pub + "." + quote(publishedAtColumn) + " from " + pub +
				" where " + pub + "." + quote("id") + " = " + table + "." + quote("id") + ")")
		}
		first = db.Raw("case when ? < ? then ? else ? end", latest, first, latest, first)
	}
	created := table + "." + quote("created_at")
	if src.published {
		// Every published copy is published.
		return db.Raw("coalesce(?, "+created+")", first)
	}
	published := db.Raw("exists (select 1?)", ofRecord(version.Unpublished))
	if have[publishedVersionColumn] {
		published = db.Raw(table+"."+quote(publishedVersionColumn)+" is not null or ?", published)
	}
	return db.Raw("coalesce(?, case when ? then "+created+" end)", first, published)
}

func addColumn(table string, f *pannierschema.Field) Step {
	risk := Safe
	if f.Unique {
		risk = Risky
	}
	return Step{
		Risk:    risk,
		Summary: fmt.Sprintf("Add column %s.%s (%s)", table, f.Name, f.Kind),
		apply: func(ctx context.Context) error {
			return schema.Alter(ctx, table, func(t *schema.Blueprint) { addFieldColumn(t, f, isSQLite(ctx)) })
		},
	}
}

func renameColumn(table string, f *pannierschema.Field) Step {
	return Step{
		Risk:    Risky,
		Summary: fmt.Sprintf("Rename column %s.%s to %s", table, f.RenamedFrom, f.Name),
		apply: func(ctx context.Context) error {
			return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.RenameColumn(f.RenamedFrom, f.Name) })
		},
	}
}

func dropColumn(table, column string) Step {
	return Step{
		Risk:    Destructive,
		Summary: fmt.Sprintf("Drop column %s.%s and the data in it (if it was renamed, add schema.RenamedFrom(%q) to the new field)", table, column, column),
		apply: func(ctx context.Context) error {
			return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropColumn(column) })
		},
	}
}

// uniqueSteps adds or removes the unique index of an existing column.
func uniqueSteps(table, column string, f *pannierschema.Field, indexes []db.IndexInfo) []Step {
	index := ""
	for _, ix := range indexes {
		if ix.Unique && !ix.Primary && slices.Equal(ix.Columns, []string{column}) {
			index = ix.Name
		}
	}
	switch {
	case f.Unique && index == "":
		return []Step{{
			Risk:    Risky,
			Summary: fmt.Sprintf("Add a unique index on %s.%s (fails if two records share a value)", table, f.Name),
			apply: func(ctx context.Context) error {
				return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Unique(f.Name) })
			},
		}}
	case !f.Unique && index != "":
		return []Step{{
			Risk:    Safe,
			Summary: fmt.Sprintf("Remove the unique index on %s.%s", table, f.Name),
			apply: func(ctx context.Context) error {
				return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropUnique(index) })
			},
		}}
	}
	return nil
}

// decimalToText converts a decimal column that an older Pannier created as
// SQLite's numeric type into a text column, so SQLite keeps every digit.
// Values already stored are rewritten in their canonical form. Digits SQLite
// already dropped when it stored them as a float cannot come back.
func decimalToText(table string, f *pannierschema.Field) Step {
	return Step{
		Risk:    Risky,
		Summary: fmt.Sprintf("Store %s.%s as text so SQLite keeps every digit", table, f.Name),
		apply: func(ctx context.Context) error {
			err := schema.Alter(ctx, table, func(t *schema.Blueprint) {
				t.String(f.Name).Length(decimalTextLength).Nullable().Change()
			})
			if err != nil {
				return err
			}
			var rows []struct {
				ID    string
				Value *string
			}
			if err := db.Table(table).Select("id", f.Name+" as value").WhereNotNull(f.Name).GetInto(ctx, &rows); err != nil {
				return err
			}
			for _, row := range rows {
				canonical, ok := present(f, *row.Value).(string)
				if !ok || canonical == *row.Value {
					continue
				}
				if _, err := db.Table(table).WhereEq("id", row.ID).Update(ctx, db.Values{f.Name: canonical}); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
