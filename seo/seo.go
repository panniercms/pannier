// Package seo is what Pannier tells search engines and shared links about a
// page (ADR 0033): Meta, a record's _seo or a page's from Content.SEOPage;
// SiteMeta, the site's own; Page, which describes a page that is not a
// record; and the names of the editor's checks (Checks).
//
// It also describes pages as structured data, the JSON-LD that search
// engines read (ADR 0033, section 9): the types Pannier fills from records
// and site settings, Article, Person, Organization and WebSite, a
// BreadcrumbList, and Thing for anything else. JSONLD renders them in a
// <script type="application/ld+json"> that text in the content cannot break
// out of.
//
// What to describe stays with the application, since rich-result rules
// change and most types belong to a domain:
//
//	{{jsonld (seo.Thing{"@type": "Event", "name": "Launch"})}}
//
// The package imports nothing but the standard library: no store, no HTTP.
// The root package fills its types; see docs/seo.md.
package seo

import (
	"bytes"
	"encoding/json"
	"html/template"
	"time"
)

// Context is the vocabulary every document uses.
const Context = "https://schema.org"

// The types Article fills, besides Article itself.
const (
	TypeArticle     = "Article"
	TypeBlogPosting = "BlogPosting"
	TypeNewsArticle = "NewsArticle"
	TypeWebPage     = "WebPage"
)

// Types are the values Article.Type and schema.SEO.Type take.
var Types = []string{TypeArticle, TypeBlogPosting, TypeNewsArticle, TypeWebPage}

// Article is a page with a headline: an Article, or with Type a
// BlogPosting, NewsArticle or WebPage. URLs are absolute and dates are
// written in RFC 3339.
type Article struct {
	// Type is one of Types; empty means Article.
	Type string
	// ID is the node's @id, such as its URL with "#article".
	ID            string
	Headline      string
	Description   string
	URL           string
	Images        []string
	DatePublished time.Time
	DateModified  time.Time
	Authors       []Person
	Publisher     *Organization
	// InLanguage is the page's language, such as el.
	InLanguage string
}

// MarshalJSON writes the article as a schema.org node.
func (a Article) MarshalJSON() ([]byte, error) {
	t := a.Type
	if t == "" {
		t = TypeArticle
	}
	var authors any
	switch len(a.Authors) {
	case 0:
	case 1:
		authors = a.Authors[0]
	default:
		authors = a.Authors
	}
	var images any
	if len(a.Images) > 0 {
		images = a.Images
	}
	var publisher any
	if a.Publisher != nil {
		publisher = a.Publisher
	}
	return object(
		"@type", t, "@id", a.ID, "headline", a.Headline, "description", a.Description,
		"url", a.URL, "image", images, "datePublished", date(a.DatePublished),
		"dateModified", date(a.DateModified), "author", authors, "publisher", publisher,
		"inLanguage", a.InLanguage,
	)
}

// Person is a person, such as an article's author.
type Person struct {
	ID   string
	Name string
	// URL is the person's page.
	URL         string
	Image       string
	Description string
	// SameAs are the person's profiles elsewhere.
	SameAs []string
}

// MarshalJSON writes the person as a schema.org node.
func (p Person) MarshalJSON() ([]byte, error) {
	return object("@type", "Person", "@id", p.ID, "name", p.Name, "url", p.URL, "image", p.Image,
		"description", p.Description, "sameAs", list(p.SameAs))
}

// Organization is the organisation behind a site, from its settings.
type Organization struct {
	ID   string
	Name string
	URL  string
	// Logo is the logo image's URL.
	Logo string
	// SameAs are the organisation's profiles elsewhere.
	SameAs []string
}

// MarshalJSON writes the organisation as a schema.org node.
func (o Organization) MarshalJSON() ([]byte, error) {
	return object("@type", "Organization", "@id", o.ID, "name", o.Name, "url", o.URL, "logo", o.Logo,
		"sameAs", list(o.SameAs))
}

// WebSite is the site itself, described on its home page.
type WebSite struct {
	ID          string
	Name        string
	URL         string
	Description string
	InLanguage  string
	// Publisher is the organisation's @id, which the Organization node on
	// the same page carries.
	Publisher string
}

// MarshalJSON writes the site as a schema.org node.
func (w WebSite) MarshalJSON() ([]byte, error) {
	var publisher any
	if w.Publisher != "" {
		publisher = map[string]string{"@id": w.Publisher}
	}
	return object("@type", "WebSite", "@id", w.ID, "name", w.Name, "url", w.URL, "description", w.Description,
		"inLanguage", w.InLanguage, "publisher", publisher)
}

// BreadcrumbList is the trail of pages above a page, root first. The
// application builds it, since it knows the site's hierarchy.
type BreadcrumbList struct {
	Items []Crumb
}

// Crumb is a page in a BreadcrumbList. The last may have no URL.
type Crumb struct {
	Name string
	URL  string
}

// MarshalJSON writes the trail as a schema.org BreadcrumbList.
func (b BreadcrumbList) MarshalJSON() ([]byte, error) {
	items := make([]json.RawMessage, len(b.Items))
	for i, c := range b.Items {
		item, err := object("@type", "ListItem", "position", i+1, "name", c.Name, "item", c.URL)
		if err != nil {
			return nil, err
		}
		items[i] = item
	}
	return object("@type", "BreadcrumbList", "itemListElement", items)
}

// Thing is any other node, as a map: {"@type": "Event", "name": "…"}. Its
// values may be the other types of this package.
type Thing map[string]any

// Document returns things as one JSON-LD document: a single node with
// @context, or several in an @graph. It returns nil for no things. Text
// in it is escaped for HTML, so "</script>" and "<!--" are written as
// </script> and <!--.
func Document(things ...any) (json.RawMessage, error) {
	switch len(things) {
	case 0:
		return nil, nil
	case 1:
		node, err := json.Marshal(things[0])
		if err != nil {
			return nil, err
		}
		node = bytes.TrimSpace(node)
		if len(node) < 2 || node[0] != '{' {
			return json.Marshal(map[string]any{"@context": Context, "@graph": []json.RawMessage{node}})
		}
		node = withoutContext(node)
		out := []byte(`{"@context":"` + Context + `"`)
		if len(node) > 2 {
			out = append(out, ',')
		}
		return escape(append(out, node[1:]...)), nil
	}
	graph := make([]json.RawMessage, len(things))
	for i, t := range things {
		node, err := json.Marshal(t)
		if err != nil {
			return nil, err
		}
		graph[i] = withoutContext(node)
	}
	out, err := object("@context", Context, "@graph", graph)
	return escape(out), err
}

// JSONLD renders things in a <script type="application/ld+json">, for a
// page's <head>. It writes nothing for no things, or when they cannot be
// written as JSON.
func JSONLD(things ...any) template.HTML {
	doc, err := Document(things...)
	if err != nil || doc == nil {
		return ""
	}
	return Script(doc)
}

// Script renders a JSON-LD document, such as a record's _seo.jsonld, in a
// <script type="application/ld+json">, escaping it again for HTML.
func Script(doc json.RawMessage) template.HTML {
	doc = bytes.TrimSpace(doc)
	if len(doc) == 0 || string(doc) == "null" {
		return ""
	}
	var b bytes.Buffer
	if err := json.Compact(&b, doc); err != nil {
		return ""
	}
	return template.HTML(`<script type="application/ld+json">` + string(escape(b.Bytes())) + `</script>`) //nolint:gosec // escape leaves no < > or & in the JSON
}

// escape writes <, >, & and the line and paragraph separators in JSON
// strings as \u escapes, so the JSON cannot end a <script> element or open
// an HTML comment, and stays the same JSON.
func escape(doc []byte) []byte {
	var b bytes.Buffer
	json.HTMLEscape(&b, doc)
	return b.Bytes()
}

// withoutContext drops @context from a node that has its own, since the
// document carries one.
func withoutContext(node []byte) []byte {
	if !bytes.Contains(node, []byte(`"@context"`)) {
		return node
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(node, &m) != nil {
		return node
	}
	delete(m, "@context")
	out, err := json.Marshal(m)
	if err != nil {
		return node
	}
	return out
}

// object writes key and value pairs as a JSON object in their order,
// leaving out empty values.
func object(pairs ...any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for i := 0; i+1 < len(pairs); i += 2 {
		key, value := pairs[i].(string), pairs[i+1]
		if empty(value) {
			continue
		}
		v, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		k, _ := json.Marshal(key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []string:
		return len(v) == 0
	case []json.RawMessage:
		return len(v) == 0
	case map[string]string:
		return len(v) == 0
	case *Organization:
		return v == nil
	}
	return false
}

// date writes a time in RFC 3339, or "" for the zero time.
func date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func list(s []string) any {
	if len(s) == 0 {
		return nil
	}
	return s
}
