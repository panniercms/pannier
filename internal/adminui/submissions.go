package adminui

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The submissions of a form in the admin (ADR 0034, section 13): a table
// with one column per field name ever used, filters kept in the URL,
// status changes and delete for the rows chosen, CSV and JSON export, and
// a pane with one submission's answers under the labels it was asked with
// and its emails with Send again. Values are sent as text, never HTML, and
// links in them are never made clickable. Listing and opening are
// recorded in the audit log, at most once an hour each.

// submissionsPerPage is how many rows a page of submissions shows.
const submissionsPerPage = 50

func (h *Handlers) isForms(c *schema.Collection) bool {
	return h.Forms != nil && c != nil && c.Name == forms.Name
}

// describeCaptcha changes the forms collection's description for the
// site's captcha (ADR 0034, phase 3): without a provider the form's
// captcha box is left out, so editors are not offered a switch that does
// nothing; with one, its help names the provider.
func (h *Handlers) describeCaptcha(r *web.Request, d map[string]any) {
	provider := h.Forms.Captcha()
	fields, _ := d["fields"].([]map[string]any)
	if provider == "" {
		d["fields"] = slices.DeleteFunc(fields, func(f map[string]any) bool { return f["name"] == forms.FieldCaptcha })
		if columns, ok := d["columns"].([]string); ok {
			d["columns"] = slices.DeleteFunc(slices.Clone(columns), func(name string) bool { return name == forms.FieldCaptcha })
		}
		return
	}
	for _, f := range fields {
		if f["name"] == forms.FieldCaptcha {
			f["help"] = h.text(r, i18n.M("server.forms.captchaHelp", "provider", provider))
		}
	}
}

// formSubmissionsProps are the counts a form's editor shows.
func (h *Handlers) formSubmissionsProps(r *web.Request, formID string) map[string]any {
	p := principal(r)
	props := map[string]any{
		"canRead":   h.Store.AllowSubmissions(r, p, access.Read, formID) == nil,
		"canDelete": h.Store.AllowSubmissions(r, p, access.Delete, formID) == nil,
		"href":      h.Path + "/forms/" + url.PathEscape(formID) + "/submissions",
	}
	counts, err := h.Store.CountSubmissions(r, []string{formID})
	if err == nil {
		c := counts[formID]
		props["total"], props["new"], props["spam"] = c.Total, c.New, c.Spam
	}
	if n, err := h.Store.FormSubmissionCount(r, formID); err == nil {
		props["all"] = n
	}
	return props
}

// formRecord reads a form's working copy (or published copy for a reader
// who may not preview), in the default locale, for its title and fields.
func (h *Handlers) formRecord(r *web.Request, id string) (store.Record, error) {
	c := h.Store.Registry().Collection(forms.Name)
	return h.Store.Get(r, access.SystemPrincipal("Forms"), forms.Name, id, store.ReadOptions{Draft: c.Drafts, Locale: h.Store.Registry().DefaultLocale()})
}

// versions reads the definitions of a form at the versions its
// submissions answered, in the default locale, cached per request.
type versions struct {
	h     *Handlers
	r     *web.Request
	form  string
	cache map[int64]*forms.Definition
}

func (v *versions) at(n int64) *forms.Definition {
	if d, ok := v.cache[n]; ok {
		return d
	}
	rec, err := v.h.Store.GetVersion(v.r, access.SystemPrincipal("Forms"), forms.Name, v.form, n, store.ReadOptions{Locale: v.h.Store.Registry().DefaultLocale()})
	var d *forms.Definition
	if err == nil {
		def := forms.Parse(rec)
		d = &def
	}
	v.cache[n] = d
	return d
}

// column is one column of the submissions table: a field name, labelled
// from the newest version that had it.
type column struct {
	Name    string         `json:"name"`
	Label   string         `json:"label"`
	Type    string         `json:"type"`
	Options []forms.Option `json:"options,omitempty"`
	// Multiple says a choice holds several values.
	Multiple bool `json:"multiple,omitempty"`
	// Removed says the newest version no longer has it.
	Removed bool `json:"removed,omitempty"`
	// Sensitive says some version marked it sensitive: the table masks it
	// and exports leave it out unless chosen (ADR 0034, section 7).
	Sensitive bool `json:"sensitive,omitempty"`
}

// columns lists the field names ever answered: the current form's first,
// in order, then those of older versions, newest first.
func (h *Handlers) columns(r *web.Request, formID string, current *forms.Definition, vs *versions) ([]column, error) {
	var out []column
	seen := map[string]int{}
	add := func(d *forms.Definition, removed bool) {
		for _, f := range d.Questions() {
			if i, ok := seen[f.Name]; ok {
				out[i].Sensitive = out[i].Sensitive || f.Sensitive
				continue
			}
			seen[f.Name] = len(out)
			out = append(out, column{Name: f.Name, Label: cmp.Or(f.Label, f.Name), Type: f.Type, Options: f.Options, Multiple: f.Multiple(), Removed: removed, Sensitive: f.Sensitive})
		}
	}
	add(current, false)
	answered, err := h.answeredVersions(r, formID)
	if err != nil {
		return nil, err
	}
	for _, n := range slices.Backward(answered) {
		if d := vs.at(n); d != nil {
			add(d, true)
		}
	}
	return out, nil
}

// answeredVersions lists the form versions its submissions answered,
// oldest first.
func (h *Handlers) answeredVersions(r *web.Request, formID string) ([]int64, error) {
	page, err := h.Store.Submissions(r, access.SystemPrincipal("Forms"), store.SubmissionQuery{Form: formID, Status: store.SubmissionStatuses, Limit: 1})
	if err != nil || page.Total == 0 {
		return nil, err
	}
	return h.Store.SubmissionVersions(r, formID)
}

// submissionsQuery reads the filters of the page and the export from the
// URL.
func (h *Handlers) submissionsQuery(r *web.Request, formID string, cols []column) (store.SubmissionQuery, map[string]any) {
	q := r.URL.Query()
	query := store.SubmissionQuery{Form: formID, Search: strings.TrimSpace(q.Get("search")), Oldest: q.Get("sort") == "oldest"}
	filters := map[string]any{"status": "", "since": "", "until": "", "field": "", "value": "", "search": query.Search, "sort": cmp.Or(q.Get("sort"), "newest")}
	switch s := q.Get("status"); {
	case s == "all":
		query.Status = store.SubmissionStatuses
		filters["status"] = s
	case slices.Contains(store.SubmissionStatuses, s):
		query.Status = []string{s}
		filters["status"] = s
	}
	if t, err := time.Parse(time.DateOnly, q.Get("since")); err == nil {
		query.Since = t
		filters["since"] = q.Get("since")
	}
	if t, err := time.Parse(time.DateOnly, q.Get("until")); err == nil {
		query.Until = t.AddDate(0, 0, 1)
		filters["until"] = q.Get("until")
	}
	if field, value := q.Get("field"), q.Get("value"); field != "" && value != "" {
		for _, c := range cols {
			if c.Name == field && c.Type == forms.TypeSelect {
				query.Field, query.Value, query.Multiple = field, value, c.Multiple
				filters["field"], filters["value"] = field, value
			}
		}
	}
	return query, filters
}

// submissionsPage is a form's submissions.
func (h *Handlers) submissionsPage(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	p := principal(r)
	formID := r.PathValue("form")
	if err := h.Store.AllowSubmissions(r, p, access.Read, formID); err != nil {
		return h.fail(r, err)
	}
	rec, err := h.formRecord(r, formID)
	if err != nil {
		return h.fail(r, err)
	}
	current := forms.Parse(rec)
	vs := &versions{h: h, r: r, form: formID, cache: map[int64]*forms.Definition{}}
	cols, err := h.columns(r, formID, &current, vs)
	if err != nil {
		return h.fail(r, err)
	}
	query, filters := h.submissionsQuery(r, formID, cols)
	page := max(1, atoi(r.URL.Query().Get("page")))
	query.Limit, query.Offset = submissionsPerPage, (page-1)*submissionsPerPage
	result, err := h.Store.Submissions(r, p, query)
	if err != nil {
		return h.fail(r, err)
	}
	if err := h.Store.RecordSubmissionRead(r, p, store.AuditSubmissionListed, formID, ""); err != nil {
		return h.fail(r, err)
	}
	yes, no := h.text(r, i18n.M("server.forms.yes")), h.text(r, i18n.M("server.forms.no"))
	rows := make([]map[string]any, 0, len(result.Items))
	for _, sub := range result.Items {
		d := vs.at(sub.FormVersion)
		if d == nil {
			d = &current
		}
		values := map[string]string{}
		masked := []string{}
		files := map[string]fileCell{}
		for _, c := range cols {
			if v, ok := sub.Data[c.Name]; ok {
				if c.Type == forms.TypeFile {
					// A file column shows the file's name, or how many; a
					// sensitive one only how many.
					if list := sub.FilesOf(c.Name); len(list) > 0 {
						cell := fileCell{Count: len(list)}
						if len(list) == 1 && !c.Sensitive {
							cell.Name = list[0].Name
						}
						files[c.Name] = cell
					}
					continue
				}
				if c.Sensitive {
					// Never sent to the table: shown only when opened.
					if !forms.Empty(v) {
						masked = append(masked, c.Name)
					}
					continue
				}
				values[c.Name] = answer(d, c.Name, v, yes, no)
			}
		}
		rows = append(rows, map[string]any{
			"id": sub.ID, "status": sub.Status, "locale": sub.Locale, "createdAt": sub.CreatedAt, "values": values, "masked": masked,
			"files": files,
		})
	}
	counts, err := h.Store.CountSubmissions(r, []string{formID})
	if err != nil {
		return h.fail(r, err)
	}
	props := inertia.Props{
		"form": map[string]any{
			"id": formID, "title": cmp.Or(current.Title, current.Slug), "slug": current.Slug,
			"href": h.Path + "/collections/" + forms.Name + "/" + url.PathEscape(formID),
		},
		"columns": nonNil(cols), "rows": rows, "total": result.Total, "page": page, "perPage": submissionsPerPage,
		"filters": filters, "counts": counts[formID], "statuses": store.SubmissionStatuses,
		"can": map[string]bool{
			"update": h.Store.AllowSubmissions(r, p, access.Update, formID) == nil,
			"delete": h.Store.AllowSubmissions(r, p, access.Delete, formID) == nil,
		},
		"locales":     h.Store.Registry().Locales(),
		"collections": h.collections(r),
		"opened":      nil,
	}
	if open := r.URL.Query().Get("open"); open != "" {
		opened, err := h.submissionDetail(r, formID, open, &current, vs, yes, no)
		switch {
		case errors.Is(err, store.ErrNotFound):
			props["openedGone"] = true
		case err != nil:
			return h.fail(r, err)
		default:
			props["opened"] = opened
		}
	}
	return inertia.Render("Submissions", props)
}

// fileCell is a file column's cell in the table: how many files, and the
// name when there is one and the field is not sensitive.
type fileCell struct {
	Count int    `json:"count"`
	Name  string `json:"name,omitempty"`
}

// paneFile is a file in the pane: what it is, and the address of its
// download, an attachment (ADR 0034, phase 4). The admin never shows it.
type paneFile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	TypeName string `json:"typeName"`
	Size     int64  `json:"size"`
	Href     string `json:"href"`
}

// paneFiles lists the files of sub sent under the field name.
func (h *Handlers) paneFiles(sub store.Submission, name string) []paneFile {
	list := sub.FilesOf(name)
	out := make([]paneFile, 0, len(list))
	for _, f := range list {
		out = append(out, h.paneFile(sub.ID, f))
	}
	return out
}

func (h *Handlers) paneFile(submission string, f store.SubmissionFile) paneFile {
	return paneFile{
		ID: f.ID, Name: f.Name, Type: f.Type, TypeName: forms.FileTypeLabel(f.Type), Size: f.Size,
		Href: h.Path + "/submissions/" + url.PathEscape(submission) + "/files/" + url.PathEscape(f.ID),
	}
}

// submissionDetail is one submission for the pane: each answer under the
// label it was asked with, the answers to fields since removed, its
// details and its emails.
func (h *Handlers) submissionDetail(r *web.Request, formID, id string, current *forms.Definition, vs *versions, yes, no string) (map[string]any, error) {
	p := principal(r)
	sub, err := h.Store.GetSubmission(r, p, id)
	if err != nil {
		return nil, err
	}
	if sub.FormID != formID {
		return nil, store.ErrNotFound
	}
	if err := h.Store.RecordSubmissionRead(r, p, store.AuditSubmissionViewed, formID, sub.ID); err != nil {
		return nil, err
	}
	d := vs.at(sub.FormVersion)
	if d == nil {
		d = current
	}
	asked := map[string]bool{}
	answers := []map[string]any{}
	for _, f := range d.Questions() {
		asked[f.Name] = true
		v, ok := sub.Data[f.Name]
		item := map[string]any{"name": f.Name, "label": cmp.Or(f.Label, f.Name), "type": f.Type, "value": "", "sensitive": f.Sensitive}
		switch {
		case f.IsFile():
			item["files"] = h.paneFiles(sub, f.Name)
		case ok:
			item["value"] = answer(d, f.Name, v, yes, no)
		}
		if f.Type == forms.TypeConsent {
			if m, ok := v.(map[string]any); ok {
				item["consent"] = m
			}
		}
		answers = append(answers, item)
	}
	removed := []map[string]any{}
	for _, name := range slices.Sorted(mapsKeys(sub.Data)) {
		if asked[name] {
			continue
		}
		if files := h.paneFiles(sub, name); len(files) > 0 {
			removed = append(removed, map[string]any{"name": name, "value": "", "files": files})
			continue
		}
		removed = append(removed, map[string]any{"name": name, "value": forms.Display(sub.Data[name], yes, no)})
	}
	mails, err := h.Store.SubmissionMails(r, sub.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id": sub.ID, "status": sub.Status, "spamReason": sub.SpamReason, "locale": sub.Locale,
		"page": sub.Page, "ip": sub.IP, "userAgent": sub.UserAgent, "createdAt": sub.CreatedAt,
		"deleteAfter": sub.DeleteAfter, "formVersion": sub.FormVersion,
		"answers": answers, "removed": removed, "mails": nonNil(mails),
	}, nil
}

func mapsKeys(m map[string]any) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// answer writes an answer as text: an option's label, yes or no.
func answer(d *forms.Definition, name string, v any, yes, no string) string {
	f := d.Field(name)
	if f != nil && f.Type == forms.TypeSelect {
		label := func(value string) string {
			for _, o := range f.Options {
				if o.Value == value {
					return cmp.Or(o.Label, value)
				}
			}
			return value
		}
		switch t := v.(type) {
		case string:
			return label(t)
		case []any:
			parts := make([]string, 0, len(t))
			for _, it := range t {
				s, _ := it.(string)
				parts = append(parts, label(s))
			}
			return strings.Join(parts, ", ")
		}
	}
	return forms.Display(v, yes, no)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// submissionsInput is what the table's actions send.
type submissionsInput struct {
	IDs    []string `json:"ids"`
	Status string   `json:"status"`
}

// updateSubmissions changes the status of the rows chosen.
func (h *Handlers) updateSubmissions(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[submissionsInput](r)
	if err != nil {
		return web.Fail(err)
	}
	formID := r.PathValue("form")
	n, err := h.Store.SetSubmissionStatus(r, principal(r), store.SubmissionChange{Form: formID, IDs: in.IDs, Status: in.Status})
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.forms.flash.updated", "count", n, "status", i18n.M("server.forms.status."+in.Status)))
	return web.Redirect(h.back(r, h.Path+"/forms/"+url.PathEscape(formID)+"/submissions"))
}

// destroySubmissions deletes the rows chosen.
func (h *Handlers) destroySubmissions(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[submissionsInput](r)
	if err != nil {
		return web.Fail(err)
	}
	formID := r.PathValue("form")
	n, err := h.Store.DeleteSubmissions(r, principal(r), store.SubmissionChange{Form: formID, IDs: in.IDs})
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.forms.flash.deleted", "count", n))
	back := h.back(r, h.Path+"/forms/"+url.PathEscape(formID)+"/submissions")
	if u, err := url.Parse(back); err == nil {
		q := u.Query()
		if slices.Contains(in.IDs, q.Get("open")) {
			q.Del("open")
			u.RawQuery = q.Encode()
			back = u.String()
		}
	}
	return web.Redirect(back)
}

// resendSubmissionMail is Send again on one email.
func (h *Handlers) resendSubmissionMail(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !h.Forms.MailReady(r) {
		h.flashError(r, h.text(r, i18n.M("server.forms.mailNotReady")))
		return web.Back()
	}
	if err := h.Forms.Resend(r, principal(r), r.PathValue("mail")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.forms.flash.resent"))
	return web.Back()
}

// downloadSubmissionFile answers a download of a file a visitor sent
// (ADR 0034, phase 4): an attachment, never shown in the admin.
func (h *Handlers) downloadSubmissionFile(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	res, err := h.Forms.DownloadFile(r, principal(r), r.PathValue("id"), r.PathValue("file"))
	if errors.Is(err, store.ErrSubmissionFileMissing) {
		return web.Abortf(http.StatusNotFound, "%s", h.text(r, i18n.M("server.forms.fileMissing")))
	}
	if err != nil {
		return h.fail(r, err)
	}
	return res
}

// exportSubmissions streams what the filters show as CSV (for
// spreadsheets: a byte-order mark, a column per field with its label as
// heading, formulas defused) or JSON, and records submission.exported.
func (h *Handlers) exportSubmissions(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	p := principal(r)
	formID := r.PathValue("form")
	if err := h.Store.AllowSubmissions(r, p, access.Read, formID); err != nil {
		return h.fail(r, err)
	}
	rec, err := h.formRecord(r, formID)
	if err != nil {
		return h.fail(r, err)
	}
	current := forms.Parse(rec)
	vs := &versions{h: h, r: r, form: formID, cache: map[int64]*forms.Definition{}}
	cols, err := h.columns(r, formID, &current, vs)
	if err != nil {
		return h.fail(r, err)
	}
	query, filters := h.submissionsQuery(r, formID, cols)
	format := r.URL.Query().Get("format")
	if format != "json" {
		format = "csv"
	}
	// Sensitive answers are left out unless chosen (ADR 0034, section 7).
	withSensitive := r.URL.Query().Get("sensitive") == "1"
	hidden := map[string]bool{}
	if withSensitive {
		filters["sensitive"] = true
	} else {
		kept := cols[:0:0]
		for _, c := range cols {
			if c.Sensitive {
				hidden[c.Name] = true
				continue
			}
			kept = append(kept, c)
		}
		cols = kept
	}
	yes, no := h.text(r, i18n.M("server.forms.yes")), h.text(r, i18n.M("server.forms.no"))
	name := cmp.Or(current.Slug, "form") + "-submissions-" + time.Now().UTC().Format("2006-01-02") + "." + format
	res := web.StreamDownload(name, func(out io.Writer) error {
		var n int
		var err error
		if format == "json" {
			first := true
			_, _ = io.WriteString(out, "[")
			n, err = h.Store.EachSubmission(r, p, query, func(s store.Submission) error {
				if !first {
					_, _ = io.WriteString(out, ",\n")
				}
				first = false
				if len(hidden) > 0 {
					data := map[string]any{}
					for k, v := range s.Data {
						if !hidden[k] {
							data[k] = v
						}
					}
					s.Data = data
					// A sensitive file field's files go with its answer.
					s.Files = slices.DeleteFunc(slices.Clone(s.Files), func(f store.SubmissionFile) bool { return hidden[f.Field] })
				}
				b, err := json.Marshal(s)
				if err != nil {
					return err
				}
				_, err = out.Write(b)
				return err
			})
			_, _ = io.WriteString(out, "]\n")
		} else {
			_, _ = io.WriteString(out, "\ufeff")
			w := csv.NewWriter(out)
			heading := []string{"id", "status", "created_at", "locale"}
			for _, c := range cols {
				heading = append(heading, forms.Cell(c.Label))
			}
			_ = w.Write(heading)
			n, err = h.Store.EachSubmission(r, p, query, func(s store.Submission) error {
				d := vs.at(s.FormVersion)
				if d == nil {
					d = &current
				}
				row := []string{s.ID, s.Status, s.CreatedAt.Format(time.RFC3339), s.Locale}
				for _, c := range cols {
					text := ""
					if v, ok := s.Data[c.Name]; ok {
						if c.Type == forms.TypeFile {
							// Names and sizes, never the files; a name may
							// start with =, which Cell defuses.
							text = store.FilesText(s.FilesOf(c.Name))
						} else {
							text = answer(d, c.Name, v, yes, no)
						}
					}
					row = append(row, forms.Cell(text))
				}
				return w.Write(row)
			})
			w.Flush()
		}
		if err != nil {
			return err
		}
		return h.Store.RecordSubmissionExport(r, p, formID, format, filters, n)
	})
	if format == "csv" {
		res.Header.Set("Content-Type", "text/csv; charset=utf-8")
	}
	res.Header.Set("X-Content-Type-Options", "nosniff")
	res.Header.Set("Cache-Control", "no-store")
	return res
}

// failedNotifications are the newest notification emails that failed, for
// Home, of the forms the reader may read.
func (h *Handlers) failedNotifications(r *web.Request) any {
	if h.Forms == nil {
		return nil
	}
	p := principal(r)
	page, err := h.Store.List(r, access.SystemPrincipal("Forms"), forms.Name, store.ListOptions{Limit: 100, Draft: true, Fields: []string{"id", forms.FieldTitle}})
	if err != nil {
		return nil
	}
	titles := map[string]string{}
	var ids []string
	for _, rec := range page.Items {
		id, _ := rec["id"].(string)
		titles[id], _ = rec[forms.FieldTitle].(string)
		ids = append(ids, id)
	}
	readable := h.Store.SubmissionForms(r, p, access.Read, ids)
	if len(readable) == 0 {
		return nil
	}
	failed, total, err := h.Store.FailedSubmissionMails(r, readable, 5)
	if err != nil {
		return nil
	}
	counts, _ := h.Store.CountSubmissions(r, readable)
	newCount := 0
	formsOut := []map[string]any{}
	for _, id := range readable {
		c := counts[id]
		newCount += c.New
		formsOut = append(formsOut, map[string]any{"id": id, "title": titles[id], "new": c.New, "total": c.Total,
			"href": h.Path + "/forms/" + url.PathEscape(id) + "/submissions"})
	}
	items := make([]map[string]any, 0, len(failed))
	for _, m := range failed {
		items = append(items, map[string]any{
			"id": m.ID, "form": titles[m.FormID], "recipient": m.Recipient, "at": m.UpdatedAt.UTC(),
			"href": h.Path + "/forms/" + url.PathEscape(m.FormID) + "/submissions?status=all&open=" + url.QueryEscape(m.SubmissionID),
		})
	}
	return map[string]any{"failed": items, "failedTotal": total, "new": newCount, "forms": formsOut}
}

// nonNil is s, or an empty list for nil, so the page reads [] not null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// submissionSubjects are the Roles editor's rows under Submissions (ADR
// 0034, section 11): every form, then each form by title.
func (h *Handlers) submissionSubjects(r *web.Request) []map[string]any {
	if h.Forms == nil {
		return nil
	}
	out := []map[string]any{{"name": access.Submissions, "label": h.text(r, i18n.M("server.roles.subject.submissions")), "group": "submissions", "drafts": false}}
	page, err := h.Store.List(r, access.SystemPrincipal("Forms"), forms.Name, store.ListOptions{Limit: 100, Draft: true, Sort: forms.FieldTitle, Fields: []string{"id", forms.FieldTitle, forms.FieldSlug}})
	if err != nil {
		return out
	}
	for _, rec := range page.Items {
		id, _ := rec["id"].(string)
		title, _ := rec[forms.FieldTitle].(string)
		slug, _ := rec[forms.FieldSlug].(string)
		out = append(out, map[string]any{"name": access.SubmissionsOf(id), "label": cmp.Or(title, slug, id), "group": "submissions", "drafts": false})
	}
	return out
}
