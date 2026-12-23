package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
)

// The settings are not a collection, for the reasons ADR 0035 gives for
// mail: a collection would put the key within the REST API's reach and
// into every version's snapshot (ADR 0053, section 3).

// SettingsTable holds the one row of AI settings.
var SettingsTable = brand.Table("ai_settings")

// The fields of the settings, by the names the admin, the locks and the
// audit events use.
const (
	FieldProvider      = "provider"
	FieldKey           = "api_key"
	FieldModel         = "model"
	FieldBaseURL       = "base_url"
	FieldReasoning     = "reasoning"
	FieldSpeed         = "speed"
	FieldMonthlyTokens = "monthly_tokens"
	FieldDailyRequests = "daily_requests"
)

// Variables names the environment variable that locks each field.
var Variables = map[string]string{
	FieldProvider:  "PANNIER_AI_PROVIDER",
	FieldKey:       "PANNIER_AI_API_KEY",
	FieldModel:     "PANNIER_AI_MODEL",
	FieldBaseURL:   "PANNIER_AI_BASE_URL",
	FieldReasoning: "PANNIER_AI_REASONING",
	FieldSpeed:     "PANNIER_AI_SPEED",
}

// Env is what the environment says about AI, read once at start.
type Env struct {
	// Production is APP_ENV=production, and AppURL is APP_URL, for
	// pannier:doctor's check of HTTPS.
	Production bool
	AppURL     string
	vars       map[string]string
}

// ReadEnv reads the AI variables.
func ReadEnv(env *config.Env, cfg *config.Config) *Env {
	e := &Env{Production: cfg.App.Env == config.Production, AppURL: cfg.App.URL, vars: map[string]string{}}
	for _, name := range Variables {
		if v, ok := env.Lookup(name); ok {
			e.vars[name] = strings.TrimSpace(v)
		}
	}
	return e
}

// TestEnv returns an Env with the given variables, for tests.
func TestEnv(vars map[string]string) *Env {
	e := &Env{vars: map[string]string{}}
	for k, v := range vars {
		e.vars[k] = v
	}
	return e
}

// Lookup returns a field's variable and value when the environment sets it.
func (e *Env) Lookup(field string) (variable, value string, ok bool) {
	variable = Variables[field]
	if e == nil || variable == "" {
		return "", "", false
	}
	value, ok = e.vars[variable]
	return variable, value, ok
}

// Locked returns the fields the environment sets, with their variables.
func (e *Env) Locked() map[string]string {
	out := map[string]string{}
	for field := range Variables {
		if variable, _, ok := e.Lookup(field); ok {
			out[field] = variable
		}
	}
	return out
}

// settingsRow is the one row of pannier_ai_settings.
type settingsRow struct {
	ID       string `db:",uuid"`
	Provider string
	Model    string
	BaseURL  string `db:"base_url"`
	// APIKey is the provider's key, encrypted with APP_KEY.
	APIKey        *string    `db:"api_key"`
	KeyHint       *string    `db:"key_hint"`
	KeySetAt      *time.Time `db:"key_set_at"`
	KeySetBy      *string    `db:"key_set_by"`
	MonthlyTokens *int64     `db:"monthly_tokens"`
	DailyRequests *int64     `db:"daily_requests"`
	Reasoning     string
	Speed         string
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
	UpdatedBy     *string   `db:"updated_by"`
}

func (settingsRow) TableName() string { return SettingsTable }

// SettingsMigration creates the settings' table (ADR 0053, section 3).
var SettingsMigration = db.Migration{Name: "2026_12_17_000100_create_pannier_ai_tables", Run: func(ctx context.Context) error {
	if err := schema.Create(ctx, SettingsTable, func(t *schema.Blueprint) {
		t.UUID("id").Primary()
		t.String("provider").Length(20).Default("")
		t.String("model").Length(200).Default("")
		t.String("base_url").Length(500).Default("")
		t.Text("api_key").Nullable()
		t.String("key_hint").Length(4).Nullable()
		t.Timestamp("key_set_at").Nullable()
		t.String("key_set_by").Nullable()
		t.BigInteger("monthly_tokens").Nullable()
		t.BigInteger("daily_requests").Nullable()
		t.Timestamps()
		t.String("updated_by").Nullable()
	}); err != nil {
		return err
	}
	return createUsage(ctx)
}}

// TuningMigration adds the reasoning setting, for an OpenAI-compatible
// service, and the speed, for both providers. Empty is the default:
// nothing is sent.
var TuningMigration = db.Migration{Name: "2026_12_17_000200_add_reasoning_and_speed_to_pannier_ai_settings", Run: func(ctx context.Context) error {
	return schema.Alter(ctx, SettingsTable, func(t *schema.Blueprint) {
		t.String("reasoning").Length(10).Default("")
		t.String("speed").Length(10).Default("")
	})
}}

// The states of the key.
const (
	KeyNone        = "none"
	KeySet         = "set"
	KeyEnv         = "env"
	KeyUnreadable  = "unreadable"
	KeyPreviousKey = "previous_key"
)

// Settings are the AI settings as they apply: the saved ones, with the
// environment's values over the fields it sets.
type Settings struct {
	// ID is the settings row; empty before the first save.
	ID       string
	Provider string
	// Model is the model the settings name; ModelOrDefault the one used.
	Model   string
	BaseURL string
	// KeyHint is the last four characters of a saved key.
	KeyHint  string
	KeySetAt *time.Time
	KeySetBy string
	// MonthlyTokens is the site's allowance of tokens a month, and
	// DailyRequests the requests a person may make a day; nil for none.
	MonthlyTokens *int64
	DailyRequests *int64
	// Reasoning is the reasoning setting an OpenAI-compatible service is
	// sent, "" for its default; Speed is SpeedStandard or SpeedFast. Both
	// may come from the environment unchecked: ReasoningInUse and
	// SpeedInUse are what requests send.
	Reasoning string
	Speed     string
	UpdatedAt *time.Time
	UpdatedBy string
	// Locked are the fields the environment sets, by variable.
	Locked map[string]string

	key    string // ciphertext, from the database
	envKey string // plain, from the environment
	// fromEnv is PANNIER_AI_API_KEY present, even empty: the saved key
	// then never applies, and an empty one means AI is off.
	fromEnv bool
}

// HasKey reports whether a key is saved or set in the environment.
func (s Settings) HasKey() bool { return s.key != "" || s.envKey != "" }

// KeyState says whether the key can be read, and with which APP_KEY.
func (s Settings) KeyState(ctx context.Context) string {
	switch {
	case s.fromEnv && s.envKey != "":
		return KeyEnv
	case s.fromEnv, s.key == "":
		return KeyNone
	}
	_, previous, err := decrypt(ctx, s.key)
	switch {
	case err != nil:
		return KeyUnreadable
	case previous:
		return KeyPreviousKey
	}
	return KeySet
}

// ModelOrDefault is the model requests use: the one set, or Anthropic's
// default; "" for an OpenAI-compatible service that names none.
func (s Settings) ModelOrDefault() string {
	if s.Model != "" || s.Provider == OpenAI {
		return s.Model
	}
	return DefaultModel
}

// ReasoningInUse is the reasoning setting requests send: only to an
// OpenAI-compatible service, and only a known one. An unknown value from
// the environment sends nothing, and pannier:doctor says so.
func (s Settings) ReasoningInUse() string {
	if s.ProviderOrDefault() != OpenAI || !slices.Contains(ReasoningLevels, s.Reasoning) {
		return ""
	}
	return s.Reasoning
}

// SpeedInUse is the speed requests use: Fast only where the provider and
// model have it. A value from the environment that does not apply runs at
// standard speed, and pannier:doctor says so.
func (s Settings) SpeedInUse() string {
	if s.Speed != SpeedFast || (s.ProviderOrDefault() == Anthropic && !FastModel(s.ModelOrDefault())) {
		return SpeedStandard
	}
	return SpeedFast
}

// TuningProblems are the environment's reasoning and speed values that do
// not apply as set, for pannier:doctor: the variable and why.
func (s Settings) TuningProblems() map[string]string {
	out := map[string]string{}
	if v, ok := s.Locked[FieldReasoning]; ok {
		switch {
		case !slices.Contains(ReasoningLevels, s.Reasoning):
			out[v] = "is not low, medium or high, so the service's default applies"
		case s.Reasoning != "" && s.ProviderOrDefault() != OpenAI:
			out[v] = "applies only to an OpenAI-compatible service; Anthropic runs at effort low"
		}
	}
	if v, ok := s.Locked[FieldSpeed]; ok {
		switch {
		case !slices.Contains(Speeds, s.Speed):
			out[v] = "is not fast, so requests run at standard speed"
		case s.Speed == SpeedFast && s.SpeedInUse() != SpeedFast:
			out[v] = s.ModelOrDefault() + " has no fast mode, so requests run at standard speed"
		}
	}
	return out
}

// ProviderOrDefault is the provider requests go to.
func (s Settings) ProviderOrDefault() string {
	if s.Provider == "" {
		return Anthropic
	}
	return s.Provider
}

// ModelRef names the provider and model, as the version cause keeps it:
// "anthropic/claude-opus-5-5".
func (s Settings) ModelRef() string { return s.ProviderOrDefault() + "/" + s.ModelOrDefault() }

// On reports whether AI is set up: a key it can read, a known provider, a
// model, and a base URL where the provider needs one. AI is off until a
// key is saved (ADR 0053, section 3).
func (s Settings) On(ctx context.Context) bool {
	if !slices.Contains(Providers, s.ProviderOrDefault()) || s.ModelOrDefault() == "" {
		return false
	}
	if s.ProviderOrDefault() == OpenAI && s.BaseURL == "" {
		return false
	}
	state := s.KeyState(ctx)
	return state == KeySet || state == KeyEnv || state == KeyPreviousKey
}

// Open returns the provider the settings name, with the key in the clear
// only inside it. client is nil but in tests.
func (s Settings) Open(ctx context.Context, client *http.Client) (Provider, error) {
	if !s.On(ctx) {
		return nil, &Error{Kind: Unset}
	}
	key := s.envKey
	if !s.fromEnv {
		plain, _, err := decrypt(ctx, s.key)
		if err != nil {
			return nil, &Error{Kind: Unset, err: ErrKeyUnreadable}
		}
		key = plain
	}
	cfg := Config{
		Provider: s.ProviderOrDefault(), Key: key, Model: s.ModelOrDefault(), BaseURL: s.BaseURL,
		Reasoning: s.ReasoningInUse(), Speed: s.SpeedInUse(),
	}
	cfg.HTTP = client
	return New(cfg)
}

// ErrKeyUnreadable is a saved key that no key in APP_KEY or
// APP_PREVIOUS_KEYS can decrypt.
var ErrKeyUnreadable = errors.New("ai: the saved API key cannot be read with this server's key; enter it again")

func decrypt(ctx context.Context, payload string) (plain string, previous bool, err error) {
	plain, err = crypt.DecryptString(ctx, payload)
	if err != nil {
		return "", false, err
	}
	return plain, needsPrevious(ctx, payload), nil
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

// Load reads the settings and lays the environment over them.
func Load(ctx context.Context, env *Env) (Settings, error) {
	row, err := read(ctx)
	if err != nil {
		return Settings{}, err
	}
	return merge(row, env), nil
}

// Ready reports whether the settings' table exists.
func Ready(ctx context.Context) bool { return audit.Ready(ctx, SettingsTable) }

func read(ctx context.Context) (settingsRow, error) {
	if !Ready(ctx) {
		return settingsRow{}, nil
	}
	row, err := model.Query[settingsRow]().First(ctx)
	if db.IsNotFound(err) {
		return settingsRow{}, nil
	}
	if err != nil {
		return settingsRow{}, fmt.Errorf("ai: read the settings: %w", err)
	}
	return row, nil
}

// merge lays the environment over the saved settings. A key is bound to
// its destination (ADR 0053, review fixes): a key from the environment goes
// only to the provider and address the environment sets (the provider's
// own address when PANNIER_AI_BASE_URL is unset), so the saved provider
// and address do not apply while PANNIER_AI_API_KEY is set, and the screen
// shows them as set by the environment. A present but empty
// PANNIER_AI_API_KEY is no key: the saved one does not apply either.
func merge(row settingsRow, env *Env) Settings {
	s := Settings{
		ID: row.ID, Provider: row.Provider, Model: row.Model, BaseURL: row.BaseURL,
		KeyHint: deref(row.KeyHint), KeySetAt: row.KeySetAt, KeySetBy: deref(row.KeySetBy),
		MonthlyTokens: row.MonthlyTokens, DailyRequests: row.DailyRequests, UpdatedBy: deref(row.UpdatedBy),
		Reasoning: row.Reasoning, Speed: row.Speed,
		Locked: env.Locked(), key: deref(row.APIKey),
	}
	if row.ID != "" {
		at := row.UpdatedAt
		s.UpdatedAt = &at
	}
	if variable, v, ok := env.Lookup(FieldKey); ok {
		s.envKey, s.fromEnv = v, true
		s.key, s.KeyHint, s.KeySetAt, s.KeySetBy = "", "", nil, ""
		s.Provider, s.BaseURL = "", ""
		for _, field := range []string{FieldProvider, FieldBaseURL} {
			if _, set := s.Locked[field]; !set {
				s.Locked[field] = variable
			}
		}
	}
	if _, v, ok := env.Lookup(FieldProvider); ok {
		s.Provider = strings.ToLower(v)
	}
	if _, v, ok := env.Lookup(FieldModel); ok {
		s.Model = v
	}
	if _, v, ok := env.Lookup(FieldBaseURL); ok {
		s.BaseURL = v
	}
	if _, v, ok := env.Lookup(FieldReasoning); ok {
		s.Reasoning = strings.ToLower(v)
	}
	if _, v, ok := env.Lookup(FieldSpeed); ok {
		s.Speed = strings.ToLower(v)
	}
	return s
}

// EnvKey reports whether the key comes from the environment, which then
// also sets where requests go.
func (s Settings) EnvKey() bool { return s.fromEnv }

// destination is where requests with the key go.
func (s Settings) destination() string { return s.ProviderOrDefault() + " " + s.BaseURL }

// Input is what the AI settings screen sends. Fields the environment sets
// are ignored; with PANNIER_AI_API_KEY set, the provider and the address
// are too.
type Input struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"base_url"`
	// Key is a new key; empty keeps the saved one.
	Key string `json:"api_key"`
	// RemoveKey removes the saved one, which turns AI off.
	RemoveKey     bool   `json:"remove_key"`
	MonthlyTokens *int64 `json:"monthly_tokens"`
	DailyRequests *int64 `json:"daily_requests"`
	// Reasoning is "", low, medium or high; Speed is "" or fast.
	Reasoning string `json:"reasoning"`
	Speed     string `json:"speed"`
}

// The limits' bounds.
const (
	MaxMonthlyTokens = 1_000_000_000_000
	MaxDailyRequests = 100_000
)

// Save changes the settings: permission (update on @mail: whoever may
// change mail settings, ADR 0053 section 3), validation, the write, and an
// ai.settings_changed event naming the fields that changed, never the
// key, in one transaction. A new key is encrypted with APP_KEY; a key
// saved with a previous APP_KEY is encrypted again with the current one. A
// saved key is bound to the provider and address it was saved for:
// changing either removes it, unless the same save brings a new key.
func Save(ctx context.Context, auth access.Authorizer, actor access.Principal, env *Env, in Input) (Settings, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (Settings, error) {
		if d := auth.Decide(ctx, actor, access.Update, access.Mail); !d.Allowed {
			return Settings{}, &store.DeniedError{Decision: d}
		}
		row, err := read(ctx)
		if err != nil {
			return Settings{}, err
		}
		before := merge(row, env)
		locked := func(field string) bool {
			if _, _, ok := env.Lookup(field); ok {
				return true
			}
			// A key from the environment sets where it goes.
			_, _, envKey := env.Lookup(FieldKey)
			return envKey && (field == FieldProvider || field == FieldBaseURL)
		}
		var errs i18n.Problems
		if !locked(FieldProvider) {
			p := strings.ToLower(strings.TrimSpace(in.Provider))
			if p == "" {
				p = Anthropic
			}
			if !slices.Contains(Providers, p) {
				errs.Add(FieldProvider, i18n.M("server.ai.providerUnknown"))
			}
			row.Provider = p
		}
		if !locked(FieldModel) {
			row.Model = strings.TrimSpace(in.Model)
			if len(row.Model) > 200 || strings.ContainsFunc(row.Model, unicode.IsSpace) {
				errs.Add(FieldModel, i18n.M("server.ai.modelInvalid"))
			}
		}
		if !locked(FieldBaseURL) {
			row.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
			if row.BaseURL != "" && !validBaseURL(row.BaseURL) {
				errs.Add(FieldBaseURL, i18n.M("server.ai.baseURLInvalid"))
			}
		}
		if !locked(FieldReasoning) {
			row.Reasoning = strings.ToLower(strings.TrimSpace(in.Reasoning))
			if !slices.Contains(ReasoningLevels, row.Reasoning) {
				errs.Add(FieldReasoning, i18n.M("server.ai.reasoningInvalid"))
			}
		}
		if !locked(FieldSpeed) {
			row.Speed = strings.ToLower(strings.TrimSpace(in.Speed))
			if !slices.Contains(Speeds, row.Speed) {
				errs.Add(FieldSpeed, i18n.M("server.ai.speedInvalid"))
			}
		}
		merged := merge(row, env)
		// OpenAI's own API never answers Anthropic's requests: an address
		// carried over from the other provider would send the key there.
		if !locked(FieldBaseURL) && merged.ProviderOrDefault() == Anthropic && openAIHost(merged.BaseURL) {
			errs.Add(FieldBaseURL, i18n.M("server.ai.baseURLOpenAI"))
		}
		// The reasoning setting is for an OpenAI-compatible service:
		// Anthropic keeps effort low, and stores none.
		if !locked(FieldReasoning) && merged.ProviderOrDefault() != OpenAI {
			row.Reasoning = ""
		}
		// Fast only where the model has it.
		if !locked(FieldSpeed) && merged.Speed == SpeedFast && merged.SpeedInUse() != SpeedFast {
			errs.Add(FieldSpeed, i18n.M("server.ai.speedModel", "model", ModelLabel(merged.ModelOrDefault())))
		}
		if merged.ProviderOrDefault() == OpenAI {
			if merged.BaseURL == "" {
				if !locked(FieldBaseURL) {
					errs.Add(FieldBaseURL, i18n.M("server.ai.baseURLRequired"))
				}
			} else if merged.Model == "" {
				errs.Add(FieldModel, i18n.M("server.ai.modelRequired"))
			}
		}
		key := strings.TrimSpace(in.Key)
		if !locked(FieldKey) && key != "" && (len(key) > 500 || strings.ContainsFunc(key, unicode.IsSpace)) {
			errs.Add(FieldKey, i18n.M("server.ai.keyInvalid"))
		}
		if in.MonthlyTokens != nil && (*in.MonthlyTokens < 1 || *in.MonthlyTokens > MaxMonthlyTokens) {
			errs.Add(FieldMonthlyTokens, i18n.M("server.ai.limitRange"))
		}
		if in.DailyRequests != nil && (*in.DailyRequests < 1 || *in.DailyRequests > MaxDailyRequests) {
			errs.Add(FieldDailyRequests, i18n.M("server.ai.limitRange"))
		}
		if len(errs) > 0 {
			return Settings{}, store.NewInvalidError(errs)
		}
		row.MonthlyTokens, row.DailyRequests = in.MonthlyTokens, in.DailyRequests

		now := time.Now().UTC().Truncate(time.Microsecond)
		name := actor.Name
		var changed []string
		if !locked(FieldKey) {
			switch {
			case key != "":
				sealed, err := crypt.EncryptString(ctx, key)
				if err != nil {
					return Settings{}, err
				}
				row.APIKey, row.KeySetAt, row.KeySetBy = &sealed, &now, &name
				row.KeyHint = nil
				if len(key) >= 12 {
					hint := key[len(key)-4:]
					row.KeyHint = &hint
				}
				changed = append(changed, FieldKey)
			case row.APIKey != nil && (in.RemoveKey || merge(row, env).destination() != before.destination()):
				// Removed, or bound to a provider or address no longer in
				// use: the key never goes to a destination it was not
				// saved for.
				row.APIKey, row.KeyHint, row.KeySetAt, row.KeySetBy = nil, nil, nil, nil
				changed = append(changed, FieldKey)
			case row.APIKey != nil:
				// Saving moves a key to the current APP_KEY.
				if plain, previous, err := decrypt(ctx, *row.APIKey); err == nil && previous {
					sealed, err := crypt.EncryptString(ctx, plain)
					if err != nil {
						return Settings{}, err
					}
					row.APIKey = &sealed
				}
			}
		}
		created := row.ID == ""
		if created {
			row.ID = uuid.Must(uuid.NewV7()).String()
			row.CreatedAt = now
		}
		row.UpdatedAt, row.UpdatedBy = now, &name
		if created {
			err = model.Create(ctx, &row)
		} else {
			err = model.Save(ctx, &row)
		}
		if err != nil {
			return Settings{}, err
		}
		after := merge(row, env)
		for field, same := range map[string]bool{
			FieldProvider:      before.ProviderOrDefault() == after.ProviderOrDefault(),
			FieldModel:         before.Model == after.Model,
			FieldBaseURL:       before.BaseURL == after.BaseURL,
			FieldReasoning:     before.Reasoning == after.Reasoning,
			FieldSpeed:         before.Speed == after.Speed,
			FieldMonthlyTokens: equalLimit(before.MonthlyTokens, after.MonthlyTokens),
			FieldDailyRequests: equalLimit(before.DailyRequests, after.DailyRequests),
		} {
			if !same {
				changed = append(changed, field)
			}
		}
		slices.Sort(changed)
		if len(changed) > 0 {
			if _, err := audit.Record(ctx, audit.Event{
				Event: audit.AISettingsChanged, Subject: access.AI, Data: map[string]any{"fields": changed},
			}.Actor(actor)); err != nil {
				return Settings{}, err
			}
		}
		return after, nil
	})
}

// validBaseURL reports whether s is an http or https address without user
// information, a query or a fragment.
func validBaseURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || len(s) > 500 {
		return false
	}
	return (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// openAIHost reports whether an address is OpenAI's own API.
func openAIHost(s string) bool {
	u, err := url.Parse(s)
	return err == nil && strings.EqualFold(u.Hostname(), "api.openai.com")
}

func equalLimit(a, b *int64) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// Reencrypt encrypts the saved key again with the current APP_KEY when it
// needs a previous one, and reports whether it moved it and whether no key
// can read it.
func Reencrypt(ctx context.Context) (moved, unreadable bool, err error) {
	if !Ready(ctx) {
		return false, false, nil
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		row, err := read(ctx)
		if err != nil || row.APIKey == nil {
			return err
		}
		plain, previous, decryptErr := decrypt(ctx, *row.APIKey)
		// A key no APP_KEY reads stays as it is: the caller says so.
		unreadable = decryptErr != nil
		if unreadable || !previous {
			return nil
		}
		sealed, err := crypt.EncryptString(ctx, plain)
		if err != nil {
			return err
		}
		if _, err := db.Table(SettingsTable).WhereEq("id", row.ID).Update(ctx, db.Values{"api_key": sealed}); err != nil {
			return err
		}
		moved = true
		return nil
	})
	return moved, unreadable, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
