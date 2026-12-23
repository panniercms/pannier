// Package commands holds Pannier's console commands that act on the
// installation as a whole: pannier:migrate, user, token, role, workflow,
// generate, publish-due, references, paths, translations, media, audit,
// notifications, tokens and accounts, and pannier:doctor's look at the
// generated Go types. The root package registers them with what they read
// (Install). The commands of a feature with a package of its own sit with
// it: backup and restore in internal/backup, mail in internal/mailsvc,
// webhooks in internal/webhooksvc, doctor in internal/doctor.
package commands

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/gogen"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/tsgen"
	"github.com/panniercms/pannier/internal/webhooksvc"
	"github.com/panniercms/pannier/schema"
)

// Install is what the commands read from the installation.
type Install struct {
	Store *store.Store
	// Migrations are Pannier's own migrations.
	Migrations []db.Migration
	// Admin makes the links and invitations the user and accounts
	// commands print and send.
	Admin *adminui.Handlers
	// AuditRetention is Config.AuditRetention with its default.
	AuditRetention time.Duration
	// Translations are Config.AdminTranslations, read, TranslationsSet
	// says the application gave some, and AppLabels are the labels it
	// writes in Go beyond the collections'.
	Translations    *labels.Translations
	TranslationsSet bool
	AppLabels       []schema.LabelText
	// OpenAPI builds the OpenAPI document; TypeScript and Go are the
	// generators' options.
	OpenAPI    func() map[string]any
	TypeScript tsgen.Options
	Go         gogen.Options
	// SyncDeclared brings the webhooks declared in code into the
	// database, and SchemaApplied writes the webhooks' schema.applied,
	// after pannier:migrate.
	SyncDeclared  func(context.Context) (webhooksvc.Sync, error)
	SchemaApplied func(context.Context, store.PlanCollections) error
	// RedirectsNeedLocales says the redirects are about to get a Language,
	// and FillRedirectLocales gives the automatic ones theirs (ADR 0033).
	RedirectsNeedLocales func(context.Context) (bool, error)
	FillRedirectLocales  func(context.Context) (int, error)
	// PublishDueTask names pannier:publish-due, and PublishDue runs it.
	PublishDueTask string
	PublishDue     func(context.Context) (store.DueResult, error)
	// Notifier tells people of expiring tokens.
	Notifier *notifications.Notifier
}

// Registry returns the collections.
func (inst *Install) Registry() *schema.Registry { return inst.Store.Registry() }

// Commands returns the commands, ready to register.
func (inst *Install) Commands() []laravel.Command {
	return []laravel.Command{
		&migrateCommand{inst: inst},
		&userCommand{inst: inst},
		&tokenCommand{inst: inst},
		&roleCommand{},
		&workflowCommand{inst: inst},
		&generateCommand{inst: inst},
		&translationsCommand{inst: inst},
		&publishDueCommand{inst: inst},
		&referencesCommand{inst: inst},
		&pathsCommand{inst: inst},
		&mediaCommand{inst: inst},
		&auditCommand{inst: inst},
		&notificationsCommand{inst: inst},
		&accountsCommand{inst: inst},
		&tokensCommand{inst: inst},
	}
}
