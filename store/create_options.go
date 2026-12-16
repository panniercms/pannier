package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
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

// CreateOptions are a create's options beyond its values (ADR 0050,
// section 2), for writes an application makes for a visitor, such as a
// booking from the site.
type CreateOptions struct {
	// IdempotencyKey makes a repeated create return the record the first
	// one made, rather than a second record: a form submitted twice, or a
	// request retried after a timeout. Use a random key the form carries,
	// at most 200 characters; it is kept for IdempotencyRetention, per
	// collection. The same key with different values is a ConflictError,
	// so a key cannot be used to read another create's record.
	IdempotencyKey string
	// Owner names the user who owns the new record (ADR 0043), as a user
	// ID or "user:<id>": a booking made for a guest by the system. It is
	// the input's _owner, with the same rule: setting someone else as the
	// owner needs permission to update every record, which System has.
	Owner string
}

// IdempotencyRetention is how long an idempotency key is remembered.
const IdempotencyRetention = 24 * time.Hour

// IdempotencyTable remembers the record each idempotency key created.
var IdempotencyTable = brand.Table("idempotency")

// IdempotencyMigration creates the idempotency keys' table.
var IdempotencyMigration = db.Migration{
	Name: "2026_12_14_000020_create_pannier_idempotency_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, IdempotencyTable, func(table *schema.Blueprint) {
			table.String("collection").Length(100)
			table.String("key").Length(200)
			table.UUID("record_id").Nullable()
			table.String("input_hash").Length(64)
			table.Timestamp("created_at")
			table.Timestamp("expires_at").Index()
			table.Primary("collection", "key")
		})
	},
}

// errIdempotentRace is a create whose key another create stored first, in
// a transaction that committed while this one ran.
var errIdempotentRace = errors.New("store: the idempotency key was stored at the same moment")

// CreateWith is CreateIn with options: an idempotency key and an owner.
func (s *Store) CreateWith(ctx context.Context, p access.Principal, collection, locale string, input map[string]any, opts CreateOptions) (Record, error) {
	c, err := s.allow(ctx, p, access.Create, collection)
	if err != nil {
		return nil, err
	}
	if opts.Owner != "" {
		if _, ok := input[pannierschema.OwnerKey]; ok {
			return nil, Invalid(pannierschema.OwnerKey, "Name the owner once: as _owner or as CreateOptions.Owner.")
		}
		input = maps.Clone(input)
		input[pannierschema.OwnerKey] = opts.Owner
	}
	key := opts.IdempotencyKey
	if key == "" {
		return s.createIn(ctx, p, c, locale, input, nil)
	}
	if strings.TrimSpace(key) != key || utf8.RuneCountInString(key) > 200 || strings.ContainsFunc(key, func(r rune) bool { return r < ' ' }) {
		return nil, errors.New("store: an idempotency key is 1 to 200 characters without spaces around it or control characters")
	}
	hash := inputHash(locale, input)
	if record, found, err := s.idempotent(ctx, p, c, locale, key, hash); found || err != nil {
		return record, err
	}
	where := func() *db.Query {
		return db.Table(IdempotencyTable).WhereEq("collection", c.Name).WhereEq("key", key)
	}
	record, err := s.createIn(ctx, p, c, locale, input, &createSteps{
		// The key is claimed first, so a second create with it waits for
		// the first to commit (PostgreSQL) and then finds its record,
		// rather than meeting it in a rule or a unique value.
		before: func(ctx context.Context) error {
			now := time.Now().UTC()
			// A key remembered past its time gives way.
			if _, err := where().WhereLt("expires_at", now).Delete(ctx); err != nil {
				return err
			}
			err := db.Table(IdempotencyTable).Insert(ctx, db.Values{
				"collection": c.Name, "key": key, "record_id": nil, "input_hash": hash,
				"created_at": now, "expires_at": now.Add(IdempotencyRetention),
			})
			if db.IsUniqueViolation(err) {
				return errIdempotentRace
			}
			return err
		},
		after: func(ctx context.Context, record Record) error {
			_, err := where().Update(ctx, db.Values{"record_id": record["id"]})
			return err
		},
	})
	if errors.Is(err, errIdempotentRace) {
		if record, found, err := s.idempotent(ctx, p, c, locale, key, hash); found || err != nil {
			return record, err
		}
		return nil, NewConflictError(i18n.M("server.store.uniqueRace"))
	}
	return record, err
}

// idempotent returns the record an earlier create with key made, when it
// still exists.
func (s *Store) idempotent(ctx context.Context, p access.Principal, c *pannierschema.Collection, locale, key, hash string) (Record, bool, error) {
	var rows []struct {
		RecordID  string `db:"record_id"`
		InputHash string `db:"input_hash"`
	}
	err := db.Table(IdempotencyTable).Select("record_id", "input_hash").
		WhereEq("collection", c.Name).WhereEq("key", key).WhereNotNull("record_id").WhereGe("expires_at", time.Now().UTC()).
		Limit(1).GetInto(ctx, &rows)
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	if rows[0].InputHash != hash {
		return nil, false, NewConflictError(i18n.M("server.store.idempotencyReused", "document", c.SingularLabel().InSentence()))
	}
	id := rows[0].RecordID
	// A record deleted since frees its key: the create makes a new one.
	forget := func() (Record, bool, error) {
		_, err := db.Table(IdempotencyTable).WhereEq("collection", c.Name).WhereEq("key", key).Delete(ctx)
		return nil, false, err
	}
	var record Record
	if c.IsLocalized() {
		main, side, err := s.findAll(ctx, working(c), id)
		if errors.Is(err, ErrNotFound) {
			return forget()
		} else if err != nil {
			return nil, false, err
		}
		record = s.viewRecord(c, main, side, s.writeView(cmpOr(locale, s.reg.DefaultLocale())))
	} else {
		record, err = s.find(ctx, working(c), id)
		if errors.Is(err, ErrNotFound) {
			return forget()
		} else if err != nil {
			return nil, false, err
		}
	}
	record, err = s.decorated(ctx, p, c, record)
	return record, err == nil, err
}

// inputHash is a create's values and locale, hashed, so a key sent again
// with other values is told apart.
func inputHash(locale string, input map[string]any) string {
	data, err := json.Marshal(map[string]any{"locale": locale, "input": input})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PruneIdempotency deletes the idempotency keys past their time, and
// returns how many it deleted. Pannier runs it daily.
func PruneIdempotency(ctx context.Context) (int64, error) {
	return db.Table(IdempotencyTable).WhereLt("expires_at", time.Now().UTC()).Delete(ctx)
}
