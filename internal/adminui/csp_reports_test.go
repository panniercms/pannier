package adminui

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseCSPReportURL(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                "",
		"  ":                              "",
		"log":                             "/admin/csp-reports",
		"https://csp.example.com/r":       "https://csp.example.com/r",
		"https://csp.example.com/r?t=abc": "https://csp.example.com/r?t=abc",
		"http://localhost:9000/r":         "http://localhost:9000/r",
		"http://127.0.0.1/r":              "http://127.0.0.1/r",
		"http://[::1]:8080/r":             "http://[::1]:8080/r",
		"http://csp.localhost/r":          "http://csp.localhost/r",
	} {
		got, err := ParseCSPReportURL(raw, "/admin/")
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"http://csp.example.com/r",       // http off localhost
		"http://localhost.example.com/r", // not localhost
		"ftp://csp.example.com/r",
		"javascript:alert(1)",
		"/csp-reports", // relative
		"csp.example.com/r",
		"https://user:pw@csp.example.com/r",
		"https://csp.example.com/r#x",
		"https://csp.example.com/r; script-src *",
		"https://csp.example.com/r,https://other",
		`https://csp.example.com/"r`,
		"https://csp.example.com/r\nX-Evil: 1",
		"https://csp.example.com/a b",
	} {
		if got, err := ParseCSPReportURL(raw, "/admin"); err == nil {
			t.Errorf("%q: accepted as %q", raw, got)
		}
	}
}

func TestParseCSPReports(t *testing.T) {
	old := parseCSPReports([]byte(`{"csp-report":{"document-uri":"https://cms.example.com/admin/collections/articles?q=secret","violated-directive":"script-src-elem","blocked-uri":"inline","line-number":12}}`))
	if len(old) != 1 || old[0].BlockedURI != "inline" || old[0].LineNumber.String() != "12" {
		t.Fatalf("report-uri format: %+v", old)
	}
	if got := cleanReportURL(old[0].DocumentURI); got != "https://cms.example.com/admin/collections/articles" {
		t.Errorf("the query was kept: %s", got)
	}

	var b strings.Builder
	b.WriteString(`[{"type":"deprecation","body":{}}`)
	for range 15 {
		b.WriteString(`,{"type":"csp-violation","body":{"documentURL":"https://cms.example.com/admin","effectiveDirective":"img-src","blockedURL":"https://evil.example/x.png","lineNumber":3}}`)
	}
	b.WriteString("]")
	list := parseCSPReports([]byte(b.String()))
	if len(list) != 15 || list[0].EffectiveCamel != "img-src" || list[0].BlockedURL != "https://evil.example/x.png" {
		t.Fatalf("Reporting API format: %d %+v", len(list), list)
	}
	// One log line for the body: the count, and the first report.
	line := fmt.Sprint(cspReportLine(list))
	if line != "[reports 15 page https://cms.example.com/admin directive img-src blocked https://evil.example/x.png line 3]" {
		t.Errorf("the log line is %s", line)
	}
	if cspReportLine(nil) != nil {
		t.Error("a body without reports is logged")
	}

	for _, body := range []string{``, `nope`, `{}`, `{"csp-report":null}`, `[{"type":"csp-violation","body":{"lineNumber":"x"}}]`} {
		if got := parseCSPReports([]byte(body)); len(got) != 0 {
			t.Errorf("%q gave %+v", body, got)
		}
	}
}

func TestCleanReportURL(t *testing.T) {
	for in, want := range map[string]string{
		"inline": "inline",
		"eval":   "eval",
		"https://a:b@cms.example.com/admin/setup/" + strings.Repeat("x", 43) + "?next=1#f": "https://cms.example.com/admin/setup/redacted",
		"https://cms.example.com/admin/collections/articles/01JABCDEFGHJKMNPQRSTVWXYZ0":    "https://cms.example.com/admin/collections/articles/01JABCDEFGHJKMNPQRSTVWXYZ0",
	} {
		if got := cleanReportURL(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if got := clip("a\x1b[31mb\nc", 100); got != "a[31mbc" {
		t.Errorf("control characters kept: %q", got)
	}
	if got := clip(strings.Repeat("é", 10), 5); got != "éé…" {
		t.Errorf("clip on a rune boundary: %q", got)
	}
}
