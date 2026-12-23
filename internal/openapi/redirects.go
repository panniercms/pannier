package openapi

import "github.com/panniercms/pannier/schema"

// Redirects (ADR 0033, phase 3): the rules are records of a collection,
// with the usual paths; a front end elsewhere also asks where a path goes,
// or loads every rule.

// redirectSchemas returns the Redirect and RedirectRules schemas.
func redirectSchemas() Object {
	target := Object{"type": []string{"string", "null"}, "format": "uri",
		"description": "Where to send the visitor, as an absolute address; null for a 410."}
	return Object{
		"Redirect": Object{
			"type":     "object",
			"required": []string{"to", "status", "force"},
			"properties": Object{
				"to":     target,
				"status": Object{"type": "integer", "enum": []int{301, 302, 307, 308, 410}},
				"force":  Object{"type": "boolean", "description": "The rule applies before the site's own pages, not only where they would be 404."},
			},
		},
		"RedirectRule": Object{
			"type":     "object",
			"required": []string{"from", "match", "to", "to_record", "status", "force", "locale"},
			"properties": Object{
				"from":  Object{"type": "string", "description": "A path, or for match regex an RE2 pattern the whole path must match."},
				"match": Object{"type": "string", "enum": []string{"exact", "prefix", "regex"}},
				"to": Object{"type": []string{"string", "null"},
					"description": "Where the rule sends visitors: an absolute address, a regex's target with $1 in it, or a page's current address. Null for a 410, or a page that is not published."},
				"to_record": Object{"type": []string{"string", "null"}, "description": "The page the rule follows, as collection:id, or null."},
				"status":    Object{"type": "integer", "enum": []int{301, 302, 307, 308, 410}},
				"force":     Object{"type": "boolean"},
				"locale": Object{"type": []string{"string", "null"},
					"description": "The code of the only locale whose requests the rule applies to (the one whose host and path prefix fit the request), or null for every locale."},
			},
		},
		"RedirectRules": Object{
			"type":       "object",
			"required":   []string{"data"},
			"properties": Object{"data": Object{"type": "array", "items": ref("RedirectRule")}},
		},
	}
}

// redirectPaths returns GET /seo/redirect and /seo/redirects.
func redirectPaths(basePath string, c *schema.Collection) Object {
	tags := []string{"Search engines"}
	lookup := publicRead(Object{
		"operationId": "getRedirect",
		"summary":     "Find where the site sends a path that has no page",
		"tags":        tags,
		"parameters": []Object{
			{"name": "path", "in": "query", "required": true, "description": "The path, such as /blog/old-post, with its query string if it has one.", "schema": Object{"type": "string"}},
			{"name": "locale", "in": "query", "description": "The locale whose site the path is on: rules for that locale apply (and win over rules for every locale), and a page is sent to its address in that locale. By default, the locale whose host and path prefix fit the path on the site's own host.", "schema": Object{"type": "string"}},
		},
		"responses": responses("200", ref("Redirect"), "401", "403", "404", "422"),
	})
	lookup["description"] = "For a front end's not-found handler or edge middleware: the redirect for a path, following chains of exact rules, or 404. " +
		"Needs read permission on " + c.Label + "."
	lookup["responses"].(Object)["404"] = Object{"description": "No redirect for this path.", "content": Object{"application/json": Object{"schema": ref("Error")}}}
	rules := publicRead(Object{
		"operationId": "getRedirects",
		"summary":     "List every redirect",
		"tags":        tags,
		"parameters":  []Object{},
		"responses":   responses("200", ref("RedirectRules"), "401", "403"),
	})
	rules["description"] = "Every rule, with pages resolved to their addresses, for loading into a CDN or a framework's configuration at build time. " +
		"It has an ETag; refresh it from a webhook on " + c.Name + ". Needs read permission on " + c.Label + "."
	return Object{
		basePath + "/seo/redirect":  Object{"get": lookup},
		basePath + "/seo/redirects": Object{"get": rules},
	}
}
