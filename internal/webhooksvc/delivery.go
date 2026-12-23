package webhooksvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/schema"
)

// Webhooks (ADR 0045). A listener that runs inside each write's
// transaction (laravel.ListenAtDispatch) writes one outbox row when an
// enabled webhook could match, so the row commits or rolls back with the
// write and a crash after the commit loses nothing. After the commit a
// delivery pass fans each event out: it matches the webhooks, checks that
// each one's role may read what the event is about, renders the body from
// the version's snapshot through the role's view, and inserts one message
// per webhook; then it sends the messages due, signed with Standard
// Webhooks v1. With a queue worker the commit dispatches the
// pannier.webhooks.deliver job, which runs a pass at once; the scheduler
// runs one every minute, which also makes the retries, and is the only
// sender on the sync connection.

// Config sets the delivery of webhooks: webhooks.Config with its
// defaults applied.
type Config struct {
	Concurrency  int
	LogRetention time.Duration
	Timeout      time.Duration
	MaxBodySize  int
	Declared     []Declared
	// TimeoutSet and LogRetentionSet say the application set them, for
	// the System page.
	TimeoutSet, LogRetentionSet bool
}

// WithDefaults fills what c leaves empty.
func (c Config) WithDefaults() Config {
	if c.Concurrency <= 0 {
		c.Concurrency = 16
	}
	if c.LogRetention <= 0 {
		c.LogRetention = webhooks.DefaultRetention
	}
	if c.Timeout <= 0 {
		c.Timeout = webhooks.DefaultTimeout
	}
	c.Timeout = min(c.Timeout, webhooks.MaxTimeout)
	if c.MaxBodySize <= 0 {
		c.MaxBodySize = webhooks.DefaultMaxBodySize
	}
	return c
}

// Limits are the public API's lists and limits (webhooks.Events and
// the others), which the root package gives the service.
type Limits struct {
	Events, Families           []string
	MaxHeaders, MaxConcurrency int
	RotationOverlaps           []time.Duration
	DefaultRotationOverlap     time.Duration
}

// Service is the webhooks of one installation: what the admin's Webhooks
// tool, the API, pannier:webhooks and the local API call, the outbox, the
// fan-out and the delivery passes.
type Service struct {
	Limits
	Store    *store.Store
	Config   Config
	Env      *config.Env
	HasForms bool
	// Job is the delivery job a commit dispatches when a queue worker runs.
	Job any
	// Failed and Disabled tell the application, after a failed attempt
	// and when a webhook is turned off; Register dispatches its events.
	Failed   func(ctx context.Context, f Failure)
	Disabled func(ctx context.Context, webhookID, reason string)

	sender *webhooks.Sender
	// sem caps the requests in flight in this process.
	sem chan struct{}
	// testHits counts each person's Send test in the last minute.
	testMu   sync.Mutex
	testHits map[string][]time.Time
	// declared are Config.Declared with the environment read; synced
	// marks the databases they were brought into (ensureDeclared).
	declared []declaredHook
	syncMu   sync.Mutex
	synced   sync.Map
}

// Failure is a failed attempt to deliver a message.
type Failure struct {
	Webhook, Message, Reason string
	Final                    bool
}

// Start reads the environment for webhooks: private hosts for local
// development, an egress proxy. The service's Config is set already.
func (svc *Service) Start(env *config.Env) error {
	cfg := svc.Config
	s := &webhooks.Sender{
		AllowPrivate: strings.EqualFold(strings.TrimSpace(env.String("PANNIER_WEBHOOKS_PRIVATE_HOSTS", "")), "allow"),
		Timeout:      cfg.Timeout,
		UserAgent:    brand.Name + "/" + buildinfo.Version(),
	}
	if raw := strings.TrimSpace(env.String("PANNIER_WEBHOOKS_PROXY", "")); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return fmt.Errorf("pannier: PANNIER_WEBHOOKS_PROXY is %q, which is not a URL such as http://proxy.internal:4750", raw)
		}
		s.Proxy = u
	}
	declared, err := resolveDeclared(cfg.Declared, env, s.AllowPrivate)
	if err != nil {
		return err
	}
	svc.Env, svc.sender, svc.sem, svc.testHits, svc.declared = env, s, make(chan struct{}, cfg.Concurrency), map[string][]time.Time{}, declared
	return nil
}

// appURL is the site's APP_URL, which a webhook remembers and the payload
// names as "site".
func (svc *Service) appURL() string {
	if svc.Env == nil {
		return ""
	}
	return strings.TrimRight(svc.Env.String("APP_URL", ""), "/")
}

// notifier tells people of failing webhooks.
func (svc *Service) notifier() *notifications.Notifier {
	return &notifications.Notifier{Store: svc.Store, Now: clock.Now}
}

// --- The outbox ---------------------------------------------------------------

// Change, MediaChange and ScheduleFailure are pannier.Changed,
// pannier.MediaChanged and pannier.ScheduleFailed, which the root package's
// listeners hand to the outbox inside each write's transaction.
type (
	Change struct {
		Op            version.Op
		Collection    string
		ID            string
		Version       int64
		ChangesetID   string
		Actor         access.Principal
		ChangedFields []string
		Record        store.Record
		Previous      store.Record
		RestoredFrom  int64
		Schedule      *store.Schedule
		Release       string
	}
	MediaChange struct {
		Op            version.Op
		ID            string
		Version       int64
		ChangesetID   string
		Actor         access.Principal
		ChangedFields []string
		Item          store.Record
		Previous      store.Record
	}
	ScheduleFailure struct {
		Collection string
		ID         string
		Action     store.ScheduleAction
		Reason     string
		SetBy      access.Principal
		Text       i18n.Message
	}
)

// outboxReady reports whether the outbox may be written: webhooks are
// set up and the tables exist.
func (svc *Service) OutboxReady(ctx context.Context) bool {
	return svc != nil && webhooks.Ready(ctx)
}

// OutboxChanged writes the outbox row of a change to a record, whose
// event is name.
func (svc *Service) OutboxChanged(ctx context.Context, name string, e Change) error {
	if !svc.OutboxReady(ctx) {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, name, e.Collection); err != nil || !ok {
		return err
	}
	c := svc.Store.Registry().Collection(e.Collection)
	if c == nil {
		return nil
	}
	data := map[string]any{"op": string(e.Op)}
	if e.RestoredFrom > 0 {
		data["restored_from"] = e.RestoredFrom
	}
	if e.Release != "" {
		data["release_id"] = e.Release
	}
	if e.Schedule != nil {
		data["schedule"] = map[string]any{"action": string(e.Schedule.Action), "at": e.Schedule.At.UTC().Format(time.RFC3339Nano)}
	}
	drafts := false
	switch e.Op {
	case version.Created, version.Updated:
		drafts = c.Drafts
	case version.Deleted:
		if c.Drafts {
			n, err := svc.Store.LatestPublish(ctx, c.Name, e.ID)
			if err != nil {
				return err
			}
			data["published_version"] = n
			drafts = n == 0
		}
	}
	changed := e.ChangedFields
	if e.Op == version.Scheduled || e.Op == version.Unscheduled {
		changed = nil
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: name, Subject: c.Name, SubjectID: e.ID, Version: e.Version, Changeset: e.ChangesetID,
		Actor: webhookActor(e.Actor), Locales: svc.eventLocales(c, e.Op, e.ChangedFields), ChangedFields: changed,
		Data: data, Drafts: drafts,
	})
}

// OutboxMedia writes the outbox row of a change to a media item.
func (svc *Service) OutboxMedia(ctx context.Context, name string, e MediaChange) error {
	if !svc.OutboxReady(ctx) {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, name, access.Media); err != nil || !ok {
		return err
	}
	data := map[string]any{"op": string(e.Op)}
	// The item's folder (ADR 0044), when the library has folders.
	for _, r := range []store.Record{e.Item, e.Previous} {
		if r == nil {
			continue
		}
		if v, ok := r["folder_id"]; ok {
			data["folder_id"] = v
			break
		}
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: name, Subject: access.Media, SubjectID: e.ID, Version: e.Version, Changeset: e.ChangesetID,
		Actor: webhookActor(e.Actor), ChangedFields: e.ChangedFields, Data: data,
	})
}

// OutboxScheduleFailed writes the outbox row of a schedule that failed.
func (svc *Service) OutboxScheduleFailed(ctx context.Context, name string, e ScheduleFailure) error {
	if !svc.OutboxReady(ctx) {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, name, e.Collection); err != nil || !ok {
		return err
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: name, Subject: e.Collection, SubjectID: e.ID,
		Actor: webhooks.Actor{Kind: string(access.System), Name: "Schedule"},
		Data:  map[string]any{"action": string(e.Action), "reason": strings.TrimPrefix(e.Text.Key, "server."), "message": e.Reason},
	})
}

// writeOutbox writes an event and, when a queue worker runs, dispatches
// the delivery job, which Laravel Go holds until the commit.
func (svc *Service) writeOutbox(ctx context.Context, e webhooks.NewEvent) error {
	e.OccurredAt = time.Now()
	if _, err := webhooks.Record(ctx, e); err != nil {
		return err
	}
	if queuedWorker(ctx) {
		if _, err := queue.Dispatch(ctx, svc.Job); err != nil {
			// The every-minute task sends it instead.
			laravel.Report(ctx, err)
		}
	}
	return nil
}

// queuedWorker reports whether the default queue connection is one a
// worker runs, not sync: a sync job would make an editor's save wait for a
// stranger's server.
func queuedWorker(ctx context.Context) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	cfg := config.From(ctx)
	conn, found := cfg.Queue.Connections[cfg.Queue.Default]
	return found && conn.Driver != "sync" && conn.Driver != ""
}

// webhookActor is a principal as the payload names it.
func webhookActor(p access.Principal) webhooks.Actor {
	switch p.Kind {
	case access.Guest:
		return webhooks.Actor{Kind: "visitor"}
	case "":
		return webhooks.Actor{Kind: string(access.System), Name: p.Name}
	}
	return webhooks.Actor{Kind: string(p.Kind), ID: p.ID, Name: p.Name}
}

// eventLocales are the locales a change touches: those whose values
// changed, every locale when a shared field changed, and every locale for
// a publish, unpublish, delete or schedule. A site without locales has
// none.
func (svc *Service) eventLocales(c *schema.Collection, op version.Op, changed []string) []string {
	reg := svc.Store.Registry()
	var all []string
	for _, l := range reg.Locales() {
		all = append(all, l.Code)
	}
	if len(all) == 0 || !c.IsLocalized() {
		return all
	}
	if op != version.Created && op != version.Updated {
		return all
	}
	touched := map[string]bool{}
	for _, name := range changed {
		field, locale, hasLocale := strings.Cut(name, ".")
		f := c.Field(field)
		if f == nil {
			continue
		}
		if !f.Localized {
			return all
		}
		if hasLocale && slices.Contains(all, locale) {
			touched[locale] = true
		} else {
			touched[reg.DefaultLocale()] = true
		}
	}
	out := []string{}
	for _, code := range all {
		if touched[code] {
			out = append(out, code)
		}
	}
	return out
}

// --- The job and the task -----------------------------------------------------

// Deliver fans out the events not yet fanned out and sends every message
// due, as pannier.Pannier.DeliverWebhooks.
func (svc *Service) Deliver(ctx context.Context) error {
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	_, err := svc.Pass(ctx, 50*time.Second)
	return err
}

// PassResult says what a delivery pass did.
type PassResult struct {
	Events    int
	Messages  int
	Delivered int
	Failed    int
}

// Pass is one delivery pass, for at most budget.
func (svc *Service) Pass(ctx context.Context, budget time.Duration) (PassResult, error) {
	var result PassResult
	if svc == nil || !webhooks.Ready(ctx) {
		return result, nil
	}
	svc.ensureDeclared(ctx)
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		n, m, err := svc.fanOutPending(ctx)
		result.Events += n
		result.Messages += m
		if err != nil {
			return result, err
		}
		if n == 0 {
			break
		}
	}
	d, f, err := svc.sendDue(ctx, deadline)
	result.Delivered, result.Failed = d, f
	return result, err
}

// fanOutPending fans out up to 100 events, and returns how many and the
// messages they made.
func (svc *Service) fanOutPending(ctx context.Context) (int, int, error) {
	events, err := webhooks.ClaimEvents(ctx, clock.Now(ctx), time.Minute, 100)
	if err != nil || len(events) == 0 {
		return 0, 0, err
	}
	hooks, err := webhooks.List(ctx)
	if err != nil {
		return 0, 0, err
	}
	actors := map[string]webhooks.Actor{}
	made := 0
	for _, e := range events {
		messages, err := svc.fanOut(ctx, e, hooks, actors)
		if err != nil {
			// Left claimed: the next pass after a minute tries again.
			laravel.Report(ctx, fmt.Errorf("pannier: fanning out webhook event %s: %w", e.ID, err))
			continue
		}
		if err := webhooks.Complete(ctx, e.ID, messages); err != nil {
			return len(events), made, err
		}
		made += len(messages)
	}
	return len(events), made, nil
}

// webhookPrincipal is who a webhook reads as: a guest for Public, or a
// principal of its role that owns nothing.
func webhookPrincipal(w webhooks.Webhook) access.Principal {
	if w.ReadsAs == "" || access.Role(w.ReadsAs) == access.Public {
		return access.GuestPrincipal()
	}
	return access.Principal{Kind: access.User, Name: "webhooks.Webhook " + w.Name, Role: access.Role(w.ReadsAs)}
}

// fanOut returns the messages of one event, one per webhook that matches
// it and whose role may read what it is about.
func (svc *Service) fanOut(ctx context.Context, e webhooks.Event, hooks []webhooks.Webhook, actors map[string]webhooks.Actor) ([]webhooks.NewMessage, error) {
	var out []webhooks.NewMessage
	actor := svc.payloadActor(ctx, e.ActorOf(), actors)
	for _, w := range hooks {
		if w.Status != webhooks.Enabled || !webhooks.MatchesEvent(w.Events, e.Type) {
			continue
		}
		body, personal, ok, err := svc.renderMessage(ctx, w, e, actor)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out = append(out, webhooks.NewMessage{
			ID: webhooks.MessageID(), WebhookID: w.ID, EventID: e.ID, Type: e.Type, Subject: e.Subject, SubjectID: e.SubjectID,
			Body: body, Personal: personal, ReadsAs: string(webhookPrincipal(w).Role), CreatedAt: clock.Now(ctx), Retention: svc.Config.LogRetention,
		})
	}
	return out, nil
}

// payloadActor names a user that is a service account "service".
func (svc *Service) payloadActor(ctx context.Context, a webhooks.Actor, seen map[string]webhooks.Actor) webhooks.Actor {
	if a.Kind != string(access.User) || a.ID == "" {
		return a
	}
	if known, ok := seen[a.ID]; ok {
		return known
	}
	if u, err := accounts.FindUser(ctx, a.ID); err == nil && u.IsService() {
		a.Kind = "service"
	}
	seen[a.ID] = a
	return a
}

// recordData is data of a record event, keys in the order of ADR 0045.
type recordData struct {
	Collection    string         `json:"collection"`
	ID            string         `json:"id"`
	Version       int64          `json:"version"`
	Locales       []string       `json:"locales"`
	ChangedFields []string       `json:"changed_fields"`
	RestoredFrom  *int64         `json:"restored_from"`
	Schedule      any            `json:"schedule,omitempty"`
	ReleaseID     string         `json:"release_id,omitempty"`
	Record        json.Marshaler `json:"record,omitempty"`
	RecordOmitted string         `json:"record_omitted,omitempty"`
}

// mediaData is data of a media event.
type mediaData struct {
	ID            string         `json:"id"`
	Version       int64          `json:"version"`
	ChangedFields []string       `json:"changed_fields"`
	FolderID      any            `json:"folder_id"`
	Record        json.Marshaler `json:"record,omitempty"`
	RecordOmitted string         `json:"record_omitted,omitempty"`
}

// failedData is data of schedule.failed.
type failedData struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	Message    string `json:"message"`
}

// envelope is the payload's format 1, keys in this order.
type envelope struct {
	Format      int            `json:"format"`
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	OccurredAt  string         `json:"occurred_at"`
	Site        string         `json:"site"`
	Actor       webhooks.Actor `json:"actor"`
	ChangesetID *string        `json:"changeset_id"`
	Data        any            `json:"data"`
}

// envelopeOf is the envelope of e, without its data.
func (svc *Service) envelopeOf(e webhooks.Event, actor webhooks.Actor) envelope {
	env := envelope{
		Format: 1, ID: e.ID, Type: e.Type, OccurredAt: e.OccurredAt.UTC().Format(webhookTimeFormat),
		Site: svc.appURL(), Actor: actor,
	}
	if e.Changeset != "" {
		cs := e.Changeset
		env.ChangesetID = &cs
	}
	return env
}

// renderMessage returns the body of e for w, whether it carries a
// visitor's values (dropped once delivered), or false when w does not get
// it: its filters leave it out, or its role may not read what it is about.
func (svc *Service) renderMessage(ctx context.Context, w webhooks.Webhook, e webhooks.Event, actor webhooks.Actor) ([]byte, bool, bool, error) {
	if body, personal, ok, handled, err := svc.renderPhase3(ctx, w, e, svc.envelopeOf(e, actor)); handled {
		return body, personal, ok, err
	}
	body, ok, err := svc.renderEvent(ctx, w, e, actor)
	return body, false, ok, err
}

// renderEvent returns the body of a record, media or schedule event for
// w, or false when w does not get it.
func (svc *Service) renderEvent(ctx context.Context, w webhooks.Webhook, e webhooks.Event, actor webhooks.Actor) ([]byte, bool, error) {
	p := webhookPrincipal(w)
	data := e.Data()
	env := svc.envelopeOf(e, actor)
	if e.Subject == access.Media {
		view, err := svc.Store.ViewForWebhook(ctx, p, access.Media, e.SubjectID, recordVersion(w, e.Version), false)
		if errors.Is(err, store.ErrWebhookDenied) {
			return nil, false, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, false, err
		}
		md := mediaData{ID: e.SubjectID, Version: e.Version, ChangedFields: visibleFields(e.ChangedFields(), view.Visible), FolderID: data["folder_id"]}
		if view.Record != nil {
			md.Record = api.OrderedRecord(svc.Store.Registry(), nil, view.Record)
		}
		env.Data = &md
		return svc.fitBody(env, func() { md.Record, md.RecordOmitted = nil, "too_large" })
	}
	c := svc.Store.Registry().Collection(e.Subject)
	if c == nil {
		return nil, false, nil
	}
	if len(w.Collections) > 0 && !slices.Contains(w.Collections, c.Name) {
		return nil, false, nil
	}
	if locales := e.Locales(); len(w.Locales) > 0 && len(locales) > 0 && !slices.ContainsFunc(locales, func(l string) bool { return slices.Contains(w.Locales, l) }) {
		return nil, false, nil
	}
	if e.Drafts && !w.IncludeDrafts {
		return nil, false, nil
	}
	// Draft changes, schedules and failed schedules of a collection with
	// drafts are about working copies: the role must preview them.
	op, _ := data["op"].(string)
	needPreview := c.Drafts && (e.Drafts || e.Type == "schedule.failed" || op == string(version.Scheduled) || op == string(version.Unscheduled))
	if needPreview && !svc.Store.Can(ctx, p, access.Preview, c.Name).Allowed {
		return nil, false, nil
	}
	if e.Type == "schedule.failed" {
		if _, err := svc.Store.ViewForWebhook(ctx, p, c.Name, e.SubjectID, 0, needPreview); err != nil {
			if errors.Is(err, store.ErrWebhookDenied) {
				return nil, false, nil
			}
			return nil, false, err
		}
		reason, _ := data["reason"].(string)
		message, _ := data["message"].(string)
		action, _ := data["action"].(string)
		env.Data = failedData{Collection: c.Name, ID: e.SubjectID, Action: action, Reason: reason, Message: message}
		body, err := json.Marshal(env)
		return body, err == nil, err
	}
	// Which snapshot the record is: the working copy for a save, the
	// published copy for a publish or unpublish, and for a delete of a
	// record that was on the site, its last published copy.
	n, draft := e.Version, needPreview
	if op == string(version.Deleted) && c.Drafts && !e.Drafts {
		if pv, ok := asInt64(data["published_version"]); ok && pv > 0 {
			n, draft = pv, false
		}
	}
	if op == string(version.Scheduled) || op == string(version.Unscheduled) {
		n = 0
	}
	view, err := svc.Store.ViewForWebhook(ctx, p, c.Name, e.SubjectID, recordVersion(w, n), draft)
	if errors.Is(err, store.ErrWebhookDenied) {
		return nil, false, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, false, err
	}
	all := e.ChangedFields()
	changed := visibleFields(all, view.Visible)
	if op == string(version.Updated) && len(all) > 0 && len(changed) == 0 {
		// Nothing the role can see changed.
		return nil, false, nil
	}
	rd := recordData{Collection: c.Name, ID: e.SubjectID, Version: e.Version, Locales: e.Locales(), ChangedFields: changed}
	if rf, ok := asInt64(data["restored_from"]); ok && rf > 0 {
		rd.RestoredFrom = &rf
	}
	if sc, ok := data["schedule"]; ok {
		rd.Schedule = sc
	}
	rd.ReleaseID, _ = data["release_id"].(string)
	if view.Record != nil {
		rd.Record = api.OrderedRecord(svc.Store.Registry(), c, view.Record)
	}
	env.Data = &rd
	return svc.fitBody(env, func() { rd.Record, rd.RecordOmitted = nil, "too_large" })
}

// recordVersion is the version to read the record from: n when w
// includes the record, 0 (permissions only) otherwise.
func recordVersion(w webhooks.Webhook, n int64) int64 {
	if !w.IncludeRecord {
		return 0
	}
	return n
}

// fitBody encodes env, and again without the record when it is over the
// size limit.
func (svc *Service) fitBody(env envelope, omit func()) ([]byte, bool, error) {
	body, err := json.Marshal(env)
	if err != nil {
		return nil, false, err
	}
	if len(body) > svc.Config.MaxBodySize {
		omit()
		if body, err = json.Marshal(env); err != nil {
			return nil, false, err
		}
	}
	return body, true, nil
}

// visibleFields are the changed fields the role sees, without locale
// suffixes, each once.
func visibleFields(changed []string, visible func(string) bool) []string {
	out := []string{}
	for _, name := range changed {
		field, _, _ := strings.Cut(name, ".")
		if visible != nil && !visible(field) {
			continue
		}
		if !slices.Contains(out, field) {
			out = append(out, field)
		}
	}
	return out
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

// --- Sending ------------------------------------------------------------------

// sendDue sends every webhook's due messages, each webhook under a lease
// so two runners never exceed its concurrency, until deadline.
func (svc *Service) sendDue(ctx context.Context, deadline time.Time) (delivered, failed int, err error) {
	ids, err := webhooks.DueWebhooks(ctx, clock.Now(ctx))
	if err != nil || len(ids) == 0 {
		return 0, 0, err
	}
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, f := svc.sendWebhook(db.Concurrent(ctx), id, deadline)
			mu.Lock()
			delivered, failed = delivered+d, failed+f
			mu.Unlock()
		}()
	}
	wg.Wait()
	return delivered, failed, nil
}

// sendWebhook sends one webhook's due messages, oldest first, at most its
// concurrency at a time.
func (svc *Service) sendWebhook(ctx context.Context, id string, deadline time.Time) (delivered, failed int) {
	lease := time.Until(deadline) + svc.Config.Timeout + 5*time.Second
	ok, err := webhooks.Lease(ctx, id, clock.Now(ctx), lease)
	if err != nil {
		laravel.Report(ctx, err)
		return 0, 0
	}
	if !ok {
		return 0, 0
	}
	defer func() {
		if err := webhooks.Release(ctx, id); err != nil {
			laravel.Report(ctx, err)
		}
	}()
	for time.Now().Before(deadline) {
		w, err := webhooks.Find(ctx, id)
		if err != nil || w.Status != webhooks.Enabled {
			return
		}
		if svc.pauseIfMoved(ctx, w) {
			return
		}
		due, err := webhooks.DueMessages(ctx, id, clock.Now(ctx), w.Concurrency)
		if err != nil {
			laravel.Report(ctx, err)
			return
		}
		if len(due) == 0 {
			return
		}
		var (
			wg   sync.WaitGroup
			mu   sync.Mutex
			stop bool
		)
		for _, m := range due {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, ok := svc.attempt(db.Concurrent(ctx), w, m)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case !ok:
				case out.Delivered:
					delivered++
				case out.Final:
					failed++
				}
				stop = stop || out.Gone
			}()
		}
		wg.Wait()
		if stop {
			return
		}
	}
	return
}

// pauseIfMoved pauses w when APP_URL is not the address it was saved
// under (ADR 0045, section 6), and reports whether it did.
func (svc *Service) pauseIfMoved(ctx context.Context, w webhooks.Webhook) bool {
	site := svc.appURL()
	if w.SiteURL == "" || site == "" || w.SiteURL == site {
		return false
	}
	if err := svc.setWebhookStatus(ctx, w, webhooks.Paused, webhooks.ReasonAddressChanged,
		map[string]string{"old": w.SiteURL, "new": site}, access.SystemPrincipal("Webhooks")); err != nil {
		laravel.Report(ctx, err)
	}
	slog.WarnContext(ctx, "pannier: paused a webhook because the site's address changed", "webhook", w.ID, "old", w.SiteURL, "new", site)
	return true
}

// attempt claims a message and makes one attempt at it. It reports false
// when another runner had it.
func (svc *Service) attempt(ctx context.Context, w webhooks.Webhook, m webhooks.Message) (webhooks.Outcome, bool) {
	ok, err := webhooks.Claim(ctx, m.ID, clock.Now(ctx), svc.Config.Timeout+time.Minute)
	if err != nil {
		laravel.Report(ctx, err)
		return webhooks.Outcome{}, false
	}
	if !ok {
		return webhooks.Outcome{}, false
	}
	select {
	case svc.sem <- struct{}{}:
	case <-ctx.Done():
		_ = webhooks.Unlock(context.WithoutCancel(ctx), m.ID)
		return webhooks.Outcome{}, false
	}
	defer func() { <-svc.sem }()
	return svc.send(ctx, w, m), true
}

// send makes the attempt, records it, and acts on the outcome: health,
// disabling, events and notifications.
func (svc *Service) send(ctx context.Context, w webhooks.Webhook, m webhooks.Message) webhooks.Outcome {
	started := clock.Now(ctx)
	var result webhooks.Result
	secrets, err := w.Secrets(ctx, started)
	headers, herr := w.HeaderValues(ctx)
	switch {
	case m.Body == nil:
		result = webhooks.Result{Error: webhooks.ErrNoBody}
	case err != nil || herr != nil || w.URLUnreadable():
		// The URL is sealed as the secret is: unreadable, it is the same
		// failure.
		result = webhooks.Result{Error: webhooks.ErrSecret}
	default:
		result = svc.sender.Send(ctx, webhooks.Request{
			URL: w.URL, MessageID: m.ID, Event: m.Type, WebhookID: w.ID, Attempt: m.Attempts + 1,
			Body: []byte(*m.Body), Secrets: secrets, Headers: headers,
		}, started)
	}
	// The records outlive a cancelled request.
	ctx = context.WithoutCancel(ctx)
	at := clock.Now(ctx)
	out, err := webhooks.Finish(ctx, m, result, started, at)
	if err != nil {
		laravel.Report(ctx, err)
		return out
	}
	if out.Delivered {
		if err := webhooks.Succeeded(ctx, w.ID, at); err != nil {
			laravel.Report(ctx, err)
		}
		return out
	}
	if err := webhooks.Failed(ctx, w.ID, at); err != nil {
		laravel.Report(ctx, err)
	}
	if svc.Failed != nil {
		svc.Failed(ctx, Failure{Webhook: w.ID, Message: m.ID, Reason: result.Error, Final: out.Final})
	}
	if m.Test {
		return out
	}
	switch {
	case out.Gone:
		svc.disableWebhook(ctx, w, webhooks.ReasonGone)
	case out.Final:
		svc.failedForGood(ctx, w, result.Error, at)
	}
	return out
}

// failedForGood disables w after 72 hours without a success, and tells
// the people who may change webhooks (webhook.failing) otherwise.
func (svc *Service) failedForGood(ctx context.Context, w webhooks.Webhook, reason string, at time.Time) {
	current, err := webhooks.Find(ctx, w.ID)
	if err != nil {
		return
	}
	if at.Sub(current.FailingSince()) >= webhooks.FailingFor {
		svc.disableWebhook(ctx, current, webhooks.ReasonFailing)
		return
	}
	if !current.ShouldNotifyFailing(at) {
		return
	}
	count, err := webhooks.FailedSince(ctx, w.ID, current.FailingSince())
	if err != nil {
		laravel.Report(ctx, err)
		return
	}
	_ = notifications.Safely(ctx, notifications.WebhookFailing, func() error {
		if err := svc.notifier().WebhookFailing(ctx, w.ID, w.Name, max(count, 1), reason); err != nil {
			return err
		}
		return webhooks.NotifiedFailing(ctx, w.ID, at)
	})
}

// disableWebhook turns w off for reason (failing or gone), records it,
// and tells the people who may change webhooks.
func (svc *Service) disableWebhook(ctx context.Context, w webhooks.Webhook, reason string) {
	if w.Status == webhooks.Disabled {
		return
	}
	system := access.SystemPrincipal("Webhooks")
	if err := svc.setWebhookStatus(ctx, w, webhooks.Disabled, reason, nil, system); err != nil {
		laravel.Report(ctx, err)
		return
	}
	if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhookDisabled, Subject: access.Webhooks, SubjectID: w.ID,
		Data: map[string]any{"name": w.Name, "reason": reason}}.Actor(system)); err != nil {
		laravel.Report(ctx, err)
	}
	slog.WarnContext(ctx, "pannier: turned a webhook off", "webhook", w.ID, "reason", reason)
	if svc.Disabled != nil {
		svc.Disabled(ctx, w.ID, reason)
	}
	_ = notifications.Safely(ctx, notifications.WebhookDisabled, func() error {
		return svc.notifier().WebhookDisabled(ctx, w.ID, w.Name, reason)
	})
}

// --- Retention and restores ---------------------------------------------------

// Prune deletes the delivery log's messages past their retention and
// records webhooks.pruned, as pannier.Pannier.PruneWebhooks.
func (svc *Service) Prune(ctx context.Context) error {
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	_, err := svc.pruneWebhooks(ctx, access.SystemPrincipal("Retention"))
	return err
}

func (svc *Service) pruneWebhooks(ctx context.Context, actor access.Principal) (int, error) {
	if !webhooks.Ready(ctx) {
		return 0, nil
	}
	n, err := webhooks.Prune(ctx, clock.Now(ctx))
	if err != nil {
		return n, err
	}
	if n > 0 {
		slog.InfoContext(ctx, "pannier: pruned the webhooks' delivery log", "count", n)
		if _, err := audit.Record(ctx, audit.Event{Event: audit.WebhooksPruned, Subject: access.Webhooks, Data: map[string]any{"count": n}}.Actor(actor)); err != nil {
			return n, err
		}
	}
	return n, nil
}

// PauseAfterRestore empties the delivery log and pauses every
// webhook after a restore, so a staging copy restored from production does
// not call production's receivers (ADR 0045, section 6).
func PauseAfterRestore(ctx context.Context, at time.Time) (int, error) {
	if !webhooks.Ready(ctx) {
		return 0, nil
	}
	n, err := webhooks.AfterRestore(ctx, at)
	webhooks.Invalidate()
	return n, err
}
