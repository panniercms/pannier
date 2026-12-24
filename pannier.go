// Package pannier is a content and data platform you add to a Laravel Go
// application.
//
// Describe your data as collections in Go, then install Pannier as a Laravel
// Go package:
//
//	cms := pannier.MustNew(pannier.Config{
//		Collections: []*schema.Collection{collections.Authors, collections.Articles},
//	})
//
//	laravel.Options{
//		Packages: []laravel.Package{cms},
//		// ...
//	}
//
// Pannier then serves a REST API under /api/v1, an OpenAPI document, and an
// admin interface under /admin, and records every change as a version.
//
// The application's own code reads and writes content through the local
// API, and renders it with Laravel Go views:
//
//	article, err := pannier.From(r).Site().Collection("articles").
//		Where("slug", pannier.Eq, r.PathValue("slug")).
//		Expand("author", "cover").
//		First(r)
//
// See Pannier.Site, Content and Query.
//
// The packages that hold Pannier's logic (schema, store, version, access,
// openapi, tsgen) do not depend on Laravel Go's HTTP layer. Register, in
// this package, is the one place that connects them to it.
package pannier

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/agents"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/actions"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/backup"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/commands"
	"github.com/panniercms/pannier/internal/dashboard"
	"github.com/panniercms/pannier/internal/datefmt"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/gogen"
	"github.com/panniercms/pannier/internal/jobs"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/internal/maillog"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/mailsvc"
	"github.com/panniercms/pannier/internal/missingpages"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/openapi"
	"github.com/panniercms/pannier/internal/presence"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/sitestrings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/tasks"
	"github.com/panniercms/pannier/internal/tsgen"
	"github.com/panniercms/pannier/internal/version"
	hooklog "github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/internal/webhooksvc"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks"
)

// Name is the product name.
const Name = brand.Name

// Config describes a Pannier installation.
type Config struct {
	// Collections lists the application's collections.
	Collections []*schema.Collection

	// Locales lists the languages content is written in (ADR 0029). A
	// field marked schema.Localized holds a value per locale; the others
	// are shared. Leave it empty for content in one language.
	//
	//	Locales: []schema.Locale{
	//		{Code: "en", Label: "English"},
	//		{Code: "el", Label: "Ελληνικά"},
	//		{Code: "de-AT", Label: "Deutsch (Österreich)", Fallback: "de"},
	//	}
	//
	// A locale without a value reads its Fallback's, then the default's;
	// schema.NoFallback turns that off. See docs/localisation.md.
	Locales []schema.Locale
	// DefaultLocale is the locale that every record has, whose values are
	// stored in the collection's own columns. It defaults to the first of
	// Locales. Changing it is a risky step of pannier:migrate.
	DefaultLocale string
	// AdminPath is where the admin interface is served. It defaults to
	// /admin.
	AdminPath string
	// AdminLanguage is the admin's language for someone whose browser
	// asks for none of the languages offered, such as "el" (ADR 0036). It
	// defaults to English. Each user may choose their own in Account; the
	// interface language never chooses the content locale.
	AdminLanguage string
	// AdminLanguages limits the admin languages offered, such as
	// []string{"el", "en"}; English is always offered, as the fallback of
	// every message. Empty offers every language Pannier has. pannier:doctor
	// reports a tag Pannier does not have. See docs/translating.md.
	AdminLanguages []string
	// AdminTranslations translates the labels the application writes in
	// Go (collection and field names, help, section and tab titles,
	// select options, block types) into the admin's languages: JSON files
	// named by language, such as lang/el.json, with keys by schema path
	// ("articles.title"). A label a file lacks is shown as written; with
	// no files nothing changes. pannier:translations writes and updates the
	// files, and pannier:doctor reports their coverage. See
	// docs/translating.md.
	//
	//	//go:embed lang/*.json
	//	var lang embed.FS
	//
	//	AdminTranslations: lang,
	AdminTranslations fs.FS
	// Widgets are the application's own widgets for the admin's Home
	// dashboard (ADR 0047, phase 2), beside Pannier's: each with a title,
	// the sizes it takes, who may see it and a function the server runs to
	// load what it shows, as one of a few views the admin draws. An ID is
	// checked at start and may be registered once. See widgets.go and
	// docs/dashboard.md.
	Widgets []Widget
	// Actions are the application's record actions (ADR 0050, section
	// 3): buttons on a collection's records, such as "Check in", drawn by
	// the admin in the editor, the table's row menu and, with Bulk, for a
	// selection, and run through the REST API. Each is a subject of roles
	// ("@actions/<ID>"), and runs as the person in one transaction. See
	// actions.go and docs/applications.md.
	Actions []Action
	// BackgroundWorkflows lists a zero value of each of the application's workflows
	// (ADR 0050, section 6), such as workflows.HoldBooking{}: Laravel Go's
	// durable processes, which wait for a webhook or a time. Pannier
	// registers them with Laravel Go, as laravel.Options.Workflows does,
	// and creates Laravel Go's workflow tables in its migrations, which it
	// does only for an application that lists some here. List them here
	// rather than in laravel.Options.Workflows. See docs/background.md.
	BackgroundWorkflows []any
	// Workflows is BackgroundWorkflows' name until 0.7.
	//
	// Deprecated: use BackgroundWorkflows. A workflow is otherwise the review
	// of a document. It goes in 0.8.
	Workflows []any
	// Payments takes one-off payments for records, such as a booking's
	// deposit, through the application's payment provider, with full
	// refunds (ADR 0050): payments.New(payments.Config{…}), from
	// github.com/panniercms/pannier/payments. Nil, the default, takes
	// none. With it, Pannier creates the payments' ledger and the workflow
	// tables, registers the hold's workflow, its scheduled tasks and the
	// provider's webhook route. See docs/payments.md.
	Payments Payments
	// APIVersion is the version reported in the OpenAPI document, such as
	// your application's release. It defaults to 0.0.0.
	APIVersion string

	// Hooks run code around writes: fill in a field, enforce a rule that
	// needs a query, keep another record in step, purge a cache. They run
	// for writes from the admin, the API and Store alike, in this order.
	// See docs/hooks.md.
	Hooks []Hook

	// MediaDisk names the Laravel Go storage disk that holds the media
	// library's files. It defaults to "public", which Laravel Go serves at
	// /storage. The disk must give public URLs; an S3 or Laravel Cloud disk
	// works too.
	MediaDisk string
	// MediaTypes lists the file types the media library accepts, judged
	// from each file's bytes. It defaults to store.DefaultMediaTypes, which
	// leaves out SVG and HTML because browsers run the scripts they hold.
	MediaTypes []string
	// MediaMaxSize is the largest file the media library accepts, in
	// bytes. It defaults to 16 MiB.
	MediaMaxSize int64

	// ImagePresets are the sizes the media library's images are resized
	// to, by name (ADR 0026):
	//
	//	ImagePresets: []store.ImagePreset{
	//		{Name: "card", Width: 800, Height: 450},              // cropped round the focal point
	//		{Name: "content", Width: 1200, Fit: store.FitWithin}, // at most 1200 wide
	//	}
	//
	// A variant is made on its first request and kept on the media disk.
	// Pannier adds a "thumbnail" preset (400 pixels within) for the admin;
	// list one with that name to change its size. Presets appear in the
	// OpenAPI document and TypeScript types, so run pannier:generate after
	// changing them.
	ImagePresets []store.ImagePreset
	// ImageMaxPixels is the largest image, in pixels, that gets variants.
	// It defaults to 40 megapixels, about 160 MB in memory while resizing.
	ImageMaxPixels int
	// ImageWorkers is how many variants a process makes at once. It
	// defaults to 2.
	ImageWorkers int
	// ImageEncoder writes the formats Pannier does not write itself, WebP
	// and AVIF, for presets that ask for them.
	ImageEncoder store.ImageEncoder

	// PublicRateLimit is how many API requests a minute one IP address may
	// make without a token. It defaults to 120; a negative number turns the
	// limit off (for example when a CDN in front already limits). Requests
	// with a token are not counted here (see TokenRateLimit). The counts
	// live in Laravel Go's cache, so production needs a shared cache store
	// such as database or redis.
	PublicRateLimit int
	// TokenRateLimit is how many API requests a minute each token may make
	// (ADR 0031). It defaults to 0, no limit, as before tokens had limits;
	// a token's own limit, set when it is created, takes its place for that
	// token. Each token has its own count, kept like PublicRateLimit's.
	TokenRateLimit int
	// PublicMaxAge is how long a browser or CDN may reuse an API response
	// to a visitor without a token before asking again. It defaults to
	// zero: caches may keep guest responses but must revalidate them
	// ("Cache-Control: public, no-cache"), which costs a 304 when nothing
	// changed. Responses to a token are never cached.
	PublicMaxAge time.Duration

	// AuditRetention is how long the audit log keeps events that are not
	// changes, such as sign-ins and token use (ADR 0031). pannier:audit
	// prune, which the scheduler runs daily, deletes older events and
	// clears the IP address and user agent of older changesets. Versions
	// are never pruned. It defaults to 365 days; a negative duration keeps
	// everything.
	AuditRetention time.Duration
	// AuditIPs is how much of a client's IP address the audit log and the
	// changesets keep: audit.IPFull (the default), audit.IPTruncated (IPv4
	// to /24, IPv6 to /48) or audit.IPOff. IP addresses are personal data.
	AuditIPs audit.IPMode

	// Site says where the site that shows the content lives and where each
	// record is on it, for records' _url and their search engine metadata
	// (ADR 0033). See docs/seo.md.
	Site Site

	// Preview configures live preview and the edit bar (ADR 0032): the
	// URL that shows each collection's records on the site, and the
	// widths the admin's preview column offers. An application that renders
	// its routed pages itself needs none. See docs/preview.md.
	Preview Preview

	// Forms sets how the forms of forms.Collection() take submissions: rate
	// limits, allowed origins, how much of an IP address is kept, how long
	// spam stays, the visitors' messages and the web route's path (ADR
	// 0034). The defaults suit production. See docs/forms.md.
	Forms forms.Config

	// Seeds are demo content that pannier:seed loads, such as a starter's
	// articles and images (ADR 0037). Each is tracked in pannier_seeds, so
	// it can be updated, removed with --fresh or kept with --forget, and
	// db:seed loads it in a local environment. See docs/starters.md.
	Seeds []Seed

	// Agents turns on the tools for AI agents (ADR 0039): an MCP server at
	// /mcp and the pannier:mcp command, used with agent tokens. Nil, the
	// default, leaves both off. See docs/agents.md.
	Agents *agents.Config

	// Passkeys configures signing in with passkeys (ADR 0038): the
	// relying party ID and the admin's origins, when they are not APP_URL's
	// host and origin. Most sites leave it empty.
	Passkeys Passkeys

	// Mail sets the email log's retention, the site's sending cap and the
	// application's mailers the admin's Mail tool may choose (ADR 0035).
	// The defaults suit production. See docs/mail.md.
	Mail MailConfig

	// Webhooks sets how webhooks are delivered: requests at once, the
	// delivery log's retention, the timeout and the body's size (ADR
	// 0045). The defaults suit production; the webhooks themselves are
	// set up in the admin. See docs/webhooks.md.
	Webhooks webhooks.Config

	// AI sets what AI in the editor may send (ADR 0053): the collections
	// whose private fields it may send, none by default. AI itself is
	// turned on in the admin's AI settings. See docs/ai.md.
	AI AIConfig

	// Authorization changes how permissions are decided. It receives the
	// default authorizer, which uses the roles edited in the admin, and
	// returns the one to use. Wrap it to add rules such as "authors may
	// only edit their own articles", and ask roles for everything else.
	Authorization func(roles access.Authorizer) access.Authorizer
}

// Passkeys configures signing in with passkeys (ADR 0038, phase 2a). Most
// sites set nothing: passkeys are made for the host of APP_URL, and the
// admin is checked against APP_URL's origin. See docs/security/passkeys.md.
type Passkeys struct {
	// RPID is the relying party ID, the domain passkeys belong to. It
	// defaults to the host of APP_URL. Set it when the admin is served from
	// another host than APP_URL's: to that host, or to a parent domain of
	// every host in Origins, such as "example.com" for an admin at
	// admin.example.com. Changing it later makes every passkey stop
	// working, because a passkey belongs to one relying party ID.
	RPID string
	// Origins are the addresses the admin is served from, such as
	// "https://admin.example.com". They default to APP_URL's origin. A
	// passkey answer from any other page is refused.
	Origins []string
}

// Pannier is an installed set of collections. It is a Laravel Go package:
// list it in laravel.Options.Packages.
type Pannier struct {
	cfg   Config
	store *store.Store
	// localized are the names of the routes LocalizedRoutes registered,
	// as the default locale has them (routes.go).
	routeMu sync.Mutex
	// appLocale is Laravel Go's default language, for pannier:doctor.
	appLocale string
	localized map[string]bool
	admin     *adminui.Handlers
	// after runs the AfterWrite hooks after the commit (hooks.go).
	after *event.Dispatcher
	// comments notifies of new comments after the commit (notifications.go).
	comments *event.Dispatcher
	// reviews notifies of review requests, approvals and requests for
	// changes after the commit (notifications.go).
	reviews *event.Dispatcher
	// releases notifies of releases published or failed, and writes their
	// webhooks (ADR 0031).
	releases *event.Dispatcher
	// routes are the checked Site.Routes, by collection, and siteURL is
	// Site.URL or else the application's APP_URL (site.go).
	routes  map[string]*route
	siteURL string
	// indexed is Site.Index, or whether APP_ENV is production, and served
	// the paths of sitemaps and robots.txt Pannier serves on the site
	// (sitemap.go).
	indexed bool
	served  map[string]bool
	// middleware is the application's, as its options left it.
	middleware *laravel.Middleware
	// mail is the pannier mailer, and mailTester sends its test emails
	// (ADR 0035, mail.go).
	mail       *mailsettings.Transport
	mailTester *mailsettings.Tester
	// mailLog is the email log (ADR 0035, section 5).
	mailLog *maillog.Log
	// mailAlerts raises the mail alerts (ADR 0035, section 6).
	mailAlerts *mailsettings.Alerts
	// ai is AI in the editor (ADR 0053, ai.go).
	ai *ai.Service
	// raw is the Config as the application gave it, before defaults, and
	// env the environment Register read: the System page says which
	// values the application set (system.go).
	raw Config
	env *config.Env
	// redirectsName is the name of the collection redirects.Collection gave,
	// or "" without one, and redirectRules its rules in memory (ADR 0033,
	// redirects.go).
	redirectsName string
	redirectRules redirectState
	// missing counts the missing pages beside the redirects until a tick
	// writes them, or is nil when the site keeps no log (missing_pages.go).
	missing      *missingpages.Counter
	missingReady atomic.Bool
	// menusName is the name of the collection menus.Collection gave, or ""
	// without one (ADR 0040, menus.go).
	menusName string
	// stringsName is the name of the collection sitestrings.Collection
	// gave, or "" without one (ADR 0040, strings.go).
	stringsName string
	// translations are AdminTranslations, read (ADR 0036, section 4a).
	translations *labels.Translations
	// actionForms are the forms of Actions, by ID (actions.go).
	actionForms map[string]*schema.Collection
	// hasForms says Collections lists forms.Collection(), and formsCfg is
	// Config.Forms with its defaults (ADR 0034, forms.go).
	hasForms bool
	formsCfg forms.Config
	// captcha is the forms' captcha provider with its keys, or nil without
	// one; captchaSetup says how it was configured (Register fills both).
	captcha      forms.CaptchaProvider
	captchaSetup captchaSetup
	// previews are the checked preview templates by collection, and
	// signer signs preview tokens with a key from APP_KEY (ADR 0032,
	// preview.go). signer is nil without APP_KEY.
	previews map[string]*previewTemplate
	signer   *preview.Signer
	// cspReportsRaw is PANNIER_CSP_REPORT_URL as set, and cspReportsErr
	// why it was refused, for pannier:doctor (Register fills both).
	cspReportsRaw string
	cspReportsErr error
	// hooks is the webhooks' delivery (ADR 0045, webhooks.go), set by
	// Register.
	hooks *webhooksvc.Service
	// calendars is calendar sync (ADR 0050): feeds out, calendars in.
	calendars *calendar.Service
	// payments are Config.Payments' parts, or none (payments.go).
	payments PaymentsParts
}

// New checks the collections and returns a Pannier ready to install.
func New(cfg Config) (*Pannier, error) {
	raw := cfg
	// The strings are localized only where there are locales.
	stringsName, err := prepareStrings(cfg.Collections, cfg.Locales)
	if err != nil {
		return nil, err
	}
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: cfg.Locales, Default: cfg.DefaultLocale}, cfg.Collections...)
	if err != nil {
		return nil, err
	}
	if cfg.AdminPath == "" {
		cfg.AdminPath = "/admin"
	}
	cfg.AdminPath = "/" + strings.Trim(cfg.AdminPath, "/")

	var authorizer access.Authorizer = accounts.Authorizer{}
	if cfg.Authorization != nil {
		authorizer = cfg.Authorization(authorizer)
		if _, ok := authorizer.(access.LocaleAuthorizer); !ok {
			// The roles still limit locales unless the application
			// decides them itself.
			authorizer = localeRoles{Authorizer: authorizer, roles: accounts.Authorizer{}}
		}
	}
	if cfg.MediaDisk == "" {
		cfg.MediaDisk = "public"
	}
	if !cfg.AuditIPs.Valid() {
		return nil, fmt.Errorf("pannier: AuditIPs is %q; use %q, %q or %q", cfg.AuditIPs, audit.IPFull, audit.IPTruncated, audit.IPOff)
	}
	if cfg.AuditIPs == "" {
		cfg.AuditIPs = audit.IPFull
	}
	if cfg.AuditRetention == 0 {
		cfg.AuditRetention = DefaultAuditRetention
	}
	if err := checkSeeds(cfg.Seeds); err != nil {
		return nil, err
	}
	if err := checkWidgets(cfg.Widgets); err != nil {
		return nil, err
	}
	if err := checkAIConfig(reg, cfg.AI); err != nil {
		return nil, err
	}
	routes, err := checkSite(reg, cfg.Site)
	if err != nil {
		return nil, err
	}
	// Without a Site.URL the application renders its routed pages itself,
	// so they preview through Pannier's own route (ADR 0032).
	previews, err := checkPreview(reg, cfg.Preview, routes, cfg.Site.URL == "")
	if err != nil {
		return nil, err
	}
	// Link fields without Targets point at the site's pages (ADR 0040).
	// Without routes, every collection but the redirects and menus.
	reg.RouteLinks(func(name string) bool {
		if len(routes) == 0 {
			c := reg.Collection(name)
			return !isRedirects(c) && !isMenus(c) && !isStrings(c)
		}
		return routes[name] != nil
	})
	presets, err := store.ResolvePresets(withSharePreset(reg, cfg.ImagePresets), cfg.ImageEncoder)
	if err != nil {
		return nil, err
	}
	options := []store.Option{
		store.WithAuthorizer(authorizer),
		// The roles' field rules apply whatever authorizer an application
		// installs (ADR 0043).
		store.WithRoles(accounts.LoadPolicy),
		store.WithMedia(store.MediaOptions{
			Disk: mediaDisk{storage.Use(cfg.MediaDisk)}, DiskName: cfg.MediaDisk,
			Types: cfg.MediaTypes, MaxSize: cfg.MediaMaxSize,
			Presets: presets, MaxPixels: cfg.ImageMaxPixels, Workers: cfg.ImageWorkers,
			Encoder: cfg.ImageEncoder, VariantURL: variantURL,
		}),
		store.WithClock(clock.Now),
		store.WithPrincipals(accounts.FindPrincipal),
	}
	payments, err := checkPayments(reg, cfg.Payments)
	if err != nil {
		return nil, err
	}
	// The payments' hooks run after the application's own, so they see
	// the values its hooks set.
	hooks, err := hookOptions(reg, append(append([]Hook{}, cfg.Hooks...), payments.Hooks...))
	if err != nil {
		return nil, err
	}
	translations, err := labels.Load(cfg.AdminTranslations)
	if err != nil {
		return nil, fmt.Errorf("pannier: AdminTranslations: %w", err)
	}
	hasForms, err := checkForms(cfg.Collections, cfg.Forms)
	if err != nil {
		return nil, err
	}
	if err := checkDeclared(reg, cfg.Webhooks.Declared); err != nil {
		return nil, err
	}
	actionForms, err := checkActions(cfg.Actions, reg)
	if err != nil {
		return nil, err
	}
	for _, a := range cfg.Actions {
		access.SetActionLabel(a.ID, a.Label)
	}
	g := &Pannier{cfg: cfg, actionForms: actionForms, raw: raw, routes: routes, previews: previews, siteURL: cfg.Site.URL, translations: translations, stringsName: stringsName,
		hasForms: hasForms, formsCfg: formsWithDefaults(cfg.Forms), payments: payments}
	options = append(options, store.WithSpamRetention(g.formsCfg.SpamRetention), store.WithReleased(g.releaseSubmissions))
	if hasForms {
		options = append(options, g.formsDiskStore())
	}
	if routes[stringsName] != nil {
		return nil, fmt.Errorf("pannier: Site.Routes gives the strings collection %s a route; strings are not pages", stringsName)
	}
	for _, c := range cfg.Collections {
		if !isRedirects(c) {
			continue
		}
		if g.redirectsName != "" {
			return nil, fmt.Errorf("pannier: Collections lists redirects.Collection() twice (%s and %s); a site has one set of redirects", g.redirectsName, c.Name)
		}
		g.redirectsName = c.Name
	}
	for _, c := range cfg.Collections {
		if !isMenus(c) {
			continue
		}
		if g.menusName != "" {
			return nil, fmt.Errorf("pannier: Collections lists menus.Collection() twice (%s and %s); a site has one set of menus", g.menusName, c.Name)
		}
		if routes[c.Name] != nil {
			return nil, fmt.Errorf("pannier: Site.Routes gives the menus collection %s a route; menus are not pages", c.Name)
		}
		g.menusName = c.Name
	}
	g.after = g.afterWrites()
	g.comments = g.commentListeners()
	g.reviews = g.reviewListeners()
	g.releases = g.releaseListeners()
	// Pannier's own hooks run before the application's, so these see the
	// redirects' paths normalised.
	options = append(append(append(append(append(append(options, g.redirectHooks()...), g.formHooks()...), g.stringHooks()...), g.calendarHooks()...), hooks...), store.WithDispatch(g.dispatch), store.WithComputed(computed{g}), store.WithCommented(g.commented), store.WithReviewed(g.reviewed), store.WithReleaseChanges(g.releaseChanged), store.WithThreadResolved(g.threadResolved), store.WithSubmissionsErased(g.submissionsErased))
	g.store = store.New(reg, options...)
	return g, nil
}

// localeRoles is an application's Authorizer that leaves the locales a
// role may edit to the roles.
type localeRoles struct {
	access.Authorizer
	roles access.LocaleAuthorizer
}

func (a localeRoles) DecideLocale(ctx context.Context, p access.Principal, action access.Action, subject string, locale access.ContentLocale) access.Decision {
	return a.roles.DecideLocale(ctx, p, action, subject, locale)
}

// DecideFields forwards the application's field rules (ADR 0043), which
// embedding the Authorizer alone would hide.
func (a localeRoles) DecideFields(ctx context.Context, p access.Principal, subject string) access.FieldRules {
	if fa, ok := a.Authorizer.(access.FieldAuthorizer); ok {
		return fa.DecideFields(ctx, p, subject)
	}
	return nil
}

// DecideRecords forwards the application's record rules (ADR 0043).
func (a localeRoles) DecideRecords(ctx context.Context, p access.Principal, action access.Action, subject string) (*schema.Rule, access.Decision) {
	if ra, ok := a.Authorizer.(access.RecordAuthorizer); ok {
		return ra.DecideRecords(ctx, p, action, subject)
	}
	return nil, access.Unrestricted
}

// MustNew is New for use in package-level setup. It panics when a
// collection is invalid, naming the collection and field.
func MustNew(cfg Config) *Pannier {
	g, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return g
}

// Registry returns the collections.
func (g *Pannier) Registry() *schema.Registry { return g.store.Registry() }

// OpenAPI returns the OpenAPI document for the collections.
func (g *Pannier) OpenAPI() map[string]any {
	return openapi.Build(g.Registry(), openapi.Options{Version: g.cfg.APIVersion, ImagePresets: g.presetNames(), Routed: g.routed(), Sitemaps: g.sitemapNames(), SitePages: g.cfg.Site.Pages != nil, Redirects: g.redirectsName, Menus: g.menusName, Forms: g.hasForms, Actions: g.openAPIActions()})
}

// routed lists the collections with a route on the site, by name.
func (g *Pannier) routed() []string {
	return slices.Sorted(maps.Keys(g.routes))
}

// presetNames lists the image presets by name, the thumbnail included.
func (g *Pannier) presetNames() []string {
	var names []string
	for _, p := range g.store.Presets() {
		names = append(names, p.Name)
	}
	return names
}

// Register installs Pannier in a Laravel Go application. Laravel calls it
// once at startup.
func (g *Pannier) Register(app *laravel.Registrar) error {
	env := app.Env()
	g.env = env
	if g.siteURL == "" {
		// The site the application renders itself.
		g.siteURL = strings.TrimRight(env.String("APP_URL", ""), "/")
	}
	// A site is indexed in production unless it says otherwise (ADR 0033).
	g.indexed = app.Config().App.Env == config.Production
	if g.cfg.Site.Index != nil {
		g.indexed = *g.cfg.Site.Index
	}
	if err := g.registerMail(app); err != nil {
		return err
	}
	if err := g.registerWebhooks(env); err != nil {
		return err
	}
	g.registerAI(app)
	if g.hasForms {
		g.captcha, g.captchaSetup = resolveCaptcha(g.formsCfg.Captcha, env)
		if err := checkFormsDisk(app.Config(), g.formsCfg.Disk, g.cfg.MediaDisk); err != nil {
			return err
		}
	}
	// Preview tokens are signed with a key from APP_KEY; without one there
	// are no previews, which pannier:doctor reports with the key itself.
	g.signer, _ = preview.NewSigner(app.Config().App.Key)
	g.admin = &adminui.Handlers{
		Store:      g.store,
		Path:       g.cfg.AdminPath,
		DevURL:     env.String("PANNIER_ADMIN_DEV_URL", ""),
		AuditIPs:   g.cfg.AuditIPs,
		Routed:     map[string]bool{},
		Indexed:    g.indexed,
		Languages:  g.languages(),
		SEOPreview: g.adminSEO,
		Mail:       g.mailTester,
		AI:         g.ai,
		MailLog:    adminMailLog{g},
		System:     g.systemPage(),
		Notify:     queueNotice,
		Forms:      g.adminForms(),
		MailFailed: func(ctx context.Context, err error) {
			g.mailFailed(ctx, err)
		},
	}
	g.admin.TokenRateLimit = g.cfg.TokenRateLimit
	// Where browsers report violations of the admin's policy, if anywhere
	// (docs/security/csp.md). An address that fails the check sends no
	// reports rather than stopping the site; pannier:doctor reports it.
	g.cspReportsRaw = strings.TrimSpace(env.String("PANNIER_CSP_REPORT_URL", ""))
	g.admin.CSPReports, g.cspReportsErr = adminui.ParseCSPReportURL(g.cspReportsRaw, g.cfg.AdminPath)
	if g.cspReportsErr != nil {
		slog.Warn("pannier: PANNIER_CSP_REPORT_URL is ignored, so the admin sends no CSP reports", "value", g.cspReportsRaw, "reason", g.cspReportsErr)
	}
	g.admin.Passkeys = adminui.PasskeySettings{RPID: g.cfg.Passkeys.RPID, Origins: g.cfg.Passkeys.Origins}
	// The admin's Content-Security-Policy allows images from the media
	// disk's origin (S3, a CDN).
	g.admin.MediaURL = storage.Use(g.cfg.MediaDisk).URL
	if a := g.agents(); a != nil {
		g.admin.Agents = strings.TrimRight(env.String("APP_URL", ""), "/") + a.Path
	}
	for name := range g.routes {
		g.admin.Routed[name] = true
	}
	if len(g.previews) > 0 {
		g.admin.Preview = g.adminPreview()
	}
	if g.redirectsName != "" {
		g.admin.Redirects = adminRedirects{g}
	}
	g.registerMissingPages(app)
	g.admin.Webhooks = g.hooks.Admin()
	// Calendar sync (ADR 0050): feeds and imported calendars. A feed's
	// token is its credential: it leaves every request's path before
	// anything else runs (feedPaths), whether or not a collection offers
	// feeds today, so no log line or trace keeps it.
	g.calendars = g.newCalendars()
	if g.hasCalendars() {
		g.admin.Calendars = g.calendars
	}
	// Before everything but feedPaths, which keeps tokens out of the logs.
	g.registerMigrated(app)
	app.Middleware(func(m *laravel.Middleware) { m.Global.Prepend(feedPaths{}) })
	// Pannier's routes take no files but the media uploads, refused before
	// Laravel Go would copy them to the temporary directory (uploads.go).
	app.Middleware(func(m *laravel.Middleware) {
		m.Web.Prepend(takesNoFiles{forms: g})
		m.API.Prepend(takesNoFiles{forms: g})
	})
	// The string translation screen (ADR 0046).
	g.admin.Strings = g.stringsName
	// The application's dashboard widgets (ADR 0047, phase 2).
	g.admin.Widgets = g.adminWidgets()
	// The application's record actions (ADR 0050, section 3).
	if len(g.cfg.Actions) > 0 {
		g.admin.Actions = actionService{g}
	}
	g.admin.Workflows = len(g.workflows()) > 0

	app.Migrations(g.migrations()...)
	// The application's workflows (ADR 0050, section 6), and the
	// payments' hold.
	app.Workflows(g.workflows()...)
	// Transports wrapped with mailer.Logged find the email log here.
	app.Services(mailLogger{g})
	app.Seeders(laravel.Seeder{Name: brand.Slug, Run: g.seedDevAdmin})
	for _, s := range g.cfg.Seeds {
		app.Seeders(g.seeder(s))
	}

	// pannier.From(ctx) finds the Pannier in any request, job or command.
	app.Services(g)

	app.Views(brand.Slug, adminui.Views())
	app.ViewFuncs(g.admin.ViewFuncs())
	app.ViewFuncs(g.viewFuncs)
	app.ViewFuncs(g.slashFuncs) // route and url, with Site.TrailingSlash
	app.Assets(brand.Slug, admin.Assets())

	app.Web(func(route *routing.Router, _ *config.Config) {
		g.admin.Routes(route)
		if len(g.routes) > 0 {
			// The draft view of the application's own site (ADR 0032).
			route.Get(PreviewPath, g.enterPreview).Name("pannier.preview.enter")
			route.Get(PreviewPath+"/exit", g.leavePreview).Name("pannier.preview.exit")
		}
		if g.hasForms {
			// The site's own pages post forms here, in the web group, so
			// Laravel Go's CSRF check and session come first (ADR 0034).
			route.Post(g.formsCfg.Path+"/{form}", g.submitWeb).Name("pannier.forms.submit").
				Limits(g.submitRouteLimits()).Middleware(submitGate{g})
		}
	})
	if g.admin.Preview != nil {
		// The helper sites include on preview routes (ADR 0032): bare, so
		// no session starts for another site's page that loads it.
		app.Bare(bare(func(route *routing.Router, _ *config.Config) {
			route.Get(g.cfg.AdminPath+"/preview/v1.js", g.admin.HelperScript(false)).Name("pannier.preview.helper")
			route.Get(g.cfg.AdminPath+"/preview/v1.mjs", g.admin.HelperScript(true)).Name("pannier.preview.module")
		}))
	}
	if g.cspReportsRaw == adminui.CSPReportsLog {
		// The built-in receiver of CSP reports: bare, as browsers send
		// reports without the session or a CSRF token; limited per IP
		// address and for everyone, so it cannot fill the log.
		app.Bare(bare(func(route *routing.Router, _ *config.Config) {
			route.Middleware(
				middleware.ThrottlePerMinute(cspReportsPerIP).WithBucket("pannier-csp-reports"),
				middleware.ThrottlePerMinute(cspReportsPerMinute).WithBucket("pannier-csp-reports-all").WithKey("all"),
			).Post(g.cfg.AdminPath+adminui.CSPReportsPath, g.admin.ReceiveCSPReports).
				Name("pannier.admin.cspReports").
				Limits(web.Limits{Body: adminui.CSPReportsMaxBody})
		}))
	}
	if g.hasForms {
		// The scripts that draw a form's captcha (ADR 0034, phase 3) and
		// check its files before it is sent (phase 4): bare, so loading
		// them starts no session.
		app.Bare(bare(func(route *routing.Router, _ *config.Config) {
			route.Get(g.captchaScriptPath(), serveCaptchaScript).Name("pannier.forms.captcha")
			route.Get(g.filesScriptPath(), serveFilesScript).Name("pannier.forms.files")
		}))
	}
	if g.payments.Routes != nil {
		// The payment provider's webhook (docs/payments.md).
		app.Bare(bare(g.payments.Routes))
	}
	// The site's sitemaps and robots.txt, unless the application has its
	// own; bare routes come after the application's web routes, so it can tell.
	app.Bare(bare(g.siteFiles))
	if g.hasSite() && !g.cfg.Site.VisitorSessions {
		// A visitor who needs no session gets no cookie (site_visitors.go).
		app.Middleware(g.visitorCookies)
	}
	if !g.indexed && g.hasSite() {
		// Outside production, every page the application renders asks
		// search engines to leave it out.
		app.Middleware(func(m *laravel.Middleware) { m.Web.Append(api.RobotsTag{Value: "noindex"}) })
	}
	if len(g.routes) > 0 {
		// Signed-in editors see the edit bar on routed pages, and no page
		// shown to them or to a draft view is kept by a cache (ADR 0032).
		app.Middleware(func(m *laravel.Middleware) { m.Web.Append(editBar{g}) })
	}
	var files api.SEOFiles
	if g.hasSite() {
		files = seoFiles{g}
	}
	if len(g.routes) > 0 || g.cfg.Site.TrailingSlash {
		// A page asked for with or without a trailing slash, in the other
		// form than the site's, is sent to the site's (trailing_slash.go).
		app.Middleware(func(m *laravel.Middleware) {
			m.Global.Append(siteForm{g})
			m.Web.Append(keepFlash{g})
		})
	}
	var rules api.Redirects
	if g.redirectsName != "" {
		rules = redirectsAPI{g}
		// Redirects answer where the application's pages would be 404s,
		// and exact rules with force before them (ADR 0033).
		app.Middleware(func(m *laravel.Middleware) { m.Global.Append(serveRedirects{g}) })
	}
	// pannier:doctor reads the proxies the application trusts, which it sets
	// after every package's middleware.
	app.Middleware(func(m *laravel.Middleware) { g.middleware = m })
	if prefix := mediaPath(app.Config(), g.cfg.MediaDisk); prefix != "" {
		app.Middleware(func(m *laravel.Middleware) { m.Global.Append(mediaCache{prefix}) })
	}
	g.appLocale = app.Config().App.Locale
	if len(g.Registry().Locales()) > 0 {
		// Laravel Go's own default is English, whatever the site's is: a job
		// or an email that sets no language would read English on a Greek
		// site. APP_LOCALE, when set, is the site's word.
		if app.Env().String("APP_LOCALE", "") == "" && app.Config().App.Locale == "en" {
			app.Config().App.Locale = g.defaultLocale()
		}
		g.appLocale = app.Config().App.Locale
		// A page of the site is in the language of its address, for
		// Pannier's view functions and Laravel Go's own text (locale.go).
		app.Middleware(func(m *laravel.Middleware) { m.Global.Append(siteLanguage{g}) })
		// localdate and i18n.FormatDate write a locale outside
		// i18n/formats.json in English: say so once.
		for _, code := range g.Registry().LocaleCodes() {
			if !datefmt.Has(code) {
				slog.Warn("pannier: dates in this locale are written in English, as Pannier has no date names for it (i18n/formats.json)", "locale", code)
			}
		}
	}
	if g.menusName != "" || g.stringsName != "" {
		// The menu view function marks the page being rendered, so it
		// needs to know which page that is.
		app.Middleware(func(m *laravel.Middleware) { m.Web.Append(keepRequest{}) })
	}
	if g.stringsName != "" {
		// A page reads the strings once, however many it shows.
		app.Middleware(func(m *laravel.Middleware) { m.Web.Append(keepStrings{}) })
	}
	var runner actions.Service
	if len(g.cfg.Actions) > 0 {
		runner = actionService{g}
	}
	app.API(func(route *routing.Router, _ *config.Config) {
		api.Handlers{
			Actions: runner,
			Store:   g.store, OpenAPI: g.OpenAPI(), MediaDisk: storage.Use(g.cfg.MediaDisk),
			PublicRateLimit: g.cfg.PublicRateLimit, PublicMaxAge: g.cfg.PublicMaxAge,
			TokenRateLimit: g.cfg.TokenRateLimit,
			AuditIPs:       g.cfg.AuditIPs,
			SiteSEO: func(ctx context.Context, locale string) (any, error) {
				return g.SiteSEO(ctx, locale)
			},
			SEOFiles:  files,
			Redirects: rules,
			CopyTitle: g.apiCopyTitle,
			Forms:     g.apiForms(),
			Preview:   apiPreview{g},
			Webhooks:  g.hooks.API(),
			Calendars: g.calendarFeeds(),
		}.Routes(route)
	})

	app.Commands(g.commands().Commands()...)
	app.Commands(
		&doctor.Command{Env: g.doctorEnv, Checks: g.doctorChecks},
		&backup.BackupCommand{MediaDisk: g.cfg.MediaDisk, FormsDisk: g.backupFormsDisk(), Registry: g.Registry(), Migrations: g.migrations()},
		&backup.RestoreCommand{MediaDisk: g.cfg.MediaDisk, FormsDisk: g.backupFormsDisk(), Registry: g.Registry(), Migrations: g.migrations(), PauseWebhooks: webhooksvc.PauseAfterRestore, Reapply: g.reapplyDeletions},
		&seedCommand{g: g},
		&mailsvc.Command{Tester: g.mailTester},
		&mailsvc.Reencrypt{},
		&formsCommand{g: g},
		&mcpCommand{g: g},
		g.hooks.Command(),
	)
	// The agents' MCP endpoint (ADR 0039), only when the application turns
	// it on: bare, so no session or CSRF middleware runs, and the
	// handler reads its own body.
	if a := g.agents(); a != nil {
		server := g.mcpServer()
		app.Bare(func(route *routing.Router, _ *config.Config) {
			route.Handle(a.Path, server.HTTP()).Middleware(api.Origin{Via: audit.Agent, IPs: g.cfg.AuditIPs}).Name("pannier.mcp")
		})
	}
	// The account notices' mail job (ADR 0038), so the application's
	// workers can run it.
	app.Jobs(accountNotice{})
	// Editors' notifications of submissions (ADR 0034).
	app.Jobs(SendSubmissionMail{})
	// The admin's notifications (ADR 0042): package listeners, after the
	// commit, which never fail the write that dispatched the event.
	app.Listeners(g.notificationListeners()...)
	// Webhooks (ADR 0045): the outbox, written in each write's
	// transaction, and the job a commit dispatches when a worker runs.
	app.Listeners(g.webhookListeners()...)
	app.Jobs(deliverWebhooksJob{})
	app.Ticks(backup.HeartbeatTicks()...)
	app.Schedule(func(_ context.Context, s *schedule.Schedule) {
		// One server runs it each minute, and a run that takes longer than
		// a minute is not started twice. The lock expires after ten minutes,
		// not Laravel Go's default day, so a crash delays publishing by
		// minutes rather than a day. Both locks need a cache store that
		// every scheduler process shares (see docs/api.md).
		s.Call(tasks.PublishDue, g.publishDueTask).EveryMinute().OnOneRunner().WithoutOverlappingFor(10 * time.Minute)
		// The audit log's retention (ADR 0031), once a day on one server.
		s.Call(tasks.AuditPrune, g.pruneAudit).DailyAt("03:15").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// Old invite and reset links (ADR 0038), beside the audit prune.
		s.Call(tasks.AccountsPrune, g.pruneAccountLinks).DailyAt("03:20").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// The notifications' retention (ADR 0042), after the audit log's.
		s.Call(tasks.NotificationsPrune, g.pruneNotifications).DailyAt("03:25").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// Tokens about to expire, or expired, told to their owners once each
		// (ADR 0042, phase 2).
		s.Call(tasks.TokenExpiry, g.notifyTokenExpiry).DailyAt("03:30").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// The submissions' retention (ADR 0034), beside the audit log's.
		if g.hasForms {
			s.Call(tasks.FormsPrune, g.pruneSubmissions).DailyAt("03:30").OnOneRunner().WithoutOverlappingFor(time.Hour)
		}
		// The email log's retention (ADR 0035, section 5).
		s.Call(tasks.MailPrune, g.pruneMailLog).DailyAt("03:40").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// Webhooks (ADR 0045): the delivery pass every minute, which makes
		// the retries and is the only sender on the sync connection, and
		// the delivery log's retention.
		s.Call(tasks.WebhooksDeliver, g.deliverWebhooks).EveryMinute().OnOneRunner().WithoutOverlappingFor(10 * time.Minute)
		s.Call(tasks.WebhooksPrune, g.pruneWebhooks).DailyAt("03:45").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// Idempotency keys of creates (ADR 0050), a day after they were sent.
		s.Call(tasks.IdempotencyPrune, g.pruneIdempotency).DailyAt("03:50").OnOneRunner().WithoutOverlappingFor(time.Hour)
		// Imported calendars (ADR 0050, calendar sync), each at most every
		// fifteen minutes.
		if g.hasCalendars() {
			s.Call(tasks.CalendarsFetch, g.fetchCalendars).EveryFiveMinutes().OnOneRunner().WithoutOverlappingFor(10 * time.Minute)
		}
	})
	if g.payments.Schedule != nil {
		// The payments' sweep and reconciliation (docs/payments.md).
		app.Schedule(g.payments.Schedule)
	}
	// A collection named like one of Laravel Go's tables would share it,
	// and two of those tables given one name would leave one without its
	// table (ADR 0050, section 6): the application does not start. Checked
	// last, once the mailers and template functions are registered, so the
	// refusal is the only error Laravel Go reports, not also a mailer
	// MAIL_MAILER names that was never registered.
	return store.CheckFrameworkTables(g.Registry(), app.Config())
}

// commands are the console commands of internal/commands, with what they
// read from this installation.
func (g *Pannier) commands() *commands.Install {
	return &commands.Install{
		Store: g.store, Migrations: g.migrations(), Admin: g.admin,
		AuditRetention: g.cfg.AuditRetention,
		Translations:   g.translations, TranslationsSet: g.cfg.AdminTranslations != nil, AppLabels: g.appLabels(),
		OpenAPI:      g.OpenAPI,
		TypeScript:   tsgen.Options{ImagePresets: g.presetNames(), Routed: g.routed(), Redirects: g.redirectsName, Menus: g.menusName, Forms: g.hasForms, Actions: g.openAPIActions()},
		Go:           gogen.Options{Routed: g.routed(), Menus: g.menusName},
		SyncDeclared: func(ctx context.Context) (webhooksvc.Sync, error) { return g.hooks.SyncDeclared(ctx) },
		SchemaApplied: func(ctx context.Context, changes store.PlanCollections) error {
			return g.hooks.OutboxSchemaApplied(ctx, changes)
		},
		RedirectsNeedLocales: g.redirectsNeedLocales, FillRedirectLocales: g.fillRedirectLocales,
		PublishDueTask: tasks.PublishDue, PublishDue: g.publishDue,
		Notifier: g.notifier(),
	}
}

// systemMigrations create Pannier's own tables. Laravel Go's migrate runs
// them with the application's migrations; pannier:migrate runs them too, so
// an application without migrations of its own needs only pannier:migrate.
func systemMigrations() []db.Migration {
	return append(append([]db.Migration{version.Migration}, accounts.Migrations...), store.MediaMigration, store.ScheduleMigration, store.ReferencesMigration, store.ReferencesLocaleMigration, store.SchemaMigration, backup.ProcessMigration, store.MediaFocalMigration, presence.Migration, version.CreatedAtIndexMigration, audit.Migrations[0], audit.Migrations[1], seedsMigration, accounts.SessionsMigration, mailsettings.Migrations[0], notifications.Migration, store.ScheduleErrorTextMigration, store.PathsMigration, store.SubmissionsMigration, audit.ClientMigration, cacheTablesMigration, store.CommentMigration, maillog.Migration, mailsettings.RegionMigration, store.WorkflowMigration, store.MediaFoldersMigration, hooklog.Migration, hooklog.ValuesMigration, mailsettings.AlertsMigration, audit.ReleaseMigration, store.ReleaseMigration, hooklog.ReadsAsMigration, hooklog.URLMigration, sitestrings.Migration, dashboard.Migration, hooklog.DeclaredMigration, store.SequencesMigration, store.IdempotencyMigration, audit.ActionMigration, version.CauseMigration, ai.SettingsMigration, ai.TuningMigration, calendar.Migration, store.BlocksMigration, calendar.StateMigration, calendar.UpgradeMigration, audit.JobMigration, queueTablesMigration, jobs.ClaimsMigration, mailDeliveriesMigration, mailClaimsMigration, store.SubmissionFilesMigration, store.MediaLocalesMigration)
}

// seedDevAdmin creates an admin account when db:seed runs in a local
// environment with no users. The password is random and printed once.
func (g *Pannier) seedDevAdmin(ctx context.Context) error {
	if config.From(ctx).App.Env != config.Local {
		return nil
	}
	users, err := accounts.CountUsers(ctx)
	if err != nil || users > 0 {
		return err
	}
	password := cli.RandomPassword()
	_, err = accounts.CreateUser(ctx, cli.SystemActor("Development seeder"), accounts.NewUser{
		Name: "Admin", Email: "admin@example.com", Password: password, Role: "admin",
	})
	if err != nil {
		return err
	}
	fmt.Printf("\n  Created a development admin account. This password is shown only once.\n\n    Email:    admin@example.com\n    Password: %s\n\n  Lost it? Make a link to set another: go run . "+brand.Slug+":user admin@example.com --reset\n\n", password)
	return nil
}

// languages are the admin's languages, with the application's
// translations of its labels.
func (g *Pannier) languages() *adminui.Languages {
	l := adminui.NewLanguages(adminui.LanguageRegistry(admin.Assets()), g.cfg.AdminLanguage, g.cfg.AdminLanguages, admin.Assets())
	l.UseTranslations(g.translations)
	return l
}
