package pannier

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/clock"
	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/store"
)

// FormsService reads the site's forms (Pannier.Forms).
type FormsService struct{ g *Pannier }

// Forms returns the service that reads the site's published forms, for the
// application's own pages:
//
//	form, err := pannier.From(r).Forms().Get(r, "contact", "el")
func (g *Pannier) Forms() *FormsService { return &FormsService{g: g} }

// Definition reads the published form key (its ID or slug) in locale (""
// for the default), or store.ErrNotFound when it was never published.
func (s *FormsService) Definition(ctx context.Context, key, locale string) (*forms.Definition, error) {
	g := s.g
	if !g.hasForms {
		return nil, store.ErrNotFound
	}
	q := g.Site().Collection(internalforms.Name).Locale(locale)
	var rec store.Record
	var err error
	if _, perr := uuid.Parse(key); perr == nil && len(key) == 36 {
		rec, err = q.Get(ctx, key)
	} else {
		rec, err = q.Where(internalforms.FieldSlug, Eq, key).First(ctx)
	}
	if err != nil {
		return nil, err
	}
	d := internalforms.Parse(rec)
	if d.Locale == "" {
		d.Locale = cmp.Or(locale, g.Registry().DefaultLocale())
	}
	d.Settle(clock.Now(ctx))
	g.settleCaptcha(&d)
	return &d, nil
}

// Get reads the published form key (its ID or slug) for the pannier::form
// view, in the first of locale or else the default locale. A form never
// published is store.ErrNotFound, which web.Fail answers with a 404.
func (s *FormsService) Get(ctx context.Context, key string, locale ...string) (*forms.Form, error) {
	d, err := s.Definition(ctx, key, firstOf(locale))
	if err != nil {
		return nil, err
	}
	return s.g.viewForm(d, 1), nil
}

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// viewForm makes a Form of a definition: the instance-th copy of it on
// the page, from 1. The first copy's ids are the form's slug alone, so a
// page with one copy reads as before copies were counted.
func (g *Pannier) viewForm(d *forms.Definition, instance int) *forms.Form {
	key := formKey(d.Slug, instance)
	action := g.formsCfg.Path + "/" + url.PathEscape(d.Slug)
	if d.Locale != "" && d.Locale != g.Registry().DefaultLocale() {
		// The language is in the address too, for the messages given
		// before the body (and its _locale) is read: the rate limit's and
		// the files' total.
		action += "?locale=" + url.QueryEscape(d.Locale)
	}
	f := &forms.Form{
		Definition:  *d,
		Action:      action,
		Bag:         formBagPrefix + key,
		Anchor:      formBagPrefix + key,
		Instance:    instance,
		Key:         key,
		Idempotency: randomKey(),
		Closed:      d.Status != internalforms.StatusOpen,
	}
	for _, field := range d.Fields {
		id := f.Anchor + "-" + field.Name
		if field.Type == internalforms.TypeMessage {
			id = ""
		}
		f.Fields = append(f.Fields, forms.Control{Field: field, ID: id, HelpID: id + "-help", ErrorID: id + "-error", Bag: f.Bag})
	}
	internalforms.Attach(f, internalforms.View{
		Messages: g.formMessages(),
		Chain:    g.Registry().Chain(d.Locale, true),
		Script:   g.captchaScriptPath(),

		FilesScript: g.filesScriptPath(),
		MaxFileSize: g.formsCfg.MaxFileSize,
		MaxUpload:   g.formsCfg.MaxUpload,
	})
	return f
}

// formBagPrefix starts a form's error bag and its ids on the page.
const formBagPrefix = "pannier-form-"

// formKey is the key of a form's instance-th copy on a page.
func formKey(slug string, instance int) string {
	if instance <= 1 {
		return slug
	}
	return slug + "--" + strconv.Itoa(instance)
}

// postedKey is the key of the copy of form slug that a web submit came
// from, read from its _form field, or slug when it names no copy of it.
func postedKey(slug string, input map[string]any) string {
	bag, _ := input["_form"].(string)
	rest, ok := strings.CutPrefix(bag, formBagPrefix+slug+"--")
	if !ok {
		return slug
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 2 || strconv.Itoa(n) != rest {
		return slug
	}
	return formKey(slug, n)
}

func randomKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// formMessages are the visitor messages with the application's.
func (g *Pannier) formMessages() internalforms.Messages {
	return internalforms.DefaultMessages.With(g.formsCfg.Messages)
}

// formFunc is the form view function: {{with form .form "el"}}{{template
// "pannier::form" .}}{{end}} renders a page's form, by ID, slug or an
// expanded record, in the language given, else in the view's language
// (LocaleOf). A form not published renders nothing.
// It counts the copies of each form in one render, so a form shown twice
// on a page gets its own ids, errors and confirmation in each place; the
// page renders its forms in the same order after a submit, so each copy
// finds its own errors again.
func (g *Pannier) formFunc(ctx context.Context) func(v any, locale ...string) (*forms.Form, error) {
	copies := map[string]int{}
	return func(v any, locale ...string) (*forms.Form, error) {
		key := ""
		switch t := v.(type) {
		case string:
			key = t
		case map[string]any:
			key, _ = t["id"].(string)
		}
		if key == "" {
			return nil, nil
		}
		d, err := g.Forms().Definition(ctx, key, g.localeOr(ctx, locale))
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		copies[d.ID]++
		return g.viewForm(d, copies[d.ID]), nil
	}
}

// --- Submitting --------------------------------------------------------------

// submission is a submit request, as the API and the web route read it.
type submission struct {
	key    string
	locale string
	input  map[string]any
	// web says the request came from the site's own page, through the web
	// route: errors go back to the page, a success redirects.
	web bool
	p   access.Principal
}

// submitted is the outcome of a submit.
type submitted struct {
	form   *forms.Definition
	result store.SubmitResult
}

// submit runs a submission through the write path of ADR 0034, section 4.
// Errors are a *store.FormError (422, 409), a *rate.TooManyAttemptsError
// made into a FormError (429), store.ErrNotFound (404) or a
// *store.DeniedError (403, the origin).
func (g *Pannier) submit(r *web.Request, s submission) (submitted, error) {
	cfg := g.formsCfg
	chain := g.Registry().Chain(cmp.Or(s.locale, g.Registry().DefaultLocale()), true)
	messages := g.formMessages()
	d, err := g.Forms().Definition(r, s.key, s.locale)
	if err != nil {
		return submitted{}, err
	}
	// Rate limits first, before any work on the answers: counted by the
	// route's middleware before the body was read (beforeSubmitBody), or
	// here when it did not run. A token that may create submissions
	// (imports, tests) is not limited by them, and passes no captcha.
	trusted := s.p.Kind != access.Guest && g.store.AllowSubmissions(r, s.p, access.Create, d.ID) == nil
	if m := memoOf(r.Context()); !trusted && (m == nil || !m.limited) {
		if err := g.countSubmission(r, d.ID, messages, chain); err != nil {
			return submitted{}, err
		}
	}
	if origin := r.Header.Get("Origin"); len(cfg.Origins) > 0 && origin != "" && !s.web && !slices.Contains(cfg.Origins, strings.TrimRight(origin, "/")) {
		return submitted{}, &store.FormError{Status: http.StatusForbidden, Message: messages.Text(chain, internalforms.MsgOrigin)}
	}
	answers := map[string]any{}
	spam := ""
	page, key := "", r.Header.Get("Idempotency-Key")
	input, files := uploadsOf(s.input)
	for k, v := range input {
		switch {
		case k == "_locale", k == "_token", k == "_form", k == "_method":
		case k == "_idempotency":
			if str, ok := v.(string); ok && key == "" {
				key = str
			}
		case k == "_page":
			page, _ = v.(string)
		case d.Honeypot != "" && k == d.Honeypot:
			// Laravel Go's middleware turns an empty string into nil, so an
			// empty honeypot from a browser arrives as nil.
			if str, ok := v.(string); v != nil && (!ok || strings.TrimSpace(str) != "") {
				spam = store.SpamHoneypot
			}
		case slices.Contains(captchaKeys, k), g.captcha != nil && k == g.captcha.Field():
			// The captcha's token, checked below, never an answer.
		default:
			answers[k] = v
		}
	}
	if page == "" {
		page = r.Header.Get("Referer")
	}
	check := internalforms.Check{Messages: messages, Chain: chain}
	// The captcha, for a form that asks for one and is open, before the
	// answers are validated (ADR 0034, section 4). A submission the
	// honeypot caught is spam already: the provider is not asked.
	if !trusted && spam == "" && d.Captcha != nil && d.Open(clock.Now(r)) {
		unavailable, refusal := g.checkCaptcha(r, d, s.input, r.IP(), func(key string) string { return messages.Text(chain, key) })
		if refusal != "" {
			// Nothing is stored. The answers' own errors come too, so the
			// visitor fixes everything at once.
			c := check
			c.Now = clock.Now(r)
			_, errs := d.Validate(answers, c)
			errs.Add(internalforms.CaptchaKey, refusal)
			return submitted{}, &store.FormError{Status: http.StatusUnprocessableEntity, Message: errs.Summary(messages, chain), Errors: errs}
		}
		spam = unavailable
	}
	res, err := g.store.Submit(r, s.p, store.SubmitInput{
		Form: d, Answers: answers, Locale: d.Locale,
		Page: cleanPage(page), IP: audit.MaskIP(r.IP(), cfg.IPs), UserAgent: r.UserAgent(),
		IdempotencyKey: key, Spam: spam,
		Check:   check,
		Confirm: g.allowConfirmation(d.ID),
		Written: g.queueSubmissionMail,
		// Files a key Pannier knows holds, such as the honeypot's, are no
		// answer and are dropped with the request.
		Files:           filesFor(files, d),
		FileLimits:      internalforms.FileLimits{MaxFileSize: cfg.MaxFileSize, MaxUpload: cfg.MaxUpload},
		FileBytesPerDay: max(cfg.RateLimits.FileBytesPerFormDay, 0),
	})
	if err != nil {
		return submitted{}, err
	}
	return submitted{form: d, result: res}, nil
}

// Submit stores a submission to the published form (its ID or slug), as a
// visitor's would be: checked against the form, kept for its retention, and
// its emails queued. It is for code that has the answers already, such as an
// import or a form of your own; the limits and the captcha, which guard the
// site's own form, do not apply. Answers the form refuses are a
// *store.FormError, a form never published is store.ErrNotFound.
//
//	sub, err := cms.System("Import").Submit(ctx, "contact", map[string]any{"name": "Ada"})
func (c *Content) Submit(ctx context.Context, form string, answers map[string]any) (store.Submission, error) {
	if err := c.canWrite(); err != nil {
		return store.Submission{}, err
	}
	d, err := c.g.Forms().Definition(ctx, form, "")
	if err != nil {
		return store.Submission{}, err
	}
	if err := c.g.store.AllowSubmissions(ctx, c.p, access.Create, d.ID); err != nil {
		return store.Submission{}, err
	}
	res, err := c.g.store.Submit(c.origin(ctx), c.p, store.SubmitInput{
		Form: d, Answers: answers, Locale: d.Locale,
		Check:   internalforms.Check{Messages: c.g.formMessages(), Chain: c.g.Registry().Chain(d.Locale, true)},
		Confirm: c.g.allowConfirmation(d.ID),
		Written: c.g.queueSubmissionMail,
	})
	return res.Submission, err
}

// filesFor keeps the files sent under a key that is not one Pannier
// knows (_token, the honeypot, the captcha's): the form's file fields, or
// keys the checks refuse.
func filesFor(files []internalforms.Upload, d *forms.Definition) []internalforms.Upload {
	out := files[:0:0]
	for _, f := range files {
		known := strings.HasPrefix(f.Field, "_") || (d.Honeypot != "" && f.Field == d.Honeypot)
		if !known || d.Field(f.Field) != nil {
			out = append(out, f)
		}
	}
	return out
}

// tooManyError is the 429 of the forms' rate limits, in the visitor's
// language.
type tooManyError struct {
	wait    *rate.TooManyAttemptsError
	message string
}

func (e *tooManyError) Error() string   { return e.message }
func (e *tooManyError) StatusCode() int { return http.StatusTooManyRequests }
func (e *tooManyError) Unwrap() error   { return e.wait }

// limitSubmission counts a submission against the forms' limits.
func (g *Pannier) limitSubmission(ctx context.Context, formID, ip string) error {
	l := g.formsCfg.RateLimits
	var limits []rate.Limit
	if l.PerAddressMinute > 0 {
		limits = append(limits, rate.PerMinute(l.PerAddressMinute))
	}
	if l.PerAddressHour > 0 {
		limits = append(limits, rate.PerHour(l.PerAddressHour))
	}
	if len(limits) > 0 {
		if _, err := rate.Attempt(ctx, "pannier-forms:"+formID+":"+ip, limits[0], limits[1:]...); err != nil {
			return err
		}
	}
	if l.PerFormHour > 0 {
		if _, err := rate.Attempt(ctx, "pannier-forms:"+formID, rate.PerHour(l.PerFormHour)); err != nil {
			return err
		}
	}
	if l.AddressHour > 0 {
		if _, err := rate.Attempt(ctx, "pannier-forms-ip:"+ip, rate.PerHour(l.AddressHour)); err != nil {
			return err
		}
	}
	return nil
}

// cleanPage keeps a page's address without its query string and fragment,
// which often hold tracking IDs or an email address.
func cleanPage(page string) string {
	u, err := url.Parse(strings.TrimSpace(page))
	if err != nil || page == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "") {
		return ""
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}

// confirmation is what a 201 tells the visitor next.
func confirmation(d *forms.Definition) map[string]any {
	c := d.Confirmation
	out := map[string]any{"type": c.Type}
	if c.Type == internalforms.ConfirmRedirect {
		out["url"] = c.URL
		return out
	}
	if c.Message != nil {
		out["message"], out["html"] = c.Message.Doc, c.Message.HTML
	}
	return out
}

// submitAPI answers POST /api/v1/forms/{form}/submissions.
func (g *Pannier) submitAPI(r *web.Request, p access.Principal, key string) *web.Response {
	input, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}
	out, err := g.submit(r, submission{key: key, locale: r.URL.Query().Get("locale"), input: input, p: p})
	if err != nil {
		return formFail(err)
	}
	sub := out.result.Submission
	body := map[string]any{
		"id": sub.ID, "_form": sub.FormID, "_form_version": sub.FormVersion, "_created_at": sub.CreatedAt,
		"confirmation": confirmation(out.form),
	}
	return web.JSON(body).WithStatus(http.StatusCreated)
}

// formFail answers a submit's error as JSON.
func formFail(err error) *web.Response {
	var fe *store.FormError
	if errors.As(err, &fe) {
		body := map[string]any{"message": fe.Message}
		if len(fe.Errors) > 0 {
			body["errors"] = fe.Errors.Map()
		}
		return web.JSON(body).WithStatus(fe.Status)
	}
	var tm *tooManyError
	if errors.As(err, &tm) {
		res := web.JSON(map[string]any{"message": tm.message}).WithStatus(http.StatusTooManyRequests)
		res.Header.Set("Retry-After", fmt.Sprint(max(1, int(math.Ceil(tm.wait.RetryAfter.Seconds())))))
		return res
	}
	return web.Fail(err)
}

// submitWeb answers POST {Forms.Path}/{slug}, the site's own pages' route,
// in the web group, so Laravel Go's CSRF check runs first. Errors go back
// to the page with the old input; a success redirects to the confirmation
// page, or back to the page, where the view shows the message.
func (g *Pannier) submitWeb(r *web.Request) *web.Response {
	key := r.PathValue("form")
	input, err := r.Bind[map[string]any]()
	if err != nil {
		return web.Fail(err)
	}
	locale, _ := input["_locale"].(string)
	if locale != "" && !slices.Contains(g.Registry().LocaleCodes(), locale) {
		locale = ""
	}
	back := backTo(r)
	out, err := g.submit(r, submission{key: key, locale: locale, input: input, web: true, p: access.GuestPrincipal()})
	// The copy of the form on the page the visitor sent: its errors and
	// confirmation go to it, not to another copy of the same form.
	instance := postedKey(key, input)
	bag := formBagPrefix + instance
	if err != nil {
		var fe *store.FormError
		var tm *tooManyError
		var fields validation.Errors
		switch {
		case errors.As(err, &fe) && len(fe.Errors) > 0:
			for _, p := range fe.Errors {
				fields = append(fields, validation.FieldError{Field: p.Field, Messages: p.Messages})
			}
		case errors.As(err, &fe):
			fields = validation.Errors{{Field: "_form", Messages: []string{fe.Message}}}
		case errors.As(err, &tm):
			fields = validation.Errors{{Field: "_form", Messages: []string{tm.message}}}
		default:
			return web.Fail(err)
		}
		// No fragment: a browser skips autofocus when the address names
		// an element, and the first field with an error has it.
		res := web.Redirect(back).WithErrors(&web.InputError{Fields: fields, Bag: bag}).WithInput()
		if chosen := chosenFiles(bag, input); chosen != "" {
			// The old input cannot hold files: the form asks for them again.
			res = res.With(formFilesKey, chosen)
		}
		return res
	}
	if c := out.form.Confirmation; c.Type == internalforms.ConfirmRedirect && c.URL != "" {
		return web.Redirect(c.URL)
	}
	// The confirmation has autofocus, which a fragment would turn off.
	if key != out.form.Slug {
		instance = postedKey(out.form.Slug, input)
	}
	return web.Redirect(back).With(formSentKey, instance)
}

// formFilesKey is the session's flash of the file inputs that held files
// in a submit that came back with errors: their ids, separated by spaces,
// which pannier::form reads with Control.ChosenBefore.
const formFilesKey = "pannier_form_files"

// chosenFiles is the flash of formFilesKey for a submit of the copy of a
// form whose error bag is bag: the ids of the inputs that sent files.
func chosenFiles(bag string, input map[string]any) string {
	_, files := uploadsOf(input)
	var ids []string
	for _, f := range files {
		if id := bag + "-" + f.Field; !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, " ")
}

// formSentKey is the session's flash of a form just sent, by its Key (its
// slug, or its slug and copy, such as "newsletter--2"), which pannier::form
// reads to show the confirmation in place of that copy of the form.
const formSentKey = "pannier_form_sent"

// backTo is the page the form was on: the Referer on this site, or the
// site's home.
func backTo(r *web.Request) string {
	ref, err := url.Parse(r.Header.Get("Referer"))
	if err != nil || ref.Host != "" && ref.Host != r.Host {
		return "/"
	}
	ref.Fragment = ""
	if ref.Path == "" {
		return "/"
	}
	return ref.RequestURI()
}

// definitionAPI answers GET /api/v1/forms/{form}/definition.
func (g *Pannier) definitionAPI(r *web.Request, key string) *web.Response {
	d, err := g.Forms().Definition(r, key, r.URL.Query().Get("locale"))
	if err != nil {
		return web.Fail(err)
	}
	out := *d
	q := url.Values{}
	if loc := r.URL.Query().Get("locale"); loc != "" {
		q.Set("locale", loc)
	}
	out.SubmitURL = strings.TrimRight(r.Root(), "/") + "/api/v1/forms/" + url.PathEscape(d.ID) + "/submissions"
	if len(q) > 0 {
		out.SubmitURL += "?" + q.Encode()
	}
	etag := fmt.Sprintf(`"%s-%d-%s-%s"`, d.ID, d.Version, d.Locale, d.Status)
	if d.Captcha != nil {
		// A new provider or key in a deploy changes the answer too.
		etag = fmt.Sprintf(`"%s-%d-%s-%s-%s-%s"`, d.ID, d.Version, d.Locale, d.Status, d.Captcha.Provider, d.Captcha.SiteKey)
	}
	if r.Header.Get("If-None-Match") == etag {
		res := web.NoContent().WithStatus(http.StatusNotModified)
		res.Header.Set("ETag", etag)
		return res
	}
	res := web.JSON(out)
	res.Header.Set("ETag", etag)
	res.Header.Set("Cache-Control", "public, max-age=60")
	return res
}

// formsAPI is the API's view of the forms (api.Forms).
type formsAPI struct{ g *Pannier }

func (f formsAPI) Definition(r *web.Request, key string) *web.Response {
	return f.g.definitionAPI(r, key)
}

func (f formsAPI) Submit(r *web.Request, p access.Principal, key string) *web.Response {
	return f.g.submitAPI(r, p, key)
}

func (f formsAPI) Limits() web.Limits { return f.g.submitRouteLimits() }

func (f formsAPI) BeforeBody(r *web.Request, p access.Principal) *web.Response {
	return f.g.beforeSubmitBody(r, p, false)
}

func (f formsAPI) DownloadFile(r *web.Request, p access.Principal, submissionID, fileID string) (*web.Response, error) {
	return f.g.downloadSubmissionFile(r, p, submissionID, fileID)
}

// FormID returns the ID of the form key (ID or slug), published or not, for
// the submissions API.
func (f formsAPI) FormID(ctx context.Context, key string) (string, error) {
	return f.g.formID(ctx, key)
}

// formID finds a form's ID by ID or slug, working copies included.
func (g *Pannier) formID(ctx context.Context, key string) (string, error) {
	q := g.System("Forms").Collection(internalforms.Name).Draft(true).Fields("id")
	var rec store.Record
	var err error
	if _, perr := uuid.Parse(key); perr == nil && len(key) == 36 {
		rec, err = q.Get(ctx, key)
	} else {
		rec, err = q.Where(internalforms.FieldSlug, Eq, key).First(ctx)
	}
	if err != nil {
		return "", err
	}
	id, _ := rec["id"].(string)
	return id, nil
}

var _ api.Forms = formsAPI{}

// apiForms is the API's forms, or nil without them.
func (g *Pannier) apiForms() api.Forms {
	if !g.hasForms {
		return nil
	}
	return formsAPI{g}
}
