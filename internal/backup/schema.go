package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Describe returns the manifest's schema section for the database in ctx:
// a fingerprint of the collection tables as the planner sees them (their
// columns and unique indexes) and of the item shapes it recorded in
// pannier_schema (ADR 0025), and the number of records per collection.
//
// Two databases with the same fingerprint have the same collection tables,
// so a restore can say whether a backup's tables differ from the live ones.
func Describe(ctx context.Context, reg *pannierschema.Registry) (Schema, error) {
	tables, err := schema.Tables(ctx)
	if err != nil {
		return Schema{}, err
	}
	names := make([]string, 0, len(tables))
	for _, t := range tables {
		names = append(names, t.Name)
	}
	slices.Sort(names)

	var b strings.Builder
	counts := map[string]int{}
	for _, c := range reg.Collections() {
		for _, table := range names {
			if table != c.Name && !strings.HasPrefix(table, c.Name+"__") {
				continue
			}
			if err := describeTable(ctx, &b, table); err != nil {
				return Schema{}, err
			}
		}
		if slices.Contains(names, c.Name) {
			n, err := db.Table(c.Name).Count(ctx)
			if err != nil {
				return Schema{}, err
			}
			counts[c.Name] = n
		}
	}
	if slices.Contains(names, store.SchemaTable) {
		type row struct {
			Name  string `db:"name"`
			State string `db:"state"`
		}
		var rows []row
		if err := db.Table(store.SchemaTable).OrderBy("name").GetInto(ctx, &rows); err != nil {
			return Schema{}, err
		}
		for _, r := range rows {
			fmt.Fprintf(&b, "recorded %s %s\n", r.Name, r.State)
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return Schema{Fingerprint: "sha256:" + hex.EncodeToString(sum[:]), Collections: counts}, nil
}

func describeTable(ctx context.Context, b *strings.Builder, table string) error {
	columns, err := schema.Columns(ctx, table)
	if err != nil {
		return err
	}
	slices.SortFunc(columns, func(x, y db.ColumnInfo) int { return strings.Compare(x.Name, y.Name) })
	fmt.Fprintf(b, "table %s\n", table)
	for _, col := range columns {
		fmt.Fprintf(b, "  column %s %s nullable=%t\n", col.Name, strings.ToLower(col.Type), col.Nullable)
	}
	indexes, err := schema.Indexes(ctx, table)
	if err != nil {
		return err
	}
	var unique []string
	for _, ix := range indexes {
		if ix.Unique {
			unique = append(unique, strings.Join(ix.Columns, ","))
		}
	}
	slices.Sort(unique)
	for _, u := range unique {
		fmt.Fprintf(b, "  unique %s\n", u)
	}
	return nil
}
