// Package redirects holds what the redirects of ADR 0033 (phase 3) are made
// of without a database or HTTP: the collection pannier/redirects returns,
// which collections it returned, how paths are normalised, and the
// in-memory table a request is matched against. pannier/redirects holds the
// public names; the root package loads the table, keeps it fresh and
// serves it.
package redirects

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/panniercms/pannier/schema"
)

// Name is the collection's name, unless the application renames it.
const Name = "redirects"

// How a rule's From matches a path.
const (
	Exact  = "exact"
	Prefix = "prefix"
	Regex  = "regex"
)

// Where a rule came from.
const (
	Manual    = "manual"
	Automatic = "automatic"
)

// Gone is the status of a rule that answers "410 Gone" instead of
// redirecting.
const Gone = 410

// Statuses are the statuses a rule may answer with: 301 and 308 are
// permanent, 302 and 307 temporary, 410 says the page is gone for good.
var Statuses = []string{"301", "302", "307", "308", "410"}

// The fields of the collection, by name.
const (
	FieldFrom     = "from"
	FieldMatch    = "match"
	FieldTo       = "to"
	FieldToRecord = "to_record"
	FieldStatus   = "status"
	FieldSource   = "source"
	FieldForce    = "force"
	FieldNote     = "note"
	FieldLocale   = "locale"
)

// MaxLocale is the longest locale code a rule's Language holds.
const MaxLocale = 35

// MaxPath is the longest From or To.
const MaxPath = 1000

// Collection returns a new redirects collection: one rule per record.
func Collection() *schema.Collection {
	return &schema.Collection{
		Name:       Name,
		Label:      "Redirects",
		Singular:   "Redirect",
		TitleField: FieldFrom,
		Fields: []*schema.Field{
			// From is unique per Language, which the check on save enforces.
			schema.Text(FieldFrom, schema.Required, schema.Max(MaxPath), schema.Label("From"),
				schema.Help("The address that moved, as a path such as /blog/old-post. For a regular expression, the pattern the whole path must match.")),
			schema.Select(FieldMatch, []string{Exact, Prefix, Regex}, schema.Required, schema.Default(Exact), schema.Label("Match"),
				schema.Help("Exact matches the path alone; prefix also every path under it, keeping the rest; regex a Go regular expression, with $1 in To for its first group.")),
			schema.Text(FieldTo, schema.Max(MaxPath), schema.Label("To"),
				schema.Help("A path on the site, such as /articles/new-post, or a full address. Leave it empty to choose a page instead.")),
			schema.Text(FieldToRecord, schema.Max(200), schema.Label("To page"),
				schema.Help("A page on the site. The redirect follows it when its address changes again.")),
			schema.Text(FieldLocale, schema.Max(MaxLocale), schema.Label("Language"), schema.Sidebar,
				schema.Help("The language whose pages the redirect applies to: the one whose address (host and path) a request is on. Leave it empty for every language.")),
			schema.Select(FieldStatus, Statuses, schema.Required, schema.Default("301"), schema.Label("Status"), schema.Sidebar,
				schema.Help("301 and 308 are permanent; 302 and 307 temporary; 410 says the page is gone for good.")),
			schema.Select(FieldSource, []string{Manual, Automatic}, schema.Required, schema.Default(Manual), schema.Label("Source"), schema.Sidebar,
				schema.Help("Automatic redirects are added when a published page's address changes.")),
			schema.Boolean(FieldForce, schema.Label("Before the site's own pages"), schema.Sidebar,
				schema.Help("Applies even when the site has a page at this address. Exact redirects only.")),
			schema.LongText(FieldNote, schema.Max(2000), schema.Label("Note"), schema.Help("Why the redirect exists.")),
		},
		Columns: []string{FieldMatch, FieldLocale, FieldStatus, FieldSource},
	}
}

// CanonicalPath writes a decoded path the one way redirects compare paths:
// without a trailing slash, except the root, and percent-encoded as Go
// encodes a path.
func CanonicalPath(decoded string) string {
	for len(decoded) > 1 && strings.HasSuffix(decoded, "/") {
		decoded = decoded[:len(decoded)-1]
	}
	if decoded == "" {
		decoded = "/"
	}
	return (&url.URL{Path: decoded}).EscapedPath()
}

// NormalizePath returns a rule's From (or a path To) as redirects store
// it: a path starting with /, with no host, fragment or trailing slash,
// percent-encoding canonical, and its query string only if one was
// written. An absolute http(s) address loses its scheme and host. It
// reports false for anything that is not a path.
func NormalizePath(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && u.Scheme != "" {
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", false
		}
		s = u.EscapedPath()
		if u.RawQuery != "" {
			s += "?" + u.RawQuery
		}
		if s == "" {
			s = "/"
		}
	}
	s, _, _ = strings.Cut(s, "#")
	path, query, _ := strings.Cut(s, "?")
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, " \t\r\n") {
		return "", false
	}
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return "", false
	}
	out := CanonicalPath(decoded)
	if query != "" {
		out += "?" + query
	}
	return out, true
}

// IsAbsolute reports whether s is an absolute http or https address.
func IsAbsolute(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// CompileRegex compiles a regex rule's From: Go's RE2, anchored at both
// ends, matched against the decoded path.
func CompileRegex(from string) (*regexp.Regexp, error) {
	return regexp.Compile(`^(?:` + from + `)$`)
}

// ParseRef splits a To page, "collection:id".
func ParseRef(ref string) (collection, id string, ok bool) {
	collection, id, ok = strings.Cut(strings.TrimSpace(ref), ":")
	return collection, id, ok && collection != "" && id != "" && !strings.ContainsAny(id, ": /")
}

// Rule is one redirect, as the table holds it.
type Rule struct {
	ID    string
	From  string
	Match string
	// To is a path or an absolute address; Ref a record, "collection:id".
	// A 410 has neither.
	To     string
	Ref    string
	Status int
	Force  bool
	// Locale is the code of the only locale whose requests the rule
	// applies to, or "" for every locale.
	Locale string

	re *regexp.Regexp
}

// AppliesIn reports whether the rule applies to a request in locale.
func (r *Rule) AppliesIn(locale string) bool { return r.Locale == "" || r.Locale == locale }

// Permanent reports whether the rule's redirect is permanent (301, 308).
func (r *Rule) Permanent() bool { return r.Status == 301 || r.Status == 308 }

// RuleFrom reads a rule from a record's values, as the database or a
// version holds them. It reports false for a record that is not a
// usable rule (no From, a regex that does not compile).
func RuleFrom(id string, values map[string]any) (Rule, bool) {
	text := func(key string) string {
		s, _ := values[key].(string)
		return strings.TrimSpace(s)
	}
	r := Rule{ID: id, From: text(FieldFrom), Match: text(FieldMatch), To: text(FieldTo), Ref: text(FieldToRecord), Locale: text(FieldLocale)}
	if r.Match == "" {
		r.Match = Exact
	}
	r.Status, _ = strconv.Atoi(text(FieldStatus))
	if r.Status == 0 {
		r.Status = 301
	}
	switch v := values[FieldForce].(type) {
	case bool:
		r.Force = v
	case int64:
		r.Force = v != 0
	case int:
		r.Force = v != 0
	}
	if r.From == "" {
		return r, false
	}
	if r.Match == Regex {
		re, err := CompileRegex(r.From)
		if err != nil {
			return r, false
		}
		r.re = re
	}
	return r, true
}

// Table matches paths against the rules: exact rules in a map, prefix
// rules longest first, regex rules last. A rule with a locale is only
// considered for requests in that locale, and among rules with the same
// From the one for the request's locale comes before the one for every
// locale.
type Table struct {
	exact  map[string][]*Rule
	prefix []*Rule
	regex  []*Rule
	n      int
	// Version identifies what the table was loaded from, such as an ETag.
	Version string
}

// specificFirst orders two rules with the same From: the one with a
// locale first.
func specificFirst(a, b *Rule) int {
	switch {
	case a.Locale != "" && b.Locale == "":
		return -1
	case a.Locale == "" && b.Locale != "":
		return 1
	}
	return 0
}

// NewTable builds a table from rules.
func NewTable(rules []Rule) *Table {
	t := &Table{exact: make(map[string][]*Rule, len(rules))}
	first := map[string]int{} // a regex's From → where it first appears
	for i := range rules {
		r := &rules[i]
		switch r.Match {
		case Prefix:
			t.prefix = append(t.prefix, r)
		case Regex:
			if r.re == nil {
				re, err := CompileRegex(r.From)
				if err != nil {
					continue
				}
				r.re = re
			}
			if _, ok := first[r.From]; !ok {
				first[r.From] = len(t.regex)
			}
			t.regex = append(t.regex, r)
		default:
			t.exact[r.From] = append(t.exact[r.From], r)
		}
		t.n++
	}
	for _, list := range t.exact {
		slices.SortStableFunc(list, specificFirst)
	}
	slices.SortStableFunc(t.prefix, func(a, b *Rule) int {
		if d := len(b.From) - len(a.From); d != 0 {
			return d
		}
		return specificFirst(a, b)
	})
	slices.SortStableFunc(t.regex, func(a, b *Rule) int {
		if d := first[a.From] - first[b.From]; d != 0 {
			return d
		}
		return specificFirst(a, b)
	})
	return t
}

// Len returns how many rules the table holds.
func (t *Table) Len() int { return t.n }

// Hit is a rule that matched a path, and where it sends it: Target is To,
// with the rest of the path for a prefix rule and the groups filled in for
// a regex. For a rule with a Ref, Target is empty and Rest holds what a
// prefix rule adds after the record's address.
type Hit struct {
	Rule   *Rule
	Target string
	Rest   string
}

// pick returns the first rule of list that applies in locale, or nil.
func pick(list []*Rule, locale string) *Rule {
	for _, r := range list {
		if r.AppliesIn(locale) {
			return r
		}
	}
	return nil
}

// Exact returns the exact rule for a path and query (as the request has
// them, the path decoded) in locale, or nil.
func (t *Table) Exact(path, rawQuery, locale string) *Rule {
	key := CanonicalPath(path)
	if rawQuery != "" {
		if r := pick(t.exact[key+"?"+rawQuery], locale); r != nil {
			return r
		}
	}
	return pick(t.exact[key], locale)
}

// Match finds the rule for a decoded path and its raw query string, in a
// request in locale: an exact rule (with the query, then without), the
// longest prefix rule, then the first regex rule that matches, in the
// order NewTable was given them (the order they were created in, as
// Pannier loads them). At each step a rule for locale wins over one for
// every locale with the same From.
func (t *Table) Match(path, rawQuery, locale string) (Hit, bool) {
	if r := t.Exact(path, rawQuery, locale); r != nil {
		return Hit{Rule: r, Target: r.To}, true
	}
	key := CanonicalPath(path)
	for _, r := range t.prefix {
		from := r.From
		if !r.AppliesIn(locale) || (from != "/" && key != from && !strings.HasPrefix(key, from+"/")) {
			continue
		}
		rest := key[len(from):]
		if from == "/" {
			rest = key
			if rest == "/" {
				rest = ""
			}
		}
		if r.Ref != "" {
			return Hit{Rule: r, Rest: rest}, true
		}
		return Hit{Rule: r, Target: OnSite(joinPath(r.To, rest))}, true
	}
	if len(t.regex) > 0 {
		decoded := path
		for len(decoded) > 1 && strings.HasSuffix(decoded, "/") {
			decoded = decoded[:len(decoded)-1]
		}
		for _, r := range t.regex {
			if !r.AppliesIn(locale) {
				continue
			}
			m := r.re.FindStringSubmatchIndex(decoded)
			if m == nil {
				continue
			}
			if r.Ref != "" || r.Status == Gone {
				return Hit{Rule: r}, true
			}
			return Hit{Rule: r, Target: OnSite(string(r.re.ExpandString(nil, r.To, decoded, m)))}, true
		}
	}
	return Hit{}, false
}

// OnSite keeps a target that is a path on this site: one that starts with
// "/" or a backslash loses every leading slash, backslash, tab and line
// break but one "/". A browser reads "//host/x", "/\host/x" and "/<tab>/host/x"
// as an address on another host, and the request's path, which prefix and
// regex rules copy into the target, may begin that way: "/old//evil.example"
// or "/old/%2Fevil.example". An address with a scheme is left alone.
func OnSite(target string) string {
	if !strings.HasPrefix(target, "/") && !strings.HasPrefix(target, `\`) {
		return target
	}
	return "/" + strings.TrimLeft(target, "/\\\t\r\n")
}

// joinPath adds the rest of a path to a target, which may be a path or an
// address, before its query.
func joinPath(to, rest string) string {
	if rest == "" {
		return to
	}
	base, query, hasQuery := strings.Cut(to, "?")
	out := strings.TrimRight(base, "/") + rest
	if hasQuery {
		out += "?" + query
	}
	return out
}

// Chain follows an exact rule's To through other exact rules, as serving
// does for a request in locale, and returns the paths it passes through
// after To (empty when To leads nowhere further). hops limits how far it
// goes. It stops at a rule with a Ref, a 410 or a target off the site.
// site turns a target, reached from a page in a locale, into a path on
// the site and the locale of that address, or reports false.
func (t *Table) Chain(r *Rule, locale string, hops int, site func(to, locale string) (string, string, bool)) []string {
	var through []string
	seen := map[*Rule]bool{r: true}
	next := r
	for range hops {
		if next.Ref != "" || next.Status == Gone || next.To == "" {
			break
		}
		path, at, ok := site(next.To, locale)
		if !ok {
			break
		}
		p, q, _ := strings.Cut(path, "?")
		decoded, err := url.PathUnescape(p)
		if err != nil {
			break
		}
		following := t.Exact(decoded, q, at)
		if following == nil || seen[following] {
			break
		}
		through = append(through, following.From)
		seen[following] = true
		next, locale = following, at
	}
	return through
}

// provided remembers the collections pannier/redirects returned, so an
// application may rename one and Pannier still knows it.
var provided sync.Map

// Provide records that c is a redirects collection pannier/redirects
// returned.
func Provide(c *schema.Collection) { provided.Store(c, true) }

// Provided reports whether c is a collection Provide recorded.
func Provided(c *schema.Collection) bool {
	if c == nil {
		return false
	}
	_, ok := provided.Load(c)
	return ok
}

// skipAuto is the context key of SkipAuto.
type skipAuto struct{}

// SkipAuto returns a context whose publishes add no automatic redirect.
// pannier/redirects gives it to sites as WithoutAuto; the root reads it
// with AutoSkipped.
func SkipAuto(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipAuto{}, true)
}

// AutoSkipped reports whether ctx came from SkipAuto.
func AutoSkipped(ctx context.Context) bool {
	skip, _ := ctx.Value(skipAuto{}).(bool)
	return skip
}
