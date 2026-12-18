// Package access decides who may do what.
//
// Roles are data, not code: each role lists the actions it may take on each
// collection, and on Pannier's own users and roles. Administrators edit roles
// in the admin; Pannier ships three to start from (admin, editor, viewer),
// and a built-in Public role that decides what visitors without a token may
// read.
//
// Every check returns a Decision with a reason, never a bare bool, so the
// API and the admin can tell people why something is not allowed.
//
// The store asks an Authorizer. Policy is the default one; an application
// may wrap or replace it (for example to let authors edit only their own
// records) through pannier.Config.
package access

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/panniercms/pannier/i18n"
)

// Role names a role. It is what users and tokens store.
type Role string

// The roles Pannier creates on first install. Administrators may change
// every one of them except Admin, which always may do everything, so an
// installation cannot lock itself out.
const (
	Admin  Role = "admin"
	Editor Role = "editor"
	Viewer Role = "viewer"
)

// Public is the built-in role of visitors without a token (guests). It may
// only read, it names collections one by one (never AllCollections), and it
// is never given to a user or a token. A signed-in principal may also do
// whatever Public allows. Pannier creates it with no permissions, so nothing
// is public until an administrator says so.
const Public Role = "public"

// Action is something a principal may try to do to a subject.
type Action string

// The actions on records.
const (
	Read   Action = "read"
	Create Action = "create"
	Update Action = "update"
	Delete Action = "delete"
	// Publish publishes, unpublishes and schedules the records of a
	// collection with drafts (ADR 0024). Deleting a published record needs
	// it too, because that changes the site.
	Publish Action = "publish"
	// Preview reads the working copies of a collection with drafts,
	// including records never published, and their history ("Read drafts"
	// in the admin). The Public role never has it.
	Preview Action = "preview"
	// Approve gives an approval in a review workflow (ADR 0031, section
	// 4): it counts towards the approvals a stage that may be published
	// needs, when the role is one the stage names. It applies to
	// collections with drafts, and has no own form (ADR 0043): nobody
	// approves a version they wrote.
	Approve Action = "approve"
	// Run runs a record action (ADR 0050, section 3): it applies to
	// RecordActions and one action's subject (RecordActionOf). It applies to nothing else, so the
	// permission matrix has no column for it: action rows hold it alone.
	Run Action = "run"
	// Use uses AI in the editor (ADR 0053): it applies to AI only, and no
	// role holds it until an administrator ticks it, full access
	// included, so a key saved by mistake sends nothing.
	Use Action = "use"
)

// Actions lists every action in display order. Publish, Preview and
// Approve apply only to collections with drafts.
var Actions = []Action{Read, Create, Update, Delete, Publish, Preview, Approve}

// Subjects that are not collections. Collection names start with a letter,
// so these cannot clash with them.
const (
	// Users are the people who sign in to the admin.
	Users = "@users"
	// Roles are the roles themselves.
	Roles = "@roles"
	// Media is the media library.
	Media = "@media"
	// MediaFolders are the media library's folders (ADR 0044). No role
	// names them: they follow Media's permissions. Their versions are kept
	// under this subject.
	MediaFolders = "@media-folders"
	// Audit is the audit log (ADR 0031): changes to users, tokens and roles,
	// sign-ins, token use, schema applies, backups and the other events of
	// pannier_audit. Only read applies; nobody changes the log. Content
	// changes in the log follow each collection's own permissions instead.
	Audit = "@audit"
	// Mail is the site's mail settings (ADR 0035): read opens the Mail
	// tool, update changes the settings and sends a test email, delete
	// deletes entries of the email log. They decide where every email of
	// the site goes, so AllCollections does not cover it.
	Mail = "@mail"
	// Submissions are what visitors send through forms (ADR 0034): read
	// opens and exports them, update changes their status, delete deletes
	// them, and create submits through the API without the forms' rate
	// limits. Submissions holds for every form, including forms made
	// later; SubmissionsOf(id) for one form. They hold strangers' personal
	// data, so AllCollections does not cover them and the Public role can
	// never hold them.
	Submissions = "@submissions"
	// Workflows are the review workflows (ADR 0031, section 4): read lists
	// them, update creates, changes and deletes them. They decide who may
	// publish, so AllCollections does not cover them.
	Workflows = "@workflows"
	// Webhooks are the site's webhooks (ADR 0045): read opens the tool and
	// its delivery log, update creates, changes, deletes, pauses, rotates
	// secrets, sends tests and redelivers. They decide where the site's
	// data goes, so AllCollections does not cover them and the Public role
	// can never hold them.
	Webhooks = "@webhooks"
	// Calendars are the calendar feeds and imported calendars of the
	// collections with a timeline (ADR 0050, calendar sync): read opens
	// Calendar sync, update makes, rotates and revokes feeds' addresses,
	// adds and removes imported calendars and fetches them. A feed sends
	// the site's records to whoever holds its address, so AllCollections
	// does not cover it and the Public role can never hold it.
	Calendars = "@calendars"
	// CalendarFeeds and CalendarImports are the subjects of the versions
	// of calendar feeds and imported calendars. No role names them: they
	// follow Calendars' permissions.
	CalendarFeeds   = "@calendar-feeds"
	CalendarImports = "@calendar-imports"
	// Releases are the content releases (ADR 0031, section 3): read lists
	// them and previews through them, create makes one, update changes one
	// and its documents, delete deletes one. Publishing, scheduling and
	// reverting a release also need publish on every collection it
	// touches, so a release grants nothing a role does not have.
	// AllCollections does not cover it.
	Releases = "@releases"
	// Dashboard is the site's default dashboard (ADR 0047): update sets
	// the layout people start from until they arrange their own. Everyone
	// signed in arranges their own without it. AllCollections does not
	// cover it.
	Dashboard = "@dashboard"
	// RecordActions are the application's record actions (ADR 0050,
	// section 3): run runs them. RecordActions holds for every action, including ones
	// added later; RecordActionOf(id) for one. Each action decides on its
	// records with its own When too, and its writes need the role's
	// permissions as any other write does. AllCollections does not cover
	// them, and the Public role can never hold them.
	RecordActions = "@actions"
	// AI is AI in the editor (ADR 0053): use asks the site's AI provider
	// for suggestions in a form. Each task also needs the permission its
	// save needs. No role holds it until an administrator ticks it, full
	// access included; AllCollections does not cover it, and the Public
	// role can never hold it.
	AI = "@ai"
	// Jobs are the application's background work (ADR 0050, section 6):
	// read opens the Jobs tool, with Laravel Go's queued and failed jobs
	// and its workflow runs; update retries a failed job or run and
	// cancels a queued job or an unfinished run. Jobs carry what the
	// application gave them, and retrying one runs it again, so
	// AllCollections does not cover them and the Public role can never
	// hold them. Full access includes them.
	Jobs = "@jobs"
	// AllCollections grants an action on every collection, including ones
	// added later, and on the media library. It does not cover Users,
	// Roles, Audit or Mail.
	AllCollections = "*"
)

// RoleDef is a role and what it may do.
type RoleDef struct {
	Name        Role   `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Super roles may do everything. Admin is always super.
	Super bool `json:"super"`
	// Permissions maps a subject (a collection name, AllCollections, Media,
	// Users, Roles, Audit or Mail) to the actions allowed on it.
	Permissions map[string][]Action `json:"permissions"`
	// Locales limits the content locales whose values the role may create,
	// update and publish, by code (ADR 0029). Empty means every locale.
	// Shared fields, creating and deleting a record count as the default
	// locale. Reads are not limited.
	Locales []string `json:"locales,omitempty"`
	// Fields restricts single fields of named collections (ADR 0043):
	// collection name to field paths and their state, read-only or
	// hidden. They only take away from Permissions; a super role ignores
	// them, and the Public role holds hidden rules only.
	Fields map[string]FieldRules `json:"fields,omitempty"`
}

// Allows reports whether the role grants action on subject, without
// reasons. Decide is the version for people.
func (r RoleDef) Allows(action Action, subject string) bool {
	if subject == AI {
		// Full access does not include AI (ADR 0053): it is ticked.
		return action == Use && slices.Contains(r.Permissions[AI], Use)
	}
	if r.Super {
		return true
	}
	if slices.Contains(r.Permissions[subject], action) {
		return true
	}
	if IsFormSubmissions(subject) && slices.Contains(r.Permissions[Submissions], action) {
		// Every form's submissions include this form's.
		return true
	}
	if IsOneAction(subject) && slices.Contains(r.Permissions[RecordActions], action) {
		// Every action includes this one.
		return true
	}
	return (subject == Media || !strings.HasPrefix(subject, "@")) && slices.Contains(r.Permissions[AllCollections], action)
}

// MailActions are the actions that apply to Mail.
var MailActions = []Action{Read, Update, Delete}

// WorkflowActions are the actions that apply to Workflows.
var WorkflowActions = []Action{Read, Update}

// ReleaseActions are the actions that apply to Releases.
var ReleaseActions = []Action{Read, Create, Update, Delete}

// WebhookActions are the actions that apply to Webhooks.
var WebhookActions = []Action{Read, Update}

// CalendarActions are the actions that apply to Calendars.
var CalendarActions = []Action{Read, Update}

// JobActions are the actions that apply to Jobs.
var JobActions = []Action{Read, Update}

// DashboardActions are the actions that apply to Dashboard.
var DashboardActions = []Action{Update}

// AIActions are the actions that apply to AI.
var AIActions = []Action{Use}

// RunActions are the actions that apply to RecordActions and to one
// record action's subject.
var RunActions = []Action{Run}

// RecordActionOf is the subject of one record action, by its ID:
// "@actions/fernhallow.check-in".
func RecordActionOf(id string) string { return RecordActions + "/" + id }

// IsRecordActions reports whether subject is RecordActions or one
// action's subject.
func IsRecordActions(subject string) bool {
	return subject == RecordActions || IsOneAction(subject)
}

// IsOneAction reports whether subject is one record action's subject.
func IsOneAction(subject string) bool {
	id, ok := strings.CutPrefix(subject, RecordActions+"/")
	return ok && id != "" && !strings.ContainsAny(id, "/ ")
}

// ActionIDOf returns the action's ID of a subject from RecordActionOf,
// or "".
func ActionIDOf(subject string) string {
	if !IsOneAction(subject) {
		return ""
	}
	return strings.TrimPrefix(subject, RecordActions+"/")
}

// SubmissionActions are the actions that apply to Submissions and to one
// form's submissions.
var SubmissionActions = []Action{Read, Create, Update, Delete}

// SubmissionsOf is the subject of one form's submissions, by the form's
// ID (a slug can change): "@submissions/0193…".
func SubmissionsOf(formID string) string { return Submissions + "/" + formID }

// IsSubmissions reports whether subject is Submissions or one form's
// submissions.
func IsSubmissions(subject string) bool {
	return subject == Submissions || IsFormSubmissions(subject)
}

// IsFormSubmissions reports whether subject is one form's submissions.
func IsFormSubmissions(subject string) bool {
	id, ok := strings.CutPrefix(subject, Submissions+"/")
	return ok && id != "" && !strings.ContainsAny(id, "/ ")
}

// Covers reports whether r may do at least everything other may. A token's
// role must be covered by its user's role. Field rules count too: a role
// that hides or locks a field covers only roles that restrict it as much
// (ADR 0043).
func (r RoleDef) Covers(other RoleDef) bool {
	// A full-access role covers AI too, which it does not hold itself, so
	// whoever manages roles may tick it (ADR 0053).
	if r.Super {
		return true
	}
	if other.Super {
		return false
	}
	if len(r.Locales) > 0 && (len(other.Locales) == 0 || slices.ContainsFunc(other.Locales, func(l string) bool { return !slices.Contains(r.Locales, l) })) {
		return false
	}
	for subject, actions := range other.Permissions {
		for _, a := range actions {
			if base, own := Owned(a); own {
				// An own grant is covered by the same grant, own or on
				// every record (ADR 0043).
				if r.Reaches(base, subject) < ReachOwn {
					return false
				}
				continue
			}
			if subject == AllCollections {
				if !slices.Contains(r.Permissions[AllCollections], a) {
					return false
				}
				continue
			}
			if !r.Allows(a, subject) {
				return false
			}
		}
	}
	return r.coversFields(other)
}

// Normalize sorts and de-duplicates the permissions and drops unknown
// actions and empty subjects, so equal roles compare and store equally. It
// keeps the own form of an action ("update:own", ADR 0043) only on
// AllCollections and collections, never for the Public role, and only when
// the action itself is not held: the wider wins. For the Public role it also drops everything Public may not hold (see
// PublicAllows), so a hand-edited row cannot make it grant more.
func (r RoleDef) Normalize() RoleDef {
	clean := map[string][]Action{}
	for subject, actions := range r.Permissions {
		var kept []Action
		if IsRecordActions(subject) {
			// Only run applies to record actions, and never for the
			// Public role.
			if slices.Contains(actions, Run) && r.Name != Public {
				kept = []Action{Run}
			}
			if len(kept) > 0 {
				clean[subject] = kept
			}
			continue
		}
		if subject == AI {
			// Only use applies to AI, and never for the Public role.
			if slices.Contains(actions, Use) && r.Name != Public {
				clean[subject] = []Action{Use}
			}
			continue
		}
		for _, a := range Actions {
			if subject == Audit && a != Read {
				continue // The log is only read.
			}
			if subject == Mail && !slices.Contains(MailActions, a) {
				continue
			}
			if subject == Workflows && !slices.Contains(WorkflowActions, a) {
				continue
			}
			if subject == Webhooks && !slices.Contains(WebhookActions, a) {
				continue
			}
			if subject == Calendars && !slices.Contains(CalendarActions, a) {
				continue
			}
			if subject == Jobs && !slices.Contains(JobActions, a) {
				continue
			}
			if subject == Releases && !slices.Contains(ReleaseActions, a) {
				continue
			}
			if subject == Dashboard && !slices.Contains(DashboardActions, a) {
				continue
			}
			if a == Approve && strings.HasPrefix(subject, "@") {
				continue // Approvals are given on collections only.
			}
			if IsSubmissions(subject) && !slices.Contains(SubmissionActions, a) {
				continue
			}
			if slices.Contains(actions, a) && (r.Name != Public || PublicAllows(a, subject) == "") {
				kept = append(kept, a)
			} else if normalizeOwn(r.Name, subject, actions, a) {
				// The own form, when the role does not hold the action on
				// every record already: the wider wins (ADR 0043).
				kept = append(kept, Own(a))
			}
		}
		if len(kept) > 0 && subject != "" {
			clean[subject] = kept
		}
	}
	r.Permissions = clean
	if len(r.Locales) > 0 {
		locales := slices.Clone(r.Locales)
		slices.Sort(locales)
		r.Locales = slices.Compact(locales)
	}
	r.Fields = normalizeFields(r.Name, r.Fields)
	if r.Name == Admin || r.Super {
		r.Locales = nil
		r.Fields = nil
	}
	if r.Name == Admin {
		r.Super = true
	}
	if r.Name == Public {
		r.Super = false
	}
	return r
}

// PublicAllows returns why the Public role may not hold action on subject,
// or "" when it may. Public may only read, and only named collections and
// the media library.
func PublicAllows(action Action, subject string) string {
	return i18n.English(PublicRefusal(action, subject))
}

// PublicRefusal is PublicAllows as a message an editor can read in their
// language (ADR 0036); the zero Message when Public may.
func PublicRefusal(action Action, subject string) i18n.Message {
	if _, own := Owned(action); own {
		return i18n.M("server.access.publicOwn")
	}
	switch {
	case subject == AllCollections:
		return i18n.M("server.access.publicNamed")
	case subject == Users || subject == Roles || subject == Audit || subject == Workflows || subject == Releases || subject == Dashboard:
		return i18n.M("server.access.publicSystem")
	case subject == Mail:
		return i18n.M("server.access.publicMail")
	case subject == AI:
		return i18n.M("server.access.publicAI")
	case subject == Webhooks:
		return i18n.M("server.access.publicWebhooks")
	case subject == Calendars:
		return i18n.M("server.access.publicCalendars")
	case subject == Jobs:
		return i18n.M("server.access.publicJobs")
	case IsSubmissions(subject):
		return i18n.M("server.access.publicSubmissions")
	case IsRecordActions(subject):
		return i18n.M("server.access.publicActions")
	case action == Preview:
		return i18n.M("server.access.publicDrafts")
	case action != Read:
		return i18n.M("server.access.publicReadOnly")
	}
	return i18n.Message{}
}

// PublicRole is the Public role as Pannier creates it: with no permissions.
func PublicRole() RoleDef {
	return RoleDef{Name: Public, Label: "Public", Description: "Anyone, without signing in."}
}

// DefaultRoles are created on first install.
func DefaultRoles() []RoleDef {
	return []RoleDef{
		{Name: Admin, Label: "Administrator", Super: true,
			Description: "May do everything, including managing users and roles."},
		{Name: Editor, Label: "Editor",
			Description: "May create, edit and delete content.",
			Permissions: map[string][]Action{AllCollections: {Read, Create, Update, Delete, Publish, Preview}}},
		{Name: Viewer, Label: "Viewer",
			Description: "May read content.",
			Permissions: map[string][]Action{AllCollections: {Read, Preview}}},
	}
}

// PrincipalKind says what sort of actor a principal is.
type PrincipalKind string

// The kinds of principal.
const (
	// User is a person signed in to the admin.
	User PrincipalKind = "user"
	// Token is a program calling the API with a token.
	Token PrincipalKind = "token"
	// System is Pannier itself, such as a seeder or a console command. It
	// may do everything.
	System PrincipalKind = "system"
	// Guest is a visitor who sent no token. A guest has the Public role and
	// may only read.
	Guest PrincipalKind = "guest"
)

// Principal is whoever is making a request. Version records store its kind
// and ID as the author of each change.
type Principal struct {
	Kind PrincipalKind
	// ID identifies the user or token. It is empty for System.
	ID string
	// Name is shown in history ("Ada Lovelace", "Deploy token").
	Name string
	Role Role
	// User is the ID of the user a token acts for, whose records it owns
	// (ADR 0043); empty for any other principal.
	User string
	// Scopes narrow a token below its role (ADR 0031), or are nil. Only
	// tokens have them; Scoped applies them.
	Scopes *Scopes
}

// SystemPrincipal returns the principal used for changes Pannier makes itself,
// such as seeding. It may do everything.
func SystemPrincipal(name string) Principal {
	return Principal{Kind: System, Name: name, Role: Admin}
}

// GuestPrincipal returns the principal of a request without a token.
func GuestPrincipal() Principal {
	return Principal{Kind: Guest, Name: "Guest", Role: Public}
}

// Decision is the result of a permission check.
type Decision struct {
	Allowed bool `json:"allowed"`
	// Reason explains the decision in a sentence an editor understands, in
	// English: the API answers with it.
	Reason string `json:"reason"`
	// Text is Reason as a message, which the admin writes in the editor's
	// language (ADR 0036). It is the zero Message for a reason a developer
	// wrote, such as a hook's refusal, which is shown as written.
	Text i18n.Message `json:"-"`
	// ViaPublic reports that the action is allowed only because the Public
	// role allows it: the principal is a guest, or its own role does not
	// allow it. The store leaves private fields out of what it reads then.
	ViaPublic bool `json:"via_public,omitempty"`
	// HidePrivate reports that the principal may not see the subject's
	// private fields although it may read the subject: an agent token
	// that was not given them (ADR 0039). The store leaves them out as
	// for ViaPublic.
	HidePrivate bool `json:"hide_private,omitempty"`
}

// Authorizer makes permission decisions. The store asks it before every
// read and write.
type Authorizer interface {
	Decide(ctx context.Context, p Principal, action Action, subject string) Decision
}

// ContentLocale names a content locale in a decision about it.
type ContentLocale struct {
	Code  string
	Label string
}

// LocaleAuthorizer is an Authorizer that also limits the content locales a
// principal may write (ADR 0029). After Decide allows a create, update or
// publish of a collection with localized fields, the store asks
// DecideLocale for each locale the write changes; shared fields, creating
// and deleting count as the default locale. Pannier's own authorizer
// implements it with the roles' Locales. An application's Authorizer
// (pannier.Config.Authorization) that does not implement it leaves the
// decision to the roles.
type LocaleAuthorizer interface {
	DecideLocale(ctx context.Context, p Principal, action Action, subject string, locale ContentLocale) Decision
}

// AuthorizerFunc adapts a function to an Authorizer.
type AuthorizerFunc func(ctx context.Context, p Principal, action Action, subject string) Decision

// Decide calls f.
func (f AuthorizerFunc) Decide(ctx context.Context, p Principal, action Action, subject string) Decision {
	return f(ctx, p, action, subject)
}

// Policy is a set of roles, and the default Authorizer.
type Policy struct {
	roles map[Role]RoleDef
}

// NewPolicy returns a policy with the given roles.
func NewPolicy(roles ...RoleDef) Policy {
	p := Policy{roles: map[Role]RoleDef{}}
	for _, r := range roles {
		p.roles[r.Name] = r.Normalize()
	}
	return p
}

// Role returns the named role.
func (p Policy) Role(name Role) (RoleDef, bool) {
	r, ok := p.roles[name]
	return r, ok
}

// Roles returns every role, super roles first, then by label.
func (p Policy) Roles() []RoleDef {
	out := slices.Collect(maps.Values(p.roles))
	sort.Slice(out, func(i, j int) bool {
		if out[i].Super != out[j].Super {
			return out[i].Super
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// Decide returns whether pr may perform action on subject, and why.
//
// A guest may do what the Public role allows, which is reading at most. Any
// other principal may do what its own role allows or what Public allows, so
// sending a token never shows less than sending none. The reason names the
// role that decided.
func (p Policy) Decide(_ context.Context, pr Principal, action Action, subject string) Decision {
	if pr.Kind == System {
		return Allow(i18n.M("server.access.system", "actor", pr.describe()))
	}
	public := p.decidePublic(action, subject)
	if pr.Kind == Guest {
		if action != Read {
			return Deny(i18n.M("server.access.guestReadOnly", "action", ActionText(action), "subject", SubjectText(subject)))
		}
		return public
	}
	role, ok := p.roles[pr.Role]
	if ok && role.Allows(action, subject) {
		return Allow(i18n.M("server.access.allowed", "role", role.label(), "action", ActionText(action), "subject", SubjectText(subject)))
	}
	if public.Allowed {
		return public
	}
	if !ok {
		return Deny(i18n.M("server.access.roleGone", "actor", pr.describe(), "role", string(pr.Role)))
	}
	return Deny(i18n.M("server.access.denied", "role", role.label(), "action", ActionText(action), "subject", SubjectText(subject)))
}

// DecideLocale returns whether pr may write content in locale, as its
// role's Locales say (ADR 0029). Decide decides the action itself.
func (p Policy) DecideLocale(_ context.Context, pr Principal, action Action, subject string, locale ContentLocale) Decision {
	if pr.Kind == System {
		return Allow(i18n.M("server.access.system", "actor", pr.describe()))
	}
	role, ok := p.roles[pr.Role]
	if !ok {
		return Deny(i18n.M("server.access.roleGone", "actor", pr.describe(), "role", string(pr.Role)))
	}
	if role.Super || len(role.Locales) == 0 || slices.Contains(role.Locales, locale.Code) {
		return Allow(i18n.M("server.access.localeAllowed", "role", role.label(), "action", ActionText(action), "subject", SubjectText(subject), "locale", locale.Label))
	}
	return Deny(i18n.M("server.access.localeDenied", "role", role.label(), "locale", locale.Label))
}

// decidePublic decides with the Public role alone.
func (p Policy) decidePublic(action Action, subject string) Decision {
	role, ok := p.roles[Public]
	if !ok {
		role = PublicRole()
	}
	if role.Allows(action, subject) && PublicAllows(action, subject) == "" {
		d := Allow(i18n.M("server.access.allowed", "role", role.label(), "action", ActionText(action), "subject", SubjectText(subject)))
		d.ViaPublic = true
		return d
	}
	return Deny(i18n.M("server.access.denied", "role", role.label(), "action", ActionText(action), "subject", SubjectText(subject)))
}

// Allow returns a decision that allows, for the reason m.
func Allow(m i18n.Message) Decision {
	return Decision{Allowed: true, Reason: i18n.English(m), Text: m}
}

// Deny returns a decision that refuses, for the reason m.
func Deny(m i18n.Message) Decision {
	return Decision{Reason: i18n.English(m), Text: m}
}

func (r RoleDef) label() string {
	if r.Label == "" {
		return string(r.Name)
	}
	return r.Label
}

// SubjectText names a subject in a message: a message for Pannier's own
// subjects, and a collection's name as it is.
func SubjectText(subject string) any {
	switch subject {
	case Users:
		return i18n.M("server.subject.users")
	case Roles:
		return i18n.M("server.subject.roles")
	case Media:
		return i18n.M("server.subject.media")
	case Audit:
		return i18n.M("server.subject.audit")
	case Mail:
		return i18n.M("server.subject.mail")
	case Workflows:
		return i18n.M("server.subject.workflows")
	case Webhooks:
		return i18n.M("server.subject.webhooks")
	case Calendars:
		return i18n.M("server.subject.calendars")
	case Jobs:
		return i18n.M("server.subject.jobs")
	case Releases:
		return i18n.M("server.subject.releases")
	case Dashboard:
		return i18n.M("server.subject.dashboard")
	case AI:
		return i18n.M("server.subject.ai")
	case AllCollections:
		return i18n.M("server.subject.all")
	case Submissions:
		return i18n.M("server.subject.submissions")
	case RecordActions:
		return i18n.M("server.subject.actions")
	}
	if IsFormSubmissions(subject) {
		return i18n.M("server.subject.formSubmissions")
	}
	if id := ActionIDOf(subject); id != "" {
		// The action by its label in the admin's languages, its ID in
		// English when nothing gives one (ADR 0050).
		return i18n.M("server.subject.action", "action", ActionLabel(id))
	}
	// A collection, by name in English and by its label in the admin's
	// other languages (ADR 0036, section 4a).
	return i18n.Label{Key: subject, Text: subject, Lower: true}
}

// ActionText names an action in a message, such as "delete" in "The
// Editor role may not delete articles".
func ActionText(a Action) any {
	switch a {
	case Read:
		return i18n.M("server.action.read")
	case Create:
		return i18n.M("server.action.create")
	case Update:
		return i18n.M("server.action.update")
	case Delete:
		return i18n.M("server.action.delete")
	case Publish:
		return i18n.M("server.action.publish")
	case Preview:
		return i18n.M("server.action.preview")
	case Approve:
		return i18n.M("server.action.approve")
	case Run:
		return i18n.M("server.action.run")
	case Use:
		return i18n.M("server.action.use")
	}
	return string(a)
}

func (p Principal) describe() string {
	if p.Name != "" {
		return p.Name
	}
	return string(p.Kind)
}

// actionLabels are the English labels of the record actions applications
// declared, by ID, for the messages that name one (ADR 0050).
var actionLabels sync.Map

// SetActionLabel records the English label of the record action id, as
// pannier.New does for each of Config.Actions.
func SetActionLabel(id, label string) { actionLabels.Store(id, label) }

// ActionLabel names the record action id in a message: its label, which
// the admin translates under "_action.<id>.label" from the application's
// translation files, or its ID when no application declared it.
func ActionLabel(id string) i18n.Label {
	text := id
	if l, ok := actionLabels.Load(id); ok {
		text = l.(string)
	}
	return i18n.Label{Key: "_action." + id + ".label", Text: text}
}
