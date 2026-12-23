// Package webhooks keeps Pannier's webhooks (ADR 0045): the subscriptions,
// the outbox of events written in each write's transaction, the messages
// each event becomes per subscription, their attempts, and the HTTP sender
// that signs with Standard Webhooks v1 and refuses private addresses at
// dial time.
//
// It holds rows and the transport, never permissions: the pannier package
// checks who may change a webhook, renders each message's body through the
// webhook's role, and runs the delivery passes.
package webhooks

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
)

// The tables.
var (
	// Table holds the subscriptions.
	Table = brand.Table("webhooks")
	// EventsTable is the outbox: one row per event a subscription could
	// match, written in the write's transaction, deleted once fanned out.
	EventsTable = brand.Table("webhook_events")
	// MessagesTable holds one row per event and subscription: the body,
	// its status through retries, and the delivery log.
	MessagesTable = brand.Table("webhook_messages")
	// AttemptsTable holds each attempt at a message.
	AttemptsTable = brand.Table("webhook_attempts")
)

// Migration creates the four tables. Super roles hold @webhooks already,
// so no role changes.
var Migration = db.Migration{
	Name: "2026_12_10_000900_create_pannier_webhooks_tables",
	Run: func(ctx context.Context) error {
		if err := lschema.Create(ctx, Table, func(t *lschema.Blueprint) {
			t.UUID("id").Primary()
			t.String("name").Length(80)
			t.String("url").Length(2000)
			t.String("status").Length(10)
			t.String("status_reason").Length(40).Default("")
			t.JSON("status_data").Nullable()
			t.JSON("events")
			t.JSON("collections")
			t.JSON("locales")
			t.String("reads_as").Length(40)
			t.Boolean("include_record").Default(false)
			t.Boolean("include_drafts").Default(false)
			t.Integer("concurrency").Default(1)
			t.Integer("format").Default(1)
			// The secrets and the custom headers, encrypted with APP_KEY.
			t.Text("secret")
			t.Timestamp("secret_set_at")
			t.Text("previous_secret").Nullable()
			t.Timestamp("previous_until").Nullable()
			t.Text("headers").Nullable()
			t.JSON("header_names")
			// The APP_URL the webhook was saved under (ADR 0045, section 6).
			t.String("site_url").Length(2000).Default("")
			t.Timestamp("enabled_at")
			t.Timestamp("last_success_at").Nullable()
			t.Timestamp("last_failure_at").Nullable()
			t.Timestamp("failing_notified_at").Nullable()
			// sending_until is the lease of the runner sending this
			// webhook's messages, so two runners never exceed its
			// concurrency.
			t.Timestamp("sending_until").Nullable()
			t.Timestamps()
		}); err != nil {
			return err
		}
		if err := lschema.Create(ctx, EventsTable, func(t *lschema.Blueprint) {
			t.UUID("id").Primary()
			t.String("type").Length(60)
			t.String("subject").Length(100)
			t.String("subject_id").Length(100)
			t.BigInteger("version").Default(0)
			t.String("changeset_id").Length(64).Default("")
			t.JSON("actor")
			t.JSON("locales")
			t.JSON("changed_fields")
			t.JSON("data")
			t.Boolean("drafts").Default(false)
			t.Timestamp("occurred_at").Index()
			t.Timestamp("locked_until").Nullable()
		}); err != nil {
			return err
		}
		if err := lschema.Create(ctx, MessagesTable, func(t *lschema.Blueprint) {
			t.String("id").Length(64).Primary()
			t.UUID("webhook_id")
			t.String("event_id").Length(64)
			t.String("type").Length(60)
			t.String("subject").Length(100).Default("")
			t.String("subject_id").Length(100).Default("")
			t.Text("body").Nullable()
			// personal marks a body with a visitor's values (phase 3), which
			// is dropped once delivered.
			t.Boolean("personal").Default(false)
			t.Boolean("test").Default(false)
			t.String("status").Length(10)
			t.Integer("attempts").Default(0)
			// retry_base is the attempts made before a Redeliver, so its
			// retries start the schedule again.
			t.Integer("retry_base").Default(0)
			t.Timestamp("next_attempt_at").Nullable()
			t.Timestamp("locked_until").Nullable()
			t.String("last_error").Length(40).Default("")
			t.Integer("last_status").Nullable()
			t.Timestamp("created_at").Index()
			t.Timestamp("delivered_at").Nullable()
			t.Timestamp("updated_at")
			t.Timestamp("delete_after").Index()
			// Named: the default name, with the table prefix, would pass PostgreSQL's
			// 63-character limit and be shortened.
			t.Index("webhook_id", "status", "next_attempt_at").Name(brand.Table("webhook_messages_due_index"))
			t.Index("status", "next_attempt_at")
		}); err != nil {
			return err
		}
		return lschema.Create(ctx, AttemptsTable, func(t *lschema.Blueprint) {
			t.UUID("id").Primary()
			t.String("message_id").Length(64).Index()
			t.Integer("number")
			t.Timestamp("started_at").Index()
			t.Integer("duration_ms")
			t.Integer("status_code").Nullable()
			t.String("error").Length(40).Default("")
			t.String("detail").Length(500).Default("")
			t.Text("response").Nullable()
		})
	},
}

// ValuesMigration adds include_values (ADR 0045, phase 3): whether a
// webhook receives a visitor's answers with submission.created.
var ValuesMigration = db.Migration{
	Name: "2026_12_10_001000_add_include_values_to_pannier_webhooks",
	Run: func(ctx context.Context) error {
		return lschema.Alter(ctx, Table, func(t *lschema.Blueprint) {
			t.Boolean("include_values").Default(false)
		})
	},
}

// ReadsAsMigration adds reads_as to the messages: the role each body was
// rendered as, so the log shows a body, and Redeliver sends it, only to a
// person whose role covers that role (ADR 0045, security note of
// 2026-12-10). The messages already kept take their webhook's role now,
// the closest record there is of what they were rendered as.
var ReadsAsMigration = db.Migration{
	Name: "2026_12_10_001300_add_reads_as_to_pannier_webhook_messages",
	Run: func(ctx context.Context) error {
		if err := lschema.Alter(ctx, MessagesTable, func(t *lschema.Blueprint) {
			t.String("reads_as").Length(40).Default("")
		}); err != nil {
			return err
		}
		var hooks []struct {
			ID      string `db:"id"`
			ReadsAs string `db:"reads_as"`
		}
		if err := db.Table(Table).Select("id", "reads_as").GetInto(ctx, &hooks); err != nil {
			return err
		}
		for _, w := range hooks {
			if _, err := db.Table(MessagesTable).WhereEq("webhook_id", w.ID).Update(ctx, db.Values{"reads_as": w.ReadsAs}); err != nil {
				return err
			}
		}
		return nil
	},
}

// URLMigration encrypts the webhooks' URLs with APP_KEY, as the secrets
// and headers are (ADR 0045, note of 2026-12-11): a URL often carries a
// token in its path or query. It widens the column, since a sealed URL is
// longer than the URL, encrypts each URL still in the clear (a sealed one
// never starts with http, so running it again changes nothing), and hides
// the path and query of the URLs the webhooks' versions kept.
var URLMigration = db.Migration{
	Name: "2026_12_11_000100_encrypt_pannier_webhook_urls",
	Run: func(ctx context.Context) error {
		if err := lschema.Alter(ctx, Table, func(t *lschema.Blueprint) {
			t.Text("url").Change()
		}); err != nil {
			return err
		}
		var hooks []struct {
			ID  string `db:"id"`
			URL string `db:"url"`
		}
		if err := db.Table(Table).Select("id", "url").GetInto(ctx, &hooks); err != nil {
			return err
		}
		for _, w := range hooks {
			if !plainURL(w.URL) {
				continue
			}
			sealed, err := SealURL(ctx, w.URL)
			if err != nil {
				return err
			}
			if _, err := db.Table(Table).WhereEq("id", w.ID).Update(ctx, db.Values{"url": sealed}); err != nil {
				return err
			}
		}
		return MaskVersionURLs(ctx)
	},
}

// DeclaredMigration adds declared_key (ADR 0045, phase 4): the name a
// webhook declared in the application's code has there, unique so that
// two servers starting at once cannot both add it; null for a webhook made
// in the admin, the command or the local API.
var DeclaredMigration = db.Migration{
	Name: "2026_12_11_000300_add_declared_key_to_pannier_webhooks",
	Run: func(ctx context.Context) error {
		return lschema.Alter(ctx, Table, func(t *lschema.Blueprint) {
			t.String("declared_key").Length(80).Nullable().Unique()
		})
	},
}

// plainURL reports whether a url column holds a URL in the clear.
func plainURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// MaskVersionURLs hides the path and query of the URLs kept in the
// webhooks' versions, which keep only MaskURL's form from 2026-12-11.
func MaskVersionURLs(ctx context.Context) error {
	var versions []struct {
		ID       string                  `db:"id"`
		Snapshot db.JSON[map[string]any] `db:"snapshot"`
	}
	if err := db.Table(version.Table).Select("id", "snapshot").WhereEq("subject", access.Webhooks).GetInto(ctx, &versions); err != nil {
		return err
	}
	for _, v := range versions {
		raw, _ := v.Snapshot.V["url"].(string)
		if !plainURL(raw) || MaskURL(raw) == raw {
			continue
		}
		snap := v.Snapshot.V
		snap["url"] = MaskURL(raw)
		if _, err := db.Table(version.Table).WhereEq("id", v.ID).Update(ctx, db.Values{"snapshot": db.NewJSON(snap)}); err != nil {
			return err
		}
	}
	return nil
}

// ready remembers, per database, that the tables exist.
var ready sync.Map

// Ready reports whether the tables exist, so a site that has not run
// pannier:migrate yet writes and sends nothing.
func Ready(ctx context.Context) bool {
	key := ""
	func() {
		defer func() { _ = recover() }()
		key = config.From(ctx).Database.Default
	}()
	if v, ok := ready.Load(key); ok && v.(bool) {
		return true
	}
	ok := audit.Ready(ctx, Table) && audit.Ready(ctx, EventsTable) && audit.Ready(ctx, MessagesTable)
	if ok {
		ready.Store(key, true)
	}
	return ok
}

// utc returns t in UTC to the microsecond, as the databases keep it.
func utc(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func jsonList(raw string) []string {
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func jsonMap(raw *string) map[string]string {
	out := map[string]string{}
	if raw != nil {
		_ = json.Unmarshal([]byte(*raw), &out)
	}
	return out
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
