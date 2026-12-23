package adminui

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Live preview in the admin (ADR 0032): the document page's preview
// column opens a token for the record, sends the form's unsaved values as
// the editor types, and frames the site. Pannier gives the admin what it
// needs in Preview; nil means no previews.
type Preview struct {
	// Collections names the collections with a preview template.
	Collections map[string]bool
	// Breakpoints are the widths the column offers, as JSON.
	Breakpoints any
	// Origins are the scheme and host of every template: the only
	// windows the admin frames and accepts messages from.
	Origins []string
	// Open issues a token for one record and returns it with the URL.
	Open func(ctx context.Context, p access.Principal, collection, id, locale string) (any, error)
	// Save keeps the form's values for the token, and returns the fields
	// whose value does not normalise yet.
	Save func(ctx context.Context, p access.Principal, token string, values map[string]any) ([]string, error)
	// Read returns the record the token names with the values laid over
	// it, shaped by opts, for a site in client mode.
	Read func(ctx context.Context, token string, opts store.ReadOptions) (store.Record, *schema.Collection, error)
	// Helper is the helper script for sites (v1.js), and Module the same
	// as an ES module (v1.mjs); Hash changes whenever they do.
	Helper, Module []byte
	Hash           string
}

// previewLimit is how many times a minute one editor may send unsaved
// values: the column sends at most about three a second while typing.
const previewLimit = 300

// previewProps are what the document page needs to show the column, or
// nil for a collection without a preview.
func (h *Handlers) previewProps(c *schema.Collection) map[string]any {
	if h.Preview == nil || !h.Preview.Collections[c.Name] {
		return nil
	}
	return map[string]any{"breakpoints": h.Preview.Breakpoints, "origins": h.Preview.Origins}
}

// openPreview answers POST /collections/{collection}/{id}/preview with a
// token for the record and the URL of its preview.
func (h *Handlers) openPreview(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || h.Preview == nil || !h.Preview.Collections[c.Name] {
		return web.Abort(http.StatusNotFound)
	}
	var in struct {
		Locale string `json:"locale"`
	}
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	link, err := h.Preview.Open(r, principal(r), c.Name, r.PathValue("id"), in.Locale)
	if err != nil {
		return h.previewFailure(r, err)
	}
	return web.JSON(link).WithHeader("Cache-Control", "no-store")
}

// previewInput is what the column sends as the editor types.
type previewInput struct {
	Token  string         `json:"token"`
	Values map[string]any `json:"values"`
	// Expand, Fields and Locale are what the site asked for in its ready
	// message; with them the answer holds the overlaid record for a site
	// in client mode.
	Expand []string `json:"expand"`
	Fields []string `json:"fields"`
	Locale string   `json:"locale"`
	Record bool     `json:"record"`
}

// savePreview answers PUT /preview: it keeps the values for the token and,
// for a site in client mode, returns the overlaid record.
func (h *Handlers) savePreview(r *web.Request) *web.Response {
	if h.Preview == nil {
		return web.Abort(http.StatusNotFound)
	}
	var in previewInput
	if err := r.BindInto(&in); err != nil || !strings.HasPrefix(in.Token, "pannier_pv1_") {
		return web.Abort(http.StatusBadRequest)
	}
	if in.Values == nil {
		in.Values = map[string]any{}
	}
	skipped, err := h.Preview.Save(r, principal(r), in.Token, in.Values)
	if err != nil {
		return h.previewFailure(r, err)
	}
	if skipped == nil {
		skipped = []string{}
	}
	out := map[string]any{"skipped": skipped}
	if in.Record {
		rec, c, err := h.Preview.Read(r, in.Token, store.ReadOptions{Expand: in.Expand, Fields: in.Fields, Locale: in.Locale})
		if err != nil {
			return h.previewFailure(r, err)
		}
		out["record"] = api.OrderedRecord(h.Store.Registry(), c, rec)
	}
	return web.JSON(out).WithHeader("Cache-Control", "no-store")
}

// previewFailure answers a preview request that failed, as JSON.
func (h *Handlers) previewFailure(r *web.Request, err error) *web.Response {
	var denied *store.DeniedError
	var invalid *store.InvalidError
	switch {
	case errors.As(err, &denied):
		return web.JSON(map[string]any{"message": h.reason(r, denied.Decision)}).WithStatus(http.StatusForbidden)
	case errors.Is(err, store.ErrNotFound):
		return web.Abort(http.StatusNotFound)
	case errors.As(err, &invalid):
		return web.JSON(map[string]any{"message": invalid.Error()}).WithStatus(http.StatusUnprocessableEntity)
	}
	return web.Fail(err)
}

// HelperScript answers GET /preview/v1.js and /preview/v1.mjs: the helper a
// site includes on its preview routes, from the binary, so it needs no
// package manager and no CDN. Any site may load it, so it is public. The
// path names the protocol (v1), not the script, which changes between
// Pannier releases: a request with ?v= set to the script's hash (as in the
// tag Pannier writes into a draft view) is cached for good, and any other
// is checked again each time against its ETag, so a browser never keeps
// running an older copy (a 304 costs no body).
func (h *Handlers) HelperScript(module bool) web.Handler {
	return func(r *web.Request) *web.Response {
		if h.Preview == nil {
			return web.Abort(http.StatusNotFound)
		}
		body := h.Preview.Helper
		if module {
			body = h.Preview.Module
		}
		etag := `"` + h.Preview.Hash + `"`
		cache := "public, no-cache"
		if v := r.URL.Query().Get("v"); v != "" && v == h.Preview.Hash {
			cache = "public, max-age=31536000, immutable"
		}
		var res *web.Response
		if h.Preview.Hash != "" && r.Header.Get("If-None-Match") == etag {
			res = web.NoContent().WithStatus(http.StatusNotModified)
		} else {
			res = web.Text(string(body)).WithHeader("Content-Type", "text/javascript; charset=utf-8")
		}
		if h.Preview.Hash != "" {
			res = res.WithHeader("ETag", etag)
		}
		return res.
			WithHeader("Cache-Control", cache).
			WithHeader("Access-Control-Allow-Origin", "*").
			WithHeader("Cross-Origin-Resource-Policy", "cross-origin")
	}
}
