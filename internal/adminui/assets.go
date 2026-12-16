package adminui

import (
	"context"
	"fmt"
	"html/template"
	"strings"

	"go.laravel.com/vite"

	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/internal/brand"
)

// viewFuncs returns the template functions the admin's root view uses.
//
// In production the page loads the assets embedded in the binary from
// /vendor/pannier/. When PANNIER_ADMIN_DEV_URL points at a running Vite dev
// server (make dev-admin), it loads the source from there with hot reload.
func viewFuncs(devURL string) func(ctx context.Context) template.FuncMap {
	return func(ctx context.Context) template.FuncMap {
		return template.FuncMap{
			"pannierName":        func() string { return brand.Name },
			"pannierAdminAssets": func() template.HTML { return assetTags(devURL, vite.CSPNonce(ctx)) },
		}
	}
}

// assetTags writes the tags that load the admin. When the application sets
// a Content Security Policy nonce (see Laravel Go's Vite docs), every script
// carries it.
func assetTags(devURL, nonce string) template.HTML {
	n := ""
	if nonce != "" {
		n = fmt.Sprintf(` nonce="%s"`, template.HTMLEscapeString(nonce))
	}
	if devURL != "" {
		// Vite serves the admin under the same base as the built assets.
		dev := template.HTMLEscapeString(strings.TrimSuffix(devURL, "/") + "/vendor/" + brand.Slug)
		return template.HTML(fmt.Sprintf(`<link rel="icon" type="image/svg+xml" href="%[1]s/favicon.svg">
<script type="module"%[2]s>
import RefreshRuntime from "%[1]s/@react-refresh";
RefreshRuntime.injectIntoGlobalHook(window);
window.$RefreshReg$ = () => {};
window.$RefreshSig$ = () => (type) => type;
window.__vite_plugin_react_preamble_installed__ = true;
</script>
<script type="module" src="%[1]s/@vite/client"%[2]s></script>
<script type="module" src="%[1]s/src/app.tsx"%[2]s></script>`, dev, n))
	}
	if !admin.Built() {
		return template.HTML(`<style` + n + `>body{font:16px/1.5 system-ui;margin:3rem;max-width:40rem}</style>
<h1>The admin interface has not been built</h1>
<p>This binary was compiled without the admin's JavaScript. Run <code>make admin</code>, then build again.
The REST API works without it.</p>`)
	}
	v := admin.Version()
	return template.HTML(fmt.Sprintf(`<link rel="icon" type="image/svg+xml" href="/vendor/%[1]s/favicon.svg?id=%[2]s">
<link rel="stylesheet" href="/vendor/%[1]s/app.css?id=%[2]s">
<script type="module" src="/vendor/%[1]s/app.js?id=%[2]s"%[3]s></script>`, brand.Slug, v, n))
}
