// Package api serves the REST API for every collection under /api/v1.
//
// Handlers are thin: they read the request, call the store, and turn the
// result or error into JSON. Validation, permissions and versioning all live
// in the store, so the API and the admin behave the same way.
//
// Reads take an optional token: a request without an Authorization header
// is a guest, who may read what the Public role allows. A wrong or revoked
// token is always a 401, never a silent fall back to guest. Writes and
// earlier versions need a token.
package api

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/actions"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Handlers holds what the API needs.
type Handlers struct {
	Store *store.Store
	// Preview checks and reads with live preview tokens (ADR 0032), or nil.
	Preview PreviewReader
	// OpenAPI is the generated OpenAPI document.
	OpenAPI map[string]any
	// PublicRateLimit is how many requests a minute one IP address may make
	// without a token. Zero means DefaultPublicRateLimit; a negative number
	// turns the limit off.
	PublicRateLimit int
	// TokenRateLimit is how many requests a minute each token may make,
	// unless the token has a limit of its own. Zero means no limit.
	TokenRateLimit int
	// PublicMaxAge is how long a browser or CDN may reuse a response to a
	// guest without asking again. Zero means it must ask every time
	// ("no-cache"), and gets a 304 when nothing changed.
	PublicMaxAge time.Duration
	// MediaDisk serves image variants. Without it they are 404s.
	MediaDisk *storage.Disk
	// AuditIPs is how much of a client's IP address changesets and audit
	// events keep (ADR 0031).
	AuditIPs audit.IPMode
	// SiteSEO returns the site's own search engine metadata in a locale
	// (ADR 0033), for GET /seo/site.
	SiteSEO func(ctx context.Context, locale string) (any, error)
	// SEOFiles serves the site's sitemaps, robots.txt and llms.txt (ADR
	// 0033), for a front end to proxy. Without it, the site has no routes
	// and the API none of these.
	SEOFiles SEOFiles
	// Redirects answers the site's redirects (ADR 0033), for a front end
	// elsewhere. Without it, the application has no redirects collection.
	Redirects Redirects
	// CopyTitle returns the titles of the copies POST
	// /{collection}/{id}/duplicate makes for the token's user
	// (store.DuplicateOptions.CopyTitle). Nil writes English.
	CopyTitle func(r *web.Request, user string) func(locale, title string) string
	// Forms serves the forms' definitions and submissions (ADR 0034).
	// Without it, the application has no forms collection.
	Forms Forms
	// Webhooks serves /webhooks (ADR 0045, phase 4).
	Webhooks Webhooks
	// Calendars answers a calendar feed's address (ADR 0050), or is nil
	// when no collection offers feeds.
	Calendars func(r *web.Request) *web.Response
	// Actions runs the application's record actions (ADR 0050), or is
	// nil without any.
	Actions actions.Service
}

// Redirects answers a front end's questions about the site's redirects,
// as the caller p, who needs read permission on the redirects collection.
type Redirects interface {
	// Redirect answers GET /seo/redirect?path=&locale=: where the site
	// sends a path that has no page, or a 404.
	Redirect(r *web.Request, p access.Principal, path, locale string) *web.Response
	// Redirects answers GET /seo/redirects: every rule, with pages
	// resolved to their addresses, and an ETag.
	Redirects(r *web.Request, p access.Principal) *web.Response
}

// SEOFiles serves the site's sitemaps, robots.txt and llms.txt for the
// API. The sitemaps and llms.txt list what the caller p may read.
type SEOFiles interface {
	// Robots answers GET /seo/robots.txt.
	Robots(r *web.Request) *web.Response
	// SitemapIndex answers GET /seo/sitemap.xml.
	SitemapIndex(r *web.Request, p access.Principal) *web.Response
	// LLMs answers GET /seo/llms.txt.
	LLMs(r *web.Request, p access.Principal) *web.Response
	// SitemapStyle answers GET /seo/sitemaps/style.css, which the sitemaps
	// link to for a person who opens one.
	SitemapStyle(r *web.Request) *web.Response
	// Sitemaps names the collections that have sitemap files.
	Sitemaps() []string
	// SitemapFile answers GET /seo/sitemaps/{collection}.xml.
	SitemapFile(r *web.Request, p access.Principal, collection string) *web.Response
	// Sitemap answers GET /seo/sitemap?collection=&after=, a file's
	// entries as JSON.
	Sitemap(r *web.Request, p access.Principal, collection, after string) *web.Response
}

// NoIndex is the X-Robots-Tag of the admin and the API: no page of theirs
// belongs in search results, and no link on them should be followed.
const NoIndex = "noindex, nofollow"

// RobotsTag sets the X-Robots-Tag header to Value on every response that
// has none of its own.
type RobotsTag struct{ Value string }

func (m RobotsTag) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	if res.Header.Get("X-Robots-Tag") == "" {
		res.Header.Set("X-Robots-Tag", m.Value)
	}
	return res
}

// DefaultPublicRateLimit is the default number of requests a minute one IP
// address may make without a token.
const DefaultPublicRateLimit = 120

// Routes registers the API on a router in Laravel Go's api group, which
// already prefixes every path with /api.
func (h Handlers) Routes(route *routing.Router) {
	base := route.Prefix("/v1").Name("pannier.api.").Middleware(Origin{Via: audit.API, IPs: h.AuditIPs})
	// Nothing the API answers belongs in search results (ADR 0033), but
	// the images a site shows from it, image variants below, may.
	v1 := base.Middleware(RobotsTag{Value: NoIndex}, previewGate{h})
	v1.Get("/openapi.json", h.openAPI).Name("openapi")

	// Reads take an optional token; guests are throttled per IP address.
	// Writes and history need a token.
	// Each token is throttled by its own count (ADR 0031).
	tokens := tokenLimit{perMinute: h.TokenRateLimit}
	read := v1.Middleware(optionalToken{}, guestLimit{perMinute: h.PublicRateLimit}, tokens, caching{publicMaxAge: h.PublicMaxAge})
	authed := v1.Middleware(auth.Via(bearerToken), tokens, caching{})

	// The activity log (ADR 0031). Static paths win over /{collection}, and
	// no collection may be called "audit".
	authed.Get("/audit", h.auditLog).Name("audit")
	authed.Get("/audit/export", h.auditExport).Name("audit.export")

	// Review workflows (ADR 0031, phase 3b). No collection may be called
	// "workflows".
	h.workflowRoutes(authed)

	// Releases (ADR 0031, section 3). No collection may be called
	// "releases".
	h.releaseRoutes(authed)

	// Webhooks (ADR 0045, phase 4), for tokens made for them. No
	// collection may be called "webhooks".
	h.webhookRoutes(authed)

	// Calendar feeds (ADR 0050, calendar sync): the token in the address
	// is the credential, so no bearer token is read; each IP address is
	// limited as guests are. No collection may be called "calendars".
	if h.Calendars != nil {
		v1.Middleware(guestLimit{perMinute: h.PublicRateLimit}).Get("/calendars/{token}", h.Calendars).Name("calendars.feed")
	}

	// Search engines (ADR 0033): the site's own metadata, for pages that
	// are not records. Its values end up in every page's head, so guests
	// may read it whatever the Public role says. No collection may be
	// called "seo".
	if h.SiteSEO != nil {
		read.Get("/seo/site", h.siteSEO).Name("seo.site")
	}
	// The site's sitemaps and robots.txt, the same documents the site
	// itself serves, for a front end to proxy; and a file's entries as
	// JSON, for one that renders its own.
	if h.SEOFiles != nil {
		read.Get("/seo/robots.txt", h.SEOFiles.Robots).Name("seo.robots")
		read.Get("/seo/llms.txt", func(r *web.Request) *web.Response {
			return h.SEOFiles.LLMs(r, principal(r))
		}).Name("seo.llms")
		read.Get("/seo/sitemap.xml", func(r *web.Request) *web.Response {
			return h.SEOFiles.SitemapIndex(r, principal(r))
		}).Name("seo.sitemap.index")
		// One fixed path per file: a pattern such as /seo/sitemaps/{file}
		// would be as specific as /{collection}/{id}/versions.
		for _, name := range h.SEOFiles.Sitemaps() {
			read.Get("/seo/sitemaps/"+name+".xml", func(r *web.Request) *web.Response {
				return h.SEOFiles.SitemapFile(r, principal(r), name)
			}).Name("seo.sitemaps." + name)
		}
		read.Get("/seo/sitemaps/style.css", h.SEOFiles.SitemapStyle).Name("seo.sitemaps.style")
		read.Get("/seo/sitemap", func(r *web.Request) *web.Response {
			q := r.URL.Query()
			if q.Get("collection") == "" {
				return web.Invalid("collection", "Name the collection whose sitemap to read.")
			}
			return h.SEOFiles.Sitemap(r, principal(r), q.Get("collection"), q.Get("after"))
		}).Name("seo.sitemap")
	}

	// Redirects, for a front end's not-found handler or edge middleware,
	// and for loading every rule into a CDN or framework at build time.
	if h.Redirects != nil {
		read.Get("/seo/redirect", func(r *web.Request) *web.Response {
			q := r.URL.Query()
			if q.Get("path") == "" {
				return web.Invalid("path", "Give the path to look up, such as /blog/old-post.")
			}
			return h.Redirects.Redirect(r, principal(r), q.Get("path"), q.Get("locale"))
		}).Name("seo.redirect")
		read.Get("/seo/redirects", func(r *web.Request) *web.Response {
			return h.Redirects.Redirects(r, principal(r))
		}).Name("seo.redirects")
	}

	// The media library. Its static paths win over /{collection}, and no
	// collection may be called "media".
	_, maxSize, _ := h.Store.MediaLimits()
	read.Get("/media", h.listMedia).Name("media.list")
	// Folders (ADR 0044). Not under /media/: DELETE /media/folders/{id}
	// would be as specific as DELETE /{collection}/{id}/schedule, and no
	// collection name has a hyphen.
	read.Get("/media-folders", h.listMediaFolders).Name("media.folders.list")
	authed.Post("/media-folders", h.createMediaFolder).Name("media.folders.create")
	authed.Patch("/media-folders/{id}", h.updateMediaFolder).Name("media.folders.update")
	authed.Delete("/media-folders/{id}", h.destroyMediaFolder).Name("media.folders.delete")
	authed.Post("/media", h.uploadMedia).Name("media.upload").Limits(web.Limits{Uploads: maxSize + 1<<20})
	read.Get("/media/{id}", h.showMedia).Name("media.show")
	authed.Patch("/media/{id}", h.updateMedia).Name("media.update")
	authed.Delete("/media/{id}", h.destroyMedia).Name("media.delete")
	authed.Get("/media/{id}/versions", h.mediaVersions).Name("media.versions")
	// Image variants (ADR 0026) are public like the originals and cached
	// forever, so they skip the guest limit and the API's cache headers.
	base.Get("/media/{id}/variants/{preset}/{file}", h.mediaVariant).Name("media.variant")

	// Forms (ADR 0034): before /{collection}, whose /forms/{id} reads
	// the form records themselves. No collection may be called
	// "submissions".
	h.formRoutes(v1, read, authed)

	read.Get("/{collection}", h.list).Name("list")
	authed.Post("/{collection}", h.create).Name("create")
	read.Get("/{collection}/{id}", h.show).Name("show")
	authed.Patch("/{collection}/{id}", h.update).Name("update")
	authed.Delete("/{collection}/{id}", h.destroy).Name("delete")
	authed.Get("/{collection}/{id}/versions", h.versions).Name("versions")
	authed.Delete("/{collection}/{id}/locales/{locale}", h.destroyLocale).Name("locales.delete")
	authed.Post("/{collection}/{id}/duplicate", h.duplicate).Name("duplicate")
	// Record actions (ADR 0050, section 3).
	authed.Post("/{collection}/{id}/actions/{action}", h.runAction).Name("actions.run")
	h.commentRoutes(authed)
	h.documentWorkflowRoutes(authed)

	// Publishing, for collections with drafts (ADR 0024).
	authed.Post("/{collection}/{id}/publish", h.publish).Name("publish")
	authed.Post("/{collection}/{id}/unpublish", h.unpublish).Name("unpublish")
	authed.Put("/{collection}/{id}/schedule", h.schedule).Name("schedule")
	authed.Delete("/{collection}/{id}/schedule", h.unschedule).Name("unschedule")
}

// guestDrafts is the answer to a guest who asks for drafts.
const guestDrafts = "Drafts need a token. Visitors without one see only published records."

// bearerToken authenticates a request by its API token. An agent token is
// refused with a 403 that says where it works (ADR 0039).
func bearerToken(r *web.Request) (*accounts.Token, error) {
	return accounts.FindToken(r, r.BearerToken(), accounts.AudienceAPI)
}

// optionalToken authenticates a request that sends an Authorization header
// (or a test's ActingAs user) like auth.Via, so a wrong or revoked token is
// a 401. A request without one goes on as a guest.
type optionalToken struct{}

func (optionalToken) Handle(r *web.Request, next web.Next) *web.Response {
	if _, ok := previewOf(r); ok {
		return next(r) // Checked by previewGate.
	}
	if r.Header.Get("Authorization") == "" && auth.ID(r) == "" {
		return next(r)
	}
	return auth.Via(bearerToken).Handle(r, next)
}

// guestLimit throttles guests per IP address. Requests with a token are
// not counted.
type guestLimit struct{ perMinute int }

func (m guestLimit) Handle(r *web.Request, next web.Next) *web.Response {
	if m.perMinute < 0 || principal(r).Kind != access.Guest {
		return next(r)
	}
	limit := m.perMinute
	if limit == 0 {
		limit = DefaultPublicRateLimit
	}
	return middleware.ThrottlePerMinute(limit).WithBucket("pannier-public").Handle(r, next)
}

// tokenLimit throttles each token by its ID: its own limit, or else the
// site's TokenRateLimit; with neither, it is not limited (ADR 0031). It
// runs after the token is authenticated, so a refused token never counts.
type tokenLimit struct{ perMinute int }

func (m tokenLimit) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return next(r)
	}
	t := auth.User[accounts.Token](r)
	if t == nil {
		return next(r)
	}
	limit := m.perMinute
	if t.RateLimit != nil {
		limit = *t.RateLimit
	}
	if limit <= 0 {
		return next(r)
	}
	return middleware.ThrottlePerMinute(limit).WithBucket("pannier-token").WithKey("token:"+t.ID).Handle(r, next)
}

// caching gives successful GET responses an ETag, so an unchanged response
// is a 304, and a Cache-Control header: guests' responses are the same for
// every guest, so a CDN may keep them but must ask again unless
// publicMaxAge says otherwise; responses to a token stay out of every
// cache. Every response varies by the Authorization header.
type caching struct{ publicMaxAge time.Duration }

func (m caching) Handle(r *web.Request, next web.Next) *web.Response {
	headers := middleware.CacheHeaders{Private: true, NoStore: true, ETag: true}
	if principal(r).Kind == access.Guest {
		headers = middleware.CacheHeaders{Public: true, NoCache: m.publicMaxAge <= 0, MaxAge: m.publicMaxAge, ETag: true}
	}
	res := headers.Handle(r, func(r *web.Request) *web.Response {
		res := next(r)
		if r.Method == http.MethodGet && cmp.Or(res.Status, http.StatusOK) == http.StatusOK && res.Header.Get("ETag") == "" {
			if tag, ok := contentETag(res.Body); ok {
				res.Header.Set("ETag", tag)
			}
		}
		return res
	})
	res.Header.Add("Vary", "Authorization")
	return res
}

// contentETag returns a weak ETag for a JSON body. Laravel Go encodes maps
// in no fixed order, so CacheHeaders' own ETag, a hash of the bytes, would
// differ for every response. This one hashes the JSON with its keys sorted
// and numbers kept as written, so equal content gives an equal ETag. It is
// weak because equal content may still differ byte for byte.
func contentETag(body []byte) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	canonical, err := json.Marshal(v) // encoding/json sorts map keys.
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(canonical)
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`, true
}

// principal returns the request's token as a principal, or a guest when no
// token was sent (only reads allow that).
func principal(r *web.Request) access.Principal {
	if pv, ok := previewOf(r); ok {
		return pv.p
	}
	if auth.ID(r) == "" {
		return access.GuestPrincipal()
	}
	return auth.User[accounts.Token](r).Principal()
}

func (h Handlers) reg() *schema.Registry { return h.Store.Registry() }

// collection returns the collection the request's path names.
func (h Handlers) collection(r *web.Request) *schema.Collection {
	return h.reg().Collection(r.PathValue("collection"))
}

// record returns a JSON response of rec with its keys in the order the
// schema declares.
func (h Handlers) record(r *web.Request, rec store.Record) *web.Response {
	return web.JSON(OrderedRecord(h.reg(), h.collection(r), rec))
}

func (h Handlers) openAPI(r *web.Request) *web.Response {
	return web.JSON(h.OpenAPI)
}

func (h Handlers) siteSEO(r *web.Request) *web.Response {
	site, err := h.SiteSEO(r, r.URL.Query().Get("locale"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(site)
}

func (h Handlers) list(r *web.Request) *web.Response {
	opts, errs := ParseListOptions(r.URL.Query())
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	if opts.Draft && principal(r).Kind == access.Guest {
		return message(http.StatusUnauthorized, guestDrafts)
	}
	page, err := h.Store.List(r, principal(r), r.PathValue("collection"), opts)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(orderedPage(h.reg(), h.collection(r), page))
}

func (h Handlers) show(r *web.Request) *web.Response {
	if pv, ok := previewOf(r); ok {
		return h.showPreview(r, pv)
	}
	collection, id, p := r.PathValue("collection"), r.PathValue("id"), principal(r)
	q := r.URL.Query()
	opts, errs := ParseRead(q)
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	var (
		record store.Record
		err    error
	)
	if (q.Has("version") || q.Has("at")) && p.Kind == access.Guest {
		return message(http.StatusUnauthorized, "Earlier versions need a token. Visitors without one see only current records.")
	}
	if opts.Draft && p.Kind == access.Guest {
		return message(http.StatusUnauthorized, guestDrafts)
	}
	switch {
	case q.Has("version"):
		n, convErr := strconv.ParseInt(q.Get("version"), 10, 64)
		if convErr != nil {
			return message(http.StatusBadRequest, "The version parameter must be a whole number.")
		}
		record, err = h.Store.GetVersion(r, p, collection, id, n, opts)
	case q.Has("at"):
		at, parseErr := time.Parse(time.RFC3339Nano, q.Get("at"))
		if parseErr != nil {
			return message(http.StatusBadRequest, "The at parameter must be a time such as 2026-12-07T09:30:00Z.")
		}
		record, err = h.Store.GetAt(r, p, collection, id, at, opts)
	default:
		record, err = h.Store.Get(r, p, collection, id, opts)
	}
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record)
}

func (h Handlers) create(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	record, err := h.Store.CreateIn(r, principal(r), r.PathValue("collection"), r.URL.Query().Get("locale"), input)
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record).WithStatus(http.StatusCreated)
}

// duplicate copies a record, and with ?with=subpages, in a tree
// collection, the pages under it, keeping their places under the copy
// (docs/duplicating.md). It answers 201 with the copies, the record's
// first, in data.
func (h Handlers) duplicate(r *web.Request) *web.Response {
	c := h.collection(r)
	if c == nil {
		return Fail(store.ErrUnknownCollection)
	}
	opts := store.DuplicateOptions{}
	var errs validation.Errors
	switch with := r.URL.Query().Get("with"); {
	case with == "":
	case with != "subpages":
		errs.Add("with", "with takes subpages, the pages under a page of a tree, or nothing.")
	case !c.Tree:
		errs.Add("with", c.Name+" are not in a tree, so they have no subpages to copy.")
	default:
		opts.Subpages = true
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	p := principal(r)
	if h.CopyTitle != nil {
		user := ""
		if auth.ID(r) != "" {
			user = auth.User[accounts.Token](r).UserID
		}
		opts.CopyTitle = h.CopyTitle(r, user)
	}
	copies, err := h.Store.Duplicate(r, p, c.Name, r.PathValue("id"), opts)
	if err != nil {
		return Fail(err)
	}
	// Each copy as a read of it in ?locale= answers it, with its path; a
	// caller who may not read drafts gets it as the create wrote it.
	locale := r.URL.Query().Get("locale")
	data := make([]any, len(copies))
	for i, rec := range copies {
		if read, err := h.Store.Get(r, p, c.Name, rec["id"].(string), store.ReadOptions{Draft: true, Locale: locale}); err == nil {
			rec = read
		}
		data[i] = OrderedRecord(h.reg(), c, rec)
	}
	return web.JSON(map[string]any{"data": data}).WithStatus(http.StatusCreated)
}

func (h Handlers) update(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	record, err := h.Store.UpdateIn(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.URL.Query().Get("locale"), input)
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record)
}

// destroyLocale removes a record's values in one locale, which then reads
// its fallback's.
func (h Handlers) destroyLocale(r *web.Request) *web.Response {
	record, err := h.Store.DeleteLocale(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("locale"))
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record)
}

func (h Handlers) destroy(r *web.Request) *web.Response {
	if err := h.Store.Delete(r, principal(r), r.PathValue("collection"), r.PathValue("id")); err != nil {
		return Fail(err)
	}
	return web.NoContent()
}

func (h Handlers) versions(r *web.Request) *web.Response {
	versions, err := h.Store.History(r, principal(r), r.PathValue("collection"), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": orderedVersions(h.reg(), h.collection(r), versions)})
}

// readBody reads a JSON object body, which may be empty.
func readBody(r *web.Request) (map[string]any, bool) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, false
	}
	input := map[string]any{}
	if len(bytes.TrimSpace(data)) == 0 {
		return input, true
	}
	if string(bytes.TrimSpace(data)) == "null" {
		return input, true
	}
	if err := json.Unmarshal(data, &input); err != nil || input == nil {
		return nil, false
	}
	return input, true
}

// expectedVersion reads "_version" from a body: the version the caller
// last saw, or zero.
func expectedVersion(input map[string]any) (int64, validation.Errors) {
	raw, ok := input["_version"]
	if !ok || raw == nil {
		return 0, nil
	}
	n, isNumber := raw.(float64)
	if !isNumber || n < 1 || n != float64(int64(n)) {
		var errs validation.Errors
		errs.Add("_version", "The _version field must be the number of the version you last saw.")
		return 0, errs
	}
	return int64(n), nil
}

func (h Handlers) publish(r *web.Request) *web.Response {
	input, ok := readBody(r)
	if !ok {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	expect, errs := expectedVersion(input)
	opts := store.PublishOptions{Expect: expect}
	for key, raw := range input {
		switch key {
		case "_version":
		case "_bypass_reason":
			// A full-access role's reason for publishing a version that is
			// not approved, in a collection with a workflow (ADR 0031).
			reason, isText := raw.(string)
			if !isText {
				errs.Add(key, "The _bypass_reason field must be text: why this is published without approval.")
				continue
			}
			opts.Bypass = reason
		case "version":
			// An earlier version to publish instead of the working copy.
			n, isNumber := raw.(float64)
			if !isNumber || n < 1 || n != float64(int64(n)) {
				errs.Add("version", "The version field must be the number of a version of this record.")
				continue
			}
			opts.Version = int64(n)
		default:
			errs.Add(key, "Publishing takes _version, version and _bypass_reason only.")
		}
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	record, err := h.Store.Publish(r, principal(r), r.PathValue("collection"), r.PathValue("id"), opts)
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record)
}

// runAction runs a record action as the token (ADR 0050): its body is
// {"input": {…}}, the action's form, or empty.
func (h Handlers) runAction(r *web.Request) *web.Response {
	if h.Actions == nil {
		return message(http.StatusNotFound, "Not found.")
	}
	input := map[string]any{}
	if r.ContentLength != 0 {
		in, ok := readBody(r)
		if !ok {
			return message(http.StatusBadRequest, "The request body must be a JSON object.")
		}
		for key, raw := range in {
			if key != "input" {
				var errs validation.Errors
				errs.Add(key, "Running an action takes input only.")
				return web.InvalidErrors(errs)
			}
			values, isObject := raw.(map[string]any)
			if raw != nil && !isObject {
				var errs validation.Errors
				errs.Add("input", "The input field must be an object: the values of the action's form.")
				return web.InvalidErrors(errs)
			}
			input = values
		}
	}
	res, err := h.Actions.Run(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("action"), input)
	if err != nil {
		return Fail(err)
	}
	out := map[string]any{"message": res.Message}
	if res.Record != nil {
		out["data"] = res.Record
	}
	return web.JSON(out)
}

func (h Handlers) unpublish(r *web.Request) *web.Response {
	record, err := h.Store.Unpublish(r, principal(r), r.PathValue("collection"), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return h.record(r, record)
}

func (h Handlers) schedule(r *web.Request) *web.Response {
	input, ok := readBody(r)
	if !ok {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	expect, errs := expectedVersion(input)
	in := store.ScheduleInput{Expect: expect}
	for key, target := range map[string]**time.Time{"publish_at": &in.PublishAt, "unpublish_at": &in.UnpublishAt} {
		raw, present := input[key]
		if !present || raw == nil {
			continue
		}
		text, _ := raw.(string)
		t, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			errs.Add(key, "The time must be a date and time with a UTC offset, such as 2026-12-24T08:00:00Z.")
			continue
		}
		*target = &t
	}
	for key := range input {
		if key != "publish_at" && key != "unpublish_at" && key != "_version" {
			errs.Add(key, "A schedule takes publish_at, unpublish_at and _version only.")
		}
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	schedules, err := h.Store.SetSchedule(r, principal(r), r.PathValue("collection"), r.PathValue("id"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": schedules})
}

func (h Handlers) unschedule(r *web.Request) *web.Response {
	action := store.ScheduleAction(r.URL.Query().Get("action"))
	if err := h.Store.CancelSchedule(r, principal(r), r.PathValue("collection"), r.PathValue("id"), action); err != nil {
		return Fail(err)
	}
	return web.NoContent()
}

func (h Handlers) listMedia(r *web.Request) *web.Response {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	deep, _ := strconv.ParseBool(q.Get("deep"))
	read, fail := mediaRead(r)
	if fail != nil {
		return fail
	}
	page, err := h.Store.ListMedia(r, principal(r), store.MediaQuery{
		Search: q.Get("search"), Type: q.Get("type"), Folder: q.Get("folder"), Deep: deep,
		Limit: limit, Offset: offset, Locale: read.Locale, NoFallback: read.NoFallback,
	})
	if err != nil {
		return Fail(err)
	}
	return web.JSON(orderedPage(h.reg(), nil, page))
}

// UploadInput is the multipart form that adds a file to the media library.
type UploadInput struct {
	File    *web.Upload `json:"file"`
	Alt     *string     `json:"alt"`
	Caption *string     `json:"caption"`
	// Folder is the ID of the folder the file goes in; empty for the top
	// level (ADR 0044).
	Folder *string `json:"folder"`
}

// Input returns the item's details the form sets, as UploadMedia takes
// them.
func (u UploadInput) Input() map[string]any {
	input := map[string]any{}
	if u.Alt != nil {
		input["alt"] = *u.Alt
	}
	if u.Caption != nil {
		input["caption"] = *u.Caption
	}
	if u.Folder != nil && strings.TrimSpace(*u.Folder) != "" {
		input["folder"] = strings.TrimSpace(*u.Folder)
	}
	return input
}

// MediaFile turns an upload into the store's description of it. The type
// and extension come from the file's bytes.
func MediaFile(u *web.Upload) store.MediaFile {
	if u == nil {
		return store.MediaFile{}
	}
	return store.MediaFile{
		Name: u.Name, ContentType: u.ContentType(), Extension: u.Extension(), Size: u.Size,
		Open: func() (io.ReadSeekCloser, error) { return u.Open() },
	}
}

func (h Handlers) uploadMedia(r *web.Request) *web.Response {
	form, err := r.Bind[UploadInput]()
	if err != nil {
		return web.Fail(err)
	}
	read, fail := mediaRead(r)
	if fail != nil {
		return fail
	}
	input, fail := h.mediaInput(read.Locale, form.Input())
	if fail != nil {
		return fail
	}
	item, err := h.Store.UploadMedia(r, principal(r), MediaFile(form.File), input)
	if err != nil {
		return Fail(err)
	}
	if item, err = h.mediaIn(r, item, read); err != nil {
		return Fail(err)
	}
	return web.JSON(OrderedRecord(h.reg(), nil, item)).WithStatus(http.StatusCreated)
}

func (h Handlers) showMedia(r *web.Request) *web.Response {
	read, fail := mediaRead(r)
	if fail != nil {
		return fail
	}
	item, err := h.Store.GetMedia(r, principal(r), r.PathValue("id"), read)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(OrderedRecord(h.reg(), nil, item))
}

func (h Handlers) updateMedia(r *web.Request) *web.Response {
	body, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	read, fail := mediaRead(r)
	if fail != nil {
		return fail
	}
	input, fail := h.mediaInput(read.Locale, body)
	if fail != nil {
		return fail
	}
	item, err := h.Store.UpdateMedia(r, principal(r), r.PathValue("id"), input)
	if err != nil {
		return Fail(err)
	}
	if item, err = h.mediaIn(r, item, read); err != nil {
		return Fail(err)
	}
	return web.JSON(OrderedRecord(h.reg(), nil, item))
}

// mediaRead reads ?locale= and ?fallback= of a request to the media
// library, which give the alt text and caption in a locale as they give a
// record's localized fields (ADR 0055, section 6).
func mediaRead(r *web.Request) (store.ReadOptions, *web.Response) {
	q := r.URL.Query()
	fallback := true
	if q.Has("fallback") {
		var ok bool
		if fallback, ok = parseBool(q.Get("fallback")); !ok || q.Get("fallback") == "" {
			var errs validation.Errors
			errs.Add("fallback", "The fallback parameter must be true or false.")
			return store.ReadOptions{}, Fail(&store.InvalidError{Errors: errs})
		}
	}
	return store.ReadOptions{Locale: q.Get("locale"), NoFallback: !fallback}, nil
}

// mediaInput turns the alt text and caption of a write in a locale other
// than the default (?locale=de) into that locale's: "alt": "…" becomes
// "alt": {"de": "…"}. With ?locale=* they are objects keyed by locale
// already; without ?locale they are the default locale's.
func (h Handlers) mediaInput(locale string, input map[string]any) (map[string]any, *web.Response) {
	reg := h.reg()
	if locale == "" || locale == schema.AllLocales || len(reg.Locales()) == 0 || locale == reg.DefaultLocale() {
		return input, nil
	}
	if _, ok := reg.Locale(locale); !ok {
		var errs validation.Errors
		errs.Add("locale", fmt.Sprintf("There is no locale %q. Use one of: %s.", locale, strings.Join(reg.LocaleCodes(), ", ")))
		return nil, Fail(&store.InvalidError{Errors: errs})
	}
	for _, key := range []string{"alt", "caption"} {
		if v, ok := input[key]; ok {
			if _, isObject := v.(map[string]any); !isObject {
				input[key] = map[string]any{locale: v}
			}
		}
	}
	return input, nil
}

// mediaIn reads an item a write returned again in the request's locale,
// so a write in German answers with the German texts.
func (h Handlers) mediaIn(r *web.Request, item store.Record, read store.ReadOptions) (store.Record, error) {
	if read.Locale == "" || len(h.reg().Locales()) == 0 {
		return item, nil
	}
	id, _ := item["id"].(string)
	return h.Store.GetMedia(r, principal(r), id, read)
}

func (h Handlers) destroyMedia(r *web.Request) *web.Response {
	if err := h.Store.DeleteMedia(r, principal(r), r.PathValue("id")); err != nil {
		return Fail(err)
	}
	return web.NoContent()
}

func (h Handlers) listMediaFolders(r *web.Request) *web.Response {
	folders, err := h.Store.MediaFolders(r, principal(r))
	if err != nil {
		return Fail(err)
	}
	data := make([]json.Marshaler, len(folders))
	for i, f := range folders {
		data[i] = OrderedFolder(f)
	}
	return web.JSON(map[string]any{"data": data})
}

func (h Handlers) createMediaFolder(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	folder, err := h.Store.CreateMediaFolder(r, principal(r), input)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(OrderedFolder(folder)).WithStatus(http.StatusCreated)
}

func (h Handlers) updateMediaFolder(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	folder, err := h.Store.UpdateMediaFolder(r, principal(r), r.PathValue("id"), input)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(OrderedFolder(folder))
}

func (h Handlers) destroyMediaFolder(r *web.Request) *web.Response {
	move, _ := strconv.ParseBool(r.URL.Query().Get("move_contents"))
	if err := h.Store.DeleteMediaFolder(r, principal(r), r.PathValue("id"), move); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return message(http.StatusNotFound, "There is no folder with this ID.")
		}
		return Fail(err)
	}
	return web.NoContent()
}

// mediaVariant serves an image variant, making it on its first request. Its
// URL changes whenever its picture would, so it may be cached forever; a
// URL with an old token is redirected to the current one.
func (h Handlers) mediaVariant(r *web.Request) *web.Response {
	v, err := h.Store.MediaVariant(r, r.PathValue("id"), r.PathValue("preset"), r.PathValue("file"))
	switch {
	case errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrNoMedia) || (err == nil && v.Redirect == "" && h.MediaDisk == nil):
		return message(http.StatusNotFound, "There is no such image variant.")
	case err != nil:
		return Fail(err)
	case v.Redirect != "":
		return web.Redirect(v.Redirect)
	}
	res := web.DiskFile(h.MediaDisk, v.Path)
	res.Header.Set("Content-Type", v.ContentType)
	res.Header.Set("Cache-Control", "public, max-age=31536000, immutable")
	return res
}

func (h Handlers) mediaVersions(r *web.Request) *web.Response {
	versions, err := h.Store.MediaHistory(r, principal(r), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": orderedVersions(h.reg(), nil, versions)})
}

// Fail turns a store error into a JSON error response.
func Fail(err error) *web.Response {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
		blocked  *store.ReleaseBlockedError
	)
	switch {
	case errors.Is(err, store.ErrUnknownCollection):
		return message(http.StatusNotFound, "There is no collection with this name.")
	case errors.Is(err, store.ErrNotFound):
		return message(http.StatusNotFound, "There is no record with this ID.")
	case errors.Is(err, store.ErrNoMedia):
		return message(http.StatusNotFound, "The media library is not set up.")
	case errors.Is(err, store.ErrNoDrafts):
		return message(http.StatusNotFound, "This collection has no drafts: every save is published already.")
	case errors.Is(err, store.ErrNoWorkflow):
		return message(http.StatusNotFound, "This collection has no review workflow.")
	case errors.As(err, &blocked):
		return web.JSON(map[string]any{"message": blocked.Error(), "problems": blocked.Problems}).WithStatus(http.StatusConflict)
	case errors.As(err, &invalid):
		return web.InvalidErrors(invalid.Errors)
	case errors.As(err, &denied):
		return message(http.StatusForbidden, denied.Decision.Reason)
	case errors.As(err, &conflict):
		return message(http.StatusConflict, conflict.Message)
	}
	return web.Fail(err)
}

func message(status int, text string) *web.Response {
	return web.JSON(map[string]string{"message": text}).WithStatus(status)
}
