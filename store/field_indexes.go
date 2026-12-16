package store

import (
	"context"
	"crypto/sha256"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/brand"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Unique, relation and media columns get indexes from addFieldColumn.
func needsFieldIndex(f *pannierschema.Field) bool {
	return f.Indexed && !f.Unique && f.Kind != pannierschema.KindRelation && f.Kind != pannierschema.KindMedia
}

// A reserved name identifies the index Pannier may remove. Hash the pair
// separately from its readable prefix so even long names and underscores
// at a word boundary stay distinct within PostgreSQL's 63-byte limit.
func fieldIndexName(table, column string) string {
	name := brand.TablePrefix + "field_" + table + "_" + column
	sum := sha256.Sum256([]byte(table + "\x00" + column))
	return fmt.Sprintf("%.46s_%x", name, sum[:8])
}

func addFieldIndex(table, column string) Step {
	return Step{
		Risk:    Safe,
		Summary: fmt.Sprintf("Index %s.%s descending with id ascending", table, column),
		apply: func(ctx context.Context) error {
			// Blueprint.Index quotes each argument as a column. The mixed
			// directions in List need explicit SQL on both databases.
			quote := db.From(ctx).Dialect().Quote
			_, err := db.Exec(ctx, "create index "+quote(fieldIndexName(table, column))+
				" on "+quote(table)+" ("+quote(column)+" desc, "+quote("id")+" asc)")
			return err
		},
	}
}

// fieldIndexSteps sees the indexes before any column rename. A rename
// preserves the index under its old name, so replace a managed one to
// keep a later removal possible. Leave application indexes in place.
func fieldIndexSteps(ctx context.Context, table, column string, f *pannierschema.Field, indexes []db.IndexInfo) ([]Step, error) {
	want := needsFieldIndex(f)
	covered := false
	var steps []Step
	for _, ix := range indexes {
		if len(ix.Columns) < 2 || ix.Columns[0] != column || ix.Columns[1] != "id" {
			continue
		}
		if !ix.Unique && len(ix.Columns) == 2 && ix.Name == fieldIndexName(table, column) {
			if want && column == f.Name {
				return nil, nil
			}
			steps = append(steps, Step{
				Risk:    Safe,
				Summary: fmt.Sprintf("Remove the field index on %s.%s", table, column),
				apply: func(ctx context.Context) error {
					return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.DropIndex(ix.Name) })
				},
			})
		} else if want && !covered {
			ok, err := matchesFieldOrder(ctx, table, ix.Name)
			if err != nil {
				return nil, err
			}
			covered = ok
		}
	}
	if want && !covered {
		steps = append(steps, addFieldIndex(table, f.Name))
	}
	return steps, nil
}

// IndexInfo omits direction and predicates. A partial index cannot serve
// every page. Either scan direction works if the two keys are opposite.
func matchesFieldOrder(ctx context.Context, table, index string) (bool, error) {
	if isSQLite(ctx) {
		return db.SelectOne[bool](ctx, `select exists (
			select 1 from pragma_index_list(?) l
			join pragma_index_xinfo(l.name) a on a.seqno = 0
			join pragma_index_xinfo(l.name) b on b.seqno = 1
			where l.name = ? and not l.partial and a.cid >= 0 and b.cid >= 0
			and a.coll = 'BINARY' and b.coll = 'BINARY' and a."desc" <> b."desc")`, table, index)
	}
	// B-tree indoption bits are DESC (1) and NULLS FIRST (2).
	return db.SelectOne[bool](ctx, `select exists (
		select 1 from pg_index i join pg_class c on c.oid = i.indexrelid
		join pg_am am on am.oid = c.relam
		where i.indrelid = to_regclass(?) and c.relname = ? and am.amname = 'btree'
		and i.indisvalid and i.indpred is null and i.indnkeyatts >= 2
		and i.indkey[0] > 0 and i.indkey[1] > 0
		and ((i.indoption[0] = 3 and i.indoption[1] = 0)
		  or (i.indoption[0] = 0 and i.indoption[1] = 3)))`, table, index)
}
