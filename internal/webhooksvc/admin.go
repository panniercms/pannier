package webhooksvc

import (
	"context"
	"time"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/webhooks"
)

// Admin is the admin's Webhooks tool's service (ADR 0045, phase 2): the
// service of service.go, in the admin's types.
type Admin struct{ svc *Service }

// Admin returns the admin's service.
func (svc *Service) Admin() Admin { return Admin{svc} }

func (a Admin) List(ctx context.Context, p access.Principal) ([]webhooks.Webhook, error) {
	return a.svc.List(ctx, p)
}

func (a Admin) Get(ctx context.Context, p access.Principal, id string) (webhooks.Webhook, error) {
	return a.svc.Get(ctx, p, id)
}

func (a Admin) Create(ctx context.Context, p access.Principal, in adminui.WebhookForm) (webhooks.Webhook, string, error) {
	return a.svc.Create(ctx, p, webhookInput(in))
}

func (a Admin) Update(ctx context.Context, p access.Principal, id string, in adminui.WebhookForm) (webhooks.Webhook, error) {
	return a.svc.Update(ctx, p, id, webhookInput(in))
}

func (a Admin) Delete(ctx context.Context, p access.Principal, id string) error {
	return a.svc.Delete(ctx, p, id)
}

func (a Admin) Pause(ctx context.Context, p access.Principal, id string) (webhooks.Webhook, error) {
	return a.svc.Pause(ctx, p, id)
}

func (a Admin) Resume(ctx context.Context, p access.Principal, id string, discard bool) (webhooks.Webhook, int, error) {
	return a.svc.Resume(ctx, p, id, discard)
}

func (a Admin) Rotate(ctx context.Context, p access.Principal, id string, overlap time.Duration) (string, error) {
	return a.svc.RotateSecret(ctx, p, id, overlap)
}

func (a Admin) EndPrevious(ctx context.Context, p access.Principal, id string) error {
	return a.svc.EndPreviousSecret(ctx, p, id)
}

func (a Admin) Test(ctx context.Context, p access.Principal, id string) (adminui.WebhookResult, error) {
	r, err := a.svc.Test(ctx, p, id)
	return adminui.WebhookResult(r), err
}

func (a Admin) Redeliver(ctx context.Context, p access.Principal, messageID string) (adminui.WebhookResult, error) {
	r, err := a.svc.Redeliver(ctx, p, messageID)
	return adminui.WebhookResult(r), err
}

func (a Admin) RedeliverFailed(ctx context.Context, p access.Principal, id string, since, until time.Time) (int, error) {
	return a.svc.RedeliverFailed(ctx, p, id, since, until)
}

func (a Admin) Messages(ctx context.Context, p access.Principal, q webhooks.Query) (webhooks.Page, error) {
	return a.svc.Messages(ctx, p, q)
}

func (a Admin) Message(ctx context.Context, p access.Principal, id string) (webhooks.Message, []webhooks.Attempt, error) {
	return a.svc.Message(ctx, p, id)
}

func (a Admin) Setup(ctx context.Context) adminui.WebhookSetup {
	overlaps := make([]int, 0, len(a.svc.RotationOverlaps))
	for _, o := range a.svc.RotationOverlaps {
		overlaps = append(overlaps, int(o/time.Hour))
	}
	return adminui.WebhookSetup{
		Events: a.svc.Events, Families: a.svc.Families, AllowPrivate: a.svc.sender.AllowPrivate,
		Queued: queuedWorker(ctx), Overlaps: overlaps,
	}
}

func webhookInput(in adminui.WebhookForm) Input {
	out := Input{
		Name: in.Name, URL: in.URL, Events: in.Events, Collections: in.Collections, Locales: in.Locales, ReadsAs: in.ReadsAs,
		IncludeRecord: in.IncludeRecord, IncludeDrafts: in.IncludeDrafts, IncludeValues: in.IncludeValues, Concurrency: in.Concurrency,
	}
	if in.Headers != nil {
		out.Headers = make([]Header, 0, len(in.Headers))
		for _, h := range in.Headers {
			out.Headers = append(out.Headers, Header(h))
		}
	}
	return out
}

// SystemItems are the System page's Webhooks card (ADR 0045, section 7):
// how many are on, how they are sent, the backlog, and the environment's
// settings. Never a URL's secrets or a header.
func (svc *Service) SystemItems(ctx context.Context) []adminui.SystemItem {
	env := func(variable string) adminui.SystemSource {
		if svc.Env != nil {
			if _, ok := svc.Env.Lookup(variable); ok {
				return adminui.SystemSource{Kind: adminui.SourceEnv, Name: variable}
			}
		}
		return adminui.SystemSource{Kind: adminui.SourceDefault}
	}
	db := adminui.SystemSource{Kind: adminui.SourceDatabase}
	var on, total, backlog int
	if webhooks.Ready(ctx) {
		if list, err := webhooks.List(ctx); err == nil {
			total = len(list)
			for _, w := range list {
				if w.Status == webhooks.Enabled {
					on++
				}
			}
		}
		backlog, _, _ = webhooks.Backlog(ctx)
	}
	sending := "task"
	if queuedWorker(ctx) {
		sending = "worker"
	}
	proxy := ""
	if svc.sender.Proxy != nil {
		proxy = svc.sender.Proxy.Redacted()
	}
	cfg := svc.Config
	return []adminui.SystemItem{
		{ID: "webhooksOn", Value: []int{on, total}, Format: "ratio", Source: db},
		{ID: "webhooksSending", Value: sending, Format: "webhookSending", Source: adminui.SystemSource{Kind: adminui.SourceCode, Name: "config.Queue.Default"}},
		{ID: "webhooksBacklog", Value: backlog, Source: db},
		{ID: "webhooksPrivateHosts", Value: svc.sender.AllowPrivate, Format: "flag", Source: env("PANNIER_WEBHOOKS_PRIVATE_HOSTS")},
		{ID: "webhooksProxy", Value: nilIfEmpty(proxy), Source: env("PANNIER_WEBHOOKS_PROXY")},
		{ID: "webhooksTimeout", Value: int(cfg.Timeout / time.Second), Source: adminui.Configured(svc.Config.TimeoutSet, "Webhooks.Timeout")},
		{ID: "webhooksRetention", Value: int(cfg.LogRetention / (24 * time.Hour)), Source: adminui.Configured(svc.Config.LogRetentionSet, "Webhooks.LogRetention")},
	}
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
