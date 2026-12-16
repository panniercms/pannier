package adminui

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"unicode"

	"go.laravel.com/web"
)

// CSPReportGroup is the name of the admin's reporting endpoint, in
// Reporting-Endpoints and the policy's report-to.
const CSPReportGroup = "pannier-csp"

// CSPReportsPath is where the built-in receiver listens, under the admin's
// path, when PANNIER_CSP_REPORT_URL is "log".
const CSPReportsPath = "/csp-reports"

// CSPReportsLog is the value of PANNIER_CSP_REPORT_URL that turns on the
// built-in receiver.
const CSPReportsLog = "log"

// CSPReportsMaxBody is the largest report body the built-in receiver
// reads; a browser's report is a few kilobytes.
const CSPReportsMaxBody = 16 << 10

// ParseCSPReportURL checks PANNIER_CSP_REPORT_URL and returns the address
// the policy names: "" for none; "log" for the built-in receiver at the
// admin's path; otherwise an absolute https:// URL, or http:// on
// localhost only, without credentials, a fragment, or characters that
// would break the policy or the Reporting-Endpoints header.
func ParseCSPReportURL(raw, adminPath string) (string, error) {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "":
		return "", nil
	case CSPReportsLog:
		return strings.TrimRight(adminPath, "/") + CSPReportsPath, nil
	}
	if strings.ContainsAny(raw, ";,\"' \\") || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", fmt.Errorf("it holds a character a header cannot carry (; , \" ' \\ or a space)")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return "", fmt.Errorf("it is not an absolute URL such as https://csp.example.com/report")
	}
	if u.User != nil {
		return "", fmt.Errorf("it holds a user name or password, which every browser would see")
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return "", fmt.Errorf("it has a fragment (#…)")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLocalhost(u.Hostname()) {
			return "", fmt.Errorf("it uses http://, which is allowed on localhost only; use https://")
		}
	default:
		return "", fmt.Errorf("it is not an https:// URL")
	}
	return u.String(), nil
}

// isLocalhost says whether host is this machine: localhost, a name under
// .localhost, or a loopback address.
func isLocalhost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// cspReport is one violation, from either format: report-uri's
// {"csp-report": {...}} with dashed names, or the Reporting API's
// [{"type": "csp-violation", "body": {...}}] with camel case.
type cspReport struct {
	DocumentURI        string      `json:"document-uri"`
	DocumentURL        string      `json:"documentURL"`
	ViolatedDirective  string      `json:"violated-directive"`
	EffectiveDirective string      `json:"effective-directive"`
	EffectiveCamel     string      `json:"effectiveDirective"`
	BlockedURI         string      `json:"blocked-uri"`
	BlockedURL         string      `json:"blockedURL"`
	SourceFile         string      `json:"source-file"`
	SourceCamel        string      `json:"sourceFile"`
	LineNumber         json.Number `json:"line-number"`
	LineCamel          json.Number `json:"lineNumber"`
	Sample             string      `json:"script-sample"`
	SampleCamel        string      `json:"sample"`
	Disposition        string      `json:"disposition"`
}

// ReceiveCSPReports answers POST {admin}/csp-reports, the built-in receiver: it
// logs each violation as a warning and answers 204 whatever it was sent.
// It is public (browsers send reports without the session), so the route
// is rate limited, the body capped at CSPReportsMaxBody, at most ten
// reports of a body are logged, each value is cut short and stripped of
// control characters, and URLs lose their query and any path segment
// long enough to be a token.
func (h *Handlers) ReceiveCSPReports(r *web.Request) *web.Response {
	body, err := io.ReadAll(io.LimitReader(r.Body, CSPReportsMaxBody+1))
	if err != nil || len(body) > CSPReportsMaxBody {
		return web.NoContent()
	}
	if attrs := cspReportLine(parseCSPReports(body)); attrs != nil {
		slog.WarnContext(r, "pannier: the admin's Content-Security-Policy blocked something", attrs...)
	}
	return web.NoContent()
}

// cspReportLine is what the receiver logs for one body's reports: one line
// with how many there are and the first one's fields, so a body cannot
// fill the log; nil for none.
func cspReportLine(reports []cspReport) []any {
	if len(reports) == 0 {
		return nil
	}
	rep := reports[0]
	attrs := []any{"reports", len(reports)}
	for _, kv := range [][2]string{
		{"page", cleanReportURL(first(rep.DocumentURI, rep.DocumentURL))},
		{"directive", clip(first(rep.EffectiveDirective, rep.EffectiveCamel, rep.ViolatedDirective), 80)},
		{"blocked", cleanReportURL(first(rep.BlockedURI, rep.BlockedURL))},
		{"source", cleanReportURL(first(rep.SourceFile, rep.SourceCamel))},
		{"line", clip(first(rep.LineNumber.String(), rep.LineCamel.String()), 12)},
		{"sample", clip(first(rep.Sample, rep.SampleCamel), 40)},
		{"disposition", clip(rep.Disposition, 20)},
	} {
		if kv[1] != "" {
			attrs = append(attrs, kv[0], kv[1])
		}
	}
	return attrs
}

// parseCSPReports reads the reports of a body in either format; anything
// else gives none.
func parseCSPReports(body []byte) []cspReport {
	var single struct {
		Report *cspReport `json:"csp-report"`
	}
	if json.Unmarshal(body, &single) == nil && single.Report != nil {
		return []cspReport{*single.Report}
	}
	var list []struct {
		Type string    `json:"type"`
		Body cspReport `json:"body"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil
	}
	var out []cspReport
	for _, item := range list {
		if item.Type != "csp-violation" {
			continue
		}
		out = append(out, item.Body)
	}
	return out
}

// cleanReportURL keeps a reported URL fit for a log: keywords such as
// "inline" and "eval" as they are; URLs without their query, fragment
// and credentials, and with path segments of 32 characters or more (the
// setup link's token; record IDs are shorter) replaced by "redacted".
func cleanReportURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return clip(s, 200)
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	parts := strings.Split(u.Path, "/")
	for i, p := range parts {
		if len(p) >= 32 {
			parts[i] = "redacted"
		}
	}
	u.Path, u.RawPath = strings.Join(parts, "/"), ""
	return clip(u.String(), 200)
}

// clip removes control characters and cuts s to at most n bytes, on a
// rune boundary.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// first returns the first value that is not empty.
func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
