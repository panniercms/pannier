package notifications

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Comments (ADR 0031, phase 3a; ADR 0042, section 11). A comment that
// mentions someone tells them, one item per mention. A reply tells the
// thread's participants (who wrote in it, and who was mentioned in it),
// one item per thread and day with a count. Nobody is told of their own
// comment, and nobody who may not read the document now: a comment is
// never a way to show a record to someone who cannot open it. The text of
// a comment is never kept in an item; it is content, and the item links to
// the thread.

// Commented tells the people a new or edited comment concerns.
func (n *Notifier) Commented(ctx context.Context, ch store.CommentChange) error {
	c := n.Store.Registry().Collection(ch.Thread.Collection)
	if c == nil {
		return nil
	}
	data := map[string]any{
		"collection": c.Name, "id": ch.Thread.RecordID, "thread": ch.Thread.ID, "comment": ch.Comment.ID,
		"document": strings.ToLower(c.Singular),
	}
	if title, err := n.title(ctx, c.Name, c.TitleField, ch.Thread.RecordID); err == nil && title != "" {
		data["title"] = title
	}
	now := n.now(ctx)

	told := map[string]bool{}
	var mentioned []accounts.User
	for _, m := range ch.Mentioned {
		if u, ok := n.reader(ctx, c, m.ID, ch.Thread.RecordID); ok {
			mentioned = append(mentioned, u)
		}
		told[m.ID] = true
	}
	if len(mentioned) > 0 {
		o := Occurrence{Kind: CommentMentioned, Subject: c.Name, SubjectID: ch.Thread.RecordID, Actor: ch.Actor, Data: data}
		if err := Write(ctx, o, n.cap(ctx, o.Kind, mentioned), now); err != nil {
			return err
		}
	}

	if ch.Op != version.Created || ch.Comment.ID == ch.Thread.ID {
		return nil
	}
	var participants []accounts.User
	seen := map[string]bool{}
	for _, cm := range ch.Thread.Comments {
		if cm.ID == ch.Comment.ID {
			continue
		}
		ids := []string{}
		if cm.Author.Kind == access.User {
			ids = append(ids, cm.Author.ID)
		}
		for _, m := range cm.Mentions {
			ids = append(ids, m.ID)
		}
		for _, id := range ids {
			if id == "" || seen[id] || told[id] {
				continue
			}
			seen[id] = true
			if u, ok := n.reader(ctx, c, id, ch.Thread.RecordID); ok {
				participants = append(participants, u)
			}
		}
	}
	if len(participants) == 0 {
		return nil
	}
	o := Occurrence{
		Kind: CommentReplied, Subject: c.Name, SubjectID: ch.Thread.RecordID, Actor: ch.Actor, Data: data,
		Coalesce: true, Group: c.Name + ":" + ch.Thread.ID,
	}
	return Write(ctx, o, n.cap(ctx, o.Kind, participants), now)
}

// reader returns the user with this ID when they are a person, active, and
// may read c's working copies and comments now: of every record, or of
// record when they may only read their own (ADR 0043).
func (n *Notifier) reader(ctx context.Context, c *schema.Collection, id, record string) (accounts.User, bool) {
	u, err := accounts.FindUser(ctx, id)
	if err != nil || !u.Active() || u.IsService() {
		return accounts.User{}, false
	}
	if ok, err := n.Store.MayComment(ctx, u.Principal(), c.Name, record); err != nil || !ok {
		return accounts.User{}, false
	}
	return u, true
}

// commentText is the sentence of a comment's item.
func commentText(it Item, document any) (i18n.Message, bool) {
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
	case CommentMentioned:
		return i18n.M("server.notification.commentMentioned", "actor", it.ActorName, "title", title), true
	case CommentReplied:
		if it.Count > 1 {
			return i18n.M("server.notification.commentRepliedMany", "count", it.Count, "title", title), true
		}
		return i18n.M("server.notification.commentReplied", "actor", it.ActorName, "title", title), true
	}
	return i18n.Message{}, false
}

// CommentThread is the thread an item about a comment leads to, or "".
func CommentThread(it Item) string {
	if !slices.Contains([]string{CommentMentioned, CommentReplied}, it.Kind) {
		return ""
	}
	s, _ := it.Values()["thread"].(string)
	return s
}
