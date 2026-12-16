package store

import (
	"context"
	"reflect"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	pannierschema "github.com/panniercms/pannier/schema"
)

// Every collection table has these columns before its own fields. Field
// columns are always nullable: "required" is enforced when input is
// validated, so adding a required field to a table that already has rows
// never fails. Unique fields also get a unique index.
func addSystemColumns(table *schema.Blueprint) {
	table.UUID("id").Primary()
	table.BigInteger("version")
	table.Timestamp("created_at")
	table.Timestamp("updated_at")
	table.String("created_by").Length(100).Nullable()
	table.String("updated_by").Length(100).Nullable()
	addOwnerColumn(table)
}

// addOwnerColumn adds the column of the record's owner (ADR 0043), indexed:
// a role that reaches only its own records filters every list by it.
func addOwnerColumn(table *schema.Blueprint) {
	table.String(ownerColumn).Length(100).Nullable().Index()
}

// ownerColumn holds a record's owner, under the key it has in a Record.
const ownerColumn = pannierschema.OwnerKey

// addFieldColumn adds f's column. On SQLite a decimal is a text column holding
// the canonical string ("12.50"): SQLite's numeric type would turn it into a
// float and keep about 15 significant digits (ADR 0019).
func addFieldColumn(table *schema.Blueprint, f *pannierschema.Field, sqlite bool) {
	var column *db.Column
	switch f.Kind {
	case pannierschema.KindLongText:
		column = table.Text(f.Name)
	case pannierschema.KindBoolean:
		column = table.Boolean(f.Name)
	case pannierschema.KindInteger:
		column = table.BigInteger(f.Name)
	case pannierschema.KindDecimal:
		if sqlite {
			column = table.String(f.Name).Length(decimalTextLength)
			break
		}
		column = table.Decimal(f.Name, pannierschema.DecimalDigits, f.Places)
	case pannierschema.KindDate:
		column = table.Date(f.Name)
	case pannierschema.KindDateTime:
		column = table.Timestamp(f.Name)
	case pannierschema.KindRelation, pannierschema.KindMedia:
		column = table.UUID(f.Name).Index()
	case pannierschema.KindRichText, pannierschema.KindJSON, pannierschema.KindGroup, pannierschema.KindBlocks, pannierschema.KindLink:
		column = table.JSON(f.Name)
	default: // text, slug, select
		column = table.String(f.Name).Length(f.MaxLen())
	}
	column.Nullable()
	if f.Unique {
		column.Unique()
	}
}

// decimalTextLength fits the longest canonical decimal: 18 digits, a point
// and a sign.
const decimalTextLength = 24

// isSQLite reports whether ctx's database is SQLite.
func isSQLite(ctx context.Context) bool { return db.From(ctx).Dialect() == db.SQLite }

// goType returns the Go type a field's column is scanned into. Pointers
// let NULL scan as nil.
func goType(f *pannierschema.Field) reflect.Type {
	switch f.Kind {
	case pannierschema.KindBoolean:
		return reflect.TypeFor[*bool]()
	case pannierschema.KindInteger:
		return reflect.TypeFor[*int64]()
	}
	return reflect.TypeFor[*string]()
}

// metaColumns lists the columns that drafts add, and their Go types: the
// working table of a collection with drafts has the first and the last, a
// published table the last two (source.metaColumns).
var metaColumns = []struct {
	name string
	typ  reflect.Type
}{
	{publishedVersionColumn, reflect.TypeFor[*int64]()},
	{publishedAtColumn, reflect.TypeFor[time.Time]()},
	{firstPublishedAtColumn, reflect.TypeFor[*time.Time]()},
}

// systemColumns lists the system columns and their Go types, in table
// order, with the key each has in a Record (schema.SystemFields).
var systemColumns = []struct {
	name string
	key  string
	typ  reflect.Type
}{
	{"id", "id", reflect.TypeFor[string]()},
	{"version", pannierschema.VersionKey, reflect.TypeFor[int64]()},
	{"created_at", pannierschema.CreatedAtKey, reflect.TypeFor[time.Time]()},
	{"updated_at", pannierschema.UpdatedAtKey, reflect.TypeFor[time.Time]()},
	{"created_by", pannierschema.CreatedByKey, reflect.TypeFor[*string]()},
	{"updated_by", pannierschema.UpdatedByKey, reflect.TypeFor[*string]()},
	{ownerColumn, pannierschema.OwnerKey, reflect.TypeFor[*string]()},
}
