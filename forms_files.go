package pannier

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/rate"
	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/clock"
	internalforms "github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/store"
)

// The files visitors send with forms (ADR 0034, phase 4): the private
// disk, the submit routes' limits before anything reads the body, the
// uploads taken out of the answers, and the downloads.

// multipartFraming is what a multipart body may hold beyond its files and
// its text: boundaries and part headers.
const multipartFraming = 64 << 10

// The names of the submit routes, which alone of Pannier's routes but the
// media uploads may take files, and only for a form with a file field.
var submitRoutes = map[string]bool{
	brand.Slug + ".forms.submit":     true,
	brand.Slug + ".api.forms.submit": true,
}

// checkFormsDisk refuses a forms disk that is public (ADR 0034, phase 4):
// missing, the media disk, a LocalDisk with Public, a CloudDisk or S3Disk
// with a URL, or a ReadThroughDisk over any of those.
func checkFormsDisk(cfg *config.Config, name, media string) error {
	var check func(name string, depth int) string
	check = func(name string, depth int) string {
		if name == media {
			return fmt.Sprintf("is the media disk (Config.MediaDisk, %q), whose files are public", name)
		}
		disk, ok := cfg.Filesystems.Disks[name]
		if !ok || disk == nil {
			return fmt.Sprintf("names the disk %q, which config.Filesystems.Disks does not have", name)
		}
		switch d := disk.(type) {
		case config.LocalDisk:
			if d.Public {
				return fmt.Sprintf("names the disk %q, which is public (LocalDisk with Public)", name)
			}
		case config.S3Disk:
			if d.URL != "" {
				return fmt.Sprintf("names the disk %q, an S3 disk with a public URL", name)
			}
		case config.CloudDisk:
			if d.URL != "" {
				return fmt.Sprintf("names the disk %q, a public Laravel Cloud bucket (it has a URL)", name)
			}
		case config.ReadThroughDisk:
			if depth > 4 {
				return fmt.Sprintf("names the disk %q, whose read-through disks name each other", name)
			}
			for _, inner := range []string{d.Primary, d.Fallback} {
				if why := check(inner, depth+1); why != "" {
					return fmt.Sprintf("names the read-through disk %q, over a disk that %s", name, why)
				}
			}
		}
		return ""
	}
	if why := check(name, 0); why != "" {
		return fmt.Errorf("pannier: Forms.Disk %s; the files visitors send with forms need a private disk, such as %q (see docs/forms.md)", why, forms.DefaultDisk)
	}
	return nil
}

// submitMemo is what the submit routes' middleware learned about the form
// before the body was read: the published form, read once, and whether
// the rate limits counted the submission.
type submitMemo struct {
	key     string
	form    *forms.Definition
	read    bool
	limited bool
}

type submitMemoKey struct{}

func memoOf(ctx context.Context) *submitMemo {
	m, _ := ctx.Value(submitMemoKey{}).(*submitMemo)
	return m
}

// submitForm returns the published form a submit route names, in the
// default locale (a file field's limits are the same in every locale), or
// nil.
func (g *Pannier) submitForm(r *web.Request) *forms.Definition {
	key := r.PathValue("form")
	m := memoOf(r.Context())
	if m != nil && m.read && m.key == key {
		return m.form
	}
	d, err := g.Forms().Definition(r, key, "")
	if err != nil {
		d = nil
	}
	if m != nil {
		m.key, m.form, m.read = key, d, true
	}
	return d
}

// submitLimits sets a submit route's limits for its form before anything
// reads the body, as takesNoFiles does for every other route: no file,
// and no more multipart body than the body limit, unless the form is open
// and has a file field. Then the body may hold what its file fields take
// together (at most Forms.MaxUpload), its text and the framing, and as
// many files as they take. On the web route, where Laravel Go's CSRF check
// may read the body before Pannier's own middleware, a visitor over a rate
// limit gets no file either.
func (g *Pannier) submitLimits(r *web.Request) *web.Request {
	r = r.WithContext(context.WithValue(r.Context(), submitMemoKey{}, &submitMemo{}))
	limits := noFiles(r.Limits())
	if d := g.submitForm(r); d != nil && d.HasFiles() && d.Open(clock.Now(r)) {
		onWeb := r.Route().Name == brand.Slug+".forms.submit"
		if !onWeb || !g.overSubmissionLimit(r, d.ID, r.IP()) {
			limits = g.formLimits(r.Limits(), d)
		}
	}
	r.SetLimits(limits)
	return r
}

// noFiles is limits without files.
func noFiles(limits web.Limits) web.Limits {
	limits.Files = 0
	if limits.Body >= 0 && (limits.Uploads < 0 || limits.Uploads > limits.Body) {
		limits.Uploads = limits.Body
	}
	return limits
}

// formLimits is limits for a form with a file field.
func (g *Pannier) formLimits(limits web.Limits, d *forms.Definition) web.Limits {
	bytes, files := d.UploadLimit(g.formsCfg.MaxFileSize, g.formsCfg.MaxUpload)
	limits.Uploads = bytes + g.formsCfg.MaxBody + multipartFraming
	limits.Files = files
	return limits
}

// submitRouteLimits are the submit routes' own limits: the most any form
// may need. submitLimits lowers them for each form before the body is
// read.
func (g *Pannier) submitRouteLimits() web.Limits {
	return web.Limits{
		Body:    g.formsCfg.MaxBody,
		Uploads: g.formsCfg.MaxUpload + g.formsCfg.MaxBody + multipartFraming,
		Files:   internalforms.MaxFileFields * internalforms.MaxFilesPerField,
	}
}

// overSubmissionLimit reports whether a submission from ip to form would
// be over one of the rate limits, without counting it.
func (g *Pannier) overSubmissionLimit(ctx context.Context, formID, ip string) bool {
	l := g.formsCfg.RateLimits
	over := func(key string, limit rate.Limit) bool {
		_, err := rate.Check(ctx, key, limit)
		var tooMany *rate.TooManyAttemptsError
		return errors.As(err, &tooMany)
	}
	return l.PerAddressMinute > 0 && over("pannier-forms:"+formID+":"+ip, rate.PerMinute(l.PerAddressMinute)) ||
		l.PerAddressHour > 0 && over("pannier-forms:"+formID+":"+ip, rate.PerHour(l.PerAddressHour)) ||
		l.PerFormHour > 0 && over("pannier-forms:"+formID, rate.PerHour(l.PerFormHour)) ||
		l.AddressHour > 0 && over("pannier-forms-ip:"+ip, rate.PerHour(l.AddressHour))
}

// beforeSubmitBody runs on a submit route after its sign-in and session
// middleware and before the body is read: the rate limits (unless p may
// create the form's submissions), then the body itself, so a 413 is the
// visitor's message. It returns the response that ends the request, or
// nil to go on. toPage says the site's own route, whose errors go back to
// the page.
func (g *Pannier) beforeSubmitBody(r *web.Request, p access.Principal, toPage bool) *web.Response {
	d := g.submitForm(r)
	if d == nil {
		return nil // The handler answers 404.
	}
	chain := g.Registry().Chain(cmp.Or(r.URL.Query().Get("locale"), g.Registry().DefaultLocale()), true)
	messages := g.formMessages()
	trusted := p.Kind != access.Guest && g.store.AllowSubmissions(r, p, access.Create, d.ID) == nil
	if !trusted {
		if m := memoOf(r.Context()); m != nil {
			m.limited = true
		}
		if err := g.countSubmission(r, d.ID, messages, chain); err != nil {
			return g.submitRefused(r, d.Slug, toPage, err)
		}
	} else if d.HasFiles() && d.Open(clock.Now(r)) {
		limits := r.Limits()
		r.SetLimits(g.formLimits(limits, d))
	}
	err := r.ParseInput()
	var tooLarge *web.Error
	if err != nil && d.HasFiles() && errors.As(err, &tooLarge) && tooLarge.Status == http.StatusRequestEntityTooLarge {
		message := messages.Text(chain, internalforms.MsgFilesTotal, "size", internalforms.FormatSize(g.formsCfg.MaxUpload))
		return g.submitRefused(r, d.Slug, toPage, &store.FormError{Status: http.StatusRequestEntityTooLarge, Message: message})
	}
	// Any other problem with the body is the router's to answer.
	return nil
}

// countSubmission counts a submission against the forms' rate limits, and
// returns the visitor's 429.
func (g *Pannier) countSubmission(r *web.Request, formID string, messages internalforms.Messages, chain []string) error {
	if err := g.limitSubmission(r, formID, r.IP()); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			minutes := max(1, int(math.Ceil(tooMany.RetryAfter.Minutes())))
			return &tooManyError{wait: tooMany, message: messages.Text(chain, internalforms.MsgTooMany, "count", minutes)}
		}
		return err
	}
	return nil
}

// submitRefused answers a submit refused before its body was read: JSON
// on the API, a redirect back to the page with the error on the web
// route.
func (g *Pannier) submitRefused(r *web.Request, slug string, toPage bool, err error) *web.Response {
	if !toPage {
		return formFail(err)
	}
	var fe *store.FormError
	var tm *tooManyError
	var message string
	switch {
	case errors.As(err, &fe):
		message = fe.Message
	case errors.As(err, &tm):
		message = tm.message
	default:
		return web.Fail(err)
	}
	return web.Redirect(backTo(r)).WithErrors(&web.InputError{
		Fields: validation.Errors{{Field: "_form", Messages: []string{message}}}, Bag: formBagPrefix + slug,
	})
}

// submitGate is the web submit route's middleware: beforeSubmitBody for a
// visitor.
type submitGate struct{ g *Pannier }

func (m submitGate) Handle(r *web.Request, next web.Next) *web.Response {
	if res := m.g.beforeSubmitBody(r, access.GuestPrincipal(), true); res != nil {
		return res
	}
	return next(r)
}

// uploadsOf takes the files out of a submit's input: each *web.Upload,
// alone or in a list, becomes a forms.Upload under its key, in the order
// sent. What is left are the answers.
func uploadsOf(input map[string]any) (map[string]any, []internalforms.Upload) {
	var files []internalforms.Upload
	add := func(key string, u *web.Upload) {
		files = append(files, internalforms.Upload{
			Field: key, Name: u.Name, Size: u.Size,
			Open: func() (internalforms.UploadFile, error) { return u.Open() },
		})
	}
	answers := make(map[string]any, len(input))
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		switch v := input[k].(type) {
		case *web.Upload:
			add(k, v)
		case []any:
			uploads := 0
			for _, it := range v {
				if u, ok := it.(*web.Upload); ok {
					add(k, u)
					uploads++
				}
			}
			if uploads < len(v) {
				answers[k] = v
			}
		default:
			answers[k] = v
		}
	}
	return answers, files
}

// --- Downloads ---------------------------------------------------------------

// downloadSubmissionFile answers a download of a file of a submission, for
// p, who needs read on its form's submissions: an attachment, with the
// type judged when it was sent, nosniff, a sandbox CSP, no caching and
// same-origin CORP. submission.file_downloaded is recorded for each
// response that starts at the first byte, so resuming a download is not
// recorded again.
func (g *Pannier) downloadSubmissionFile(r *web.Request, p access.Principal, submissionID, fileID string) (*web.Response, error) {
	f, err := g.store.SubmissionFileFor(r, p, submissionID, fileID)
	if err != nil {
		return nil, err
	}
	if f.Path == "" || f.Disk != g.store.SubmissionFilesDisk() {
		return nil, store.ErrSubmissionFileMissing
	}
	disk := storage.Use(f.Disk)
	exists, err := disk.Exists(r, f.Path)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, store.ErrSubmissionFileMissing
	}
	if fromStart(r.Header.Get("Range")) {
		if err := g.store.RecordFileDownload(r, p, f); err != nil {
			return nil, err
		}
	}
	res := web.DiskDownload(disk, f.Path, f.Name)
	res.Header.Set("Content-Type", cmp.Or(f.Type, "application/octet-stream"))
	res.Header.Set("Cache-Control", "private, no-store")
	res.Header.Set("Cross-Origin-Resource-Policy", "same-origin")
	return res, nil
}

// fromStart reports whether a request with the Range header rng gets the
// file from its first byte: no range, or one that starts at 0.
func fromStart(rng string) bool {
	rng = strings.TrimSpace(rng)
	if rng == "" {
		return true
	}
	spec, ok := strings.CutPrefix(rng, "bytes=")
	if !ok {
		return true // Not a range Pannier serves: the whole file goes.
	}
	first, _, _ := strings.Cut(spec, ",")
	start, _, _ := strings.Cut(strings.TrimSpace(first), "-")
	return strings.TrimLeft(start, "0") == "" && start != ""
}

// OpenFile opens a file a visitor sent with a submission, for the
// application's own code, such as an AfterWrite hook that hands it to
// another system (ADR 0034, phase 4). It checks no permission and records
// nothing: there is no route to it. The caller closes the file. A file the
// honeypot caught, or one missing from the disk, is an error that matches
// fs.ErrNotExist; an unknown submission or file is store.ErrNotFound.
func (s *FormsService) OpenFile(ctx context.Context, submissionID, fileID string) (io.ReadCloser, error) {
	f, err := s.g.store.FindSubmissionFile(ctx, submissionID, fileID)
	if err != nil {
		return nil, err
	}
	rc, err := s.g.store.OpenSubmissionFile(ctx, f)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("pannier: the file %s of submission %s is not kept: %w", fileID, submissionID, fs.ErrNotExist)
		}
		return nil, err
	}
	return rc, nil
}

// formsDiskStore is the store's option for the forms disk.
func (g *Pannier) formsDiskStore() store.Option {
	return store.WithSubmissionFiles(mediaDisk{storage.Use(g.formsCfg.Disk)}, g.formsCfg.Disk)
}

// formFilesCount counts the files the forms disk keeps, for pannier:backup,
// or is nil without forms.
func (g *Pannier) formFilesCount() func(ctx context.Context) (string, int, error) {
	if !g.hasForms {
		return nil
	}
	return func(ctx context.Context) (string, int, error) {
		if !audit.Ready(ctx, store.SubmissionFilesTable) {
			return g.formsCfg.Disk, 0, nil
		}
		n, err := db.Table(store.SubmissionFilesTable).WhereNotNull("path").Count(ctx)
		return g.formsCfg.Disk, n, err
	}
}
