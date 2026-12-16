package adminui

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// contentSecurity sets the admin's Content-Security-Policy on every admin
// response (docs/security/csp.md). Each response gets a fresh nonce, which
// the root view, Laravel Go's error pages, Inertia and the rich text editor
// put on the only scripts and style elements the admin writes; nothing
// else may run or style the page, so markup that slips into a page cannot
// run a script or load one from elsewhere. It also sends Referrer-Policy:
// same-origin, so the admin's URLs, which name records, forms, webhooks
// and filters, never reach another site in a Referer, not even as an
// origin.
//
// It runs outside Inertia's middleware, so the nonce is in the request's
// context when the root view and error pages are drawn.
type contentSecurity struct{ h *Handlers }

func (m contentSecurity) Handle(r *web.Request, next web.Next) *web.Response {
	nonce := rand.Text()
	res := next(r.WithContext(vite.WithCSPNonce(r.Context(), nonce)))
	if res == nil {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	if res.Header.Get("Content-Security-Policy") == "" {
		p := m.h.policy(r, r.IsSecure(), nonce)
		if to := m.h.CSPReports; to != "" {
			// report-to for browsers with the Reporting API, report-uri
			// for the others; a browser that knows report-to ignores
			// report-uri.
			p += "; report-uri " + to + "; report-to " + CSPReportGroup
			res.Header.Set("Reporting-Endpoints", CSPReportGroup+`="`+to+`"`)
		}
		res.Header.Set("Content-Security-Policy", p)
	}
	if res.Header.Get("Referrer-Policy") == "" {
		res.Header.Set("Referrer-Policy", "same-origin")
	}
	return res
}

// policy is the admin's Content-Security-Policy for one response; secure
// is whether the request came over HTTPS.
//
// Scripts and style elements need the nonce; style attributes are not
// allowed either, as React sets styles through the CSSOM, which the policy
// does not govern. Images may also be data: URLs (Tailwind's) and blob:
// URLs (files picked for upload), and come from the media disk's origin
// when it is not the admin's (S3, a CDN). The admin frames only itself and
// the preview origins (ADR 0032), and nobody else may frame it. With
// PANNIER_ADMIN_DEV_URL set (make dev-admin), the Vite dev server may serve
// scripts, styles, fonts and images, and its hot reload may connect over a
// WebSocket; nothing else is relaxed.
func (h *Handlers) policy(ctx context.Context, secure bool, nonce string) string {
	self := "'self'"
	dev, devSocket := devOrigins(h.DevURL)
	frames := []string{self}
	if h.Preview != nil {
		frames = append(frames, h.Preview.Origins...)
	}
	media := h.mediaOrigins(ctx)
	images := append([]string{self, "data:", "blob:", dev}, media...)
	sounds := append([]string{self, "blob:"}, media...)
	directives := [][]string{
		{"default-src", self},
		{"script-src", self, "'nonce-" + nonce + "'", dev},
		{"style-src", self, "'nonce-" + nonce + "'", dev},
		append([]string{"img-src"}, images...),
		append([]string{"media-src"}, sounds...),
		{"font-src", self, dev},
		{"connect-src", self, dev, devSocket},
		append([]string{"frame-src"}, frames...),
		{"worker-src", "'none'"},
		{"manifest-src", "'none'"},
		{"form-action", self},
		{"frame-ancestors", self},
		{"object-src", "'none'"},
		{"base-uri", self},
	}
	if secure {
		directives = append(directives, []string{"upgrade-insecure-requests"})
	}
	var b strings.Builder
	for i, d := range directives {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(d[0])
		for _, src := range d[1:] {
			if src != "" {
				b.WriteString(" " + src)
			}
		}
	}
	return b.String()
}

// devOrigins returns the Vite dev server's origin and the origin of its
// hot reload WebSocket, or two empty strings without one.
func devOrigins(devURL string) (origin, socket string) {
	u, err := url.Parse(devURL)
	if devURL == "" || err != nil || u.Host == "" {
		return "", ""
	}
	ws := "ws"
	if u.Scheme == "https" {
		ws = "wss"
	}
	return u.Scheme + "://" + u.Host, ws + "://" + u.Host
}

// mediaProbe is the path whose URL tells which origin the media disk
// serves files from.
const mediaProbe = "media/csp-probe.jpg"

// mediaOrigins returns the origins the media disk serves files from, once
// asked during the first admin request: on S3 or a CDN, the bucket's or
// the CDN's; on a public local disk, the admin's own. A disk without
// public URLs adds none.
func (h *Handlers) mediaOrigins(ctx context.Context) []string {
	h.mediaOriginsOnce.Do(func() {
		if h.MediaURL == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		link, err := h.MediaURL(ctx, mediaProbe)
		if err != nil {
			return
		}
		if u, err := url.Parse(link); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
			h.mediaOriginList = []string{u.Scheme + "://" + u.Host}
		}
	})
	return h.mediaOriginList
}

// mediaState is what mediaOrigins keeps between requests.
type mediaState struct {
	mediaOriginsOnce sync.Once
	mediaOriginList  []string
}
