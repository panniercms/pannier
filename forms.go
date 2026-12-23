package pannier

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Forms and submissions (ADR 0034, phase 1). A form is a record of the
// collection forms.Collection returns, edited and published like any other
// content: a title, a handle, its questions as blocks, what follows a
// submit, and who is emailed. A submission is a row in Pannier's own
// tables, private by default, never versioned, deleted on a schedule, and
// every read of it is recorded in the audit log. See docs/forms.md.
// Package pannier/forms holds the public names (ADR 0054, step 6); this
// file and the other forms*.go files run them.

// isForms reports whether c is a collection forms.Collection returned.
func isForms(c *schema.Collection) bool { return internalforms.Provided(c) }

// formsWithDefaults fills in Config.Forms' defaults.
func formsWithDefaults(c forms.Config) forms.Config {
	c.RateLimits.PerAddressMinute = cmp.Or(c.RateLimits.PerAddressMinute, 5)
	c.RateLimits.PerAddressHour = cmp.Or(c.RateLimits.PerAddressHour, 30)
	c.RateLimits.PerFormHour = cmp.Or(c.RateLimits.PerFormHour, 300)
	c.RateLimits.AddressHour = cmp.Or(c.RateLimits.AddressHour, 60)
	c.RateLimits.ConfirmationsPerAddressHour = cmp.Or(c.RateLimits.ConfirmationsPerAddressHour, 3)
	c.RateLimits.ConfirmationsPerFormHour = cmp.Or(c.RateLimits.ConfirmationsPerFormHour, 100)
	c.MaxBody = cmp.Or(c.MaxBody, forms.DefaultMaxBody)
	c.IPs = cmp.Or(c.IPs, audit.IPTruncated)
	c.SpamRetention = cmp.Or(c.SpamRetention, store.DefaultSpamRetention)
	c.Path = "/" + strings.Trim(cmp.Or(c.Path, forms.DefaultPath), "/")
	c.Disk = cmp.Or(c.Disk, forms.DefaultDisk)
	c.MaxFileSize = cmp.Or(c.MaxFileSize, forms.DefaultMaxFileSize)
	c.MaxUpload = cmp.Or(c.MaxUpload, forms.DefaultMaxUpload)
	c.RateLimits.FileBytesPerFormDay = cmp.Or(c.RateLimits.FileBytesPerFormDay, forms.DefaultFileBytesPerFormDay)
	return c
}

// checkForms finds the forms collection among the collections.
func checkForms(collections []*schema.Collection, cfg forms.Config) (bool, error) {
	found := false
	for _, c := range collections {
		switch {
		case isForms(c) && c.Name != internalforms.Name:
			return false, fmt.Errorf("pannier: the forms collection must be called %q; endpoints and the admin name it", internalforms.Name)
		case isForms(c) && found:
			return false, errors.New("pannier: Collections lists forms.Collection() twice; a site has one set of forms")
		case isForms(c):
			found = true
		case c.Name == internalforms.Name:
			return false, fmt.Errorf("pannier: a collection cannot be called %q unless forms.Collection() made it", internalforms.Name)
		}
	}
	if r, ok := cfg.Captcha.(forms.ReCAPTCHA); ok && (r.MinScore < 0 || r.MinScore > 1) {
		return false, fmt.Errorf("pannier: Forms.Captcha's MinScore is %v; reCAPTCHA scores go from 0 to 1", r.MinScore)
	}
	if !cfg.IPs.Valid() {
		return false, fmt.Errorf("pannier: Forms.IPs is %q; use %q, %q or %q", cfg.IPs, audit.IPFull, audit.IPTruncated, audit.IPOff)
	}
	if cfg.MaxFileSize < 0 || cfg.MaxUpload < 0 {
		return false, errors.New("pannier: Forms.MaxFileSize and Forms.MaxUpload cannot be negative")
	}
	if maxFile, maxUpload := cmp.Or(cfg.MaxFileSize, forms.DefaultMaxFileSize), cmp.Or(cfg.MaxUpload, forms.DefaultMaxUpload); maxUpload < maxFile {
		return false, fmt.Errorf("pannier: Forms.MaxUpload (%d bytes) is less than Forms.MaxFileSize (%d bytes); a submission must be able to send the largest file", maxUpload, maxFile)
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
		store.WithHooks(internalforms.Name, store.Hooks{
			Name: "pannier: check forms", Ops: []version.Op{version.Created, version.Updated, version.Published},
			BeforeWrite: g.checkForm,
		}),
		store.WithHooks(internalforms.Name, store.Hooks{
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
	publish := e.Op == version.Published
	// A write of every locale at once, and a publish, hold each localized
	// field by locale: check the default's here, the others' below.
	one := g.inDefaultLocale(e.Collection, values)
	problems := internalforms.CheckForm(one, publish, g.formsCfg.MaxFileSize)
	if e.ID != "" {
		used, err := g.usedNames(ctx, e.ID)
		if err != nil {
			return err
		}
		problems = append(problems, internalforms.CheckNames(one, used)...)
	}
	if len(problems) == 0 && g.Registry().Collection(internalforms.Name).Field(internalforms.FieldFields).Localized {
		if m := g.checkLocales(ctx, e, values, publish); !m.IsZero() {
			problems.Add(internalforms.FieldFields, m)
		}
	}
	if len(problems) > 0 {
		return store.NewInvalidError(problems)
	}
	return nil
}

// inDefaultLocale returns values with the default locale's value of each
// localized field of c that holds one per locale, as a version's snapshot
// does. A field that holds a single value, one locale's, is kept.
func (g *Pannier) inDefaultLocale(c *schema.Collection, values map[string]any) map[string]any {
	reg := g.Registry()
	out := maps.Clone(values)
	for name, v := range values {
		if f := c.Field(name); f == nil || !f.Localized {
			continue
		}
		byLocale, ok := v.(map[string]any)
		if b, is := v.(store.ByLocale); is {
			byLocale, ok = b, true
		}
		// A rich text document is an object too, but not keyed by locales.
		if !ok || len(byLocale) == 0 || !slices.ContainsFunc(reg.LocaleCodes(), func(code string) bool { _, has := byLocale[code]; return has }) {
			continue
		}
		out[name] = byLocale[reg.DefaultLocale()]
	}
	return out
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
		if _, ok := e.Values[internalforms.FieldFields]; !ok {
			return i18n.Message{}
		}
		base, err := g.store.Get(ctx, access.SystemPrincipal("Forms"), internalforms.Name, e.ID,
			store.ReadOptions{Draft: true, Locale: def, Fields: []string{internalforms.FieldFields}})
		if err != nil {
			return i18n.Message{}
		}
		return internalforms.CheckLocale(internalforms.Items(base[internalforms.FieldFields]), internalforms.Items(values[internalforms.FieldFields]), label(def), label(e.Locale))
	}
	all, err := g.store.Get(ctx, access.SystemPrincipal("Forms"), internalforms.Name, e.ID,
		store.ReadOptions{Draft: true, Locale: schema.AllLocales, Fields: []string{internalforms.FieldFields}})
	if err != nil {
		return i18n.Message{}
	}
	byLocale, _ := all[internalforms.FieldFields].(store.ByLocale)
	base := internalforms.Items(byLocale[def])
	for _, l := range reg.Locales() {
		if l.Code == def || byLocale[l.Code] == nil {
			continue // Falls back to the default's list.
		}
		if m := internalforms.CheckLocale(base, internalforms.Items(byLocale[l.Code]), label(def), label(l.Code)); !m.IsZero() {
			return m
		}
	}
	return i18n.Message{}
}

// usedNames reads what the versions of a form that have submissions asked.
func (g *Pannier) usedNames(ctx context.Context, formID string) (internalforms.Used, error) {
	if !g.submissionsReady(ctx) {
		return internalforms.UsedBy(), nil
	}
	var rows []struct {
		V int64 `db:"form_version"`
	}
	if err := db.Table(store.SubmissionsTable).WhereEq("form_id", formID).Distinct().Select("form_version").
		OrderBy("form_version").GetInto(ctx, &rows); err != nil {
		return internalforms.Used{}, err
	}
	var lists [][]map[string]any
	for _, r := range rows {
		rec, err := g.store.GetVersion(ctx, access.SystemPrincipal("Forms"), internalforms.Name, formID, r.V,
			store.ReadOptions{Locale: g.Registry().DefaultLocale(), Fields: []string{internalforms.FieldFields}})
		if errors.Is(err, store.ErrNotFound) {
			continue
		} else if err != nil {
			return internalforms.Used{}, err
		}
		lists = append(lists, internalforms.Items(rec[internalforms.FieldFields]))
	}
	return internalforms.UsedBy(lists...), nil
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
		return internalforms.DefaultRetention
	}
	return internalforms.Parse(r).Retention
}

// formsSendingConfirmations lists the published forms that email a
// confirmation to whoever sends them, and those that ask for a captcha,
// by slug, for pannier:doctor.
func (g *Pannier) formsSendingConfirmations(ctx context.Context) (confirming, captcha []string, err error) {
	if !g.hasForms {
		return nil, nil, nil
	}
	page, err := g.store.List(ctx, access.SystemPrincipal("Doctor"), internalforms.Name, store.ListOptions{Limit: 100})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range page.Items {
		slug := fmt.Sprint(r[internalforms.FieldSlug])
		if b, _ := r[internalforms.FieldSendConfirmation].(bool); b {
			confirming = append(confirming, slug)
		}
		if b, _ := r[internalforms.FieldCaptcha].(bool); b {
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
	page, err := g.store.List(ctx, access.SystemPrincipal("Doctor"), internalforms.Name, store.ListOptions{Limit: 100})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range page.Items {
		if v, ok := r[internalforms.FieldRetentionDays]; ok && v == nil {
			out = append(out, fmt.Sprint(r[internalforms.FieldSlug]))
		}
	}
	slices.Sort(out)
	return out, nil
}
