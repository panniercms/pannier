package pannier

import "github.com/panniercms/pannier/seo"

// The search engines' names before they moved to package pannier/seo
// (ADR 0054, step 4). They go in the next release. go fix -inline ./...
// rewrites a site's uses of them, but SEOChecks, a variable, which it
// leaves alone: write seo.Checks instead. Content.SEOPage and
// Pannier.SiteSEO keep their names. See docs/upgrading.md.

// SEO is a page's metadata for search engines and shared links.
//
// Deprecated: use seo.Meta.
//
//go:fix inline
type SEO = seo.Meta

// SEOImage is a share image.
//
// Deprecated: use seo.Image.
//
//go:fix inline
type SEOImage = seo.Image

// SEOAlternate is a page's version in a locale (hreflang).
//
// Deprecated: use seo.Alternate.
//
//go:fix inline
type SEOAlternate = seo.Alternate

// SEOOpenGraph is what Open Graph tags say about a page.
//
// Deprecated: use seo.OpenGraph.
//
//go:fix inline
type SEOOpenGraph = seo.OpenGraph

// SEOTwitter is what the twitter: tags say about a page.
//
// Deprecated: use seo.Twitter.
//
//go:fix inline
type SEOTwitter = seo.Twitter

// SiteSEO is the site's own metadata, for pages that are not records.
//
// Deprecated: use seo.SiteMeta.
//
//go:fix inline
type SiteSEO = seo.SiteMeta

// SEOMeta is a <meta name content> tag.
//
// Deprecated: use seo.MetaTag.
//
//go:fix inline
type SEOMeta = seo.MetaTag

// SEOPage describes a page that is not a record, for Content.SEOPage.
//
// Deprecated: use seo.Page.
//
//go:fix inline
type SEOPage = seo.Page

// SEOChecks lists the checks' names, in the order the editor shows them.
//
// Deprecated: use seo.Checks. go fix does not rewrite a variable.
var SEOChecks = seo.Checks

// The checks' names, which Site.Checks turns off.
const (
	// Deprecated: use seo.CheckTitle.
	//
	//go:fix inline
	CheckTitle = seo.CheckTitle
	// Deprecated: use seo.CheckDuplicateTitle.
	//
	//go:fix inline
	CheckDuplicateTitle = seo.CheckDuplicateTitle
	// Deprecated: use seo.CheckDuplicateDescription.
	//
	//go:fix inline
	CheckDuplicateDescription = seo.CheckDuplicateDescription
	// Deprecated: use seo.CheckDescription.
	//
	//go:fix inline
	CheckDescription = seo.CheckDescription
	// Deprecated: use seo.CheckShareImage.
	//
	//go:fix inline
	CheckShareImage = seo.CheckShareImage
	// Deprecated: use seo.CheckAltText.
	//
	//go:fix inline
	CheckAltText = seo.CheckAltText
	// Deprecated: use seo.CheckHidden.
	//
	//go:fix inline
	CheckHidden = seo.CheckHidden
	// Deprecated: use seo.CheckCanonical.
	//
	//go:fix inline
	CheckCanonical = seo.CheckCanonical
	// Deprecated: use seo.CheckURLChange.
	//
	//go:fix inline
	CheckURLChange = seo.CheckURLChange
	// Deprecated: use seo.CheckSameURL.
	//
	//go:fix inline
	CheckSameURL = seo.CheckSameURL
)
