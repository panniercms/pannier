package mailsettings

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/panniercms/pannier/i18n"
)

// The Domain check (ADR 0035, section 6): the From domain's SPF, DKIM and
// DMARC records, read with the server's own resolver and sent to no one
// else. Pannier signs nothing itself; the check only says what the DNS
// holds and what mailbox providers will make of it.

// Resolver reads TXT records. *net.Resolver is one; tests use a fake.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// DefaultResolver is the server's resolver.
var DefaultResolver Resolver = net.DefaultResolver

// DomainTimeout bounds each of the three checks.
const DomainTimeout = 5 * time.Second

// SPFLookupLimit is RFC 7208's limit on the DNS lookups one SPF check may
// need.
const SPFLookupLimit = 10

// The statuses of a check's result.
const (
	DomainOK   = "ok"
	DomainWarn = "warn"
	DomainFail = "fail"
	DomainInfo = "info"
)

// DomainCheck is one result of the Domain check.
type DomainCheck struct {
	// Check is spf, dkim or dmarc.
	Check string `json:"check"`
	// Status is ok, warn, fail or info.
	Status string `json:"status"`
	// Code names the result, such as spf.too_many_lookups.
	Code string `json:"code"`
	// Name is the DNS name read.
	Name string `json:"name"`
	// Records are the records found there.
	Records []string `json:"records"`
	// Lookups is the SPF record's DNS lookup count.
	Lookups int `json:"lookups,omitempty"`
	// Message says the result in a sentence.
	Message i18n.Message `json:"-"`
}

// DomainReport is the Domain check of one domain.
type DomainReport struct {
	Domain   string        `json:"domain"`
	Kind     string        `json:"kind"`
	Selector string        `json:"selector"`
	Checks   []DomainCheck `json:"checks"`
}

// providerSPF is the SPF include each provider asks for, when the site
// sets a custom return path (from the providers' guides, from memory).
var providerSPF = map[string]string{
	KindSES:      "amazonses.com",
	KindResend:   "amazonses.com",
	KindPostmark: "spf.mtasv.net",
	KindMailgun:  "mailgun.org",
}

// providerSelector is the DKIM selector a provider fixes.
var providerSelector = map[string]string{KindResend: "resend"}

// ProviderSelector is the DKIM selector kind's provider fixes, or "".
func ProviderSelector(kind string) string { return providerSelector[kind] }

// DomainOf is the domain of an address, lower-cased.
func DomainOf(address string) string {
	_, domain, ok := strings.Cut(strings.TrimSpace(address), "@")
	if !ok {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(domain), ".")
}

// CheckDomain checks domain's SPF, DKIM and DMARC records, for a
// connection of kind and the DKIM selector typed (when the provider fixes
// none).
func CheckDomain(ctx context.Context, r Resolver, domain, kind, selector string) DomainReport {
	if r == nil {
		r = DefaultResolver
	}
	selector = strings.TrimSpace(selector)
	if selector == "" {
		selector = providerSelector[kind]
	}
	rep := DomainReport{Domain: domain, Kind: kind, Selector: selector}
	rep.Checks = append(rep.Checks, checkSPF(ctx, r, domain, kind), checkDKIM(ctx, r, domain, selector), checkDMARC(ctx, r, domain))
	return rep
}

// lookup reads name's TXT records within DomainTimeout. A name with no
// records, or that does not exist, is no records and no error.
func lookup(ctx context.Context, r Resolver, name string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, DomainTimeout)
	defer cancel()
	records, err := r.LookupTXT(ctx, name)
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return nil, nil
	}
	return records, err
}

// withVersion keeps the records that start with the version tag v, such as
// v=spf1, case apart.
func withVersion(records []string, v string) []string {
	var out []string
	for _, rec := range records {
		rec = strings.TrimSpace(rec)
		lower := strings.ToLower(rec)
		if lower == v || strings.HasPrefix(lower, v+" ") || strings.HasPrefix(lower, v+";") {
			out = append(out, rec)
		}
	}
	return out
}

func checkSPF(ctx context.Context, r Resolver, domain, kind string) DomainCheck {
	c := DomainCheck{Check: "spf", Name: domain, Records: []string{}}
	records, err := lookup(ctx, r, domain)
	if err != nil {
		return c.result(DomainInfo, "spf.lookup_failed", i18n.M("server.mail.domain.lookupFailed", "name", domain))
	}
	spf := withVersion(records, "v=spf1")
	c.Records = append(c.Records, spf...)
	switch len(spf) {
	case 0:
		return c.result(DomainFail, "spf.missing", i18n.M("server.mail.domain.spfMissing", "domain", domain))
	case 1:
	default:
		return c.result(DomainFail, "spf.multiple", i18n.M("server.mail.domain.spfMultiple", "domain", domain, "count", len(spf)))
	}
	w := spfWalk{ctx: ctx, r: r, seen: map[string]bool{domain: true}}
	w.count(spf[0], 0)
	c.Lookups = w.lookups
	if w.lookups > SPFLookupLimit {
		return c.result(DomainFail, "spf.too_many_lookups", i18n.M("server.mail.domain.spfTooMany", "count", w.lookups, "limit", SPFLookupLimit))
	}
	if allowsAll(spf[0]) {
		return c.result(DomainWarn, "spf.allows_all", i18n.M("server.mail.domain.spfAllowsAll", "domain", domain))
	}
	if include, ok := providerSPF[kind]; ok {
		if !slices.Contains(w.includes, include) {
			return c.result(DomainInfo, "spf.provider_missing", i18n.M("server.mail.domain.spfProviderMissing", "include", include, "count", w.lookups))
		}
	}
	return c.result(DomainOK, "spf.ok", i18n.M("server.mail.domain.spfOK", "domain", domain, "count", w.lookups))
}

func (c DomainCheck) result(status, code string, m i18n.Message) DomainCheck {
	c.Status, c.Code, c.Message = status, code, m
	return c
}

// spfWalk counts an SPF record's DNS lookups, following include and
// redirect into the records they name (RFC 7208, section 4.6.4).
type spfWalk struct {
	ctx      context.Context
	r        Resolver
	lookups  int
	includes []string
	seen     map[string]bool
}

func (w *spfWalk) count(record string, depth int) {
	for _, term := range strings.Fields(record)[1:] {
		term = strings.ToLower(term)
		// A qualifier (+ - ~ ?) does not change the count.
		mech := strings.TrimLeft(term, "+-~?")
		name, value, _ := strings.Cut(mech, ":")
		if n, v, ok := strings.Cut(mech, "="); ok && !strings.Contains(n, ":") {
			name, value = n, v
		}
		if before, _, ok := strings.Cut(name, "/"); ok {
			name = before
		}
		switch name {
		case "include", "redirect":
			w.lookups++
			w.includes = append(w.includes, value)
			w.follow(value, depth)
		case "a", "mx", "ptr", "exists":
			w.lookups++
		}
		if w.lookups > SPFLookupLimit {
			return
		}
	}
}

// follow counts the lookups of the record at name, once each, up to ten
// levels deep. A name with a macro cannot be followed.
func (w *spfWalk) follow(name string, depth int) {
	if name == "" || strings.Contains(name, "%") || w.seen[name] || depth >= SPFLookupLimit {
		return
	}
	w.seen[name] = true
	records, err := lookup(w.ctx, w.r, name)
	if err != nil {
		return
	}
	if spf := withVersion(records, "v=spf1"); len(spf) == 1 {
		w.count(spf[0], depth+1)
	}
}

// allowsAll reports whether the record ends with +all (or a bare all),
// which lets any server send for the domain.
func allowsAll(record string) bool {
	for _, term := range strings.Fields(strings.ToLower(record)) {
		if term == "all" || term == "+all" {
			return true
		}
	}
	return false
}

// tags parses a DKIM or DMARC record's tag=value list.
func tags(record string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(record, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if _, dup := out[k]; !dup {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

func checkDKIM(ctx context.Context, r Resolver, domain, selector string) DomainCheck {
	c := DomainCheck{Check: "dkim", Records: []string{}}
	if selector == "" {
		return c.result(DomainInfo, "dkim.no_selector", i18n.M("server.mail.domain.dkimNoSelector"))
	}
	c.Name = selector + "._domainkey." + domain
	records, err := lookup(ctx, r, c.Name)
	if err != nil {
		return c.result(DomainInfo, "dkim.lookup_failed", i18n.M("server.mail.domain.lookupFailed", "name", c.Name))
	}
	var keys []string
	for _, rec := range records {
		t := tags(rec)
		if v, ok := t["v"]; ok && !strings.EqualFold(v, "DKIM1") {
			continue
		}
		if _, ok := t["p"]; ok {
			keys = append(keys, strings.TrimSpace(rec))
		}
	}
	c.Records = append(c.Records, keys...)
	switch {
	case len(keys) == 0 && len(records) > 0:
		c.Records = append(c.Records, records...)
		return c.result(DomainFail, "dkim.invalid", i18n.M("server.mail.domain.dkimInvalid", "name", c.Name))
	case len(keys) == 0:
		return c.result(DomainFail, "dkim.missing", i18n.M("server.mail.domain.dkimMissing", "name", c.Name))
	case len(keys) > 1:
		return c.result(DomainFail, "dkim.multiple", i18n.M("server.mail.domain.dkimMultiple", "name", c.Name, "count", len(keys)))
	}
	t := tags(keys[0])
	if strings.ReplaceAll(t["p"], " ", "") == "" {
		return c.result(DomainFail, "dkim.revoked", i18n.M("server.mail.domain.dkimRevoked", "name", c.Name))
	}
	algorithm := strings.ToLower(t["k"])
	if algorithm == "" {
		algorithm = "rsa"
	}
	if algorithm != "rsa" && algorithm != "ed25519" {
		return c.result(DomainWarn, "dkim.unknown_algorithm", i18n.M("server.mail.domain.dkimAlgorithm", "name", c.Name, "algorithm", algorithm))
	}
	return c.result(DomainOK, "dkim.ok", i18n.M("server.mail.domain.dkimOK", "name", c.Name, "algorithm", strings.ToUpper(algorithm)))
}

// dmarcPolicies are DMARC's policies.
var dmarcPolicies = []string{"none", "quarantine", "reject"}

func checkDMARC(ctx context.Context, r Resolver, domain string) DomainCheck {
	c := DomainCheck{Check: "dmarc", Records: []string{}}
	// A domain without a record of its own is covered by its parent's (the
	// organizational domain), down to two labels.
	var dmarc []string
	for d := domain; ; {
		c.Name = "_dmarc." + d
		records, err := lookup(ctx, r, c.Name)
		if err != nil {
			return c.result(DomainInfo, "dmarc.lookup_failed", i18n.M("server.mail.domain.lookupFailed", "name", c.Name))
		}
		if dmarc = withVersion(records, "v=dmarc1"); len(dmarc) > 0 {
			break
		}
		_, parent, ok := strings.Cut(d, ".")
		if !ok || !strings.Contains(parent, ".") {
			c.Name = "_dmarc." + domain
			break
		}
		d = parent
	}
	c.Records = append(c.Records, dmarc...)
	switch len(dmarc) {
	case 0:
		return c.result(DomainWarn, "dmarc.missing", i18n.M("server.mail.domain.dmarcMissing", "domain", domain))
	case 1:
	default:
		return c.result(DomainFail, "dmarc.multiple", i18n.M("server.mail.domain.dmarcMultiple", "name", c.Name, "count", len(dmarc)))
	}
	policy := strings.ToLower(tags(dmarc[0])["p"])
	switch {
	case !slices.Contains(dmarcPolicies, policy):
		return c.result(DomainFail, "dmarc.invalid", i18n.M("server.mail.domain.dmarcInvalid", "name", c.Name))
	case policy == "none":
		return c.result(DomainWarn, "dmarc.none", i18n.M("server.mail.domain.dmarcNone", "name", c.Name))
	}
	return c.result(DomainOK, "dmarc.ok", i18n.M("server.mail.domain.dmarcOK", "name", c.Name, "policy", policy))
}

// Domain is the domain the Domain check reads: the From address's in the
// settings, else Laravel Go's configured sender's.
func (s Settings) Domain(env *Env) string {
	if d := DomainOf(s.FromAddress); d != "" {
		return d
	}
	if env != nil {
		return DomainOf(env.DefaultFrom.Email)
	}
	return ""
}

// CheckDomain runs the Domain check for the saved settings: the From
// domain, the primary connection's kind and the saved DKIM selector. With
// no domain it returns a report without checks.
func (t *Tester) CheckDomain(ctx context.Context) (DomainReport, error) {
	s, err := Load(ctx, t.Transport.Env)
	if err != nil {
		return DomainReport{}, err
	}
	domain := s.Domain(t.Transport.Env)
	kind := ""
	if s.Connection != nil {
		kind = s.Connection.Kind
	}
	if domain == "" {
		return DomainReport{Kind: kind, Selector: s.DKIMSelector, Checks: []DomainCheck{}}, nil
	}
	return CheckDomain(ctx, t.Resolver, domain, kind, s.DKIMSelector), nil
}
