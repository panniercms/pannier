package pannier

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// Forms and submissions (ADR 0034, phase 1). A form is a record of the
// collection Forms returns, edited and published like any other content: a
// title, a handle, its questions as blocks, what follows a submit, and who
// is emailed. A submission is a row in Pannier's own tables, private by
// default, never versioned, deleted on a schedule, and every read of it is
// recorded in the audit log. See docs/forms.md.

// FormsCollection is the name of the collection Forms returns. It is
// fixed: endpoints, hooks and the admin name it.
const FormsCollection = forms.Name

// FormsOption changes the collection Forms returns.
type FormsOption struct{ localized bool }

// LocalizedForms gives each language its own title, button, messages and
// list of fields (ADR 0034, section 9). The list of fields is localized as
// a whole; publishing checks that every language has the same fields,
// names and rules, so a submission reads the same in any language.
var LocalizedForms = FormsOption{localized: true}

// Forms returns the forms collection: add it to Config.Collections to let
// editors build forms that visitors fill in.
//
//	Collections: []*schema.Collection{Articles, Pages, pannier.Forms()},
//
// A page shows a form with a relation or a block that holds one, and a
// template renders it with {{template "pannier::form" (form .form)}}. Front
// ends elsewhere read GET /api/v1/forms/{slug}/definition and post to
// /api/v1/forms/{slug}/submissions.
func Forms(options ...FormsOption) *schema.Collection {
	localized := false
	for _, o := range options {
		localized = localized || o.localized
	}
	c := forms.Collection(localized)
	c.Icon = "clipboard-list"
	providedForms.Store(c, true)
	return c
}

// providedForms remembers the collections Forms returned.
var providedForms sync.Map

func isForms(c *schema.Collection) bool {
	if c == nil {
		return false
	}
	_, ok := providedForms.Load(c)
	return ok
}

// FormsConfig sets how forms take submissions (ADR 0034). Every field has a
// default; the zero value is ready for production.
type FormsConfig struct {
	// Origins, when set, refuses a submission from a browser whose Origin
	// header is not in the list, such as "https://www.example.com", so
	// another site cannot post your form. It stops browsers only: a script
	// can send any Origin.
	Origins []string
	// RateLimits change the limits on submissions. Zero fields keep the
	// defaults; a negative field turns that limit off.
	RateLimits FormRateLimits
	// MaxBody is the largest submission, in bytes. It defaults to 64 KiB.
	MaxBody int64
	// IPs is how much of a visitor's IP address a submission keeps:
	// audit.IPTruncated (the default: IPv4 to /24, IPv6 to /48),
	// audit.IPFull or audit.IPOff.
	IPs audit.IPMode
	// SpamRetention is how long a submission kept as spam stays, so a real
	// message caught by mistake can be found and released. It defaults to
	// 30 days.
	SpamRetention time.Duration
	// Messages add or override the messages visitors see, by locale code
	// and key (see forms.DefaultMessages).
	Messages forms.Messages
	// Path is where the site's own pages post forms, in the web group, as
	// Path/{slug}. It defaults to /forms.
	Path string
	// Captcha is the captcha provider forms may ask for (ADR 0034, phase
	// 3): Turnstile, HCaptcha, ReCAPTCHA or one of the application's own.
	// Nil, the default, has none: the admin hides a form's captcha box
	// and nothing talks to a third party. A built-in provider's empty
	// site key and secret are read from the environment, such as
	// TURNSTILE_SITE_KEY and TURNSTILE_SECRET; without them there is no
	// captcha, and pannier:doctor says so. See docs/forms.md.
	//
	//	Forms: pannier.FormsConfig{Captcha: pannier.Turnstile{}},
	Captcha Captcha
}

// FormRateLimits are the limits on submissions (ADR 0034, section 4).
type FormRateLimits struct {
	// PerAddressMinute and PerAddressHour limit one IP address's
	// submissions to one form: 5 a minute and 30 an hour by default.
	PerAddressMinute int
	PerAddressHour   int
	// PerFormHour limits one form's submissions from every address
	// together: 300 an hour by default.
	PerFormHour int
	// AddressHour limits one IP address's submissions to every form
	// together: 60 an hour by default.
	AddressHour int
	// ConfirmationsPerAddressHour limits the confirmations sent to one
	// address, from every form: 3 an hour by default.
	ConfirmationsPerAddressHour int
	// ConfirmationsPerFormHour limits the confirmations one form sends: 100
	// an hour by default. A confirmation over a limit is not sent; the
	// submission is kept and shows it as not sent.
	ConfirmationsPerFormHour int
}

// The defaults of FormsConfig.
const (
	DefaultFormMaxBody = 64 << 10
	DefaultFormsPath   = "/forms"
)

func (c FormsConfig) withDefaults() FormsConfig {
	c.RateLimits.PerAddressMinute = cmp.Or(c.RateLimits.PerAddressMinute, 5)
	c.RateLimits.PerAddressHour = cmp.Or(c.RateLimits.PerAddressHour, 30)
	c.RateLimits.PerFormHour = cmp.Or(c.RateLimits.PerFormHour, 300)
	c.RateLimits.AddressHour = cmp.Or(c.RateLimits.AddressHour, 60)
	c.RateLimits.ConfirmationsPerAddressHour = cmp.Or(c.RateLimits.ConfirmationsPerAddressHour, 3)
	c.RateLimits.ConfirmationsPerFormHour = cmp.Or(c.RateLimits.ConfirmationsPerFormHour, 100)
	c.MaxBody = cmp.Or(c.MaxBody, DefaultFormMaxBody)
	c.IPs = cmp.Or(c.IPs, audit.IPTruncated)
	c.SpamRetention = cmp.Or(c.SpamRetention, store.DefaultSpamRetention)
	c.Path = "/" + strings.Trim(cmp.Or(c.Path, DefaultFormsPath), "/")
	return c
}

// checkForms finds the forms collection among the collections.
func checkForms(collections []*schema.Collection, cfg FormsConfig) (bool, error) {
	found := false
	for _, c := range collections {
		switch {
		case isForms(c) && c.Name != forms.Name:
			return false, fmt.Errorf("pannier: the forms collection must be called %q; endpoints and the admin name it", forms.Name)
		case isForms(c) && found:
			return false, errors.New("pannier: Collections lists pannier.Forms() twice; a site has one set of forms")
		case isForms(c):
			found = true
		case c.Name == forms.Name:
			return false, fmt.Errorf("pannier: a collection cannot be called %q unless pannier.Forms() made it", forms.Name)
		}
	}
	if r, ok := cfg.Captcha.(ReCAPTCHA); ok && (r.MinScore < 0 || r.MinScore > 1) {
		return false, fmt.Errorf("pannier: Forms.Captcha's MinScore is %v; reCAPTCHA scores go from 0 to 1", r.MinScore)
	}
	if !cfg.IPs.Valid() {
		return false, fmt.Errorf("pannier: Forms.IPs is %q; use %q, %q or %q", cfg.IPs, audit.IPFull, audit.IPTruncated, audit.IPOff)
	}
	return found, nil
}

// formHooks are Pannier's own hooks on forms: the checks on a form (section
// 2), the structure of its languages (section 9), deleting a form that
// has submissions (section 1), and a new retention for its submissions
// (section 7).
func (g *Pannier) formHooks() []store.Option {
	if !g.hasForms {
		return nil
	}
	return []store.Option{
		store.WithHooks(forms.Name, store.Hooks{
			Name: "pannier: check forms", Ops: []version.Op{version.Created, version.Updated, version.Published},
			BeforeWrite: g.checkForm,
		}),
		store.WithHooks(forms.Name, store.Hooks{
			Name: "pannier: forms with submissions", Ops: []version.Op{version.Deleted, version.Published},
			BeforeWrite:  g.beforeFormDelete,
			BeforeCommit: g.afterFormChange,
		}),
	}
}

// checkForm runs the checks on a form's values.
func (g *Pannier) checkForm(ctx context.Context, e *store.Event) error {
	if e.Values == nil {
		return nil
	}
	values := map[string]any{}
	for k, v := range e.Previous {
		values[k] = v
	}
	for k, v := range e.Values {
		values[k] = v
	}
	if e.Locale == schema.AllLocales {
		// A write of every locale at once: check the default's list here,
		// the others' on publish.
		if m, ok := values[forms.FieldFields].(map[string]any); ok {
			values[forms.FieldFields] = m[g.Registry().DefaultLocale()]
		}
	}
	publish := e.Op == version.Published
	problems := forms.CheckForm(values, publish)
	if e.ID != "" {
		used, err := g.usedNames(ctx, e.ID)
		if err != nil {
			return err
		}
		problems = append(problems, forms.CheckNames(values, used)...)
	}
	if len(problems) == 0 && g.Registry().Collection(forms.Name).Field(forms.FieldFields).Localized {
		if m := g.checkLocales(ctx, e, values, publish); !m.IsZero() {
			problems.Add(forms.FieldFields, m)
		}
	}
	if len(problems) > 0 {
		return store.NewInvalidError(problems)
	}
	return nil
}

// checkLocales compares a locale's list of fields with the default
// locale's: on a save in another locale, that locale's; on a publish,
// every locale that has its own list.
func (g *Pannier) checkLocales(ctx context.Context, e *store.Event, values map[string]any, publish bool) i18n.Message {
	reg := g.Registry()
	def := reg.DefaultLocale()
	label := func(code string) string {
		for _, l := range reg.Locales() {
			if l.Code == code {
				return cmp.Or(l.Label, code)
			}
		}
		return code
	}
	if !publish {
		if e.Locale == "" || e.Locale == def || e.Locale == schema.AllLocales || e.ID == "" {
			return i18n.Message{}
		}
		if _, ok := e.Values[forms.FieldFields]; !ok {
			return i18n.Message{}
		}
		base, err := g.store.Get(ctx, access.SystemPrincipal("Forms"), forms.Name, e.ID,
			store.ReadOptions{Draft: true, Locale: def, Fields: []string{forms.FieldFields}})
		if err != nil {
			return i18n.Message{}
		}
		return forms.CheckLocale(forms.Items(base[forms.FieldFields]), forms.Items(values[forms.FieldFields]), label(def), label(e.Locale))
	}
	all, err := g.store.Get(ctx, access.SystemPrincipal("Forms"), forms.Name, e.ID,
		store.ReadOptions{Draft: true, Locale: schema.AllLocales, Fields: []string{forms.FieldFields}})
	if err != nil {
		return i18n.Message{}
	}
	byLocale, _ := all[forms.FieldFields].(map[string]any)
	base := forms.Items(byLocale[def])
	for _, l := range reg.Locales() {
		if l.Code == def || byLocale[l.Code] == nil {
			continue // Falls back to the default's list.
		}
		if m := forms.CheckLocale(base, forms.Items(byLocale[l.Code]), label(def), label(l.Code)); !m.IsZero() {
			return m
		}
	}
	return i18n.Message{}
}

// usedNames reads what the versions of a form that have submissions asked.
func (g *Pannier) usedNames(ctx context.Context, formID string) (forms.Used, error) {
	if !g.submissionsReady(ctx) {
		return forms.UsedBy(), nil
	}
	var rows []struct {
		V int64 `db:"form_version"`
	}
	if err := db.Table(store.SubmissionsTable).WhereEq("form_id", formID).Distinct().Select("form_version").
		OrderBy("form_version").GetInto(ctx, &rows); err != nil {
		return forms.Used{}, err
	}
	var lists [][]map[string]any
	for _, r := range rows {
		rec, err := g.store.GetVersion(ctx, access.SystemPrincipal("Forms"), forms.Name, formID, r.V,
			store.ReadOptions{Locale: g.Registry().DefaultLocale(), Fields: []string{forms.FieldFields}})
		if errors.Is(err, store.ErrNotFound) {
			continue
		} else if err != nil {
			return forms.Used{}, err
		}
		lists = append(lists, forms.Items(rec[forms.FieldFields]))
	}
	return forms.UsedBy(lists...), nil
}

// submissionsReady reports whether the submissions table exists, as it
// does once pannier:migrate ran.
func (g *Pannier) submissionsReady(ctx context.Context) bool {
	return audit.Ready(ctx, store.SubmissionsTable)
}

// beforeFormDelete refuses to delete a form that has submissions, with
// their count, unless the deletion asks for them to go too and its author
// may delete them (ADR 0034, section 1).
func (g *Pannier) beforeFormDelete(ctx context.Context, e *store.Event) error {
	if e.Op != version.Deleted || !g.submissionsReady(ctx) {
		return nil
	}
	n, err := g.store.FormSubmissionCount(ctx, e.ID)
	if err != nil || n == 0 {
		return err
	}
	if !store.DeletesFormSubmissions(ctx) {
		return store.NewConflictError(i18n.M("server.forms.hasSubmissions", "count", n))
	}
	if err := g.store.AllowSubmissions(ctx, e.Principal, access.Delete, e.ID); err != nil {
		return &store.DeniedError{Decision: access.Deny(i18n.M("server.forms.deleteSubmissions"))}
	}
	return nil
}

// afterFormChange deletes a deleted form's submissions and takes its
// subject out of every role, and gives a published form's submissions its
// retention.
func (g *Pannier) afterFormChange(ctx context.Context, e store.Event) error {
	switch e.Op {
	case version.Deleted:
		if g.submissionsReady(ctx) {
			if _, err := g.store.DeleteFormSubmissions(ctx, e.Principal, e.ID, e.Previous); err != nil {
				return err
			}
		}
		return accounts.RemoveSubject(ctx, e.Principal, access.SubmissionsOf(e.ID))
	case version.Published:
		if !g.submissionsReady(ctx) {
			return nil
		}
		before, after := retention(e.Previous), retention(e.Record)
		if e.Previous == nil || before == after {
			return nil
		}
		return g.store.RetainSubmissions(ctx, e.ID, after)
	}
	return nil
}

// retention reads a form record's retention_days, as forms.Parse does.
func retention(r store.Record) int {
	if r == nil {
		return forms.DefaultRetention
	}
	return forms.Parse(r).Retention
}

// formsSendingConfirmations lists the published forms that email a
// confirmation to whoever sends them, and those that ask for a captcha,
// by slug, for pannier:doctor.
func (g *Pannier) formsSendingConfirmations(ctx context.Context) (confirming, captcha []string, err error) {
	if !g.hasForms {
		return nil, nil, nil
	}
	page, err := g.store.List(ctx, access.SystemPrincipal("Doctor"), forms.Name, store.ListOptions{Limit: 100})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range page.Items {
		slug := fmt.Sprint(r[forms.FieldSlug])
		if b, _ := r[forms.FieldSendConfirmation].(bool); b {
			confirming = append(confirming, slug)
		}
		if b, _ := r[forms.FieldCaptcha].(bool); b {
			captcha = append(captcha, slug)
		}
	}
	slices.Sort(confirming)
	slices.Sort(captcha)
	return confirming, captcha, nil
}

// formsChecks list the forms with something pannier:doctor should say:
// confirmation-free, keep until deleted (ADR 0034, section 7).
func (g *Pannier) formsWithoutRetention(ctx context.Context) ([]string, error) {
	if !g.hasForms {
		return nil, nil
	}
	page, err := g.store.List(ctx, access.SystemPrincipal("Doctor"), forms.Name, store.ListOptions{Limit: 100})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range page.Items {
		if v, ok := r[forms.FieldRetentionDays]; ok && v == nil {
			out = append(out, fmt.Sprint(r[forms.FieldSlug]))
		}
	}
	slices.Sort(out)
	return out, nil
}
