package tsgen

import (
	"slices"
	"strings"

	"github.com/panniercms/pannier/schema"
)

// Search engines (ADR 0033): _url on the records of a routed collection,
// _seo on those of a collection with SEO, and the site's own metadata.

func usesSEO(reg *schema.Registry) bool {
	return slices.ContainsFunc(reg.Collections(), func(c *schema.Collection) bool { return c.SEO != nil || c.SiteSEO != nil })
}

// writeSEO writes the SEO and SiteSEO types.
func writeSEO(b *strings.Builder) {
	b.WriteString(`
/** A share image: the share variant of a library image, 1200 by 630 pixels cropped round its focal point, or the image itself when it is smaller. */
export interface SEOImage {
    url: string;
    width: number;
    height: number;
    alt: string;
}

/** A page's version in a locale, or x-default. */
export interface SEOAlternate {
    hreflang: string;
    url: string;
}

/** Metadata for search engines and shared links, worked out on read (_seo). */
export interface SEO {
    /** The <title>: seo_title as written, or the title through the site's title template. */
    title: string;
    description: string | null;
    image: SEOImage | null;
    canonical: string | null;
    /** "index, follow" unless the record asks otherwise. */
    robots: string;
    locale?: string;
    /** The record's URL in each locale it has, then x-default; empty when it has one. */
    alternates: SEOAlternate[];
    og: { type: 'article' | 'website'; title: string; description?: string; site_name?: string; locale?: string };
    twitter: { card: 'summary' | 'summary_large_image'; site?: string };
    /** Structured data, a JSON-LD document to print in a <script type="application/ld+json">, escaping < as \u003c; null when there is none. */
    jsonld: Record<string, unknown> | null;
}

/** The site's own metadata, for pages that are not records (GET /api/v1/seo/site). */
export interface SiteSEO {
    url: string | null;
    locale?: string;
    locales: SEOAlternate[];
    name: string;
    /** How a page's title becomes its <title>: {title} and {site}. */
    title_template: string;
    description: string | null;
    image: SEOImage | null;
    logo: SEOImage | null;
    same_as: string[];
    social_handle: string | null;
    verification: { name: string; content: string }[];
    /** The home page's structured data, a JSON-LD document: the WebSite and the Organization behind it. */
    jsonld: Record<string, unknown> | null;
}
`)
}

// writeSitemap writes the JSON form of a sitemap file (GET
// /api/v1/seo/sitemap), with SEOAlternate when writeSEO did not.
func writeSitemap(b *strings.Builder, alternate bool) {
	if alternate {
		b.WriteString(`
/** A page's version in a locale, or x-default. */
export interface SEOAlternate {
    hreflang: string;
    url: string;
}
`)
	}
	b.WriteString(`
/** A page in a sitemap: a published record in one locale it has. */
export interface SitemapEntry {
    loc: string;
    /** When what visitors see last changed: when the record was last published, or saved in a collection without drafts. */
    lastmod: string;
    /** The record's URL in each locale it has, this one included, then x-default; empty when it has one. */
    alternates: SEOAlternate[];
    /** The share image, and with Site.SitemapImages the images of its media and rich text fields. */
    images: string[];
}

/** A sitemap file's entries (GET /api/v1/seo/sitemap). Follow next until it is null. */
export interface Sitemap {
    data: SitemapEntry[];
    next: string | null;
}
`)
}

// writeRedirects writes the answers of GET /api/v1/seo/redirect and
// /seo/redirects (ADR 0033).
func writeRedirects(b *strings.Builder) {
	b.WriteString(`
/** Where the site sends a path that has no page (GET /api/v1/seo/redirect). */
export interface Redirect {
    /** An absolute address; null for a 410. */
    to: string | null;
    status: 301 | 302 | 307 | 308 | 410;
    /** The rule applies before the site's own pages, not only where they would be 404. */
    force: boolean;
}

/** A redirect as GET /api/v1/seo/redirects lists it. */
export interface RedirectRule {
    from: string;
    match: 'exact' | 'prefix' | 'regex';
    /** Where the rule sends visitors; a page's current address; null for a 410 or a page that is not published. */
    to: string | null;
    /** The page the rule follows, as collection:id. */
    to_record: string | null;
    status: 301 | 302 | 307 | 308 | 410;
    force: boolean;
    /** The only locale whose requests the rule applies to; null for every locale. */
    locale: string | null;
}

/** Every redirect (GET /api/v1/seo/redirects). */
export interface RedirectRules {
    data: RedirectRule[];
}
`)
}

// writeComputed writes a record's _url and _seo.
func writeComputed(b *strings.Builder, c *schema.Collection, routed bool) {
	if routed {
		b.WriteString("    /** The record's address on the site, in the locale read, or null. A list with fields has it only when fields names _url. */\n    _url?: string | null;\n")
	}
	if c.SEO != nil {
		b.WriteString("    /** In reads of one record; a list has it only when fields names _seo. */\n    _seo?: SEO;\n")
	}
	if c.Tree {
		b.WriteString("    /** The page's path in its tree, such as /about/team, in the locale read, or null when it has none. */\n    readonly _path?: string | null;\n")
		b.WriteString("    /** The pages above this one and the page itself, root first. A list with fields has it only when fields names _breadcrumbs. */\n    readonly _breadcrumbs?: Breadcrumb[] | null;\n")
	}
}
