package accounts

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/brand"
)

// Migrations create the users, tokens and roles tables. Laravel Go's
// migrate command runs them with the application's own migrations, and
// pannier:migrate runs them before planning the collection tables.
var Migrations = append(append(baseMigrations, roleMigrations...), tokenIPMigration, userLanguageMigration, userDeactivationMigration, LinksMigration, tokenLifecycleMigration, tokenAudienceMigration, PasskeysMigration, FactorsMigration)

// tokenLifecycleMigration adds what ADR 0031's phase 2 gives tokens and
// users. On tokens: expires_at (NULL never expires, as every token made
// before it), permissions (the scopes; NULL is the role alone), rate_limit
// (requests a minute; NULL uses the site's), the previous secret's hash and
// when it stops working (rotation's grace period), rotated_at, and
// expiry_notice, which expiry notification was sent. On users: kind,
// "person" or "service".
//
// ADR 0039's agent tokens add an audience column beside these
// (tokenAudienceMigration).
var tokenLifecycleMigration = db.Migration{
	Name: "2026_12_09_000140_add_expiry_scopes_and_rotation_to_pannier_tokens",
	Run: func(ctx context.Context) error {
		if err := schema.Alter(ctx, brand.Table("tokens"), func(table *schema.Blueprint) {
			table.Timestamp("expires_at").Nullable().Index()
			table.JSON("permissions").Nullable()
			table.Integer("rate_limit").Nullable()
			table.String("previous_hash").Length(64).Nullable().Unique()
			table.Timestamp("previous_expires_at").Nullable()
			table.Timestamp("rotated_at").Nullable()
			table.String("expiry_notice").Length(20).Nullable()
		}); err != nil {
			return err
		}
		return schema.Alter(ctx, brand.Table("users"), func(table *schema.Blueprint) {
			table.String("kind").Length(20).Default(KindPerson)
		})
	},
}

// tokenAudienceMigration adds agent tokens (ADR 0039): audience, "api"
// (every token made before it) or "agent", and private, the collections
// whose private fields an agent token may read (NULL for none).
var tokenAudienceMigration = db.Migration{
	Name: "2026_12_09_000610_add_audience_to_pannier_tokens",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, brand.Table("tokens"), func(table *schema.Blueprint) {
			table.String("audience").Length(20).Default(AudienceAPI)
			table.JSON("private").Nullable()
		})
	},
}

// userDeactivationMigration adds deactivation and the session epoch (ADR
// 0038): deactivated_at is NULL for an active user, and session_epoch
// counts the times the user was signed out everywhere.
var userDeactivationMigration = db.Migration{
	Name: "2026_12_09_000120_add_deactivation_to_pannier_users",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, brand.Table("users"), func(table *schema.Blueprint) {
			table.Timestamp("deactivated_at").Nullable()
			table.Integer("session_epoch").Default(0)
		})
	},
}

// userLanguageMigration adds the admin language a user chose (ADR 0036);
// NULL is "Automatic".
var userLanguageMigration = db.Migration{
	Name: "2026_12_09_000100_add_language_to_pannier_users",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, brand.Table("users"), func(table *schema.Blueprint) {
			table.String("language").Length(MaxLanguageLength).Nullable()
		})
	},
}

// tokenIPMigration adds the address a token was last used from (ADR 0031).
var tokenIPMigration = db.Migration{
	Name: "2026_12_08_000082_add_last_used_ip_to_pannier_tokens",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, brand.Table("tokens"), func(table *schema.Blueprint) {
			table.String("last_used_ip").Length(45).Nullable()
		})
	},
}

var baseMigrations = []db.Migration{
	{Name: "2026_12_07_000002_create_pannier_users_table", Run: func(ctx context.Context) error {
		return schema.Create(ctx, brand.Table("users"), func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("name")
			table.String("email").Unique()
			table.String("role").Length(20)
			table.String("password")
			table.RememberToken()
			table.Timestamps()
		})
	}},
	{Name: "2026_12_07_000003_create_pannier_tokens_table", Run: func(ctx context.Context) error {
		return schema.Create(ctx, brand.Table("tokens"), func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("user_id").Index()
			table.Foreign("user_id").References(brand.Table("users"), "id").CascadeOnDelete()
			table.String("name")
			table.String("role").Length(20)
			table.String("hash").Length(64).Unique()
			table.Timestamp("last_used_at").Nullable()
			table.Timestamps()
		})
	}},
}

func schemaCreateRoles(ctx context.Context) error {
	return schema.Create(ctx, brand.Table("roles"), func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.String("name").Length(40).Unique()
		table.String("label").Length(80)
		table.Text("description")
		table.Boolean("super")
		table.JSON("permissions")
		// The content locales the role may write (ADR 0029). Databases
		// created before it get the column from addRoleLocales.
		table.JSON("locales").Nullable()
		// Field rules (ADR 0043); older databases get the column from
		// addRoleFields.
		table.JSON("fields").Nullable()
		// "Require two-step sign-in" (ADR 0038, note of 2026-12-11), off by
		// default; older databases get the column from
		// addRoleRequireSecondFactor.
		table.Boolean("require_second_factor").Default(false)
		table.Timestamps()
	})
}

func widenRoleColumns(ctx context.Context) error {
	for _, name := range []string{"users", "tokens"} {
		if err := schema.Alter(ctx, brand.Table(name), func(table *schema.Blueprint) {
			table.String("role").Length(40).Change()
		}); err != nil {
			return err
		}
	}
	return nil
}
