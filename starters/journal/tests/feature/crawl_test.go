package feature_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier/starters/journal/content"
	"github.com/panniercms/pannier/starters/journal/tests"
)

var (
	hrefs  = regexp.MustCompile(`<a [^>]*href="([^"]+)"`)
	images = regexp.MustCompile(`<img [^>]*>`)
	srcs   = regexp.MustCompile(`\ssrc="([^"]+)"`)
)

// Every link from the home page leads to a page that answers, every
// image has alt text (empty for decorative ones) and loads, in every
// theme.
func TestCrawlFromEachHomePage(t *testing.T) {
	client := tests.Seeded(t)
	for _, theme := range content.Themes {
		useTheme(t, client, theme)
		t.Run(theme, func(t *testing.T) { crawl(t, client) })
	}
}

func crawl(t *testing.T, client *laraveltest.Client) {
	seen := map[string]bool{}
	queue := []string{"/"}
	loaded := map[string]bool{}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		if seen[path] {
			continue
		}
		seen[path] = true
		res := client.Get(path)
		if res.Status != http.StatusOK {
			t.Errorf("%s: %d", path, res.Status)
			continue
		}
		if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
			continue
		}
		for _, img := range imgTags(res.Body) {
			if !strings.Contains(img, ` alt="`) {
				t.Errorf("%s: an image has no alt: %s", path, img)
			}
			if m := srcs.FindStringSubmatch(img); m != nil {
				loaded[m[1]] = true
			}
		}
		for _, m := range hrefs.FindAllStringSubmatch(res.Body, -1) {
			if next, ok := internal(m[1]); ok && !seen[next] {
				queue = append(queue, next)
			}
		}
	}
	// Every article, topic, author and page, the lists of them, the
	// archive, search and the feeds.
	if len(seen) < 40 {
		t.Errorf("the crawl reached %d pages; expected every article, topic, author and page: %v", len(seen), seen)
	}
	for _, want := range []string{"/tags", "/authors", "/archive", "/search", "/pages/about/privacy", "/pages/about/image-credits", "/pages/newsletter", "/articles?page=2", "/tags/space/feed.xml", "/authors/grace-hopper/feed.xml"} {
		if !seen[want] {
			t.Errorf("no link leads to %s", want)
		}
	}
	t.Logf("the crawl reached %d pages", len(seen))
	for src := range loaded {
		if next, ok := internal(src); ok {
			if res := client.Get(next); res.Status != http.StatusOK {
				t.Errorf("image %s: %d", src, res.Status)
			}
		}
	}
}

func imgTags(body string) []string { return images.FindAllString(body, -1) }

// internal returns the path of a link to this site, without its fragment.
// Links to the admin and to other sites are left out.
func internal(href string) (string, bool) {
	href = strings.ReplaceAll(href, "&amp;", "&")
	u, err := url.Parse(href)
	if err != nil || (u.Host != "" && u.Host != "example.com") || (u.Scheme != "" && u.Scheme != "http") {
		return "", false
	}
	if u.Path == "" || strings.HasPrefix(u.Path, "/admin") {
		return "", false
	}
	p := u.Path
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return p, true
}

// The home page, its stylesheets, its font and the images it loads first
// stay under 300 KB (ADR 0037's budget) in every theme. Lazy images below
// the fold are not counted, as a browser does not fetch them until they
// come near; a browser's own measure of every page at 390 px, 1×, 2× and
// 3×, lazy images in reach included, is scripts/journal-themes.sh, with
// its results in the starter's README.
func TestTheHomePageIsLight(t *testing.T) {
	client := tests.Seeded(t)
	for _, theme := range content.Themes {
		useTheme(t, client, theme)
		for _, home := range []string{"/"} {
			homeWeight(t, client, theme, home)
		}
	}
}

var preloads = regexp.MustCompile(`<link rel="(?:preload|stylesheet)" href="([^"]+)"`)

func homeWeight(t *testing.T, client *laraveltest.Client, theme, home string) {
	{
		res := client.Get(home).AssertOK()
		total := len(res.Body)
		for _, m := range preloads.FindAllStringSubmatch(res.Body, -1) {
			total += len(client.Get(m[1]).AssertOK().Body)
		}
		for _, img := range imgTags(res.Body) {
			if strings.Contains(img, `loading="lazy"`) {
				continue
			}
			if m := srcs.FindStringSubmatch(img); m != nil {
				if p, ok := internal(m[1]); ok {
					total += len(client.Get(p).AssertOK().Body)
				}
			}
		}
		if total > 300_000 {
			t.Errorf("%s %s weighs %d bytes before lazy images; the budget is 300 KB", theme, home, total)
		}
		t.Logf("%s %s: %d bytes before lazy images", theme, home, total)
	}
}
