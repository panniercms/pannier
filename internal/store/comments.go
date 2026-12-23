package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Comments (ADR 0031, phase 3a): threads of comments on a document, each
// optionally anchored to a field, an item's sub-field or a quote from a
// field, at the version it was written about. Comments change nothing in
// the record; they live in a table of Pannier's own, and every write to one
// is a version under CommentTable with the comment's ID, so Activity lists
// who commented, edited, resolved and deleted, as it does schedules.
//
// Reading and writing comments needs what reading the record's working
// copy and history needs: preview on a collection with drafts, read on any
// other. People edit and delete their own comments; deleting someone
// else's needs update on the collection. Anyone who may comment may resolve
// and reopen a thread.

// CommentTable holds the comments. A thread is its first comment and the
// replies that name it in thread_id; the first comment's own thread_id is
// its ID. The thread's anchor (path, quote, version) and its resolution are
// kept on the first comment.
var CommentTable = brand.Table("comments")

// CommentMigration creates CommentTable.
var CommentMigration = db.Migration{
	Name: "2026_12_10_000430_create_pannier_comments_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, CommentTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("thread_id")
			table.String("subject").Length(100)
			table.UUID("subject_id")
			table.BigInteger("version").Nullable()
			table.String("path").Length(maxCommentPath).Nullable()
			table.Text("quote").Nullable()
			table.Text("body")
			table.JSON("mentions")
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.Timestamp("created_at")
			table.Timestamp("edited_at").Nullable()
			table.Timestamp("resolved_at").Nullable()
			table.String("resolved_by_kind").Length(20).Nullable()
			table.String("resolved_by_id").Length(100).Nullable()
			table.String("resolved_by_name").Nullable()
			table.Index("subject", "subject_id", "created_at")
			table.Index("thread_id")
		})
	},
}

// Limits on a comment.
const (
	// MaxCommentBody is how long a comment may be, in characters.
	MaxCommentBody = 5000
	// MaxCommentQuote is how much of a field a thread may quote.
	MaxCommentQuote = 500
	// MaxMentions is how many people one comment may mention.
	MaxMentions = 20
	// maxCommentPath is how long a field path may be.
	maxCommentPath = 255
)

// CommentAuthor is who wrote a comment or resolved a thread: a user, a
// token or the system, with their name as it was then.
type CommentAuthor struct {
	Kind access.PrincipalKind `json:"kind"`
	ID   string               `json:"id,omitempty"`
	Name string               `json:"name"`
}

// Mention is a person a comment mentions, with their name when it was
// written.
type Mention struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Comment is one comment of a thread.
type Comment struct {
	ID       string `json:"id"`
	ThreadID string `json:"thread_id"`
	// Body is plain text. A mention appears in it as "@" and the person's
	// name; Mentions says who they are.
	Body      string        `json:"body"`
	Mentions  []Mention     `json:"mentions"`
	Author    CommentAuthor `json:"author"`
	CreatedAt time.Time     `json:"created_at"`
	// EditedAt is when the body last changed, or nil.
	EditedAt *time.Time `json:"edited_at"`
}

// Thread is a conversation about a document, or one of its fields.
type Thread struct {
	ID         string `json:"id"`
	Collection string `json:"collection"`
	RecordID   string `json:"record_id"`
	// Path is the field the thread is about, or "" for the whole
	// document: a field's name, or for a field inside a group or blocks
	// item the list's name, the item's _key and the sub-field's name,
	// joined with dots (sections.b7Kq2mXa.heading), so the anchor
	// survives reordering (ADR 0025, ADR 0032).
	Path string `json:"path"`
	// Quote is the text of the field the thread is about, when it is about
	// part of a field such as a phrase of rich text. The admin finds it
	// again by its text; positions are not kept because they drift.
	Quote string `json:"quote"`
	// Version is the record's version the thread was started on.
	Version    int64          `json:"version"`
	ResolvedAt *time.Time     `json:"resolved_at"`
	ResolvedBy *CommentAuthor `json:"resolved_by"`
	// Comments are the first comment and its replies, oldest first.
	Comments []Comment `json:"comments"`
}

// Open reports whether the thread is not resolved.
func (t Thread) Open() bool { return t.ResolvedAt == nil }

type commentRow struct {
	ID             string             `db:"id"`
	ThreadID       string             `db:"thread_id"`
	Subject        string             `db:"subject"`
	SubjectID      string             `db:"subject_id"`
	Version        *int64             `db:"version"`
	Path           *string            `db:"path"`
	Quote          *string            `db:"quote"`
	Body           string             `db:"body"`
	Mentions       db.JSON[[]Mention] `db:"mentions"`
	ActorKind      string             `db:"actor_kind"`
	ActorID        *string            `db:"actor_id"`
	ActorName      string             `db:"actor_name"`
	CreatedAt      time.Time          `db:"created_at"`
	EditedAt       *time.Time         `db:"edited_at"`
	ResolvedAt     *time.Time         `db:"resolved_at"`
	ResolvedByKind *string            `db:"resolved_by_kind"`
	ResolvedByID   *string            `db:"resolved_by_id"`
	ResolvedByName *string            `db:"resolved_by_name"`
}

func (r commentRow) comment() Comment {
	mentions := r.Mentions.V
	if mentions == nil {
		mentions = []Mention{}
	}
	c := Comment{
		ID: r.ID, ThreadID: r.ThreadID, Body: r.Body, Mentions: mentions,
		Author:    CommentAuthor{Kind: access.PrincipalKind(r.ActorKind), ID: deref(r.ActorID), Name: r.ActorName},
		CreatedAt: r.CreatedAt.UTC(),
	}
	if r.EditedAt != nil {
		t := r.EditedAt.UTC()
		c.EditedAt = &t
	}
	return c
}

// thread starts a thread from its first comment's row.
func (r commentRow) thread() Thread {
	t := Thread{
		ID: r.ID, Collection: r.Subject, RecordID: r.SubjectID, Path: deref(r.Path), Quote: deref(r.Quote),
		Comments: []Comment{r.comment()},
	}
	if r.Version != nil {
		t.Version = *r.Version
	}
	if r.ResolvedAt != nil {
		at := r.ResolvedAt.UTC()
		t.ResolvedAt = &at
		t.ResolvedBy = &CommentAuthor{
			Kind: access.PrincipalKind(deref(r.ResolvedByKind)), ID: deref(r.ResolvedByID), Name: deref(r.ResolvedByName),
		}
	}
	return t
}

// CommentInput is a new comment, or the new text of one.
type CommentInput struct {
	// Body is the comment, as plain text.
	Body string
	// Mentions are the IDs of the users the comment mentions.
	Mentions []string
	// For a new thread only: the field it is about (see Thread.Path), the
	// text it quotes from that field, and the version it is about, the
	// record's latest when zero.
	Path    string
	Quote   string
	Version int64
}

// ThreadsQuery narrows a document's threads.
type ThreadsQuery struct {
	// Status is "open", "resolved", or "" for both.
	Status string
	// Path keeps the threads about this field and the fields and items
	// inside it.
	Path string
}

// CommentChange is a comment written, for the notifications of mentions and
// replies. Pannier's root package receives it inside the write's
// transaction (WithCommented) and acts on it after the commit.
type CommentChange struct {
	// Op is version.Created for a new comment, version.Updated for an
	// edit.
	Op      version.Op
	Thread  Thread
	Comment Comment
	Actor   access.Principal
	// Mentioned are the people this write mentions for the first time: on
	// an edit, the ones it adds.
	Mentioned []Mention
}

// WithCommented hands every new or edited comment to commented, inside the
// write's transaction; an error rolls the write back.
func WithCommented(commented func(ctx context.Context, c CommentChange) error) Option {
	return func(s *Store) { s.commented = commented }
}

// ThreadChange is a thread resolved or reopened, for webhooks (ADR 0045):
// Pannier's root package receives it inside the write's transaction
// (WithThreadResolved).
type ThreadChange struct {
	Thread Thread
	// Resolved is true for a resolve, false for a reopen.
	Resolved bool
	Actor    access.Principal
}

// WithThreadResolved hands every thread resolved or reopened to resolved,
// inside the write's transaction; an error rolls the write back.
func WithThreadResolved(resolved func(ctx context.Context, c ThreadChange) error) Option {
	return func(s *Store) { s.resolved = resolved }
}

// guestComments is the decision for a guest asking for comments.
var guestComments = access.Deny(i18n.M("server.comments.guest"))

// CommentDecision says whether p may read and write the comments of c's
// records: what reading their working copies and history needs. A data
// collection's records have none.
func (s *Store) CommentDecision(ctx context.Context, p access.Principal, collection string) access.Decision {
	c := s.reg.Collection(collection)
	if c == nil {
		return access.Deny(i18n.M("server.comments.guest"))
	}
	if p.Kind == access.Guest {
		return guestComments
	}
	if c.IsData() {
		// Data is not content to discuss (ADR 0050).
		return access.Deny(i18n.M("server.comments.data", "collection", c.PluralLabel()))
	}
	// A role that previews only its own records comments on those
	// (ADR 0043); allowComments checks the record.
	d, _, err := s.reach(ctx, p, historyAction(c), c.Name)
	if err != nil {
		return access.Deny(i18n.M("server.access.rolesUnreadable"))
	}
	return d
}

// MayComment reports whether p may read and write the comments of record
// id of collection now: the collection's comments, and this record when p
// reaches only its own records there (ADR 0043). The mention picker and
// the notifications of comments ask it of each person, so nobody is
// offered or told of a document they cannot open. A record that does not
// exist is not commented on.
func (s *Store) MayComment(ctx context.Context, p access.Principal, collection, id string) (bool, error) {
	c := s.reg.Collection(collection)
	if c == nil || p.Kind == access.Guest {
		return false, nil
	}
	if !s.CommentDecision(ctx, p, collection).Allowed || !looksLikeUUID(id) {
		return false, nil
	}
	_, rule, err := s.reach(ctx, p, historyAction(c), c.Name)
	if err != nil {
		return false, err
	}
	current, err := s.find(ctx, working(c), id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return rule.holds(current), nil
}

// allowComments returns the collection and the record's working copy when
// p may comment on it.
func (s *Store) allowComments(ctx context.Context, p access.Principal, collection, id string) (*pannierschema.Collection, Record, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, nil, ErrUnknownCollection
	}
	if d := s.CommentDecision(ctx, p, collection); !d.Allowed {
		return nil, nil, &DeniedError{Decision: d}
	}
	current, err := s.find(ctx, working(c), id)
	if err != nil {
		return nil, nil, err
	}
	if _, rule, err := s.reach(ctx, p, historyAction(c), c.Name); err != nil {
		return nil, nil, err
	} else if !rule.holds(current) {
		return nil, nil, ErrNotFound
	}
	return c, current, nil
}

// Threads returns a document's threads, the oldest first, each with its
// comments.
func (s *Store) Threads(ctx context.Context, p access.Principal, collection, id string, q ThreadsQuery) ([]Thread, error) {
	c, _, err := s.allowComments(ctx, p, collection, id)
	if err != nil {
		return nil, err
	}
	switch q.Status {
	case "", "open", "resolved":
	default:
		return nil, invalidField("status", i18n.M("server.comments.status"))
	}
	threads, err := threadsOf(ctx, c.Name, id)
	if err != nil {
		return nil, err
	}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return nil, err
	}
	out := []Thread{}
	for _, t := range threads {
		if (q.Status == "open" && !t.Open()) || (q.Status == "resolved" && t.Open()) {
			continue
		}
		if fv.hidesAnchor(t.Path) {
			// About a field the reader cannot see, with its quote: left
			// out like the field (ADR 0043).
			continue
		}
		if q.Path != "" && t.Path != q.Path && !strings.HasPrefix(t.Path, q.Path+".") {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// threadsOf reads a record's threads, oldest first.
func threadsOf(ctx context.Context, collection, id string) ([]Thread, error) {
	var rows []commentRow
	err := db.Table(CommentTable).WhereEq("subject", collection).WhereEq("subject_id", id).
		OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	var threads []Thread
	at := map[string]int{}
	for _, r := range rows {
		if r.ID == r.ThreadID {
			at[r.ID] = len(threads)
			threads = append(threads, r.thread())
		}
	}
	for _, r := range rows {
		if i, ok := at[r.ThreadID]; ok && r.ID != r.ThreadID {
			threads[i].Comments = append(threads[i].Comments, r.comment())
		}
	}
	return threads, nil
}

// threadOf reads one thread of a record, or ErrNotFound.
func threadOf(ctx context.Context, collection, id, threadID string) (Thread, error) {
	if !looksLikeUUID(threadID) {
		return Thread{}, ErrNotFound
	}
	var rows []commentRow
	err := db.Table(CommentTable).WhereEq("subject", collection).WhereEq("subject_id", id).WhereEq("thread_id", threadID).
		OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows)
	if err != nil {
		return Thread{}, err
	}
	var t Thread
	found := false
	for _, r := range rows {
		if r.ID == threadID {
			t, found = r.thread(), true
		}
	}
	if !found {
		return Thread{}, ErrNotFound
	}
	for _, r := range rows {
		if r.ID != threadID {
			t.Comments = append(t.Comments, r.comment())
		}
	}
	return t, nil
}

// commentOf reads one comment of a record, with its thread's ID.
func commentOf(ctx context.Context, collection, id, commentID string) (commentRow, error) {
	if !looksLikeUUID(commentID) {
		return commentRow{}, ErrNotFound
	}
	var r commentRow
	err := db.Table(CommentTable).WhereEq("subject", collection).WhereEq("subject_id", id).WhereEq("id", commentID).FirstInto(ctx, &r)
	if db.IsNotFound(err) {
		return commentRow{}, ErrNotFound
	}
	return r, err
}

// StartThread starts a thread on a record, about the whole record or about
// one of its fields.
func (s *Store) StartThread(ctx context.Context, p access.Principal, collection, id string, in CommentInput) (Thread, error) {
	c, current, err := s.allowComments(ctx, p, collection, id)
	if err != nil {
		return Thread{}, err
	}
	latest, _ := current[pannierschema.VersionKey].(int64)
	var errs i18n.Problems
	body := checkBody(in.Body, &errs)
	path := strings.TrimSpace(in.Path)
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return Thread{}, err
	}
	if path != "" && (!commentPathOf(c, path) || fv.hidesAnchor(path)) {
		errs.Add("path", i18n.M("server.comments.path", "path", path, "document", c.SingularLabel().InSentence()))
	}
	quote := strings.TrimSpace(in.Quote)
	switch {
	case quote != "" && path == "":
		errs.Add("quote", i18n.M("server.comments.quoteNeedsPath"))
	case utf8.RuneCountInString(quote) > MaxCommentQuote:
		errs.Add("quote", i18n.M("server.comments.quoteTooLong", "max", MaxCommentQuote))
	}
	v := in.Version
	if v == 0 {
		v = latest
	}
	if v < 1 || v > latest {
		errs.Add("version", i18n.M("server.comments.version", "document", c.SingularLabel().InSentence(), "latest", latest))
	}
	mentions := s.checkMentions(ctx, in.Mentions, &errs)
	if len(errs) > 0 {
		return Thread{}, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Thread, error) {
		if _, err := s.find(ctx, working(c), id); err != nil {
			return Thread{}, err
		}
		now := s.clock(ctx).UTC().Truncate(time.Microsecond)
		cid := uuid.Must(uuid.NewV7()).String()
		row := commentValues(p, c.Name, id, cid, cid, body, mentions, now)
		row["version"], row["path"], row["quote"] = v, nullString(path), nullString(quote)
		if err := db.Table(CommentTable).Insert(ctx, row); err != nil {
			return Thread{}, err
		}
		t, err := threadOf(ctx, c.Name, id, cid)
		if err != nil {
			return Thread{}, err
		}
		if _, err := version.Append(ctx, p, CommentTable, cid, version.Created, nil, commentSnapshot(t, t.Comments[0])); err != nil {
			return Thread{}, err
		}
		return t, s.tellCommented(ctx, CommentChange{Op: version.Created, Thread: t, Comment: t.Comments[0], Actor: p, Mentioned: mentions})
	})
}

// Reply adds a comment to a thread. Replying to a resolved thread opens it
// again.
func (s *Store) Reply(ctx context.Context, p access.Principal, collection, id, threadID string, in CommentInput) (Thread, error) {
	c, _, err := s.allowComments(ctx, p, collection, id)
	if err != nil {
		return Thread{}, err
	}
	var errs i18n.Problems
	body := checkBody(in.Body, &errs)
	if strings.TrimSpace(in.Path) != "" || strings.TrimSpace(in.Quote) != "" || in.Version != 0 {
		errs.Add("thread_id", i18n.M("server.comments.replyAnchor"))
	}
	mentions := s.checkMentions(ctx, in.Mentions, &errs)
	if len(errs) > 0 {
		return Thread{}, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Thread, error) {
		t, err := threadOf(ctx, c.Name, id, threadID)
		if err != nil {
			return Thread{}, err
		}
		now := s.clock(ctx).UTC().Truncate(time.Microsecond)
		if !t.Open() {
			if err := s.setResolved(ctx, p, t, false, now); err != nil {
				return Thread{}, err
			}
		}
		cid := uuid.Must(uuid.NewV7()).String()
		if err := db.Table(CommentTable).Insert(ctx, commentValues(p, c.Name, id, t.ID, cid, body, mentions, now)); err != nil {
			return Thread{}, err
		}
		if t, err = threadOf(ctx, c.Name, id, t.ID); err != nil {
			return Thread{}, err
		}
		reply := t.Comments[len(t.Comments)-1]
		for _, cm := range t.Comments {
			if cm.ID == cid {
				reply = cm
			}
		}
		if _, err := version.Append(ctx, p, CommentTable, cid, version.Created, nil, commentSnapshot(t, reply)); err != nil {
			return Thread{}, err
		}
		return t, s.tellCommented(ctx, CommentChange{Op: version.Created, Thread: t, Comment: reply, Actor: p, Mentioned: mentions})
	})
}

// EditComment changes the text of one of p's own comments.
func (s *Store) EditComment(ctx context.Context, p access.Principal, collection, id, commentID string, in CommentInput) (Thread, error) {
	c, _, err := s.allowComments(ctx, p, collection, id)
	if err != nil {
		return Thread{}, err
	}
	var errs i18n.Problems
	body := checkBody(in.Body, &errs)
	if strings.TrimSpace(in.Path) != "" || strings.TrimSpace(in.Quote) != "" || in.Version != 0 {
		errs.Add("path", i18n.M("server.comments.editAnchor"))
	}
	mentions := s.checkMentions(ctx, in.Mentions, &errs)
	if len(errs) > 0 {
		return Thread{}, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Thread, error) {
		row, err := commentOf(ctx, c.Name, id, commentID)
		if err != nil {
			return Thread{}, err
		}
		if !wrote(p, row) {
			return Thread{}, &DeniedError{Decision: access.Deny(i18n.M("server.comments.editNotYours"))}
		}
		before := row.comment()
		var changed []string
		if before.Body != body {
			changed = append(changed, "body")
		}
		if !sameMentions(before.Mentions, mentions) {
			changed = append(changed, "mentions")
		}
		if len(changed) == 0 {
			return threadOf(ctx, c.Name, id, row.ThreadID)
		}
		encoded, err := json.Marshal(mentions)
		if err != nil {
			return Thread{}, err
		}
		now := s.clock(ctx).UTC().Truncate(time.Microsecond)
		if _, err := db.Table(CommentTable).WhereEq("id", row.ID).Update(ctx, db.Values{
			"body": body, "mentions": string(encoded), "edited_at": now,
		}); err != nil {
			return Thread{}, err
		}
		t, err := threadOf(ctx, c.Name, id, row.ThreadID)
		if err != nil {
			return Thread{}, err
		}
		edited := findComment(t, row.ID)
		if _, err := version.Append(ctx, p, CommentTable, row.ID, version.Updated, changed, commentSnapshot(t, edited)); err != nil {
			return Thread{}, err
		}
		var added []Mention
		for _, m := range mentions {
			if !slices.ContainsFunc(before.Mentions, func(b Mention) bool { return b.ID == m.ID }) {
				added = append(added, m)
			}
		}
		return t, s.tellCommented(ctx, CommentChange{Op: version.Updated, Thread: t, Comment: edited, Actor: p, Mentioned: added})
	})
}

// DeleteComment deletes a comment. People delete their own; deleting
// someone else's needs update on the collection. Deleting a thread's first
// comment deletes the thread, replies included, which needs update too when
// others have replied.
func (s *Store) DeleteComment(ctx context.Context, p access.Principal, collection, id, commentID string) error {
	c, _, err := s.allowComments(ctx, p, collection, id)
	if err != nil {
		return err
	}
	document := c.SingularLabel().InSentence()
	return db.Transaction(ctx, func(ctx context.Context) error {
		row, err := commentOf(ctx, c.Name, id, commentID)
		if err != nil {
			return err
		}
		t, err := threadOf(ctx, c.Name, id, row.ThreadID)
		if err != nil {
			return err
		}
		doomed := []Comment{findComment(t, row.ID)}
		if row.ID == row.ThreadID {
			doomed = t.Comments
		}
		var others bool
		for _, cm := range doomed {
			if !wroteComment(p, cm) {
				others = true
			}
		}
		if others {
			if d := s.decide(ctx, p, access.Update, c.Name); !d.Allowed {
				key := "server.comments.deleteNotYours"
				if wrote(p, row) {
					key = "server.comments.deleteThreadReplies"
				}
				return &DeniedError{Decision: access.Deny(i18n.M(key, "document", document))}
			}
		}
		ids := make([]string, 0, len(doomed))
		for _, cm := range doomed {
			ids = append(ids, cm.ID)
		}
		if _, err := db.Table(CommentTable).WhereIn("id", ids).Delete(ctx); err != nil {
			return err
		}
		for _, cm := range doomed {
			if _, err := version.Append(ctx, p, CommentTable, cm.ID, version.Deleted, nil, commentSnapshot(t, cm)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ResolveThread marks a thread resolved, and ReopenThread opens it again.
// Doing either twice changes nothing.
func (s *Store) ResolveThread(ctx context.Context, p access.Principal, collection, id, threadID string) (Thread, error) {
	return s.resolve(ctx, p, collection, id, threadID, true)
}

// ReopenThread: see ResolveThread.
func (s *Store) ReopenThread(ctx context.Context, p access.Principal, collection, id, threadID string) (Thread, error) {
	return s.resolve(ctx, p, collection, id, threadID, false)
}

func (s *Store) resolve(ctx context.Context, p access.Principal, collection, id, threadID string, resolved bool) (Thread, error) {
	c, _, err := s.allowComments(ctx, p, collection, id)
	if err != nil {
		return Thread{}, err
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Thread, error) {
		t, err := threadOf(ctx, c.Name, id, threadID)
		if err != nil {
			return Thread{}, err
		}
		if t.Open() == !resolved {
			return t, nil
		}
		if err := s.setResolved(ctx, p, t, resolved, s.clock(ctx).UTC().Truncate(time.Microsecond)); err != nil {
			return Thread{}, err
		}
		return threadOf(ctx, c.Name, id, threadID)
	})
}

// setResolved resolves or reopens t and versions its first comment.
func (s *Store) setResolved(ctx context.Context, p access.Principal, t Thread, resolved bool, now time.Time) error {
	values := db.Values{"resolved_at": nil, "resolved_by_kind": nil, "resolved_by_id": nil, "resolved_by_name": nil}
	if resolved {
		values = db.Values{"resolved_at": now, "resolved_by_kind": string(p.Kind), "resolved_by_id": nullString(p.ID), "resolved_by_name": p.Name}
	}
	if _, err := db.Table(CommentTable).WhereEq("id", t.ID).Update(ctx, values); err != nil {
		return err
	}
	t, err := threadOf(ctx, t.Collection, t.RecordID, t.ID)
	if err != nil {
		return err
	}
	if _, err = version.Append(ctx, p, CommentTable, t.ID, version.Updated, []string{"resolved"}, commentSnapshot(t, t.Comments[0])); err != nil {
		return err
	}
	if s.resolved == nil {
		return nil
	}
	return s.resolved(ctx, ThreadChange{Thread: t, Resolved: resolved, Actor: p})
}

func (s *Store) tellCommented(ctx context.Context, change CommentChange) error {
	if s.commented == nil {
		return nil
	}
	return s.commented(ctx, change)
}

// commentValues is a new comment's row.
func commentValues(p access.Principal, collection, id, threadID, commentID, body string, mentions []Mention, now time.Time) db.Values {
	encoded, _ := json.Marshal(mentions)
	return db.Values{
		"id": commentID, "thread_id": threadID, "subject": collection, "subject_id": id,
		"version": nil, "path": nil, "quote": nil, "body": body, "mentions": string(encoded),
		"actor_kind": string(p.Kind), "actor_id": nullString(p.ID), "actor_name": p.Name, "created_at": now,
	}
}

// commentSnapshot is how a comment appears in its versions: the record and
// thread it belongs to, its anchor, its text and who it mentions.
func commentSnapshot(t Thread, cm Comment) map[string]any {
	names := make([]string, 0, len(cm.Mentions))
	ids := make([]string, 0, len(cm.Mentions))
	for _, m := range cm.Mentions {
		names, ids = append(names, m.Name), append(ids, m.ID)
	}
	out := map[string]any{
		"collection": t.Collection, "record_id": t.RecordID, "thread_id": t.ID, "body": cm.Body,
		"mentions": names, "mention_ids": ids, "author": cm.Author.Name,
	}
	if cm.ID == t.ID {
		out["path"], out["quote"], out["version"], out["resolved"] = t.Path, t.Quote, t.Version, !t.Open()
	}
	return out
}

// checkBody returns the trimmed body, adding its problems to errs.
func checkBody(body string, errs *i18n.Problems) string {
	body = strings.TrimSpace(body)
	switch {
	case body == "":
		errs.Add("body", i18n.M("server.comments.bodyRequired"))
	case utf8.RuneCountInString(body) > MaxCommentBody:
		errs.Add("body", i18n.M("server.comments.bodyTooLong", "max", MaxCommentBody))
	}
	return body
}

// checkMentions looks the mentioned users up, in order and without
// duplicates. A user who does not exist or is deactivated is a problem.
func (s *Store) checkMentions(ctx context.Context, ids []string, errs *i18n.Problems) []Mention {
	out := []Mention{}
	var seen []string
	for _, id := range ids {
		if !slices.Contains(seen, id) {
			seen = append(seen, id)
		}
	}
	if len(seen) > MaxMentions {
		errs.Add("mentions", i18n.M("server.comments.tooManyMentions", "max", MaxMentions))
		return out
	}
	for _, id := range seen {
		name, ok := s.mentionable(ctx, id)
		if !ok {
			errs.Add("mentions", i18n.M("server.comments.mentionUnknown"))
			return out
		}
		out = append(out, Mention{ID: id, Name: name})
	}
	return out
}

// mentionable returns the name of an active user, through the store's
// principal lookup (WithPrincipals). Without one, nobody can be
// mentioned.
func (s *Store) mentionable(ctx context.Context, id string) (string, bool) {
	if s.principals == nil || !looksLikeUUID(id) {
		return "", false
	}
	// Not found, deactivated, or any failure: not someone to mention.
	p, err := s.principals(ctx, access.User, id)
	if err != nil || p.Kind != access.User {
		return "", false
	}
	return p.Name, true
}

func sameMentions(a, b []Mention) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

func findComment(t Thread, id string) Comment {
	for _, cm := range t.Comments {
		if cm.ID == id {
			return cm
		}
	}
	return Comment{}
}

// wrote reports whether p wrote the comment of row.
func wrote(p access.Principal, row commentRow) bool { return wroteComment(p, row.comment()) }

func wroteComment(p access.Principal, cm Comment) bool {
	return p.Kind != access.System && p.Kind != access.Guest && p.ID != "" &&
		cm.Author.Kind == p.Kind && cm.Author.ID == p.ID
}

// commentPart is one part of a field path: a field's name or an item's
// _key.
var commentPart = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// commentPathOf reports whether path names a field of c: a top-level
// field, or a group's or blocks field's item by _key, optionally followed
// by one of its sub-fields, and so on inward.
func commentPathOf(c *pannierschema.Collection, path string) bool {
	if len(path) > maxCommentPath {
		return false
	}
	parts := strings.Split(path, ".")
	for _, p := range parts {
		if !commentPart.MatchString(p) {
			return false
		}
	}
	f := c.Field(parts[0])
	if f == nil {
		return false
	}
	fields := []*pannierschema.Field{f}
	for i := 1; i < len(parts); i += 2 {
		lists := slices.DeleteFunc(slices.Clone(fields), func(f *pannierschema.Field) bool { return !f.IsList() })
		if len(lists) == 0 {
			return false
		}
		if i+1 == len(parts) {
			return true // an item, by its key
		}
		var next []*pannierschema.Field
		for _, l := range lists {
			next = append(next, l.SubFields(parts[i+1])...)
		}
		if len(next) == 0 {
			return false
		}
		fields = next
	}
	return true
}
