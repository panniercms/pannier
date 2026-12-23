package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
)

// Origin puts where a request came from into its context, for the
// changesets and audit events it writes (ADR 0031): the admin or the API,
// the client's address as the IP setting keeps it, its user agent and the
// request's ID. It must run before anything that writes, authentication
// included, since a token's use is recorded when it is checked.
type Origin struct {
	Via audit.Via
	IPs audit.IPMode
}

// Handle implements web.Middleware.
func (m Origin) Handle(r *web.Request, next web.Next) *web.Response {
	return next(r.WithContext(audit.WithOrigin(r.Context(), RequestOrigin(r, m.Via, m.IPs))))
}

// RequestOrigin describes r as an origin.
func RequestOrigin(r *web.Request, via audit.Via, ips audit.IPMode) audit.Origin {
	return audit.Origin{Via: via, IP: audit.MaskIP(r.IP(), ips), UserAgent: r.UserAgent(), RequestID: r.ID()}
}

// ParseLogQuery reads the activity log's filters from a URL query. The API
// and the admin use the same names:
//
//	since, until   a date (2026-12-01) or a time (RFC 3339); until is
//	               exclusive, and a date means the end of that day
//	event          event names or patterns, comma-separated (auth.*)
//	group          content, publishing, media, people, auth, schema
//	actor          user:<id>, token:<id>, user, token or system
//	subject        a collection, @media, or pannier_users and the like
//	subject_id     one record, user or token
//	changeset      one changeset's versions
//	failed         true for failed or denied events only
//	cursor, limit  paging
func ParseLogQuery(q url.Values) (store.LogQuery, validation.Errors) {
	var errs validation.Errors
	lq := store.LogQuery{
		Actor: q.Get("actor"), Subject: q.Get("subject"), SubjectID: q.Get("subject_id"),
		ChangesetID: q.Get("changeset"), Cursor: q.Get("cursor"),
	}
	lq.Events = splitList(q["event"])
	lq.Groups = splitList(q["group"])
	for key, target := range map[string]*time.Time{"since": &lq.Since, "until": &lq.Until} {
		raw := strings.TrimSpace(q.Get(key))
		if raw == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			*target = t
			continue
		}
		day, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			errs.Add(key, "Give a date such as 2026-12-01, or a time such as 2026-12-01T09:30:00Z.")
			continue
		}
		if key == "until" {
			day = day.AddDate(0, 0, 1)
		}
		*target = day
	}
	switch strings.ToLower(q.Get("failed")) {
	case "", "0", "false":
	case "1", "true":
		lq.FailedOnly = true
	default:
		errs.Add("failed", "The failed parameter must be true or false.")
	}
	switch strings.ToLower(q.Get("ai")) {
	case "", "0", "false":
	case "1", "true":
		lq.AIOnly = true
	default:
		errs.Add("ai", "The ai parameter must be true or false.")
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			errs.Add("limit", "The limit must be between 1 and 500.")
		} else {
			lq.Limit = n
		}
	}
	if len(errs) == 0 {
		if field, msg := lq.Check(); field != "" {
			errs.Add(field, msg)
		}
	}
	return lq, errs
}

func splitList(values []string) []string {
	var out []string
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// LogFormats are the export formats.
var LogFormats = []string{"jsonl", "csv"}

// LogWriter writes log entries as JSON Lines or CSV.
type LogWriter struct {
	format string
	enc    *json.Encoder
	csv    *csv.Writer
}

// NewLogWriter returns a writer for format, "jsonl" or "csv". A CSV starts
// with a header row.
func NewLogWriter(w io.Writer, format string) (*LogWriter, error) {
	switch format {
	case "jsonl":
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		return &LogWriter{format: format, enc: enc}, nil
	case "csv":
		cw := csv.NewWriter(w)
		return &LogWriter{format: format, csv: cw}, cw.Write(csvHeader)
	}
	return nil, fmt.Errorf("the format must be %s", strings.Join(LogFormats, " or "))
}

var csvHeader = []string{
	"kind", "id", "created_at", "event", "outcome", "actor_kind", "actor_id", "actor_name",
	"subject", "subject_id", "title", "changeset_id", "via", "ip", "user_agent", "host", "note",
	"number", "op", "changed", "data", "cause",
}

// Write writes one entry.
func (lw *LogWriter) Write(e store.LogEntry) error {
	if lw.enc != nil {
		return lw.enc.Encode(e)
	}
	data, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	cause := ""
	if e.Cause != nil {
		b, err := json.Marshal(e.Cause)
		if err != nil {
			return err
		}
		cause = string(b)
	}
	number := ""
	if e.Number > 0 {
		number = strconv.FormatInt(e.Number, 10)
	}
	return lw.csv.Write([]string{
		e.Kind, e.ID, e.CreatedAt.UTC().Format(time.RFC3339Nano), e.Event, string(e.Outcome),
		string(e.Actor.Kind), e.Actor.ID, csvSafe(e.Actor.Name), e.Subject, e.SubjectID, csvSafe(e.Title),
		e.ChangesetID, string(e.Via), e.IP, csvSafe(e.UserAgent), e.Host, csvSafe(e.Note),
		number, string(e.Op), strings.Join(e.Changed, " "), string(data), cause,
	})
}

// Flush writes what is buffered.
func (lw *LogWriter) Flush() error {
	if lw.csv != nil {
		lw.csv.Flush()
		return lw.csv.Error()
	}
	return nil
}

// csvSafe keeps a spreadsheet from reading text that people typed (a name,
// a title, a user agent) as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// ContentType is the media type of an export.
func ContentType(format string) string {
	if format == "csv" {
		return "text/csv; charset=utf-8"
	}
	return "application/x-ndjson"
}

// ExportName is the file name of an export made at t.
func ExportName(t time.Time, format string) string {
	return "pannier-audit-" + t.UTC().Format("20060102T150405Z") + "." + format
}

func (h Handlers) auditLog(r *web.Request) *web.Response {
	q, errs := ParseLogQuery(r.URL.Query())
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	p := principal(r)
	if !h.Store.LogScope(r, p).Any() {
		return message(http.StatusForbidden, noLog(p))
	}
	page, err := h.Store.Log(r, p, q)
	if err != nil {
		return Fail(err)
	}
	var next any
	if page.NextCursor != "" {
		next = page.NextCursor
	}
	return web.JSON(map[string]any{"data": page.Data, "next_cursor": next})
}

func (h Handlers) auditExport(r *web.Request) *web.Response {
	values := r.URL.Query()
	format := values.Get("format")
	if format == "" {
		format = "jsonl"
	}
	q, errs := ParseLogQuery(values)
	if format != "jsonl" && format != "csv" {
		errs.Add("format", "The format must be jsonl or csv.")
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	p := principal(r)
	if !h.Store.LogScope(r, p).Any() {
		return message(http.StatusForbidden, noLog(p))
	}
	return ExportLog(r, h.Store, p, q, format)
}

// ExportLog streams the entries q selects as a download, then records the
// export as an audit event.
func ExportLog(r *web.Request, s *store.Store, p access.Principal, q store.LogQuery, format string) *web.Response {
	name := ExportName(time.Now(), format)
	return web.StreamDownload(name, func(w io.Writer) error {
		lw, err := NewLogWriter(w, format)
		if err != nil {
			return err
		}
		n, err := s.EachLog(r, p, q, lw.Write)
		if err != nil {
			return err
		}
		if err := lw.Flush(); err != nil {
			return err
		}
		return RecordExport(r, p, q, format, n)
	}).WithHeader("Content-Type", ContentType(format))
}

// RecordExport records an export of the log.
func RecordExport(ctx context.Context, p access.Principal, q store.LogQuery, format string, n int) error {
	_, err := audit.Record(ctx, audit.Event{Event: audit.Exported, Data: map[string]any{
		"format": format, "entries": n, "filters": filters(q),
	}}.Actor(p))
	return err
}

// filters describes a query's filters for an audit event.
func filters(q store.LogQuery) map[string]any {
	out := map[string]any{}
	add := func(k, v string) {
		if v != "" {
			out[k] = v
		}
	}
	if !q.Since.IsZero() {
		out["since"] = q.Since.UTC().Format(time.RFC3339)
	}
	if !q.Until.IsZero() {
		out["until"] = q.Until.UTC().Format(time.RFC3339)
	}
	add("event", strings.Join(q.Events, ","))
	add("group", strings.Join(q.Groups, ","))
	add("actor", q.Actor)
	add("subject", q.Subject)
	add("subject_id", q.SubjectID)
	add("changeset", q.ChangesetID)
	if q.FailedOnly {
		out["failed"] = true
	}
	if q.AIOnly {
		out["ai"] = true
	}
	return out
}

func noLog(p access.Principal) string {
	return fmt.Sprintf("%s may not read the audit log or the history of any collection.", cmpName(p))
}

func cmpName(p access.Principal) string {
	if p.Name != "" {
		return p.Name
	}
	return string(p.Kind)
}
