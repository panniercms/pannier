package handlers

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/journal/content"
)

// perPage is how many articles a list shows on a page: three rows of
// three on a wide screen.
const perPage = 9

// cardFields are what an article's card shows, in lists. The body is read
// only to count its words, for the reading time, and dropped afterwards.
var cardFields = []string{
	"title", "_url", "standfirst", "date", "cover", "body",
	"author.name", "author._url", "author.photo",
	"tags.name", "tags._url",
}

// cards returns a query of published articles in the page's language, with
// what their cards show, newest first.
func cards(r *web.Request) *pannier.Query {
	return pannier.From(r).Site().Collection("articles").
		Locale(pannier.LocaleOf(r)).
		Expand("cover", "author", "author.photo", "tags").
		Fields(cardFields...).
		Sort("-date")
}

// listCards runs q and gives each article its reading time.
func listCards(r *web.Request, q *pannier.Query) (pannier.Page, error) {
	page, err := q.List(r)
	if err != nil {
		return page, err
	}
	for _, a := range page.Items {
		withMinutes(a)
	}
	return page, nil
}

// withMinutes sets an article's reading time, "_minutes", from its body,
// and drops the body, which a card does not show.
func withMinutes(a store.Record) {
	if a == nil {
		return
	}
	doc, _ := richtext.Decode(a["body"])
	a["_minutes"] = minutes(doc)
	delete(a, "body")
}

// minutes is how long a text takes to read at 200 words a minute, rounded up,
// at least one.
func minutes(doc *richtext.Node) int {
	if doc == nil {
		return 1
	}
	return max(1, (len(strings.Fields(richtext.Text(doc)))+199)/200)
}

// Topic is a tag as lists and chips show it.
type Topic struct {
	ID, Name, Slug, URL, Description string
	// Lang is the language of the name when it is not the page's.
	Lang string
	// Count is how many published articles it has, when the page asked.
	Count int
}

// topics returns every tag in the page's language, by name; with counts,
// how many published articles each has, leaving out those with none.
func topics(r *web.Request, counts bool) ([]Topic, error) {
	result, err := pannier.From(r).Site().Collection("tags").
		Locale(pannier.LocaleOf(r)).
		Fields("id", "name", "slug", "_url", "description").
		Sort("name").
		Limit(100).
		List(r)
	if err != nil {
		return nil, err
	}
	var out []Topic
	for _, t := range result.Items {
		topic := Topic{Lang: Lang(t, "name")}
		topic.ID, _ = t["id"].(string)
		topic.Name, _ = t["name"].(string)
		topic.Slug, _ = t["slug"].(string)
		topic.URL, _ = t["_url"].(string)
		topic.Description, _ = t["description"].(string)
		if counts {
			n, err := pannier.From(r).Site().Collection("articles").
				Where("tags", pannier.Any, topic.ID).Fields("id").Limit(1).List(r)
			if err != nil {
				return nil, err
			}
			if topic.Count = n.Total; topic.Count == 0 {
				continue
			}
		}
		out = append(out, topic)
	}
	return out, nil
}

// HomePage is the data of the home views, one per theme
// (resources/views/home/<theme>.html), each showing what suits it.
type HomePage struct {
	Layout
	// Lead is the newest lead article, or the newest article when none is
	// marked as lead; nil when there are no articles.
	Lead store.Record
	// Latest are the articles after the lead, newest first (up to nine).
	Latest []store.Record
	// Picks are the articles of Site settings' "Start here", or the newest
	// four.
	Picks   []store.Record
	Topics  []Topic
	Authors []AuthorCard
	// Timeline are the articles that have a year, in the order of it.
	Timeline []store.Record
	// Stats are counted from the content: nothing on the page is made up.
	Stats Stats
	// Home holds Site settings' home page pictures, expanded.
	Home store.Record
	// Sidebar is Studio's, beside its feed.
	Sidebar *Sidebar
}

// Stats are the home page's numbers.
type Stats struct {
	// Articles is how many are published, Minutes how long they take to
	// read together, and MinMinutes and MaxMinutes the shortest and the
	// longest.
	Articles, Minutes, MinMinutes, MaxMinutes int
	Topics, Authors, Languages                int
	// FirstYear and LastYear are the earliest and latest of the articles'
	// years; zero when none has one.
	FirstYear, LastYear int
}

// Home shows the lead article, the newest ones, the topics, the authors
// and the newsletter, in the theme's arrangement.
func Home(r *web.Request) *web.Response {
	lead, err := cards(r).Where("featured", pannier.Eq, true).First(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return web.Fail(err)
	}
	withMinutes(lead)
	latest, err := listCards(r, cards(r).Limit(10))
	if err != nil {
		return web.Fail(err)
	}
	items := latest.Items
	if lead == nil && len(items) > 0 {
		lead, items = items[0], items[1:]
	} else if lead != nil {
		items = slices.DeleteFunc(items, func(a store.Record) bool { return a["id"] == lead["id"] })
	}
	data := HomePage{Lead: lead, Latest: items[:min(9, len(items))]}
	if data.Topics, err = topics(r, true); err != nil {
		return web.Fail(err)
	}
	if data.Authors, err = authorCards(r); err != nil {
		return web.Fail(err)
	}
	cms := pannier.From(r)
	locale := pannier.LocaleOf(r)
	if data.Home, err = cms.Site().Single("settings").Locale(locale).
		Expand("home_why_image", "home_quote_image").Fields("home_picks", "home_why_image", "home_why_link", "home_quote_image", "home_quote_link").Get(r); err != nil && !errors.Is(err, store.ErrNotFound) {
		return web.Fail(err)
	}
	if data.Picks, err = picks(r, data.Home["home_picks"]); err != nil {
		return web.Fail(err)
	}
	if data.Stats, data.Timeline, err = stats(r); err != nil {
		return web.Fail(err)
	}
	data.Stats.Topics, data.Stats.Authors = len(data.Topics), len(data.Authors)
	data.Stats.Languages = len(cms.Registry().LocaleCodes())
	meta, err := seoPage(r, "", "")
	if err != nil {
		return web.Fail(err)
	}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	if data.Theme == "studio" {
		if data.Sidebar, err = sidebar(r, true); err != nil {
			return web.Fail(err)
		}
	}
	return web.View(themed(r, "home", data.Theme), data)
}

// picks returns the articles of Site settings' "Start here", in their
// order, leaving out any not published; the newest four when there are
// none.
func picks(r *web.Request, ids any) ([]store.Record, error) {
	var want []any
	switch v := ids.(type) {
	case []any:
		want = v
	case []string:
		for _, id := range v {
			want = append(want, id)
		}
	}
	if len(want) == 0 {
		page, err := listCards(r, cards(r).Limit(4))
		return page.Items, err
	}
	page, err := listCards(r, cards(r).Where("id", pannier.In, want...).Limit(len(want)))
	if err != nil {
		return nil, err
	}
	out := page.Items
	slices.SortStableFunc(out, func(a, b store.Record) int {
		return slices.Index(want, a["id"]) - slices.Index(want, b["id"])
	})
	return out, nil
}

// stats counts the published articles, how long they take to read, and
// the range of their years, and returns those with a year by year, for the
// timeline.
func stats(r *web.Request) (Stats, []store.Record, error) {
	var s Stats
	var timeline []store.Record
	q := pannier.From(r).Site().Collection("articles").Locale(pannier.LocaleOf(r)).
		Fields("title", "_url", "standfirst", "body", "year", "tags.name", "tags._url").Expand("tags")
	for a, err := range q.All(r) {
		if err != nil {
			return s, nil, err
		}
		doc, _ := richtext.Decode(a["body"])
		m := minutes(doc)
		delete(a, "body")
		s.Articles++
		s.Minutes += m
		if s.MinMinutes == 0 || m < s.MinMinutes {
			s.MinMinutes = m
		}
		s.MaxMinutes = max(s.MaxMinutes, m)
		if y := year(a["year"]); y != 0 {
			a["year"] = y
			timeline = append(timeline, a)
		}
	}
	slices.SortStableFunc(timeline, func(a, b store.Record) int { return a["year"].(int) - b["year"].(int) })
	if n := len(timeline); n > 0 {
		s.FirstYear, s.LastYear = timeline[0]["year"].(int), timeline[n-1]["year"].(int)
	}
	return s, timeline, nil
}

// year reads an integer field, which the store gives as a number of one
// type or another.
func year(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return 0
}

// ListPage is the data of the list view: every article, a topic's or
// search results.
type ListPage struct {
	Layout
	Kicker, Title, Intro string
	// TitleLang is the title's language when it is not the page's.
	TitleLang string
	Articles  *pagination.Paginator[store.Record]
	// From and To number the articles shown, of Articles.Total.
	From, To int
	// Pages links to each page of the list, Prev and Next to the pages
	// before and after this one ("" for none).
	Pages      []PageLink
	Prev, Next string
	// Topics are the chips over the list, Current the slug of the one
	// shown ("" for every article).
	Topics  []Topic
	Current string
	// AllCount is how many articles there are, on the list of them all.
	AllCount int
	// Topic is the topic listed, or nil.
	Topic *Topic
	// Sidebar is beside the list in themes that show the list as a feed
	// (Bureau and Studio), nil in the others.
	Sidebar *Sidebar
}

// PageLink is a link to a page of a list.
type PageLink struct {
	Number  int
	URL     string
	Current bool
}

// list renders a page of q's articles.
func list(r *web.Request, q *pannier.Query, data ListPage, seoTitle string) *web.Response {
	page := r.Page(perPage)
	result, err := listCards(r, q.Limit(page.Size).Offset(page.Offset()))
	if err != nil {
		return web.Fail(err)
	}
	if len(result.Items) == 0 && page.Number > 1 {
		return NotFound(r)
	}
	if data.Topics, err = topics(r, true); err != nil {
		return web.Fail(err)
	}
	meta, err := seoPage(r, seoTitle, data.Intro)
	if err != nil {
		return web.Fail(err)
	}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	if data.Topic != nil {
		data.Feed = FeedLink{URL: under(data.Topic.URL, "feed.xml"), Title: data.Topic.Name}
	}
	if data.Theme != "signal" {
		if data.Sidebar, err = sidebar(r, false); err != nil {
			return web.Fail(err)
		}
	}
	data.Articles = pagination.New(result.Items, result.Total, page)
	if data.Topic == nil && data.Kicker == "" {
		data.AllCount = result.Total
	}
	if n := len(result.Items); n > 0 {
		data.From, data.To = page.Offset()+1, page.Offset()+n
	}
	if last := data.Articles.LastPage(); last > 1 {
		for i := 1; i <= last; i++ {
			data.Pages = append(data.Pages, PageLink{Number: i, URL: pageURL(r, i), Current: i == page.Number})
		}
		if page.Number > 1 {
			data.Prev = pageURL(r, page.Number-1)
		}
		if page.Number < last {
			data.Next = pageURL(r, page.Number+1)
		}
	}
	return web.View("list", data)
}

// pageURL is the address of page n of the list r shows: the list's own
// address for the first page, so it has one address only, in the site's
// form.
func pageURL(r *web.Request, n int) string {
	q := r.URL.Query()
	q.Del("page")
	if n > 1 {
		q.Set("page", strconv.Itoa(n))
	}
	path := pannier.From(r).Site().PagePath(r.URL.Path)
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// Articles lists every published article, newest first.
func Articles(r *web.Request) *web.Response {
	title, err := text(r, "articles")
	if err != nil {
		return web.Fail(err)
	}
	intro, err := text(r, "articles_intro")
	if err != nil {
		return web.Fail(err)
	}
	return list(r, cards(r), ListPage{Title: title, Intro: intro}, title)
}

// Tag lists the articles of a topic (a tag), found by its slug, which is
// the same in every language.
func Tag(r *web.Request) *web.Response {
	tag, err := findTag(r)
	if err != nil {
		return failed(r, err)
	}
	topic := Topic{Lang: Lang(tag, "name")}
	topic.ID, _ = tag["id"].(string)
	topic.Name, _ = tag["name"].(string)
	topic.Slug, _ = tag["slug"].(string)
	topic.URL, _ = tag["_url"].(string)
	topic.Description, _ = tag["description"].(string)
	kicker, err := text(r, "topic")
	if err != nil {
		return web.Fail(err)
	}
	seoTitle, err := text(r, "tag_title", "tag", topic.Name)
	if err != nil {
		return web.Fail(err)
	}
	return list(r, cards(r).Where("tags", pannier.Any, topic.ID), ListPage{
		Kicker: kicker, Title: topic.Name, TitleLang: topic.Lang, Intro: topic.Description,
		Current: topic.Slug, Topic: &topic,
	}, seoTitle)
}

func findTag(r *web.Request) (store.Record, error) {
	return pannier.From(r).Site().Collection("tags").
		Locale(pannier.LocaleOf(r)).
		Where("slug", pannier.Eq, r.PathValue("slug")).
		First(r)
}

// TopicsPage is the data of the topics view.
type TopicsPage struct {
	Layout
	Topics []Topic
}

// Topics lists every topic with how many articles it has.
func Topics(r *web.Request) *web.Response {
	list, err := topics(r, true)
	if err != nil {
		return web.Fail(err)
	}
	title, err := text(r, "topics")
	if err != nil {
		return web.Fail(err)
	}
	intro, err := text(r, "topics_intro")
	if err != nil {
		return web.Fail(err)
	}
	meta, err := seoPage(r, title, intro)
	if err != nil {
		return web.Fail(err)
	}
	layout, err := newLayout(r, meta, false)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("topics", TopicsPage{Layout: layout, Topics: list})
}

// AuthorCard is an author in a list, with their newest article.
type AuthorCard struct {
	Author store.Record
	Latest store.Record
	Count  int
}

// authorCards returns every author by name, with their newest article,
// leaving out those who have published none.
func authorCards(r *web.Request) ([]AuthorCard, error) {
	authors, err := pannier.From(r).Site().Collection("authors").
		Locale(pannier.LocaleOf(r)).
		Expand("photo").
		Sort("name").
		Limit(100).
		List(r)
	if err != nil {
		return nil, err
	}
	var out []AuthorCard
	for _, a := range authors.Items {
		latest, err := pannier.From(r).Site().Collection("articles").
			Locale(pannier.LocaleOf(r)).
			Where("author", pannier.Eq, a["id"]).
			Fields("title", "_url").
			Sort("-date").
			Limit(1).
			List(r)
		if err != nil {
			return nil, err
		}
		if latest.Total == 0 {
			continue
		}
		out = append(out, AuthorCard{Author: a, Latest: latest.Items[0], Count: latest.Total})
	}
	return out, nil
}

// AuthorsPage is the data of the authors view.
type AuthorsPage struct {
	Layout
	Authors []AuthorCard
}

// Authors lists every author who has published an article.
func Authors(r *web.Request) *web.Response {
	list, err := authorCards(r)
	if err != nil {
		return web.Fail(err)
	}
	title, err := text(r, "authors")
	if err != nil {
		return web.Fail(err)
	}
	meta, err := seoPage(r, title, "")
	if err != nil {
		return web.Fail(err)
	}
	layout, err := newLayout(r, meta, false)
	if err != nil {
		return web.Fail(err)
	}
	return web.View("authors", AuthorsPage{Layout: layout, Authors: list})
}

// AuthorPage is the data of the author view.
type AuthorPage struct {
	Layout
	Author   store.Record
	Articles []store.Record
	// Topics are the topics of the author's articles.
	Topics []Topic
}

// Author shows an author's photo, biography and topics, and their
// articles.
func Author(r *web.Request) *web.Response {
	author, err := pannier.From(r).Site().Collection("authors").
		Locale(pannier.LocaleOf(r)).
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("photo").
		First(r)
	if err != nil {
		return failed(r, err)
	}
	articles, err := listCards(r, cards(r).Where("author", pannier.Eq, author["id"]).Limit(100))
	if err != nil {
		return web.Fail(err)
	}
	data := AuthorPage{Author: author, Articles: articles.Items}
	seen := map[string]bool{}
	for _, a := range articles.Items {
		for _, t := range records(a["tags"]) {
			url, _ := t["_url"].(string)
			if url == "" || seen[url] {
				continue
			}
			seen[url] = true
			topic := Topic{URL: url}
			topic.Name, _ = t["name"].(string)
			data.Topics = append(data.Topics, topic)
		}
	}
	slices.SortFunc(data.Topics, func(a, b Topic) int { return strings.Compare(a.Name, b.Name) })
	name, _ := author["name"].(string)
	bio, _ := author["bio"].(string)
	meta, err := seoPage(r, name, bio, person(r, author))
	if err != nil {
		return web.Fail(err)
	}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	if url, _ := author["_url"].(string); url != "" {
		data.Feed = FeedLink{URL: under(url, "feed.xml"), Title: name}
	}
	return web.View("author", data)
}

// person describes an author's page to search engines as a ProfilePage
// about a Person: their name, address, photo, biography and website, in
// the language the biography was read in, with when the page was made and
// last changed (Google's recommended properties).
func person(r *web.Request, author store.Record) seo.Thing {
	p := seo.Person{}
	p.Name, _ = author["name"].(string)
	p.URL, _ = author["_url"].(string)
	p.Description, _ = author["bio"].(string)
	if site, _ := author["website"].(string); site != "" {
		p.SameAs = []string{site}
	}
	if photo, ok := author["photo"].(map[string]any); ok {
		if u, _ := photo["url"].(string); strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") {
			p.Image = absolute(r, u)
		} else {
			p.Image = u
		}
	}
	page := seo.Thing{"@type": "ProfilePage", "url": p.URL, "mainEntity": p, "inLanguage": pannier.LocaleOf(r)}
	if lang := Lang(author, "bio"); lang != "" {
		page["inLanguage"] = lang
	}
	if t, ok := asTime(author[schema.CreatedAtKey]); ok {
		page["dateCreated"] = t.Format(time.RFC3339)
	}
	if t, ok := asTime(author[schema.UpdatedAtKey]); ok {
		page["dateModified"] = t.Format(time.RFC3339)
	}
	return page
}

// records returns the records an expanded relations field holds.
func records(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		var out []map[string]any
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// ArticlePage is the data of the article view.
type ArticlePage struct {
	Layout
	// Article is a content.Article, the type pannier:generate --go wrote
	// into content/types_gen.go, so the view reads {{.Article.Title}}.
	Article content.Article
	// Untranslated says the article has no text in the page's language,
	// so it shows the default language's.
	Untranslated bool
	// Minutes is about how long the article takes to read.
	Minutes int
	// Newer and Older are the articles before and after it by date;
	// Related shares a topic with it.
	Newer, Older store.Record
	Related      []store.Record
	// Headings are the text's sections, for the "On this page" links.
	Headings []Heading
	// Sidebar is beside the text in Studio.
	Sidebar *Sidebar
}

// Article shows one article. Someone signed in to the admin may add
// ?preview to see the working copy, as the admin's Preview button does.
func Article(r *web.Request) *web.Response {
	c, preview := reader(r)
	locale := pannier.LocaleOf(r)
	article, err := pannier.Of[content.Article](c).
		Locale(locale).
		Where("slug", pannier.Eq, r.PathValue("slug")).
		Expand("cover", "author", "author.photo", "tags").
		Draft(preview).
		First(r)
	if err != nil {
		return failed(r, err)
	}
	data := ArticlePage{Article: article, Minutes: minutes(article.Body), Headings: headings(article.Body)}
	if when := article.Date; when != nil {
		at := when.UTC().Format(time.RFC3339Nano)
		near := func(op pannier.Op, sort string) (store.Record, error) {
			a, err := pannier.From(r).Site().Collection("articles").Locale(locale).
				Where("date", op, at).Where("id", pannier.Ne, article.ID).
				Fields("title", "_url").Sort(sort).First(r)
			if errors.Is(err, store.ErrNotFound) {
				return nil, nil
			}
			return a, err
		}
		if data.Newer, err = near(pannier.Gt, "date"); err != nil {
			return web.Fail(err)
		}
		if data.Older, err = near(pannier.Lt, "-date"); err != nil {
			return web.Fail(err)
		}
	}
	var tags []any
	for _, t := range article.Tags {
		tags = append(tags, t.ID)
	}
	if len(tags) > 0 {
		related, err := listCards(r, cards(r).Where("tags", pannier.Any, tags...).Where("id", pannier.Ne, article.ID).Limit(3))
		if err != nil {
			return web.Fail(err)
		}
		data.Related = related.Items
	}
	if data.Layout, err = newLayout(r, article.SEO, preview); err != nil {
		return web.Fail(err)
	}
	data.Untranslated = locale != pannier.From(r).Registry().DefaultLocale() && !hasLanguage(article.SEO, locale)
	if data.Theme == "studio" {
		if data.Sidebar, err = sidebar(r, true); err != nil {
			return web.Fail(err)
		}
		data.Sidebar.Search = "q-article"
	}
	return web.View("article", data)
}

// hasLanguage reports whether a record whose metadata is meta is written in
// locale: its hreflang links name each language it is written in, when
// there is more than one.
func hasLanguage(meta *seo.Meta, locale string) bool {
	return meta != nil && slices.ContainsFunc(meta.Alternates, func(a seo.Alternate) bool { return a.HrefLang == locale })
}

// ArchivePage is the data of the archive view: every article by month.
type ArchivePage struct {
	Layout
	Years []ArchiveYear
}

// ArchiveYear is a year of the archive, newest month first.
type ArchiveYear struct {
	Year   int
	Months []ArchiveMonth
}

// ArchiveMonth is a month of the archive.
type ArchiveMonth struct {
	// ID is the month's anchor, such as "2026-12".
	ID, Name string
	Articles []store.Record
}

// Archive lists every published article, by year and month.
func Archive(r *web.Request) *web.Response {
	data := ArchivePage{}
	q := pannier.From(r).Site().Collection("articles").Locale(pannier.LocaleOf(r)).
		Fields("title", "_url", "date").Sort("-date")
	for a, err := range q.All(r) {
		if err != nil {
			return web.Fail(err)
		}
		t, ok := asTime(a["date"])
		if !ok {
			continue
		}
		t = t.UTC()
		if n := len(data.Years); n == 0 || data.Years[n-1].Year != t.Year() {
			data.Years = append(data.Years, ArchiveYear{Year: t.Year()})
		}
		y := &data.Years[len(data.Years)-1]
		id := t.Format("2006-01")
		if n := len(y.Months); n == 0 || y.Months[n-1].ID != id {
			y.Months = append(y.Months, ArchiveMonth{ID: id, Name: i18n.FormatDate(pannier.LocaleOf(r), t, i18n.DateMonth)})
		}
		m := &y.Months[len(y.Months)-1]
		m.Articles = append(m.Articles, a)
	}
	title, err := text(r, "archive")
	if err != nil {
		return web.Fail(err)
	}
	intro, err := text(r, "archive_intro")
	if err != nil {
		return web.Fail(err)
	}
	meta, err := seoPage(r, title, intro)
	if err != nil {
		return web.Fail(err)
	}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	return web.View("archive", data)
}

// SearchPage is the data of the search view.
type SearchPage struct {
	Layout
	Query    string
	Articles []store.Record
	Topics   []Topic
}

// searchLimit is the most results the search page shows.
const searchLimit = 48

// Search finds published articles whose title or standfirst contains the
// words of ?q=, ignoring case, newest first. It runs on the server, with
// the store's search, so it needs no JavaScript.
func Search(r *web.Request) *web.Response {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 100 {
		q = string([]rune(q)[:100])
	}
	data := SearchPage{Query: q}
	if q != "" {
		byTitle, err := listCards(r, cards(r).Search(q).Limit(searchLimit))
		if err != nil {
			return web.Fail(err)
		}
		byStandfirst, err := listCards(r, cards(r).Where("standfirst", pannier.Contains, q).Limit(searchLimit))
		if err != nil {
			return web.Fail(err)
		}
		seen := map[any]bool{}
		for _, a := range append(byTitle.Items, byStandfirst.Items...) {
			if !seen[a["id"]] {
				seen[a["id"]] = true
				data.Articles = append(data.Articles, a)
			}
		}
		slices.SortStableFunc(data.Articles, func(a, b store.Record) int {
			ta, _ := asTime(a["date"])
			tb, _ := asTime(b["date"])
			return tb.Compare(ta)
		})
		data.Articles = data.Articles[:min(len(data.Articles), searchLimit)]
	}
	if len(data.Articles) == 0 {
		var err error
		if data.Topics, err = topics(r, true); err != nil {
			return web.Fail(err)
		}
	}
	title, err := text(r, "search")
	if err != nil {
		return web.Fail(err)
	}
	cms := pannier.From(r)
	meta, err := cms.Site().SEOPage(r, seo.Page{Title: title, Locale: pannier.LocaleOf(r), NoIndex: true})
	if err != nil {
		return web.Fail(err)
	}
	if data.Layout, err = newLayout(r, meta, false); err != nil {
		return web.Fail(err)
	}
	// The switcher keeps the search in the other language.
	for i, l := range data.Languages {
		if !l.Current {
			data.Languages[i].URL = strings.TrimSuffix(l.URL, "/") + "/search"
			if l.URL == "/" {
				data.Languages[i].URL = "/search"
			}
			if q != "" {
				data.Languages[i].URL += "?q=" + urlQuery(q)
			}
		}
	}
	return web.View("search", data)
}

// PagePage is the data of the page view.
type PagePage struct {
	Layout
	Page store.Record
}

// Page shows a page built from blocks, such as About, at its path in the
// tree of pages: /pages/about, /pages/about/privacy.
func Page(r *web.Request) *web.Response {
	c, preview := reader(r)
	page, err := c.Collection("pages").
		Locale(pannier.LocaleOf(r)).
		Expand("sections.image", "sections.images.image", "sections.articles", "sections.articles.cover", "sections.articles.author", "sections.articles.tags").
		Draft(preview).
		AtPath(r, r.PathValue("path"))
	if err != nil {
		return failed(r, err)
	}
	meta, _ := page[pannier.SEOKey].(*seo.Meta)
	layout, err := newLayout(r, meta, preview)
	if err != nil {
		return web.Fail(err)
	}
	// A page with a form of its own, such as Contact or Newsletter, ends
	// without the newsletter box.
	for _, s := range records(page["sections"]) {
		if s["_type"] == "form" {
			layout.Newsletter, layout.Subscribe = false, false
		}
	}
	return web.View("page", PagePage{Layout: layout, Page: page})
}
