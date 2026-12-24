package openapi

import (
	"slices"

	"github.com/panniercms/pannier/schema"
)

// Search engines (ADR 0033). A routed collection's records have _url, and
// those of a collection with SEO have _seo, both worked out on read. The
// site's own metadata is at /seo/site.

// usesSEO reports whether any collection has SEO or SiteSEO.
func usesSEO(reg *schema.Registry) bool {
	return slices.ContainsFunc(reg.Collections(), func(c *schema.Collection) bool { return c.SEO != nil || c.SiteSEO != nil })
}

const urlNote = "The record's address on the site, in the locale read, or null when it has none. " +
	"Worked out on read from the site's routes; a list with fields returns it only when fields names _url."

const seoNote = "Metadata for search engines and shared links, worked out on read from the seo_ fields, " +
	"their fallbacks and the site's defaults. In reads of one record; a list returns it only when fields names _seo."

const pathNote = "The page's path in its tree (ADR 0040), such as /about/team, in the locale and copy read, " +
	"or null when it has none: its slug is empty, or a page above it is not published. Filter with filter[_path] (eq, starts, null)."

const breadcrumbsNote = "The pages above this one and the page itself, root first, in the locale read. " +
	"A list with fields returns it only when fields names _breadcrumbs; null when the page has no path."

// usesTrees reports whether any collection is a tree.
func usesTrees(reg *schema.Registry) bool {
	return slices.ContainsFunc(reg.Collections(), func(c *schema.Collection) bool { return c.Tree })
}

// treeSchemas returns the Breadcrumb schema.
func treeSchemas() Object {
	return Object{"Breadcrumb": Object{
		"type":     "object",
		"required": []string{"id", "title", "url"},
		"properties": Object{
			"id":    Object{"type": "string", "format": "uuid"},
			"title": Object{"type": []string{"string", "null"}, "description": "The page's title in the locale read."},
			"url":   Object{"type": []string{"string", "null"}, "format": "uri", "description": "The page's _url, or null."},
		},
	}}
}

// computedProperties adds _url, _seo, _path and _breadcrumbs to a record
// schema of c.
func computedProperties(c *schema.Collection, routed bool, s Object) {
	props := s["properties"].(Object)
	if routed {
		props[schema.URLKey] = Object{"type": []string{"string", "null"}, "format": "uri", "readOnly": true, "description": urlNote}
	}
	if c.Tree {
		props[schema.PathKey] = Object{"type": []string{"string", "null"}, "readOnly": true, "description": pathNote}
		props[schema.BreadcrumbsKey] = Object{"type": []string{"array", "null"}, "items": ref("Breadcrumb"), "readOnly": true, "description": breadcrumbsNote}
	}
	if c.SEO != nil {
		props[schema.SEOKey] = Object{"$ref": "#/components/schemas/SEO", "readOnly": true, "description": seoNote}
	}
}

// seoSchemas returns the SEO, SEOImage, SEOAlternate and SiteSEO schemas.
func seoSchemas() Object {
	str := Object{"type": "string"}
	nullStr := Object{"type": []string{"string", "null"}}
	image := Object{"anyOf": []any{ref("SEOImage"), Object{"type": "null"}}}
	return Object{
		"SEO": Object{
			"type":     "object",
			"required": []string{"title", "description", "image", "canonical", "robots", "alternates", "og", "twitter", "jsonld"},
			"properties": Object{
				"title":       Object{"type": "string", "description": "The <title>: seo_title as written, or the title through the site's title template."},
				"description": Object{"type": []string{"string", "null"}, "description": "seo_description, or the start of the collection's description field; null when there is neither."},
				"image":       image,
				"canonical":   Object{"type": []string{"string", "null"}, "format": "uri", "description": "The preferred URL: seo_canonical, the URL of the locale an untranslated record falls back to, or _url."},
				"robots":      Object{"type": "string", "description": "index, follow unless seo_noindex or seo_nofollow say otherwise."},
				"locale":      Object{"type": "string", "description": "The locale of the page."},
				"alternates": Object{"type": "array", "items": ref("SEOAlternate"),
					"description": "The record's URL in each locale it has, then x-default; empty when it has one."},
				"og": Object{
					"type":     "object",
					"required": []string{"type", "title"},
					"properties": Object{
						"type":        Object{"type": "string", "enum": []string{"article", "website"}},
						"title":       Object{"type": "string", "description": "The title without the site's template."},
						"description": str,
						"site_name":   str,
						"locale":      Object{"type": "string", "description": "The locale as language_TERRITORY, such as el_GR."},
					},
				},
				"twitter": Object{
					"type":     "object",
					"required": []string{"card"},
					"properties": Object{
						"card": Object{"type": "string", "enum": []string{"summary", "summary_large_image"}},
						"site": Object{"type": "string", "description": "The site's handle, such as @example."},
					},
				},
				"jsonld": Object{"type": []string{"object", "null"}, "additionalProperties": true,
					"description": "Structured data, a JSON-LD document to print in a <script type=\"application/ld+json\">: the type the collection's SEO.Type names, and on the site's home page its WebSite and Organization; null when there is none. Escape < as \\u003c when printing it."},
			},
		},
		"SEOImage": Object{
			"type":        "object",
			"description": "A share image: the share variant of a library image, 1200 by 630 pixels cropped round its focal point, or the image itself when it is smaller.",
			"required":    []string{"url", "width", "height", "alt"},
			"properties": Object{
				"url": Object{"type": "string", "format": "uri"}, "width": Object{"type": "integer"},
				"height": Object{"type": "integer"}, "alt": str,
			},
		},
		"SEOAlternate": Object{
			"type":       "object",
			"required":   []string{"hreflang", "url"},
			"properties": Object{"hreflang": Object{"type": "string", "description": "A locale code, or x-default."}, "url": Object{"type": "string", "format": "uri"}},
		},
		"SiteSEO": Object{
			"type":        "object",
			"description": "The site's own metadata, for pages that are not records: the site settings' search engine values, resolved, and the site's addresses.",
			"required":    []string{"url", "locales", "name", "title_template", "description", "image", "logo", "same_as", "social_handle", "verification", "jsonld"},
			"properties": Object{
				"url":            Object{"type": []string{"string", "null"}, "format": "uri", "description": "The site's address in the locale."},
				"locale":         str,
				"locales":        Object{"type": "array", "items": ref("SEOAlternate"), "description": "Each locale's address."},
				"name":           str,
				"title_template": Object{"type": "string", "description": "How a page's title becomes its <title>: {title} and {site}."},
				"description":    nullStr,
				"image":          image,
				"logo":           image,
				"same_as":        Object{"type": "array", "items": Object{"type": "string", "format": "uri"}},
				"social_handle":  nullStr,
				"verification": Object{"type": "array", "items": Object{
					"type": "object", "required": []string{"name", "content"},
					"properties": Object{"name": str, "content": str},
				}},
				"jsonld": Object{"type": []string{"object", "null"}, "additionalProperties": true,
					"description": "The home page's structured data, a JSON-LD document: the WebSite and the Organization behind it; null without a site name."},
			},
		},
	}
}

// seoPaths returns GET /seo/site.
func seoPaths(reg *schema.Registry, basePath string) Object {
	params := []Object{}
	if len(reg.Locales()) > 0 {
		params = append(params, Object{"name": "locale", "in": "query", "description": "The locale to read the site's values in. Default " + reg.DefaultLocale() + ".", "schema": ref("Locale")})
	}
	op := publicRead(Object{
		"operationId": "getSiteSEO",
		"summary":     "Get the site's own metadata for search engines",
		"tags":        []string{"Search engines"},
		"parameters":  params,
		"responses":   responses("200", ref("SiteSEO"), "401", "403", "422"),
	})
	op["description"] = "Works without a token, whatever the Public role allows: every page's head shows these values."
	return Object{basePath + "/seo/site": Object{"get": op}}
}

// sitemapSchemas returns the Sitemap and SitemapEntry schemas, the JSON
// form of a sitemap file.
func sitemapSchemas() Object {
	return Object{
		"SEOAlternate": seoSchemas()["SEOAlternate"],
		"SitemapEntry": Object{
			"type":        "object",
			"description": "A page in a sitemap: a published record in one locale it has.",
			"required":    []string{"loc", "lastmod", "alternates", "images"},
			"properties": Object{
				"loc":     Object{"type": "string", "format": "uri", "description": "The record's URL in the locale."},
				"lastmod": Object{"type": "string", "format": "date-time", "description": "When what visitors see last changed: when the record was last published, or saved in a collection without drafts."},
				"alternates": Object{"type": "array", "items": ref("SEOAlternate"),
					"description": "The record's URL in each locale it has, this one included, then x-default; empty when it has one. The same list as _seo.alternates."},
				"images": Object{"type": "array", "items": Object{"type": "string", "format": "uri"}, "description": "The share image, and with Site.SitemapImages the images of its media and rich text fields."},
			},
		},
		"Sitemap": Object{
			"type":     "object",
			"required": []string{"data", "next"},
			"properties": Object{
				"data": Object{"type": "array", "items": ref("SitemapEntry")},
				"next": Object{"type": []string{"string", "null"}, "description": "The after of the next file, or null after the last."},
			},
		},
	}
}

// sitemapPaths returns the sitemaps, robots.txt and llms.txt: the
// documents the site serves, for a front end to proxy, and a file's
// entries as JSON.
func sitemapPaths(basePath string, collections []*schema.Collection, sitePages bool) Object {
	tags := []string{"Search engines"}
	var names []string
	for _, c := range collections {
		names = append(names, c.Name)
	}
	if sitePages {
		names = append(names, "site-pages")
	}
	after := Object{"name": "after", "in": "query", "description": "The ID the file starts after, as the index's links give it.", "schema": Object{"type": "string", "format": "uuid"}}
	// document describes a GET that answers with a document of
	// contentType rather than JSON.
	document := func(id, summary, description, contentType string, params []Object, errs ...string) Object {
		res := responses("200", nil, errs...)
		res["200"] = Object{"description": "The document.", "content": Object{contentType: Object{"schema": Object{"type": "string"}}}}
		op := publicRead(Object{"operationId": id, "summary": summary, "tags": tags, "parameters": params, "responses": res})
		op["description"] = description
		return op
	}
	paths := Object{
		basePath + "/seo/robots.txt": Object{"get": document("getRobotsTxt", "Get robots.txt",
			"The site's /robots.txt, with its Sitemap line, for a front end to serve as its own. It disallows everything when the site is not indexed.",
			"text/plain", []Object{}, "401", "403")},
		basePath + "/seo/sitemap.xml": Object{"get": document("getSitemapIndex", "Get the sitemap index",
			"The site's /sitemap.xml, for a front end to serve as its own: the files of every routed collection the caller may read, linked on the site's host.",
			"application/xml", []Object{}, "401", "403")},
		basePath + "/seo/llms.txt": Object{"get": document("getLlmsTxt", "Get llms.txt",
			"The site's /llms.txt (llmstxt.org), for a front end to serve as its own: the site's name and description, then the pages the sitemap lists that the caller may read, a section per collection and locale. A 404 when the site is not indexed or Site.NoLLMsTxt is set.",
			"text/plain", []Object{}, "401", "403", "404")},
	}
	sitemap := publicRead(Object{
		"operationId": "getSitemap",
		"summary":     "Get a sitemap file's entries as JSON",
		"tags":        tags,
		"parameters": []Object{
			{"name": "collection", "in": "query", "required": true, "schema": Object{"type": "string", "enum": names}},
			after,
		},
		"responses": responses("200", ref("Sitemap"), "401", "403", "404", "422"),
	})
	sitemap["description"] = "The entries of a sitemap file, for a front end that renders its own. Follow next until it is null."
	paths[basePath+"/seo/sitemap"] = Object{"get": sitemap}
	paths[basePath+"/seo/sitemaps/style.css"] = Object{"get": document("getSitemapStyle", "Get the sitemaps' stylesheet",
		"The site's /sitemaps/style.css, which the sitemaps link to so that a person who opens one can read it.",
		"text/css", []Object{}, "401", "403")}
	if sitePages {
		// The files of these start after a number of entries, not an ID.
		number := Object{"name": "after", "in": "query", "description": "How many entries the file starts after, as the index's links give it.", "schema": Object{"type": "integer"}}
		paths[basePath+"/seo/sitemaps/site-pages.xml"] = Object{"get": document("getSitemapOfSitePages", "Get a sitemap file of the pages that are not records",
			"The site's /sitemaps/site-pages.xml: the pages Site.Pages lists.",
			"application/xml", []Object{number}, "401", "403", "404")}
		sitemap["parameters"].([]Object)[1] = Object{"name": "after", "in": "query", "description": "Where the file starts, as next gives it.", "schema": Object{"type": "string"}}
	}
	for _, c := range collections {
		paths[basePath+"/seo/sitemaps/"+c.Name+".xml"] = Object{"get": document("getSitemap"+TypeName(c), "Get a sitemap file of "+c.Label,
			"The site's /sitemaps/"+c.Name+".xml: its published records that search engines may index, after the ID after, one entry per locale each has.",
			"application/xml", []Object{after}, "401", "403", "404")}
	}
	return paths
}
