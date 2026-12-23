package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/rate"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
)

// UsageTable holds one row per request (ADR 0053, section 6): who, which
// task, the provider and model, the tokens the provider counted, when,
// and whether it worked. There is no content in it.
var UsageTable = brand.Table("ai_usage")

func createUsage(ctx context.Context) error {
	return schema.Create(ctx, UsageTable, func(t *schema.Blueprint) {
		t.UUID("id").Primary()
		t.String("user_id").Nullable()
		t.String("user_name").Default("")
		t.String("task").Length(30)
		t.String("provider").Length(20)
		t.String("model").Length(200)
		t.BigInteger("input_tokens").Default(0)
		t.BigInteger("output_tokens").Default(0)
		t.Boolean("ok").Default(false)
		// failure is the kind of a failed request (ErrorKind), never what
		// the provider said.
		t.String("failure").Length(30).Default("")
		t.Timestamp("created_at")
		t.Index("created_at")
		t.Index("user_id", "created_at")
	})
}

// The tasks (ADR 0053, section 1). Phase 1 has Translate and Alt text;
// phase 2 the text tasks of a field's menu and Search engine fields.
const (
	TaskTranslate = "translate"
	TaskAltText   = "alt_text"
	TaskShorten   = "shorten"
	TaskRewrite   = "rewrite"
	TaskSpelling  = "fix_spelling"
	TaskSEO       = "seo"
)

// Tasks lists the tasks.
var Tasks = []string{TaskTranslate, TaskAltText, TaskShorten, TaskRewrite, TaskSpelling, TaskSEO}

// TextTasks are the tasks of a text field's menu, which change one value.
var TextTasks = []string{TaskShorten, TaskRewrite, TaskSpelling}

// Usage is one request.
type Usage struct {
	UserID, UserName string
	Task             string
	Provider, Model  string
	InputTokens      int64
	OutputTokens     int64
	OK               bool
	Failure          ErrorKind
	At               time.Time
}

// Pending is the failure of a usage row whose request is still with the
// provider: reserve writes it, finish replaces it. A row left pending by a
// server that stopped mid-request still counts as a request.
const Pending ErrorKind = "pending"

// reserve counts a request against the limits before it is sent (ADR 0053,
// review fixes): in one transaction, it locks the settings row (writers
// queue on it on PostgreSQL; SQLite's immediate transactions serialize
// them), checks the limits as that row holds them, and writes the
// request's usage row as pending, at start. Two requests at once can then
// not both take the last one of a day. The provider is asked outside the
// transaction, and finish fills in the row. It returns the row's ID, ""
// before the usage table exists, or a LimitError.
func reserve(ctx context.Context, u Usage, s Settings, p access.Principal) (string, error) {
	if !audit.Ready(ctx, UsageTable) {
		return "", nil
	}
	id := uuid.Must(uuid.NewV7()).String()
	// Its own branch: a request served at the same time within one
	// transaction, as tests serve them, waits its turn behind this one.
	// Outside a transaction it changes nothing.
	err := db.Transaction(db.Concurrent(context.WithoutCancel(ctx)), func(ctx context.Context) error {
		if Ready(ctx) {
			var rows []settingsRow
			if err := db.Table(SettingsTable).Select("id", "monthly_tokens", "daily_requests").OrderBy("id").Limit(1).LockForUpdate().GetInto(ctx, &rows); err != nil {
				return err
			}
			if len(rows) == 1 {
				s.MonthlyTokens, s.DailyRequests = rows[0].MonthlyTokens, rows[0].DailyRequests
			}
		}
		if err := checkLimits(ctx, s, p, u.At); err != nil {
			return err
		}
		u.Failure = Pending
		return insertUsage(ctx, id, u)
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// finish fills in a reserved usage row with the request's outcome and
// tokens; its time stays the start's, so a request that ends after
// midnight counts in the day it began.
func finish(ctx context.Context, id string, u Usage) {
	if id == "" {
		recordUsage(ctx, u)
		return
	}
	_, err := db.Table(UsageTable).WhereEq("id", id).Update(context.WithoutCancel(ctx), db.Values{
		"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens, "ok": u.OK, "failure": string(u.Failure),
	})
	if err != nil {
		slog.ErrorContext(ctx, "pannier: could not record AI usage", "error", err)
	}
}

// recordUsage writes a usage row. It runs outside any transaction of the
// request, so a refused answer is counted too.
func recordUsage(ctx context.Context, u Usage) {
	if !audit.Ready(ctx, UsageTable) {
		return
	}
	if u.At.IsZero() {
		u.At = time.Now()
	}
	if err := insertUsage(context.WithoutCancel(ctx), uuid.Must(uuid.NewV7()).String(), u); err != nil {
		slog.ErrorContext(ctx, "pannier: could not record AI usage", "error", err)
	}
}

func insertUsage(ctx context.Context, id string, u Usage) error {
	var user any
	if u.UserID != "" {
		user = u.UserID
	}
	return db.Table(UsageTable).Insert(ctx, db.Values{
		"id": id, "user_id": user, "user_name": truncate(u.UserName, 255),
		"task": u.Task, "provider": u.Provider, "model": truncate(u.Model, 200),
		"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens, "ok": u.OK, "failure": string(u.Failure),
		"created_at": u.At.UTC().Truncate(time.Microsecond),
	})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// monthStart is the first instant of t's month, in UTC.
func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// dayStart is the first instant of t's day, in UTC.
func dayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// MonthTokens is how many tokens the site used in now's month.
func MonthTokens(ctx context.Context, now time.Time) (int64, error) {
	if !audit.Ready(ctx, UsageTable) {
		return 0, nil
	}
	q := db.Table(UsageTable).WhereGe("created_at", monthStart(now))
	in, err := q.Sum[int64](ctx, "input_tokens")
	if err != nil {
		return 0, err
	}
	out, err := db.Table(UsageTable).WhereGe("created_at", monthStart(now)).Sum[int64](ctx, "output_tokens")
	return in + out, err
}

// DayRequests is how many requests userID made on now's day.
func DayRequests(ctx context.Context, userID string, now time.Time) (int64, error) {
	if !audit.Ready(ctx, UsageTable) {
		return 0, nil
	}
	n, err := db.Table(UsageTable).WhereEq("user_id", userID).WhereGe("created_at", dayStart(now)).Count(ctx)
	return int64(n), err
}

// LimitError is a request a limit refuses, with the sentence that says
// which (ADR 0053, section 6).
type LimitError struct {
	// Reason is monthly_tokens or daily_requests.
	Reason string
	Text   i18n.Message
}

func (e *LimitError) Error() string { return i18n.English(e.Text) }

// StatusCode is 429.
func (e *LimitError) StatusCode() int { return http.StatusTooManyRequests }

// checkLimits returns a LimitError when a limit refuses p's request now.
func checkLimits(ctx context.Context, s Settings, p access.Principal, now time.Time) error {
	if s.MonthlyTokens != nil {
		used, err := MonthTokens(ctx, now)
		if err != nil {
			return err
		}
		if used >= *s.MonthlyTokens {
			return &LimitError{Reason: FieldMonthlyTokens, Text: i18n.M("server.ai.monthlyLimit", "month", i18n.M("server.month."+strings.ToLower(now.UTC().Month().String())))}
		}
	}
	if s.DailyRequests != nil {
		used, err := DayRequests(ctx, p.ID, now)
		if err != nil {
			return err
		}
		if used >= *s.DailyRequests {
			return &LimitError{Reason: FieldDailyRequests, Text: i18n.M("server.ai.dailyLimit", "count", *s.DailyRequests)}
		}
	}
	return nil
}

// noteRefusal records ai.refused: the task and the reason, at most once
// per person and reason an hour (ADR 0053, section 7), whichever task
// came first; the task is in the event's data. Errors are logged, never
// the request's.
func noteRefusal(ctx context.Context, p access.Principal, task, reason string, data map[string]any) {
	sum := sha256.Sum256([]byte(reason))
	key := "pannier-ai-refused:" + p.ID + ":" + hex.EncodeToString(sum[:8])
	if _, err := rate.Attempt(context.WithoutCancel(ctx), key, rate.PerHour(1)); err != nil {
		var limited *rate.TooManyAttemptsError
		if !errors.As(err, &limited) {
			slog.WarnContext(ctx, "pannier: could not coalesce an AI refusal", "error", err)
		}
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	data["task"], data["reason"] = task, reason
	if _, err := audit.Record(context.WithoutCancel(ctx), audit.Event{
		Event: audit.AIRefused, Outcome: audit.Denied, Subject: access.AI, Data: data,
	}.Actor(p)); err != nil {
		slog.ErrorContext(ctx, "pannier: could not record an AI refusal", "error", err)
	}
}

// ModelUsage is a month's usage of one model.
type ModelUsage struct {
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	Requests     int64  `json:"requests"`
	Failed       int64  `json:"failed"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

// PersonUsage is a month's usage of one person.
type PersonUsage struct {
	UserID       string `json:"user_id"`
	Name         string `json:"name"`
	Requests     int64  `json:"requests"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

// Month is the usage of now's month, per model and per person.
type Month struct {
	Start   time.Time     `json:"start"`
	Tokens  int64         `json:"tokens"`
	Models  []ModelUsage  `json:"models"`
	People  []PersonUsage `json:"people"`
	Request int64         `json:"requests"`
}

// MonthUsage sums now's month.
func MonthUsage(ctx context.Context, now time.Time) (Month, error) {
	out := Month{Start: monthStart(now), Models: []ModelUsage{}, People: []PersonUsage{}}
	if !audit.Ready(ctx, UsageTable) {
		return out, nil
	}
	var rows []struct {
		UserID       *string `db:"user_id"`
		UserName     string  `db:"user_name"`
		Provider     string  `db:"provider"`
		Model        string  `db:"model"`
		InputTokens  int64   `db:"input_tokens"`
		OutputTokens int64   `db:"output_tokens"`
		OK           bool    `db:"ok"`
		Failure      string  `db:"failure"`
	}
	// A month's rows are few (one per request a person asked for), so they
	// are summed here rather than in SQL the two databases write alike.
	if err := db.Table(UsageTable).Select("user_id", "user_name", "provider", "model", "input_tokens", "output_tokens", "ok", "failure").
		WhereGe("created_at", out.Start).GetInto(ctx, &rows); err != nil {
		return out, err
	}
	models := map[string]*ModelUsage{}
	people := map[string]*PersonUsage{}
	for _, r := range rows {
		out.Request++
		out.Tokens += r.InputTokens + r.OutputTokens
		key := r.Provider + "/" + r.Model
		m := models[key]
		if m == nil {
			m = &ModelUsage{Provider: r.Provider, Model: r.Model}
			models[key] = m
		}
		m.Requests++
		if !r.OK && r.Failure != string(Pending) {
			m.Failed++
		}
		m.InputTokens += r.InputTokens
		m.OutputTokens += r.OutputTokens
		id := deref(r.UserID)
		pu := people[id]
		if pu == nil {
			pu = &PersonUsage{UserID: id, Name: r.UserName}
			people[id] = pu
		}
		pu.Requests++
		pu.InputTokens += r.InputTokens
		pu.OutputTokens += r.OutputTokens
	}
	for _, m := range models {
		out.Models = append(out.Models, *m)
	}
	for _, pu := range people {
		out.People = append(out.People, *pu)
	}
	slices.SortFunc(out.Models, func(a, b ModelUsage) int {
		return int(b.InputTokens + b.OutputTokens - a.InputTokens - a.OutputTokens)
	})
	slices.SortFunc(out.People, func(a, b PersonUsage) int {
		return int(b.InputTokens + b.OutputTokens - a.InputTokens - a.OutputTokens)
	})
	return out, nil
}
