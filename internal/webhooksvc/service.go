package webhooksvc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// The webhooks' service (ADR 0045, section 7): what the admin's Webhooks
// tool, pannier:webhooks and the local API all call. Reading needs read on
// access.Webhooks, every change update; a change runs permission,
// validation, the write and a version under access.Webhooks in one
// transaction. A webhook's secret is shown once, when it is created or
// rotated; versions hold it as {"set": true}.

// Input is webhooks.Input: a webhook's settings, as the admin's
// form, the command and the local API send them.
type Input struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// Events are names from Limits.Events and families from
	// Limits.Families, at least one.
	Events []string `json:"events"`
	// Collections limit the webhook to these collections; empty means
	// every collection its role may read.
	Collections []string `json:"collections"`
	// Locales limit it to changes that touch these content locales; empty
	// means every locale.
	Locales []string `json:"locales"`
	// ReadsAs is the role the webhook reads as, "public" by default: it
	// receives only what that role may read through the API. A person may
	// choose only a role their own role covers.
	ReadsAs string `json:"reads_as"`
	// IncludeRecord adds the record, as the role reads it, to each
	// message.
	IncludeRecord bool `json:"include_record"`
	// IncludeDrafts sends the saves of working copies (record.created and
	// record.updated in a collection with drafts), when the role may
	// preview them.
	IncludeDrafts bool `json:"include_drafts"`
	// IncludeValues adds a visitor's answers to submission.created, when
	// the role may read the form's submissions and the URL is https://;
	// sensitive answers are never sent (ADR 0034, section 6).
	IncludeValues bool `json:"include_values"`
	// Concurrency is how many requests the webhook may have in flight, 1
	// (the default) to 8.
	Concurrency int `json:"concurrency"`
	// Headers are custom headers, such as Authorization, stored encrypted.
	// A header whose Value is empty keeps the value saved; a header left
	// out is removed. Nil keeps every header as it is.
	Headers []Header `json:"headers"`
}

// Header is a custom header.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Limits of a webhook beyond the public ones (Limits).
const (
	maxWebhookName = 80
	maxWebhookURL  = 2000
	maxHeaderValue = 2000
)

var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,64}$`)

func (svc *Service) allowWebhooks(ctx context.Context, p access.Principal, action access.Action) error {
	if svc == nil {
		return store.ErrNotFound
	}
	if d := svc.Store.Can(ctx, p, action, access.Webhooks); !d.Allowed {
		return &store.DeniedError{Decision: d}
	}
	return nil
}

// List returns every webhook, by name.
func (svc *Service) List(ctx context.Context, p access.Principal) ([]webhooks.Webhook, error) {
	if err := svc.allowWebhooks(ctx, p, access.Read); err != nil {
		return nil, err
	}
	if !webhooks.Ready(ctx) {
		return []webhooks.Webhook{}, nil
	}
	svc.ensureDeclared(ctx)
	list, err := webhooks.List(ctx)
	if err != nil {
		return nil, err
	}
	full := svc.mayChangeWebhooks(ctx, p)
	for i := range list {
		list[i] = shownTo(list[i], full)
	}
	return list, nil
}

// mayChangeWebhooks reports whether p may change webhooks, and so read
// their URLs whole.
func (svc *Service) mayChangeWebhooks(ctx context.Context, p access.Principal) bool {
	return svc.Store.Can(ctx, p, access.Update, access.Webhooks).Allowed
}

// shownTo returns w as a reader sees it: someone who may change webhooks
// reads the URL whole, to edit it; someone who may only read them sees it
// masked (ADR 0045, note of 2026-12-11), since a URL often carries a token
// in its path or query.
func shownTo(w webhooks.Webhook, full bool) webhooks.Webhook {
	if !full {
		w.URL = w.MaskedURL
	}
	return w
}

// Get returns one webhook.
func (svc *Service) Get(ctx context.Context, p access.Principal, id string) (webhooks.Webhook, error) {
	if err := svc.allowWebhooks(ctx, p, access.Read); err != nil {
		return webhooks.Webhook{}, err
	}
	svc.ensureDeclared(ctx)
	w, err := webhooks.Find(ctx, id)
	if errors.Is(err, webhooks.ErrNotFound) {
		return webhooks.Webhook{}, store.ErrNotFound
	}
	if err != nil {
		return webhooks.Webhook{}, err
	}
	return shownTo(w, svc.mayChangeWebhooks(ctx, p)), nil
}

// checkWebhook validates in and returns it cleaned, with the custom
// headers in the clear (nil to keep them), merged with saved's values.
func (svc *Service) checkWebhook(ctx context.Context, p access.Principal, in Input, saved *webhooks.Webhook) (Input, map[string]string, error) {
	var errs i18n.Problems
	in.Name = strings.TrimSpace(in.Name)
	in.URL = strings.TrimSpace(in.URL)
	switch {
	case in.Name == "":
		errs.Add("name", i18n.M("server.webhooks.nameRequired"))
	case utf8.RuneCountInString(in.Name) > maxWebhookName:
		errs.Add("name", i18n.M("server.webhooks.nameLong", "max", maxWebhookName))
	}
	switch {
	case in.URL == "":
		errs.Add("url", i18n.M("server.webhooks.urlRequired"))
	case len(in.URL) > maxWebhookURL:
		errs.Add("url", i18n.M("server.webhooks.urlLong", "max", maxWebhookURL))
	default:
		if code := webhooks.CheckURL(in.URL, svc.sender.AllowPrivate); code != "" {
			errs.Add("url", i18n.M("server.webhooks.url."+code))
		}
	}
	known := append(slices.Clone(svc.Events), svc.Families...)
	var events []string
	for _, e := range in.Events {
		e = strings.TrimSpace(e)
		if !slices.Contains(known, e) {
			errs.Add("events", i18n.M("server.webhooks.unknownEvent", "event", e))
			continue
		}
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	if len(in.Events) == 0 {
		errs.Add("events", i18n.M("server.webhooks.eventsRequired"))
	}
	in.Events = events
	var collections []string
	for _, c := range in.Collections {
		if svc.Store.Registry().Collection(c) == nil {
			errs.Add("collections", i18n.M("server.webhooks.unknownCollection", "collection", c))
			continue
		}
		if !slices.Contains(collections, c) {
			collections = append(collections, c)
		}
	}
	in.Collections = collections
	var codes []string
	for _, l := range svc.Store.Registry().Locales() {
		codes = append(codes, l.Code)
	}
	var locales []string
	for _, l := range in.Locales {
		if !slices.Contains(codes, l) {
			errs.Add("locales", i18n.M("server.webhooks.unknownLocale", "locale", l))
			continue
		}
		if !slices.Contains(locales, l) {
			locales = append(locales, l)
		}
	}
	in.Locales = locales
	in.ReadsAs = strings.TrimSpace(in.ReadsAs)
	if in.ReadsAs == "" {
		in.ReadsAs = string(access.Public)
	}
	if err := svc.checkReadsAs(ctx, p, in.ReadsAs, &errs); err != nil {
		return in, nil, err
	}
	if in.Concurrency == 0 {
		in.Concurrency = 1
	}
	if in.Concurrency < 1 || in.Concurrency > svc.MaxConcurrency {
		errs.Add("concurrency", i18n.M("server.webhooks.concurrency", "max", svc.MaxConcurrency))
	}
	headers, herr := svc.checkHeaders(ctx, in.Headers, saved, &errs)
	if herr != nil {
		return in, nil, herr
	}
	if len(errs) > 0 {
		return in, nil, store.NewInvalidError(errs)
	}
	return in, headers, nil
}

// checkReadsAs checks the role a webhook reads as: it exists, and the
// actor's role covers it (the rule people.go uses for people's roles).
func (svc *Service) checkReadsAs(ctx context.Context, p access.Principal, name string, errs *i18n.Problems) error {
	if access.Role(name) == access.Public {
		return nil
	}
	policy, err := accounts.LoadPolicy(ctx)
	if err != nil {
		return err
	}
	role, ok := policy.Role(access.Role(name))
	if !ok {
		errs.Add("reads_as", i18n.M("server.webhooks.unknownRole", "role", name))
		return nil
	}
	if p.Kind == access.System {
		return nil
	}
	mine, ok := policy.Role(p.Role)
	if !ok || !mine.Covers(role) {
		errs.Add("reads_as", i18n.M("server.webhooks.roleCeiling", "role", role.Label))
	}
	return nil
}

// roleCover answers whether p's role covers the role a message was
// rendered as: always for Public and for the system, otherwise by the rule
// checkReadsAs uses. A body rendered as a role p could not choose is never
// shown to p nor sent again by p (ADR 0045, note of 2026-12-10). It also
// returns the names of every role p covers, for a query.
func (svc *Service) roleCover(ctx context.Context, p access.Principal) (func(string) bool, []string, error) {
	if p.Kind == access.System {
		return func(string) bool { return true }, nil, nil
	}
	policy, err := accounts.LoadPolicy(ctx)
	if err != nil {
		return nil, nil, err
	}
	mine, mok := policy.Role(p.Role)
	covers := func(name string) bool {
		if name == "" || access.Role(name) == access.Public {
			return true
		}
		role, ok := policy.Role(access.Role(name))
		return ok && mok && mine.Covers(role)
	}
	names := []string{"", string(access.Public)}
	for _, r := range policy.Roles() {
		if covers(string(r.Name)) && !slices.Contains(names, string(r.Name)) {
			names = append(names, string(r.Name))
		}
	}
	return covers, names, nil
}

// withhold leaves out the body of m unless covers its role.
func withhold(m *webhooks.Message, covers func(string) bool) {
	if m.Body != nil && !covers(m.ReadsAs) {
		m.Body, m.Withheld = nil, true
	}
}

// checkHeaders returns the custom headers in the clear, the empty values
// filled from saved, or nil when in is nil (keep them).
func (svc *Service) checkHeaders(ctx context.Context, in []Header, saved *webhooks.Webhook, errs *i18n.Problems) (map[string]string, error) {
	if in == nil {
		return nil, nil
	}
	previous := map[string]string{}
	if saved != nil {
		var err error
		if previous, err = saved.HeaderValues(ctx); err != nil && len(saved.Headers) > 0 {
			previous = map[string]string{}
		}
	}
	out := map[string]string{}
	if len(in) > svc.MaxHeaders {
		errs.Add("headers", i18n.M("server.webhooks.tooManyHeaders", "max", svc.MaxHeaders))
	}
	for _, h := range in {
		name := strings.TrimSpace(h.Name)
		switch {
		case !headerName.MatchString(name):
			errs.Add("headers", i18n.M("server.webhooks.headerName", "name", name))
			continue
		case webhooks.IsReserved(name):
			errs.Add("headers", i18n.M("server.webhooks.headerReserved", "name", name))
			continue
		case strings.ContainsAny(h.Value, "\r\n\x00") || len(h.Value) > maxHeaderValue:
			errs.Add("headers", i18n.M("server.webhooks.headerValue", "name", name))
			continue
		}
		key := canonicalHeader(name)
		if _, dup := out[key]; dup {
			errs.Add("headers", i18n.M("server.webhooks.headerTwice", "name", name))
			continue
		}
		value := h.Value
		if value == "" {
			kept, ok := previous[key]
			if !ok {
				errs.Add("headers", i18n.M("server.webhooks.headerEmpty", "name", name))
				continue
			}
			value = kept
		}
		out[key] = value
	}
	return out, nil
}

func canonicalHeader(name string) string {
	parts := strings.Split(strings.ToLower(name), "-")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "-")
}

// webhookSnapshot is what a version of a webhook stores: its settings,
// the URL masked (its path and query may hold a token, and versions are
// not encrypted), the custom headers by name, the secret as {"set": true}.
func webhookSnapshot(w webhooks.Webhook) map[string]any {
	return map[string]any{
		"name": w.Name, "url": w.MaskedURL, "status": w.Status, "reason": w.Reason,
		"events": w.Events, "collections": w.Collections, "locales": w.Locales, "reads_as": w.ReadsAs,
		"include_record": w.IncludeRecord, "include_drafts": w.IncludeDrafts, "include_values": w.IncludeValues, "concurrency": w.Concurrency,
		"format": w.Format, "headers": w.Headers, "secret": map[string]any{"set": true}, "declared": w.Declared,
		"secret_set_at": w.SecretSetAt.Format(time.RFC3339Nano), "site_url": w.SiteURL,
	}
}

// webhookChanges names the fields whose values differ.
func webhookChanges(before, after map[string]any) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(after)) {
		if fmt.Sprint(before[k]) != fmt.Sprint(after[k]) {
			out = append(out, k)
		}
	}
	return out
}

// Create adds a webhook, enabled, and returns it with its secret,
// which is shown this once.
func (svc *Service) Create(ctx context.Context, p access.Principal, in Input) (webhooks.Webhook, string, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return webhooks.Webhook{}, "", err
	}
	if !webhooks.Ready(ctx) {
		return webhooks.Webhook{}, "", store.NewConflictError(i18n.M("server.webhooks.notMigrated"))
	}
	secret := receiver.NewSecret()
	w, err := db.TransactionValue(ctx, func(ctx context.Context) (webhooks.Webhook, error) {
		in, headers, err := svc.checkWebhook(ctx, p, in, nil)
		if err != nil {
			return webhooks.Webhook{}, err
		}
		id := uuid.Must(uuid.NewV7()).String()
		w, err := webhooks.Insert(ctx, id, webhooks.Values{
			Name: in.Name, URL: in.URL, Events: in.Events, Collections: in.Collections, Locales: in.Locales,
			ReadsAs: in.ReadsAs, IncludeRecord: in.IncludeRecord, IncludeDrafts: in.IncludeDrafts, IncludeValues: in.IncludeValues,
			Concurrency: in.Concurrency, SiteURL: svc.appURL(), Headers: headers,
		}, secret, clock.Now(ctx))
		if err != nil {
			return webhooks.Webhook{}, err
		}
		snap := webhookSnapshot(w)
		_, err = version.Append(ctx, p, access.Webhooks, id, version.Created, slices.Sorted(maps.Keys(snap)), snap)
		return w, err
	})
	webhooks.Invalidate()
	if err != nil {
		return webhooks.Webhook{}, "", err
	}
	return w, secret, nil
}

// Update changes a webhook's settings. Saving it remembers the
// site's current address.
func (svc *Service) Update(ctx context.Context, p access.Principal, id string, in Input) (webhooks.Webhook, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return webhooks.Webhook{}, err
	}
	w, err := db.TransactionValue(ctx, func(ctx context.Context) (webhooks.Webhook, error) {
		saved, err := webhooks.FindForUpdate(ctx, id)
		if errors.Is(err, webhooks.ErrNotFound) {
			return webhooks.Webhook{}, store.ErrNotFound
		}
		if err != nil {
			return webhooks.Webhook{}, err
		}
		if saved.Declared {
			return webhooks.Webhook{}, errDeclared()
		}
		in, headers, err := svc.checkWebhook(ctx, p, in, &saved)
		if err != nil {
			return webhooks.Webhook{}, err
		}
		if err := webhooks.Update(ctx, id, webhooks.Values{
			Name: in.Name, URL: in.URL, Events: in.Events, Collections: in.Collections, Locales: in.Locales,
			ReadsAs: in.ReadsAs, IncludeRecord: in.IncludeRecord, IncludeDrafts: in.IncludeDrafts, IncludeValues: in.IncludeValues,
			Concurrency: in.Concurrency, SiteURL: svc.appURL(), Headers: headers,
		}, clock.Now(ctx)); err != nil {
			return webhooks.Webhook{}, err
		}
		after, err := webhooks.Find(ctx, id)
		if err != nil {
			return webhooks.Webhook{}, err
		}
		// A body rendered for the old receiver, as the old role, never
		// goes to a new URL nor out under a new role (ADR 0045, note of
		// 2026-12-10): the messages not delivered lose their bodies.
		if after.URL != saved.URL || after.ReadsAs != saved.ReadsAs {
			if _, err := webhooks.DropUnsent(ctx, id, clock.Now(ctx)); err != nil {
				return webhooks.Webhook{}, err
			}
		}
		changed := webhookChanges(webhookSnapshot(saved), webhookSnapshot(after))
		// The snapshot keeps the URL masked, so a new path or query is
		// told by the URLs themselves.
		if after.URL != saved.URL && !slices.Contains(changed, "url") {
			changed = append(changed, "url")
		}
		if headers != nil && !slices.Contains(changed, "headers") && headersChanged(ctx, saved, headers) {
			changed = append(changed, "headers")
		}
		if len(changed) > 0 {
			if _, err := version.Append(ctx, p, access.Webhooks, id, version.Updated, changed, webhookSnapshot(after)); err != nil {
				return webhooks.Webhook{}, err
			}
		}
		return after, nil
	})
	webhooks.Invalidate()
	return w, err
}

func headersChanged(ctx context.Context, saved webhooks.Webhook, next map[string]string) bool {
	prev, err := saved.HeaderValues(ctx)
	return err != nil || !maps.Equal(prev, next)
}

// Delete deletes a webhook with its delivery log.
func (svc *Service) Delete(ctx context.Context, p access.Principal, id string) error {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return err
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		saved, err := webhooks.FindForUpdate(ctx, id)
		if errors.Is(err, webhooks.ErrNotFound) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		if saved.Declared {
			return errDeclared()
		}
		if err := webhooks.Delete(ctx, id); err != nil {
			return err
		}
		_, err = version.Append(ctx, p, access.Webhooks, id, version.Deleted, nil, webhookSnapshot(saved))
		return err
	})
	webhooks.Invalidate()
	return err
}

// setWebhookStatus enables, pauses or disables w as actor, with a
// version.
func (svc *Service) setWebhookStatus(ctx context.Context, w webhooks.Webhook, status, reason string, data map[string]string, actor access.Principal) error {
	return svc.setWebhookStatusWith(ctx, w, status, reason, data, actor, nil)
}

// setWebhookStatusWith is setWebhookStatus that also runs also, in the
// same transaction before the version is written, so what it changes is
// part of the same version.
func (svc *Service) setWebhookStatusWith(ctx context.Context, w webhooks.Webhook, status, reason string, data map[string]string, actor access.Principal, also func(ctx context.Context) error) error {
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := webhooks.SetStatus(ctx, w.ID, status, reason, data, clock.Now(ctx)); err != nil {
			return err
		}
		if also != nil {
			if err := also(ctx); err != nil {
				return err
			}
		}
		after, err := webhooks.Find(ctx, w.ID)
		if err != nil {
			return err
		}
		changed := webhookChanges(webhookSnapshot(w), webhookSnapshot(after))
		if len(changed) == 0 {
			return nil
		}
		_, err = version.Append(ctx, actor, access.Webhooks, w.ID, version.Updated, changed, webhookSnapshot(after))
		return err
	})
	webhooks.Invalidate()
	return err
}

// Pause pauses a webhook by hand: its messages wait.
func (svc *Service) Pause(ctx context.Context, p access.Principal, id string) (webhooks.Webhook, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return webhooks.Webhook{}, err
	}
	w, err := svc.Get(ctx, p, id)
	if err != nil {
		return webhooks.Webhook{}, err
	}
	if w.Status != webhooks.Enabled {
		return w, nil
	}
	if err := svc.setWebhookStatus(ctx, w, webhooks.Paused, webhooks.ReasonManual, nil, p); err != nil {
		return webhooks.Webhook{}, err
	}
	return webhooks.Find(ctx, id)
}

// Resume turns a paused or disabled webhook on again. discard
// deletes the messages that waited; otherwise they are sent, oldest first.
// It returns how many it discarded.
func (svc *Service) Resume(ctx context.Context, p access.Principal, id string, discard bool) (webhooks.Webhook, int, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return webhooks.Webhook{}, 0, err
	}
	w, err := svc.Get(ctx, p, id)
	if err != nil {
		return webhooks.Webhook{}, 0, err
	}
	if w.Status == webhooks.Enabled {
		return w, 0, nil
	}
	discarded := 0
	if discard {
		if discarded, err = webhooks.DiscardPending(ctx, id); err != nil {
			return webhooks.Webhook{}, 0, err
		}
	}
	// Resuming confirms the URL for this address, in the resume's version.
	var confirm func(ctx context.Context) error
	if site := svc.appURL(); site != "" && w.SiteURL != site {
		confirm = func(ctx context.Context) error {
			return webhooks.Update(ctx, id, webhooks.Values{
				Name: w.Name, URL: w.URL, Events: w.Events, Collections: w.Collections, Locales: w.Locales, ReadsAs: w.ReadsAs,
				IncludeRecord: w.IncludeRecord, IncludeDrafts: w.IncludeDrafts, IncludeValues: w.IncludeValues, Concurrency: w.Concurrency, SiteURL: site,
			}, clock.Now(ctx))
		}
	}
	if err := svc.setWebhookStatusWith(ctx, w, webhooks.Enabled, "", nil, p, confirm); err != nil {
		return webhooks.Webhook{}, 0, err
	}
	if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhookEnabled, Subject: access.Webhooks, SubjectID: id,
		Data: map[string]any{"name": w.Name, "was": w.Status, "reason": w.Reason, "discarded": discarded}}.Actor(p)); err != nil {
		return webhooks.Webhook{}, 0, err
	}
	after, err := webhooks.Find(ctx, id)
	return after, discarded, err
}

// RotateSecret makes a new secret, shown this once; the old one
// keeps signing beside it for overlap (one of svc.RotationOverlaps).
func (svc *Service) RotateSecret(ctx context.Context, p access.Principal, id string, overlap time.Duration) (string, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return "", err
	}
	if !slices.Contains(svc.RotationOverlaps, overlap) {
		var errs i18n.Problems
		errs.Add("overlap", i18n.M("server.webhooks.overlap"))
		return "", store.NewInvalidError(errs)
	}
	secret := receiver.NewSecret()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		w, err := webhooks.FindForUpdate(ctx, id)
		if errors.Is(err, webhooks.ErrNotFound) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		if w.Declared {
			return errDeclared()
		}
		at := clock.Now(ctx)
		var until *time.Time
		if overlap > 0 {
			u := at.Add(overlap)
			until = &u
		}
		if err := webhooks.Rotate(ctx, w, secret, until, at); err != nil {
			return err
		}
		after, err := webhooks.Find(ctx, id)
		if err != nil {
			return err
		}
		if _, err := version.Append(ctx, p, access.Webhooks, id, version.Updated, []string{"secret"}, webhookSnapshot(after)); err != nil {
			return err
		}
		_, err = audit.Record(ctx, audit.Event{Event: audit.WebhookSecretRotated, Subject: access.Webhooks, SubjectID: id,
			Data: map[string]any{"name": w.Name, "overlap_hours": int(overlap / time.Hour)}}.Actor(p))
		return err
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

// EndPreviousSecret stops the previous secret signing now.
func (svc *Service) EndPreviousSecret(ctx context.Context, p access.Principal, id string) error {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return err
	}
	w, err := svc.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if w.Declared {
		return errDeclared()
	}
	if w.PreviousUntil == nil {
		return nil
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := webhooks.EndPrevious(ctx, id, clock.Now(ctx)); err != nil {
			return err
		}
		after, err := webhooks.Find(ctx, id)
		if err != nil {
			return err
		}
		// A change to the webhook as much as a rotation is: its history
		// says when the previous secret stopped signing.
		if _, err := version.Append(ctx, p, access.Webhooks, id, version.Updated, []string{"previous_secret"}, webhookSnapshot(after)); err != nil {
			return err
		}
		_, err = audit.Record(ctx, audit.Event{Event: audit.WebhookSecretRotated, Subject: access.Webhooks, SubjectID: id,
			Data: map[string]any{"name": w.Name, "ended_previous": true}}.Actor(p))
		return err
	})
	webhooks.Invalidate()
	return err
}

// TestResult is how a Send test went.
type TestResult struct {
	MessageID string `json:"message_id"`
	// Delivered says the receiver answered 2xx.
	Delivered bool `json:"delivered"`
	// Status is the response's code, 0 without a response.
	Status int `json:"status"`
	// Error is the failure's code, "" when delivered, and Detail adds a
	// few words (a redirect's Location).
	Error      string `json:"error"`
	Detail     string `json:"detail"`
	DurationMS int    `json:"duration_ms"`
	// Response is the first 1 KB of the response's body.
	Response string `json:"response"`
}

// Test sends a webhook.test event to the webhook now, whatever its
// state, and returns how it went. It is a message in the log, never
// retried; each person may send 10 a minute.
func (svc *Service) Test(ctx context.Context, p access.Principal, id string) (TestResult, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return TestResult{}, err
	}
	w, err := svc.Get(ctx, p, id)
	if err != nil {
		return TestResult{}, err
	}
	if !svc.allowTest(p, clock.Now(ctx)) {
		return TestResult{}, store.NewConflictError(i18n.M("server.webhooks.tooManyTests"))
	}
	at := clock.Now(ctx)
	eventID := uuid.Must(uuid.NewV7()).String()
	body, _, err := svc.fitBody(envelope{
		Format: 1, ID: eventID, Type: webhooks.TestEvent, OccurredAt: at.UTC().Format("2006-01-02T15:04:05.000Z"),
		Site: svc.appURL(), Actor: webhookActor(p),
		Data: map[string]any{"webhook": w.ID, "name": w.Name, "message": "This is a test from " + brand.Name + ". Verify its signature as you would any other event."},
	}, func() {})
	if err != nil {
		return TestResult{}, err
	}
	m := webhooks.NewMessage{
		ID: webhooks.MessageID(), WebhookID: w.ID, EventID: eventID, Type: webhooks.TestEvent, Body: body, Test: true,
		ReadsAs:   string(access.Public),
		CreatedAt: at, Retention: svc.Config.LogRetention,
	}
	if err := webhooks.InsertMessage(ctx, m); err != nil {
		return TestResult{}, err
	}
	msg, err := webhooks.FindMessage(ctx, m.ID)
	if err != nil {
		return TestResult{}, err
	}
	if ok, err := webhooks.Claim(ctx, msg.ID, at, svc.Config.Timeout+time.Minute); err != nil || !ok {
		return TestResult{}, err
	}
	svc.send(ctx, w, msg)
	result := svc.lastAttempt(ctx, msg.ID)
	if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhookTestSent, Subject: access.Webhooks, SubjectID: w.ID,
		Data: map[string]any{"name": w.Name, "status": result.Status, "error": result.Error}}.Actor(p)); err != nil {
		return result, err
	}
	return result, nil
}

// lastAttempt is a message's latest attempt as a test result.
func (svc *Service) lastAttempt(ctx context.Context, messageID string) TestResult {
	out := TestResult{MessageID: messageID}
	attempts, err := webhooks.Attempts(ctx, messageID)
	if err != nil || len(attempts) == 0 {
		return out
	}
	a := attempts[len(attempts)-1]
	out.Error, out.Detail, out.DurationMS = a.Error, a.Detail, a.DurationMS
	if a.StatusCode != nil {
		out.Status = *a.StatusCode
	}
	if a.Response != nil {
		out.Response = *a.Response
	}
	out.Delivered = a.Error == "" && out.Status >= 200 && out.Status < 300
	return out
}

func (svc *Service) allowTest(p access.Principal, at time.Time) bool {
	key := string(p.Kind) + ":" + p.ID
	svc.testMu.Lock()
	defer svc.testMu.Unlock()
	recent := slices.DeleteFunc(svc.testHits[key], func(t time.Time) bool { return at.Sub(t) >= time.Minute })
	if len(recent) >= 10 {
		svc.testHits[key] = recent
		return false
	}
	svc.testHits[key] = append(recent, at)
	return true
}

// Redeliver sends a delivered or failed message again, with its
// stored body, the same webhook-id and a fresh signature: at once when the
// webhook is enabled, with retries if it fails, or when it is turned on
// again. It returns the attempt's result, or a zero one when it waits.
func (svc *Service) Redeliver(ctx context.Context, p access.Principal, messageID string) (TestResult, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return TestResult{}, err
	}
	m, err := webhooks.FindMessage(ctx, messageID)
	if errors.Is(err, webhooks.ErrNotFound) {
		return TestResult{}, store.ErrNotFound
	}
	if err != nil {
		return TestResult{}, err
	}
	w, err := webhooks.Find(ctx, m.WebhookID)
	if err != nil {
		return TestResult{}, store.ErrNotFound
	}
	covers, _, err := svc.roleCover(ctx, p)
	if err != nil {
		return TestResult{}, err
	}
	if !covers(m.ReadsAs) {
		return TestResult{}, withheldError(ctx, m.ReadsAs)
	}
	if m.Body == nil {
		return TestResult{}, store.NewConflictError(i18n.M("server.webhooks.noBody"))
	}
	ok, err := webhooks.Requeue(ctx, messageID, clock.Now(ctx))
	if err != nil {
		return TestResult{}, err
	}
	if !ok {
		return TestResult{}, store.NewConflictError(i18n.M("server.webhooks.alreadyPending"))
	}
	if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhookRedelivered, Subject: access.Webhooks, SubjectID: w.ID,
		Data: map[string]any{"name": w.Name, "message": messageID, "count": 1}}.Actor(p)); err != nil {
		return TestResult{}, err
	}
	if w.Status != webhooks.Enabled && !m.Test {
		return TestResult{MessageID: messageID}, nil
	}
	m, err = webhooks.FindMessage(ctx, messageID)
	if err != nil {
		return TestResult{}, err
	}
	if ok, err := webhooks.Claim(ctx, messageID, clock.Now(ctx), svc.Config.Timeout+time.Minute); err != nil || !ok {
		return TestResult{MessageID: messageID}, err
	}
	svc.send(ctx, w, m)
	return svc.lastAttempt(ctx, messageID), nil
}

// RedeliverFailed queues again every failed message of a webhook created
// in [since, until), oldest first, and returns how many. The next delivery
// pass sends them.
func (svc *Service) RedeliverFailed(ctx context.Context, p access.Principal, id string, since, until time.Time) (int, error) {
	if err := svc.allowWebhooks(ctx, p, access.Update); err != nil {
		return 0, err
	}
	w, err := svc.Get(ctx, p, id)
	if err != nil {
		return 0, err
	}
	// Only the messages rendered as a role p's covers.
	_, roles, err := svc.roleCover(ctx, p)
	if err != nil {
		return 0, err
	}
	ids, err := webhooks.FailedBetween(ctx, id, since, until, roles)
	if err != nil {
		return 0, err
	}
	n := 0
	at := clock.Now(ctx)
	for i, mid := range ids {
		// Spread by a millisecond each, so the oldest goes first.
		ok, err := webhooks.Requeue(ctx, mid, at.Add(time.Duration(i)*time.Millisecond))
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	if n > 0 {
		if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhookRedelivered, Subject: access.Webhooks, SubjectID: id,
			Data: map[string]any{"name": w.Name, "count": n}}.Actor(p)); err != nil {
			return n, err
		}
	}
	return n, nil
}

// Messages reads a webhook's delivery log.
func (svc *Service) Messages(ctx context.Context, p access.Principal, q webhooks.Query) (webhooks.Page, error) {
	if err := svc.allowWebhooks(ctx, p, access.Read); err != nil {
		return webhooks.Page{}, err
	}
	if !webhooks.Ready(ctx) {
		return webhooks.Page{Items: []webhooks.Message{}}, nil
	}
	page, err := webhooks.Messages(ctx, q)
	if err != nil {
		return page, err
	}
	covers, _, err := svc.roleCover(ctx, p)
	if err != nil {
		return webhooks.Page{}, err
	}
	for i := range page.Items {
		withhold(&page.Items[i], covers)
	}
	return page, nil
}

// Message reads one message with its attempts.
func (svc *Service) Message(ctx context.Context, p access.Principal, id string) (webhooks.Message, []webhooks.Attempt, error) {
	if err := svc.allowWebhooks(ctx, p, access.Read); err != nil {
		return webhooks.Message{}, nil, err
	}
	m, err := webhooks.FindMessage(ctx, id)
	if errors.Is(err, webhooks.ErrNotFound) {
		return m, nil, store.ErrNotFound
	}
	if err != nil {
		return m, nil, err
	}
	covers, _, err := svc.roleCover(ctx, p)
	if err != nil {
		return webhooks.Message{}, nil, err
	}
	withhold(&m, covers)
	attempts, err := webhooks.Attempts(ctx, id)
	return m, attempts, err
}

// withheldError refuses to show or send again a body rendered as a role
// the actor's does not cover.
func withheldError(ctx context.Context, role string) error {
	label := role
	if policy, err := accounts.LoadPolicy(ctx); err == nil {
		if def, ok := policy.Role(access.Role(role)); ok && def.Label != "" {
			label = def.Label
		}
	}
	text := i18n.M("server.webhooks.bodyWithheld", "role", label)
	return &store.DeniedError{Decision: access.Decision{Reason: text.String(), Text: text}}
}
