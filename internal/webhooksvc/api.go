package webhooksvc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/webhooks"
)

// API serves /api/v1/webhooks (ADR 0045, phase 4) with the service
// the admin uses: the same permission checks, validation, versions and
// audit events. The API reached it only for a token whose scopes name
// @webhooks (api.webhookScope).
type API struct{ svc *Service }

// API returns the REST API's service.
func (svc *Service) API() API { return API{svc} }

var _ api.Webhooks = API{}

// maxWebhookBody is the largest request body a webhook's settings take.
const maxWebhookBody = 64 << 10

func (a API) List(r *web.Request, p access.Principal) *web.Response {
	list, err := a.svc.List(r, p)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(map[string]any{"data": list})
}

func (a API) Show(r *web.Request, p access.Principal, id string) *web.Response {
	w, err := a.svc.Get(r, p, id)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(map[string]any{"data": w})
}

func (a API) Create(r *web.Request, p access.Principal) *web.Response {
	in, res := readWebhookInput(r)
	if res != nil {
		return res
	}
	w, secret, err := a.svc.Create(r, p, in)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(map[string]any{"data": w, "secret": secret}).WithStatus(http.StatusCreated)
}

func (a API) Update(r *web.Request, p access.Principal, id string) *web.Response {
	in, res := readWebhookInput(r)
	if res != nil {
		return res
	}
	w, err := a.svc.Update(r, p, id, in)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(map[string]any{"data": w})
}

func (a API) Delete(r *web.Request, p access.Principal, id string) *web.Response {
	if err := a.svc.Delete(r, p, id); err != nil {
		return api.Fail(err)
	}
	return web.NoContent().WithStatus(http.StatusNoContent)
}

func (a API) Rotate(r *web.Request, p access.Principal, id string) *web.Response {
	var in struct {
		OverlapHours *int `json:"overlap_hours"`
	}
	if res := decodeStrict(r, &in, "A rotation takes overlap_hours: 0, 1, 24 or 168."); res != nil {
		return res
	}
	overlap := a.svc.DefaultRotationOverlap
	if in.OverlapHours != nil {
		overlap = time.Duration(*in.OverlapHours) * time.Hour
	}
	secret, err := a.svc.RotateSecret(r, p, id, overlap)
	if err != nil {
		return api.Fail(err)
	}
	w, err := a.svc.Get(r, p, id)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(map[string]any{"data": w, "secret": secret})
}

func (a API) Messages(r *web.Request, p access.Principal, id string) *web.Response {
	if _, err := a.svc.Get(r, p, id); err != nil {
		return api.Fail(err)
	}
	values := r.URL.Query()
	q := webhooks.Query{WebhookID: id, Type: values.Get("type"), Limit: 25}
	if s := values.Get("status"); s != "" {
		q.Status = strings.Split(s, ",")
	}
	if n, err := strconv.Atoi(values.Get("limit")); err == nil && n > 0 {
		q.Limit = min(n, 100)
	}
	if n, err := strconv.Atoi(values.Get("offset")); err == nil && n > 0 {
		q.Offset = n
	}
	for key, dst := range map[string]*time.Time{"since": &q.Since, "until": &q.Until} {
		if v := values.Get(key); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return web.Invalid(key, "Give a time such as 2026-12-11T10:00:00Z.")
			}
			*dst = t
		}
	}
	page, err := a.svc.Messages(r, p, q)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(page)
}

// readWebhookInput reads a webhook's settings, refusing keys it does not
// take.
func readWebhookInput(r *web.Request) (Input, *web.Response) {
	var in Input
	res := decodeStrict(r, &in, "A webhook takes name, url, events, collections, locales, reads_as, include_record, include_drafts, include_values, concurrency and headers.")
	return in, res
}

// decodeStrict decodes the body into dst, or answers why it cannot.
func decodeStrict(r *web.Request, dst any, shape string) *web.Response {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil || len(raw) > maxWebhookBody {
		return web.JSON(map[string]any{"message": "The request body is too large."}).WithStatus(http.StatusRequestEntityTooLarge)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || errors.Is(err, io.ErrUnexpectedEOF) {
			return web.JSON(map[string]any{"message": "The request body must be a JSON object."}).WithStatus(http.StatusBadRequest)
		}
		return web.Invalid("body", shape)
	}
	return nil
}
