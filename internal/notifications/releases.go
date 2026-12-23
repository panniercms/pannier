package notifications

import (
	"context"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
)

// Releases (ADR 0031, section 3): a scheduled release that could not be
// published, told to whoever scheduled it and to every active user who may
// update releases; a release published, told to whoever created it when
// someone else published it. Items keep the release's title, never its
// contents.

// Released tells the people who should hear of a release change.
func (n *Notifier) Released(ctx context.Context, ch store.ReleaseChange) error {
	data := map[string]any{"title": ch.Release.Title}
	var kind string
	var recipients []accounts.User
	switch ch.Kind {
	case store.ReleaseChangeFailed:
		kind = ReleaseFailed
		if !ch.Release.Text.IsZero() {
			reason, err := stored(ch.Release.Text)
			if err != nil {
				return err
			}
			data["reason"] = reason
		}
		managers, err := n.candidates(ctx, func(u accounts.User) bool {
			return n.Store.Can(ctx, u.Principal(), access.Update, access.Releases).Allowed
		})
		if err != nil {
			return err
		}
		recipients = managers
	case store.ReleaseChangePublished:
		kind = ReleasePublished
		creator := access.Principal{Kind: ch.Release.CreatedBy.Kind, ID: ch.Release.CreatedBy.ID}
		if creator.Kind == ch.Actor.Kind && creator.ID == ch.Actor.ID {
			return nil
		}
		author, ok, err := n.scheduleAuthor(ctx, creator)
		if err != nil || !ok || !author.Active() || !n.Store.Can(ctx, author.Principal(), access.Read, access.Releases).Allowed {
			return err
		}
		recipients = []accounts.User{author}
	default:
		return nil
	}
	if len(recipients) == 0 {
		return nil
	}
	actor := ch.Actor
	if actor.Kind == "" {
		actor = access.SystemPrincipal("Releases")
	}
	o := Occurrence{Kind: kind, Subject: access.Releases, SubjectID: ch.Release.ID, Actor: actor, Data: data}
	return Write(ctx, o, n.cap(ctx, o.Kind, recipients), n.now(ctx))
}

func releaseText(it Item) (i18n.Message, bool) {
	data := it.Values()
	title, _ := data["title"].(string)
	switch it.Kind {
	case ReleaseFailed:
		var reason any = ""
		if m, ok := i18n.MessageOf(data["reason"]); ok {
			reason = m
		}
		return i18n.M("server.notification.releaseFailed", "title", title, "reason", reason), true
	case ReleasePublished:
		return i18n.M("server.notification.releasePublished", "actor", it.ActorName, "title", title), true
	}
	return i18n.Message{}, false
}
