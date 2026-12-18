// Package notifications keeps the admin's notifications (ADR 0042): the
// pannier_notifications table, the rules that decide who is told about
// what, the coalescing write, the listing, counting and marking read that
// the admin's bell and Notifications page use, and the daily prune.
//
// Notifications are derived from things already recorded (a version, an
// audit event), so they are neither versioned nor audited one by one. The
// text is never stored: a row holds a kind, a subject and small parameters,
// and Text turns them into a message that the admin renders in the
// reader's language when it shows the item. Links are built by the admin
// from the kind and subject, so no URL is ever stored.
//
// Every read is scoped to one user and filtered by what that user may see
// now (Visibility), so an item about a collection they lost access to is
// neither listed nor counted.
package notifications

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
)

// Table holds the notifications, one row per recipient and item.
var Table = brand.Table("notifications")

// Migration creates Table. group_key is set while an item of a kind that
// coalesces is unread, and cleared when it is read; NULLs never collide in
// a unique index in SQLite or PostgreSQL, so items that do not coalesce
// and items already read never clash.
var Migration = db.Migration{
	Name: "2026_12_09_000420_create_pannier_notifications_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, Table, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("user_id")
			table.Foreign("user_id").References(accounts.User{}.TableName(), "id").CascadeOnDelete()
			table.String("kind").Length(60)
			table.String("subject").Length(100).Nullable()
			table.String("subject_id").Length(100).Nullable()
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.JSON("data")
			table.Integer("count").Default(1)
			table.String("group_key").Length(200).Nullable()
			table.Timestamp("created_at")
			table.Timestamp("updated_at").Index()
			table.Timestamp("read_at").Nullable()
			table.Index("user_id", "read_at")
			table.Index("user_id", "updated_at", "id")
			table.Unique("user_id", "group_key")
		})
	},
}

// The kinds of notification. Names are public, like event names: new ones
// may be added, none is renamed (ADR 0042, section 5).
const (
	// ScheduleFailed: a scheduled publish or unpublish did not run.
	ScheduleFailed = "schedule.failed"
	// UserDeactivated and UserReactivated: someone deactivated or
	// reactivated a user the recipient may manage, or, for
	// UserReactivated with the subject Account, the recipient.
	UserDeactivated = "user.deactivated"
	UserReactivated = "user.reactivated"

	// InviteAccepted: someone accepted the recipient's invitation.
	InviteAccepted = "invite.accepted"
	// ResetLinkUsed: someone set a new password with a reset link the
	// recipient made for them.
	ResetLinkUsed = "password.reset_link_used"
	// MailFailed: an email could not be sent, for good.
	MailFailed = "mail.failed"
	// MailAlert: an alert of ADR 0035, section 6 that mail.failed does not
	// cover: the primary connection failing while the backup sends, or the
	// sending cap reached.
	MailAlert = "mail.alert"

	// CommentMentioned: someone mentioned the recipient in a comment
	// (ADR 0031, phase 3a). Each mention is an item of its own.
	CommentMentioned = "comment.mentioned"
	// CommentReplied: someone replied in a thread the recipient wrote in or
	// was mentioned in. Replies to one thread on one day coalesce.
	CommentReplied = "comment.replied"

	// ReviewRequested: a document moved to a stage that waits for an
	// approval the recipient may give (ADR 0031, phase 3b).
	ReviewRequested = "review.requested"
	// ReviewApproved: the recipient's version of a document has its
	// approvals and may be published.
	ReviewApproved = "review.approved"
	// ChangesRequested: a reviewer asked for changes to the recipient's
	// version of a document.
	ChangesRequested = "review.changes_requested"

	// WebhookDisabled: a webhook was turned off after three days of
	// failed deliveries, or a 410 (ADR 0045).
	WebhookDisabled = "webhook.disabled"
	// WebhookFailing: a message to a webhook failed for good; the first
	// after a success, then at most one a day per webhook.
	WebhookFailing = "webhook.failing"

	// CalendarFailing: an imported calendar has failed to fetch for a
	// day (ADR 0050, calendar sync); once until it is fetched again.
	CalendarFailing = "calendar.failing"

	// ReleaseFailed: a scheduled release could not be published and is
	// open again (ADR 0031, section 3).
	ReleaseFailed = "release.failed"
	// ReleasePublished: someone published a release the recipient made.
	ReleasePublished = "release.published"

	// Reserved for ADR 0042 phase 2 (token expiry). Their rules are not
	// built yet.
	TokenExpiring    = "token.expiring"
	TokenExpired     = "token.expired"
	maxKindLength    = 60
	maxTitleLength   = 200
	maxSubjectLength = 100
)

// Kinds lists the kinds Pannier writes today.
var Kinds = []string{ScheduleFailed, UserDeactivated, UserReactivated, InviteAccepted, ResetLinkUsed, MailFailed, MailAlert, CommentMentioned, CommentReplied, ReviewRequested, ReviewApproved, ChangesRequested, WebhookDisabled, WebhookFailing, CalendarFailing, ReleaseFailed, ReleasePublished}

// Account is the subject of an item about the recipient's own account,
// such as "an administrator reactivated your account".
const Account = "@account"

// Retention (ADR 0042, section 2), fixed in code.
const (
	// ReadFor is how long an item is kept after it is read.
	ReadFor = 30 * 24 * time.Hour
	// UnreadFor is how long an unread item is kept after its latest
	// occurrence.
	UnreadFor = 90 * 24 * time.Hour
	// PerUser is how many items a user keeps at most, read or not; the
	// oldest go first.
	PerUser = 500
	// MaxRecipients is how many people one occurrence reaches at most,
	// oldest account first.
	MaxRecipients = 200
)

// Item is one notification of one user.
type Item struct {
	ID        string                  `db:"id"`
	UserID    string                  `db:"user_id"`
	Kind      string                  `db:"kind"`
	Subject   *string                 `db:"subject"`
	SubjectID *string                 `db:"subject_id"`
	ActorKind access.PrincipalKind    `db:"actor_kind"`
	ActorID   *string                 `db:"actor_id"`
	ActorName string                  `db:"actor_name"`
	Data      db.JSON[map[string]any] `db:"data"`
	Count     int                     `db:"count"`
	CreatedAt time.Time               `db:"created_at"`
	UpdatedAt time.Time               `db:"updated_at"`
	ReadAt    *time.Time              `db:"read_at"`
}

// SubjectName is the item's subject, or "".
func (it Item) SubjectName() string { return deref(it.Subject) }

// SubjectRecord is the item's record, user or token, or "" when the item
// stands for several (a coalesced item) or for none.
func (it Item) SubjectRecord() string { return deref(it.SubjectID) }

// Values are the item's parameters.
func (it Item) Values() map[string]any {
	if it.Data.V == nil {
		return map[string]any{}
	}
	return it.Data.V
}

// Occurrence is one thing that happened, to be told to some people.
type Occurrence struct {
	Kind string
	// Subject is a collection's name, access.Users, access.Mail, Account
	// or one of Pannier's tables; SubjectID the record, user or token.
	Subject, SubjectID string
	// Actor caused it. A user is never told of their own action.
	Actor access.Principal
	// Data are the parameters of the kind's message: IDs, names, titles,
	// keys. Never an email address, an IP address, a secret or content.
	Data map[string]any
	// Coalesce gives each recipient one unread item per kind, subject and
	// UTC day, with a count, instead of a row per occurrence.
	Coalesce bool
	// Group, when set, coalesces per kind, group and UTC day instead of
	// per kind, subject and day: replies coalesce per thread.
	Group string
}

// groupKey is the occurrence's group, or "" when it does not coalesce.
func (o Occurrence) groupKey(now time.Time) string {
	if !o.Coalesce {
		return ""
	}
	group := o.Subject
	if o.Group != "" {
		group = o.Group
	}
	return truncate(o.Kind+":"+group+":"+now.UTC().Format(time.DateOnly), 200)
}

// Write tells each recipient of o, in one short transaction of its own:
// an insert per recipient, or for a coalescing kind with an unread item of
// the same group today, one more on its count. A recipient who caused o is
// skipped, and so are duplicates.
func Write(ctx context.Context, o Occurrence, recipients []string, now time.Time) error {
	if o.Kind == "" || len(o.Kind) > maxKindLength {
		return fmt.Errorf("notifications: kind %q", o.Kind)
	}
	data := o.Data
	if data == nil {
		data = map[string]any{}
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("notifications: data of %s: %w", o.Kind, err)
	}
	now = now.UTC().Truncate(time.Microsecond)
	group := o.groupKey(now)
	seen := map[string]bool{}
	return db.Transaction(ctx, func(ctx context.Context) error {
		for _, user := range recipients {
			if user == "" || seen[user] || (o.Actor.Kind == access.User && o.Actor.ID == user) {
				continue
			}
			seen[user] = true
			if err := upsert(ctx, o, user, group, string(encoded), now); err != nil {
				return fmt.Errorf("notifications: write %s: %w", o.Kind, err)
			}
		}
		return nil
	})
}

// upsert writes one row with one statement that SQLite and PostgreSQL both
// accept (ADR 0042, section 4). A second occurrence in the same group adds
// to the count, takes the latest parameters and actor, and keeps the
// subject's ID only while every occurrence was about the same record.
func upsert(ctx context.Context, o Occurrence, user, group, data string, now time.Time) error {
	q := db.From(ctx).Dialect().Quote
	t := q(Table)
	sql := `insert into ` + t + ` (id, user_id, kind, subject, subject_id, actor_kind, actor_id, actor_name, data, count, group_key, created_at, updated_at)
values (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
on conflict (user_id, group_key) do update set
  count = ` + t + `.count + 1,
  updated_at = excluded.updated_at,
  data = excluded.data,
  actor_kind = excluded.actor_kind, actor_id = excluded.actor_id, actor_name = excluded.actor_name,
  subject_id = case when ` + t + `.subject_id = excluded.subject_id then ` + t + `.subject_id end`
	_, err := db.Exec(ctx, sql,
		uuid.Must(uuid.NewV7()).String(), user, o.Kind, nullable(truncate(o.Subject, maxSubjectLength)),
		nullable(truncate(o.SubjectID, maxSubjectLength)), string(o.Actor.Kind), nullable(o.Actor.ID),
		truncate(o.Actor.Name, 255), data, nullable(group), now, now)
	return err
}

// Visibility says whether a reader may see items about a subject now, and
// for a collection whose records the reader reaches only when they own
// them (ADR 0043), the owner reference those records must have: items
// about the others are hidden. owner is "" for every record.
type Visibility func(subject string) (visible bool, owner string)

// All is the Visibility that shows every item.
func All(string) (bool, string) { return true, "" }

// owned selects the IDs of the records of collection owned by owner.
func owned(collection, owner string) *db.Query {
	return db.Table(collection).Select("id").WhereEq("_owner", owner)
}

// subjectsOf returns the distinct subjects of a user's items (unread ones
// only when unread), and whether there are items with no subject.
func subjectsOf(ctx context.Context, user string, unread bool) ([]string, error) {
	q := db.Table(Table).Select("subject").Distinct().WhereEq("user_id", user).WhereNotNull("subject")
	if unread {
		q = q.WhereNull("read_at")
	}
	var rows []struct {
		Subject string `db:"subject"`
	}
	if err := q.GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Subject)
	}
	return out, nil
}

// visibleQuery limits q to the items whose subject the reader may see.
func visibleQuery(ctx context.Context, q *db.Query, user string, unread bool, visible Visibility) (*db.Query, error) {
	subjects, err := subjectsOf(ctx, user, unread)
	if err != nil {
		return nil, err
	}
	var shown []string
	narrowed := map[string]string{}
	for _, s := range subjects {
		if ok, owner := visible(s); ok && owner == "" {
			shown = append(shown, s)
		} else if ok {
			narrowed[s] = owner
		}
	}
	return q.WhereGroup(func(g *db.Query) *db.Query {
		g = g.WhereNull("subject")
		if len(shown) > 0 {
			g = g.OrWhereGroup(func(g *db.Query) *db.Query { return g.WhereIn("subject", shown) })
		}
		for _, s := range slices.Sorted(maps.Keys(narrowed)) {
			g = g.OrWhereGroup(func(g *db.Query) *db.Query {
				return g.WhereEq("subject", s).WhereIn("subject_id", owned(s, narrowed[s]))
			})
		}
		return g
	}), nil
}

// Unread counts the user's unread items they may see: one indexed query
// grouped by subject, then a check per distinct subject.
func Unread(ctx context.Context, user string, visible Visibility) (int, error) {
	var rows []struct {
		Subject *string `db:"subject"`
		N       int     `db:"n"`
	}
	sql := "select subject, count(*) as n from " + db.From(ctx).Dialect().Quote(Table) +
		" where user_id = ? and read_at is null group by subject"
	if err := db.SelectInto(ctx, &rows, sql, user); err != nil {
		return 0, fmt.Errorf("notifications: count: %w", err)
	}
	total := 0
	for _, r := range rows {
		if r.Subject == nil {
			total += r.N
			continue
		}
		ok, owner := visible(*r.Subject)
		switch {
		case ok && owner == "":
			total += r.N
		case ok:
			// Only the items about records the reader owns (ADR 0043).
			n, err := db.Table(Table).WhereEq("user_id", user).WhereNull("read_at").WhereEq("subject", *r.Subject).
				WhereIn("subject_id", owned(*r.Subject, owner)).Count(ctx)
			if err != nil {
				return 0, fmt.Errorf("notifications: count: %w", err)
			}
			total += n
		}
	}
	return total, nil
}

// ListQuery selects a page of a user's items.
type ListQuery struct {
	// Unread lists unread items only.
	Unread bool
	// Cursor continues after the page that returned it.
	Cursor string
	// Limit is the page's size, 50 when zero.
	Limit int
}

// ErrCursor is a cursor that List did not write.
var ErrCursor = errors.New("notifications: invalid cursor")

// List returns the user's items they may see, the latest occurrence
// first, and the cursor of the next page, or "" on the last one.
func List(ctx context.Context, user string, lq ListQuery, visible Visibility) ([]Item, string, error) {
	limit := lq.Limit
	if limit <= 0 {
		limit = 50
	}
	q := db.Table(Table).WhereEq("user_id", user)
	if lq.Unread {
		q = q.WhereNull("read_at")
	}
	q, err := visibleQuery(ctx, q, user, lq.Unread, visible)
	if err != nil {
		return nil, "", fmt.Errorf("notifications: list: %w", err)
	}
	if lq.Cursor != "" {
		at, id, err := decodeCursor(lq.Cursor)
		if err != nil {
			return nil, "", err
		}
		q = q.WhereGroup(func(g *db.Query) *db.Query {
			return g.WhereLt("updated_at", at).OrWhereGroup(func(g *db.Query) *db.Query {
				return g.WhereEq("updated_at", at).WhereLt("id", id)
			})
		})
	}
	var items []Item
	if err := q.OrderByDesc("updated_at").OrderByDesc("id").Limit(limit+1).GetInto(ctx, &items); err != nil {
		return nil, "", fmt.Errorf("notifications: list: %w", err)
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		next = encodeCursor(last.UpdatedAt, last.ID)
	}
	for i := range items {
		items[i].CreatedAt = items[i].CreatedAt.UTC()
		items[i].UpdatedAt = items[i].UpdatedAt.UTC()
		if items[i].ReadAt != nil {
			t := items[i].ReadAt.UTC()
			items[i].ReadAt = &t
		}
	}
	return items, next, nil
}

func encodeCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", ErrCursor
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, "", ErrCursor
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil || uuid.Validate(id) != nil {
		return time.Time{}, "", ErrCursor
	}
	return t.UTC(), id, nil
}

// ErrNotFound is an item that does not exist or is someone else's.
var ErrNotFound = errors.New("notifications: not found")

// MarkRead marks one of the user's items read and ends its group, so the
// next occurrence starts a new item. Marking an item read twice does
// nothing; an item that is not the user's is ErrNotFound.
func MarkRead(ctx context.Context, user, id string, now time.Time) (Item, error) {
	if uuid.Validate(id) != nil {
		return Item{}, ErrNotFound
	}
	var it Item
	err := db.Transaction(ctx, func(ctx context.Context) error {
		_, err := db.Table(Table).WhereEq("id", id).WhereEq("user_id", user).WhereNull("read_at").
			Update(ctx, db.Values{"read_at": now.UTC().Truncate(time.Microsecond), "group_key": nil})
		if err != nil {
			return err
		}
		err = db.Table(Table).WhereEq("id", id).WhereEq("user_id", user).FirstInto(ctx, &it)
		if db.IsNotFound(err) {
			return ErrNotFound
		}
		return err
	})
	return it, err
}

// MarkAllRead marks every unread item the user may see read, and returns
// how many it marked.
func MarkAllRead(ctx context.Context, user string, visible Visibility, now time.Time) (int64, error) {
	q, err := visibleQuery(ctx, db.Table(Table).WhereEq("user_id", user).WhereNull("read_at"), user, true, visible)
	if err != nil {
		return 0, err
	}
	return q.Update(ctx, db.Values{"read_at": now.UTC().Truncate(time.Microsecond), "group_key": nil})
}

// Prune applies the retention: read items ReadFor after they were read,
// unread ones UnreadFor after their latest occurrence, and beyond the
// newest PerUser items of a user, the oldest. It returns how many it
// deleted.
func Prune(ctx context.Context, now time.Time) (int64, error) {
	now = now.UTC()
	read, err := db.Table(Table).WhereNotNull("read_at").WhereLt("read_at", now.Add(-ReadFor)).Delete(ctx)
	if err != nil {
		return 0, fmt.Errorf("notifications: prune read: %w", err)
	}
	unread, err := db.Table(Table).WhereNull("read_at").WhereLt("updated_at", now.Add(-UnreadFor)).Delete(ctx)
	if err != nil {
		return 0, fmt.Errorf("notifications: prune unread: %w", err)
	}
	t := db.From(ctx).Dialect().Quote(Table)
	res, err := db.Exec(ctx, "delete from "+t+" where id in (select id from (select id, row_number() over"+
		" (partition by user_id order by updated_at desc, id desc) as n from "+t+") ranked where n > ?)", PerUser)
	if err != nil {
		return 0, fmt.Errorf("notifications: prune beyond %d a user: %w", PerUser, err)
	}
	beyond, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return read + unread + beyond, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// truncate cuts s to n characters, with an ellipsis when it was longer.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Title cuts a record's title to what an item keeps (ADR 0042, section 7).
func Title(s string) string { return truncate(strings.TrimSpace(s), maxTitleLength) }

// stored is m as the JSON a row's data keeps for a parameter that is a
// message, such as why a schedule failed.
func stored(m i18n.Message) (json.RawMessage, error) {
	b, err := i18n.Encode(m)
	return json.RawMessage(b), err
}

// Safely runs a rule, reports its error or panic, and returns nil:
// a held listener's error would stop the work queued behind it for the
// same commit, and a notification never blocks the original write.
func Safely(ctx context.Context, kind string, rule func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			laravel.Report(ctx, fmt.Errorf("pannier: notifying %s panicked: %v", kind, p))
		}
		err = nil
	}()
	if e := rule(); e != nil {
		laravel.Report(ctx, fmt.Errorf("pannier: notifying %s: %w", kind, e))
	}
	return nil
}
