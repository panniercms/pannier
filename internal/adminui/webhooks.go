package adminui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/webhooks"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The Webhooks tool (ADR 0045, phase 2): Settings → Webhooks lists the
// webhooks with their state, last delivery and failures; each opens on two
// tabs, Settings (the form, the secret, pause and resume, Send test) and
// Deliveries (the log with filters and Redeliver). Reading needs read on
// @webhooks, every change update. A new or rotated secret is flashed once,
// like an API token, and never sent again.

// Webhooks is what the tool needs of the pannier package.
type Webhooks interface {
	List(ctx context.Context, p access.Principal) ([]webhooks.Webhook, error)
	Get(ctx context.Context, p access.Principal, id string) (webhooks.Webhook, error)
	Create(ctx context.Context, p access.Principal, in WebhookForm) (webhooks.Webhook, string, error)
	Update(ctx context.Context, p access.Principal, id string, in WebhookForm) (webhooks.Webhook, error)
	Delete(ctx context.Context, p access.Principal, id string) error
	Pause(ctx context.Context, p access.Principal, id string) (webhooks.Webhook, error)
	Resume(ctx context.Context, p access.Principal, id string, discard bool) (webhooks.Webhook, int, error)
	Rotate(ctx context.Context, p access.Principal, id string, overlap time.Duration) (string, error)
	EndPrevious(ctx context.Context, p access.Principal, id string) error
	Test(ctx context.Context, p access.Principal, id string) (WebhookResult, error)
	Redeliver(ctx context.Context, p access.Principal, messageID string) (WebhookResult, error)
	RedeliverFailed(ctx context.Context, p access.Principal, id string, since, until time.Time) (int, error)
	Messages(ctx context.Context, p access.Principal, q webhooks.Query) (webhooks.Page, error)
	Message(ctx context.Context, p access.Principal, id string) (webhooks.Message, []webhooks.Attempt, error)
	// Setup says what the form offers: the events and families, whether
	// private hosts are allowed, whether a worker sends at once.
	Setup(ctx context.Context) WebhookSetup
}

// WebhookForm is the webhook's form, as the pannier package's WebhookInput.
type WebhookForm struct {
	Name          string          `json:"name"`
	URL           string          `json:"url"`
	Events        []string        `json:"events"`
	Collections   []string        `json:"collections"`
	Locales       []string        `json:"locales"`
	ReadsAs       string          `json:"reads_as"`
	IncludeRecord bool            `json:"include_record"`
	IncludeDrafts bool            `json:"include_drafts"`
	IncludeValues bool            `json:"include_values"`
	Concurrency   int             `json:"concurrency"`
	Headers       []WebhookHeader `json:"headers"`
}

// WebhookHeader is a custom header; an empty value keeps the saved one.
type WebhookHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// WebhookResult is how Send test or Redeliver went.
type WebhookResult struct {
	MessageID  string `json:"messageId"`
	Delivered  bool   `json:"delivered"`
	Status     int    `json:"status"`
	Error      string `json:"error"`
	Detail     string `json:"detail"`
	DurationMS int    `json:"durationMs"`
	Response   string `json:"response"`
}

// WebhookSetup is what the form offers.
type WebhookSetup struct {
	Events       []string
	Families     []string
	AllowPrivate bool
	// Queued says a worker sends at once; otherwise the every-minute task
	// sends, up to a minute late.
	Queued bool
	// Overlaps are the rotation's choices, in hours.
	Overlaps []int
}

// webhookSecretFlash holds a new secret for the next page only.
const webhookSecretFlash = "pannier.webhookSecret"

const webhookLogPerPage = 50

func (h *Handlers) webhooksAvailable() bool { return h.Webhooks != nil }

// webhookRow is a webhook as the list and the form show it. The URL is
// whole only for someone who may change webhooks (the service masks it
// for others); lists and headings show urlMasked, scheme and host only.
func webhookRow(w webhooks.Webhook, counts webhooks.Counts) map[string]any {
	return map[string]any{
		"id": w.ID, "name": w.Name, "url": w.URL, "urlMasked": w.MaskedURL, "status": w.Status, "reason": w.Reason, "reasonData": w.ReasonData,
		"events": w.Events, "collections": w.Collections, "locales": w.Locales, "readsAs": w.ReadsAs,
		"includeRecord": w.IncludeRecord, "includeDrafts": w.IncludeDrafts, "includeValues": w.IncludeValues, "concurrency": w.Concurrency,
		"headers": w.Headers, "secretSetAt": w.SecretSetAt, "previousUntil": w.PreviousUntil,
		"lastSuccessAt": w.LastSuccessAt, "lastFailureAt": w.LastFailureAt, "createdAt": w.CreatedAt,
		"pending": counts.Pending, "failed": counts.Failed, "declared": w.Declared,
	}
}

// webhookFormProps are the choices of the form: events, collections,
// locales and the roles the person may choose.
func (h *Handlers) webhookFormProps(r *web.Request) inertia.Props {
	setup := h.Webhooks.Setup(r)
	lb := h.labels(r)
	collections := []map[string]any{}
	for _, c := range h.Store.Registry().Collections() {
		collections = append(collections, map[string]any{"name": c.Name, "label": lb.plural(c), "drafts": c.Drafts})
	}
	locales := []map[string]any{}
	for _, l := range h.Store.Registry().Locales() {
		locales = append(locales, map[string]any{"code": l.Code, "label": l.Label})
	}
	roles := []map[string]any{}
	if list, err := accounts.ListRoles(r); err == nil {
		mine := principal(r).Role
		var own access.RoleDef
		for _, role := range list {
			if access.Role(role.Name) == mine {
				own = role.Def()
			}
		}
		for _, role := range list {
			def := role.Def()
			roles = append(roles, map[string]any{
				"name": role.Name, "label": def.Label,
				// A person may choose only a role their own covers.
				"allowed": access.Role(role.Name) == access.Public || own.Covers(def),
			})
		}
	}
	overlaps := setup.Overlaps
	if overlaps == nil {
		overlaps = []int{}
	}
	return inertia.Props{
		"events": setup.Events, "families": setup.Families, "collections": collections, "locales": locales, "roles": roles,
		"allowPrivate": setup.AllowPrivate, "queued": setup.Queued, "overlaps": overlaps,
	}
}

// webhooksPage lists the webhooks.
func (h *Handlers) webhooksPage(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, access.Webhooks); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	list, err := h.Webhooks.List(r, p)
	if err != nil {
		return h.fail(r, err)
	}
	counts := map[string]webhooks.Counts{}
	if webhooks.Ready(r) {
		if counts, err = webhooks.CountsOf(r, time.Now().Add(-24*time.Hour)); err != nil {
			return h.fail(r, err)
		}
	}
	rows := make([]map[string]any, 0, len(list))
	for _, w := range list {
		rows = append(rows, webhookRow(w, counts[w.ID]))
	}
	props := h.webhookFormProps(r)
	props["webhooks"] = rows
	props["can"] = map[string]any{"update": h.decision(r, h.Store.Can(r, p, access.Update, access.Webhooks))}
	return inertia.Render("Webhooks", props)
}

// webhookPage is one webhook's Settings tab, or its Deliveries tab.
func (h *Handlers) webhookPage(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, access.Webhooks); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	w, err := h.Webhooks.Get(r, p, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	counts, err := webhooks.CountsOf(r, time.Now().Add(-24*time.Hour))
	if err != nil {
		return h.fail(r, err)
	}
	props := h.webhookFormProps(r)
	props["webhook"] = webhookRow(w, counts[w.ID])
	props["can"] = map[string]any{"update": h.decision(r, h.Store.Can(r, p, access.Update, access.Webhooks))}
	secret, _ := r.Session().Get(webhookSecretFlash).(string)
	props["secret"] = secret
	tab := "settings"
	if r.PathValue("tab") == "deliveries" {
		tab = "deliveries"
		if err := h.webhookLog(r, p, w.ID, props); err != nil {
			return h.fail(r, err)
		}
	}
	props["tab"] = tab
	return inertia.Render("Webhook", props)
}

// webhookLog adds the Deliveries tab's page of the log to props, with
// filters kept in the URL.
func (h *Handlers) webhookLog(r *web.Request, p access.Principal, id string, props inertia.Props) error {
	q := r.URL.Query()
	query := webhooks.Query{WebhookID: id, Type: q.Get("type"), Limit: webhookLogPerPage}
	filters := map[string]any{"status": "", "type": query.Type, "since": "", "until": ""}
	if s := q.Get("status"); slices.Contains(webhooks.Statuses, s) {
		query.Status, filters["status"] = []string{s}, s
	}
	if t, err := time.Parse(time.DateOnly, q.Get("since")); err == nil {
		query.Since, filters["since"] = t, q.Get("since")
	}
	if t, err := time.Parse(time.DateOnly, q.Get("until")); err == nil {
		query.Until, filters["until"] = t.AddDate(0, 0, 1), q.Get("until")
	}
	page := max(1, atoi(q.Get("page")))
	query.Offset = (page - 1) * webhookLogPerPage
	result, err := h.Webhooks.Messages(r, p, query)
	if err != nil {
		return err
	}
	types, err := webhooks.Types(r, id)
	if err != nil {
		return err
	}
	rows := make([]map[string]any, 0, len(result.Items))
	for _, m := range result.Items {
		rows = append(rows, map[string]any{
			"id": m.ID, "type": m.Type, "subject": m.Subject, "subjectId": m.SubjectID, "status": m.Status, "attempts": m.Attempts,
			"lastError": m.LastError, "lastStatus": m.LastStatus, "createdAt": m.CreatedAt, "deliveredAt": m.DeliveredAt,
			"nextAttemptAt": m.NextAttemptAt, "test": m.Test, "redeliverable": m.Body != nil && m.Status != webhooks.Pending,
		})
	}
	var opened any
	if open := q.Get("message"); open != "" {
		m, attempts, err := h.Webhooks.Message(r, p, open)
		if err == nil && m.WebhookID == id {
			body := ""
			if m.Body != nil {
				body = *m.Body
			}
			opened = map[string]any{"id": m.ID, "type": m.Type, "status": m.Status, "body": body, "withheld": m.Withheld, "attempts": attempts,
				"redeliverable": m.Body != nil && m.Status != webhooks.Pending, "createdAt": m.CreatedAt}
		}
	}
	props["log"] = map[string]any{
		"rows": rows, "total": result.Total, "page": page, "perPage": webhookLogPerPage, "filters": filters,
		"statuses": webhooks.Statuses, "types": nonNil(types), "opened": opened,
	}
	return nil
}

func (h *Handlers) webhookURL(id string) string {
	return h.Path + "/webhooks/" + url.PathEscape(id)
}

func (h *Handlers) storeWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[WebhookForm](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	w, secret, err := h.Webhooks.Create(r, principal(r), in)
	if err != nil {
		return h.fail(r, err)
	}
	r.Session().Flash(webhookSecretFlash, secret)
	h.flash(r, i18n.M("server.webhooks.created", "webhook", w.Name))
	return web.Redirect(h.webhookURL(w.ID))
}

func (h *Handlers) updateWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[WebhookForm](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	w, err := h.Webhooks.Update(r, principal(r), r.PathValue("id"), in)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.webhooks.saved", "webhook", w.Name))
	return web.Redirect(h.webhookURL(w.ID))
}

func (h *Handlers) destroyWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.Webhooks.Delete(r, principal(r), r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.webhooks.deleted"))
	return web.Redirect(h.Path + "/webhooks")
}

func (h *Handlers) pauseWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	w, err := h.Webhooks.Pause(r, principal(r), r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.webhooks.paused", "webhook", w.Name))
	return web.Back()
}

func (h *Handlers) resumeWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[struct {
		Discard bool `json:"discard"`
	}](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	w, n, err := h.Webhooks.Resume(r, principal(r), r.PathValue("id"), in.Discard)
	if err != nil {
		return h.fail(r, err)
	}
	if in.Discard {
		h.flash(r, i18n.M("server.webhooks.resumedDiscarded", "webhook", w.Name, "count", n))
	} else {
		h.flash(r, i18n.M("server.webhooks.resumed", "webhook", w.Name))
	}
	return web.Back()
}

func (h *Handlers) rotateWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[struct {
		Hours int `json:"overlap_hours"`
	}](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	secret, err := h.Webhooks.Rotate(r, principal(r), r.PathValue("id"), time.Duration(in.Hours)*time.Hour)
	if err != nil {
		return h.fail(r, err)
	}
	r.Session().Flash(webhookSecretFlash, secret)
	h.flash(r, i18n.M("server.webhooks.rotated"))
	return web.Redirect(h.webhookURL(r.PathValue("id")))
}

func (h *Handlers) endPreviousSecret(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.Webhooks.EndPrevious(r, principal(r), r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.webhooks.previousEnded"))
	return web.Back()
}

// testWebhook is Send test: it answers with the attempt as JSON, which the
// dialog shows.
func (h *Handlers) testWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	res, err := h.Webhooks.Test(r, principal(r), r.PathValue("id"))
	if err != nil {
		return h.webhookJSONFail(r, err)
	}
	return web.JSON(h.webhookResult(r, res))
}

// redeliverWebhook is Redeliver on a message: JSON, as Send test.
func (h *Handlers) redeliverWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	res, err := h.Webhooks.Redeliver(r, principal(r), r.PathValue("message"))
	if err != nil {
		return h.webhookJSONFail(r, err)
	}
	return web.JSON(h.webhookResult(r, res))
}

// redeliverFailedWebhook queues again the failed messages in a range.
func (h *Handlers) redeliverFailedWebhook(r *web.Request) *web.Response {
	if !h.webhooksAvailable() {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[struct {
		Since string `json:"since"`
		Until string `json:"until"`
	}](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	var since, until time.Time
	if t, err := time.Parse(time.DateOnly, in.Since); err == nil {
		since = t
	}
	if t, err := time.Parse(time.DateOnly, in.Until); err == nil {
		until = t.AddDate(0, 0, 1)
	}
	n, err := h.Webhooks.RedeliverFailed(r, principal(r), r.PathValue("id"), since, until)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.webhooks.redeliveredMany", "count", n))
	return web.Back()
}

// webhookResult is a result with its failure as a sentence in the
// reader's language.
func (h *Handlers) webhookResult(r *web.Request, res WebhookResult) map[string]any {
	reason := ""
	if res.Error != "" {
		reason = h.text(r, i18n.M("server.webhooks.reason."+webhookReason(res.Error)))
	}
	return map[string]any{
		"messageId": res.MessageID, "delivered": res.Delivered, "status": res.Status, "error": res.Error,
		"reason": reason, "detail": res.Detail, "durationMs": res.DurationMS, "response": res.Response,
		"queued": res.Status == 0 && res.Error == "" && !res.Delivered,
	}
}

// webhookReason is a failure code with a sentence, or "other".
func webhookReason(code string) string {
	switch code {
	case webhooks.ErrTimeout, webhooks.ErrRefused, webhooks.ErrDNS, webhooks.ErrTLS, webhooks.ErrRedirect, webhooks.Err4xx,
		webhooks.Err5xx, webhooks.ErrTooLarge, webhooks.ErrBlocked, webhooks.ErrSecret, webhooks.ErrNoBody:
		return code
	}
	return "other"
}

// webhookJSONFail answers a JSON request's refusal or conflict with its
// message.
func (h *Handlers) webhookJSONFail(r *web.Request, err error) *web.Response {
	msg, status := h.failText(r, err)
	if status == 0 {
		return h.fail(r, err)
	}
	return web.JSON(map[string]any{"message": msg}).WithStatus(status)
}

// webhookWarning is what the home page says while a webhook is off, to
// people who may read the Webhooks tool: nil when none is.
func (h *Handlers) webhookWarning(r *web.Request) any {
	if !h.webhooksAvailable() || !webhooks.Ready(r) || !h.Store.Can(r, principal(r), access.Read, access.Webhooks).Allowed {
		return nil
	}
	list, err := h.Webhooks.List(r, principal(r))
	if err != nil {
		return nil
	}
	var off []map[string]any
	for _, w := range list {
		if w.Status == webhooks.Disabled || (w.Status == webhooks.Paused && w.Reason != webhooks.ReasonManual) {
			off = append(off, map[string]any{"id": w.ID, "name": w.Name, "status": w.Status, "reason": w.Reason, "href": h.webhookURL(w.ID)})
		}
	}
	if len(off) == 0 {
		return nil
	}
	return map[string]any{"webhooks": off, "href": h.Path + "/webhooks"}
}

// failText is a refusal, conflict, validation error or missing row as a
// sentence and a status, or a zero status for any other error.
func (h *Handlers) failText(r *web.Request, err error) (string, int) {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
	)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusText(http.StatusNotFound), http.StatusNotFound
	case errors.As(err, &denied):
		return h.reason(r, denied.Decision), http.StatusForbidden
	case errors.As(err, &conflict):
		return h.conflictText(r, conflict), http.StatusConflict
	case errors.As(err, &invalid):
		for _, messages := range h.fieldErrors(r, invalid).All() {
			if len(messages) > 0 {
				return messages[0], http.StatusUnprocessableEntity
			}
		}
		return http.StatusText(http.StatusUnprocessableEntity), http.StatusUnprocessableEntity
	}
	return "", 0
}
