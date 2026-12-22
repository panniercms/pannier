package handlers

import (
	"encoding/xml"
	"time"

	"go.laravel.com/web"

	"github.com/panniercms/pannier"
)

// atom is an Atom feed (RFC 4287), which feed readers subscribe to.
type atom struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Lang    string      `xml:"xml:lang,attr"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomEntry struct {
	Title   string   `xml:"title"`
	ID      string   `xml:"id"`
	Link    atomLink `xml:"link"`
	Updated string   `xml:"updated"`
	Summary string   `xml:"summary,omitempty"`
	Author  *struct {
		Name string `xml:"name"`
	} `xml:"author,omitempty"`
}

// Feed is the Atom feed of the twenty newest articles in the page's
// language, at /feed.xml, and /de/feed.xml for a German one.
func Feed(r *web.Request) *web.Response {
	return feed(r, nil, "")
}

// TagFeed is the feed of a topic's articles, at /tags/{slug}/feed.xml.
func TagFeed(r *web.Request) *web.Response {
	tag, err := findTag(r)
	if err != nil {
		return failed(r, err)
	}
	name, _ := tag["name"].(string)
	return feed(r, func(q *pannier.Query) *pannier.Query { return q.Where("tags", pannier.Any, tag["id"]) }, name)
}

// AuthorFeed is the feed of an author's articles, at
// /authors/{slug}/feed.xml.
func AuthorFeed(r *web.Request) *web.Response {
	author, err := pannier.From(r).Site().Collection("authors").
		Where("slug", pannier.Eq, r.PathValue("slug")).Fields("id", "name").First(r)
	if err != nil {
		return failed(r, err)
	}
	name, _ := author["name"].(string)
	return feed(r, func(q *pannier.Query) *pannier.Query { return q.Where("author", pannier.Eq, author["id"]) }, name)
}

// feed writes the feed of the newest articles filter keeps (every one
// when it is nil), titled "site: of" when of is given.
func feed(r *web.Request, filter func(*pannier.Query) *pannier.Query, of string) *web.Response {
	locale := pannier.LocaleOf(r)
	q := pannier.From(r).Site().Collection("articles").
		Locale(locale).
		Expand("author").
		Fields("title", "_url", "standfirst", "date", "author.name").
		Sort("-date").
		Limit(20)
	if filter != nil {
		q = filter(q)
	}
	result, err := q.List(r)
	if err != nil {
		return web.Fail(err)
	}
	layout, err := newLayout(r, nil, false)
	if err != nil {
		return web.Fail(err)
	}
	name, _ := layout.Settings["site_name"].(string)
	title, err := text(r, "feed_title", "site", name)
	if err != nil {
		return web.Fail(err)
	}
	if of != "" {
		title = name + ": " + of
	}
	self := r.FullURL()
	feed := atom{
		Lang: locale, Title: title, ID: self,
		Links: []atomLink{{Rel: "self", Href: self}, {Href: absolute(r, layout.Path("/"))}},
	}
	var newest time.Time
	for _, a := range result.Items {
		link, _ := a["_url"].(string)
		if link == "" {
			link = absolute(r, layout.Path("/articles"))
		}
		date, _ := asTime(a["date"])
		newest = later(newest, date)
		e := atomEntry{Link: atomLink{Href: link}, ID: link, Updated: date.UTC().Format(time.RFC3339)}
		e.Title, _ = a["title"].(string)
		e.Summary, _ = a["standfirst"].(string)
		if author, ok := a["author"].(map[string]any); ok {
			if n, _ := author["name"].(string); n != "" {
				e.Author = &struct {
					Name string `xml:"name"`
				}{n}
			}
		}
		feed.Entries = append(feed.Entries, e)
	}
	feed.Updated = newest.UTC().Format(time.RFC3339)
	body, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return web.Fail(err)
	}
	res := web.Text(xml.Header + string(body) + "\n")
	res.Header.Set("Content-Type", "application/atom+xml; charset=utf-8")
	return res
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// absolute returns path on the host the request came to.
func absolute(r *web.Request, path string) string {
	return r.Root() + path
}
