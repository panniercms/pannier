package store

import (
	"context"
	"errors"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Webhooks read as a role through the view (ADR 0045, section 3): a
// webhook's message is created only when its role may read the record now,
// and its record is the version's snapshot, as it was at that version,
// with what the role may not read left out, exactly as the REST API would
// leave it out.

// WebhookView is what a role may see of one version of a record or media
// item, for a webhook's message.
type WebhookView struct {
	// Record is the snapshot as the REST API's single-record response
	// gives it to the role, every locale under _locales, relations as IDs.
	Record Record
	// Visible reports whether the role sees a field, by name; a localized
	// field's "title.de" is judged by "title".
	Visible func(field string) bool
}

// ErrWebhookDenied is a role that may not read what an event is about:
// no message is created.
var ErrWebhookDenied = errors.New("store: the webhook's role may not read this")

// ViewForWebhook returns version n of a record of collection (or of the
// media library, access.Media) as p may read it. draft reads a working
// copy, which needs preview in a collection with drafts; otherwise the
// snapshot is read as a published copy, with read. A grant on own records
// only reaches nothing: a webhook owns nothing. It is ErrWebhookDenied when
// p may not read it, and ErrNotFound when the version does not exist.
func (s *Store) ViewForWebhook(ctx context.Context, p access.Principal, collection, id string, n int64, draft bool) (WebhookView, error) {
	if collection == access.Media {
		return s.mediaForWebhook(ctx, p, id, n)
	}
	c := s.reg.Collection(collection)
	if c == nil {
		return WebhookView{}, ErrUnknownCollection
	}
	dec := s.decisions(p, draft && c.Drafts)
	fv, err := dec.allowRead(ctx, collection)
	var denied *DeniedError
	if errors.As(err, &denied) {
		return WebhookView{}, ErrWebhookDenied
	}
	if err != nil {
		return WebhookView{}, err
	}
	// An own grant reaches nothing here: a webhook owns nothing. An
	// application's record rule (ADR 0043) is checked on the version.
	rule := dec.rules[collection]
	if rule != nil && rule.rule != nil {
		return WebhookView{}, ErrWebhookDenied
	}
	view := WebhookView{Visible: func(field string) bool {
		name, _, _ := strings.Cut(field, ".")
		f := c.Field(name)
		return f == nil || fv.usable(f)
	}}
	if n <= 0 {
		return view, nil
	}
	v, err := version.Get(ctx, c.Name, id, n)
	var record Record
	var side map[string]Record
	if err == nil && v.Snapshot == nil {
		// A version that keeps changes only (ADR 0050) has no values: the
		// message carries the record as it is now, or only its ID once it
		// is deleted.
		record, side, err = s.currentForWebhook(ctx, c, id, v)
		if err != nil {
			return WebhookView{}, err
		}
		if !rule.appHolds(record) {
			return WebhookView{}, ErrWebhookDenied
		}
		fv.omit(record)
		for _, row := range side {
			fv.omit(row)
		}
	} else {
		if err == nil && !rule.appHolds(withID(v.Snapshot, id)) {
			return WebhookView{}, ErrWebhookDenied
		}
		record, side, _, err = s.snapshotOf(c, v, err, fv)
		if err != nil {
			return WebhookView{}, err
		}
	}
	if c.IsLocalized() {
		all, err := s.viewOf(pannierschema.AllLocales, true)
		if err != nil {
			return WebhookView{}, err
		}
		record = s.viewRecord(c, record, side, all)
	}
	if err := s.withImageFiles(ctx, c, []Record{record}); err != nil {
		return WebhookView{}, err
	}
	view.Record = record
	return view, nil
}

// currentForWebhook returns the record a webhook's message about version
// v carries when v keeps changes only: the working copy as it is now, or
// only the ID for a delete or a record deleted since.
func (s *Store) currentForWebhook(ctx context.Context, c *pannierschema.Collection, id string, v version.Version) (Record, map[string]Record, error) {
	gone := func() (Record, map[string]Record, error) { return Record{"id": id}, nil, nil }
	if v.Op == version.Deleted {
		return gone()
	}
	if !c.IsLocalized() {
		record, err := s.find(ctx, working(c), id)
		if errors.Is(err, ErrNotFound) {
			return gone()
		}
		return record, nil, err
	}
	record, rows, err := s.findAll(ctx, working(c), id)
	if errors.Is(err, ErrNotFound) {
		return gone()
	}
	return record, rows, err
}

// mediaForWebhook is ViewForWebhook for the media library.
func (s *Store) mediaForWebhook(ctx context.Context, p access.Principal, id string, n int64) (WebhookView, error) {
	hide, err := s.readMedia(ctx, p)
	var denied *DeniedError
	if errors.As(err, &denied) {
		return WebhookView{}, ErrWebhookDenied
	}
	if err != nil {
		return WebhookView{}, err
	}
	view := WebhookView{Visible: func(field string) bool {
		if !hide {
			return true
		}
		for _, key := range pannierschema.AuthorKeys {
			if key == field {
				return false
			}
		}
		return true
	}}
	if n <= 0 {
		return view, nil
	}
	v, err := version.Get(ctx, access.Media, id, n)
	if errors.Is(err, version.ErrNotFound) {
		return WebhookView{}, ErrNotFound
	}
	if err != nil {
		return WebhookView{}, err
	}
	record := fromSnapshot(v.Snapshot)
	if hide {
		for _, key := range pannierschema.AuthorKeys {
			delete(record, key)
		}
	}
	view.Record = record
	return view, nil
}

// LatestPublish returns the number of the record's newest publish version
// when it is newer than its newest unpublish, or 0: whether a deleted
// record of a collection with drafts was on the site, and which snapshot
// is its published copy.
func (s *Store) LatestPublish(ctx context.Context, collection, id string) (int64, error) {
	versions, err := version.List(ctx, collection, id)
	if err != nil {
		return 0, err
	}
	for _, v := range versions {
		switch v.Op {
		case version.Published:
			return v.Number, nil
		case version.Unpublished:
			return 0, nil
		}
	}
	return 0, nil
}

// DiscussionForWebhook returns nil when p may read the reviews and
// comments of a record of collection through the API, and, for a comment
// thread about a field (path, see Thread.Path), that field: what a review
// or comment event needs before a webhook reading as p hears of it (ADR
// 0043). It needs what reading the record's history needs (preview in a
// collection with drafts, read otherwise), no own-record rule, and never a
// guest. It is ErrWebhookDenied otherwise.
func (s *Store) DiscussionForWebhook(ctx context.Context, p access.Principal, collection, id, path string) error {
	if p.Kind == access.Guest {
		return ErrWebhookDenied
	}
	c := s.reg.Collection(collection)
	if c == nil {
		return ErrWebhookDenied
	}
	if _, err := s.ViewForWebhook(ctx, p, collection, id, 0, true); err != nil {
		return err
	}
	if path == "" {
		return nil
	}
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return err
	}
	if fv.hidesAnchor(path) {
		return ErrWebhookDenied
	}
	return nil
}
