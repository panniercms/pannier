package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// The activity log (ADR 0031) merges two sources by time: versions, which
// record every change to something with state, and the events of
// pannier_audit, which record what is not a change (sign-ins, token use,
// schema applies, backups). Each version also takes where it came from
// (admin, API, command…) from its changeset's row.
//
// Who sees what: content changes follow each collection's read (preview
// for collections with drafts), media changes the media library's read,
// as the home page's recent activity does. Changes to users, tokens and
// roles, and every audit event, need read on access.Audit. Schedules need
// read on the audit log, or preview on every collection with drafts.
// Comments (ADR 0031, phase 3a), stage moves and reviews (phase 3b) need
// read on the audit log, or the right to comment on every collection.
// Changes to workflows need read on the audit log or on access.Workflows,
// changes to webhooks read on access.Webhooks (ADR 0045). The events of
// submissions (ADR 0034) need read on the audit log and on the form's
// submissions; those spanning forms (an erasure, an export by person)
// read on every form's.

// Pannier's own tables whose versions appear in the log.
var (
	usersTable    = brand.Table("users")
	tokensTable   = brand.Table("tokens")
	rolesTable    = brand.Table("roles")
	passkeysTable = brand.Table("passkeys")
)

// LogGroups are the groups of the admin's "What" filter, each a list of
// event names or patterns.
var LogGroups = map[string][]string{
	// Record actions (ADR 0050) change records; confirming site strings
	// is a translator's work on them.
	"content":    {"record.created", "record.updated", "record.deleted", "action.*", "strings.*"},
	"publishing": {"record.published", "record.unpublished", "schedule.*"},
	"media":      {"media.*", "media_folder.*"},
	"people":     {"user.*", "role.*", "invite.*", audit.AccessDenied, audit.AccessSimulated, "records.*"},
	"auth":       {"auth.*", "token.*", "password.*", "passkey.*", "agent.*"},
	"schema": {
		"schema.*", "backup.*", "audit.*", "mail.*", "accounts.*", "notifications.*", "webhook.*", "webhooks.*",
		"dashboard.*", "ai.*", "calendar_feed.*", "calendar_import.*", "job.*", "workflow_run.*",
		"missing_pages.*",
	},
	// Reviews and releases (ADR 0031): comments, workflows, stage moves,
	// reviews and releases.
	"reviews": {"comment.*", "workflow.*", "review.*", "release.*"},
	// What editors do to the submissions of forms (ADR 0034).
	"submissions": {"submission.*"},
}

// toldByVersions are the events recorded beside a version of the same
// change: a webhook's secret rotated, the webhook turned on again or off.
// Whoever sees the version is told of the change by it, once; the event
// stays in pannier_audit and the application log, and is shown to those
// who may read the audit log but not the webhooks.
var toldByVersions = []string{audit.WebhookSecretRotated, audit.WebhookEnabled, audit.WebhookDisabled}

// LogQuery selects entries of the activity log. Zero fields select
// everything the principal may see.
type LogQuery struct {
	Since, Until time.Time
	// Events are event names or patterns ending in ".*", such as "auth.*"
	// or "record.published". Versions have names too (see VersionEvent).
	Events []string
	// Groups are keys of LogGroups. An entry must match a group and an
	// event pattern when both are given.
	Groups []string
	// Actor is "user:<id>", "token:<id>", or a kind alone: "user",
	// "token", "system".
	Actor string
	// Subject is a collection, access.Media, or one of Pannier's tables
	// such as pannier_users; SubjectID one of its records.
	Subject   string
	SubjectID string
	// ChangesetID keeps the versions of one changeset (and no events).
	ChangesetID string
	// FailedOnly keeps the events that failed or were denied, and the
	// versions that record a failure: a schedule or a scheduled release
	// that could not be carried out.
	FailedOnly bool
	// AIOnly keeps the record and media versions saved with AI
	// suggestions, whose cause has "ai" (ADR 0053), and no events.
	AIOnly bool
	// Cursor continues after a page's NextCursor.
	Cursor string
	// After goes back instead: the page of entries just newer than a
	// page's PrevCursor, still newest first. Give Cursor or After, not both.
	After string
	// Limit is the page size, 1 to 500; 0 means 50.
	Limit int
}

// LogActor is who made a change or caused an event.
type LogActor struct {
	Kind access.PrincipalKind `json:"kind"`
	ID   string               `json:"id,omitempty"`
	Name string               `json:"name"`
}

// LogEntry is one version or one audit event. Versions carry Number, Op and
// Changed but no snapshot (read it from the versions endpoint); IP, user
// agent and Via come from their changeset.
type LogEntry struct {
	// Kind is "version" or "event".
	Kind      string    `json:"kind"`
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	// Event names what happened, such as "record.published" or
	// "auth.sign_in_failed".
	Event   string        `json:"event"`
	Outcome audit.Outcome `json:"outcome"`
	Actor   LogActor      `json:"actor"`
	Subject string        `json:"subject,omitempty"`
	// SubjectID is the record, user, token or file the entry is about.
	SubjectID string `json:"subject_id,omitempty"`
	// Title names the subject as people know it: a record's title, a
	// user's or token's name, a role's label, a file name.
	Title       string    `json:"title,omitempty"`
	ChangesetID string    `json:"changeset_id,omitempty"`
	Via         audit.Via `json:"via,omitempty"`
	IP          string    `json:"ip,omitempty"`
	UserAgent   string    `json:"user_agent,omitempty"`
	Host        string    `json:"host,omitempty"`
	Note        string    `json:"note,omitempty"`
	// Client is an agent's self-reported name (ADR 0039).
	Client string `json:"client,omitempty"`
	// Action is the record action whose run made the change (ADR 0050),
	// and ActionBy the person who ran it, or empty.
	Action   string          `json:"action,omitempty"`
	ActionBy *audit.ActorRef `json:"action_by,omitempty"`
	// Job is the job or workflow the change or event happened in (ADR
	// 0050, section 6), with Via job or workflow.
	Job     string     `json:"job,omitempty"`
	Number  int64      `json:"number,omitempty"`
	Op      version.Op `json:"op,omitempty"`
	Changed []string   `json:"changed,omitempty"`
	// Cause says why a record's version was saved when it was more than
	// an edit (ADR 0052): a restore, a duplicate, a release. Data then
	// has "release_title", the release's title now (absent once it is
	// deleted), and "original", the title of the record a duplicate
	// copies, while it exists and the reader may open it.
	Cause *version.Cause `json:"cause,omitempty"`
	// Data is event-specific: for a role, the permissions granted and
	// taken away; for a sign-in that failed, the reason.
	Data map[string]any `json:"data"`
}

// LogPage is a page of the activity log, newest first.
type LogPage struct {
	Data []LogEntry `json:"data"`
	// NextCursor continues with older entries, or is empty at the end.
	NextCursor string `json:"next_cursor"`
	// PrevCursor goes back to newer entries (as LogQuery.After), or is
	// empty on the newest page. The admin's Activity uses it; the HTTP
	// API pages forward only, so it is not in its responses.
	PrevCursor string `json:"-"`
}

// LogScope says what a principal may see of the log.
type LogScope struct {
	// Audit is read on access.Audit: account changes and every event.
	Audit bool
	// Collections are the collections whose history may be read.
	Collections []string
	// Media is read on the media library.
	Media bool
	// Schedules: Audit, or preview on every collection with drafts.
	Schedules bool
	// Comments: Audit, or the right to comment on every collection. Stage
	// moves and reviews follow it.
	Comments bool
	// Workflows: Audit, or read on access.Workflows.
	Workflows bool
	// Mail is read on access.Mail: changes to the mail settings (ADR
	// 0035).
	Mail bool
	// Webhooks is read on access.Webhooks: changes to the webhooks (ADR
	// 0045).
	Webhooks bool
	// Calendars is read on access.Calendars: changes to the calendar
	// feeds and imported calendars (ADR 0050).
	Calendars bool
	// Releases: Audit, or read on access.Releases (ADR 0031).
	Releases bool
	// AllSubmissions is Audit and read on every form's submissions;
	// SubmissionForms, without it, the subjects of the forms whose
	// submissions may be read (access.SubmissionsOf), for their events.
	AllSubmissions  bool
	SubmissionForms []string
	// views are the field views of Collections (ADR 0043): what each
	// version's changes and title may show.
	views map[string]*fieldView
	// within narrows the versions of a collection whose history p reads
	// only for its own records to those records, by ID (ADR 0043).
	within map[string]*db.Query
	// principal is who reads the log: calendar sync's entries name a lane
	// only as they read it.
	principal access.Principal
}

// LogScope returns what p may see of the activity log.
func (s *Store) LogScope(ctx context.Context, p access.Principal) LogScope {
	scope := LogScope{views: map[string]*fieldView{}, within: map[string]*db.Query{}, principal: p}
	if p.Kind == access.Guest {
		return scope
	}
	// Roles that cannot be read show no content: field rules must apply.
	policy, rolesOK, err := s.policy(ctx)
	rolesErr := err != nil
	scope.Audit = s.auth.Decide(ctx, p, access.Read, access.Audit).Allowed
	scope.Schedules = scope.Audit
	allDrafts, all := true, true
	for _, c := range s.reg.Collections() {
		d, rule, err := s.reach(ctx, p, historyAction(c), c.Name)
		rolesErr = rolesErr || err != nil
		if d.Allowed && !rolesErr {
			scope.Collections = append(scope.Collections, c.Name)
			scope.views[c.Name] = s.fieldViewOf(ctx, policy, rolesOK, p, d, c, false)
			if rule != nil {
				scope.within[c.Name] = rule.where(db.Table(c.Name).Select("id"), c.Name)
				// Schedules and comments of records it does not reach.
				all = false
				if c.Drafts {
					allDrafts = false
				}
			}
		} else {
			all = false
			if c.Drafts {
				allDrafts = false
			}
		}
	}
	scope.Schedules = scope.Schedules || allDrafts
	scope.Comments = scope.Audit || all
	scope.Workflows = scope.Audit || s.auth.Decide(ctx, p, access.Read, access.Workflows).Allowed
	scope.Releases = scope.Audit || s.auth.Decide(ctx, p, access.Read, access.Releases).Allowed
	scope.Mail = s.auth.Decide(ctx, p, access.Read, access.Mail).Allowed
	scope.Webhooks = s.auth.Decide(ctx, p, access.Read, access.Webhooks).Allowed
	scope.Calendars = s.auth.Decide(ctx, p, access.Read, access.Calendars).Allowed
	if s.media != nil {
		scope.Media = s.auth.Decide(ctx, p, access.Read, access.Media).Allowed
	}
	if scope.Audit {
		scope.AllSubmissions, scope.SubmissionForms = s.submissionScope(ctx, p)
	}
	return scope
}

// submissionScope says whose submissions' events p may see besides the
// audit log: every form's, or those of these forms' subjects.
func (s *Store) submissionScope(ctx context.Context, p access.Principal) (bool, []string) {
	if s.auth.Decide(ctx, p, access.Read, access.Submissions).Allowed {
		return true, nil
	}
	c := s.reg.Collection(forms.Name)
	if c == nil {
		return false, nil
	}
	ids, err := db.Table(c.Name).Pluck[string](ctx, "id")
	if err != nil {
		return false, nil
	}
	var subjects []string
	for _, id := range s.SubmissionForms(ctx, p, access.Read, ids) {
		subjects = append(subjects, access.SubmissionsOf(id))
	}
	return false, subjects
}

// SeesSubmissions reports whether the scope shows any submission's
// events.
func (sc LogScope) SeesSubmissions() bool {
	return sc.Audit && (sc.AllSubmissions || len(sc.SubmissionForms) > 0)
}

// Any reports whether the scope shows anything at all.
func (sc LogScope) Any() bool {
	return sc.Audit || sc.Media || sc.Mail || sc.Webhooks || len(sc.Collections) > 0
}

// versionClasses are the kinds of versioned subject, with the operations
// their versions record and the names their events take.
var versionClasses = []struct {
	class string
	ops   []version.Op
}{
	{"record", []version.Op{version.Created, version.Updated, version.Deleted, version.Published, version.Unpublished}},
	{"media", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"media_folder", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"user", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"token", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"passkey", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"role", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"schedule", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"mail", []version.Op{version.Created, version.Updated}},
	{"comment", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"workflow", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"webhook", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"calendar_feed", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"calendar_import", []version.Op{version.Created, version.Updated, version.Deleted}},
	{"stage", []version.Op{version.Created, version.Updated}},
	{"review", []version.Op{version.Created, version.Deleted}},
	{"release", []version.Op{version.Created, version.Updated, version.Deleted, version.Published}},
}

// VersionEvent names a version in the activity log: "record.published",
// "user.updated", "token.revoked".
func (s *Store) VersionEvent(subject string, op version.Op) string {
	return eventName(s.subjectClass(subject), op)
}

func eventName(class string, op version.Op) string {
	if class == "token" && op == version.Deleted {
		return "token.revoked"
	}
	// Passkeys (ADR 0038) are added, renamed and removed.
	// A document's stage moves, and reviews are given and withdrawn
	// (ADR 0031, phase 3b).
	if class == "stage" {
		return "review.moved"
	}
	if class == "review" {
		if op == version.Deleted {
			return "review.withdrawn"
		}
		return "review.given"
	}
	if class == "passkey" {
		switch op {
		case version.Created:
			return "passkey.added"
		case version.Updated:
			return "passkey.renamed"
		case version.Deleted:
			return "passkey.removed"
		}
	}
	switch op {
	case version.Published, version.Unpublished:
		return class + "." + string(op) + "ed"
	}
	return class + "." + string(op) + "d"
}

func (s *Store) subjectClass(subject string) string {
	switch subject {
	case access.Media:
		return "media"
	case access.MediaFolders:
		return "media_folder"
	case usersTable:
		return "user"
	case tokensTable:
		return "token"
	case passkeysTable:
		return "passkey"
	case rolesTable:
		return "role"
	case ScheduleTable:
		return "schedule"
	case access.Mail:
		return "mail"
	case CommentTable:
		return "comment"
	case WorkflowTable:
		return "workflow"
	case access.Webhooks:
		return "webhook"
	case access.CalendarFeeds:
		return "calendar_feed"
	case access.CalendarImports:
		return "calendar_import"
	case WorkflowStateTable:
		return "stage"
	case ReviewTable:
		return "review"
	case ReleaseTable:
		return "release"
	}
	return "record"
}

// matchesEvent reports whether name matches a pattern: the name itself,
// "prefix.*", or "*".
func matchesEvent(name, pattern string) bool {
	if pattern == "*" || pattern == name {
		return true
	}
	prefix, ok := strings.CutSuffix(pattern, ".*")
	return ok && strings.HasPrefix(name, prefix+".")
}

func matchesAny(name string, patterns []string) bool {
	for _, p := range patterns {
		if matchesEvent(name, p) {
			return true
		}
	}
	return false
}

// wanted reports whether an event name passes q's event and group filters.
func (q LogQuery) wanted(name string) bool {
	if len(q.Events) > 0 && !matchesAny(name, q.Events) {
		return false
	}
	if len(q.Groups) > 0 {
		var patterns []string
		for _, g := range q.Groups {
			patterns = append(patterns, LogGroups[g]...)
		}
		if !matchesAny(name, patterns) {
			return false
		}
	}
	return true
}

// Check returns the first problem with q, as a message for the field.
func (q LogQuery) Check() (field, message string) {
	for _, g := range q.Groups {
		if _, ok := LogGroups[g]; !ok {
			return "group", fmt.Sprintf("%q is not a group. Use %s.", g, strings.Join(slices.Sorted(maps.Keys(LogGroups)), ", "))
		}
	}
	for _, e := range q.Events {
		trimmed := strings.TrimSuffix(e, ".*")
		if e != "*" && (trimmed == "" || strings.ContainsAny(trimmed, "*%?[]\\ ")) {
			return "event", fmt.Sprintf("%q is not an event name or pattern, such as auth.* or record.published.", e)
		}
	}
	if q.Actor != "" {
		if _, _, ok := parseActor(q.Actor); !ok {
			return "actor", "The actor must be user:<id>, token:<id>, user, token or system."
		}
	}
	if q.Cursor != "" {
		if _, err := audit.ParseCursor(q.Cursor); err != nil {
			return "cursor", "The cursor must be a next_cursor from an earlier page."
		}
	}
	if q.After != "" {
		if q.Cursor != "" {
			return "after", "Give a cursor or after, not both."
		}
		if _, err := audit.ParseCursor(q.After); err != nil {
			return "after", "The cursor must be a prev_cursor from an earlier page."
		}
	}
	if q.Limit < 0 || q.Limit > 500 {
		return "limit", "The limit must be between 1 and 500."
	}
	if !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until) {
		return "until", "The end of the range must come after its start."
	}
	return "", ""
}

func parseActor(s string) (access.PrincipalKind, string, bool) {
	kind, id, _ := strings.Cut(s, ":")
	switch access.PrincipalKind(kind) {
	case access.User, access.Token:
		return access.PrincipalKind(kind), id, true
	case access.System:
		return access.System, "", id == ""
	}
	return "", "", false
}

// Log returns a page of the activity log as p may see it, newest first.
// A guest is refused; anyone else sees what their roles allow, which may
// be nothing.
func (s *Store) Log(ctx context.Context, p access.Principal, q LogQuery) (LogPage, error) {
	if p.Kind == access.Guest {
		return LogPage{}, &DeniedError{Decision: guestHistory}
	}
	if field, msg := q.Check(); field != "" {
		return LogPage{}, Invalid(field, msg)
	}
	return s.log(ctx, s.LogScope(ctx, p), q)
}

func (s *Store) log(ctx context.Context, scope LogScope, q LogQuery) (LogPage, error) {
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	before, after, err := q.cursors()
	if err != nil {
		return LogPage{}, err
	}
	versionsQuery, eventsQuery, hasEvents := s.logQueries(scope, q)
	versionsQuery.Before, versionsQuery.After, versionsQuery.Limit = before, after, limit+1
	versions, err := version.Feed(ctx, versionsQuery)
	if err != nil {
		return LogPage{}, err
	}

	// Events.
	var events []audit.Event
	if hasEvents {
		eventsQuery.Before, eventsQuery.After, eventsQuery.Limit = before, after, limit+1
		events, err = audit.List(ctx, eventsQuery)
		if err != nil {
			return LogPage{}, err
		}
	}

	// Merge, newest first.
	merged := make([]LogEntry, 0, len(versions)+len(events))
	i, j := 0, 0
	for i < len(versions) || j < len(events) {
		takeVersion := j >= len(events)
		if i < len(versions) && j < len(events) {
			v, e := versions[i], events[j]
			takeVersion = v.CreatedAt.After(e.CreatedAt) || (v.CreatedAt.Equal(e.CreatedAt) && v.ID > e.ID)
		}
		if takeVersion {
			merged = append(merged, LogEntry{Kind: "version", ID: versions[i].ID, CreatedAt: versions[i].CreatedAt})
			i++
		} else {
			merged = append(merged, LogEntry{Kind: "event", ID: events[j].ID, CreatedAt: events[j].CreatedAt})
			j++
		}
	}
	// Going forward (older), the newest limit; going back (newer), the
	// limit nearest the cursor, which are the oldest of those read.
	var page LogPage
	var keep []LogEntry
	if after != nil {
		keep = merged[max(0, len(merged)-limit):]
		// The cursor's own entry is older than this page.
		if len(keep) > 0 {
			last := keep[len(keep)-1]
			page.NextCursor = audit.Cursor{At: last.CreatedAt, ID: last.ID}.String()
		}
		if len(merged) > limit && len(keep) > 0 {
			page.PrevCursor = audit.Cursor{At: keep[0].CreatedAt, ID: keep[0].ID}.String()
		}
	} else {
		keep = merged[:min(limit, len(merged))]
		if len(merged) > limit {
			last := keep[len(keep)-1]
			page.NextCursor = audit.Cursor{At: last.CreatedAt, ID: last.ID}.String()
		}
		// Past the first page, the entries before the cursor are newer.
		if before != nil && len(keep) > 0 {
			page.PrevCursor = audit.Cursor{At: keep[0].CreatedAt, ID: keep[0].ID}.String()
		}
	}
	byID := make(map[string]int, len(keep))
	for n, e := range keep {
		byID[e.Kind+":"+e.ID] = n
	}
	page.Data = make([]LogEntry, len(keep))
	for _, v := range versions {
		if n, ok := byID["version:"+v.ID]; ok {
			page.Data[n] = s.versionEntry(ctx, scope, v)
		}
	}
	for _, e := range events {
		if n, ok := byID["event:"+e.ID]; ok {
			page.Data[n] = eventEntry(e)
		}
	}
	if err := s.withCauses(ctx, scope, page.Data); err != nil {
		return LogPage{}, err
	}
	return s.withChangesets(ctx, page)
}

// withCauses names what the causes of the record versions among entries
// refer to (ADR 0052): the release, the record a duplicate copies.
func (s *Store) withCauses(ctx context.Context, scope LogScope, entries []LogEntry) error {
	bySubject := map[string][]version.Cause{}
	for _, e := range entries {
		if e.Cause != nil {
			bySubject[e.Subject] = append(bySubject[e.Subject], *e.Cause)
		}
	}
	for subject, causes := range bySubject {
		c := s.reg.Collection(subject)
		if c == nil {
			continue
		}
		titles, err := s.causeTitles(ctx, c, scope.views[c.Name], scope.within[c.Name], causes)
		if err != nil {
			return err
		}
		for i, e := range entries {
			if e.Cause == nil || e.Subject != subject {
				continue
			}
			if title, ok := titles.Releases[e.Cause.Release]; ok {
				entries[i].Data["release_title"] = title
			}
			if title, ok := titles.Originals[e.Cause.CopyOf]; ok {
				entries[i].Data["original"] = title
			}
		}
	}
	return nil
}

// cursors parses q's Cursor and After.
func (q LogQuery) cursors() (before, after *audit.Cursor, err error) {
	for _, c := range []struct {
		raw string
		to  **audit.Cursor
	}{{q.Cursor, &before}, {q.After, &after}} {
		if c.raw == "" {
			continue
		}
		parsed, err := audit.ParseCursor(c.raw)
		if err != nil {
			return nil, nil, err
		}
		*c.to = &parsed
	}
	return before, after, nil
}

// LogCount says how many entries of the log q selects and p may see,
// ignoring q's cursors and limit: in all, and newer than the entry at
// cursor (a page's PrevCursor or NextCursor, "" for none), which places a
// page. Each count stops at upTo when upTo is above zero, so counting a
// long log stays quick; a count that reached it is a lower bound.
func (s *Store) LogCount(ctx context.Context, p access.Principal, q LogQuery, cursor string, upTo int) (total, newer int, err error) {
	if p.Kind == access.Guest {
		return 0, 0, &DeniedError{Decision: guestHistory}
	}
	if field, msg := q.Check(); field != "" {
		return 0, 0, Invalid(field, msg)
	}
	scope := s.LogScope(ctx, p)
	versionsQuery, eventsQuery, hasEvents := s.logQueries(scope, q)
	count := func(after *audit.Cursor) (int, error) {
		versionsQuery.After, eventsQuery.After = after, after
		n, err := version.FeedCount(ctx, versionsQuery, upTo)
		if err != nil || !hasEvents {
			return n, err
		}
		m, err := audit.Count(ctx, eventsQuery, upTo)
		if upTo > 0 {
			return min(upTo, n+m), err
		}
		return n + m, err
	}
	if total, err = count(nil); err != nil {
		return 0, 0, err
	}
	if cursor != "" {
		c, err := audit.ParseCursor(cursor)
		if err != nil {
			return 0, 0, err
		}
		if newer, err = count(&c); err != nil {
			return 0, 0, err
		}
	}
	return total, newer, nil
}

// logQueries returns the queries of the versions and of the events that q
// selects within scope, without cursors or limits, and whether any events
// are wanted.
func (s *Store) logQueries(scope LogScope, q LogQuery) (version.FeedQuery, audit.Query, bool) {
	kind, actorID, _ := parseActor(q.Actor)

	// Versions.
	subjectsOf := map[string][]string{
		"record": scope.Collections,
	}
	if scope.Media {
		subjectsOf["media"] = []string{access.Media}
		subjectsOf["media_folder"] = []string{access.MediaFolders}
	}
	if scope.Audit {
		subjectsOf["user"] = []string{usersTable}
		subjectsOf["token"] = []string{tokensTable}
		subjectsOf["passkey"] = []string{passkeysTable}
		subjectsOf["role"] = []string{rolesTable}
	}
	if scope.Schedules {
		subjectsOf["schedule"] = []string{ScheduleTable}
	}
	if scope.Mail {
		subjectsOf["mail"] = []string{access.Mail}
	}
	if scope.Comments {
		subjectsOf["comment"] = []string{CommentTable}
		subjectsOf["stage"] = []string{WorkflowStateTable}
		subjectsOf["review"] = []string{ReviewTable}
	}
	if scope.Workflows {
		subjectsOf["workflow"] = []string{WorkflowTable}
	}
	if scope.Webhooks {
		subjectsOf["webhook"] = []string{access.Webhooks}
	}
	if scope.Calendars {
		subjectsOf["calendar_feed"] = []string{access.CalendarFeeds}
		subjectsOf["calendar_import"] = []string{access.CalendarImports}
	}
	if scope.Releases {
		subjectsOf["release"] = []string{ReleaseTable}
	}
	var matches []version.Match
	if q.AIOnly {
		// Saves of records and of the media library (an alt text) can
		// carry the ai cause.
		for _, class := range []string{"record", "media"} {
			subjects := subjectsOf[class]
			if q.Subject != "" {
				subjects = slices.DeleteFunc(slices.Clone(subjects), func(s string) bool { return s != q.Subject })
			}
			if len(subjects) > 0 && q.wanted(eventName(class, version.Updated)) {
				matches = append(matches, version.Match{Subjects: subjects, Ops: []version.Op{version.Updated}, Within: scope.within, Where: aiAssisted})
			}
		}
	} else if q.FailedOnly {
		// The versions that record a failure: a schedule, or a scheduled
		// release, that could not be carried out.
		for _, f := range []struct {
			class string
			where func(*db.Query) *db.Query
		}{{"schedule", failedSchedule}, {"release", failedRelease}} {
			subjects := subjectsOf[f.class]
			if q.Subject != "" {
				if !slices.Contains(subjects, q.Subject) {
					continue
				}
				subjects = []string{q.Subject}
			}
			if len(subjects) > 0 && q.wanted(eventName(f.class, version.Updated)) {
				matches = append(matches, version.Match{Subjects: subjects, Ops: []version.Op{version.Updated}, Where: f.where})
			}
		}
	} else {
		for _, vc := range versionClasses {
			subjects := subjectsOf[vc.class]
			if q.Subject != "" {
				if !slices.Contains(subjects, q.Subject) {
					continue
				}
				subjects = []string{q.Subject}
			}
			var ops []version.Op
			for _, op := range vc.ops {
				if q.wanted(eventName(vc.class, op)) {
					ops = append(ops, op)
				}
			}
			if len(subjects) > 0 && len(ops) > 0 {
				if len(ops) == len(vc.ops) {
					ops = nil
				}
				matches = append(matches, version.Match{Subjects: subjects, Ops: ops, Within: scope.within})
			}
		}
	}
	versions := version.FeedQuery{
		Matches: matches, Since: q.Since, Until: q.Until, ActorKind: kind, ActorID: actorID,
		SubjectID: q.SubjectID, ChangesetID: q.ChangesetID,
	}
	var names, perForm []string
	if scope.Audit && q.ChangesetID == "" && !q.AIOnly {
		for _, name := range audit.Events {
			switch {
			case !q.wanted(name):
			case scope.Webhooks && slices.Contains(toldByVersions, name):
				// The webhook's version tells it.
			case strings.HasPrefix(name, "submission."):
				if scope.AllSubmissions {
					names = append(names, name)
				} else {
					perForm = append(perForm, name)
				}
			default:
				names = append(names, name)
			}
		}
	}
	events := audit.Query{
		Since: q.Since, Until: q.Until, Events: names, ActorKind: kind, ActorID: actorID,
		Subject: q.Subject, SubjectID: q.SubjectID, FailedOnly: q.FailedOnly,
	}
	if len(perForm) > 0 && len(scope.SubmissionForms) > 0 {
		events.Scoped = []audit.Scoped{{Events: perForm, Subjects: scope.SubmissionForms}}
	}
	return versions, events, len(names) > 0 || len(events.Scoped) > 0
}

// aiAssisted keeps the versions saved with AI suggestions (ADR 0053).
func aiAssisted(g *db.Query) *db.Query {
	return g.WhereJSONContainsKey("cause->ai")
}

// failedSchedule keeps a schedule's versions that record its failure: the
// action changed, and it has an error.
func failedSchedule(g *db.Query) *db.Query {
	for _, action := range []ScheduleAction{SchedulePublish, ScheduleUnpublish} {
		g = g.OrWhereGroup(func(g *db.Query) *db.Query {
			return g.WhereJSONContains("changed", string(action)).WhereJSONContainsKey("snapshot->" + string(action) + "->error")
		})
	}
	return g
}

// failedRelease keeps a release's versions that record a scheduled
// publish that failed: the error changed, and there is one.
func failedRelease(g *db.Query) *db.Query {
	return g.WhereJSONContains("changed", "error").WhereJSONContainsKey("snapshot->error")
}

// withChangesets fills in where each version of page came from.
func (s *Store) withChangesets(ctx context.Context, page LogPage) (LogPage, error) {
	// Where each version came from.
	var ids []string
	for _, e := range page.Data {
		if e.Kind == "version" && !slices.Contains(ids, e.ChangesetID) {
			ids = append(ids, e.ChangesetID)
		}
	}
	changesets, err := audit.Changesets(ctx, ids)
	if err != nil {
		return LogPage{}, err
	}
	for i, e := range page.Data {
		if cs, ok := changesets[e.ChangesetID]; ok && e.Kind == "version" {
			page.Data[i].Via, page.Data[i].IP, page.Data[i].UserAgent = cs.Via, cs.IP, cs.UserAgent
			page.Data[i].Host, page.Data[i].Note, page.Data[i].Client = cs.Host, cs.Note, cs.Client
			page.Data[i].Action, page.Data[i].ActionBy = cs.Action, cs.ActionBy
			page.Data[i].Job = cs.Job
		}
	}
	return page, nil
}

// EachLog calls fn with every entry of the log that q selects and p may
// see, newest first, reading a page at a time. It returns how many entries
// it passed to fn.
func (s *Store) EachLog(ctx context.Context, p access.Principal, q LogQuery, fn func(LogEntry) error) (int, error) {
	if p.Kind == access.Guest {
		return 0, &DeniedError{Decision: guestHistory}
	}
	q.Limit = 500
	if field, msg := q.Check(); field != "" {
		return 0, Invalid(field, msg)
	}
	scope := s.LogScope(ctx, p)
	n := 0
	for {
		page, err := s.log(ctx, scope, q)
		if err != nil {
			return n, err
		}
		for _, e := range page.Data {
			if err := fn(e); err != nil {
				return n, err
			}
			n++
		}
		if page.NextCursor == "" {
			return n, nil
		}
		q.Cursor = page.NextCursor
	}
}

func eventEntry(e audit.Event) LogEntry {
	entry := LogEntry{
		Kind: "event", ID: e.ID, CreatedAt: e.CreatedAt, Event: e.Event, Outcome: e.Outcome,
		Actor:   LogActor{Kind: e.ActorKind, ID: e.ActorID, Name: e.ActorName},
		Subject: e.Subject, SubjectID: e.SubjectID, ChangesetID: e.ChangesetID,
		IP: e.IP, UserAgent: e.UserAgent, Data: e.Data,
	}
	if via, ok := e.Data["via"].(string); ok {
		entry.Via = audit.Via(via)
	}
	if host, ok := e.Data["host"].(string); ok {
		entry.Host = host
	}
	if job, ok := e.Data["job"].(string); ok {
		entry.Job = job
	}
	if title, ok := e.Data["title"].(string); ok {
		entry.Title = title
	}
	// The webhooks' events (ADR 0045) keep the webhook's name then.
	if name, ok := e.Data["name"].(string); ok && e.Subject == access.Webhooks && entry.Title == "" {
		entry.Title = name
	}
	return entry
}

// versionEntry describes a version without its snapshot: the subject's
// title, and for roles and users what changed in words the admin can turn
// into sentences.
func (s *Store) versionEntry(ctx context.Context, scope LogScope, v version.Version) LogEntry {
	class := s.subjectClass(v.Subject)
	e := LogEntry{
		Kind: "version", ID: v.ID, CreatedAt: v.CreatedAt, Event: eventName(class, v.Op), Outcome: audit.OK,
		Actor:   LogActor{Kind: v.ActorKind, ID: v.ActorID, Name: v.ActorName},
		Subject: v.Subject, SubjectID: v.SubjectID, ChangesetID: v.ChangesetID,
		Number: v.Number, Op: v.Op, Changed: v.Changed, Data: map[string]any{},
	}
	text := func(key string) string { t, _ := v.Snapshot[key].(string); return t }
	switch class {
	case "record":
		if !v.Cause.IsZero() {
			cause := v.Cause
			e.Cause = &cause
		}
		if c := s.reg.Collection(v.Subject); c != nil {
			e.Changed = scope.views[c.Name].omitChanged(v.Changed)
			if e.Cause != nil {
				e.Cause.AI = scope.views[c.Name].omitAI(e.Cause.AI)
			}
			if f := c.Field(c.TitleField); !scope.views[c.Name].hides(f) {
				// A localized title is kept per locale (ADR 0029); a record
				// with a title in Greek only is not untitled.
				title, _ := s.ValueIn(v.Snapshot[c.TitleField], "")
				e.Title, _ = title.(string)
				if v.Snapshot == nil {
					// A version that keeps changes only (ADR 0050): the
					// record's title now, while it exists.
					e.Title = s.CurrentTitle(ctx, c, v.SubjectID)
				}
			}
			s.recordDetails(ctx, scope, c, v, &e)
		}
	case "media":
		e.Title = text("filename")
		// Alt text AI wrote (ADR 0053).
		if v.Cause.AI != nil {
			cause := v.Cause
			e.Cause = &cause
		}
		// Where a file moved to (ADR 0044): its folder's path then, or
		// the top level.
		if slices.Contains(v.Changed, "folder") {
			e.Data["folder"] = folderPath(v.Snapshot["folder"])
		}
	case "media_folder":
		e.Title = text("name")
		// Where a folder moved to: its parent's path then.
		if v.Op == version.Updated && slices.Contains(v.Changed, "parent") {
			if path := folderPath(v.Snapshot); len(path) > 0 {
				e.Data["into"] = path[:len(path)-1]
			}
		}
	case "user":
		e.Title = text("name")
		if slices.Contains(v.Changed, "role") || v.Op == version.Created {
			e.Data["role"] = text("role")
		}
		// Deactivation and reactivation (ADR 0038) change only this.
		if slices.Contains(v.Changed, "deactivated") {
			e.Data["deactivated"], _ = v.Snapshot["deactivated"].(bool)
		}
		// A password removed for passkeys (ADR 0038), rather than changed.
		if slices.Contains(v.Changed, "password") && v.Snapshot["password"] == false {
			e.Data["password_removed"] = true
		}
		// A second factor turned on or off, or new recovery codes (ADR
		// 0038, phase 2b): the version holds no secret, only whether it is on.
		if slices.Contains(v.Changed, "second_factor") {
			e.Data["second_factor"], _ = v.Snapshot["second_factor"].(bool)
		}
		if slices.Contains(v.Changed, "recovery_codes") {
			e.Data["recovery_codes"] = true
		}
	case "passkey":
		// Whose passkey, by their name now: the snapshot keeps only the ID.
		e.Title = text("name")
		e.Data["user_id"] = text("user_id")
		if names, err := db.Table(usersTable).WhereEq("id", text("user_id")).Pluck[string](ctx, "name"); err == nil && len(names) == 1 {
			e.Data["user"] = names[0]
		}
	case "token":
		e.Title = text("name")
		e.Data["role"] = text("role")
		e.Data["user_id"] = text("user_id")
		// An agent token (ADR 0039) is called one.
		if audience := text("audience"); audience != "" {
			e.Data["audience"] = audience
		}
	case "role":
		e.Title = text("label")
		e.Data["name"] = text("name")
		var before map[string]any
		if v.Op == version.Updated && v.Number > 1 {
			if prev, err := version.Get(ctx, v.Subject, v.SubjectID, v.Number-1); err == nil {
				before = prev.Snapshot
			}
		}
		if v.Op != version.Deleted {
			granted, revoked := permissionChanges(before, v.Snapshot)
			e.Data["granted"], e.Data["revoked"] = granted, revoked
			if super, ok := v.Snapshot["super"].(bool); ok && (before == nil || before["super"] != super) {
				e.Data["super"] = super
			}
			// "Require two-step sign-in" turned on or off (ADR 0038, note
			// of 2026-12-11); the snapshot holds it only while on.
			if slices.Contains(v.Changed, "require_second_factor") {
				e.Data["require_second_factor"] = v.Snapshot["require_second_factor"] == true
			}
		}
	case "schedule":
		for _, action := range []string{string(SchedulePublish), string(ScheduleUnpublish)} {
			if sc, ok := v.Snapshot[action].(map[string]any); ok {
				e.Data[action] = sc
				if c, ok := sc["collection"].(string); ok {
					e.Data["collection"] = c
				}
			}
		}
		// A schedule carried out, rather than cleared by someone.
		if action := text(CarriedOutKey); action != "" {
			e.Data[CarriedOutKey] = action
		}
		// The record's title now, when the reader may read every record
		// of its collection and see its title: the schedule keeps only
		// the record's ID.
		name, _ := e.Data["collection"].(string)
		if c := s.reg.Collection(name); c != nil && slices.Contains(scope.Collections, c.Name) && scope.within[c.Name] == nil &&
			!scope.views[c.Name].hides(c.Field(c.TitleField)) {
			e.Title = s.CurrentTitle(ctx, c, v.SubjectID)
		}
	case "comment":
		// What the comment is about, never its text: Activity says who
		// commented, edited, resolved or deleted, and links to the record.
		for _, key := range []string{"collection", "record_id", "thread_id", "path"} {
			if v := text(key); v != "" {
				e.Data[key] = v
			}
		}
		if resolved, ok := v.Snapshot["resolved"].(bool); ok && slices.Contains(v.Changed, "resolved") {
			e.Data["resolved"] = resolved
		}
	case "workflow":
		e.Title = text("label")
		e.Data["name"] = text("name")
	case "release":
		e.Title = text("title")
		e.Data["status"] = text("status")
		// Why a scheduled publish failed, as recorded.
		if slices.Contains(v.Changed, "error") && text("error") != "" {
			e.Data["error"] = text("error")
		}
		var prev map[string]any
		if v.Op == version.Updated && v.Number > 1 && (slices.Contains(v.Changed, "status") || slices.Contains(v.Changed, "items")) {
			if p, err := version.Get(ctx, v.Subject, v.SubjectID, v.Number-1); err == nil {
				prev = p.Snapshot
			}
		}
		// What the change did to the release, when it changed its status:
		// scheduled, unscheduled or reverted.
		if prev != nil && slices.Contains(v.Changed, "status") {
			if was, _ := prev["status"].(string); was != text("status") {
				e.Data["previous_status"] = was
			}
		}
		// Which documents were added, removed or brought up to date.
		if prev != nil && slices.Contains(v.Changed, "items") {
			s.releaseItemChanges(ctx, scope, prev, v.Snapshot, e.Data)
		}
	case "webhook":
		// The name and where it sends; never a secret, which versions
		// hold only as {"set": true}.
		e.Title = text("name")
		e.Data["url"] = text("url")
		// Paused, turned off or on again: by whom, and why.
		if slices.Contains(v.Changed, "status") {
			e.Data["status"], e.Data["reason"] = text("status"), text("reason")
		}
	case "calendar_feed", "calendar_import":
		// The lane or calendar's name, as the reader may see it; never a
		// feed's token, which no version holds, nor an imported
		// calendar's whole address.
		if e.Title = s.calendarTitle(ctx, scope, class, v.Snapshot); e.Title == "" {
			e.Data["hidden"] = true
		}
	case "stage", "review":
		// Where the document moved, or the verdict; never a review's text.
		for _, key := range []string{"collection", "record_id", "stage", "stage_label", "from", "verdict"} {
			if v := text(key); v != "" {
				e.Data[key] = v
			}
		}
		if n, ok := asInt(v.Snapshot["version"]); ok {
			e.Data["version"] = n
		}
	}
	return e
}

// recordDetails adds to e what a record's version did beyond its
// operation, in words Activity can say: the translation it removed, the
// owner it gave the record to, the page it moved under, and whether the
// collection is a single record (whose name is its title).
func (s *Store) recordDetails(ctx context.Context, scope LogScope, c *pannierschema.Collection, v version.Version, e *LogEntry) {
	if c.Single {
		e.Data["single"] = true
	}
	if v.Cause.RemovedLocale != "" {
		e.Data["removed_locale_label"] = s.reg.LocaleLabel(v.Cause.RemovedLocale)
	}
	if v.Op != version.Updated || len(e.Changed) != 1 || v.Snapshot == nil {
		return
	}
	switch field := e.Changed[0]; {
	case field == pannierschema.OwnerKey:
		owner, _ := v.Snapshot[pannierschema.OwnerKey].(string)
		e.Data["owner_id"] = owner
		if owner != "" {
			if names, err := db.Table(usersTable).WhereEq("id", owner).Pluck[string](ctx, "name"); err == nil && len(names) == 1 {
				e.Data["owner"] = names[0]
			}
		}
	case field == pannierschema.ParentField && c.Tree:
		parent, _ := v.Snapshot[pannierschema.ParentField].(string)
		e.Data["moved"] = true
		e.Data["parent_id"] = parent
		// The parent's title now, when the reader may read every record of
		// the collection and see titles.
		if parent != "" && scope.within[c.Name] == nil && !scope.views[c.Name].hides(c.Field(c.TitleField)) {
			if title := s.CurrentTitle(ctx, c, parent); title != "" {
				e.Data["parent"] = title
			}
		}
	}
}

// releaseItemChanges compares a release's items before and after a change
// and puts into data how many were added, removed and brought up to date,
// and, when one alone changed and the reader may see it, its title.
func (s *Store) releaseItemChanges(ctx context.Context, scope LogScope, before, after map[string]any, data map[string]any) {
	type item struct{ collection, id, pin string }
	items := func(snap map[string]any) map[string]item {
		out := map[string]item{}
		list, _ := snap["items"].([]any)
		for _, raw := range list {
			m, _ := raw.(map[string]any)
			c, _ := m["collection"].(string)
			id, _ := m["record_id"].(string)
			out[c+"/"+id] = item{c, id, fmt.Sprint(m["action"], m["version"])}
		}
		return out
	}
	was, now := items(before), items(after)
	var added, removed, updated []item
	for k, it := range now {
		if old, ok := was[k]; !ok {
			added = append(added, it)
		} else if old.pin != it.pin {
			updated = append(updated, it)
		}
	}
	for k, it := range was {
		if _, ok := now[k]; !ok {
			removed = append(removed, it)
		}
	}
	data["items_added"], data["items_removed"], data["items_updated"] = len(added), len(removed), len(updated)
	if one := slices.Concat(added, removed, updated); len(one) == 1 {
		it := one[0]
		c := s.reg.Collection(it.collection)
		if c != nil && slices.Contains(scope.Collections, c.Name) && scope.within[c.Name] == nil && !scope.views[c.Name].hides(c.Field(c.TitleField)) {
			if title := s.CurrentTitle(ctx, c, it.id); title != "" {
				data["item_title"] = title
			}
		}
	}
}

// Grant is one action on one subject, in a role's permissions.
type Grant struct {
	Action  access.Action `json:"action"`
	Subject string        `json:"subject"`
}

// permissionChanges compares two role snapshots' permissions.
func permissionChanges(before, after map[string]any) (granted, revoked []Grant) {
	was, now := grants(before), grants(after)
	for _, g := range now {
		if !slices.Contains(was, g) {
			granted = append(granted, g)
		}
	}
	for _, g := range was {
		if !slices.Contains(now, g) {
			revoked = append(revoked, g)
		}
	}
	if granted == nil {
		granted = []Grant{}
	}
	if revoked == nil {
		revoked = []Grant{}
	}
	return granted, revoked
}

func grants(snapshot map[string]any) []Grant {
	var out []Grant
	perms, _ := snapshot["permissions"].(map[string]any)
	for _, subject := range slices.Sorted(maps.Keys(perms)) {
		actions, _ := perms[subject].([]any)
		for _, a := range actions {
			if name, ok := a.(string); ok {
				out = append(out, Grant{Action: access.Action(name), Subject: subject})
			}
		}
	}
	return out
}

// folderPath reads a folder's path from a snapshot, as one list of names;
// empty for the library's top level.
func folderPath(v any) []string {
	m, _ := v.(map[string]any)
	out := []string{}
	switch path := m["path"].(type) {
	case []string:
		out = append(out, path...)
	case []any:
		for _, name := range path {
			if s, ok := name.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// calendarTitle names a calendar sync entry (ADR 0050) for the reader of
// the log: a feed by its lane's title and an imported calendar by its
// name, but only when the reader may read the collection and the lane,
// the lane's title as they read it now. A lane since deleted is named as
// the version kept it only to someone who reads every lane. Otherwise the
// entry has no title, and data.hidden: that a feed changed is all it says.
func (s *Store) calendarTitle(ctx context.Context, scope LogScope, class string, snap map[string]any) string {
	text := func(key string) string { t, _ := snap[key].(string); return t }
	c := s.reg.Collection(text("collection"))
	if c == nil || c.TimelineOf() == nil || !slices.Contains(scope.Collections, c.Name) {
		return ""
	}
	lane := text("lane")
	if lane == "" {
		return text("name") // the whole collection's feed
	}
	target := s.reg.Collection(c.Field(c.TimelineOf().Lanes).Target)
	if target == nil || !slices.Contains(scope.Collections, target.Name) {
		return ""
	}
	draft := false
	if target.Drafts {
		ok, err := s.Reaches(ctx, scope.principal, access.Preview, target.Name, lane)
		draft = err == nil && ok
	}
	rec, err := s.Get(ctx, scope.principal, target.Name, lane, ReadOptions{Draft: draft, Fields: []string{target.TitleField}})
	switch {
	case err == nil && class == "calendar_feed":
		// The lane as the reader reads it now; without a title, its ID
		// (as calendar sync names such a lane), never the version's name,
		// which may be a draft's title the reader may not see.
		if title, _ := rec[target.TitleField].(string); title != "" {
			return title
		}
		return lane
	case err == nil:
		return text("name") // an imported calendar's own name
	case errors.Is(err, ErrNotFound) && scope.within[target.Name] == nil && !scope.views[target.Name].hides(target.Field(target.TitleField)) &&
		(!target.Drafts || s.Can(ctx, scope.principal, access.Preview, target.Name).Allowed) && s.laneGone(ctx, target, lane):
		// Deleted since, to a reader of every lane: as the version kept it.
		return text("name")
	}
	return ""
}

// laneGone reports whether lane is no longer a record of target at all
// (deleted), as opposed to one the reader may not open.
func (s *Store) laneGone(ctx context.Context, target *pannierschema.Collection, lane string) bool {
	_, err := s.find(ctx, working(target), lane)
	return errors.Is(err, ErrNotFound)
}
