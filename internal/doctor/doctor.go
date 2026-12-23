// Package doctor holds pannier:doctor (ADR 0008): the checks that the
// installation can start and run, each with a fix for what cannot, and the
// report. The admin's System page runs the same checks.
//
// The checks here need only the configuration, the database and the store.
// The root package adds the ones that read a feature's own state (site
// routes, redirects, forms, mail, webhooks, agents), written as functions
// with the same signature, and lists them all in the order the report
// shows them.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// The statuses of a result.
const (
	StatusOK   = "ok"
	StatusWarn = "warn"
	StatusFail = "fail"
)

// Result is one line of the report. Fix says what to do and is set for
// every result that is not ok.
type Result struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

// OK is a result that needs nothing done.
func OK(name, format string, args ...any) Result {
	return Result{Name: name, Status: StatusOK, Message: fmt.Sprintf(format, args...)}
}

// Warn is a result worth fixing that does not stop the installation.
func Warn(name, message, fix string) Result {
	return Result{Name: name, Status: StatusWarn, Message: message, Fix: fix}
}

// Fail is a result that stops the installation from working.
func Fail(name, message, fix string) Result {
	return Result{Name: name, Status: StatusFail, Message: message, Fix: fix}
}

// Check is one entry of the report: a title and the function that runs
// it. To add one, write a function with this signature and list it where
// the root package builds the list (doctor.go).
type Check struct {
	Title string
	Run   func(*Env) []Result
}

// Env is what the checks look at.
type Env struct {
	Ctx    context.Context
	Config *config.Config
	DB     *db.DB
	Dir    string        // where the command runs, for the source checks
	Wait   time.Duration // how long a database or network check may take
	// Page is set when the admin's System page runs the checks: the
	// database is named without its address there.
	Page bool
	// Cache is the store Cache probes; nil is the application's.
	Cache *cache.Cache
	// Network lets checks reach other hosts: pannier:doctor --network
	// resolves each webhook's URL and makes a TLS handshake.
	Network bool

	// What the installation gives the checks.

	// Store is Pannier's store.
	Store *store.Store
	// Migrations are Pannier's own migrations.
	Migrations []db.Migration
	// MediaDisk is the media library's disk, and AdminPath where the admin
	// is served.
	MediaDisk, AdminPath string
	// AdminLanguage and AdminLanguages are the Config's.
	AdminLanguage  string
	AdminLanguages []string
	// Translations are the application's label translations, and
	// AppLabels the labels it writes in Go beyond the collections'.
	Translations *labels.Translations
	AppLabels    []schema.LabelText
	// SeedPublished counts the published records each seed made.
	SeedPublished func(context.Context) (map[string]int, error)

	pinged *error // the memoised result of reaching the database
}

// Reach pings the database once and remembers the answer.
func (e *Env) Reach() error {
	if e.pinged != nil {
		return *e.pinged
	}
	var err error
	if e.DB == nil {
		err = errors.New("no database connection")
	} else {
		ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
		defer cancel()
		err = e.DB.Pool().PingContext(ctx)
	}
	e.pinged = &err
	return err
}

// Run runs every check.
func Run(e *Env, checks []Check) []Result {
	var results []Result
	for _, check := range checks {
		results = append(results, check.Run(e)...)
	}
	return results
}

// Command checks that the installation can start and run, and says how to
// fix what cannot. It changes nothing.
type Command struct {
	// Env returns the installation's environment for ctx, and Checks the
	// list to run.
	Env    func(ctx context.Context) *Env
	Checks func() []Check

	json    bool
	network bool
	port    bool
}

func (*Command) Name() string { return brand.Slug + ":doctor" }
func (*Command) Description() string {
	return "Check the configuration, database, migrations, directories and port, and print a fix for each problem"
}

func (d *Command) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&d.json, "json", false, "Print the results as JSON")
	flags.BoolVar(&d.port, "port", false, "Only check that the server's port is free: silent when it is, and an error that says what to change when it is not")
	flags.BoolVar(&d.network, "network", false, "Also reach other hosts: resolve each webhook's URL and check its TLS, and read the mail From domain's SPF, DKIM and DMARC records")
}

func (d *Command) Run(ctx context.Context, c *console.Console) error {
	if d.port {
		return PortFree(config.From(ctx))
	}
	dir, _ := os.Getwd()
	e := d.Env(ctx)
	e.Ctx, e.Config, e.DB, e.Dir, e.Wait, e.Network = ctx, config.From(ctx), db.From(ctx), dir, 5*time.Second, d.network
	return Report(c, Run(e, d.Checks()), d.json)
}

// Report prints the results, as JSON when asJSON is set, and fails the
// command when one failed.
func Report(c *console.Console, results []Result, asJSON bool) error {
	warned, failed := 0, 0
	for _, r := range results {
		switch r.Status {
		case StatusWarn:
			warned++
		case StatusFail:
			failed++
		}
	}
	if asJSON {
		out, err := json.MarshalIndent(struct {
			OK     bool     `json:"ok"`
			Checks []Result `json:"checks"`
		}{failed == 0, results}, "", "  ")
		if err != nil {
			return err
		}
		c.Line(string(out))
	} else {
		for _, r := range results {
			c.Linef("%-4s  %-20s %s", r.Status, r.Name, r.Message)
			if r.Fix != "" {
				c.Linef("      %-20s fix: %s", "", r.Fix)
			}
		}
		c.NewLine()
		c.Linef("%s, %s, %s", cli.Counted(len(results), "check", "checks"), cli.Counted(warned, "warning", "warnings"), cli.Counted(failed, "failure", "failures"))
	}
	if failed > 0 {
		return console.Exit(1)
	}
	return nil
}

// NotSet writes an empty setting as "not set".
func NotSet(s string) string {
	if s == "" {
		return "not set"
	}
	return s
}
