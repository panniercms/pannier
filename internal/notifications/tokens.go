package notifications

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
)

// Token expiry (ADR 0042, phase 2, with ADR 0031's token expiry). A daily
// task tells a token's owner once when it is about to expire and once when
// it has expired. A service account cannot sign in, so its tokens are told
// to the people who manage it: active users who may update users and whose
// role covers the account's role.

// ExpiringWithin is how long before its expiry a token's owner is told.
const ExpiringWithin = 7 * 24 * time.Hour

func init() { Kinds = append(Kinds, TokenExpiring, TokenExpired) }

// TokenExpiry tells the owners of tokens that expire within ExpiringWithin,
// or have expired, and were not told yet, and returns how many tokens it
// told about. Each token's notice is recorded on the token (not as a
// version: it is bookkeeping, like the last use), so each kind is told once
// per expiry date; a rotation gives a new date and clears it.
func (n *Notifier) TokenExpiry(ctx context.Context) (int, error) {
	now := n.now(ctx).UTC()
	tokens, err := model.Query[accounts.Token]().WhereNotNull("expires_at").
		Where("expires_at", "<=", now.Add(ExpiringWithin)).
		WhereGroup(func(q *model.Builder[accounts.Token]) *model.Builder[accounts.Token] {
			return q.WhereNull("expiry_notice").OrWhereEq("expiry_notice", accounts.NoticeExpiring)
		}).OrderBy("expires_at").OrderBy("id").Get(ctx)
	if err != nil {
		return 0, err
	}
	told := 0
	for _, t := range tokens {
		kind, notice := TokenExpiring, accounts.NoticeExpiring
		if t.Expired(now) {
			kind, notice = TokenExpired, accounts.NoticeExpired
		} else if t.ExpiryNotice != nil {
			continue // Told it is expiring; not expired yet.
		}
		if err := n.tokenExpiry(ctx, t, kind, now); err != nil {
			return told, err
		}
		// Only this notice moves on: a rotation in the meantime cleared it
		// and gave the token a new date, which this run must not mark.
		if _, err := db.Table(t.TableName()).WhereEq("id", t.ID).WhereEq("hash", t.Hash).
			Update(ctx, db.Values{"expiry_notice": notice}); err != nil {
			return told, err
		}
		told++
	}
	return told, nil
}

// tokenExpiry writes one token's notification.
func (n *Notifier) tokenExpiry(ctx context.Context, t accounts.Token, kind string, now time.Time) error {
	owner, err := accounts.FindUser(ctx, t.UserID)
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	data := map[string]any{"name": Title(t.Name), "date": t.ExpiresAt.UTC().Format(time.DateOnly)}
	o := Occurrence{Kind: kind, SubjectID: t.ID, Actor: access.SystemPrincipal("Token expiry"), Data: data}
	var recipients []accounts.User
	if owner.IsService() {
		o.Subject = access.Users
		data["owner"], data["owner_id"] = Title(owner.Name), owner.ID
		if recipients, err = n.managers(ctx, owner); err != nil {
			return err
		}
	} else {
		o.Subject = Account
		if owner.Active() {
			recipients = []accounts.User{owner}
		}
	}
	if len(recipients) == 0 {
		return nil
	}
	return Write(ctx, o, n.cap(ctx, kind, recipients), now)
}

// tokenText is the sentence of a token expiry item, or false for another
// kind.
func tokenText(it Item) (i18n.Message, bool) {
	data := it.Values()
	str := func(key string) string {
		s, _ := data[key].(string)
		return s
	}
	service := it.SubjectName() == access.Users
	switch {
	case it.Kind == TokenExpiring && service:
		return i18n.M("server.notification.tokenExpiringService", "name", str("name"), "owner", str("owner"), "date", str("date")), true
	case it.Kind == TokenExpiring:
		return i18n.M("server.notification.tokenExpiring", "name", str("name"), "date", str("date")), true
	case it.Kind == TokenExpired && service:
		return i18n.M("server.notification.tokenExpiredService", "name", str("name"), "owner", str("owner"), "date", str("date")), true
	case it.Kind == TokenExpired:
		return i18n.M("server.notification.tokenExpired", "name", str("name"), "date", str("date")), true
	}
	return i18n.Message{}, false
}

// TokenOwner is the service account a token expiry item is about, for its
// link, or "" for the reader's own token.
func TokenOwner(it Item) string {
	if it.SubjectName() != access.Users {
		return ""
	}
	id, _ := it.Values()["owner_id"].(string)
	return id
}
