package pannier

import (
	"context"
	"slices"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"

	"github.com/panniercms/pannier/schema"
)

// Payments is the payment machinery that Config.Payments installs (ADR
// 0050, "the payment machinery moves into Pannier"): a value made by
// payments.New, from github.com/panniercms/pannier/payments. Pannier does
// not import that package, so an application that takes no payments does
// not compile it; it asks the value for its parts once, in New. See
// docs/payments.md.
type Payments interface {
	PaymentsParts() PaymentsParts
}

// PaymentsParts are what payments.New gives Pannier to install. They are
// the payments package's, not the application's to fill in.
type PaymentsParts struct {
	// Check checks the payments' collections against the application's,
	// in New.
	Check func(*schema.Registry) error
	// Hooks keep a payable record's hold and checkouts in step with it.
	// They run after the application's own.
	Hooks []Hook
	// Workflows are the hold's process, registered as Config.BackgroundWorkflows'.
	Workflows []any
	// Migrations create the payments' ledger. Pannier's migrations
	// include them, and the workflow tables, only for an application with
	// payments.
	Migrations []db.Migration
	// Schedule adds the payments' scheduled tasks.
	Schedule func(context.Context, *schedule.Schedule)
	// Routes adds the provider's webhook, among the bare routes (no
	// session, no CSRF token: the provider's signature authenticates it).
	Routes func(*routing.Router, *config.Config)
}

// Payments returns the payments Config.Payments installed, or nil. The
// payments package finds itself through it (payments.From).
func (g *Pannier) Payments() Payments { return g.cfg.Payments }

// checkPayments asks Config.Payments for its parts, once, and checks them
// against the collections. Without payments there are none.
func checkPayments(reg *schema.Registry, p Payments) (PaymentsParts, error) {
	if p == nil {
		return PaymentsParts{}, nil
	}
	parts := p.PaymentsParts()
	if parts.Check != nil {
		if err := parts.Check(reg); err != nil {
			return PaymentsParts{}, err
		}
	}
	return parts, nil
}

// workflows are the application's workflows and the payments' hold.
func (g *Pannier) workflows() []any {
	//nolint:staticcheck // the deprecated name works until 0.8 (ADR 0056)
	return slices.Concat(g.cfg.BackgroundWorkflows, g.cfg.Workflows, g.payments.Workflows)
}
