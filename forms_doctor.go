package pannier

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/config"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/doctor"
	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
)

// checkFormsDoctor is pannier:doctor's look at the forms (ADR 0034): the
// captcha provider, forms that email whoever sends them without a captcha,
// a form that keeps submissions until someone deletes them, and in
// production what
// public submissions depend on: a cache store every server shares for the
// rate limits, a queue with retries for the notifications, and a mailer
// that sends them rather than writing them, with their answers, to the log.
func (g *Pannier) checkFormsDoctor(e *doctor.Env) []doctor.Result {
	if !g.hasForms {
		return []doctor.Result{doctor.OK("forms", "none: forms.Collection() is not among the collections")}
	}
	var results []doctor.Result
	results = append(results, captchaDoctor(g))
	results = append(results, formsDiskDoctor(e.Config, g.formsCfg.Disk))
	production := e.Config.App.Env == config.Production
	if production {
		switch strings.ToLower(e.Config.Cache.Store) {
		case "memory", "discard", "":
			results = append(results, doctor.Warn("forms rate limits", "the cache store is "+doctor.NotSet(e.Config.Cache.Store)+", so the forms' rate limits are not shared between servers or kept across restarts",
				"set CACHE_STORE=database or redis"))
		default:
			results = append(results, doctor.OK("forms rate limits", "counted in the %s cache store", e.Config.Cache.Store))
		}
		if mailsettings.DeliveredOnSync(e.Ctx) {
			results = append(results, doctor.Warn("forms queue", "notifications of submissions are sent on the sync queue, so an email that fails is not tried again",
				"run a queue worker with QUEUE_CONNECTION=database or redis"))
		}
		if g.mail != nil && g.mail.Env != nil && g.mail.Env.Mailer == "log" {
			results = append(results, doctor.Warn("forms mail", "the mailer is log, so notifications of submissions go to the application log, answers and all",
				"set mail up in the admin's Mail tool"))
		}
		if from := e.Config.Mail.FromAddress; from == "" || from == "hello@example.com" {
			results = append(results, doctor.Warn("forms mail", "MAIL_FROM_ADDRESS is "+doctor.NotSet(from)+", so notifications come from an address the site does not own",
				"set MAIL_FROM_ADDRESS, or the sender in the Mail tool"))
		}
	}
	if e.Reach() != nil || !g.submissionsReady(e.Ctx) {
		return results
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	kept, err := g.formsWithoutRetention(ctx)
	switch {
	case err != nil:
		results = append(results, doctor.Warn("forms", "could not read the forms: "+err.Error(), "run pannier:migrate"))
	case len(kept) > 0:
		results = append(results, doctor.Warn("forms retention", "these forms keep submissions until someone deletes them: "+strings.Join(kept, ", "),
			"give them a retention in days, so strangers' personal data does not stay for ever"))
	default:
		results = append(results, doctor.OK("forms retention", "every form deletes its submissions on schedule"))
	}
	// A form that emails whoever sends it is a way to mail a stranger's
	// address; a captcha keeps bots from using it (ADR 0034, section 5).
	if taking, err := g.formsTakingFiles(ctx); err == nil && len(taking) > 0 {
		results = append(results, doctor.Warn("forms files", "these forms take files from visitors: "+strings.Join(taking, ", ")+"; Pannier does not scan them for malware",
			"scan them with a BeforeWrite hook on @submissions, such as ClamAV (see docs/forms.md), and open them only with up-to-date software"))
	}
	confirming, asking, err := g.formsSendingConfirmations(ctx)
	if err != nil {
		return results
	}
	results = append(results, confirmationsDoctor(g.captcha != nil, confirming, asking)...)
	return results
}

// formsDiskDoctor names the disk that keeps the files visitors send, and
// whether it is on this server or a bucket. Pannier cannot see a bucket's
// policy, so an S3 disk gets a warning.
func formsDiskDoctor(cfg *config.Config, name string) doctor.Result {
	switch d := cfg.Filesystems.Disks[name].(type) {
	case config.LocalDisk:
		return doctor.OK("forms disk", "files sent with forms are kept on the %q disk, in %s on this server, served by no public address", name, d.Root)
	case config.S3Disk:
		return doctor.Warn("forms disk", fmt.Sprintf("files sent with forms are kept on the %q disk, the S3 bucket %s; Pannier cannot see whether the bucket is private", name, d.Bucket),
			"make sure the bucket blocks public access")
	case config.CloudDisk:
		return doctor.OK("forms disk", "files sent with forms are kept on the %q disk, the private Laravel Cloud bucket %s", name, d.Bucket)
	case config.ReadThroughDisk:
		return doctor.OK("forms disk", "files sent with forms are kept on the %q disk, which reads through %s to %s", name, d.Primary, d.Fallback)
	}
	return doctor.Warn("forms disk", fmt.Sprintf("Forms.Disk names %q, which is not configured", name), "add the disk to config.Filesystems.Disks, or leave Forms.Disk empty for local")
}

// formsTakingFiles lists the published forms that have a file field, by
// slug, for pannier:doctor.
func (g *Pannier) formsTakingFiles(ctx context.Context) ([]string, error) {
	page, err := g.store.List(ctx, access.SystemPrincipal("Doctor"), internalforms.Name, store.ListOptions{Limit: 100})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range page.Items {
		for _, item := range internalforms.Items(r[internalforms.FieldFields]) {
			if internalforms.TypeOf(item) == internalforms.TypeFile {
				out = append(out, fmt.Sprint(r[internalforms.FieldSlug]))
				break
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// confirmationsDoctor judges the forms that email a confirmation
// (confirming) against those that ask for a captcha (asking), with or
// without a provider.
func confirmationsDoctor(provider bool, confirming, asking []string) []doctor.Result {
	var results []doctor.Result
	if !provider && len(asking) > 0 {
		results = append(results, doctor.Warn("forms captcha", "these forms ask for a captcha, but the site has no captcha provider, so they take submissions without one: "+strings.Join(asking, ", "),
			"set Forms.Captcha, such as forms.Turnstile{} with TURNSTILE_SITE_KEY and TURNSTILE_SECRET"))
	}
	var unguarded []string
	for _, slug := range confirming {
		if !provider || !slices.Contains(asking, slug) {
			unguarded = append(unguarded, slug)
		}
	}
	switch {
	case len(unguarded) > 0 && !provider:
		results = append(results, doctor.Warn("forms confirmations", "these forms email a confirmation to whoever sends them, without a captcha: "+strings.Join(unguarded, ", "),
			"set Forms.Captcha (forms.Turnstile{} with TURNSTILE_SITE_KEY and TURNSTILE_SECRET) and tick Captcha on these forms, or turn the confirmation off"))
	case len(unguarded) > 0:
		results = append(results, doctor.Warn("forms confirmations", "these forms email a confirmation to whoever sends them, without a captcha: "+strings.Join(unguarded, ", "),
			"tick Captcha on these forms, or turn the confirmation off"))
	case len(confirming) > 0:
		results = append(results, doctor.OK("forms confirmations", "every form that emails a confirmation asks for a captcha"))
	}
	return results
}

// captchaDoctor says which captcha provider forms use, or why they have
// none.
func captchaDoctor(g *Pannier) doctor.Result {
	st := g.captchaSetup
	switch {
	case g.formsCfg.Captcha == nil:
		return doctor.OK("forms captcha", "none: Forms.Captcha is not set, so no form asks for one")
	case st.missing && st.custom:
		return doctor.Warn("forms captcha", "Forms.Captcha ("+st.provider+") has no site key, so no form asks for a captcha", "give the provider its site key")
	case st.missing:
		return doctor.Warn("forms captcha", "Forms.Captcha is "+captchaName(st.provider)+", but its site key or secret is empty, so no form asks for a captcha",
			"set "+st.keyVar+" and "+st.secretVar+", or the keys in code")
	}
	msg := "forms may ask for " + captchaName(st.provider)
	if st.provider == "recaptcha" || st.provider == "recaptcha-v3" {
		msg += "; reCAPTCHA sends visitors' data to Google, so name it in the site's privacy notice"
	}
	return doctor.OK("forms captcha", "%s", msg)
}
