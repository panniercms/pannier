package webhooksvc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// Webhooks declared in code (ADR 0045, phase 4), for sites that keep their
// configuration in code. Each one is a row of pannier_webhooks like any
// other, marked with the name it has in code (declared_key), so the
// outbox, the fan-out, signing, delivery, the log, Send test and Redeliver
// are the same code. What differs:
//
//   - The settings come from Config.Webhooks.Declared, and the secret, the
//     URL when it holds a token, and the custom headers' values from the
//     environment, never from code.
//   - Each process brings the rows in line with its configuration once per
//     database, before it first reads or delivers webhooks, and
//     pannier:migrate does it on every run: a declared webhook missing from
//     the database is added, one whose settings or secret changed is
//     updated, and one no longer declared is deleted with its log. Each
//     change is a version under @webhooks by the system principal "Code",
//     and a new secret is also the audit event webhook.secret_rotated.
//   - Nobody may edit, delete or rotate them, in the admin, the API, the
//     command or the local API. Pause and Resume stay: they are a state,
//     not a setting, and the failing and restore rules use them too.

// Declared is webhooks.Declared, a webhook kept in the application's
// code in Config.Webhooks.Declared, with the same fields: the root package
// converts one to the other.
type Declared struct {
	// Name identifies the webhook: renaming it in code makes a new webhook
	// and deletes the old one with its delivery log. It must be unique
	// among the declared webhooks.
	Name string
	// URL is where messages go. When the URL carries a token in its path
	// or query, leave it empty and name the environment variable that
	// holds it in URLEnv instead.
	URL    string
	URLEnv string
	// Events are names from Limits.Events and families from
	// Limits.Families, at least one.
	Events []string
	// Collections and Locales limit the webhook as in the admin; empty
	// means every collection its role may read, and every locale.
	Collections []string
	Locales     []string
	// ReadsAs is the role the webhook reads as; Public when empty.
	ReadsAs access.Role
	// IncludeRecord, IncludeDrafts and IncludeValues are the admin's
	// Include checkboxes.
	IncludeRecord bool
	IncludeDrafts bool
	IncludeValues bool
	// Concurrency is how many requests it may have in flight, 1 (the
	// default) to 8.
	Concurrency int
	// SecretEnv names the environment variable holding the signing secret,
	// "whsec_" and the base64 of 24 to 64 random bytes (pannier:webhooks
	// secret prints one). It is required. Changing the variable's value
	// rotates the secret: the old one keeps signing beside the new one for
	// 24 hours.
	SecretEnv string
	// HeaderEnv adds custom headers, by name, each with the environment
	// variable holding its value, such as {"Authorization":
	// "CDN_WEBHOOK_AUTH"}.
	HeaderEnv map[string]string
}

// declaredHook is a Declared with the environment read.
type declaredHook struct {
	key    string
	in     Input
	secret string
}

// codePrincipal is who the versions of declared webhooks name.
func codePrincipal() access.Principal { return access.SystemPrincipal("Code") }

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckDeclared checks what New can of the declared webhooks: names,
// events, collections and where each secret comes from. The environment
// and the roles are checked later.
func CheckDeclared(reg *schema.Registry, list []Declared, lim Limits) error {
	known := append(slices.Clone(lim.Events), lim.Families...)
	seen := map[string]bool{}
	for i, d := range list {
		name := strings.TrimSpace(d.Name)
		where := fmt.Sprintf("pannier: Webhooks.Declared[%d]", i)
		if name != "" {
			where = fmt.Sprintf("pannier: the webhook %q in Webhooks.Declared", name)
		}
		switch {
		case name == "":
			return fmt.Errorf("%s has no Name; give each declared webhook a name, which identifies it", where)
		case utf8.RuneCountInString(name) > maxWebhookName:
			return fmt.Errorf("%s has a Name longer than %d characters", where, maxWebhookName)
		case seen[name]:
			return fmt.Errorf("%s is declared twice; names identify declared webhooks", where)
		}
		seen[name] = true
		if (d.URL == "") == (d.URLEnv == "") {
			return fmt.Errorf("%s needs a URL or a URLEnv, not both", where)
		}
		if d.URLEnv != "" && !envName.MatchString(d.URLEnv) {
			return fmt.Errorf("%s has URLEnv %q, which is not an environment variable's name", where, d.URLEnv)
		}
		if !envName.MatchString(d.SecretEnv) {
			return fmt.Errorf("%s needs SecretEnv, the environment variable holding its secret (never the secret itself)", where)
		}
		if len(d.Events) == 0 {
			return fmt.Errorf("%s has no Events", where)
		}
		for _, e := range d.Events {
			if !slices.Contains(known, e) {
				return fmt.Errorf("%s has the event %q, which is not one of webhooks.Events or webhooks.Families", where, e)
			}
		}
		for _, c := range d.Collections {
			if reg.Collection(c) == nil {
				return fmt.Errorf("%s names the collection %q, which Collections does not have", where, c)
			}
		}
		if d.Concurrency < 0 || d.Concurrency > lim.MaxConcurrency {
			return fmt.Errorf("%s has Concurrency %d; it may be 1 to %d", where, d.Concurrency, lim.MaxConcurrency)
		}
		if len(d.HeaderEnv) > lim.MaxHeaders {
			return fmt.Errorf("%s has more than %d headers", where, lim.MaxHeaders)
		}
		for header, variable := range d.HeaderEnv {
			if !headerName.MatchString(header) || webhooks.IsReserved(header) {
				return fmt.Errorf("%s has the header %q, which is not a header it may set", where, header)
			}
			if !envName.MatchString(variable) {
				return fmt.Errorf("%s reads the header %q from %q, which is not an environment variable's name", where, header, variable)
			}
		}
	}
	return nil
}

// resolveDeclared reads the declared webhooks' secrets, URLs and headers
// from the environment. A variable that is not set, or a secret or URL
// that would not do, stops the application from starting: a declared
// webhook never goes out unsigned or to an address the site refuses.
func resolveDeclared(list []Declared, env *config.Env, allowPrivate bool) ([]declaredHook, error) {
	read := func(variable string) string {
		if env == nil {
			return ""
		}
		v, _ := env.Lookup(variable)
		return strings.TrimSpace(v)
	}
	out := make([]declaredHook, 0, len(list))
	for _, d := range list {
		name := strings.TrimSpace(d.Name)
		where := fmt.Sprintf("pannier: the webhook %q in Webhooks.Declared", name)
		secret := read(d.SecretEnv)
		if secret == "" {
			return nil, fmt.Errorf("%s reads its secret from %s, which is not set; set it to a secret such as `%s:webhooks secret` prints", where, d.SecretEnv, brand.Slug)
		}
		if receiver.CheckSecret(secret) != nil {
			return nil, fmt.Errorf("%s reads its secret from %s, which does not hold a whsec_ secret of 24 to 64 bytes", where, d.SecretEnv)
		}
		url := d.URL
		if d.URLEnv != "" {
			if url = read(d.URLEnv); url == "" {
				return nil, fmt.Errorf("%s reads its URL from %s, which is not set", where, d.URLEnv)
			}
		}
		if len(url) > maxWebhookURL {
			return nil, fmt.Errorf("%s has a URL longer than %d characters", where, maxWebhookURL)
		}
		if code := webhooks.CheckURL(url, allowPrivate); code != "" {
			return nil, fmt.Errorf("%s has a URL this site refuses (%s): %s", where, code, i18n.M("server.webhooks.url."+code).String())
		}
		headers := []Header{}
		for _, header := range slices.Sorted(maps.Keys(d.HeaderEnv)) {
			value := read(d.HeaderEnv[header])
			if value == "" {
				return nil, fmt.Errorf("%s reads the header %s from %s, which is not set", where, header, d.HeaderEnv[header])
			}
			headers = append(headers, Header{Name: header, Value: value})
		}
		readsAs := string(d.ReadsAs)
		if readsAs == "" {
			readsAs = string(access.Public)
		}
		out = append(out, declaredHook{key: name, secret: secret, in: Input{
			Name: name, URL: url, Events: d.Events, Collections: d.Collections, Locales: d.Locales, ReadsAs: readsAs,
			IncludeRecord: d.IncludeRecord, IncludeDrafts: d.IncludeDrafts, IncludeValues: d.IncludeValues,
			Concurrency: d.Concurrency, Headers: headers,
		}})
	}
	return out, nil
}

// couldMatch reports whether a webhook could receive an event of this
// type about subject: a declared one, whether or not its row exists yet,
// or an enabled one in the database. The outbox asks it, so an event made
// before this process brought the declared webhooks into the database
// still reaches them.
func (svc *Service) couldMatch(ctx context.Context, eventType, subject string) (bool, error) {
	if svc != nil {
		for _, d := range svc.declared {
			if webhooks.MatchesFilter(d.in.Events, d.in.Collections, eventType, subject) {
				return true, nil
			}
		}
	}
	return webhooks.CouldMatch(ctx, eventType, subject)
}

// errDeclared refuses to change a webhook declared in code.
func errDeclared() error {
	return store.NewConflictError(i18n.M("server.webhooks.declared"))
}

// databaseKey identifies the database in ctx, or nil.
func databaseKey(ctx context.Context) (key any) {
	defer func() {
		if recover() != nil {
			key = nil
		}
	}()
	return db.From(ctx)
}

// ensureDeclared brings the declared webhooks into the database once per
// process and database, before webhooks are first read or delivered. A
// problem is reported and not tried again until the next start or
// pannier:migrate; pannier:doctor names declared webhooks that are missing.
func (svc *Service) ensureDeclared(ctx context.Context) {
	if svc == nil || !webhooks.Ready(ctx) {
		return
	}
	key := databaseKey(ctx)
	if key == nil {
		return
	}
	if _, done := svc.synced.Load(key); done {
		return
	}
	svc.syncMu.Lock()
	defer svc.syncMu.Unlock()
	if _, done := svc.synced.Load(key); done {
		return
	}
	if _, err := svc.SyncDeclared(ctx); err != nil {
		laravel.Report(ctx, err)
	}
	svc.synced.Store(key, true)
}

// Sync says what SyncDeclaredWebhooks changed.
type Sync struct {
	Added, Updated, Rotated, Removed int
}

// SyncDeclared brings the webhooks declared in Config.Webhooks
// into the database: it adds the missing ones, updates those whose
// settings or secret changed, and deletes those no longer declared, each
// with a version. pannier:migrate runs it; each process also runs it once
// before it first reads or delivers webhooks. Webhooks made in the admin
// are left as they are.
func (svc *Service) SyncDeclared(ctx context.Context) (Sync, error) {
	var result Sync
	if svc == nil || !webhooks.Ready(ctx) {
		return result, nil
	}
	defer webhooks.Invalidate()
	list, err := webhooks.List(ctx)
	if err != nil {
		return result, err
	}
	saved := map[string]webhooks.Webhook{}
	for _, w := range list {
		if w.Declared {
			saved[w.Name] = w
		}
	}
	var problems []error
	for _, d := range svc.declared {
		w, ok := saved[d.key]
		delete(saved, d.key)
		if !ok {
			if err := svc.addDeclared(ctx, d); err != nil {
				// Another server starting at the same time may have added it.
				if again, ferr := webhooks.List(ctx); ferr == nil && slices.ContainsFunc(again, func(w webhooks.Webhook) bool { return w.Declared && w.Name == d.key }) {
					continue
				}
				problems = append(problems, fmt.Errorf("pannier: adding the webhook %q declared in Webhooks.Declared: %w", d.key, err))
				continue
			}
			result.Added++
			continue
		}
		updated, rotated, err := svc.updateDeclared(ctx, d, w.ID)
		if err != nil {
			problems = append(problems, fmt.Errorf("pannier: updating the webhook %q declared in Webhooks.Declared: %w", d.key, err))
			continue
		}
		if updated {
			result.Updated++
		}
		if rotated {
			result.Rotated++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(saved)) {
		if err := svc.removeDeclared(ctx, saved[name].ID); err != nil {
			problems = append(problems, fmt.Errorf("pannier: deleting the webhook %q no longer declared: %w", name, err))
			continue
		}
		result.Removed++
	}
	return result, errors.Join(problems...)
}

func (svc *Service) addDeclared(ctx context.Context, d declaredHook) error {
	p := codePrincipal()
	return db.Transaction(ctx, func(ctx context.Context) error {
		in, headers, err := svc.checkWebhook(ctx, p, d.in, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7()).String()
		w, err := webhooks.Insert(ctx, id, webhooks.Values{
			Name: in.Name, URL: in.URL, Events: in.Events, Collections: in.Collections, Locales: in.Locales,
			ReadsAs: in.ReadsAs, IncludeRecord: in.IncludeRecord, IncludeDrafts: in.IncludeDrafts, IncludeValues: in.IncludeValues,
			Concurrency: in.Concurrency, SiteURL: svc.appURL(), Headers: headers, DeclaredKey: d.key,
		}, d.secret, clock.Now(ctx))
		if err != nil {
			return err
		}
		snap := webhookSnapshot(w)
		_, err = version.Append(ctx, p, access.Webhooks, id, version.Created, slices.Sorted(maps.Keys(snap)), snap)
		return err
	})
}

// updateDeclared brings one declared webhook's row in line with the code
// and the environment, and reports whether its settings changed and
// whether its secret did.
func (svc *Service) updateDeclared(ctx context.Context, d declaredHook, id string) (updated, rotated bool, err error) {
	p := codePrincipal()
	err = db.Transaction(ctx, func(ctx context.Context) error {
		saved, err := webhooks.FindForUpdate(ctx, id)
		if err != nil {
			return err
		}
		in, headers, err := svc.checkWebhook(ctx, p, d.in, &saved)
		if err != nil {
			return err
		}
		at := clock.Now(ctx)
		next := saved
		next.Name, next.URL, next.MaskedURL = in.Name, in.URL, webhooks.MaskURL(in.URL)
		next.Events, next.Collections, next.Locales, next.ReadsAs = nonNilList(in.Events), nonNilList(in.Collections), nonNilList(in.Locales), in.ReadsAs
		next.IncludeRecord, next.IncludeDrafts, next.IncludeValues, next.Concurrency = in.IncludeRecord, in.IncludeDrafts, in.IncludeValues, in.Concurrency
		next.Headers = slices.Sorted(maps.Keys(headers))
		if next.Headers == nil {
			next.Headers = []string{}
		}
		changed := webhookChanges(webhookSnapshot(saved), webhookSnapshot(next))
		if next.URL != saved.URL && !slices.Contains(changed, "url") {
			changed = append(changed, "url")
		}
		if !slices.Contains(changed, "headers") && headersChanged(ctx, saved, headers) {
			changed = append(changed, "headers")
		}
		if len(changed) > 0 {
			sort.Strings(changed)
			if err := webhooks.Update(ctx, id, webhooks.Values{
				Name: in.Name, URL: in.URL, Events: in.Events, Collections: in.Collections, Locales: in.Locales,
				ReadsAs: in.ReadsAs, IncludeRecord: in.IncludeRecord, IncludeDrafts: in.IncludeDrafts, IncludeValues: in.IncludeValues,
				Concurrency: in.Concurrency, SiteURL: saved.SiteURL, Headers: headers,
			}, at); err != nil {
				return err
			}
			// As for a webhook edited in the admin: a body rendered for the
			// old receiver, or as the old role, is never sent.
			if in.URL != saved.URL || in.ReadsAs != saved.ReadsAs {
				if _, err := webhooks.DropUnsent(ctx, id, at); err != nil {
					return err
				}
			}
			after, err := webhooks.Find(ctx, id)
			if err != nil {
				return err
			}
			if _, err := version.Append(ctx, p, access.Webhooks, id, version.Updated, changed, webhookSnapshot(after)); err != nil {
				return err
			}
			updated = true
		}
		// A new value in the secret's variable rotates it, keeping the old
		// one signing for the usual overlap; one this server cannot read
		// is replaced at once.
		current, serr := saved.Secrets(ctx, at)
		if serr == nil && current[0] == d.secret {
			return nil
		}
		var until *time.Time
		overlap := time.Duration(0)
		if serr == nil {
			overlap = svc.DefaultRotationOverlap
			u := at.Add(overlap)
			until = &u
		}
		if err := webhooks.Rotate(ctx, saved, d.secret, until, at); err != nil {
			return err
		}
		after, err := webhooks.Find(ctx, id)
		if err != nil {
			return err
		}
		if _, err := version.Append(ctx, p, access.Webhooks, id, version.Updated, []string{"secret"}, webhookSnapshot(after)); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhookSecretRotated, Subject: access.Webhooks, SubjectID: id,
			Data: map[string]any{"name": saved.Name, "overlap_hours": int(overlap / time.Hour), "declared": true}}.Actor(p)); err != nil {
			return err
		}
		rotated = true
		return nil
	})
	return updated, rotated, err
}

// removeDeclared deletes a webhook no longer declared, with its log.
func (svc *Service) removeDeclared(ctx context.Context, id string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		saved, err := webhooks.FindForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if err := webhooks.Delete(ctx, id); err != nil {
			return err
		}
		_, err = version.Append(ctx, codePrincipal(), access.Webhooks, id, version.Deleted, nil, webhookSnapshot(saved))
		return err
	})
}

// missingDeclared names the declared webhooks that have no row: the sync
// failed, or has not run yet.
func (svc *Service) missingDeclared(ctx context.Context) ([]string, error) {
	if svc == nil || len(svc.declared) == 0 || !webhooks.Ready(ctx) {
		return nil, nil
	}
	list, err := webhooks.List(ctx)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, d := range svc.declared {
		if !slices.ContainsFunc(list, func(w webhooks.Webhook) bool { return w.Declared && w.Name == d.key }) {
			missing = append(missing, d.key)
		}
	}
	return missing, nil
}
