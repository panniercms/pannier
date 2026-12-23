// Package adminui serves the admin interface: Inertia pages rendered by the
// React app in /admin, backed by the same store as the REST API.
//
// Handlers here only translate between HTTP and the store. The pages are
// generic: one list page and one form page serve every collection, driven
// by the collection's description in the page props.
package adminui

import (
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/middleware"
	"go.laravel.com/rate"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/actions"
	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/dashboard"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

//go:embed views
var views embed.FS

// Views returns the admin's root view, registered under the pannier view
// namespace.
func Views() fs.FS {
	sub, err := fs.Sub(views, "views")
	if err != nil {
		panic(err)
	}
	return sub
}

// Handlers serves the admin pages.
type Handlers struct {
	Store *store.Store
	// Preview is live preview (ADR 0032), or nil without any template.
	Preview *Preview
	// Path is where the admin lives, such as /admin.
	Path string
	// DevURL is the Vite dev server to load the admin from during
	// development, or empty to use the embedded build.
	DevURL string
	// CSPReports is where browsers report violations of the admin's
	// Content-Security-Policy (PANNIER_CSP_REPORT_URL, checked by
	// pannier.Register), or empty to send no reports. When set, the policy
	// adds report-uri and report-to, and responses send
	// Reporting-Endpoints; when empty, the headers do not change.
	CSPReports string
	// AuditIPs is how much of a client's IP address changesets and audit
	// events keep (ADR 0031).
	AuditIPs audit.IPMode
	// Agents is the agents' MCP endpoint (ADR 0039), such as
	// "https://example.com/mcp", or "" when agents are off; the token form
	// then offers no agent tokens.
	Agents string
	// TokenRateLimit is the site's limit on each token's requests a
	// minute, 0 for none, shown beside the token form (ADR 0031).
	TokenRateLimit int
	// Routed names the collections whose records have a URL on the site,
	// and SEOPreview works out a record's _url and _seo from values an
	// editor has not saved (ADR 0033), with the fallbacks and checks of
	// the Search engines card; hidden reports the fields the editor's role
	// may not see.
	Routed     map[string]bool
	SEOPreview func(ctx context.Context, p access.Principal, c *schema.Collection, id, locale string, record store.Record, hidden func(field string) bool) (SEOAnswer, error)
	// Indexed says whether search engines may index the site (Site.Index);
	// the preview says so when they may not.
	Indexed bool
	// Languages are the interface languages the admin offers (ADR 0036).
	Languages *Languages
	// Mail sends test emails and knows the mail environment (ADR 0035);
	// nil leaves the Mail tool out.
	Mail *mailsettings.Tester
	// MailLog sends the email log's rows again (ADR 0035, section 5).
	MailLog MailLog
	// AI is AI in the editor (ADR 0053): the AI settings screen, the
	// tasks and the System page's section; nil leaves them out.
	AI *ai.Service
	// Webhooks is the Webhooks tool's service (ADR 0045); nil leaves the
	// tool out.
	Webhooks Webhooks
	// Calendars is calendar sync (ADR 0050), or nil when no collection
	// offers feeds or imports.
	Calendars Calendars
	// System fills in the System page (system.go); nil leaves it out.
	System *System
	// Notify queues an account notice (password changed, email changed,
	// deactivated) as a Pannier mail job (ADR 0038, section 6); nil sends
	// none.
	Notify func(ctx context.Context, n Notice) error
	// MailFailed is told when an email with a link (an invitation, a
	// reset) could not be sent on the sync queue connection, where
	// Laravel Go dispatches no queue.JobFailed (ADR 0042, mail.failed);
	// nil tells nobody.
	MailFailed func(ctx context.Context, err error)
	// Redirects is the site's redirects (ADR 0033), or nil without the
	// redirects collection.
	Redirects Redirects
	// Missing is the log of missing pages beside the redirects (ADR 0033),
	// or nil when the site keeps none.
	Missing MissingPages
	// Passkeys is Config.Passkeys (ADR 0038, phase 2a): the relying party
	// ID and origins, when they are not APP_URL's.
	Passkeys PasskeySettings
	// MediaURL returns the public URL of a file on the media disk; the
	// Content-Security-Policy allows images from its origin (csp.go). Nil
	// allows the admin's own origin only.
	MediaURL func(ctx context.Context, path string) (string, error)
	mediaState

	setup setupLink
	// Strings names the site strings collection (ADR 0040), which the
	// string translation screen edits (ADR 0046), or "" without one.
	Strings string
	// Forms is the forms of ADR 0034, or nil when the application has no
	// forms.Collection() collection.
	Forms Forms

	// Widgets are the application's own dashboard widgets
	// (pannier.Config.Widgets, ADR 0047 phase 2), already checked.
	Widgets []dashboard.Widget
	// Actions runs the application's record actions
	// (pannier.Config.Actions, ADR 0050), or is nil without any.
	Actions actions.Service
	// Workflows says the application lists Laravel Go workflows (ADR
	// 0050, section 6), which the Jobs tool shows as processes.
	Workflows bool

	// dashboard is the home page's widget registry (ADR 0047), built on
	// first use by dash.
	dashOnce  sync.Once
	dashboard *dashboard.Registry
}

// ViewFuncs returns the template functions used by the root view.
func (h *Handlers) ViewFuncs() func(ctx context.Context) template.FuncMap {
	return viewFuncs(h.DevURL)
}

// pageMiddleware is Inertia's middleware under a type of Pannier's own.
//
// An application may run Inertia on its own pages with its own root view
// and asset version. Admin routes exclude that middleware by type and add
// this one, so the admin's root view and asset version never clash with the
// application's.
type pageMiddleware struct{ inertia.Middleware }

func (m pageMiddleware) Handle(r *web.Request, next web.Next) *web.Response {
	return m.Middleware.Handle(r, next)
}

// Routes registers the admin on a router in Laravel Go's web group, which
// provides sessions, encrypted cookies and CSRF protection.
func (h *Handlers) Routes(route *routing.Router) {
	assetVersion := admin.Version()
	if h.DevURL != "" {
		assetVersion = "dev"
	}
	pages := route.Prefix(h.Path).Name("pannier.admin.").
		Without(inertia.Middleware{}).
		Middleware(
			api.Origin{Via: audit.Admin, IPs: h.AuditIPs},
			// The admin is never for search engines (ADR 0033).
			api.RobotsTag{Value: api.NoIndex},
			// The Content-Security-Policy and its nonce (csp.go), outside
			// Inertia's middleware so the root view and error pages are
			// drawn with the nonce. Nobody frames the admin; it frames the
			// preview origins only.
			contentSecurity{h},
			auth.Session[accounts.User]{},
			pageMiddleware{inertia.Middleware{
				RootView:  "pannier::admin",
				Share:     h.share,
				Version:   func(*web.Request) string { return assetVersion },
				ErrorPage: "Error",
			}},
			// Ends sessions signed out everywhere and those of deactivated
			// users (ADR 0038, section 5): the first of Pannier's own steps
			// after auth.Session, inside Inertia's middleware so its
			// redirect after a PUT, PATCH or DELETE becomes a 303.
			sessionEpoch{h},
			// A role that requires two-step sign-in sends its people
			// without one to set it up first (ADR 0038, note of
			// 2026-12-11).
			requireSecondFactor{h},
			languageView{h},
			// "View as" (ADR 0043): a request of an administrator viewing
			// as a user is made as that user, read-only. Last, so the
			// checks above and the language are the administrator's.
			viewAs{h},
		)

	guest := pages.Middleware(guestOnly{path: h.Path})
	guest.Get("/login", h.loginPage).Name("login")
	guest.Post("/login", h.login).Name("login.store")
	// The language picker of the sign-in and setup pages.
	guest.Post("/language", h.chooseLanguage).Name("language")
	// The setup link is 256 random bits, so it cannot be guessed; the limit
	// keeps anyone from trying at network speed anyway.
	setup := guest.Middleware(middleware.ThrottlePerMinute(10).WithBucket("pannier-setup"))
	setup.Get("/setup/{token}", h.setupPage).Name("setup")
	setup.Post("/setup/{token}", h.setupStore).Name("setup.store")
	// "Forgot password?" (ADR 0038): limited per address and IP address in
	// the handler.
	guest.Get("/forgot-password", h.forgotPage).Name("password.request")
	guest.Post("/forgot-password", h.forgot).Name("password.email")
	// Signing in with a passkey (ADR 0038, phase 2a): the options for the
	// button and the email field's autofill, then the browser's answer.
	// Failed answers also count towards the sign-in limit per address.
	passkeys := guest.Middleware(middleware.ThrottlePerMinute(passkeyLimit).WithBucket("pannier-passkeys"))
	passkeys.Post("/passkeys/options", h.passkeySignInOptions).Name("passkeys.options")
	passkeys.Post("/passkeys/sign-in", h.passkeySignIn).Name("passkeys.signIn")
	// The second factor after a correct password (ADR 0038, phase 2b). Not
	// guest-only: a reset link opened while someone else is signed in
	// leads here too. Each user's wrong codes are limited in the handler.
	secondStep := pages.Middleware(middleware.ThrottlePerMinute(secondStepPagesPerMinute).WithBucket("pannier-two-factor"))
	secondStep.Get("/two-factor", h.secondStepPage).Name("twoFactor")
	secondStep.Post("/two-factor", h.secondStep).Name("twoFactor.store")

	// Invite and reset links (ADR 0038). Signed-in people may open them
	// too: accepting or resetting signs in as the link's person. The
	// secret is 256 random bits; the limit keeps anyone from trying at
	// network speed anyway.
	links := pages.Middleware(linkHeaders{}, middleware.ThrottlePerMinute(LinkPagesPerMinute).WithBucket("pannier-links"))
	links.Get("/invite/{secret}", h.openInvite).Name("invite.open")
	links.Get("/invite", h.invitePage).Name("invite")
	links.Post("/invite", h.acceptInvite).Name("invite.accept")
	links.Get("/reset/{secret}", h.openReset).Name("password.reset.open")
	links.Get("/reset", h.resetPage).Name("password.reset")
	links.Post("/reset", h.resetPassword).Name("password.update")

	signedIn := pages.Middleware(requireUser{path: h.Path})
	signedIn.Get("/", h.home).Name("home")
	// The home dashboard (ADR 0047): one's own layout, and the site's
	// default.
	signedIn.Put("/dashboard", h.saveDashboard).Name("dashboard.update")
	signedIn.Delete("/dashboard", h.resetDashboard).Name("dashboard.reset")
	signedIn.Put("/dashboard/default", h.saveDefaultDashboard).Name("dashboard.default.update")
	signedIn.Delete("/dashboard/default", h.resetDefaultDashboard).Name("dashboard.default.reset")
	signedIn.Post("/logout", h.logout).Name("logout")
	// Setting up a second factor that the person's role requires.
	signedIn.Get(requiredSetupPath, h.requiredSecondFactorPage).Name("twoFactor.required")
	signedIn.Get("/search", h.search).Name("search")

	// String translation (ADR 0046): the site strings as a table.
	signedIn.Get("/strings", h.stringsPage).Name("strings")
	signedIn.Put("/strings", h.saveStrings).Name("strings.update")
	signedIn.Get("/strings/export", h.exportStrings).Name("strings.export")
	signedIn.Post("/strings/import/preview", h.previewImport).Name("strings.import.preview")
	signedIn.Post("/strings/import", h.applyImport).Name("strings.import")

	signedIn.Get("/collections/{collection}", h.index).Name("index")
	signedIn.Get("/collections/{collection}/new", h.newRecord).Name("create")
	signedIn.Post("/collections/{collection}/bulk", h.bulk).Name("bulk")
	signedIn.Post("/collections/{collection}", h.store).Name("store")
	signedIn.Get("/collections/{collection}/tree", h.treeNodes).Name("tree")
	signedIn.Get("/collections/{collection}/{id}", h.edit).Name("edit")
	signedIn.Patch("/collections/{collection}/{id}", h.update).Name("update")
	signedIn.Delete("/collections/{collection}/{id}", h.destroy).Name("destroy")
	signedIn.Get("/collections/{collection}/{id}/versions/{number}", h.showVersion).Name("version")
	signedIn.Post("/collections/{collection}/{id}/versions/{number}/restore", h.restore).Name("restore")
	// "Compare with live" (ADR 0024, note of 2026-12-11): a version's
	// values, as JSON, for the editor's right column.
	signedIn.Get("/collections/{collection}/{id}/versions/{number}/values", h.versionValues).Name("version.values")
	signedIn.Post("/collections/{collection}/{id}/publish", h.publish).Name("publish")
	signedIn.Post("/collections/{collection}/{id}/unpublish", h.unpublish).Name("unpublish")
	signedIn.Post("/collections/{collection}/{id}/duplicate", h.duplicate).Name("duplicate")
	signedIn.Post("/collections/{collection}/{id}/move", h.move).Name("move")
	// A timeline's bar moved to another day or lane (ADR 0050, section 4).
	signedIn.Post("/collections/{collection}/{id}/timeline", h.timelineMove).Name("timeline.move")
	// Record actions (ADR 0050, section 3), run from the editor and the
	// table's row menu; a selection runs them through bulk.
	signedIn.Post("/collections/{collection}/{id}/actions/{action}", h.runAction).Name("actions.run")
	signedIn.Put("/collections/{collection}/{id}/schedule", h.schedule).Name("schedule")
	// Live preview (ADR 0032): a token for the record, then the form's
	// values as the editor types, debounced by the column.
	signedIn.Post("/collections/{collection}/{id}/preview", h.openPreview).Name("preview.open")
	previewing := signedIn.Middleware(middleware.ThrottlePerMinute(previewLimit).WithBucket("pannier-preview"))
	previewing.Put("/preview", h.savePreview).Name("preview.save")
	signedIn.Delete("/collections/{collection}/{id}/schedule", h.unschedule).Name("unschedule")
	// Comments (ADR 0031, phase 3a), asked for and written by the details
	// rail with JSON.
	signedIn.Get("/collections/{collection}/{id}/comments", h.threads).Name("comments")
	signedIn.Post("/collections/{collection}/{id}/comments", h.comment).Name("comments.store")
	signedIn.Patch("/collections/{collection}/{id}/comments/{comment}", h.editComment).Name("comments.update")
	signedIn.Delete("/collections/{collection}/{id}/comments/{comment}", h.deleteComment).Name("comments.destroy")
	signedIn.Post("/collections/{collection}/{id}/comments/{thread}/resolve", h.resolveThread).Name("comments.resolve")
	signedIn.Post("/collections/{collection}/{id}/comments/{thread}/reopen", h.reopenThread).Name("comments.reopen")
	signedIn.Get("/collections/{collection}/{id}/mentions", h.mentionable).Name("comments.mentions")
	// Review workflows (ADR 0031, phase 3b): a document's stage and
	// reviews, the Workflows tool, and My reviews.
	signedIn.Post("/collections/{collection}/{id}/stage", h.moveStage).Name("stage")
	signedIn.Post("/collections/{collection}/{id}/reviews", h.storeReview).Name("reviews.store")
	signedIn.Delete("/collections/{collection}/{id}/reviews/{review}", h.withdrawReview).Name("reviews.destroy")
	signedIn.Get("/workflows", h.workflowsPage).Name("workflows")
	signedIn.Post("/workflows", h.storeWorkflow).Name("workflows.store")
	signedIn.Put("/workflows/{id}", h.updateWorkflow).Name("workflows.update")
	signedIn.Delete("/workflows/{id}", h.destroyWorkflow).Name("workflows.destroy")
	signedIn.Get("/reviews", h.reviewsPage).Name("reviews")
	// Releases (ADR 0031, section 3).
	signedIn.Get("/releases", h.releasesPage).Name("releases")
	signedIn.Post("/releases", h.storeRelease).Name("releases.store")
	signedIn.Get("/releases/{id}", h.releasePage).Name("releases.show")
	signedIn.Put("/releases/{id}", h.updateRelease).Name("releases.update")
	signedIn.Delete("/releases/{id}", h.destroyRelease).Name("releases.destroy")
	signedIn.Post("/releases/{id}/items", h.storeReleaseItem).Name("releases.items.store")
	signedIn.Patch("/releases/{id}/items/{collection}/{record}", h.updateReleaseItem).Name("releases.items.update")
	signedIn.Delete("/releases/{id}/items/{collection}/{record}", h.destroyReleaseItem).Name("releases.items.destroy")
	signedIn.Post("/releases/{id}/publish", h.publishReleaseNow).Name("releases.publish")
	signedIn.Put("/releases/{id}/schedule", h.scheduleReleaseAt).Name("releases.schedule")
	signedIn.Delete("/releases/{id}/schedule", h.unscheduleRelease).Name("releases.unschedule")
	signedIn.Post("/releases/{id}/revert", h.revertReleaseNow).Name("releases.revert")

	// Presence heartbeats (ADR 0028), limited per user across their tabs.
	// Each kind of background request has its own allowance, so a busy
	// one (the search preview while typing) cannot starve another (the
	// tree path, the bell) for someone with many tabs open.
	limited := func(bucket string) web.Middleware {
		return middleware.ThrottlePerMinute(presenceLimit).WithBucket(bucket)
	}
	present := signedIn.Middleware(limited("pannier-presence"))
	present.Post("/collections/{collection}/{id}/presence", h.heartbeat).Name("presence")
	present.Post("/presence/leave", h.leave).Name("presence.leave")
	// The search-result preview, debounced by the editor.
	signedIn.Middleware(limited("pannier-seo-preview")).Post("/collections/{collection}/seo", h.seoPreview).Name("seo")
	// The path a tree page would have, as its editor types (ADR 0040).
	signedIn.Middleware(limited("pannier-tree-path")).Post("/collections/{collection}/path", h.treePath).Name("tree.path")
	// The bell's poll and panel (ADR 0042).
	bell := signedIn.Middleware(limited("pannier-notifications"))
	bell.Get("/notifications/summary", h.notificationSummary).Name("notifications.summary")
	bell.Get("/notifications/recent", h.recentNotifications).Name("notifications.recent")
	signedIn.Get("/notifications", h.notificationsPage).Name("notifications")
	signedIn.Post("/notifications/read-all", h.readAllNotifications).Name("notifications.readAll")
	signedIn.Post("/notifications/{id}/read", h.readNotification).Name("notifications.read")
	// Where publishing moves a page, asked by the editor before it
	// publishes, so its dialog can say so (ADR 0033).
	present.Post("/collections/{collection}/{id}/moves", h.moves).Name("moves")

	_, maxSize, _ := h.Store.MediaLimits()
	signedIn.Get("/media", h.media).Name("media")
	signedIn.Get("/media/search", h.searchMedia).Name("media.search")
	signedIn.Get("/media/folders", h.listMediaFolders).Name("media.folders")
	signedIn.Post("/media/folders", h.createMediaFolder).Name("media.folders.store")
	signedIn.Patch("/media/folders/{id}", h.updateMediaFolder).Name("media.folders.update")
	signedIn.Delete("/media/folders/{id}", h.destroyMediaFolder).Name("media.folders.destroy")
	signedIn.Post("/media/move", h.moveMedia).Name("media.move")
	signedIn.Post("/media", h.uploadMedia).Name("media.store").Limits(web.Limits{Uploads: maxSize + 1<<20})
	signedIn.Get("/media/{id}", h.mediaItem).Name("media.show")
	signedIn.Patch("/media/{id}", h.updateMedia).Name("media.update")
	signedIn.Delete("/media/{id}", h.destroyMedia).Name("media.destroy")

	signedIn.Get("/users", h.users).Name("users")
	signedIn.Get("/users/new", h.newUser).Name("users.create")
	// Administrators invite people rather than type passwords for them
	// (ADR 0038, section 2).
	signedIn.Post("/users/invites", h.storeInvite).Name("users.invites.store")
	signedIn.Get("/users/invites/{invite}", h.showInvite).Name("users.invites.show")
	signedIn.Post("/users/invites/{invite}/resend", h.resendInvite).Name("users.invites.resend")
	signedIn.Post("/users/invites/{invite}/link", h.inviteLink).Name("users.invites.link")
	signedIn.Delete("/users/invites/{invite}", h.revokeInvite).Name("users.invites.destroy")
	signedIn.Get("/users/{id}", h.editUser).Name("users.edit")
	signedIn.Patch("/users/{id}", h.updateUser).Name("users.update")
	signedIn.Delete("/users/{id}", h.destroyUser).Name("users.destroy")
	signedIn.Delete("/users/{id}/tokens/{token}", h.revokeUserToken).Name("users.tokens.destroy")
	// Service accounts and their tokens (ADR 0031, phase 2). People make
	// their own tokens on Account; here they may only be revoked.
	signedIn.Post("/users/service", h.storeServiceAccount).Name("users.service.store")
	signedIn.Post("/users/{id}/tokens", h.storeUserToken).Name("users.tokens.store")
	signedIn.Post("/users/{id}/tokens/{token}/rotate", h.rotateUserToken).Name("users.tokens.rotate")
	signedIn.Post("/users/{id}/deactivate", h.deactivateUser).Name("users.deactivate")
	signedIn.Post("/users/{id}/reactivate", h.reactivateUser).Name("users.reactivate")
	signedIn.Post("/users/{id}/sign-out", h.signOutUser).Name("users.signOut")
	signedIn.Post("/users/{id}/transfer-records", h.transferRecords).Name("users.transferRecords")
	signedIn.Post("/users/{id}/reset-link", h.resetLink).Name("users.resetLink")
	signedIn.Delete("/users/{id}/passkeys/{passkey}", h.destroyUserPasskey).Name("users.passkeys.destroy")
	signedIn.Post("/users/{id}/remove-second-factor", h.removeUserSecondFactor).Name("users.secondFactor.destroy")

	// "View as" (ADR 0043, phase 4): a user's access explained, then the
	// admin as they see it, read-only, until Stop.
	signedIn.Get("/view-as/{id}", h.userAccess).Name("viewAs.show")
	signedIn.Post("/view-as/{id}", h.startViewAs).Name("viewAs.start")
	signedIn.Post("/view-as/stop", h.stopViewAs).Name("viewAs.stop")

	signedIn.Get("/roles", h.roles).Name("roles")
	signedIn.Get("/roles/new", h.newRole).Name("roles.create")
	signedIn.Post("/roles", h.storeRole).Name("roles.store")
	signedIn.Get("/roles/{name}", h.editRole).Name("roles.edit")
	signedIn.Patch("/roles/{name}", h.updateRole).Name("roles.update")
	signedIn.Delete("/roles/{name}", h.destroyRole).Name("roles.destroy")
	signedIn.Post("/roles/{name}/duplicate", h.duplicateRole).Name("roles.duplicate")

	// Calendar sync (ADR 0050): a collection's feeds and imported
	// calendars. Static segments win over a record's ID.
	signedIn.Get("/collections/{collection}/calendar-sync", h.calendarSyncPage).Name("calendars")
	signedIn.Post("/collections/{collection}/calendar-sync/feeds", h.storeCalendarFeed).Name("calendars.feeds.store")
	signedIn.Post("/collections/{collection}/calendar-sync/feeds/{id}/rotate", h.rotateCalendarFeed).Name("calendars.feeds.rotate")
	signedIn.Delete("/collections/{collection}/calendar-sync/feeds/{id}", h.destroyCalendarFeed).Name("calendars.feeds.destroy")
	signedIn.Post("/collections/{collection}/calendar-sync/imports", h.storeCalendarImport).Name("calendars.imports.store")
	signedIn.Post("/collections/{collection}/calendar-sync/imports/{id}/fetch", h.fetchCalendarImport).Name("calendars.imports.fetch")
	signedIn.Patch("/collections/{collection}/calendar-sync/imports/{id}", h.updateCalendarImport).Name("calendars.imports.update")
	signedIn.Delete("/collections/{collection}/calendar-sync/imports/{id}", h.destroyCalendarImport).Name("calendars.imports.destroy")

	// Missing pages (ADR 0033): the redirects' log of paths that answered
	// 404, with Create redirect, Ignore and Remove.
	signedIn.Get("/collections/{collection}/missing", h.missingPage).Name("missing")
	signedIn.Post("/collections/{collection}/missing/ignore", h.ignoreMissing).Name("missing.ignore")
	signedIn.Delete("/collections/{collection}/missing", h.removeMissing).Name("missing.destroy")

	// Webhooks (ADR 0045, phase 2).
	signedIn.Get("/webhooks", h.webhooksPage).Name("webhooks")
	signedIn.Post("/webhooks", h.storeWebhook).Name("webhooks.store")
	signedIn.Get("/webhooks/{id}", h.webhookPage).Name("webhooks.show")
	signedIn.Get("/webhooks/{id}/{tab}", h.webhookPage).Name("webhooks.tab")
	signedIn.Put("/webhooks/{id}", h.updateWebhook).Name("webhooks.update")
	signedIn.Delete("/webhooks/{id}", h.destroyWebhook).Name("webhooks.destroy")
	signedIn.Post("/webhooks/{id}/pause", h.pauseWebhook).Name("webhooks.pause")
	signedIn.Post("/webhooks/{id}/resume", h.resumeWebhook).Name("webhooks.resume")
	signedIn.Post("/webhooks/{id}/rotate", h.rotateWebhook).Name("webhooks.rotate")
	signedIn.Delete("/webhooks/{id}/previous-secret", h.endPreviousSecret).Name("webhooks.previous.destroy")
	signedIn.Post("/webhooks/{id}/test", h.testWebhook).Name("webhooks.test")
	signedIn.Post("/webhooks/{id}/redeliver", h.redeliverFailedWebhook).Name("webhooks.redeliver")
	signedIn.Post("/webhooks/messages/{message}/redeliver", h.redeliverWebhook).Name("webhooks.messages.redeliver")
	signedIn.Get("/mail", h.mailPage).Name("mail")
	signedIn.Put("/mail", h.updateMail).Name("mail.update")
	signedIn.Post("/mail/test", h.testMail).Name("mail.test")
	// The email log (ADR 0035, section 5).
	// The Jobs tool (ADR 0050, section 6).
	signedIn.Get("/jobs", h.jobsPage).Name("jobs")
	signedIn.Post("/jobs/failed/{row}/retry", h.retryJob).Name("jobs.retry")
	signedIn.Delete("/jobs/failed/{row}", h.dismissJob).Name("jobs.dismiss")
	signedIn.Delete("/jobs/queued/{connection}/{row}", h.cancelJob).Name("jobs.cancel")
	signedIn.Post("/jobs/processes/{id}/retry", h.retryRun).Name("jobs.processes.retry")
	signedIn.Post("/jobs/processes/{id}/cancel", h.cancelRun).Name("jobs.processes.cancel")
	signedIn.Get("/mail/log", h.mailLogPage).Name("mail.log")
	// The backup connection, alerts and Domain check (ADR 0035, phase 3).
	signedIn.Get("/mail/backup", h.mailBackupPage).Name("mail.backup")
	signedIn.Put("/mail/backup", h.updateMailBackup).Name("mail.backup.update")
	signedIn.Get("/mail/alerts", h.mailAlertsPage).Name("mail.alerts")
	signedIn.Put("/mail/alerts", h.updateMailAlerts).Name("mail.alerts.update")
	signedIn.Get("/mail/domain", h.mailDomainPage).Name("mail.domain")
	signedIn.Put("/mail/domain", h.updateMailDomain).Name("mail.domain.update")
	signedIn.Post("/mail/domain/check", h.checkMailDomain).Name("mail.domain.check")
	signedIn.Post("/mail/log/{id}/resend", h.resendLogged).Name("mail.log.resend")
	signedIn.Delete("/mail/log", h.destroyLogged).Name("mail.log.destroy")

	// AI in the editor (ADR 0053): its settings beside Mail, and the
	// tasks, limited per person a minute besides the site's own limits.
	signedIn.Get("/ai", h.aiPage).Name("ai")
	signedIn.Put("/ai", h.updateAI).Name("ai.update")
	tasks := signedIn.Middleware(middleware.ThrottlePerMinute(aiPerMinute).WithBucket("pannier-ai"))
	tasks.Get("/ai/models", h.aiModels).Name("ai.models")
	tasks.Post("/ai/translate", h.aiTranslate).Name("ai.translate")
	tasks.Post("/ai/alt-text", h.aiAltText).Name("ai.altText")
	tasks.Post("/ai/text", h.aiText).Name("ai.text")
	tasks.Post("/ai/seo", h.aiSEO).Name("ai.seo")

	signedIn.Get("/system", h.systemPage).Name("system")

	// A form's submissions (ADR 0034).
	signedIn.Get("/forms/{form}/submissions", h.submissionsPage).Name("submissions")
	signedIn.Get("/forms/{form}/submissions/export", h.exportSubmissions).Name("submissions.export")
	signedIn.Patch("/forms/{form}/submissions", h.updateSubmissions).Name("submissions.update")
	signedIn.Delete("/forms/{form}/submissions", h.destroySubmissions).Name("submissions.destroy")
	signedIn.Post("/submissions/mail/{mail}/resend", h.resendSubmissionMail).Name("submissions.resend")
	signedIn.Get("/submissions/{id}/files/{file}", h.downloadSubmissionFile).Name("submissions.files.download")
	// The Submissions tool and Find a person (ADR 0034, phase 2).
	signedIn.Get("/submissions", h.submissionsTool).Name("submissions.tool")
	signedIn.Post("/submissions/person", h.findPerson).Name("submissions.person")
	signedIn.Post("/submissions/person/export", h.exportPerson).Name("submissions.person.export")
	signedIn.Post("/submissions/person/erase", h.erasePerson).Name("submissions.person.erase")

	signedIn.Get("/activity", h.activity).Name("activity")
	signedIn.Get("/activity/export", h.activityExport).Name("activity.export")

	signedIn.Get("/account", h.account).Name("account")
	signedIn.Patch("/account", h.updateAccount).Name("account.update")
	signedIn.Put("/account/language", h.updateLanguage).Name("account.language")
	signedIn.Delete("/account", h.destroyAccount).Name("account.destroy")
	signedIn.Post("/account/sign-out-others", h.signOutOthers).Name("account.signOutOthers")
	signedIn.Post("/account/tokens", h.storeToken).Name("account.tokens.store")
	signedIn.Post("/account/tokens/{token}/rotate", h.rotateToken).Name("account.tokens.rotate")
	signedIn.Delete("/account/tokens/{token}", h.revokeToken).Name("account.tokens.destroy")
	// Passkeys (ADR 0038, phase 2a). Adding one, or removing the password,
	// needs proof of who you are in the last 5 minutes.
	signedIn.Post("/account/confirm/options", h.confirmOptions).Name("account.confirm.options")
	signedIn.Post("/account/confirm", h.confirm).Name("account.confirm")
	signedIn.Post("/account/passkeys/options", h.registrationOptions).Name("account.passkeys.options")
	signedIn.Post("/account/passkeys", h.storePasskey).Name("account.passkeys.store")
	signedIn.Patch("/account/passkeys/{passkey}", h.renamePasskey).Name("account.passkeys.update")
	signedIn.Delete("/account/passkeys/{passkey}", h.destroyPasskey).Name("account.passkeys.destroy")
	signedIn.Delete("/account/password", h.removePassword).Name("account.password.destroy")
	// A second factor (ADR 0038, phase 2b). Starting the setup, new
	// recovery codes and turning it off need proof of who you are in the
	// last 5 minutes; the setup is finished with a code from the new secret.
	signedIn.Post("/account/two-factor/setup", h.beginTOTP).Name("account.twoFactor.setup")
	signedIn.Post("/account/two-factor", h.confirmTOTP).Name("account.twoFactor.store")
	signedIn.Delete("/account/two-factor", h.removeTOTP).Name("account.twoFactor.destroy")
	signedIn.Post("/account/two-factor/recovery-codes", h.regenerateRecoveryCodes).Name("account.twoFactor.recoveryCodes")
}

// share returns the props every admin page receives.
func (h *Handlers) share(r *web.Request) (inertia.Props, error) {
	// The collections the user may read, for the sidebar and the command
	// palette, with whether they may create in each. Guests get none.
	nav := []map[string]any{}
	var user, bell, aiShared any
	// Activity is open to everyone signed in: each sees the changes their
	// roles let them read, and the audit log with @audit (ADR 0031).
	tools := map[string]bool{"users": false, "roles": false, "media": false, "activity": false, "mail": false, "system": false, "submissions": false, "workflows": false, "reviews": false, "webhooks": false, "releases": false, "ai": false, "jobs": false}
	// While an administrator views as a user (ADR 0043), every page is the
	// user's: the sidebar and tools are theirs, and the bell is left out.
	viewing := h.sharedViewing(r)
	u := accounts.Current(r)
	if shown, _ := h.viewing(r); shown != nil {
		u = shown
	}
	if u != nil {
		label := u.Role
		if role, err := accounts.FindRole(r, u.Role); err == nil {
			label = role.Label
			// The System page is for full access only (system.go).
			tools["system"] = h.System != nil && role.Super
		}
		user = map[string]string{"id": u.ID, "name": u.Name, "email": u.Email, "role": u.Role, "roleLabel": label}
		// The bell's unread count (ADR 0042), fresh on every visit.
		if viewing == nil {
			bell = h.unreadNotifications(r, u)
		}
		p := u.Principal()
		tools["activity"] = h.Store.LogScope(r, p).Any()
		aiShared = h.sharedAI(r, p)
		lb := h.labels(r)
		for _, c := range h.Store.Registry().Collections() {
			// A collection read for one's own records only is listed too
			// (ADR 0043): its table shows those.
			if d, _, err := h.Store.Reach(r, p, access.Read, c.Name); err != nil || !d.Allowed {
				continue
			}
			nav = append(nav, map[string]any{
				"name": c.Name, "label": lb.plural(c), "singular": lb.singular(c), "single": c.Single, "drafts": c.Drafts,
				// The developer's line icon (schema.Collection.Icon), or "" for
				// the one the admin picks from the name.
				"icon":      c.Icon,
				"canCreate": h.Store.Can(r, p, access.Create, c.Name).Allowed,
				// The sidebar group: its name, which the browser remembers
				// folded, and its label in the person's language; both ""
				// for the default group, Content.
				"group": c.Group, "groupLabel": lb.text(c.GroupLabel()),
			})
		}
		tools["users"] = h.Store.Can(r, p, access.Read, access.Users).Allowed
		tools["roles"] = h.Store.Can(r, p, access.Read, access.Roles).Allowed
		tools["mail"] = h.Mail != nil && h.Store.Can(r, p, access.Read, access.Mail).Allowed
		// The AI settings (ADR 0053), for whoever may read the mail
		// settings.
		tools["ai"] = h.AI != nil && h.Store.Can(r, p, access.Read, access.Mail).Allowed
		// Review workflows (ADR 0031): the tool that sets them up, and My
		// reviews for whoever may approve in a collection that has one.
		tools["workflows"] = h.Store.Can(r, p, access.Read, access.Workflows).Allowed
		// Releases (ADR 0031), when some collection has drafts.
		tools["releases"] = h.hasDrafts() && h.Store.Can(r, p, access.Read, access.Releases).Allowed
		// Webhooks (ADR 0045).
		tools["webhooks"] = h.Webhooks != nil && h.Store.Can(r, p, access.Read, access.Webhooks).Allowed
		// Background work (ADR 0050, section 6).
		tools["jobs"] = h.Store.Can(r, p, access.Read, access.Jobs).Allowed
		tools["reviews"] = h.mayReview(r, p)
		// The Submissions tool, for whoever may read any form's
		// submissions (ADR 0034, section 13).
		tools["submissions"] = h.mayReadSubmissions(r, p)
		if _, _, ok := h.Store.MediaLimits(); ok {
			tools["media"] = h.Store.Can(r, p, access.Read, access.Media).Allowed
		}
	}
	status, _ := r.Session().Get("pannier.status").(string)
	problem, _ := r.Session().Get("pannier.error").(string)
	token, _ := r.Session().Get("pannier.token").(string)
	// "agent" when the new token is an agent token (ADR 0039).
	tokenAudience, _ := r.Session().Get("pannier.tokenAudience").(string)
	// A new invite or reset link, shown once to copy (ADR 0038).
	link, _ := r.Session().Get(linkFlash).(string)
	// New recovery codes (ADR 0038, phase 2b), shown once, one a line.
	recoveryCodes, _ := r.Session().Get(recoveryCodesFlash).(string)
	return inertia.Props{
		"pannier": map[string]any{
			"name": brand.Name, "path": h.Path, "collections": nav, "tools": tools,
			// The content locales (ADR 0029), none for a site in one language,
			// and the language content is written in when the site names one.
			"locales": h.sharedLocales(), "content": h.sharedContentLanguage(),
			// The site strings collection, whose links open the string
			// translation screen (ADR 0046); "" without one.
			"strings": h.Strings,
			// The interface language (ADR 0036).
			"language": h.sharedLanguage(r),
			// The unread notifications, for the bell (ADR 0042); nil for
			// guests.
			"notifications": bell,
			// Whom an administrator views the admin as (ADR 0043), for the
			// banner; nil otherwise. viewAs says whether "View as" is
			// offered: to full-access administrators.
			"viewingAs": optional(viewing),
			"viewAs":    viewing == nil && mayViewAs(r, accounts.Current(r)),
			// AI in the editor for this person (ADR 0053): its model, or
			// nil when no AI control shows.
			"ai": aiShared,
		},
		"auth":  map[string]any{"user": user},
		"flash": map[string]string{"status": status, "error": problem, "token": token, "tokenAudience": tokenAudience, "link": link, "recoveryCodes": recoveryCodes},
	}, nil
}

// requireUser sends guests to the login page.
type requireUser struct{ path string }

func (m requireUser) Handle(r *web.Request, next web.Next) *web.Response {
	if accounts.Current(r) == nil {
		return web.Redirect(m.path + "/login")
	}
	return next(r)
}

// sessionEpoch ends a session whose user was signed out everywhere since it
// signed in, or was deactivated (ADR 0038, section 5). It runs right after
// auth.Session, which has already loaded the user, so it costs no query.
//
// It invalidates the session rather than calling auth.Logout, which would
// rotate the remember token again and end a fresh sign-in on another
// device, and sends the browser to the sign-in page with "You were signed
// out. Sign in again."; a request that expects JSON, such as a presence
// heartbeat, gets a 401.
type sessionEpoch struct{ h *Handlers }

func (m sessionEpoch) Handle(r *web.Request, next web.Next) *web.Response {
	u := accounts.Current(r)
	if u == nil || accounts.CheckSession(r.Session(), u) {
		return next(r)
	}
	shown := m.h.userLanguage(r, u)
	r.Session().Invalidate()
	guest := m.h.guestLanguage(r)
	message := m.h.Languages.Render(guest.Tag, i18n.M("server.auth.signedOut"))
	if r.ExpectsJSON() {
		return web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: message})
	}
	r.Session().Flash("pannier.status", message)
	return m.h.redirectIn(shown, guest, m.h.Path+"/login")
}

// guestOnly sends signed-in users to the dashboard.
type guestOnly struct{ path string }

func (m guestOnly) Handle(r *web.Request, next web.Next) *web.Response {
	if accounts.Current(r) != nil {
		return web.Redirect(m.path + "/")
	}
	return next(r)
}

// --- Signing in -----------------------------------------------------------

type loginForm struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

func (f *loginForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email,
			rule.Required.Message(formKey("server.form.emailRequired")),
			rule.Email.Message(formKey("server.form.emailInvalid"))),
		rule.Field(&f.Password, rule.Required.Message(formKey("server.form.passwordRequired"))),
	)
}

func (h *Handlers) loginPage(r *web.Request) *web.Response {
	users, err := accounts.CountUsers(r)
	if err != nil {
		return web.Fail(err)
	}
	if users == 0 {
		h.setup.announce(r, h.Path)
	}
	return inertia.Render("Login", inertia.Props{
		"needsSetup": users == 0, "languages": h.languageOptions(), "forgot": h.MailReady(r), "site": siteName(r),
		// Whether the sign-in page offers passkeys (ADR 0038, phase 2a).
		"passkeys": users > 0 && h.PasskeysAvailable(r),
	})
}

// Sign-in throttling: per email address and IP address, so one account
// cannot be guessed at network speed, and per IP address alone, so many
// accounts cannot be tried from one address. Each attempt is taken from
// both counts before the password is checked, atomically, so a burst of
// parallel requests cannot all pass a check made before any of them
// counted. A successful sign-in gives the first count back (clears it), not
// the second, so knowing one password does not reset the limit for
// guessing others. The limits refill steadily (Laravel Go's token bucket):
// after five attempts, one more every twelve seconds.
//
// A third count is per email address alone, from any address (ADR 0038,
// note of 2026-12-11), so a slow guess spread over many addresses is
// limited too: 10 attempts in 15 minutes, then one more every 90 seconds.
// It is keyed by the email address as typed (trimmed, in lower case),
// whether or not an account has it, and refuses with the same answer as
// the others, so it tells nobody which addresses have accounts. A
// successful sign-in clears it.
var (
	signInPerAccount = rate.PerMinute(5)
	signInPerAddress = rate.PerMinute(20)
	signInPerEmail   = rate.Per(10, 15*time.Minute)
)

// signInError is the key of a refused sign-in's message: the form's, not
// a field's, since a wrong password does not mean the email is wrong and
// the page must not say which of the two was.
const signInError = "signIn"

func (h *Handlers) login(r *web.Request) *web.Response {
	form, err := r.Validate[loginForm]()
	if err != nil {
		return h.failForm(r, err)
	}
	email := strings.ToLower(strings.TrimSpace(form.Email))
	accountKey := "pannier-sign-in:" + email + "|" + r.IPNetwork()
	addressKey := "pannier-sign-in-ip:" + r.IPNetwork()
	emailKey := "pannier-sign-in-email:" + email
	// In this order, so an address already refused does not spend the
	// email address's attempts, which its owner shares.
	for _, check := range []struct {
		key   string
		limit rate.Limit
	}{{accountKey, signInPerAccount}, {addressKey, signInPerAddress}, {emailKey, signInPerEmail}} {
		_, err := rate.Attempt(r, check.key, check.limit)
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			h.recordLockout(r, email, check.key, tooMany)
			return h.tooManySignIns(r, tooMany)
		}
		if err != nil {
			return web.Fail(err)
		}
	}
	// Validate, then check, then Login: Laravel Go's way to keep
	// deactivated accounts out (ADR 0038).
	user, err := auth.Validate[accounts.User](r, email, form.Password)
	if err != nil {
		return web.Fail(err)
	}
	// A service account cannot sign in (ADR 0031). It has no password, so
	// Validate never matches; this keeps it so whatever the column holds.
	if user != nil && user.IsService() {
		user = nil
	}
	if user == nil {
		// The attempt was counted above, before the check.
		recordSignIn(r, email, audit.Failed, "wrong_password")
		return web.Invalid(signInError, h.text(r, i18n.M("server.auth.failed")))
	}
	// Only someone who knows the password learns that the account is
	// deactivated; a wrong password gets the usual answer above.
	if !user.Active() {
		recordSignIn(r, email, audit.Failed, "deactivated")
		return web.Invalid(signInError, h.text(r, i18n.M("server.auth.deactivated")))
	}
	// A second factor (ADR 0038, phase 2b): the password was right, so its
	// limit is cleared, but nobody is signed in until a code is entered.
	if on, err := accounts.HasSecondFactor(r, user.ID); err != nil {
		return web.Fail(err)
	} else if on {
		if err := clearSignInLimits(r, accountKey, emailKey); err != nil {
			return web.Fail(err)
		}
		return h.holdSecondStep(r, user, form.Remember, "password")
	}
	if err := auth.Login(r, user, form.Remember); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), user)
	markConfirmed(r, user)
	if err := clearSignInLimits(r, accountKey, emailKey); err != nil {
		return web.Fail(err)
	}
	shown := h.language(r)
	after := shown
	if u, err := accounts.FindUserByEmail(r, email); err == nil {
		if after, err = h.keepChosenLanguage(r, u); err != nil {
			return web.Fail(err)
		}
	}
	recordSignIn(r, email, audit.OK, "")
	// Their role requires a second factor they have not set up: straight
	// to setting it up (ADR 0038, note of 2026-12-11).
	if missing, err := accounts.MissingSecondFactor(r, *user); err != nil {
		return web.Fail(err)
	} else if missing {
		return h.redirectIn(shown, after, h.Path+requiredSetupPath)
	}
	return h.redirectIn(shown, after, h.Path+"/")
}

// clearSignInLimits gives back the counts a right password clears.
func clearSignInLimits(r *web.Request, keys ...string) error {
	for _, key := range keys {
		if err := rate.Clear(r, key); err != nil {
			return err
		}
	}
	return nil
}

// tooManySignIns answers a throttled sign-in with 429 Too Many Requests and
// Retry-After. The admin gets the login page back with the message under
// the email field, so nothing typed is lost; a JSON client gets the message.
func (h *Handlers) tooManySignIns(r *web.Request, tooMany *rate.TooManyAttemptsError) *web.Response {
	seconds := max(int(math.Ceil(tooMany.RetryAfter.Seconds())), 1)
	message := h.text(r, i18n.M("server.auth.throttled", "count", seconds))
	if r.ExpectsJSON() {
		return web.Fail(&web.Error{Status: http.StatusTooManyRequests, Message: message, Header: tooMany.Header()})
	}
	res := inertia.Render("Login", inertia.Props{
		"needsSetup": false, "languages": h.languageOptions(), "forgot": h.MailReady(r), "passkeys": h.PasskeysAvailable(r),
		"site": siteName(r), "errors": map[string]string{signInError: message},
	}).
		WithStatus(http.StatusTooManyRequests)
	maps.Copy(res.Header, tooMany.Header())
	return res
}

func (h *Handlers) logout(r *web.Request) *web.Response {
	shown := h.language(r)
	if u := accounts.Current(r); u != nil {
		report(r, audit.Event{
			Event: audit.SignedOut, Subject: u.TableName(), SubjectID: u.ID, Data: map[string]any{"title": u.Name},
		}.Actor(u.Principal()))
	}
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}
	return h.redirectIn(shown, h.guestLanguage(r), h.Path+"/login")
}

// fail turns a store error into a page response: validation errors go back
// to the form, and refusals go back with a message the page shows.
func (h *Handlers) fail(r *web.Request, err error) *web.Response {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
	)
	switch {
	case errors.Is(err, store.ErrUnknownCollection), errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrNoMedia):
		return web.Abort(http.StatusNotFound)
	case errors.As(err, &invalid):
		return web.InvalidErrors(h.fieldErrors(r, invalid))
	case errors.As(err, &denied):
		if r.Method == http.MethodGet {
			return web.Abortf(http.StatusForbidden, "%s", h.reason(r, denied.Decision))
		}
		h.flashError(r, h.reason(r, denied.Decision))
		return web.Back()
	case errors.As(err, &conflict):
		h.flashError(r, h.conflictText(r, conflict))
		return web.Back()
	case hookFailed(err) && r.Method != http.MethodGet:
		// The log names the hook; the editor learns only that the change
		// was not saved (ADR 0030).
		laravel.Report(r, err)
		h.flashError(r, h.text(r, notSaved))
		return web.Back()
	}
	return web.Fail(err)
}

// notSaved is what an editor sees when a hook fails with an error that is
// not meant for them.
var notSaved = i18n.M("server.error.notSaved")

// hookFailed reports whether err is a hook's own failure (a store.HookError
// or hooks nested too deep), as opposed to a refusal meant for the editor.
func hookFailed(err error) bool {
	var hookErr *store.HookError
	return errors.As(err, &hookErr) || errors.Is(err, store.ErrHookDepth)
}

// --- Helpers ---------------------------------------------------------------

func principal(r *web.Request) access.Principal {
	return accounts.Current(r).Principal()
}

// draft reports whether the admin shows the user c's working copies: for
// a collection with drafts, when they may preview it. Otherwise it shows
// what the site shows.
//
// A role that reads drafts of its own records only (ADR 0043) works in
// working copies too: its table lists its own, and a record of someone
// else's opens as published (draftOf).
func (h *Handlers) draft(r *web.Request, c *schema.Collection) bool {
	if !c.Drafts {
		return false
	}
	d, _, err := h.Store.Reach(r, principal(r), access.Preview, c.Name)
	return err == nil && d.Allowed
}

// draftOf is draft for one record: false for someone else's record when
// the role reads drafts of its own records only, so it is read as
// published (ADR 0043).
func (h *Handlers) draftOf(r *web.Request, c *schema.Collection, id string) bool {
	if !h.draft(r, c) || id == "" {
		return h.draft(r, c)
	}
	ok, err := h.Store.Reaches(r, principal(r), access.Preview, c.Name, id)
	return err == nil && ok
}

func (h *Handlers) collection(r *web.Request) (*schema.Collection, bool) {
	c := h.Store.Registry().Collection(r.PathValue("collection"))
	return c, c != nil
}

func (h *Handlers) can(r *web.Request, c *schema.Collection) map[string]any {
	p := principal(r)
	out := map[string]any{}
	actions := []access.Action{access.Create, access.Update, access.Delete}
	if c.Drafts {
		actions = append(actions, access.Publish, access.Preview)
	}
	for _, action := range actions {
		// An action a role holds for its own records only (ADR 0043) is
		// allowed here, marked own: each record decides (canRecord).
		d, owner, err := h.Store.Reach(r.Context(), p, action, c.Name)
		if err != nil {
			d = h.Store.Can(r.Context(), p, action, c.Name)
		}
		out[string(action)] = map[string]any{"allowed": d.Allowed, "reason": h.reason(r, d), "own": owner != ""}
	}
	out["comment"] = h.commentCan(r, c.Name)
	return out
}

// describe returns what the admin's generic pages need to know about a
// collection, with its labels in the editor's language (labels.go).
func describe(lb labeller, reg *schema.Registry, c *schema.Collection) map[string]any {
	d := map[string]any{
		"name": c.Name, "label": lb.plural(c), "singular": lb.singular(c), "single": c.Single, "icon": c.Icon,
		"drafts": c.Drafts, "titleField": c.TitleField, "fields": describeFields(lb, reg, c, c.Fields),
		"columns": c.DefaultColumns(),
	}
	// The editor's tabs (ADR 0041): the first tab's title, when the
	// collection renames it, for a collection in which a field has a tab.
	if c.UsesTabs() {
		d["tabs"] = map[string]any{"first": lb.text(c.TabLabel(c.FirstTab))}
	}
	// The fields of the "Search engines" card (ADR 0033), and whether it
	// shows the search-result preview.
	if names := c.SEOFields(); len(names) > 0 {
		d["seo"] = map[string]any{"fields": names, "preview": c.SEO != nil}
	}
	// Reverse fields (ADR 0041): read-only cards on the editor.
	if len(c.ReverseFields()) > 0 {
		d["reverse"] = describeReverse(lb, reg, c)
	}
	return d
}

// fieldNames is what a page that lists what versions of c changed needs
// to name the fields: version.Changed holds field names, a localized
// field's with its locale ("slug.el", ADR 0029). It has each top-level
// field's name and label in the editor's language.
func fieldNames(lb labeller, c *schema.Collection) map[string]any {
	fields := make([]map[string]any, 0, len(c.Fields))
	for _, f := range c.Fields {
		fields = append(fields, map[string]any{"name": f.Name, "label": lb.text(c.FieldLabel(f))})
	}
	d := map[string]any{"fields": fields}
	if names := c.SEOFields(); len(names) > 0 {
		d["seo"] = map[string]any{"fields": names, "preview": c.SEO != nil}
	}
	return d
}

// describeFields describes fields of c for the admin's inputs. A group
// also has "fields", its items' sub-fields, and a blocks field "blocks",
// its block types, each with "name", "label", "help" and "fields"; both
// have "minItems" and "maxItems". Sub-fields are described the same way,
// so the editor can reuse its inputs inside items. Labels, help, section
// and tab titles and the labels of select options are in the editor's
// language.
func describeFields(lb labeller, reg *schema.Registry, c *schema.Collection, list []*schema.Field) []map[string]any {
	fields := make([]map[string]any, 0, len(list))
	for _, f := range list {
		d := map[string]any{
			"name": f.Name, "kind": f.Kind, "label": lb.text(c.FieldLabel(f)), "help": lb.text(c.FieldHelp(f)),
			"required": f.Required, "private": f.Private, "options": f.Options, "target": f.Target,
			"source": f.Source, "maxLength": f.MaxLen(), "default": f.Default,
			"places": f.Places, "accept": f.Accept, "images": f.Images,
			"section": lb.text(c.SectionLabel(f.Section)), "sidebar": f.Sidebar, "collapsed": f.Collapsed,
			"tab": lb.text(c.TabLabel(f.Tab)), "half": f.Half, "localized": f.Localized,
		}
		if f.PageLayout {
			// The page's main blocks field (ADR 0032, phase 3).
			d["pageLayout"] = true
		}
		if f.UploadFolder != "" {
			// Where the field's uploads go, by path (ADR 0044).
			d["uploadFolder"] = f.UploadFolder
		}
		if f.Builtin() {
			d["builtin"] = true
		}
		if f.ReadDefault != nil {
			// A site string's default (ADR 0040), which the site shows
			// while the field is empty: the input's placeholder.
			d["readDefault"] = f.ReadDefault
		}
		if add := lb.addLabel(c, f); add != "" {
			d["addLabel"] = add
		}
		if labels := lb.options(c, f); labels != nil {
			d["optionLabels"] = labels
		}
		if len(f.Tones) > 0 {
			d["tones"] = f.Tones
		}
		// Rules (ADR 0041), which the form evaluates on every change with
		// admin/src/lib/rules.ts.
		if f.When != nil {
			d["when"] = f.When
		}
		if f.RequiredWhen != nil {
			d["requiredWhen"] = f.RequiredWhen
		}
		if f.KeepWhenHidden {
			d["keepWhenHidden"] = true
		}
		if f.Kind == schema.KindLink {
			// What the link input offers (ADR 0040): its kinds, and the
			// collections a link to a record may point at.
			d["linkKinds"] = f.Kinds()
			targets := []map[string]any{}
			for _, name := range f.Targets {
				if tc := reg.Collection(name); tc != nil && f.AllowsLink(schema.LinkRecord) {
					targets = append(targets, map[string]any{"name": tc.Name, "label": lb.plural(tc), "singular": lb.singular(tc)})
				}
			}
			d["targets"] = targets
		}
		if f.Kind == schema.KindMultiSelect || f.Kind == schema.KindRelations {
			// 0 for no limit (ADR 0041, ADR 0055).
			d["minItems"], d["maxItems"] = f.MinItems, f.MaxItems
		}
		if f.IsList() {
			d["minItems"], d["maxItems"] = f.MinItems, f.ItemLimit()
			if f.Kind == schema.KindGroup {
				d["fields"] = describeFields(lb, reg, c, f.Fields)
			} else {
				blocks := make([]map[string]any, len(f.Blocks))
				for i, b := range f.Blocks {
					blocks[i] = map[string]any{"name": b.Name, "label": lb.text(c.BlockLabel(b)), "help": lb.text(c.BlockHelp(b)), "preview": b.PreviewURL(), "fields": describeFields(lb, reg, c, b.Fields)}
				}
				d["blocks"] = blocks
			}
		}
		fields = append(fields, d)
	}
	return fields
}
