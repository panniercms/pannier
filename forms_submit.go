package pannier

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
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
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/store"
)

// FormDefinition is a published form as a front end reads it from GET
// /api/v1/forms/{slug}/definition: everything needed to render it, and
// nothing private (ADR 0034, section 8).
type FormDefinition = forms.Definition

// Form is a published form, ready for the pannier::form view: its
// definition in one language, with what the site's own page needs to post
// it to Pannier's web route. Get one with Pannier.Forms().Get, or the form
// view function. The fields of Form and FormField are public API: an
// application that copies pannier::form reads them.
type Form struct {
	FormDefinition
	// Fields are the form's fields, ready for pannier::field.
	Fields []FormField
	// Action is where the form posts: Pannier's web route.
	Action string
	// Bag is the error bag of the form's errors and old input: the view
	// reads them with {{error .Name .Bag}}.
	Bag string
	// Anchor is the id of the form's element on the page; Pannier sends the
	// visitor back to it after a submit. Every other id of the form starts
	// with it.
	Anchor string
	// Instance counts the copies of this form on the page, from 1: the
	// form view function gives the second copy 2, and so on, so the same
	// form can appear twice on one page (in the page and in its footer).
	Instance int
	// Key names this copy of the form on the page: its slug, with "--2",
	// "--3" for later copies (a slug never holds "--"). Anchor and Bag are
	// "pannier-form-" and Key; the confirmation's flash holds Key.
	Key string
	// Idempotency is a random key per page view, so a double click sends
	// one submission.
	Idempotency string
	// Closed says the form takes no submissions now; the view shows its
	// closed message.
	Closed bool

	messages forms.Messages
	chain    []string
	script   string
}

// CaptchaID is the id of the form's captcha, which the list of errors
// links to.
func (f *Form) CaptchaID() string { return f.FieldID(captchaErrorKey) }

// CaptchaScript is the address of Pannier's captcha script, which draws a
// built-in provider's widget.
func (f *Form) CaptchaScript() string { return f.script }

// CaptchaInvisible says the captcha draws no box (reCAPTCHA v3): the view
// says the form checks when it is sent.
func (f *Form) CaptchaInvisible() bool {
	return f.Captcha != nil && f.Captcha.Provider == "recaptcha-v3"
}

// captchaErrorKey is the key of a failed captcha in a submit's errors.
const captchaErrorKey = "_captcha"

// Text returns a visitor message in the form's language, such as
// {{.Text "send"}} (see forms.DefaultMessages for the keys).
func (f *Form) Text(key string, params ...any) string {
	return f.messages.Text(f.chain, key, params...)
}

// Button is the submit button's label: the form's own, or "Send" in the
// visitor's language.
func (f *Form) Button() string { return cmp.Or(f.SubmitLabel, f.Text(forms.MsgSend)) }

// ProblemCount is the sentence above the list of errors, such as
// "2 answers need your attention:".
func (f *Form) ProblemCount(errs validation.Errors) string {
	return f.Text(forms.MsgProblemCount, "count", len(errs))
}

// FieldID returns the id of the input of the field name, for the links of
// the list of errors.
func (f *Form) FieldID(name string) string { return f.Anchor + "-" + name }

// FieldLabel returns the label of the field name, for the list of
// errors, or name itself.
func (f *Form) FieldLabel(name string) string {
	if name == captchaErrorKey {
		return f.Text(forms.MsgCaptchaLabel)
	}
	if q := f.Field(name); q != nil && q.Label != "" {
		return q.Label
	}
	return name
}

// FirstError returns the name of the first field with an error, which the
// view gives autofocus.
func (f *Form) FirstError(errs validation.Errors) string {
	if len(errs) == 0 {
		return ""
	}
	return errs[0].Field
}

// FormField is one field of a Form, ready for pannier::field.
type FormField struct {
	forms.Field
	// ID is the input's id; HelpID and ErrorID the ids of its help and
	// error text, which aria-describedby names.
	ID, HelpID, ErrorID string
	// Bag is the form's error bag.
	Bag string
	// First says this field has the form's first error: the view gives it
	// autofocus, so the visitor lands on it.
	form *Form
}

// Text returns a visitor message in the form's language.
func (f FormField) Text(key string, params ...any) string { return f.form.Text(key, params...) }

// InputType is the type attribute of a one-line input.
func (f FormField) InputType() string {
	switch f.Type {
	case forms.TypeEmail:
		return "email"
	case forms.TypeNumber:
		return "text"
	case forms.TypeDate:
		return "date"
	}
	return "text"
}

// InputMode is the inputmode attribute: numeric or decimal for numbers.
func (f FormField) InputMode() string {
	if f.Type != forms.TypeNumber {
		return ""
	}
	if f.Decimals > 0 {
		return "decimal"
	}
	return "numeric"
}

// AutoComplete is the autocomplete attribute: the field's own, "email"
// for an email field.
func (f FormField) AutoComplete() string {
	if f.Type == forms.TypeEmail && f.Autocomplete == "" {
		return "email"
	}
	return f.Autocomplete
}

// DateMin and DateMax are a date field's bounds, for the min and max
// attributes.
func (f FormField) DateMin() string {
	s, _ := f.Min.(string)
	return s
}

// DateMax: see DateMin.
func (f FormField) DateMax() string {
	s, _ := f.Max.(string)
	return s
}

// Limit is the sentence under a text input with a limit, such as "At most
// 200 characters.", or "".
func (f FormField) Limit() string {
	if f.MaxLength == 0 || f.Type != forms.TypeTextarea {
		return ""
	}
	return f.Text(forms.MsgCharactersLimit, "count", f.MaxLength)
}

// Describedby lists the ids aria-describedby names: the help, and the
// error when there is one.
func (f FormField) Describedby(hasError bool) string {
	var ids []string
	if f.Help != "" || f.Limit() != "" {
		ids = append(ids, f.HelpID)
	}
	if hasError {
		ids = append(ids, f.ErrorID)
	}
	return strings.Join(ids, " ")
}

// IsChoice, IsBox, IsLong, IsText and IsMessage pick the markup of a field.
func (f FormField) IsChoice() bool  { return f.Type == forms.TypeSelect }
func (f FormField) IsBox() bool     { return f.Type == forms.TypeCheckbox || f.Type == forms.TypeConsent }
func (f FormField) IsLong() bool    { return f.Type == forms.TypeTextarea }
func (f FormField) IsMessage() bool { return f.Type == forms.TypeMessage }
func (f FormField) IsText() bool    { return !f.IsChoice() && !f.IsBox() && !f.IsLong() && !f.IsMessage() }

// Shown is a choice's display: dropdown, radio or checkboxes.
func (f FormField) Shown() string { return f.Display }

// Checked reports whether a box starts ticked.
func (f FormField) Checked() bool { return f.Type == forms.TypeCheckbox && f.Default }

// OptionID is the id of a radio button or checkbox of the option at i.
func (f FormField) OptionID(i int) string { return fmt.Sprintf("%s-%d", f.ID, i) }

// TextHTML is a consent's or message's text as HTML.
func (f FormField) TextHTML() template.HTML {
	if f.Field.Text == nil {
		return ""
	}
	return f.Field.Text.HTML
}

// FormsService reads the site's forms (Pannier.Forms).
type FormsService struct{ g *Pannier }

// Forms returns the service that reads the site's published forms, for the
// application's own pages:
//
//	form, err := pannier.From(r).Forms().Get(r, "contact", "el")
func (g *Pannier) Forms() *FormsService { return &FormsService{g: g} }

// Definition reads the published form key (its ID or slug) in locale (""
// for the default), or store.ErrNotFound when it was never published.
func (s *FormsService) Definition(ctx context.Context, key, locale string) (*FormDefinition, error) {
	g := s.g
	if !g.hasForms {
		return nil, store.ErrNotFound
	}
	q := g.Site().Collection(forms.Name).Locale(locale)
	var rec store.Record
	var err error
	if _, perr := uuid.Parse(key); perr == nil && len(key) == 36 {
		rec, err = q.Get(ctx, key)
	} else {
		rec, err = q.Where(forms.FieldSlug, Eq, key).First(ctx)
	}
	if err != nil {
		return nil, err
	}
	d := forms.Parse(rec)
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
func (s *FormsService) Get(ctx context.Context, key string, locale ...string) (*Form, error) {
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
func (g *Pannier) viewForm(d *FormDefinition, instance int) *Form {
	key := formKey(d.Slug, instance)
	f := &Form{
		FormDefinition: *d,
		Action:         g.formsCfg.Path + "/" + url.PathEscape(d.Slug),
		Bag:            formBagPrefix + key,
		Anchor:         formBagPrefix + key,
		Instance:       instance,
		Key:            key,
		Idempotency:    randomKey(),
		Closed:         d.Status != forms.StatusOpen,
		messages:       g.formMessages(),
		chain:          g.Registry().Chain(d.Locale, true),
		script:         g.captchaScriptPath(),
	}
	for _, field := range d.Fields {
		id := f.Anchor + "-" + field.Name
		if field.Type == forms.TypeMessage {
			id = ""
		}
		f.Fields = append(f.Fields, FormField{Field: field, ID: id, HelpID: id + "-help", ErrorID: id + "-error", Bag: f.Bag, form: f})
	}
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
func (g *Pannier) formMessages() forms.Messages {
	return forms.DefaultMessages.With(g.formsCfg.Messages)
}

// formFunc is the form view function: {{with form .form "el"}}{{template
// "pannier::form" .}}{{end}} renders a page's form, by ID, slug or an
// expanded record, in a language. A form not published renders nothing.
// It counts the copies of each form in one render, so a form shown twice
// on a page gets its own ids, errors and confirmation in each place; the
// page renders its forms in the same order after a submit, so each copy
// finds its own errors again.
func (g *Pannier) formFunc(ctx context.Context) func(v any, locale ...string) (*Form, error) {
	copies := map[string]int{}
	return func(v any, locale ...string) (*Form, error) {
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
		d, err := g.Forms().Definition(ctx, key, firstOf(locale))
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
	form   *FormDefinition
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
	// Rate limits first, before any work on the answers. A token that may
	// create submissions (imports, tests) is not limited by them, and
	// passes no captcha.
	trusted := s.p.Kind != access.Guest && g.store.AllowSubmissions(r, s.p, access.Create, d.ID) == nil
	if !trusted {
		if err := g.limitSubmission(r, d.ID, r.IP()); err != nil {
			var tooMany *rate.TooManyAttemptsError
			if errors.As(err, &tooMany) {
				minutes := max(1, int(math.Ceil(tooMany.RetryAfter.Minutes())))
				return submitted{}, &tooManyError{wait: tooMany, message: messages.Text(chain, forms.MsgTooMany, "count", minutes)}
			}
			return submitted{}, err
		}
	}
	if origin := r.Header.Get("Origin"); len(cfg.Origins) > 0 && origin != "" && !s.web && !slices.Contains(cfg.Origins, strings.TrimRight(origin, "/")) {
		return submitted{}, &store.FormError{Status: http.StatusForbidden, Message: messages.Text(chain, forms.MsgOrigin)}
	}
	answers := map[string]any{}
	spam := ""
	page, key := "", r.Header.Get("Idempotency-Key")
	for k, v := range s.input {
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
				spam = "honeypot"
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
	check := forms.Check{Messages: messages, Chain: chain}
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
			errs.Add(captchaErrorKey, refusal)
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
	})
	if err != nil {
		return submitted{}, err
	}
	return submitted{form: d, result: res}, nil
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
func confirmation(d *FormDefinition) map[string]any {
	c := d.Confirmation
	out := map[string]any{"type": c.Type}
	if c.Type == forms.ConfirmRedirect {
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
		return web.Redirect(back).WithErrors(&web.InputError{Fields: fields, Bag: bag}).WithInput()
	}
	if c := out.form.Confirmation; c.Type == forms.ConfirmRedirect && c.URL != "" {
		return web.Redirect(c.URL)
	}
	// The confirmation has autofocus, which a fragment would turn off.
	if key != out.form.Slug {
		instance = postedKey(out.form.Slug, input)
	}
	return web.Redirect(back).With(formSentKey, instance)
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

func (f formsAPI) MaxBody() int64 { return f.g.formsCfg.MaxBody }

// FormID returns the ID of the form key (ID or slug), published or not, for
// the submissions API.
func (f formsAPI) FormID(ctx context.Context, key string) (string, error) {
	return f.g.formID(ctx, key)
}

// formID finds a form's ID by ID or slug, working copies included.
func (g *Pannier) formID(ctx context.Context, key string) (string, error) {
	q := g.System("Forms").Collection(forms.Name).Draft(true).Fields("id")
	var rec store.Record
	var err error
	if _, perr := uuid.Parse(key); perr == nil && len(key) == 36 {
		rec, err = q.Get(ctx, key)
	} else {
		rec, err = q.Where(forms.FieldSlug, Eq, key).First(ctx)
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
