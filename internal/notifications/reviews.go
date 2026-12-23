package notifications

import (
	"cmp"
	"context"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
)

// Review workflows (ADR 0031, phase 3b; ADR 0042). Moving a document to a
// stage that waits for approvals tells the people who may give one: who
// hold approve on the collection, have a role the stage names, did not
// make the version (unless the stage allows it), and may read the document
// now. An approval that makes the document publishable, and a request for
// changes, tell the version's author (a token's user, for a token). Nobody
// is told of what they did themselves (Write skips the actor), and an item
// never holds a review's text.

// Reviewed tells the people a stage move or review concerns.
func (n *Notifier) Reviewed(ctx context.Context, ch store.ReviewChange) error {
	c := n.Store.Registry().Collection(ch.Collection)
	if c == nil {
		return nil
	}
	data := map[string]any{
		"collection": c.Name, "id": ch.RecordID, "version": ch.Version, "document": strings.ToLower(c.Singular),
		"stage": ch.Stage.Label,
	}
	if title, err := n.title(ctx, c.Name, c.TitleField, ch.RecordID); err == nil && title != "" {
		data["title"] = title
	}
	var recipients []accounts.User
	kind := ""
	switch ch.Kind {
	case store.ReviewRequested:
		kind = ReviewRequested
		reviewers, err := n.candidates(ctx, func(u accounts.User) bool {
			if _, ok := n.reader(ctx, c, u.ID, ch.RecordID); !ok {
				return false
			}
			d, err := n.Store.ApproveDecision(ctx, u.Principal(), c.Name, ch.RecordID)
			return err == nil && d.Allowed
		})
		if err != nil {
			return err
		}
		recipients = reviewers
	case store.ReviewApproved, store.ChangesRequested:
		kind = ReviewApproved
		if ch.Kind == store.ChangesRequested {
			kind = ChangesRequested
		}
		author, ok, err := n.scheduleAuthor(ctx, access.Principal{Kind: ch.AuthorKind, ID: ch.AuthorID})
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if u, ok := n.reader(ctx, c, author.ID, ch.RecordID); ok {
			recipients = append(recipients, u)
		}
	default:
		return nil
	}
	if len(recipients) == 0 {
		return nil
	}
	o := Occurrence{Kind: kind, Subject: c.Name, SubjectID: ch.RecordID, Actor: ch.Actor, Data: data}
	return Write(ctx, o, n.cap(ctx, o.Kind, recipients), n.now(ctx))
}

// reviewText is the sentence of an item about a review.
func reviewText(it Item, document any) (i18n.Message, bool) {
	data := it.Values()
	str := func(key string) string {
		s, _ := data[key].(string)
		return s
	}
	var title any = str("title")
	if title == "" {
		if document == nil {
			document = cmp.Or(str("document"), strings.ToLower(it.SubjectName()))
		}
		title = i18n.M("server.notification.untitled", "document", document)
	}
	switch it.Kind {
	case ReviewRequested:
		return i18n.M("server.notification.reviewRequested", "actor", it.ActorName, "title", title, "stage", str("stage")), true
	case ReviewApproved:
		return i18n.M("server.notification.reviewApproved", "actor", it.ActorName, "title", title), true
	case ChangesRequested:
		return i18n.M("server.notification.changesRequested", "actor", it.ActorName, "title", title), true
	}
	return i18n.Message{}, false
}
