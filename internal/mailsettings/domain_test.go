package mailsettings

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/panniercms/pannier/i18n"
)

// fakeResolver answers TXT lookups from a map; a name it does not know
// does not exist, and a name in fail times out. It makes no network call.
type fakeResolver struct {
	records map[string][]string
	fail    map[string]bool
	asked   []string
}

func (f *fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	f.asked = append(f.asked, name)
	if f.fail[name] {
		return nil, &net.DNSError{Err: "i/o timeout", Name: name, IsTimeout: true}
	}
	if r, ok := f.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func find(t *testing.T, rep DomainReport, check string) DomainCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Check == check {
			return c
		}
	}
	t.Fatalf("no %s result in %+v", check, rep)
	return DomainCheck{}
}

func TestSPFCountsLookupsThroughIncludes(t *testing.T) {
	r := &fakeResolver{records: map[string][]string{
		"example.com":        {"google-site-verification=abc", "v=spf1 include:_spf.a.example mx a:mail.example.com/24 ip4:192.0.2.1 -all"},
		"_spf.a.example":     {"v=spf1 include:_spf.b.example redirect=_spf.c.example"},
		"_spf.b.example":     {"v=spf1 ip4:198.51.100.0/24 exists:%{i}.bl.example ~all"},
		"_spf.c.example":     {"v=spf1 ptr ?all"},
		"_dmarc.example.com": {"v=DMARC1; p=reject; rua=mailto:d@example.com"},
	}}
	rep := CheckDomain(context.Background(), r, "example.com", KindSMTP, "")
	spf := find(t, rep, "spf")
	// include, mx, a; then include and redirect in _spf.a; exists in
	// _spf.b; ptr in _spf.c: 7.
	if spf.Status != DomainOK || spf.Lookups != 7 || spf.Code != "spf.ok" {
		t.Fatalf("spf = %+v, want ok with 7 lookups", spf)
	}
	if len(spf.Records) != 1 || !strings.HasPrefix(spf.Records[0], "v=spf1 include:_spf.a") {
		t.Fatalf("the record found is %v", spf.Records)
	}
	if got := i18n.English(spf.Message); got != "example.com has one SPF record, which needs 7 DNS lookups." {
		t.Fatalf("message %q", got)
	}
}

func TestSPFProblems(t *testing.T) {
	var many []string
	records := map[string][]string{}
	for i := range 11 {
		name := fmt.Sprintf("_spf%d.example", i)
		many = append(many, "include:"+name)
		records[name] = []string{"v=spf1 ip4:192.0.2.1 -all"}
	}
	records["many.example"] = []string{"v=spf1 " + strings.Join(many, " ") + " -all"}
	records["two.example"] = []string{"v=spf1 -all", "v=spf1 mx -all"}
	records["open.example"] = []string{"v=spf1 mx +all"}
	records["bare.example"] = []string{"v=spf1 all"}
	records["postmark.example"] = []string{"v=spf1 include:_spf0.example -all"}
	records["mtasv.example"] = []string{"v=spf1 include:spf.mtasv.net -all"}
	r := &fakeResolver{records: records, fail: map[string]bool{"slow.example": true}}
	cases := []struct {
		domain, kind, status, code string
	}{
		{"none.example", KindSMTP, DomainFail, "spf.missing"},
		{"two.example", KindSMTP, DomainFail, "spf.multiple"},
		{"many.example", KindSMTP, DomainFail, "spf.too_many_lookups"},
		{"open.example", KindSMTP, DomainWarn, "spf.allows_all"},
		{"bare.example", KindSMTP, DomainWarn, "spf.allows_all"},
		{"postmark.example", KindPostmark, DomainInfo, "spf.provider_missing"},
		{"mtasv.example", KindPostmark, DomainOK, "spf.ok"},
		{"slow.example", KindSMTP, DomainInfo, "spf.lookup_failed"},
	}
	for _, c := range cases {
		got := find(t, CheckDomain(context.Background(), r, c.domain, c.kind, ""), "spf")
		if got.Status != c.status || got.Code != c.code {
			t.Errorf("%s: spf = %s %s, want %s %s", c.domain, got.Status, got.Code, c.status, c.code)
		}
	}
	if got := find(t, CheckDomain(context.Background(), r, "many.example", KindSMTP, ""), "spf"); got.Lookups <= SPFLookupLimit {
		t.Errorf("many includes counted %d lookups", got.Lookups)
	}
}

// The walk stops at a loop and at a macro, and never asks the same name
// twice.
func TestSPFWalkStopsAtLoops(t *testing.T) {
	r := &fakeResolver{records: map[string][]string{
		"loop.example":   {"v=spf1 include:a.loop.example -all"},
		"a.loop.example": {"v=spf1 include:loop.example include:%{d}.macro.example"},
	}}
	got := find(t, CheckDomain(context.Background(), r, "loop.example", KindSMTP, ""), "spf")
	if got.Lookups != 3 || got.Status != DomainOK {
		t.Fatalf("spf = %+v, want 3 lookups", got)
	}
	seen := map[string]int{}
	for _, n := range r.asked {
		seen[n]++
	}
	if seen["loop.example"] != 1 || seen["a.loop.example"] != 1 {
		t.Fatalf("asked %v", r.asked)
	}
}

func TestDKIMRecords(t *testing.T) {
	r := &fakeResolver{records: map[string][]string{
		"resend._domainkey.example.com": {"p=MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQC"},
		"s1._domainkey.example.com":     {"v=DKIM1; k=ed25519; p=11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo="},
		"old._domainkey.example.com":    {"v=DKIM1; k=rsa; p="},
		"junk._domainkey.example.com":   {"hello world"},
		"two._domainkey.example.com":    {"v=DKIM1; p=AAA", "v=DKIM1; p=BBB"},
	}}
	cases := []struct {
		kind, selector, status, code, name string
	}{
		{KindSMTP, "", DomainInfo, "dkim.no_selector", ""},
		{KindResend, "", DomainOK, "dkim.ok", "resend._domainkey.example.com"},
		{KindSMTP, "s1", DomainOK, "dkim.ok", "s1._domainkey.example.com"},
		{KindSMTP, "old", DomainFail, "dkim.revoked", "old._domainkey.example.com"},
		{KindSMTP, "junk", DomainFail, "dkim.invalid", "junk._domainkey.example.com"},
		{KindSMTP, "two", DomainFail, "dkim.multiple", "two._domainkey.example.com"},
		{KindSMTP, "gone", DomainFail, "dkim.missing", "gone._domainkey.example.com"},
	}
	for _, c := range cases {
		got := find(t, CheckDomain(context.Background(), r, "example.com", c.kind, c.selector), "dkim")
		if got.Status != c.status || got.Code != c.code || got.Name != c.name {
			t.Errorf("%s %q: dkim = %s %s at %q, want %s %s at %q", c.kind, c.selector, got.Status, got.Code, got.Name, c.status, c.code, c.name)
		}
	}
	got := find(t, CheckDomain(context.Background(), r, "example.com", KindSMTP, "s1"), "dkim")
	if msg := i18n.English(got.Message); msg != "s1._domainkey.example.com has a DKIM key (ED25519)." {
		t.Fatalf("message %q", msg)
	}
}

func TestDMARCRecords(t *testing.T) {
	r := &fakeResolver{records: map[string][]string{
		"_dmarc.strict.example":   {"v=DMARC1; p=reject; pct=100"},
		"_dmarc.watch.example":    {"v=DMARC1;p=none;rua=mailto:r@watch.example"},
		"_dmarc.broken.example":   {"v=DMARC1; rua=mailto:r@broken.example"},
		"_dmarc.double.example":   {"v=DMARC1; p=none", "v=DMARC1; p=reject"},
		"_dmarc.parent.example":   {"v=DMARC1; p=quarantine"},
		"_dmarc.notdmarc.example": {"v=spf1 -all"},
	}, fail: map[string]bool{"_dmarc.slow.example": true}}
	cases := []struct {
		domain, status, code, name string
	}{
		{"strict.example", DomainOK, "dmarc.ok", "_dmarc.strict.example"},
		{"watch.example", DomainWarn, "dmarc.none", "_dmarc.watch.example"},
		{"broken.example", DomainFail, "dmarc.invalid", "_dmarc.broken.example"},
		{"double.example", DomainFail, "dmarc.multiple", "_dmarc.double.example"},
		{"mail.news.parent.example", DomainOK, "dmarc.ok", "_dmarc.parent.example"},
		{"notdmarc.example", DomainWarn, "dmarc.missing", "_dmarc.notdmarc.example"},
		{"absent.example", DomainWarn, "dmarc.missing", "_dmarc.absent.example"},
		{"slow.example", DomainInfo, "dmarc.lookup_failed", "_dmarc.slow.example"},
	}
	for _, c := range cases {
		got := find(t, CheckDomain(context.Background(), r, c.domain, KindSMTP, ""), "dmarc")
		if got.Status != c.status || got.Code != c.code || got.Name != c.name {
			t.Errorf("%s: dmarc = %s %s at %q, want %s %s at %q", c.domain, got.Status, got.Code, got.Name, c.status, c.code, c.name)
		}
	}
}

func TestDomainOf(t *testing.T) {
	for in, want := range map[string]string{"Hello@Example.COM": "example.com", "a@b.example.": "b.example", "nobody": ""} {
		if got := DomainOf(in); got != want {
			t.Errorf("DomainOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// The default resolver is the standard library's.
func TestDefaultResolver(t *testing.T) {
	if _, ok := DefaultResolver.(*net.Resolver); !ok {
		t.Fatalf("DefaultResolver is %T", DefaultResolver)
	}
	var dnsErr *net.DNSError
	_, err := lookup(context.Background(), &fakeResolver{fail: map[string]bool{"x.example": true}}, "x.example")
	if !errors.As(err, &dnsErr) {
		t.Fatalf("a timeout gave %v", err)
	}
}
