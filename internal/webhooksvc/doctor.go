package webhooksvc

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/config"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/netguard"
	"github.com/panniercms/pannier/internal/webhooks"
)

// Doctor is pannier:doctor's look at webhooks (ADR 0045, section 7):
// private hosts in production, http:// URLs, the sync queue, a backlog,
// webhooks that are off, secrets that need pannier:reencrypt, a role that
// no longer exists or reads nothing the webhook subscribes to; with
// --network, whether each URL resolves to a public address and answers
// TLS.
func (svc *Service) Doctor(e *doctor.Env) []doctor.Result {
	if svc == nil || e.DB == nil || !webhooks.Ready(e.Ctx) {
		return nil
	}
	var results []doctor.Result
	production := e.Config != nil && e.Config.App.Env == config.Production
	if svc.sender.AllowPrivate && production {
		results = append(results, doctor.Warn("webhooks", "PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow in production: webhooks may call private and local addresses, and http:// URLs",
			"unset PANNIER_WEBHOOKS_PRIVATE_HOSTS; it is for local development"))
	}
	list, err := webhooks.List(e.Ctx)
	if err != nil {
		return append(results, doctor.Fail("webhooks", "the webhooks could not be read: "+err.Error(), "run `"+brand.Slug+":migrate`"))
	}
	// Webhooks declared in code that have no row yet (ADR 0045, phase 4).
	if missing, err := svc.missingDeclared(e.Ctx); err == nil && len(missing) > 0 {
		results = append(results, doctor.Fail("webhooks", "declared in code but not in the database: "+strings.Join(missing, ", "),
			"run `"+brand.Slug+":migrate`, which adds them or says why it cannot"))
	}
	if len(list) == 0 {
		return append(results, doctor.OK("webhooks", "none set up"))
	}
	enabled := 0
	for _, w := range list {
		if w.Status == webhooks.Enabled {
			enabled++
		}
	}
	results = append(results, doctor.OK("webhooks", "%d, %d on", len(list), enabled))
	if enabled > 0 && !queuedWorker(e.Ctx) {
		results = append(results, doctor.Warn("webhooks", "the queue connection is sync, so webhooks go out from the every-minute task, up to a minute late",
			"run a queue worker (QUEUE_CONNECTION=database and "+brand.Slug+" queue:work) to send them at once"))
	}
	if n, oldest, err := webhooks.Backlog(e.Ctx); err == nil && (n > 1000 || (!oldest.IsZero() && clock.Now(e.Ctx).Sub(oldest) > time.Hour)) {
		results = append(results, doctor.Warn("webhooks", fmt.Sprintf("%s waiting, the oldest since %s", cli.Counted(n, "message", "messages"), oldest.Format(time.RFC3339)),
			"check that the scheduler runs ("+brand.Slug+" schedule:work) and that the receivers answer"))
	}
	policy, perr := accounts.LoadPolicy(e.Ctx)
	for _, w := range list {
		name := fmt.Sprintf("webhook %q", w.Name)
		switch w.Status {
		case webhooks.Disabled:
			results = append(results, doctor.Warn(name, "turned off ("+w.Reason+")", "check the receiver, then resume it in Settings → Webhooks"))
		case webhooks.Paused:
			results = append(results, doctor.Warn(name, "paused ("+w.Reason+")", "check the URL, then resume it in Settings → Webhooks"))
		}
		if strings.HasPrefix(w.URL, "http://") {
			results = append(results, doctor.Warn(name, "sends over http://, which anyone on the way can read", "use an https:// URL"))
		}
		switch {
		case w.URLUnreadable():
			results = append(results, doctor.Fail(name, "its URL cannot be read with APP_KEY or APP_PREVIOUS_KEYS, so nothing is sent", "enter its URL again, rotate its secret and enter its headers again"))
		case w.KeyState(e.Ctx) == "previous_key":
			results = append(results, doctor.Warn(name, "its URL, secret or headers are readable only with a key of APP_PREVIOUS_KEYS", "run `"+brand.Slug+":reencrypt`"))
		case w.KeyState(e.Ctx) == "unreadable":
			results = append(results, doctor.Fail(name, "its secret or headers cannot be read with APP_KEY or APP_PREVIOUS_KEYS", "rotate its secret and enter its headers again"))
		}
		if perr == nil && access.Role(w.ReadsAs) != access.Public {
			if _, found := policy.Role(access.Role(w.ReadsAs)); !found {
				results = append(results, doctor.Fail(name, "reads as the role "+w.ReadsAs+", which no longer exists, so it receives nothing", "choose another role for it"))
				continue
			}
		}
		if !svc.webhookReadsAnything(e.Ctx, w) {
			results = append(results, doctor.Warn(name, "its role, "+w.ReadsAs+", can read nothing it subscribes to, so it receives nothing", "choose a role that may read those collections, or change its events"))
		}
		if e.Network && !w.URLUnreadable() {
			results = append(results, probeWebhook(e.Ctx, name, w.URL, svc.sender.AllowPrivate))
		}
	}
	return results
}

// webhookReadsAnything reports whether w's role may read a collection or
// the media library it subscribes to.
func (svc *Service) webhookReadsAnything(ctx context.Context, w webhooks.Webhook) bool {
	p := webhookPrincipal(w)
	wants := func(family string) bool {
		for _, e := range w.Events {
			if strings.HasPrefix(e, family) {
				return true
			}
		}
		return false
	}
	if wants("media.") && svc.Store.Can(ctx, p, access.Read, access.Media).Allowed {
		return true
	}
	if !wants("record.") && !wants("schedule.") {
		return false
	}
	for _, c := range svc.Store.Registry().Collections() {
		if len(w.Collections) > 0 && !slices.Contains(w.Collections, c.Name) {
			continue
		}
		if svc.Store.Can(ctx, p, access.Read, c.Name).Allowed {
			return true
		}
	}
	return false
}

// probeWebhook resolves a webhook's host, says whether its addresses are
// public, and makes a TLS handshake: pannier:doctor --network.
func probeWebhook(ctx context.Context, name, raw string, allowPrivate bool) doctor.Result {
	u, err := url.Parse(raw)
	if err != nil {
		return doctor.Fail(name, "its URL cannot be read", "enter it again")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil {
		return doctor.Warn(name, u.Hostname()+" does not resolve", "check the host name")
	}
	for _, a := range addrs {
		if e := netguard.Check(a, allowPrivate); e != nil {
			return doctor.Fail(name, u.Hostname()+" resolves to "+e.Error(), "use a public address")
		}
	}
	if u.Scheme != "https" {
		return doctor.OK(name, "%s resolves to a public address", u.Hostname())
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second, Control: netguard.Control(allowPrivate)}, Config: &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return doctor.Warn(name, u.Hostname()+" did not complete a TLS handshake: "+err.Error(), "check the receiver's certificate")
	}
	_ = conn.Close()
	return doctor.OK(name, "%s is public and answers TLS", u.Hostname())
}
