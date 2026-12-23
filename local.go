package pannier

import (
	"context"
	"errors"
	"fmt"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/preview"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The local API (ADR 0030) lets the application that installs Pannier read
// and write content in its own process, with no HTTP, for example to render
// its own pages with Laravel Go views:
//
//	articles, err := pannier.From(r).Site().Collection("articles").
//		Where("tags.name", pannier.Eq, "News").
//		Expand("author", "cover").
//		Sort("-_published_at").
//		Limit(10).
//		List(r)
//
// Every read or write names who is acting: Site, Public, Viewer, As or
// System. There is no default. Queries build the same options as the REST
// API and go through the same store code, so filters, limits, permissions
// and error messages are the API's (ADR 0023).

// From returns the Pannier that ctx's application installed. Any code with a
// request, or a job's, listener's or command's ctx, may call it. It panics
// when the application does not list Pannier in laravel.Options.Packages,
// because that is a mistake in the application's setup.
func From(ctx context.Context) *Pannier {
	return laravel.ServicesOf[*Pannier](ctx)
}

// Content is the content as one actor sees it: what it may read, and
// whether it may write. Make one with Pannier.Site, Public, Viewer, As or
// System. A Content holds no state of a request and may be kept and shared
// between goroutines.
type Content struct {
	g *Pannier
	p access.Principal
	// site marks the Site reader: reads as the system, published copies
	// only, and no writes.
	site bool
	// err is a failure to find the actor, returned by every call.
	err error
	// pv, when set, is the preview token the content reads with (ADR
	// 0032): drafts are the token's one record, with unsaved values.
	pv *preview.Claims
	// release, when set, is the release reads of published copies see laid
	// over them (ADR 0031): the site's draft view with ?release=.
	release string
}

// siteActor is the name the Site reader reads with.
const siteActor = "Site"

// Site returns the site's own reader, for the application's public pages.
// It reads anything published, whatever the role matrix says, so taking
// "read articles" away from the Public role in the admin changes the REST API
// but cannot take the application's pages down. It cannot read working
// copies (Draft is refused) and cannot write, so a template bug can neither
// change content nor show a draft. Private fields are included: the
// application's own code decides what a page shows.
//
// Reads are made as the system, with the actor name "Site".
func (g *Pannier) Site() *Content {
	return &Content{g: g, p: access.SystemPrincipal(siteActor), site: true}
}

// Public returns a reader that sees exactly what the REST API shows a
// visitor without a token: what the Public role allows, with private fields
// left out. It cannot read working copies or write.
func (g *Pannier) Public() *Content {
	return &Content{g: g, p: access.GuestPrincipal()}
}

// Viewer returns the content as the person making the request sees it: the
// user signed in to Pannier's admin, with their role, exactly as the API and
// the admin apply it, or a visitor without a token (as Public) when nobody
// is signed in. Reading working copies needs a role that may preview
// ("Read drafts"); writing needs a role that may write.
//
// Pass the request (*web.Request) as ctx. Viewer reads the admin's session
// itself, so a route needs no extra middleware. A ctx that is not a
// request, such as a job's, has no signed-in user unless one was attached
// with auth.WithUser.
func (g *Pannier) Viewer(ctx context.Context) *Content {
	p, err := viewer(ctx)
	return &Content{g: g, p: p, err: err}
}

// As returns the content as p sees it: p's role decides every read and
// write, as for a request with p's token. Use it in jobs and hooks that act
// for a known user.
func (g *Pannier) As(p access.Principal) *Content {
	return &Content{g: g, p: p}
}

// System returns the content as Pannier itself sees it: every read and
// write is allowed, working copies included, and the version history
// records each change as made by the system under name, such as "Nightly
// import". Use it in commands, jobs, seeders and hooks.
func (g *Pannier) System(name string) *Content {
	return &Content{g: g, p: access.SystemPrincipal(name)}
}

// Principal returns who the content is read and written as.
func (c *Content) Principal() access.Principal { return c.p }

// Collection returns a query on the named collection. A name that is not a
// collection is store.ErrUnknownCollection when the query runs.
func (c *Content) Collection(name string) *Query {
	return &Query{c: c, collection: name, opts: store.ListOptions{Release: c.release}}
}

// Single returns a query on a single collection, such as site settings,
// whose one record Get returns.
func (c *Content) Single(name string) *SingleQuery {
	return &SingleQuery{q: Query{c: c, collection: name, opts: store.ListOptions{Release: c.release}}}
}

// Upload adds a file to the media library, with values such as "alt" and
// "caption", as the API's upload does: the file's type is checked against
// the library's accepted types and size, and the upload is versioned. A
// text is the default locale's; with locales, an object keyed by locale
// ({"en": "…", "el": "…"}) gives several. Make f from a request's upload
// with UploadedFile.
func (c *Content) Upload(ctx context.Context, f store.MediaFile, values map[string]any) (store.Record, error) {
	if err := c.canWrite(); err != nil {
		return nil, err
	}
	return c.g.store.UploadMedia(c.origin(ctx), c.p, f, values)
}

// mediaTextsIn turns the alt text and caption in values into locale's,
// "alt": {"el": "…"}, for a write in a locale other than the default, as
// the media API does with ?locale=. An unknown locale is an InvalidError.
func (g *Pannier) mediaTextsIn(locale string, values map[string]any) error {
	reg := g.Registry()
	if locale == "" || len(reg.Locales()) == 0 || locale == reg.DefaultLocale() {
		return nil
	}
	if _, ok := reg.Locale(locale); !ok {
		var errs validation.Errors
		errs.Add("locale", fmt.Sprintf("There is no locale %q. Use one of: %s.", locale, strings.Join(reg.LocaleCodes(), ", ")))
		return &store.InvalidError{Errors: errs}
	}
	for _, key := range []string{"alt", "caption"} {
		if v, ok := values[key]; ok {
			if _, isObject := v.(map[string]any); !isObject {
				values[key] = map[string]any{locale: v}
			}
		}
	}
	return nil
}

// UploadedFile describes a file uploaded with a request, for Upload. Its
// type and extension come from the file's bytes, never from its name.
func UploadedFile(u *web.Upload) store.MediaFile { return api.MediaFile(u) }

// canRead returns an error unless the content may make a read of working
// copies when draft is true.
func (c *Content) canRead(draft bool) error {
	if c.err != nil {
		return c.err
	}
	if draft && c.site {
		return &store.DeniedError{Decision: access.Decision{
			Reason: "The site reader reads published content only. Read working copies with Viewer, As or System.",
		}}
	}
	return nil
}

// canWrite returns an error unless the content may write. The store
// decides the rest, with the actor's role.
func (c *Content) canWrite() error {
	if c.err != nil {
		return c.err
	}
	if c.site {
		return &store.DeniedError{Decision: access.Decision{
			Reason: "The site reader cannot write. Write with Viewer, As or System.",
		}}
	}
	return nil
}

// registry returns the collections.
func (c *Content) registry() *schema.Registry { return c.g.store.Registry() }

// origin marks the writes made with ctx as made through the local API
// (ADR 0031), with the request's address and user agent when ctx is a
// request. A ctx that carries an origin already keeps it, so a hook that
// writes during an admin or API request is recorded as that request. A
// queued job's or a workflow step's writes are recorded as the job's or
// the workflow's (ADR 0050, section 6), unless the job set an origin of
// its own; and they start changesets of their own, apart from the
// changeset of the request that dispatched the job on the sync connection.
func (c *Content) origin(ctx context.Context) context.Context {
	ctx = version.ForBackground(ctx)
	if o, ok := audit.BackgroundOrigin(ctx); ok {
		return audit.WithOrigin(ctx, o)
	}
	if _, ok := audit.OriginOf(ctx); ok {
		return ctx
	}
	if r, ok := ctx.(*web.Request); ok {
		return audit.WithOrigin(ctx, api.RequestOrigin(r, audit.Local, c.g.cfg.AuditIPs))
	}
	return audit.WithOrigin(ctx, audit.Origin{Via: audit.Local})
}

// viewer returns the principal of the user signed in to the admin in ctx,
// or the guest.
func viewer(ctx context.Context) (access.Principal, error) {
	u, err := viewerUser(ctx)
	if err != nil {
		return access.Principal{}, err
	}
	return principalOf(u)
}

// viewerUser returns the user signed in to the admin in ctx, or nil for a
// visitor. A session signed out everywhere is a visitor's, and so is a
// user whose role requires a second factor they have not set up.
func viewerUser(ctx context.Context) (*accounts.User, error) {
	if u, ok := guardedUser(ctx); ok {
		return u, nil
	}
	r, ok := ctx.(*web.Request)
	if !ok || !r.HasSession() {
		return nil, nil
	}
	// Run the admin's session middleware on the request to find its user,
	// with the same checks: the password fingerprint and the remember
	// cookie.
	var (
		user *accounts.User
		ran  bool
	)
	auth.Session[accounts.User]{}.Handle(r, func(r *web.Request) *web.Response {
		user, ran = accounts.Current(r), true
		// A session signed out everywhere is a visitor's, as on the admin
		// (ADR 0038); the admin's own middleware ends it there.
		if user != nil && user.Active() && !accounts.CheckSession(r.Session(), user) {
			user = nil
		}
		return web.NoContent()
	})
	if !ran {
		return nil, errViewer
	}
	// A role that requires a second factor (ADR 0038) gives its rights only
	// once one is set up: until then the person is a visitor here, as the
	// admin sends them to set one up.
	if user != nil {
		missing, err := accounts.MissingSecondFactor(r, *user)
		if err != nil {
			return nil, err
		}
		if missing {
			return nil, nil
		}
	}
	return user, nil
}

// errViewer reports that the signed-in user could not be loaded, as when
// the database is down.
var errViewer = errors.New("pannier: the signed-in user could not be loaded")

// guardedUser returns the Pannier user that ctx's authentication holds,
// when ctx has authentication for Pannier's users: on an admin route, or
// after auth.WithUser.
func guardedUser(ctx context.Context) (u *accounts.User, ok bool) {
	defer func() {
		if recover() != nil {
			u, ok = nil, false
		}
	}()
	return auth.User[accounts.User](ctx), true
}

// principalOf is u's principal, the guest's for nil, or a refusal that
// says u is deactivated (ADR 0038).
func principalOf(u *accounts.User) (access.Principal, error) {
	if u == nil {
		return access.GuestPrincipal(), nil
	}
	if !u.Active() {
		return access.Principal{}, accounts.DeactivatedError(*u)
	}
	return u.Principal(), nil
}

// The titles of copies (docs/duplicating.md), in each language.

// copyTitle returns the titles of copies a person whose admin language is
// tag makes, or, for "", the site's default admin language.
func (g *Pannier) copyTitle(tag string) func(locale, title string) string {
	if g.admin == nil || g.admin.Languages == nil {
		return store.CopyTitle
	}
	l := g.admin.Languages
	if tag == "" {
		tag = l.Default().Tag
	}
	return l.CopyTitle(tag)
}

// apiCopyTitle is copyTitle for an API request by the token of user: the
// language the user chose in the admin, else the request's
// Accept-Language, else the site's.
func (g *Pannier) apiCopyTitle(r *web.Request, user string) func(locale, title string) string {
	if g.admin == nil || g.admin.Languages == nil {
		return store.CopyTitle
	}
	choice := ""
	if user != "" {
		if u, err := accounts.FindUser(r, user); err == nil && u.Language != nil {
			choice = *u.Language
		}
	}
	return g.copyTitle(g.admin.Languages.Resolve(choice, "", r.Header.Get("Accept-Language")).Tag)
}
