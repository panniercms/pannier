package webhooks

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

// The states of a webhook.
const (
	Enabled  = "enabled"
	Paused   = "paused"
	Disabled = "disabled"
)

// Why a webhook is paused or disabled.
const (
	// ReasonManual is Pause in the admin, the command or the local API.
	ReasonManual = "manual"
	// ReasonFailing is 72 hours without a successful delivery.
	ReasonFailing = "failing"
	// ReasonGone is a 410 Gone from the receiver.
	ReasonGone = "gone"
	// ReasonRestored is a restore from a backup: check the URL first.
	ReasonRestored = "restored"
	// ReasonAddressChanged is APP_URL differing from the one the webhook
	// was saved under: a database copied to another environment.
	ReasonAddressChanged = "address_changed"
)

// Webhook is a subscription, without its secrets.
type Webhook struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// URL is where messages go, in the clear. It is stored encrypted with
	// APP_KEY, as the secrets and headers are (ADR 0045, note of
	// 2026-12-11): a URL often carries a token in its path or query. It is
	// empty when no key of APP_KEY or APP_PREVIOUS_KEYS reads it.
	URL string `json:"url"`
	// MaskedURL is URL with its path and query hidden (MaskURL), for lists
	// and for people who may only read webhooks.
	MaskedURL string `json:"url_masked"`
	Status    string `json:"status"`
	// Reason says why it is paused or disabled, and ReasonData holds the
	// reason's details (the restore's date, the old and new addresses).
	Reason     string            `json:"reason"`
	ReasonData map[string]string `json:"reason_data"`
	// Events are event names and families ("record.*").
	Events []string `json:"events"`
	// Collections are the collections it hears of; empty means every one
	// its role may read.
	Collections []string `json:"collections"`
	// Locales are the content locales it hears of; empty means every one.
	Locales       []string `json:"locales"`
	ReadsAs       string   `json:"reads_as"`
	IncludeRecord bool     `json:"include_record"`
	IncludeDrafts bool     `json:"include_drafts"`
	// IncludeValues adds a visitor's answers to submission.created, sent
	// to an https:// URL only, sensitive answers never (ADR 0045 phase 3).
	IncludeValues bool `json:"include_values"`
	Concurrency   int  `json:"concurrency"`
	Format        int  `json:"format"`
	// Headers names the custom headers; their values are secret.
	Headers       []string   `json:"headers"`
	SecretSetAt   time.Time  `json:"secret_set_at"`
	PreviousUntil *time.Time `json:"previous_until"`
	// SiteURL is the APP_URL it was saved under.
	SiteURL string `json:"site_url"`
	// Declared marks a webhook declared in the application's code
	// (Config.Webhooks.Declared, ADR 0045 phase 4): its settings and secret
	// follow the code and the environment, and nobody edits them.
	Declared      bool       `json:"declared"`
	EnabledAt     time.Time  `json:"enabled_at"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastFailureAt *time.Time `json:"last_failure_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`

	notifiedAt *time.Time
	sealedURL  string
	secret     string
	previous   *string
	headers    *string
}

// row is a row of Table.
type row struct {
	ID                string     `db:"id"`
	Name              string     `db:"name"`
	URL               string     `db:"url"`
	Status            string     `db:"status"`
	StatusReason      string     `db:"status_reason"`
	StatusData        *string    `db:"status_data"`
	Events            string     `db:"events"`
	Collections       string     `db:"collections"`
	Locales           string     `db:"locales"`
	ReadsAs           string     `db:"reads_as"`
	IncludeRecord     bool       `db:"include_record"`
	IncludeDrafts     bool       `db:"include_drafts"`
	IncludeValues     bool       `db:"include_values"`
	Concurrency       int        `db:"concurrency"`
	Format            int        `db:"format"`
	Secret            string     `db:"secret"`
	SecretSetAt       time.Time  `db:"secret_set_at"`
	PreviousSecret    *string    `db:"previous_secret"`
	PreviousUntil     *time.Time `db:"previous_until"`
	Headers           *string    `db:"headers"`
	HeaderNames       string     `db:"header_names"`
	SiteURL           string     `db:"site_url"`
	DeclaredKey       *string    `db:"declared_key"`
	EnabledAt         time.Time  `db:"enabled_at"`
	LastSuccessAt     *time.Time `db:"last_success_at"`
	LastFailureAt     *time.Time `db:"last_failure_at"`
	FailingNotifiedAt *time.Time `db:"failing_notified_at"`
	CreatedAt         time.Time  `db:"created_at"`
	UpdatedAt         time.Time  `db:"updated_at"`
}

var columns = []string{"id", "name", "url", "status", "status_reason", "status_data", "events", "collections", "locales", "reads_as",
	"include_record", "include_drafts", "include_values", "concurrency", "format", "secret", "secret_set_at", "previous_secret", "previous_until",
	"headers", "header_names", "site_url", "declared_key", "enabled_at", "last_success_at", "last_failure_at", "failing_notified_at", "created_at", "updated_at"}

func (r row) webhook(ctx context.Context) Webhook {
	w := Webhook{
		ID: r.ID, Name: r.Name, Status: r.Status, Reason: r.StatusReason, ReasonData: jsonMap(r.StatusData),
		Events: jsonList(r.Events), Collections: jsonList(r.Collections), Locales: jsonList(r.Locales), ReadsAs: r.ReadsAs,
		IncludeRecord: r.IncludeRecord, IncludeDrafts: r.IncludeDrafts, IncludeValues: r.IncludeValues, Concurrency: max(1, r.Concurrency), Format: max(1, r.Format),
		Headers: jsonList(r.HeaderNames), SecretSetAt: r.SecretSetAt.UTC(), PreviousUntil: utcPtr(r.PreviousUntil),
		SiteURL: r.SiteURL, Declared: r.DeclaredKey != nil, EnabledAt: r.EnabledAt.UTC(), LastSuccessAt: utcPtr(r.LastSuccessAt), LastFailureAt: utcPtr(r.LastFailureAt),
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
		notifiedAt: utcPtr(r.FailingNotifiedAt), sealedURL: r.URL, secret: r.Secret, previous: r.PreviousSecret, headers: r.Headers,
	}
	if plain, err := crypt.DecryptString(ctx, r.URL); err == nil {
		w.URL, w.MaskedURL = plain, MaskURL(plain)
	}
	return w
}

// URLUnreadable reports whether no key of APP_KEY or APP_PREVIOUS_KEYS
// reads the webhook's URL: nothing is sent until it is saved again.
func (w Webhook) URLUnreadable() bool { return w.URL == "" }

// MaskURL returns raw with its user information, path, query and fragment
// hidden: "https://hooks.example.com/…". A webhook's URL often carries a
// token there; the scheme and host say where messages go.
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if raw == "" {
			return ""
		}
		return "…"
	}
	out := u.Scheme + "://" + u.Host
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		out += "/…"
	}
	return out
}

// SealURL encrypts a webhook URL for the url column.
func SealURL(ctx context.Context, plain string) (string, error) {
	return crypt.EncryptString(ctx, plain)
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// ErrNotFound is a webhook or message that does not exist.
var ErrNotFound = errors.New("webhooks: not found")

// List returns every webhook, by name.
func List(ctx context.Context) ([]Webhook, error) {
	var rows []row
	if err := db.Table(Table).Select(columns...).OrderBy("name").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]Webhook, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.webhook(ctx))
	}
	return out, nil
}

// Find returns one webhook.
func Find(ctx context.Context, id string) (Webhook, error) {
	if !looksLikeID(id) {
		return Webhook{}, ErrNotFound
	}
	var rows []row
	if err := db.Table(Table).Select(columns...).WhereEq("id", id).Limit(1).GetInto(ctx, &rows); err != nil {
		return Webhook{}, err
	}
	if len(rows) == 0 {
		return Webhook{}, ErrNotFound
	}
	return rows[0].webhook(ctx), nil
}

// FindForUpdate is Find inside a transaction, locking the row where the
// database can.
func FindForUpdate(ctx context.Context, id string) (Webhook, error) {
	if !looksLikeID(id) {
		return Webhook{}, ErrNotFound
	}
	var rows []row
	if err := db.Table(Table).Select(columns...).WhereEq("id", id).Limit(1).LockForUpdate().GetInto(ctx, &rows); err != nil {
		return Webhook{}, err
	}
	if len(rows) == 0 {
		return Webhook{}, ErrNotFound
	}
	return rows[0].webhook(ctx), nil
}

func looksLikeID(id string) bool {
	return len(id) == 36 && strings.Count(id, "-") == 4
}

// Values are what Insert and Update write.
type Values struct {
	Name          string
	URL           string
	Events        []string
	Collections   []string
	Locales       []string
	ReadsAs       string
	IncludeRecord bool
	IncludeDrafts bool
	IncludeValues bool
	Concurrency   int
	SiteURL       string
	// Headers are the custom headers by name, in the clear; nil keeps
	// them as they are.
	Headers map[string]string
	// DeclaredKey marks a webhook declared in code, by its name there.
	// Insert writes it; Update never changes it.
	DeclaredKey string
}

// Insert adds a webhook, enabled, with secret, and returns it.
func Insert(ctx context.Context, id string, v Values, secret string, now time.Time) (Webhook, error) {
	sealed, err := crypt.EncryptString(ctx, secret)
	if err != nil {
		return Webhook{}, err
	}
	sealedURL, err := SealURL(ctx, v.URL)
	if err != nil {
		return Webhook{}, err
	}
	now = utc(now)
	values := db.Values{
		"id": id, "name": v.Name, "url": sealedURL, "status": Enabled, "status_reason": "", "status_data": nil,
		"events": db.NewJSON(nonNil(v.Events)), "collections": db.NewJSON(nonNil(v.Collections)), "locales": db.NewJSON(nonNil(v.Locales)),
		"reads_as": v.ReadsAs, "include_record": v.IncludeRecord, "include_drafts": v.IncludeDrafts, "include_values": v.IncludeValues, "concurrency": max(1, v.Concurrency),
		"format": 1, "secret": sealed, "secret_set_at": now, "header_names": db.NewJSON([]string{}), "site_url": v.SiteURL,
		"enabled_at": now, "created_at": now, "updated_at": now,
	}
	if v.DeclaredKey != "" {
		values["declared_key"] = v.DeclaredKey
	}
	if err := sealHeaders(ctx, values, v.Headers); err != nil {
		return Webhook{}, err
	}
	if err := db.Table(Table).Insert(ctx, values); err != nil {
		return Webhook{}, err
	}
	invalidate()
	return Find(ctx, id)
}

// Update changes a webhook's settings. An empty URL keeps the one saved,
// such as one this server's keys cannot read.
func Update(ctx context.Context, id string, v Values, now time.Time) error {
	values := db.Values{
		"name":   v.Name,
		"events": db.NewJSON(nonNil(v.Events)), "collections": db.NewJSON(nonNil(v.Collections)), "locales": db.NewJSON(nonNil(v.Locales)),
		"reads_as": v.ReadsAs, "include_record": v.IncludeRecord, "include_drafts": v.IncludeDrafts, "include_values": v.IncludeValues, "concurrency": max(1, v.Concurrency),
		"site_url": v.SiteURL, "updated_at": utc(now),
	}
	if v.URL != "" {
		sealed, err := SealURL(ctx, v.URL)
		if err != nil {
			return err
		}
		values["url"] = sealed
	}
	if v.Headers != nil {
		if err := sealHeaders(ctx, values, v.Headers); err != nil {
			return err
		}
	}
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, values)
	invalidate()
	return err
}

func sealHeaders(ctx context.Context, values db.Values, headers map[string]string) error {
	if len(headers) == 0 {
		values["headers"], values["header_names"] = nil, db.NewJSON([]string{})
		return nil
	}
	raw, _ := json.Marshal(headers)
	sealed, err := crypt.EncryptString(ctx, string(raw))
	if err != nil {
		return err
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	values["headers"], values["header_names"] = sealed, db.NewJSON(names)
	return nil
}

// Delete deletes a webhook with its messages, attempts and lease.
func Delete(ctx context.Context, id string) error {
	if _, err := db.Table(AttemptsTable).WhereIn("message_id", db.Table(MessagesTable).Select("id").WhereEq("webhook_id", id)).Delete(ctx); err != nil {
		return err
	}
	if _, err := db.Table(MessagesTable).WhereEq("webhook_id", id).Delete(ctx); err != nil {
		return err
	}
	_, err := db.Table(Table).WhereEq("id", id).Delete(ctx)
	invalidate()
	return err
}

// SetStatus enables, pauses or disables a webhook, with a reason and its
// details. Enabling starts the 72 hours of the failing rule again.
func SetStatus(ctx context.Context, id, status, reason string, data map[string]string, now time.Time) error {
	values := db.Values{"status": status, "status_reason": reason, "updated_at": utc(now)}
	if len(data) > 0 {
		values["status_data"] = db.NewJSON(data)
	} else {
		values["status_data"] = nil
	}
	if status == Enabled {
		values["enabled_at"], values["status_reason"], values["status_data"] = utc(now), "", nil
	}
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, values)
	invalidate()
	return err
}

// PauseAll pauses every webhook that is not already paused or disabled,
// with reason, and returns how many it paused: after a restore.
func PauseAll(ctx context.Context, reason string, data map[string]string, now time.Time) (int, error) {
	values := db.Values{"status": Paused, "status_reason": reason, "updated_at": utc(now), "status_data": nil}
	if len(data) > 0 {
		values["status_data"] = db.NewJSON(data)
	}
	n, err := db.Table(Table).WhereEq("status", Enabled).Update(ctx, values)
	invalidate()
	return int(n), err
}

// --- Secrets ------------------------------------------------------------------

// ErrSecretUnreadable is a secret or header that no key of APP_KEY or
// APP_PREVIOUS_KEYS decrypts.
var ErrSecretUnreadable = errors.New("webhooks: the secret cannot be read with this server's key; rotate it")

// Secrets returns the secrets that sign at now: the current one, then the
// previous one while its overlap lasts.
func (w Webhook) Secrets(ctx context.Context, now time.Time) ([]string, error) {
	current, err := crypt.DecryptString(ctx, w.secret)
	if err != nil {
		return nil, ErrSecretUnreadable
	}
	out := []string{current}
	if w.previous != nil && w.PreviousUntil != nil && now.Before(*w.PreviousUntil) {
		if prev, err := crypt.DecryptString(ctx, *w.previous); err == nil {
			out = append(out, prev)
		}
	}
	return out, nil
}

// HeaderValues returns the custom headers in the clear.
func (w Webhook) HeaderValues(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	if w.headers == nil || *w.headers == "" {
		return out, nil
	}
	plain, err := crypt.DecryptString(ctx, *w.headers)
	if err != nil {
		return nil, ErrSecretUnreadable
	}
	_ = json.Unmarshal([]byte(plain), &out)
	return out, nil
}

// KeyState says how the webhook's URL, secrets and headers decrypt: "ok",
// "previous_key" (only a key of APP_PREVIOUS_KEYS reads one: run
// pannier:reencrypt) or "unreadable".
func (w Webhook) KeyState(ctx context.Context) string {
	state := "ok"
	for _, payload := range []*string{&w.sealedURL, &w.secret, w.previous, w.headers} {
		if payload == nil || *payload == "" {
			continue
		}
		if _, err := crypt.DecryptString(ctx, *payload); err != nil {
			return "unreadable"
		}
		if needsPrevious(ctx, *payload) {
			state = "previous_key"
		}
	}
	return state
}

// Rotate makes secret the current one; the old one keeps signing until
// until (nil or a time not after now ends it at once).
func Rotate(ctx context.Context, w Webhook, secret string, until *time.Time, now time.Time) error {
	sealed, err := crypt.EncryptString(ctx, secret)
	if err != nil {
		return err
	}
	values := db.Values{"secret": sealed, "secret_set_at": utc(now), "updated_at": utc(now), "previous_secret": nil, "previous_until": nil}
	if until != nil && until.After(now) {
		values["previous_secret"], values["previous_until"] = w.secret, utc(*until)
	}
	_, err = db.Table(Table).WhereEq("id", w.ID).Update(ctx, values)
	return err
}

// EndPrevious stops the previous secret signing now.
func EndPrevious(ctx context.Context, id string, now time.Time) error {
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, db.Values{"previous_secret": nil, "previous_until": nil, "updated_at": utc(now)})
	return err
}

// Reencrypt encrypts again with the current key every URL, secret and header
// that needs a key of APP_PREVIOUS_KEYS, and returns how many webhooks it
// moved and how many no key can read.
func Reencrypt(ctx context.Context) (moved, unreadable int, err error) {
	if !Ready(ctx) {
		return 0, 0, nil
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var rows []row
		if err := db.Table(Table).Select(columns...).GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			values := db.Values{}
			bad := false
			for column, payload := range map[string]*string{"url": &r.URL, "secret": &r.Secret, "previous_secret": r.PreviousSecret, "headers": r.Headers} {
				if payload == nil || *payload == "" {
					continue
				}
				plain, err := crypt.DecryptString(ctx, *payload)
				if err != nil {
					bad = true
					continue
				}
				if !needsPrevious(ctx, *payload) {
					continue
				}
				sealed, err := crypt.EncryptString(ctx, plain)
				if err != nil {
					return err
				}
				values[column] = sealed
			}
			if bad {
				unreadable++
			}
			if len(values) > 0 {
				if _, err := db.Table(Table).WhereEq("id", r.ID).Update(ctx, values); err != nil {
					return err
				}
				moved++
			}
		}
		return nil
	})
	return moved, unreadable, err
}

// needsPrevious reports whether only a key of APP_PREVIOUS_KEYS decrypts
// payload.
func needsPrevious(ctx context.Context, payload string) bool {
	enc, err := crypt.From(ctx)
	if err != nil || len(enc.Keys()) < 2 {
		return false
	}
	current, err := crypt.New("base64:"+base64.StdEncoding.EncodeToString(enc.Keys()[0]), enc.Cipher())
	if err != nil {
		return false
	}
	_, err = current.DecryptString(payload)
	return err != nil
}

// --- Health -------------------------------------------------------------------

// Succeeded records a successful delivery.
func Succeeded(ctx context.Context, id string, now time.Time) error {
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, db.Values{"last_success_at": utc(now)})
	return err
}

// Failed records a failed attempt.
func Failed(ctx context.Context, id string, now time.Time) error {
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, db.Values{"last_failure_at": utc(now)})
	return err
}

// FailingSince is when the webhook's run without a success started: its
// last success, or when it was last enabled.
func (w Webhook) FailingSince() time.Time {
	if w.LastSuccessAt != nil && w.LastSuccessAt.After(w.EnabledAt) {
		return *w.LastSuccessAt
	}
	return w.EnabledAt
}

// ShouldNotifyFailing reports whether a message failing for good now is
// worth a webhook.failing notification: the first after a success, then
// at most one a day.
func (w Webhook) ShouldNotifyFailing(now time.Time) bool {
	if w.notifiedAt == nil {
		return true
	}
	if w.notifiedAt.Before(w.FailingSince()) {
		return true
	}
	return now.Sub(*w.notifiedAt) >= 24*time.Hour
}

// NotifiedFailing records that webhook.failing was sent.
func NotifiedFailing(ctx context.Context, id string, now time.Time) error {
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, db.Values{"failing_notified_at": utc(now)})
	return err
}

// Lease takes the right to send id's messages until now+d, and reports
// whether it got it.
func Lease(ctx context.Context, id string, now time.Time, d time.Duration) (bool, error) {
	n, err := db.Table(Table).WhereEq("id", id).WhereGroup(func(q *db.Query) *db.Query {
		return q.WhereNull("sending_until").OrWhereLe("sending_until", utc(now))
	}).Update(ctx, db.Values{"sending_until": utc(now.Add(d))})
	return n == 1, err
}

// Release gives the lease back.
func Release(ctx context.Context, id string) error {
	_, err := db.Table(Table).WhereEq("id", id).Update(ctx, db.Values{"sending_until": nil})
	return err
}

// AfterRestore empties the outbox, the messages and their attempts, which
// belong to the site the backup was taken from, and pauses every enabled
// webhook with ReasonRestored (ADR 0045, section 6). It returns how many
// it paused.
func AfterRestore(ctx context.Context, now time.Time) (int, error) {
	for _, table := range []string{AttemptsTable, MessagesTable, EventsTable} {
		if _, err := db.Table(table).Delete(ctx); err != nil {
			return 0, err
		}
	}
	if _, err := db.Table(Table).Update(ctx, db.Values{"sending_until": nil}); err != nil {
		return 0, err
	}
	return PauseAll(ctx, ReasonRestored, map[string]string{"date": utc(now).Format(time.RFC3339)}, now)
}
