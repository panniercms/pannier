package mailsettings

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/mailer"
	"github.com/panniercms/pannier/internal/netguard"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// The tables.
var (
	SettingsTable    = brand.Table("mail_settings")
	ConnectionsTable = brand.Table("mail_connections")
)

// The roles of a connection: mail is sent through the primary, and through
// the backup when the primary fails (ADR 0035, section 4).
const (
	Primary = "primary"
	Backup  = "backup"
)

// settingsRow is the one row of pannier_mail_settings.
type settingsRow struct {
	ID          string `db:",uuid"`
	FromAddress string `db:"from_address"`
	FromName    string `db:"from_name"`
	ForceFrom   bool   `db:"force_from"`
	ReplyTo     string `db:"reply_to"`
	// AlertTo are the alert addresses, one per line (ADR 0035, section 6).
	AlertTo string `db:"alert_to"`
	// AlertWebhook is the alert webhook's URL, encrypted with APP_KEY: it
	// holds a token.
	AlertWebhook *string `db:"alert_webhook"`
	// AlertsOn turns alert emails on; alerts in the admin are always on.
	AlertsOn bool `db:"alerts_on"`
	// DKIMSelector is the selector the Domain check looks up when the
	// provider does not fix one.
	DKIMSelector string    `db:"dkim_selector"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
	UpdatedBy    *string   `db:"updated_by"`
}

func (settingsRow) TableName() string { return SettingsTable }

// connectionRow is a row of pannier_mail_connections.
type connectionRow struct {
	ID         string `db:",uuid"`
	Role       string
	Kind       string
	Host       string
	Port       *int
	Encryption string
	Auth       string
	Username   string
	HELO       string `db:"helo"`
	// Region is SES's or Mailgun's region (ADR 0035, phase 2).
	Region string
	// Secret is the password or API key, encrypted with APP_KEY.
	Secret      *string
	SecretHint  *string    `db:"secret_hint"`
	SecretSetAt *time.Time `db:"secret_set_at"`
	SecretSetBy *string    `db:"secret_set_by"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
	UpdatedBy   *string    `db:"updated_by"`
}

func (connectionRow) TableName() string { return ConnectionsTable }

// RegionMigration adds the region of SES and Mailgun connections (ADR
// 0035, phase 2).
var RegionMigration = db.Migration{Name: "2026_12_10_000110_add_region_to_pannier_mail_connections", Run: func(ctx context.Context) error {
	return schema.Alter(ctx, ConnectionsTable, func(t *schema.Blueprint) {
		t.String("region").Length(40).Default("")
	})
}}

// AlertsTable keeps one row per cause of an alert (ADR 0035, section 6):
// whether it is open, how many failures since the last alert, and when
// that alert went out, so every server throttles alike.
var AlertsTable = brand.Table("mail_alerts")

// AlertsMigration adds the alert settings and the DKIM selector to the
// settings, and the alerts' state (ADR 0035, phase 3). The backup
// connection is a row of pannier_mail_connections with the role backup.
var AlertsMigration = db.Migration{Name: "2026_12_10_000300_add_mail_alerts_and_backup", Run: func(ctx context.Context) error {
	if err := schema.Alter(ctx, SettingsTable, func(t *schema.Blueprint) {
		t.Text("alert_to").Default("")
		t.Text("alert_webhook").Nullable()
		t.Boolean("alerts_on").Default(true)
		t.String("dkim_selector").Length(100).Default("")
	}); err != nil {
		return err
	}
	return schema.Create(ctx, AlertsTable, func(t *schema.Blueprint) {
		t.String("cause").Length(20).Primary()
		t.String("connection").Length(10).Default("")
		t.String("reason").Length(30).Default("")
		t.Boolean("open").Default(false)
		t.Integer("count").Default(0)
		t.Integer("total").Default(0)
		t.Timestamp("opened_at").Nullable()
		t.Timestamp("alerted_at").Nullable()
		t.Timestamp("resolved_at").Nullable()
		t.Timestamp("updated_at")
	})
}}

// Migrations create the two tables (ADR 0035). Super roles hold @mail
// already, so no role changes.
var Migrations = []db.Migration{
	{Name: "2026_12_09_000200_create_pannier_mail_tables", Run: func(ctx context.Context) error {
		if err := schema.Create(ctx, SettingsTable, func(t *schema.Blueprint) {
			t.UUID("id").Primary()
			t.String("from_address").Default("")
			t.String("from_name").Default("")
			t.Boolean("force_from").Default(true)
			t.String("reply_to").Default("")
			t.Timestamps()
			t.String("updated_by").Nullable()
		}); err != nil {
			return err
		}
		return schema.Create(ctx, ConnectionsTable, func(t *schema.Blueprint) {
			t.UUID("id").Primary()
			t.String("role").Length(10).Unique()
			t.String("kind").Length(20)
			t.String("host").Default("")
			t.Integer("port").Nullable()
			t.String("encryption").Length(10).Default("")
			t.String("auth").Length(10).Default("")
			t.String("username").Default("")
			t.String("helo").Default("")
			t.Text("secret").Nullable()
			t.String("secret_hint").Length(4).Nullable()
			t.Timestamp("secret_set_at").Nullable()
			t.String("secret_set_by").Nullable()
			t.Timestamps()
			t.String("updated_by").Nullable()
		})
	}},
}

// Settings are the mail settings as they apply: the saved ones, with the
// environment's values over the fields it sets.
type Settings struct {
	// ID is the settings row, the subject ID of their versions; empty
	// before the first save.
	ID          string
	FromAddress string
	FromName    string
	ForceFrom   bool
	ReplyTo     string
	UpdatedAt   *time.Time
	UpdatedBy   string
	// Connection is the primary connection, or nil when there is none.
	Connection *Connection
	// Backup is the backup connection, or nil. The environment sets none of
	// its fields.
	Backup *Connection
	// AlertTo are the alert addresses; AlertsOn turns alert emails on.
	AlertTo  []string
	AlertsOn bool
	// DKIMSelector is the selector the Domain check looks up.
	DKIMSelector string
	// Locked are the fields the environment sets, by variable.
	Locked map[string]string

	webhook string // the alert webhook's URL, encrypted
}

// WebhookState says whether an alert webhook is saved and can be read.
func (s Settings) WebhookState(ctx context.Context) string {
	if s.webhook == "" {
		return SecretNone
	}
	_, previous, err := decrypt(ctx, s.webhook)
	switch {
	case err != nil:
		return SecretUnreadable
	case previous:
		return SecretPreviousKey
	}
	return SecretSet
}

// webhookURL returns the alert webhook's URL in the clear, or "".
func (s Settings) webhookURL(ctx context.Context) (string, error) {
	if s.webhook == "" {
		return "", nil
	}
	plain, _, err := decrypt(ctx, s.webhook)
	if err != nil {
		return "", ErrSecretUnreadable
	}
	return plain, nil
}

// Connection is a connection's settings. The secret is kept encrypted
// until the transport needs it.
type Connection struct {
	Kind       string
	Host       string
	Port       int
	Encryption mailer.Encryption
	Auth       mailer.Auth
	Username   string
	HELO       string
	// Region is SES's or Mailgun's region.
	Region string
	// SecretHint is the last four characters of an API key; never of a
	// password.
	SecretHint  string
	SecretSetAt *time.Time
	SecretSetBy string

	secret    string // ciphertext, from the database
	envSecret string // plain, from the environment
	fromEnv   bool
}

// HasSecret reports whether a password or key is saved or set in the
// environment.
func (c *Connection) HasSecret() bool { return c != nil && (c.secret != "" || c.fromEnv) }

// SecretFromEnv reports whether the secret comes from the environment.
func (c *Connection) SecretFromEnv() bool { return c != nil && c.fromEnv }

// SecretField is the field that holds this connection's secret.
func (c *Connection) SecretField() string {
	if c == nil {
		return FieldPassword
	}
	switch c.Kind {
	case KindResend:
		return FieldResendKey
	case KindSES:
		return FieldSESSecret
	case KindPostmark:
		return FieldPostmarkToken
	case KindMailgun:
		return FieldMailgunKey
	}
	return FieldPassword
}

// HostField is what the host column holds for this connection's kind: the
// SMTP host, SES's configuration set, Postmark's message stream,
// Mailgun's domain or the application mailer's name.
func (c *Connection) HostField() string {
	switch c.Kind {
	case KindSES:
		return FieldConfigurationSet
	case KindPostmark:
		return FieldStream
	case KindMailgun:
		return FieldDomain
	case KindApp:
		return FieldAppMailer
	}
	return FieldHost
}

// The states of a saved secret.
const (
	SecretNone        = "none"
	SecretSet         = "set"
	SecretEnv         = "env"
	SecretUnreadable  = "unreadable"
	SecretPreviousKey = "previous_key"
)

// ErrSecretUnreadable is a saved secret that no key in APP_KEY or
// APP_PREVIOUS_KEYS can decrypt, after a restore under another key or a
// lost key.
var ErrSecretUnreadable = errors.New("mail: the saved password or API key cannot be read with this server's key; enter it again")

// SecretState says whether the secret can be read, and with which key.
func (c *Connection) SecretState(ctx context.Context) string {
	switch {
	case c == nil || !c.HasSecret():
		return SecretNone
	case c.fromEnv:
		return SecretEnv
	}
	_, previous, err := decrypt(ctx, c.secret)
	switch {
	case err != nil:
		return SecretUnreadable
	case previous:
		return SecretPreviousKey
	}
	return SecretSet
}

// reveal returns the secret in the clear, for the transport.
func (c *Connection) reveal(ctx context.Context) (mailer.Secret, error) {
	if c.fromEnv {
		return mailer.NewSecret(c.envSecret), nil
	}
	if c.secret == "" {
		return mailer.Secret{}, nil
	}
	plain, _, err := decrypt(ctx, c.secret)
	if err != nil {
		return mailer.Secret{}, ErrSecretUnreadable
	}
	return mailer.NewSecret(plain), nil
}

// decrypt decrypts a saved secret and reports whether it needed a key of
// APP_PREVIOUS_KEYS.
func decrypt(ctx context.Context, payload string) (plain string, previous bool, err error) {
	plain, err = crypt.DecryptString(ctx, payload)
	if err != nil {
		return "", false, err
	}
	return plain, needsPrevious(ctx, payload), nil
}

// needsPrevious reports whether only a key of APP_PREVIOUS_KEYS decrypts
// payload, which the full key list already decrypted.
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
	row, conn, backup, err := read(ctx)
	if err != nil {
		return Settings{}, err
	}
	return merge(row, conn, backup, env), nil
}

// read returns the saved rows: zero values when nothing was saved.
func read(ctx context.Context) (settingsRow, *connectionRow, *connectionRow, error) {
	row, err := model.Query[settingsRow]().First(ctx)
	if db.IsNotFound(err) {
		row, err = settingsRow{ForceFrom: true, AlertsOn: true}, nil
	}
	if err != nil {
		return settingsRow{}, nil, nil, fmt.Errorf("mail: read the settings: %w", err)
	}
	conns, err := model.Query[connectionRow]().WhereIn("role", []string{Primary, Backup}).Get(ctx)
	if err != nil {
		return settingsRow{}, nil, nil, fmt.Errorf("mail: read the connections: %w", err)
	}
	var primary, backup *connectionRow
	for i := range conns {
		switch conns[i].Role {
		case Primary:
			primary = &conns[i]
		case Backup:
			backup = &conns[i]
		}
	}
	return row, primary, backup, nil
}

// fromRow is a saved connection's settings.
func fromRow(conn *connectionRow) *Connection {
	if conn == nil {
		return nil
	}
	c := &Connection{
		Kind: conn.Kind, Host: conn.Host, Encryption: mailer.Encryption(conn.Encryption), Auth: mailer.Auth(conn.Auth),
		Username: conn.Username, HELO: conn.HELO, Region: conn.Region, SecretHint: deref(conn.SecretHint), SecretSetAt: conn.SecretSetAt,
		SecretSetBy: deref(conn.SecretSetBy), secret: deref(conn.Secret),
	}
	if conn.Port != nil {
		c.Port = *conn.Port
	}
	return c
}

func merge(row settingsRow, conn, backup *connectionRow, env *Env) Settings {
	s := Settings{
		ID: row.ID, FromAddress: row.FromAddress, FromName: row.FromName, ForceFrom: row.ForceFrom,
		ReplyTo: row.ReplyTo, UpdatedBy: deref(row.UpdatedBy), Locked: env.Locked(),
		AlertTo: splitAddresses(row.AlertTo), AlertsOn: row.AlertsOn, DKIMSelector: row.DKIMSelector,
		webhook: deref(row.AlertWebhook), Backup: fromRow(backup),
	}
	if row.ID != "" {
		at := row.UpdatedAt
		s.UpdatedAt = &at
	}
	s.Connection = fromRow(conn)
	if _, v, ok := env.Lookup(FieldFromAddress); ok {
		s.FromAddress = v
	}
	if _, v, ok := env.Lookup(FieldFromName); ok {
		s.FromName = v
	}
	if _, v, ok := env.Lookup(FieldForceFrom); ok {
		s.ForceFrom = parseBool(v, s.ForceFrom)
	}
	kind := ""
	if s.Connection != nil {
		kind = s.Connection.Kind
	}
	if _, v, ok := env.Lookup(FieldKind); ok {
		kind = strings.ToLower(v)
	} else if _, _, ok := env.Lookup(FieldHost); ok && kind == "" {
		kind = KindSMTP
	}
	if kind == "" {
		s.Connection = nil
		return s
	}
	if s.Connection == nil {
		s.Connection = &Connection{}
	}
	c := s.Connection
	if c.Kind != kind {
		// A connection of another kind keeps nothing of the saved one.
		*c = Connection{}
	}
	c.Kind = kind
	c.overlay(env)
	return s
}

// overlay sets the connection's fields that the environment sets.
func (c *Connection) overlay(env *Env) {
	for field, target := range map[string]*string{FieldHost: &c.Host, FieldUsername: &c.Username, FieldHELO: &c.HELO} {
		if _, v, ok := env.Lookup(field); ok {
			*target = v
		}
	}
	if _, v, ok := env.Lookup(FieldPort); ok {
		if n, err := strconv.Atoi(v); err == nil {
			c.Port = n
		}
	}
	if _, v, ok := env.Lookup(FieldEncryption); ok {
		c.Encryption = mailer.Encryption(strings.ToLower(v))
	}
	if _, v, ok := env.Lookup(c.SecretField()); ok {
		c.envSecret, c.fromEnv = v, true
		c.SecretHint, c.SecretSetAt, c.SecretSetBy = "", nil, ""
	}
}

// SetUp reports whether the pannier mailer has a connection to send
// through, with a secret it can read when the connection needs one.
func (s Settings) SetUp(ctx context.Context) bool { return ready(ctx, s.Connection) }

// BackupSetUp reports whether a backup connection is complete and its
// secret readable. It is used only while a primary connection exists.
func (s Settings) BackupSetUp(ctx context.Context) bool {
	return s.Connection != nil && ready(ctx, s.Backup)
}

// CanSend reports whether the pannier mailer can send at all: through the
// primary, or through the backup when the primary cannot.
func (s Settings) CanSend(ctx context.Context) bool { return s.SetUp(ctx) || s.BackupSetUp(ctx) }

// ready reports whether c is complete, with a secret it can read when it
// needs one.
func ready(ctx context.Context, c *Connection) bool {
	if c == nil {
		return false
	}
	switch c.Kind {
	case KindSMTP:
		if c.Host == "" {
			return false
		}
	case KindResend, KindPostmark:
		if !c.HasSecret() {
			return false
		}
	case KindMailgun:
		if !c.HasSecret() || c.Host == "" {
			return false
		}
	case KindSES:
		// Without keys, SES signs with the AWS chain (an IAM role); a key
		// ID needs its secret.
		if c.Username != "" && !c.HasSecret() {
			return false
		}
	case KindApp:
		if c.Host == "" {
			return false
		}
	default:
		return false
	}
	state := c.SecretState(ctx)
	return state != SecretUnreadable
}

// Input is what the Mail tool sends. Fields the environment sets are
// ignored.
type Input struct {
	// Kind is smtp, resend, ses, postmark, mailgun, app, or "" for no
	// connection.
	Kind string `json:"kind"`
	// Region is SES's (such as eu-west-1) or Mailgun's (us or eu).
	Region string `json:"region"`
	// KeyID is SES's access key ID.
	KeyID string `json:"access_key_id"`
	// ConfigurationSet is SES's, Stream Postmark's message stream, Domain
	// Mailgun's sending domain, and Mailer an application mailer's name.
	ConfigurationSet string `json:"configuration_set"`
	Stream           string `json:"message_stream"`
	Domain           string `json:"domain"`
	Mailer           string `json:"mailer"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Encryption       string `json:"encryption"`
	Auth             string `json:"auth"`
	Username         string `json:"username"`
	HELO             string `json:"helo"`
	// Secret is a new password or API key; empty keeps the saved one.
	Secret string `json:"secret"`
	// RemoveSecret removes the saved one.
	RemoveSecret bool   `json:"remove_secret"`
	FromAddress  string `json:"from_address"`
	FromName     string `json:"from_name"`
	ForceFrom    bool   `json:"force_from"`
	ReplyTo      string `json:"reply_to"`
}

// AdminPorts are the ports a host typed in the admin may use; others are
// set in the environment (ADR 0035, section 8).
var AdminPorts = []int{25, 465, 587, 2525}

const maxText = 255

// The patterns of SES's region and key ID, and of a Postmark stream or SES
// configuration set name.
var (
	sesRegion     = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)
	keyIDPattern  = regexp.MustCompile(`^[A-Z0-9]{16,128}$`)
	streamPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\.?$`)

// apply lays the input over the saved settings, leaving the fields the
// environment sets as they are, and returns the settings to save and to
// test with, the new secret ("" to keep, nil to remove) and the problems.
func apply(saved Settings, env *Env, in Input) (Settings, *string, i18n.Problems) {
	locked := func(field string) bool { _, _, ok := env.Lookup(field); return ok }
	trim := strings.TrimSpace
	s := saved
	s.Locked = env.Locked()
	if !locked(FieldFromAddress) {
		s.FromAddress = trim(in.FromAddress)
	}
	if !locked(FieldFromName) {
		s.FromName = trim(in.FromName)
	}
	if !locked(FieldForceFrom) {
		s.ForceFrom = in.ForceFrom
	}
	s.ReplyTo = trim(in.ReplyTo)

	conn, secret, errs := applyConnection(saved.Connection, env, in)
	s.Connection = conn
	switch {
	case s.FromAddress == "" && conn != nil:
		errs.Add(FieldFromAddress, i18n.M("server.mail.fromRequired"))
	case s.FromAddress != "" && !validAddress(s.FromAddress):
		errs.Add(FieldFromAddress, i18n.M("server.mail.addressInvalid"))
	}
	if !locked(FieldFromName) && !validLine(s.FromName) {
		errs.Add(FieldFromName, i18n.M("server.mail.nameInvalid"))
	}
	if s.ReplyTo != "" && !validAddress(s.ReplyTo) {
		errs.Add(FieldReplyTo, i18n.M("server.mail.addressInvalid"))
	}
	for field, v := range map[string]string{FieldFromName: s.FromName, FieldReplyTo: s.ReplyTo, FieldFromAddress: s.FromAddress} {
		if len(v) > maxText {
			errs.Add(field, i18n.M("server.mail.tooLong", "count", maxText))
		}
	}
	return s, secret, errs
}

// applyConnection lays the input's connection fields over saved, leaving
// the fields env sets as they are, and returns the connection (nil for
// none), the new secret ("" to keep, nil to remove) and the problems.
func applyConnection(saved *Connection, env *Env, in Input) (*Connection, *string, i18n.Problems) {
	var errs i18n.Problems
	locked := func(field string) bool { _, _, ok := env.Lookup(field); return ok }
	trim := strings.TrimSpace
	kind := strings.ToLower(trim(in.Kind))
	if locked(FieldKind) && saved != nil {
		kind = saved.Kind
	}
	if kind != "" && !slices.Contains(Kinds, kind) && (kind != KindApp || len(env.Offer) == 0) {
		errs.Add(FieldKind, i18n.M("server.mail.connectionUnknown", "kind", kind))
	}
	keep := ""
	secret := &keep
	if kind == "" {
		return nil, secret, errs
	}
	var c Connection
	if saved != nil && saved.Kind == kind {
		c = *saved
	} else {
		c.Kind = kind
		c.overlay(env)
	}
	c.Kind = kind
	if kind == KindSMTP {
		if !locked(FieldHost) {
			c.Host = strings.ToLower(trim(in.Host))
		}
		if !locked(FieldPort) {
			c.Port = in.Port
		}
		if !locked(FieldEncryption) {
			c.Encryption = mailer.Encryption(trim(in.Encryption))
		}
		c.Auth = mailer.Auth(trim(in.Auth))
		if !locked(FieldUsername) {
			c.Username = trim(in.Username)
		}
		if !locked(FieldHELO) {
			c.HELO = strings.ToLower(trim(in.HELO))
		}
	} else {
		c.Host, c.Port, c.Encryption, c.Auth, c.Username, c.HELO, c.Region = "", 0, "", "", "", "", ""
		switch kind {
		case KindSES:
			c.Region, c.Username, c.Host = strings.ToLower(trim(in.Region)), trim(in.KeyID), trim(in.ConfigurationSet)
		case KindPostmark:
			c.Host = trim(in.Stream)
		case KindMailgun:
			c.Region, c.Host = strings.ToLower(trim(in.Region)), strings.ToLower(trim(in.Domain))
		case KindApp:
			c.Host = trim(in.Mailer)
		}
	}
	if !locked(c.SecretField()) {
		switch {
		case in.Secret != "":
			v := in.Secret
			secret = &v
		case in.RemoveSecret:
			secret = nil
		case saved == nil || saved.Kind != kind:
			// A connection of another kind does not keep the old
			// secret: an SMTP password is not a Resend key.
			secret = nil
		}
	}
	if secret == nil {
		c.secret, c.SecretHint, c.SecretSetAt, c.SecretSetBy = "", "", nil, ""
	}
	errs = append(errs, checkConnection(&c, env, secret)...)
	return &c, secret, errs
}

// checkConnection validates a connection's fields that the admin set.
func checkConnection(c *Connection, env *Env, secret *string) i18n.Problems {
	var errs i18n.Problems
	locked := func(field string) bool { _, _, ok := env.Lookup(field); return ok }
	if secret != nil && len(*secret) > 1000 {
		errs.Add(c.SecretField(), i18n.M("server.mail.tooLong", "count", 1000))
	}
	newSecret := secret != nil && *secret != ""
	switch c.Kind {
	case KindResend, KindPostmark:
		if !newSecret && !c.HasSecret() {
			errs.Add(c.SecretField(), i18n.M("server.mail.keyRequired"))
		}
		if c.Kind == KindPostmark && c.Host != "" && !streamPattern.MatchString(c.Host) {
			errs.Add(FieldStream, i18n.M("server.mail.streamInvalid"))
		}
		return errs
	case KindMailgun:
		if !newSecret && !c.HasSecret() {
			errs.Add(FieldMailgunKey, i18n.M("server.mail.keyRequired"))
		}
		switch {
		case c.Host == "":
			errs.Add(FieldDomain, i18n.M("server.mail.domainRequired"))
		case len(c.Host) > 253 || !hostPattern.MatchString(c.Host):
			errs.Add(FieldDomain, i18n.M("server.mail.domainInvalid"))
		}
		if c.Region == "" {
			c.Region = mailer.MailgunUS
		}
		if c.Region != mailer.MailgunUS && c.Region != mailer.MailgunEU {
			errs.Add(FieldRegion, i18n.M("server.mail.mailgunRegion"))
		}
		return errs
	case KindSES:
		if c.Region != "" && !sesRegion.MatchString(c.Region) {
			errs.Add(FieldRegion, i18n.M("server.mail.sesRegion"))
		}
		if c.Username != "" && (len(c.Username) > 128 || !keyIDPattern.MatchString(c.Username)) {
			errs.Add(FieldKeyID, i18n.M("server.mail.keyIDInvalid"))
		}
		if c.Username != "" && !newSecret && !c.HasSecret() {
			errs.Add(FieldSESSecret, i18n.M("server.mail.keyRequired"))
		}
		if c.Username == "" && newSecret {
			errs.Add(FieldKeyID, i18n.M("server.mail.keyIDRequired"))
		}
		if c.Host != "" && !streamPattern.MatchString(c.Host) {
			errs.Add(FieldConfigurationSet, i18n.M("server.mail.streamInvalid"))
		}
		return errs
	case KindApp:
		if !slices.Contains(env.Offer, c.Host) {
			errs.Add(FieldAppMailer, i18n.M("server.mail.appMailer"))
		}
		return errs
	}
	if !locked(FieldHost) {
		switch {
		case c.Host == "":
			errs.Add(FieldHost, i18n.M("server.mail.hostRequired"))
		case len(c.Host) > 253 || (!hostPattern.MatchString(c.Host) && !isIP(c.Host)):
			errs.Add(FieldHost, i18n.M("server.mail.hostInvalid"))
		case !env.AllowsPrivateHosts() && privateIP(c.Host):
			errs.Add(FieldHost, i18n.M("server.mail.hostPrivate"))
		}
	}
	if c.Encryption == "" {
		c.Encryption = mailer.StartTLS
	}
	if !c.Encryption.Valid() {
		errs.Add(FieldEncryption, i18n.M("server.mail.encryptionUnknown"))
	}
	if c.Auth == "" {
		c.Auth = mailer.AuthAuto
	}
	if !c.Auth.Valid() {
		errs.Add(FieldAuth, i18n.M("server.mail.authUnknown"))
	}
	if !locked(FieldPort) {
		switch {
		case c.Port == 0:
			c.Port = c.Encryption.DefaultPort()
		case c.Port < 1 || c.Port > 65535:
			errs.Add(FieldPort, i18n.M("server.mail.portRange"))
		case !slices.Contains(AdminPorts, c.Port):
			errs.Add(FieldPort, i18n.M("server.mail.portAllowed"))
		}
	}
	if !locked(FieldUsername) && (len(c.Username) > maxText || !validLine(c.Username)) {
		errs.Add(FieldUsername, i18n.M("server.mail.usernameInvalid"))
	}
	if !locked(FieldHELO) && c.HELO != "" && (len(c.HELO) > 253 || !hostPattern.MatchString(c.HELO)) {
		errs.Add(FieldHELO, i18n.M("server.mail.heloInvalid"))
	}
	return errs
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil
}

// privateIP reports whether host is an IP address the admin may not use.
// Names that resolve to one are refused when connecting.
func privateIP(host string) bool {
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return strings.EqualFold(host, "localhost")
	}
	// The same rules as the dial-time guard (ADR 0035).
	return netguard.Check(addr, false) != nil
}

func validAddress(s string) bool {
	if !validLine(s) {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && a.Name == ""
}

// validLine reports whether s holds no line break or control character,
// the check Laravel Go makes on names and subjects.
func validLine(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// Save changes the primary connection and the sender: permission on @mail
// update, validation, then the write and a version on @mail, in one
// transaction. A new secret is encrypted with APP_KEY; one saved with a
// previous key is encrypted again with the current key.
func Save(ctx context.Context, auth access.Authorizer, actor access.Principal, env *Env, in Input) (Settings, error) {
	return change(ctx, auth, actor, env, func(e *edit) error {
		next, secret, errs := apply(e.saved, env, in)
		if len(errs) > 0 {
			return store.NewInvalidError(errs)
		}
		// Fields the environment sets keep what was saved.
		if _, _, ok := env.Lookup(FieldFromAddress); !ok {
			e.row.FromAddress = next.FromAddress
		}
		if _, _, ok := env.Lookup(FieldFromName); !ok {
			e.row.FromName = next.FromName
		}
		if _, _, ok := env.Lookup(FieldForceFrom); !ok {
			e.row.ForceFrom = next.ForceFrom
		}
		e.row.ReplyTo = next.ReplyTo
		return e.writeConnection(Primary, env, next.Connection, secret)
	})
}

// SaveBackup changes the backup connection (ADR 0035, phase 3), the same
// way as Save: the environment sets none of its fields, and its host may be
// private only with PANNIER_MAIL_PRIVATE_HOSTS=allow. Kind "" removes it.
func SaveBackup(ctx context.Context, auth access.Authorizer, actor access.Principal, env *Env, in Input) (Settings, error) {
	benv := env.ForBackup()
	return change(ctx, auth, actor, env, func(e *edit) error {
		conn, secret, errs := applyConnection(e.saved.Backup, benv, in)
		if len(errs) > 0 {
			return store.NewInvalidError(errs)
		}
		return e.writeConnection(Backup, benv, conn, secret)
	})
}

// AlertInput is what the Alerts tab sends.
type AlertInput struct {
	// To are the alert addresses, one per line or separated by commas.
	To string `json:"alert_to"`
	// EmailOn turns alert emails on.
	EmailOn bool `json:"alerts_on"`
	// Webhook is a new webhook URL; empty keeps the saved one.
	Webhook string `json:"alert_webhook"`
	// RemoveWebhook removes the saved one.
	RemoveWebhook bool `json:"remove_webhook"`
}

// The fields of the alert settings and the Domain check.
const (
	FieldAlertTo      = "alert_to"
	FieldAlertsOn     = "alerts_on"
	FieldAlertWebhook = "alert_webhook"
	FieldDKIMSelector = "dkim_selector"
)

// MaxAlertAddresses is how many alert addresses the settings keep.
const MaxAlertAddresses = 10

// SaveAlerts changes the alert addresses, whether alert emails are on, and
// the alert webhook, which is a secret: its URL holds a token.
func SaveAlerts(ctx context.Context, auth access.Authorizer, actor access.Principal, env *Env, in AlertInput) (Settings, error) {
	return change(ctx, auth, actor, env, func(e *edit) error {
		var errs i18n.Problems
		to := splitAddresses(in.To)
		for _, a := range to {
			if !validAddress(a) || len(a) > maxText {
				errs.Add(FieldAlertTo, i18n.M("server.mail.alertAddressInvalid", "address", a))
				break
			}
		}
		if len(to) > MaxAlertAddresses {
			errs.Add(FieldAlertTo, i18n.M("server.mail.alertAddressesTooMany", "count", MaxAlertAddresses))
		}
		hook := strings.TrimSpace(in.Webhook)
		if hook != "" {
			if m, ok := checkWebhookURL(hook, env.PrivateHosts); !ok {
				errs.Add(FieldAlertWebhook, m)
			}
		}
		if len(errs) > 0 {
			return store.NewInvalidError(errs)
		}
		e.row.AlertTo = strings.Join(to, "\n")
		e.row.AlertsOn = in.EmailOn
		switch {
		case hook != "":
			sealed, err := crypt.EncryptString(e.ctx, hook)
			if err != nil {
				return err
			}
			e.row.AlertWebhook = &sealed
			e.secrets = append(e.secrets, FieldAlertWebhook)
		case in.RemoveWebhook && e.row.AlertWebhook != nil:
			e.row.AlertWebhook = nil
			e.secrets = append(e.secrets, FieldAlertWebhook)
		case e.row.AlertWebhook != nil:
			if plain, previous, err := decrypt(e.ctx, *e.row.AlertWebhook); err == nil && previous {
				sealed, err := crypt.EncryptString(e.ctx, plain)
				if err != nil {
					return err
				}
				e.row.AlertWebhook = &sealed
			}
		}
		return nil
	})
}

// selectorPattern is a DKIM selector: one or more DNS labels.
var selectorPattern = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*$`)

// SaveSelector changes the DKIM selector the Domain check looks up. A
// selector typed with "._domainkey" and the domain after it keeps only the
// selector.
func SaveSelector(ctx context.Context, auth access.Authorizer, actor access.Principal, env *Env, selector string) (Settings, error) {
	return change(ctx, auth, actor, env, func(e *edit) error {
		sel := strings.ToLower(strings.TrimSpace(selector))
		if before, _, ok := strings.Cut(sel, "._domainkey"); ok {
			sel = before
		}
		if sel != "" && (len(sel) > 100 || !selectorPattern.MatchString(sel)) {
			var errs i18n.Problems
			errs.Add(FieldDKIMSelector, i18n.M("server.mail.selectorInvalid"))
			return store.NewInvalidError(errs)
		}
		e.row.DKIMSelector = sel
		return nil
	})
}

// edit is one change of the settings, inside its transaction.
type edit struct {
	ctx             context.Context
	row             *settingsRow
	primary, backup *connectionRow
	saved           Settings
	now             time.Time
	name            string
	// secrets names the secret fields that changed, for the version.
	secrets []string
}

// change runs fn on the saved settings: permission on @mail update, then
// fn's validation and writes, then the settings' row and a version on
// @mail naming the fields that changed, in one transaction.
func change(ctx context.Context, auth access.Authorizer, actor access.Principal, env *Env, fn func(e *edit) error) (Settings, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (Settings, error) {
		if d := auth.Decide(ctx, actor, access.Update, access.Mail); !d.Allowed {
			return Settings{}, &store.DeniedError{Decision: d}
		}
		if !env.Managed() {
			return Settings{}, store.NewConflictError(i18n.M("server.mail.notManaged", "mailer", env.Mailer))
		}
		row, primary, backup, err := read(ctx)
		if err != nil {
			return Settings{}, err
		}
		saved := merge(row, primary, backup, env)
		before := snapshot(saved)
		now := time.Now().UTC().Truncate(time.Microsecond)
		created := row.ID == ""
		if created {
			row.ID = uuid.Must(uuid.NewV7()).String()
			row.CreatedAt = now
		}
		e := &edit{ctx: ctx, row: &row, primary: primary, backup: backup, saved: saved, now: now, name: actor.Name}
		if err := fn(e); err != nil {
			return Settings{}, err
		}
		row.UpdatedAt, row.UpdatedBy = now, &e.name
		if created {
			if err := model.Create(ctx, &row); err != nil {
				return Settings{}, err
			}
		} else if err := model.Save(ctx, &row); err != nil {
			return Settings{}, err
		}

		result, err := Load(ctx, env)
		if err != nil {
			return Settings{}, err
		}
		after := snapshot(result)
		changed := changedFields(before, after)
		for _, f := range e.secrets {
			if !slices.Contains(changed, f) {
				changed = append(changed, f)
			}
		}
		slices.Sort(changed)
		if len(changed) == 0 && !created {
			return result, nil
		}
		op := version.Updated
		if created {
			op = version.Created
		}
		if _, err := version.Append(ctx, actor, access.Mail, row.ID, op, changed, after); err != nil {
			return Settings{}, err
		}
		return result, nil
	})
}

// writeConnection saves the connection of role (nil deletes it), with the
// fields lockEnv sets left as they were saved, and the secret: nil removes
// it, "" keeps it (moved to the current key when it needs a previous one),
// anything else is encrypted and saved.
func (e *edit) writeConnection(role string, lockEnv *Env, c *Connection, secret *string) error {
	ctx := e.ctx
	ref := &e.primary
	prefix := ""
	if role == Backup {
		ref, prefix = &e.backup, "backup_"
	}
	conn := *ref
	if c == nil {
		if conn != nil {
			if err := model.Delete(ctx, conn); err != nil {
				return err
			}
			*ref = nil
		}
		return nil
	}
	if conn == nil {
		conn = &connectionRow{ID: uuid.Must(uuid.NewV7()).String(), Role: role, CreatedAt: e.now}
	}
	storeUnlocked(lockEnv, conn, c)
	switch {
	case secret == nil && conn.Secret != nil:
		conn.Secret, conn.SecretHint, conn.SecretSetAt, conn.SecretSetBy = nil, nil, nil, nil
		e.secrets = append(e.secrets, prefix+c.SecretField())
	case secret != nil && *secret != "":
		sealed, err := crypt.EncryptString(ctx, *secret)
		if err != nil {
			return err
		}
		name := e.name
		now := e.now
		conn.Secret, conn.SecretSetAt, conn.SecretSetBy = &sealed, &now, &name
		conn.SecretHint = nil
		if c.Kind != KindSMTP && len(*secret) >= 8 {
			hint := (*secret)[len(*secret)-4:]
			conn.SecretHint = &hint
		}
		e.secrets = append(e.secrets, prefix+c.SecretField())
	case conn.Secret != nil:
		// Saving moves a secret to the current key.
		if plain, previous, err := decrypt(ctx, *conn.Secret); err == nil && previous {
			sealed, err := crypt.EncryptString(ctx, plain)
			if err != nil {
				return err
			}
			conn.Secret = &sealed
		}
	}
	name := e.name
	conn.UpdatedAt, conn.UpdatedBy = e.now, &name
	if err := saveRow(ctx, conn); err != nil {
		return err
	}
	*ref = conn
	return nil
}

// storeUnlocked copies the connection's fields the environment does not
// set to the row; locked fields keep what was saved.
func storeUnlocked(env *Env, row *connectionRow, c *Connection) {
	locked := func(field string) bool { _, _, ok := env.Lookup(field); return ok }
	if !locked(FieldHost) {
		row.Host = c.Host
	}
	if !locked(FieldPort) {
		if c.Port == 0 {
			row.Port = nil
		} else {
			p := c.Port
			row.Port = &p
		}
	}
	if !locked(FieldEncryption) {
		row.Encryption = string(c.Encryption)
	}
	row.Auth = string(c.Auth)
	if !locked(FieldUsername) {
		row.Username = c.Username
	}
	if !locked(FieldHELO) {
		row.HELO = c.HELO
	}
	if !locked(FieldKind) || row.Kind == "" {
		row.Kind = c.Kind
	}
	if c.Kind != KindSMTP {
		row.Host, row.Username, row.Region = c.Host, c.Username, c.Region
	}
}

func saveRow(ctx context.Context, row *connectionRow) error {
	exists, err := model.Query[connectionRow]().WhereEq("id", row.ID).Exists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return model.Save(ctx, row)
	}
	return model.Create(ctx, row)
}

// snapshot is what a version of @mail stores: the settings with each
// secret as {"set": true}, never its value or its ciphertext. The backup
// connection's fields carry the prefix backup_.
func snapshot(s Settings) map[string]any {
	out := map[string]any{
		FieldFromAddress: s.FromAddress, FieldFromName: s.FromName, FieldForceFrom: s.ForceFrom, FieldReplyTo: s.ReplyTo,
		FieldAlertTo: strings.Join(s.AlertTo, ", "), FieldAlertsOn: s.AlertsOn, FieldDKIMSelector: s.DKIMSelector,
	}
	if s.webhook != "" {
		out[FieldAlertWebhook] = map[string]any{"set": true}
	}
	connectionSnapshot(out, "", s.Connection)
	if s.Backup != nil {
		connectionSnapshot(out, "backup_", s.Backup)
	}
	return out
}

func connectionSnapshot(out map[string]any, prefix string, c *Connection) {
	out[prefix+FieldKind] = ""
	if c == nil {
		return
	}
	out[prefix+FieldKind] = c.Kind
	switch c.Kind {
	case KindSMTP:
		out[prefix+FieldHost], out[prefix+FieldPort], out[prefix+FieldEncryption] = c.Host, c.Port, string(c.Encryption)
		out[prefix+FieldAuth], out[prefix+FieldUsername], out[prefix+FieldHELO] = string(c.Auth), c.Username, c.HELO
	case KindSES:
		out[prefix+FieldRegion], out[prefix+FieldKeyID], out[prefix+FieldConfigurationSet] = c.Region, c.Username, c.Host
	case KindPostmark:
		out[prefix+FieldStream] = c.Host
	case KindMailgun:
		out[prefix+FieldRegion], out[prefix+FieldDomain] = c.Region, c.Host
	case KindApp:
		out[prefix+FieldAppMailer] = c.Host
	}
	if c.HasSecret() {
		out[prefix+c.SecretField()] = map[string]any{"set": true}
	}
}

// changedFields names the fields whose values differ between snapshots.
func changedFields(before, after map[string]any) []string {
	var changed []string
	for k := range before {
		if fmt.Sprint(before[k]) != fmt.Sprint(after[k]) {
			changed = append(changed, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok && fmt.Sprint(after[k]) != fmt.Sprint(before[k]) {
			changed = append(changed, k)
		}
	}
	// A connection removed or added changes its kind; an empty kind that
	// was absent before (no backup) is not a change.
	changed = slices.DeleteFunc(changed, func(k string) bool {
		_, inBefore := before[k]
		_, inAfter := after[k]
		return (!inBefore && after[k] == "") || (!inAfter && before[k] == "")
	})
	slices.Sort(changed)
	return changed
}

// Reencrypt encrypts again with the current key every secret that needs a
// key of APP_PREVIOUS_KEYS, and returns how many it moved and how many no
// key can read.
func Reencrypt(ctx context.Context) (moved, unreadable int, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		rows, err := model.Query[connectionRow]().WhereNotNull("secret").Get(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			plain, previous, err := decrypt(ctx, *row.Secret)
			if err != nil {
				unreadable++
				continue
			}
			if !previous {
				continue
			}
			sealed, err := crypt.EncryptString(ctx, plain)
			if err != nil {
				return err
			}
			if _, err := db.Table(ConnectionsTable).WhereEq("id", row.ID).Update(ctx, db.Values{"secret": sealed}); err != nil {
				return err
			}
			moved++
		}
		var hooks []settingsRow
		if hooks, err = model.Query[settingsRow]().WhereNotNull("alert_webhook").Get(ctx); err != nil {
			return err
		}
		for _, row := range hooks {
			plain, previous, err := decrypt(ctx, *row.AlertWebhook)
			if err != nil {
				unreadable++
				continue
			}
			if !previous {
				continue
			}
			sealed, err := crypt.EncryptString(ctx, plain)
			if err != nil {
				return err
			}
			if _, err := db.Table(SettingsTable).WhereEq("id", row.ID).Update(ctx, db.Values{"alert_webhook": sealed}); err != nil {
				return err
			}
			moved++
		}
		return nil
	})
	return moved, unreadable, err
}

// splitAddresses splits the alert addresses on line breaks, commas and
// semicolons, lower-cased, without blanks or repeats.
func splitAddresses(s string) []string {
	var out []string
	for _, a := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ';' }) {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func parseBool(s string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}
