package notifications

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Who is told what (ADR 0042, section 4). Recipients are decided by
// permissions, never by role names: each rule asks the store's authorizer
// (an application's wrapper included) about each candidate, as that
// candidate, when the thing happens. Every rule skips the person who caused
// it (Write does), deactivated users, and people who may not read the
// subject; at most MaxRecipients people are told of one occurrence.

// Notifier writes the notifications of Pannier's events.
type Notifier struct {
	Store *store.Store
	// Now is the time an occurrence is written at; the system clock when
	// nil.
	Now func(ctx context.Context) time.Time
}

func (n *Notifier) now(ctx context.Context) time.Time {
	if n.Now != nil {
		return n.Now(ctx)
	}
	return time.Now()
}

// Visible returns what p may see items about, each subject decided once:
// a collection they may preview (with drafts) or read, @users and @mail
// they may read, and their own account. An item about a collection that no
// longer exists is hidden.
//
// A collection whose records p reaches only when p owns them (ADR 0043)
// shows the items about those records only.
func Visible(ctx context.Context, s *store.Store, p access.Principal) Visibility {
	type seen struct {
		ok    bool
		owner string
	}
	decided := map[string]seen{}
	return func(subject string) (bool, string) {
		if v, ok := decided[subject]; ok {
			return v.ok, v.owner
		}
		v := seen{ok: visible(ctx, s, p, subject)}
		if c := s.Registry().Collection(subject); !v.ok && c != nil {
			if d, owner, err := s.Reach(ctx, p, historyAction(c), c.Name); err == nil && d.Allowed {
				v = seen{ok: true, owner: owner}
			}
		}
		decided[subject] = v
		return v.ok, v.owner
	}
}

// historyAction is what reading a collection's records in the admin needs:
// preview with drafts, read without.
func historyAction(c *schema.Collection) access.Action {
	if c.Drafts {
		return access.Preview
	}
	return access.Read
}

// visibleRecord reports whether p may see items about record id of
// subject: visible for the whole subject, or for this record because p
// owns it (ADR 0043). Never notify about a record the person cannot read.
func visibleRecord(ctx context.Context, s *store.Store, p access.Principal, subject, id string) bool {
	if visible(ctx, s, p, subject) {
		return true
	}
	c := s.Registry().Collection(subject)
	if c == nil || id == "" {
		return false
	}
	ok, err := s.Reaches(ctx, p, historyAction(c), c.Name, id)
	return err == nil && ok
}

func visible(ctx context.Context, s *store.Store, p access.Principal, subject string) bool {
	switch subject {
	case "", Account:
		return true
	case access.Users, access.Mail, access.Roles, access.Media, access.Audit, access.Webhooks, access.Jobs, access.Releases, access.Calendars:
		return s.Can(ctx, p, access.Read, subject).Allowed
	}
	c := s.Registry().Collection(subject)
	if c == nil {
		return false
	}
	if c.Drafts {
		return s.Can(ctx, p, access.Preview, c.Name).Allowed
	}
	return s.Can(ctx, p, access.Read, c.Name).Allowed
}

// ScheduleFailure is a schedule that did not run, as ScheduleFailed
// reports it.
type ScheduleFailure struct {
	Collection string
	ID         string
	Action     store.ScheduleAction
	// SetBy set the schedule.
	SetBy access.Principal
	// Reason says why, as a message.
	Reason i18n.Message
}

// ScheduleFailed tells whoever set the schedule, if they are active and may
// still preview the collection. If they may no longer publish it, or are
// deactivated or gone, it also tells every active user who may publish it,
// so someone who can fix it hears of it. Failures of one collection on one
// day coalesce into one item per person.
func (n *Notifier) ScheduleFailed(ctx context.Context, f ScheduleFailure) error {
	c := n.Store.Registry().Collection(f.Collection)
	var recipients []accounts.User
	authorCanFix := false
	if author, ok, err := n.scheduleAuthor(ctx, f.SetBy); err != nil {
		return err
	} else if ok && author.Active() {
		p := author.Principal()
		if visibleRecord(ctx, n.Store, p, f.Collection, f.ID) {
			recipients = append(recipients, author)
		}
		authorCanFix = c != nil && n.reaches(ctx, p, access.Publish, c.Name, f.ID)
	}
	if !authorCanFix && c != nil {
		publishers, err := n.candidates(ctx, func(u accounts.User) bool {
			p := u.Principal()
			return n.reaches(ctx, p, access.Publish, c.Name, f.ID) && visibleRecord(ctx, n.Store, p, c.Name, f.ID)
		})
		if err != nil {
			return err
		}
		recipients = append(recipients, publishers...)
	}
	if len(recipients) == 0 {
		return nil
	}
	data := map[string]any{"action": string(f.Action), "collection": f.Collection, "id": f.ID}
	if c != nil {
		data["document"] = strings.ToLower(c.Singular)
		if title, err := n.title(ctx, c.Name, c.TitleField, f.ID); err == nil && title != "" {
			data["title"] = title
		}
	}
	if !f.Reason.IsZero() {
		reason, err := stored(f.Reason)
		if err != nil {
			return err
		}
		data["reason"] = reason
	}
	o := Occurrence{
		Kind: ScheduleFailed, Subject: f.Collection, SubjectID: f.ID,
		Actor: access.SystemPrincipal("Schedule set by " + f.SetBy.Name), Data: data, Coalesce: true,
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, recipients), n.now(ctx))
}

// scheduleAuthor is the user who set a schedule: the user, or a token's
// user. It is false for the system, and for a user or token that no longer
// exists.
func (n *Notifier) scheduleAuthor(ctx context.Context, p access.Principal) (accounts.User, bool, error) {
	id := p.ID
	switch p.Kind {
	case access.User:
	case access.Token:
		t, err := model.Query[accounts.Token]().WhereEq("id", p.ID).First(ctx)
		if err != nil {
			if isNotFound(err) {
				return accounts.User{}, false, nil
			}
			return accounts.User{}, false, err
		}
		id = t.UserID
	default:
		return accounts.User{}, false, nil
	}
	u, err := accounts.FindUser(ctx, id)
	if errors.Is(err, store.ErrNotFound) || isNotFound(err) {
		return accounts.User{}, false, nil
	}
	return u, err == nil, err
}

// title reads a record's title from its working copy, cut to what an item
// keeps. A record without a title field, or that is gone, has none.
func (n *Notifier) title(ctx context.Context, collection, field, id string) (string, error) {
	if field == "" {
		return "", nil
	}
	r, err := n.Store.Get(ctx, access.SystemPrincipal("Notifications"), collection, id,
		store.ReadOptions{Draft: true, Fields: []string{field}})
	if err != nil {
		return "", err
	}
	switch v := r[field].(type) {
	case string:
		return Title(v), nil
	case nil:
		return "", nil
	default:
		return Title(fmt.Sprint(v)), nil
	}
}

// UserDeactivated tells every other active user who may update users and
// whose role covers the user's role (the rule that lets them make the
// change) that someone deactivated the user.
func (n *Notifier) UserDeactivated(ctx context.Context, userID string) error {
	target, actor, ok, err := n.userChange(ctx, userID)
	if err != nil || !ok {
		return err
	}
	managers, err := n.managers(ctx, target)
	if err != nil {
		return err
	}
	o := Occurrence{
		Kind: UserDeactivated, Subject: access.Users, SubjectID: target.ID, Actor: actor,
		Data: map[string]any{"name": target.Name},
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, managers), n.now(ctx))
}

// UserReactivated tells the user that their account works again, and the
// same people as UserDeactivated that someone reactivated them.
func (n *Notifier) UserReactivated(ctx context.Context, userID string) error {
	target, actor, ok, err := n.userChange(ctx, userID)
	if err != nil || !ok {
		return err
	}
	now := n.now(ctx)
	if target.Active() {
		you := Occurrence{Kind: UserReactivated, Subject: Account, SubjectID: target.ID, Actor: actor, Data: map[string]any{}}
		if err := Write(ctx, you, []string{target.ID}, now); err != nil {
			return err
		}
	}
	managers, err := n.managers(ctx, target)
	if err != nil {
		return err
	}
	o := Occurrence{
		Kind: UserReactivated, Subject: access.Users, SubjectID: target.ID, Actor: actor,
		Data: map[string]any{"name": target.Name},
	}
	var others []accounts.User
	for _, m := range managers {
		if m.ID != target.ID {
			others = append(others, m)
		}
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, others), now)
}

// InviteAccepted tells whoever sent the invitation, if they are active and
// may read users, that the invitee created their account. An invitation
// made by a command tells nobody.
func (n *Notifier) InviteAccepted(ctx context.Context, userID, linkID string) error {
	l, invitee, ok, err := n.linkUse(ctx, userID, linkID)
	if err != nil || !ok {
		return err
	}
	inviter, ok, err := n.linkCreator(ctx, l, invitee)
	if err != nil || !ok {
		return err
	}
	role := invitee.Role
	if r, err := accounts.FindRole(ctx, invitee.Role); err == nil && r.Label != "" {
		role = r.Label
	}
	o := Occurrence{
		Kind: InviteAccepted, Subject: access.Users, SubjectID: invitee.ID, Actor: invitee.Principal(),
		Data: map[string]any{"name": Title(invitee.Name), "role": Title(role)},
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, []accounts.User{inviter}), n.now(ctx))
}

// ResetLinkUsed tells the administrator who made a reset link for someone
// else, if they are active and may read users, that it was used. A link
// someone asked for with "Forgot password?", or that a command made,
// tells nobody: the person did it, and ADR 0038 emails them.
func (n *Notifier) ResetLinkUsed(ctx context.Context, userID, linkID string) error {
	l, u, ok, err := n.linkUse(ctx, userID, linkID)
	if err != nil || !ok {
		return err
	}
	maker, ok, err := n.linkCreator(ctx, l, u)
	if err != nil || !ok {
		return err
	}
	o := Occurrence{
		Kind: ResetLinkUsed, Subject: access.Users, SubjectID: u.ID, Actor: u.Principal(),
		Data: map[string]any{"name": Title(u.Name)},
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, []accounts.User{maker}), n.now(ctx))
}

// linkUse loads a spent link and the user it made or reset. It is false
// when either is gone.
func (n *Notifier) linkUse(ctx context.Context, userID, linkID string) (accounts.Link, accounts.User, bool, error) {
	if linkID == "" {
		return accounts.Link{}, accounts.User{}, false, nil
	}
	l, err := accounts.FindLink(ctx, linkID)
	if isNotFound(err) {
		return accounts.Link{}, accounts.User{}, false, nil
	} else if err != nil {
		return accounts.Link{}, accounts.User{}, false, err
	}
	u, err := accounts.FindUser(ctx, userID)
	if isNotFound(err) {
		return accounts.Link{}, accounts.User{}, false, nil
	} else if err != nil {
		return accounts.Link{}, accounts.User{}, false, err
	}
	return l, u, true, nil
}

// linkCreator is the user who made l, when that is someone other than
// subject, who is active and may read users now.
func (n *Notifier) linkCreator(ctx context.Context, l accounts.Link, subject accounts.User) (accounts.User, bool, error) {
	id, ok := l.Creator()
	if !ok || id == subject.ID {
		return accounts.User{}, false, nil
	}
	u, err := accounts.FindUser(ctx, id)
	if isNotFound(err) {
		return accounts.User{}, false, nil
	} else if err != nil {
		return accounts.User{}, false, err
	}
	if !u.Active() || !visible(ctx, n.Store, u.Principal(), access.Users) {
		return accounts.User{}, false, nil
	}
	return u, true, nil
}

// MailFailed tells every active user who may update the mail settings
// that an email could not be sent, for good, and why, as one of
// mailsettings.FailureReasons (never the server's reply, which may hold
// an address). Failures on one day coalesce into one item per person.
func (n *Notifier) MailFailed(ctx context.Context, reason string) error {
	if !slices.Contains(mailsettings.FailureReasons, reason) {
		reason = mailsettings.FailedOther
	}
	recipients, err := n.candidates(ctx, func(u accounts.User) bool {
		p := u.Principal()
		return n.Store.Can(ctx, p, access.Update, access.Mail).Allowed && visible(ctx, n.Store, p, access.Mail)
	})
	if err != nil || len(recipients) == 0 {
		return err
	}
	o := Occurrence{
		Kind: MailFailed, Subject: access.Mail, Actor: access.SystemPrincipal("Mail"),
		Data: map[string]any{"reason": reason}, Coalesce: true,
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, recipients), n.now(ctx))
}

// The causes MailAlert tells about.
const (
	MailAlertFailover = "failover"
	MailAlertCap      = "cap"
)

// MailAlert tells every active user who may update the mail settings
// about an alert that mail.failed does not cover (ADR 0035, section 6):
// the primary connection failing while the backup sends (cause failover,
// with a reason of mailsettings.FailureReasons), or the sending cap of
// limit emails an hour reached (cap). Alerts of one cause on one day
// coalesce into one item per person.
func (n *Notifier) MailAlert(ctx context.Context, cause, reason string, limit int) error {
	if cause != MailAlertFailover && cause != MailAlertCap {
		return nil
	}
	if !slices.Contains(mailsettings.FailureReasons, reason) {
		reason = mailsettings.FailedOther
	}
	recipients, err := n.candidates(ctx, func(u accounts.User) bool {
		p := u.Principal()
		return n.Store.Can(ctx, p, access.Update, access.Mail).Allowed && visible(ctx, n.Store, p, access.Mail)
	})
	if err != nil || len(recipients) == 0 {
		return err
	}
	o := Occurrence{
		Kind: MailAlert, Subject: access.Mail, Actor: access.SystemPrincipal("Mail"),
		Data: map[string]any{"cause": cause, "reason": reason, "limit": limit}, Coalesce: true, Group: cause,
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, recipients), n.now(ctx))
}

// userChange returns the user and who made the latest change to them,
// read from the user's newest version, which the deactivation or
// reactivation appended in the transaction that dispatched the event.
func (n *Notifier) userChange(ctx context.Context, userID string) (accounts.User, access.Principal, bool, error) {
	target, err := accounts.FindUser(ctx, userID)
	if errors.Is(err, store.ErrNotFound) || isNotFound(err) {
		return accounts.User{}, access.Principal{}, false, nil
	}
	if err != nil {
		return accounts.User{}, access.Principal{}, false, err
	}
	subject := target.TableName()
	latest, _, err := version.Newest(ctx, subject, target.ID)
	if err != nil {
		return accounts.User{}, access.Principal{}, false, err
	}
	actor := access.SystemPrincipal("System")
	if latest > 0 {
		v, err := version.Get(ctx, subject, target.ID, latest)
		if err != nil && !errors.Is(err, version.ErrNotFound) {
			return accounts.User{}, access.Principal{}, false, err
		}
		if err == nil {
			actor = access.Principal{Kind: v.ActorKind, ID: v.ActorID, Name: v.ActorName}
		}
	}
	return target, actor, true, nil
}

// managers are the active users who may update users and whose role
// covers target's role.
func (n *Notifier) managers(ctx context.Context, target accounts.User) ([]accounts.User, error) {
	policy, err := accounts.LoadPolicy(ctx)
	if err != nil {
		return nil, err
	}
	theirs, known := policy.Role(access.Role(target.Role))
	return n.candidates(ctx, func(u accounts.User) bool {
		if u.ID == target.ID {
			return false
		}
		if !n.Store.Can(ctx, u.Principal(), access.Update, access.Users).Allowed {
			return false
		}
		mine, ok := policy.Role(access.Role(u.Role))
		return ok && (!known || mine.Covers(theirs))
	})
}

// candidates returns the active users for whom keep is true, oldest
// account first.
func (n *Notifier) candidates(ctx context.Context, keep func(accounts.User) bool) ([]accounts.User, error) {
	// Service accounts cannot sign in to read anything (ADR 0031).
	users, err := model.Query[accounts.User]().WhereNull("deactivated_at").Where("kind", "<>", accounts.KindService).OrderBy("created_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	var out []accounts.User
	for _, u := range users {
		if keep(u) {
			out = append(out, u)
		}
	}
	return out, nil
}

// cap returns the IDs of at most MaxRecipients of users, in order, and logs
// a warning naming the kind when it leaves people out.
func (n *Notifier) cap(ctx context.Context, kind string, users []accounts.User) []string {
	ids := make([]string, 0, len(users))
	seen := map[string]bool{}
	for _, u := range users {
		if seen[u.ID] {
			continue
		}
		seen[u.ID] = true
		ids = append(ids, u.ID)
	}
	if len(ids) > MaxRecipients {
		slog.WarnContext(ctx, "pannier: a notification reached the recipient limit", "kind", kind, "recipients", len(ids), "limit", MaxRecipients)
		ids = ids[:MaxRecipients]
	}
	return ids
}

// Text is an item's sentence, as a message the admin renders in the
// reader's language. collection finds a collection by name, or nil.
func Text(it Item, collection func(name string) *schema.Collection) i18n.Message {
	// A collection is named by its label, in the reader's language; one
	// that no longer exists by its name.
	var plural, document any = it.SubjectName(), nil
	if c := collection(it.SubjectName()); c != nil {
		plural, document = c.PluralLabel(), c.SingularLabel().InSentence()
	}
	data := it.Values()
	str := func(key string) string {
		s, _ := data[key].(string)
		return s
	}
	switch it.Kind {
	case ScheduleFailed:
		if it.Count > 1 || it.SubjectRecord() == "" {
			return i18n.M("server.notification.scheduleFailedMany", "count", it.Count, "collection", plural)
		}
		var title any = str("title")
		if title == "" {
			if document == nil {
				// Kept when the notice was made, for a collection since
				// removed.
				document = cmp.Or(str("document"), strings.ToLower(it.SubjectName()))
			}
			title = i18n.M("server.notification.untitled", "document", document)
		}
		var reason any = ""
		if m, ok := i18n.MessageOf(data["reason"]); ok {
			reason = m
		}
		action := str("action")
		if action != string(store.ScheduleUnpublish) {
			action = string(store.SchedulePublish)
		}
		return i18n.M("server.notification.scheduleFailed",
			"action", i18n.M("server.notification.action."+action), "title", title, "reason", reason)
	case UserDeactivated:
		return i18n.M("server.notification.userDeactivated", "actor", it.ActorName, "name", str("name"))
	case UserReactivated:
		if it.SubjectName() == Account {
			return i18n.M("server.notification.userReactivatedYou", "actor", it.ActorName)
		}
		return i18n.M("server.notification.userReactivated", "actor", it.ActorName, "name", str("name"))
	case InviteAccepted:
		return i18n.M("server.notification.inviteAccepted", "name", str("name"), "role", str("role"))
	case ResetLinkUsed:
		return i18n.M("server.notification.resetLinkUsed", "name", str("name"))
	case MailFailed:
		code := str("reason")
		if !slices.Contains(mailsettings.FailureReasons, code) {
			code = mailsettings.FailedOther
		}
		reason := i18n.M("server.notification.mailReason." + code)
		if it.Count > 1 {
			return i18n.M("server.notification.mailFailedMany", "count", it.Count, "reason", reason)
		}
		return i18n.M("server.notification.mailFailed", "reason", reason)
	case MailAlert:
		if str("cause") == MailAlertCap {
			limit := 0
			switch v := data["limit"].(type) {
			case float64:
				limit = int(v)
			case int:
				limit = v
			}
			return i18n.M("server.notification.mailCap", "count", limit)
		}
		code := str("reason")
		if !slices.Contains(mailsettings.FailureReasons, code) {
			code = mailsettings.FailedOther
		}
		return i18n.M("server.notification.mailFailover", "count", max(it.Count, 1), "reason", i18n.M("server.notification.mailReason."+code))
	}
	if m, ok := webhookText(it); ok {
		return m
	}
	if m, ok := calendarText(it); ok {
		return m
	}
	if m, ok := releaseText(it); ok {
		return m
	}
	if m, ok := tokenText(it); ok {
		return m
	}
	if m, ok := commentText(it, document); ok {
		return m
	}
	if m, ok := reviewText(it, document); ok {
		return m
	}
	return i18n.M("server.notification.unknown", "kind", it.Kind)
}

func isNotFound(err error) bool {
	return err != nil && (errors.Is(err, store.ErrNotFound) || db.IsNotFound(err))
}

// reaches reports whether p may perform action on record id of
// collection, own grants included (ADR 0043).
func (n *Notifier) reaches(ctx context.Context, p access.Principal, action access.Action, collection, id string) bool {
	ok, err := n.Store.Reaches(ctx, p, action, collection, id)
	return err == nil && ok
}
