package pannier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/commands"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/gogen"
)

// pannier:doctor and the admin's System page run these checks
// (internal/doctor), in this order. Those that read only the configuration,
// the database and the store are in internal/doctor; the others read a
// feature's state and sit with the feature.
func (g *Pannier) doctorChecks() []doctor.Check {
	return []doctor.Check{
		{Title: "runtime", Run: doctor.Runtime},
		{Title: "toolchain", Run: doctor.Toolchain},
		{Title: "configuration", Run: doctor.Configuration},
		{Title: "trusted proxies", Run: g.checkProxies},
		{Title: "admin languages", Run: doctor.AdminLanguages},
		{Title: "label translations", Run: doctor.Translations},
		{Title: "database", Run: doctor.Database},
		{Title: "migrations", Run: doctor.Migrations},
		{Title: "cache", Run: doctor.Cache},
		{Title: "backups", Run: doctor.Backups},
		{Title: "audit", Run: doctor.Audit},
		{Title: "directories", Run: doctor.Directories},
		{Title: "port", Run: doctor.Port},
		{Title: "hooks", Run: doctor.Hooks},
		{Title: "collection rules", Run: doctor.WriteRules},
		{Title: "search engines", Run: g.checkSearchEngines},
		{Title: "live preview", Run: g.checkPreviewDoctor},
		{Title: "redirects", Run: g.checkRedirects},
		{Title: "missing pages", Run: g.checkMissingPages},
		{Title: "language", Run: g.checkLanguage},
		{Title: "forms", Run: g.checkFormsDoctor},
		{Title: "page trees", Run: doctor.Trees},
		{Title: "rules", Run: doctor.Rules},
		{Title: "permissions", Run: doctor.Permissions},
		{Title: "production", Run: doctor.Production},
		{Title: "csp reports", Run: g.checkCSPReports},
		{Title: "mail", Run: g.checkMail},
		{Title: "webhooks", Run: func(e *doctor.Env) []doctor.Result { return g.hooks.Doctor(e) }},
		{Title: "calendars", Run: g.checkCalendars},
		{Title: "accounts", Run: g.checkAccounts},
		{Title: "passkeys", Run: g.checkPasskeys},
		{Title: "second factors", Run: g.checkSecondFactors},
		{Title: "agents", Run: g.checkAgents},
		{Title: "ai", Run: g.checkAI},
		{Title: "demo content", Run: doctor.DemoContent},
		{Title: "go types", Run: g.checkGoTypes},
	}
}

// doctorEnv is what this installation gives the checks; the command and the
// System page add the context, database and directory.
func (g *Pannier) doctorEnv(context.Context) *doctor.Env {
	return &doctor.Env{
		Store: g.store, Migrations: g.migrations(),
		MediaDisk: g.cfg.MediaDisk, AdminPath: g.cfg.AdminPath,
		AdminLanguage: g.cfg.AdminLanguage, AdminLanguages: g.cfg.AdminLanguages,
		Translations: g.translations, AppLabels: g.appLabels(),
		SeedPublished: g.seedPublished,
	}
}

// checkProxies warns about a site on https that trusts no proxy: Laravel Go
// serves plain HTTP, so a proxy in front does the TLS, and until it is trusted
// every request seems to be http and to come from the proxy.
func (g *Pannier) checkProxies(e *doctor.Env) []doctor.Result {
	const name = "trusted proxies"
	if e.Config.App.Env != config.Production || !strings.HasPrefix(e.Config.App.URL, "https://") || g.middleware == nil {
		return nil
	}
	if len(g.middleware.TrustedProxies) == 0 {
		return []doctor.Result{doctor.Warn(name, "APP_URL is https and no proxy is trusted: addresses the site writes may be http, cookies are not Secure, and sign-in limits count every visitor as the proxy",
			"set TRUSTED_PROXIES, which the starters read, or Proxies in laravel.Options.Middleware, to the proxy's network, such as 10.0.0.0/8 (docs/application.md#behind-a-proxy)")}
	}
	return []doctor.Result{doctor.OK(name, "%s", strings.Join(g.middleware.TrustedProxies, ", "))}
}

// checkLanguage says which language jobs, commands and emails that set none
// are written in (ADR 0055): warned about when APP_LOCALE makes it another
// than the site's default.
func (g *Pannier) checkLanguage(*doctor.Env) []doctor.Result {
	const name = "default language"
	def := g.defaultLocale()
	if def == "" {
		return []doctor.Result{doctor.OK(name, "%s; the site has no locales", g.appLocale)}
	}
	code, ok := g.siteLocale(g.appLocale)
	switch {
	case !ok:
		return []doctor.Result{doctor.Warn(name, fmt.Sprintf("APP_LOCALE is %s, which is none of the site's locales", g.appLocale), "set APP_LOCALE to "+def+", or remove it")}
	case code != def:
		return []doctor.Result{doctor.Warn(name, fmt.Sprintf("APP_LOCALE is %s, and the site's default locale is %s: jobs, commands and emails that set no language are written in %s", g.appLocale, def, code),
			"set APP_LOCALE to "+def+", or remove it, unless that is meant")}
	}
	return []doctor.Result{doctor.OK(name, "%s, for jobs, commands and emails that set none", def)}
}

// checkSearchEngines says whether search engines may index the site and
// who serves its robots.txt and sitemaps (ADR 0033): Pannier, or the
// application's own route or public file, which wins.
func (g *Pannier) checkSearchEngines(e *doctor.Env) []doctor.Result {
	if !g.hasSite() {
		return []doctor.Result{doctor.OK("search engines", "no site routes")}
	}
	var results []doctor.Result
	// Where each collection's records are on the site.
	for _, name := range slices.Sorted(maps.Keys(g.routes)) {
		results = append(results, doctor.OK("route "+name, "%s", g.routes[name].describe()))
	}
	if g.cfg.Site.Pages != nil && e.Reach() == nil {
		if pages, err := g.sitePages(e.Ctx); err != nil {
			results = append(results, doctor.Fail("site pages", err.Error(), "correct Site.Pages: until then the sitemap and llms.txt answer with an error"))
		} else {
			results = append(results, doctor.OK("site pages", "%s listed in the sitemap and llms.txt that are not records", cli.Counted(len(pages), "page", "pages")))
		}
	}
	if g.cfg.Site.VisitorSessions {
		results = append(results, doctor.OK("visitors' cookies", "every page sends the session's (Site.VisitorSessions)"))
	} else {
		results = append(results, doctor.OK("visitors' cookies", "only on pages that use the session, such as one with a form"))
	}
	if g.cfg.Site.TrailingSlash {
		results = append(results, doctor.OK("trailing slashes", "on: pages are at /our-story/, and /our-story answers with a 301 to it"))
	} else {
		results = append(results, doctor.OK("trailing slashes", "off: pages are at /our-story, and /our-story/ answers with a 301 to it"))
	}
	if off := g.checksOff(); len(off) > 0 {
		results = append(results, doctor.OK("editor checks", "turned off: %s", strings.Join(off, ", ")))
	}
	switch {
	case g.indexed:
		results = append(results, doctor.OK("indexing", "search engines may index the site"))
	case e.Config.App.Env == config.Production:
		results = append(results, doctor.Warn("indexing", "Site.Index is false in production, so search engines are asked to leave the whole site out",
			"remove Site.Index, or set it to new(true), once the site should appear in search results"))
	default:
		results = append(results, doctor.OK("indexing", "off: APP_ENV is %q, so robots.txt disallows everything", e.Config.App.Env))
	}
	for _, path := range []string{"/robots.txt", "/sitemap.xml", "/sitemaps", "/llms.txt"} {
		switch {
		case g.siteURL == "":
			results = append(results, doctor.OK(path, "not served: the site has no address (Site.URL or APP_URL)"))
		case path == "/llms.txt" && g.served[path] && g.cfg.Site.NoLLMsTxt:
			results = append(results, doctor.OK(path, "off: Site.NoLLMsTxt is set"))
		case path == "/llms.txt" && g.served[path] && !g.indexed:
			results = append(results, doctor.OK(path, "not served while the site is not indexed"))
		case g.served[path]:
			results = append(results, doctor.OK(path, "served by %s", brand.Name))
		default:
			results = append(results, doctor.OK(path, "the application's own route or public file"))
		}
	}
	return results
}

// checkRedirects describes the site's redirects (ADR 0033) and warns about
// chains, which serving follows but which are better pointed at the end,
// and about redirects to pages that are not published, which answer 404.
func (g *Pannier) checkRedirects(e *doctor.Env) []doctor.Result {
	if g.redirectsName == "" {
		return []doctor.Result{doctor.OK("redirects", "none: redirects.Collection() is not among the collections")}
	}
	if e.Reach() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	rules, err := g.loadRedirects(ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn("redirects", "could not read the redirects: "+err.Error(), "run pannier:migrate, which creates the "+g.redirectsName+" table")}
	}
	automatic, err := db.Table(g.redirectsName).WhereEq("source", "automatic").Count(ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn("redirects", "could not read the redirects: "+err.Error(), "run pannier:migrate")}
	}
	auto := "on"
	if !g.autoRedirects() {
		auto = "off"
	}
	var regex int
	for _, r := range rules {
		if r.Match == "regex" {
			regex++
		}
	}
	results := []doctor.Result{doctor.OK("redirects", "%d (%d automatic, %d of at most %d by regular expression); automatic redirects %s",
		len(rules), automatic, regex, g.maxRegexRedirects(), auto)}

	table := redirectsTable(rules)
	codes := g.Registry().LocaleCodes()
	var chains, dead, unknown []string
	for i := range rules {
		r := &rules[i]
		// A rule for one language says which, as "/old (el)".
		name := r.From
		if r.Locale != "" {
			name += " (" + r.Locale + ")"
		}
		if r.Locale != "" && !slices.Contains(codes, r.Locale) {
			unknown = append(unknown, name)
			continue
		}
		if r.Match == "exact" && r.To != "" {
			if through := table.Chain(r, g.ruleLocale(*r), redirectServeHops, g.redirectHop); len(through) > 0 {
				chains = append(chains, name+" → "+strings.Join(through, " → "))
			}
		}
		if r.Ref != "" {
			address, err := g.refURL(ctx, r.Ref, g.ruleLocale(*r))
			if err == nil && address == "" {
				dead = append(dead, name)
			}
		}
	}
	if len(unknown) > 0 {
		results = append(results, doctor.Warn("redirect languages",
			fmt.Sprintf("%d redirects are for a language the site no longer has, so they never apply: %s", len(unknown), doctor.FirstFew(unknown)),
			"choose another language for them, or every language, or delete them"))
	}
	if len(chains) > 0 {
		results = append(results, doctor.Warn("redirect chains",
			fmt.Sprintf("%d redirects lead to an address that redirects again: %s. Visitors get one redirect, but crawlers that read the rules do not", len(chains), doctor.FirstFew(chains)),
			"point each at the last address, or at the page itself"))
	}
	if len(dead) > 0 {
		results = append(results, doctor.Warn("redirects to pages",
			fmt.Sprintf("%d redirects lead to a page that is not published or no longer exists, so they answer 404: %s", len(dead), doctor.FirstFew(dead)),
			"publish the pages, or point the redirects elsewhere"))
	}
	return results
}

// checkGoTypes warns about generated Go types that are out of date
// (internal/commands).
func (g *Pannier) checkGoTypes(e *doctor.Env) []doctor.Result {
	return (&commands.Install{Store: g.store, Go: gogen.Options{Routed: g.routed(), Menus: g.menusName}}).CheckGoTypes(e)
}

// The built-in receiver of CSP reports (PANNIER_CSP_REPORT_URL=log) takes
// at most cspReportsPerIP bodies a minute from one IP address, and
// cspReportsPerMinute from everyone together; the rest get a 429, which
// browsers drop.
const (
	cspReportsPerIP     = 30
	cspReportsPerMinute = 300
)

// checkCSPReports is pannier:doctor's look at PANNIER_CSP_REPORT_URL:
// whether reports are off, logged by Pannier, or sent elsewhere, and an
// address that was refused.
func (g *Pannier) checkCSPReports(e *doctor.Env) []doctor.Result {
	if g.admin == nil {
		return nil
	}
	switch {
	case g.cspReportsErr != nil:
		return []doctor.Result{doctor.Fail("csp reports", fmt.Sprintf("PANNIER_CSP_REPORT_URL is %q, which is ignored: %v", g.cspReportsRaw, g.cspReportsErr),
			"set an https:// address (http:// on localhost only), "+adminui.CSPReportsLog+" to log reports, or nothing to send none")}
	case g.cspReportsRaw == "":
		return []doctor.Result{doctor.OK("csp reports", "off")}
	case g.cspReportsRaw == adminui.CSPReportsLog:
		return []doctor.Result{doctor.OK("csp reports", "logged by %s at %s", brand.Name, g.admin.CSPReports)}
	default:
		return []doctor.Result{doctor.OK("csp reports", "sent to %s", g.admin.CSPReports)}
	}
}

// checkPasskeys is pannier:doctor's look at passkeys (ADR 0038, section
// 11): they need a host name to belong to, and that relying party ID must
// fit APP_URL's host.
func (g *Pannier) checkPasskeys(e *doctor.Env) []doctor.Result {
	pk := g.cfg.Passkeys
	appURL := strings.TrimSpace(e.Config.App.URL)
	rp, err := accounts.NewRelyingParty(appURL, pk.RPID, pk.Origins)
	if errors.Is(err, accounts.ErrPasskeysUnavailable) {
		return []doctor.Result{doctor.Warn("passkeys", "Passkeys are off: APP_URL has no host name they can belong to (an IP address does not do)",
			"set APP_URL to the admin's address, or Config.Passkeys.RPID to its domain")}
	}
	if err != nil {
		return []doctor.Result{doctor.Fail("passkeys", err.Error(), "fix Config.Passkeys so RPID is the host of every origin or a parent domain of it")}
	}
	var results []doctor.Result
	if u, err := url.Parse(appURL); err == nil && u.Hostname() != "" && net.ParseIP(u.Hostname()) == nil &&
		!accounts.CoversHost(rp.ID, u.Hostname()) {
		results = append(results, doctor.Warn("passkeys", "The passkey relying party ID "+rp.ID+" does not match APP_URL's host "+u.Hostname(),
			"set Config.Passkeys.RPID to APP_URL's host or a parent domain of it, or Config.Passkeys.Origins to where the admin is served"))
	} else {
		results = append(results, doctor.OK("passkeys", "for %s, from %s", rp.ID, strings.Join(rp.Origins, ", ")))
	}
	return results
}

// checkSecondFactors is pannier:doctor's look at TOTP secrets (ADR 0038,
// phase 2b): how many people use an authenticator app, and secrets that
// need pannier:reencrypt or that no key reads.
func (g *Pannier) checkSecondFactors(e *doctor.Env) []doctor.Result {
	if e.DB == nil {
		return nil
	}
	on, previous, unreadable, err := accounts.FactorKeyStates(e.Ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn("second factors", "could not be read: "+err.Error(), "run `"+brand.Slug+":migrate`")}
	}
	var results []doctor.Result
	if previous > 0 {
		results = append(results, doctor.Warn("second factors", cli.Counted(previous, "authenticator app secret needs", "authenticator app secrets need")+" a key of APP_PREVIOUS_KEYS",
			"run `"+brand.Slug+":reencrypt`, then remove the old key from APP_PREVIOUS_KEYS"))
	}
	if unreadable > 0 {
		results = append(results, doctor.Warn("second factors", cli.Counted(unreadable, "authenticator app secret cannot", "authenticator app secrets cannot")+" be read with APP_KEY or APP_PREVIOUS_KEYS",
			"those people sign in with a recovery code or a passkey and set it up again, or an administrator removes it on Users"))
	}
	if len(results) == 0 {
		results = append(results, doctor.OK("second factors", "%s an authenticator app", cli.Counted(on, "person uses", "people use")))
	}
	return results
}
