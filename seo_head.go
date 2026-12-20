package pannier

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"

	"github.com/panniercms/pannier/seo"
)

// The {{seo}} view function (ADR 0033) writes every head tag of a page from
// its SEO: the title, description, robots when they are not the default,
// canonical and hreflang links, Open Graph and Twitter tags, and the
// site's verification tags, then the structured data (JSON-LD), which
// package seo escapes so that no text in it can end the <script>.
// html/template escapes each other value for where it goes, so a title
// holding "</title><script>" stays text.

var headTemplate = template.Must(template.New("seo").Parse(`<title>{{.Title}}</title>
{{- with .Description}}
<meta name="description" content="{{.}}">
{{- end}}
{{- if ne .Robots "index, follow"}}{{with .Robots}}
<meta name="robots" content="{{.}}">
{{- end}}{{end}}
{{- with .Canonical}}
<link rel="canonical" href="{{.}}">
{{- end}}
{{- range .Alternates}}
<link rel="alternate" hreflang="{{.HrefLang}}" href="{{.URL}}">
{{- end}}
<meta property="og:type" content="{{.OG.Type}}">
<meta property="og:title" content="{{.OG.Title}}">
{{- with .OG.Description}}
<meta property="og:description" content="{{.}}">
{{- end}}
{{- with .Canonical}}
<meta property="og:url" content="{{.}}">
{{- end}}
{{- with .OG.SiteName}}
<meta property="og:site_name" content="{{.}}">
{{- end}}
{{- with .OG.Locale}}
<meta property="og:locale" content="{{.}}">
{{- end}}
{{- with .Image}}
<meta property="og:image" content="{{.URL}}">
<meta property="og:image:width" content="{{.Width}}">
<meta property="og:image:height" content="{{.Height}}">
{{- with .Alt}}
<meta property="og:image:alt" content="{{.}}">
{{- end}}
{{- end}}
<meta name="twitter:card" content="{{.Twitter.Card}}">
{{- with .Twitter.Site}}
<meta name="twitter:site" content="{{.}}">
{{- end}}
{{- range .Verification}}
<meta name="{{.Name}}" content="{{.Content}}">
{{- end}}
{{- with .Script}}
{{.}}
{{- end}}
`))

// head is what the head template reads.
type head struct {
	*seo.Meta
	Verification []seo.MetaTag
	// Script is the structured data's <script>, escaped by package seo.
	Script template.HTML
}

// renderHead writes the head tags of s, with the site's verification tags.
func renderHead(s *seo.Meta, verification []seo.MetaTag) (template.HTML, error) {
	if s == nil {
		return "", nil
	}
	var b strings.Builder
	if err := headTemplate.Execute(&b, head{Meta: s, Verification: verification, Script: seo.Script(s.JSONLD)}); err != nil {
		return "", err
	}
	return template.HTML(b.String()), nil //nolint:gosec // html/template escaped every value above
}

// seoFunc is the seo view function: {{seo .SEO}} with a record's _seo or
// what Content.SEOPage returned. Nothing is written for nil.
func (g *Pannier) seoFunc(ctx context.Context) func(v any) (template.HTML, error) {
	return func(v any) (template.HTML, error) {
		s, err := seoArg(v)
		if s == nil || err != nil {
			return "", err
		}
		site, err := g.siteSEO(ctx, s.Locale)
		if err != nil {
			return "", err
		}
		return renderHead(s, site.Verification)
	}
}

// seoArg reads the seo view function's argument: a seo.Meta, a pointer to
// one, or the same as a map, as a record decoded from JSON holds it.
func seoArg(v any) (*seo.Meta, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case *seo.Meta:
		return v, nil
	case seo.Meta:
		return &v, nil
	case map[string]any:
		data, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		var s seo.Meta
		if err := json.Unmarshal(data, &s); err != nil {
			return nil, fmt.Errorf("pannier: seo needs a record's _seo: %w", err)
		}
		return &s, nil
	}
	return nil, fmt.Errorf("pannier: seo needs a record's _seo or a *seo.Meta, not a %T", v)
}
