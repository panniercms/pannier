package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/gogen"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/tsgen"
)

// migrateCommand creates Pannier's own tables and brings collection tables
// in line with the models.
type migrateCommand struct {
	inst             *Install
	allowDestructive bool
	dryRun           bool
}

func (*migrateCommand) Name() string { return brand.Slug + ":migrate" }
func (*migrateCommand) Description() string {
	return "Create Pannier's tables, then show and apply the changes that make collection tables match the models"
}

func (m *migrateCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&m.allowDestructive, "allow-destructive", false, "Apply steps that delete data, such as dropping a column")
	flags.BoolVar(&m.dryRun, "dry-run", false, "Show the plan without changing the database")
}

func (m *migrateCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	if err := m.run(ctx, c); err != nil {
		return err
	}
	if m.dryRun {
		return nil
	}
	// Webhooks declared in code (ADR 0045, phase 4) follow the code on
	// every deploy.
	sync, err := m.inst.SyncDeclared(ctx)
	if n := sync.Added + sync.Updated + sync.Rotated + sync.Removed; n > 0 {
		c.Successf("Brought the webhooks declared in code up to date: %d added, %d updated, %d with a new secret, %d removed.", sync.Added, sync.Updated, sync.Rotated, sync.Removed)
	}
	return err
}

func (m *migrateCommand) run(ctx context.Context, c *console.Console) error {
	migrator := db.Migrator{DB: db.From(ctx), Migrations: m.inst.Migrations}
	migrated := 0
	if m.dryRun {
		statuses, err := migrator.Status(ctx)
		if err != nil {
			return err
		}
		for _, st := range statuses {
			if st.Registered && st.Batch == 0 {
				c.Linef("[safe] Run %s", st.Name)
			}
		}
	} else {
		n, err := migrator.Migrate(ctx)
		if err != nil {
			return err
		}
		migrated = n
		if n > 0 {
			c.Successf("Created or updated %s's own tables (%s).", brand.Name, cli.Counted(n, "migration", "migrations"))
		}
	}

	plan, err := store.PlanMigration(ctx, m.inst.Registry())
	if err != nil {
		return err
	}
	if plan.Empty() {
		c.Success("Collection tables match the models.")
		if m.dryRun {
			return reportHiddenValues(ctx, c, m.inst.Store)
		}
		if migrated > 0 {
			return m.inst.RecordSchemaApplied(ctx, migrated, nil, store.PlanCollections{}, false)
		}
		return nil
	}
	for _, step := range plan.Steps {
		switch step.Risk {
		case store.Refused:
			c.Errorf("[refused] %s", step.Summary)
		case store.Destructive:
			c.Warnf("[destructive] %s", step.Summary)
		case store.Risky:
			c.Linef("[risky] %s", step.Summary)
		default:
			c.Linef("[safe] %s", step.Summary)
		}
	}
	if m.dryRun {
		return reportHiddenValues(ctx, c, m.inst.Store)
	}
	fillLocales, err := m.inst.RedirectsNeedLocales(ctx)
	if err != nil {
		return err
	}
	if err := plan.Apply(ctx, m.allowDestructive); err != nil {
		if errors.Is(err, store.ErrRefused) {
			c.Error("Nothing was changed: the plan holds a change Pannier does not make. Follow the refused step's advice, then run again.")
			return console.Exit(1)
		}
		if errors.Is(err, store.ErrDestructive) {
			c.Error("Nothing was changed: this plan deletes data. Review it, then run again with --allow-destructive.")
			return console.Exit(1)
		}
		return err
	}
	c.Successf("Applied %s.", cli.Counted(len(plan.Steps), "step", "steps"))
	if fillLocales {
		// Redirects got a Language (ADR 0033): the automatic ones made
		// before say which language's address moved, where that is certain.
		n, err := m.inst.FillRedirectLocales(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			c.Successf("Gave %s the language of the address that moved.", cli.Counted(n, "automatic redirect", "automatic redirects"))
		}
	}
	return m.inst.RecordSchemaApplied(ctx, migrated, plan.Steps, plan.Collections, m.allowDestructive)
}

// reportHiddenValues says, for a dry run, how many records hold values
// that rules added since now hide (ADR 0041). They stay until each record
// is saved; clearing them in bulk would write versions nobody asked for.
func reportHiddenValues(ctx context.Context, c *console.Console, s *store.Store) error {
	counts, err := s.HiddenValueCounts(ctx)
	if err != nil {
		return err
	}
	for _, line := range cli.HiddenValueLines(counts) {
		c.Linef("[note] %s", line)
	}
	return nil
}

// RecordSchemaApplied records a run of pannier:migrate that changed the
// database: Pannier's own migrations, and the steps of the collections'
// plan. The webhooks' schema.applied names the collections it added,
// changed and removed.
func (inst *Install) RecordSchemaApplied(ctx context.Context, migrations int, steps []store.Step, changes store.PlanCollections, destructive bool) error {
	list := make([]map[string]any, 0, len(steps))
	for _, s := range steps {
		list = append(list, map[string]any{"risk": s.Risk.String(), "summary": s.Summary})
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := audit.Record(ctx, audit.Event{Event: audit.SchemaApplied, Data: map[string]any{
			"migrations": migrations, "steps": list, "allow_destructive": destructive,
		}}.Actor(cli.SystemActor(cli.CommandLine))); err != nil {
			return err
		}
		return inst.SchemaApplied(ctx, changes)
	})
}

// userCommand creates a user, invites someone, or makes a reset link for,
// deactivates, reactivates or signs out an existing user (ADR 0038).
type userCommand struct {
	inst                            *Install
	name, role, password            string
	deactivate, reactivate, signOut bool
	invite, reset, mail             bool
	service                         bool
	// removeFactor removes the user's second factor (ADR 0038, phase 2b),
	// for someone who lost their phone and their recovery codes.
	removeFactor bool
	// transfer is the email address of the user to give every record of
	// the user's to, or "nobody" (ADR 0043).
	transfer string
}

func (*userCommand) Name() string { return brand.Slug + ":user" }
func (*userCommand) Description() string {
	return "Create a user who can sign in to the admin, invite someone, or make a reset link for, deactivate, reactivate, sign out, remove the second factor of or transfer the records of an existing user"
}

func (*userCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "email", Description: "The user's email address", Required: true}}
}

func (u *userCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&u.name, "name", "", "The user's `name` (defaults to the part of the email before @)")
	flags.StringVar(&u.role, "role", "admin", "The user's `role`, such as admin, editor or viewer (roles are edited in the admin)")
	flags.StringVar(&u.password, "password", "", "The `password`; leave empty to generate one and print it once")
	flags.BoolVar(&u.deactivate, "deactivate", false, "Deactivate the existing user: they cannot sign in, and their sessions and API tokens stop until they are reactivated")
	flags.BoolVar(&u.reactivate, "reactivate", false, "Reactivate the existing, deactivated user")
	flags.BoolVar(&u.signOut, "sign-out", false, "Sign the existing user out everywhere; their API tokens keep working")
	flags.BoolVar(&u.invite, "invite", false, "Invite the address with --role instead of creating the user: print a link that works once, for 7 days")
	flags.BoolVar(&u.mail, "mail", false, "With --invite: email the invitation instead of printing the link (needs mail set up)")
	flags.BoolVar(&u.reset, "reset", false, "Print a password reset link for the existing user, which works once, for 24 hours")
	flags.BoolVar(&u.service, "service", false, "Create a service account: it cannot sign in, has no password, and owns API tokens that outlive people leaving")
	flags.BoolVar(&u.removeFactor, "remove-second-factor", false, "Remove the existing user's second factor (their authenticator app and recovery codes), so they sign in with their password alone and can set it up again")
	flags.StringVar(&u.transfer, "transfer-records", "", "Give every record the existing user owns to the user with this `email` address, or to nobody")
}

func (u *userCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	if len(c.Args) != 1 {
		return console.Usagef("give the user's email address, such as: %s:user ada@example.com", brand.Slug)
	}
	email := c.Args[0]
	switch actions := countTrue(u.deactivate, u.reactivate, u.signOut, u.invite, u.reset, u.removeFactor, u.transfer != ""); {
	case actions > 1:
		return console.Usagef("give one of --invite, --reset, --deactivate, --reactivate, --sign-out, --remove-second-factor and --transfer-records")
	case u.service && (actions > 0 || u.mail):
		return console.Usagef("--service creates a service account; leave out the other actions")
	case u.mail && !u.invite:
		return console.Usagef("--mail goes with --invite")
	case u.invite && u.password != "":
		return console.Usagef("an invited person chooses their own password: leave out --password")
	case u.invite:
		return u.inviteUser(ctx, c, email)
	case actions == 1:
		return u.change(ctx, c, email)
	}
	name := u.name
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	if u.service {
		if u.password != "" {
			return console.Usagef("a service account has no password: leave out --password")
		}
		user, err := accounts.CreateServiceAccount(ctx, cli.SystemActor(cli.CommandLine), accounts.NewServiceAccount{
			Name: name, Email: email, Role: access.Role(u.role),
		})
		if err != nil {
			return cli.Explain(c, err)
		}
		c.Successf("Created the service account %s (%s) with the %s role. It cannot sign in.", user.Name, user.Email, user.Role)
		c.Linef("Create its tokens with: %s:token %s --name \"…\"", brand.Slug, user.Email)
		return nil
	}
	password, generated := u.password, false
	if password == "" {
		password, generated = cli.RandomPassword(), true
	}
	user, err := accounts.CreateUser(ctx, cli.SystemActor(cli.CommandLine), accounts.NewUser{
		Name: name, Email: email, Password: password, Role: access.Role(u.role),
	})
	if err != nil {
		return cli.Explain(c, err)
	}
	c.Successf("Created %s (%s) with the %s role.", user.Email, user.Name, user.Role)
	if generated {
		c.Linef("Password, shown only once: %s", password)
	}
	return nil
}

// change deactivates, reactivates or signs out the user with this email
// address, as the system with the command's origin.
func (u *userCommand) change(ctx context.Context, c *console.Console, email string) error {
	user, err := accounts.FindUserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("no user has that email address")
	} else if err != nil {
		return err
	}
	actor := cli.SystemActor(cli.CommandLine)
	switch {
	case u.reset:
		return u.resetLink(ctx, c, user)
	case u.deactivate:
		if !user.Active() {
			c.Linef("%s is already deactivated.", user.Email)
			return nil
		}
		if _, err := accounts.DeactivateUser(ctx, actor, user.ID); err != nil {
			return cli.Explain(c, err)
		}
		c.Successf("Deactivated %s (%s). They are signed out everywhere, and their API tokens stop until they are reactivated.", user.Email, user.Name)
	case u.reactivate:
		if user.Active() {
			c.Linef("%s is not deactivated.", user.Email)
			return nil
		}
		if _, err := accounts.ReactivateUser(ctx, actor, user.ID); err != nil {
			return cli.Explain(c, err)
		}
		c.Successf("Reactivated %s (%s). They can sign in with their password, and their API tokens work again.", user.Email, user.Name)
	case u.signOut:
		if _, err := accounts.SignOutEverywhere(ctx, actor, user.ID, false); err != nil {
			return err
		}
		c.Successf("Signed %s (%s) out everywhere. Their API tokens keep working.", user.Email, user.Name)
	case u.removeFactor:
		_, removed, err := accounts.RemoveSecondFactor(ctx, actor, user.ID)
		if err != nil {
			return cli.Explain(c, err)
		}
		if !removed {
			c.Linef("%s has no second factor.", user.Email)
			return nil
		}
		c.Successf("Removed the second factor of %s (%s). They sign in with their password alone until they set it up again on Account.", user.Email, user.Name)
	case u.transfer != "":
		return u.transferRecords(ctx, c, user)
	}
	return nil
}

// transferRecords gives every record user owns to the user --transfer-records
// names, or to nobody (ADR 0043).
func (u *userCommand) transferRecords(ctx context.Context, c *console.Console, user accounts.User) error {
	to, who := "", "nobody"
	if u.transfer != "nobody" {
		next, err := accounts.FindUserByEmail(ctx, u.transfer)
		if errors.Is(err, store.ErrNotFound) {
			return errors.New("no user has the email address given to --transfer-records; give another, or nobody")
		} else if err != nil {
			return err
		}
		to, who = next.ID, next.Email
	}
	out, err := accounts.TransferRecords(ctx, u.inst.Store, cli.SystemActor(cli.CommandLine), user.ID, to)
	if err != nil {
		return cli.Explain(c, err)
	}
	c.Successf("Gave %d record(s) of %s (%s) to %s.", out.Total(), user.Email, user.Name, who)
	return nil
}

func countTrue(flags ...bool) int {
	n := 0
	for _, f := range flags {
		if f {
			n++
		}
	}
	return n
}

// tokenCommand issues an API token for a user, or rotates one (ADR 0031).
type tokenCommand struct {
	inst                *Install
	notifyExpiring      bool
	name, role, expires string
	allow               permissionFlag
	rateLimit           int
	rotate              bool
	grace               time.Duration
	agent               bool
	private             string
}

func (*tokenCommand) Name() string { return brand.Slug + ":token" }
func (*tokenCommand) Description() string {
	return "Create an API token for a user or service account, rotate a token's secret, or notify the owners of tokens about to expire"
}

func (*tokenCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "user", Description: "The email address or ID of the token's user; with --rotate, the token's ID; with --notify-expiring, nothing"}}
}

func (t *tokenCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&t.name, "name", "API token", "A `name` that says what the token is for")
	flags.StringVar(&t.role, "role", "", "The token's `role`; defaults to the user's role and cannot exceed it")
	flags.StringVar(&t.expires, "expires", "", "How many `days` the token works, or never (default "+strconv.Itoa(accounts.DefaultTokenLifetime)+"; with --rotate, the token's lifetime so far)")
	flags.Var(&t.allow, "allow", "Narrow the token to `subject=actions`, such as articles=read or *=read; repeat for more subjects. Without it the token may do what its role allows")
	flags.IntVar(&t.rateLimit, "rate-limit", 0, "The most `requests` a minute the token may make; 0 uses the site's TokenRateLimit")
	flags.BoolVar(&t.rotate, "rotate", false, "Give the existing token a new secret with the same settings, and print it once")
	flags.DurationVar(&t.grace, "grace", accounts.DefaultRotationGrace, "With --rotate: how long the old secret keeps working, such as 24h; 0 stops it at once")
	flags.BoolVar(&t.agent, "agent", false, "Make an agent token for the MCP endpoint and pannier:mcp (ADR 0039), not an API token. Without --allow it may read, create and update every collection and read and upload media, as its role allows: never publish or delete (default expiry "+strconv.Itoa(accounts.DefaultAgentTokenLifetime)+" days)")
	flags.BoolVar(&t.notifyExpiring, "notify-expiring", false, "Notify the owners of tokens that expire soon or have expired, as the scheduler does daily")
	flags.StringVar(&t.private, "private", "", "With --agent: the `collections` whose private fields the agent may read, comma-separated, or * for every one")
}

func (t *tokenCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	if t.notifyExpiring {
		if len(c.Args) > 0 {
			return console.Usagef("--notify-expiring is for every token: give no user")
		}
		return notifyExpiring(ctx, c, t.inst)
	}
	if len(c.Args) != 1 {
		return console.Usagef("give the email address or ID of the token's user, or with --rotate the token's ID")
	}
	days := accounts.DefaultTokenLifetime
	if t.agent {
		days = accounts.DefaultAgentTokenLifetime
	}
	if t.expires != "" {
		var err error
		if days, err = lifetimeFlag(t.expires); err != nil {
			return err
		}
	}
	if t.rotate {
		r := accounts.Rotation{Grace: t.grace}
		if t.expires != "" {
			r.ExpiresIn = &days
		}
		plain, tok, err := accounts.RotateToken(ctx, cli.SystemActor(cli.CommandLine), c.Args[0], r)
		if errors.Is(err, store.ErrNotFound) {
			return errors.New("no token has that ID")
		} else if err != nil {
			return cli.Explain(c, err)
		}
		c.Successf("Rotated token %q.%s", tok.Name, tokenExpiry(tok))
		if tok.PreviousExpiresAt != nil {
			c.Linef("The old secret works until %s.", tok.PreviousExpiresAt.UTC().Format("2006-01-02 15:04 UTC"))
		}
		c.Linef("Token, shown only once: %s", plain)
		return nil
	}
	user, err := accounts.FindUserByEmail(ctx, c.Args[0])
	if errors.Is(err, store.ErrNotFound) {
		user, err = accounts.FindUser(ctx, c.Args[0])
	}
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("no user has that email address or ID")
	} else if err != nil {
		return err
	}
	role := access.Role(t.role)
	if role == "" {
		role = access.Role(user.Role)
	}
	in := accounts.TokenInput{Name: t.name, Role: role, ExpiresIn: days, RateLimit: t.rateLimit}
	if len(t.allow) > 0 {
		in.Scopes = map[string][]access.Action(t.allow)
	}
	if t.agent {
		in.Audience = accounts.AudienceAgent
		if in.Name == "API token" {
			in.Name = "Agent token"
		}
		for name := range strings.SplitSeq(t.private, ",") {
			if name = strings.TrimSpace(name); name != "" {
				in.Private = append(in.Private, name)
			}
		}
	} else if t.private != "" {
		return console.Usagef("--private is for agent tokens; add --agent")
	}
	plain, tok, err := accounts.CreateToken(ctx, cli.SystemActor(cli.CommandLine), user, in)
	if err != nil {
		return cli.Explain(c, err)
	}
	owner := user.ContactEmail()
	if owner == "" {
		owner = user.Name
	}
	kind := "token"
	if tok.Agent() {
		kind = "agent token"
	}
	c.Successf("Created %s %q with the %s role for %s.%s", kind, tok.Name, role, owner, tokenExpiry(tok))
	c.Linef("Token, shown only once: %s", plain)
	return nil
}

// lifetimeFlag reads --expires: a number of days, or never.
func lifetimeFlag(v string) (int, error) {
	if strings.EqualFold(strings.TrimSpace(v), "never") {
		return 0, nil
	}
	days, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || days < 1 || days > accounts.MaxTokenLifetime {
		return 0, console.Usagef("--expires takes a number of days from 1 to %d, or never", accounts.MaxTokenLifetime)
	}
	return days, nil
}

// tokenExpiry says when a token stops working, after a sentence.
func tokenExpiry(t accounts.Token) string {
	if t.ExpiresAt == nil {
		return " It never expires."
	}
	return " It expires on " + t.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC") + "."
}

// roleCommand creates a role, or replaces an existing role's permissions.
// Roles are usually edited in the admin; the command is for scripts,
// deployments and agents.
type roleCommand struct {
	label, description string
	super              bool
	allow              permissionFlag
	locales            string
	// requireSecondFactor is --require-second-factor (ADR 0038, note of
	// 2026-12-11): unset keeps an existing role's setting.
	requireSecondFactor optionalBool
}

func (*roleCommand) Name() string { return brand.Slug + ":role" }
func (*roleCommand) Description() string {
	return "Create a role, or replace the permissions of an existing one"
}

func (*roleCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "name", Description: "The role's name, such as author", Required: true}}
}

func (rc *roleCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&rc.label, "label", "", "The `label` shown in the admin (defaults to the name)")
	flags.StringVar(&rc.description, "description", "", "A `sentence` saying who the role is for")
	flags.BoolVar(&rc.super, "super", false, "Allow everything, including managing users and roles")
	flags.StringVar(&rc.locales, "locales", "", "Limit writes to these `locales`, such as de,el (ADR 0029); the default is every locale")
	flags.Var(&rc.requireSecondFactor, "require-second-factor", "Require two-step sign-in (an authenticator app or a passkey) for the role's people; --require-second-factor=false turns it off. Off by default; API tokens are not affected")
	flags.Var(&rc.allow, "allow", "Grant `subject=actions`, such as articles=read,create,update or *=read, or for own records only, such as articles=read,update:own; repeat for more subjects ("+access.Users+" and "+access.Roles+" are Pannier's users and roles, "+access.Workflows+" its review workflows, "+access.Webhooks+" its webhooks, "+access.Calendars+" its calendar feeds and imports, "+access.Jobs+" its background jobs, "+access.Dashboard+"=update sets the default dashboard, "+access.RecordActions+"=run runs every record action, "+access.RecordActions+"/<id>=run one and "+access.AI+"=use uses AI in the editor)")
}

func (rc *roleCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	if len(c.Args) != 1 {
		return console.Usagef("give the role's name, such as: %s:role author --allow articles=read,create,update", brand.Slug)
	}
	name := c.Args[0]
	in := accounts.RoleInput{
		Name: name, Label: rc.label, Description: rc.description,
		Super: rc.super, Permissions: map[string][]access.Action(rc.allow),
		RequireSecondFactor: rc.requireSecondFactor.value,
	}
	if rc.locales != "" {
		for _, code := range strings.Split(rc.locales, ",") {
			if code = strings.TrimSpace(code); code != "" {
				in.Locales = append(in.Locales, code)
			}
		}
	}
	existing, err := accounts.FindRole(ctx, name)
	switch {
	case err == nil:
		if in.Label == "" {
			in.Label = existing.Label
		}
		if in.Description == "" {
			in.Description = existing.Description
		}
		if _, err := accounts.UpdateRole(ctx, cli.SystemActor(cli.CommandLine), name, in); err != nil {
			return cli.Explain(c, err)
		}
		c.Successf("Updated the %s role.", name)
	case errors.Is(err, store.ErrNotFound):
		if in.Label == "" {
			in.Label = name
		}
		if _, err := accounts.CreateRole(ctx, cli.SystemActor(cli.CommandLine), in); err != nil {
			return cli.Explain(c, err)
		}
		c.Successf("Created the %s role.", name)
	default:
		return err
	}
	// Who turning it on sends to set up a second factor, as the Roles
	// screen asks before it does.
	if v := rc.requireSecondFactor.value; v != nil && *v {
		n, err := accounts.CountWithoutSecondFactor(ctx, name)
		if err != nil {
			return err
		}
		if n > 0 {
			c.Warnf("%s with the %s role %s no two-step sign-in yet: they are sent to set it up when they next open the admin.", cli.Counted(n, "person", "people"), name, map[bool]string{true: "has", false: "have"}[n == 1])
		}
	}
	return nil
}

// optionalBool is a boolean flag that knows whether it was given: value is
// nil when it was not.
type optionalBool struct{ value *bool }

func (b *optionalBool) String() string {
	if b == nil || b.value == nil {
		return ""
	}
	return strconv.FormatBool(*b.value)
}

func (b *optionalBool) Set(v string) error {
	on, err := strconv.ParseBool(v)
	if err != nil {
		return fmt.Errorf("write true or false")
	}
	b.value = &on
	return nil
}

// IsBoolFlag lets the flag be given alone, meaning true.
func (*optionalBool) IsBoolFlag() bool { return true }

// permissionFlag collects repeated --allow subject=action,action flags.
type permissionFlag map[string][]access.Action

func (p *permissionFlag) String() string { return "" }
func (p *permissionFlag) Set(v string) error {
	subject, list, ok := strings.Cut(v, "=")
	if !ok || subject == "" || list == "" {
		return fmt.Errorf("write subject=actions, such as articles=read,update")
	}
	if *p == nil {
		*p = permissionFlag{}
	}
	for _, a := range strings.Split(list, ",") {
		action := access.Action(strings.TrimSpace(a))
		// An action for the records the user owns only (ADR 0043), such as
		// update:own, is taken too.
		if access.IsRecordActions(subject) {
			// Record actions (ADR 0050) are run, and only run.
			if action != access.Run {
				return fmt.Errorf("%q does not apply to %s; record actions take run", a, subject)
			}
		} else if subject == access.AI {
			// AI in the editor (ADR 0053) is used, and only used.
			if action != access.Use {
				return fmt.Errorf("%q does not apply to %s; it takes use", a, subject)
			}
		} else if _, own := access.Owned(action); !own && !slices.Contains(access.Actions, action) {
			return fmt.Errorf("%q is not an action; use read, create, update, delete, publish, preview or approve, or one of them with :own (all but create and approve)", a)
		}
		(*p)[subject] = append((*p)[subject], action)
	}
	return nil
}

// referencesCommand rebuilds the index of references inside the items of
// groups and blocks (ADR 0025).
type referencesCommand struct {
	inst    *Install
	rebuild bool
}

func (*referencesCommand) Name() string { return brand.Slug + ":references" }
func (*referencesCommand) Description() string {
	return "Rebuild the index of records and files used inside groups, blocks and rich text, after writing to collection tables outside Pannier"
}

func (rc *referencesCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&rc.rebuild, "rebuild", false, "Fill the index again from every record")
}

func (rc *referencesCommand) Run(ctx context.Context, c *console.Console) error {
	if !rc.rebuild {
		return console.Usagef("%s keeps the index up to date by itself; run %s:references --rebuild after changing collection tables outside it", brand.Name, brand.Slug)
	}
	n, err := store.RebuildReferences(ctx, rc.inst.Registry())
	if err != nil {
		return err
	}
	c.Successf("Rebuilt the index: %s inside groups, blocks and rich text.", cli.Counted(n, "reference", "references"))
	return nil
}

// pathsCommand rebuilds the paths of the pages of tree collections
// (ADR 0040).
type pathsCommand struct {
	inst    *Install
	rebuild bool
}

func (*pathsCommand) Name() string { return brand.Slug + ":paths" }
func (*pathsCommand) Description() string {
	return "Rebuild the paths of the pages of tree collections, after writing to their tables outside Pannier"
}

func (pc *pathsCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&pc.rebuild, "rebuild", false, "Fill the paths again from every page")
}

func (pc *pathsCommand) Run(ctx context.Context, c *console.Console) error {
	if !pc.rebuild {
		return console.Usagef("%s keeps the paths up to date by itself; run %s:paths --rebuild after changing tree collections' tables outside it", brand.Name, brand.Slug)
	}
	n, err := store.RebuildPaths(ctx, pc.inst.Registry())
	if err != nil {
		return err
	}
	c.Successf("Rebuilt the paths: %s.", cli.Counted(n, "path", "paths"))
	return nil
}

// generateCommand writes the OpenAPI document and TypeScript types, or
// with --go the collections' Go types (ADR 0030).
type generateCommand struct {
	inst       *Install
	outOpenAPI string
	outTypes   string
	outGo      string
	goPackage  string
	check      bool
}

func (*generateCommand) Name() string { return brand.Slug + ":generate" }
func (*generateCommand) Description() string {
	return "Write the OpenAPI document and TypeScript types for the collections, or with --go their Go types"
}

func (gc *generateCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&gc.outOpenAPI, "openapi", "generated/openapi.json", "Where to write the OpenAPI `file`")
	flags.StringVar(&gc.outTypes, "types", "generated/"+brand.Slug+".ts", "Where to write the TypeScript `file`")
	flags.StringVar(&gc.outGo, "go", "", "Write only Go types for the collections, to this `file`, such as content/types_gen.go")
	flags.StringVar(&gc.goPackage, "go-package", "", "The Go types' package `name`; defaults to the package of the other Go files in the file's directory")
	flags.BoolVar(&gc.check, "check", false, "Write nothing; fail when a file is missing or out of date (for CI)")
}

// generatedFile is one file the command writes.
type generatedFile struct {
	path    string
	content []byte
}

func (gc *generateCommand) Run(_ context.Context, c *console.Console) error {
	files, err := gc.files()
	if err != nil {
		return err
	}
	if gc.check {
		return checkGenerated(c, files)
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(f.path, f.content, 0o644); err != nil {
			return err
		}
		c.Successf("Wrote %s", f.path)
	}
	return nil
}

// files returns what the command writes: the Go types with --go, otherwise
// the OpenAPI document and the TypeScript types.
func (gc *generateCommand) files() ([]generatedFile, error) {
	if gc.outGo != "" {
		pkg := gc.goPackage
		if pkg == "" {
			pkg = goPackageOf(gc.outGo)
		}
		src, err := gogen.Generate(gc.inst.Registry(), gc.inst.goOptions(pkg))
		if err != nil {
			return nil, err
		}
		return []generatedFile{{gc.outGo, src}}, nil
	}
	doc, err := json.MarshalIndent(gc.inst.OpenAPI(), "", "  ")
	if err != nil {
		return nil, err
	}
	return []generatedFile{
		{gc.outOpenAPI, append(doc, '\n')},
		{gc.outTypes, []byte(tsgen.GenerateWith(gc.inst.Registry(), gc.inst.TypeScript))},
	}, nil
}

// checkGenerated compares each file with what is on disk, and fails the
// command when one is missing or different.
func checkGenerated(c *console.Console, files []generatedFile) error {
	stale := 0
	for _, f := range files {
		on, err := os.ReadFile(f.path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			c.Errorf("%s is missing", f.path)
			stale++
		case err != nil:
			return err
		case !bytes.Equal(on, f.content):
			c.Errorf("%s is out of date", f.path)
			stale++
		default:
			c.Successf("%s is up to date", f.path)
		}
	}
	if stale > 0 {
		c.Errorf("Run %s:generate with the same flags, without --check, and commit the result.", brand.Slug)
		return console.Exit(1)
	}
	return nil
}

// publishDueCommand carries out the schedules that are due, as the
// scheduled task does every minute.
type publishDueCommand struct{ inst *Install }

func (pd *publishDueCommand) Name() string { return pd.inst.PublishDueTask }
func (*publishDueCommand) Description() string {
	return "Publish and unpublish the records whose schedule is due (the scheduler runs this every minute)"
}

func (pd *publishDueCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	result, err := pd.inst.PublishDue(ctx)
	for _, sc := range result.Done {
		c.Successf("%s %s/%s (set by %s)", sc.Action, sc.Collection, sc.RecordID, sc.ActorName)
	}
	for _, sc := range result.Failed {
		c.Errorf("Could not %s %s/%s: %s", sc.Action, sc.Collection, sc.RecordID, sc.Error)
	}
	if err != nil {
		return err
	}
	if len(result.Done)+len(result.Failed) == 0 {
		c.Info("Nothing is due.")
	}
	if len(result.Failed) > 0 {
		return console.Exit(1)
	}
	return nil
}
