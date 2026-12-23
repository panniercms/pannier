package store

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Publishing, scheduling and reverting a release (ADR 0031, section 3).

// lockItems locks the working rows of a release's items, in the order
// every write that locks several records uses (lockRecords). The caller
// holds the release's row already.
func (s *Store) lockItems(ctx context.Context, items []ReleaseItem) error {
	keys := make([]recordKey, len(items))
	for i, it := range items {
		keys[i] = recordKey{it.Collection, it.RecordID}
	}
	return s.lockRecords(ctx, keys)
}

// releaseBlockers lists what stands in the way of publishing a release
// now, for principal p: a record deleted, a conflict, a pinned version that
// does not validate or is not approved, a collection p may not publish.
// schedules adds, for scheduling, records with a publish schedule of their
// own.
func (s *Store) releaseBlockers(ctx context.Context, p access.Principal, rel Release, items []ReleaseItem, schedules bool) ([]ReleaseProblem, error) {
	out := []ReleaseProblem{}
	if len(items) == 0 {
		return append(out, releaseProblem("", "empty", i18n.M("server.releases.empty", "title", rel.Title))), nil
	}
	if err := s.itemStates(ctx, rel, items); err != nil {
		return nil, err
	}
	denied := map[string]bool{}
	for _, it := range items {
		key := it.key()
		c := s.reg.Collection(it.Collection)
		if c == nil || !c.Drafts || it.Missing {
			out = append(out, releaseProblem(key, "missing", i18n.M("server.releases.missing", "collection", it.Collection)))
			continue
		}
		title := s.reviewTitle(c, Record{c.TitleField: it.Title})
		if !denied[c.Name] {
			if d, _, err := s.reach(ctx, p, access.Publish, c.Name); err != nil {
				return nil, err
			} else if !d.Allowed {
				denied[c.Name] = true
				out = append(out, ReleaseProblem{Item: key, Code: "denied", Message: d.Reason, Text: d.Text})
				continue
			}
		} else {
			continue
		}
		current, err := s.find(ctx, working(c), it.RecordID)
		if err != nil {
			return nil, err
		}
		var refused *DeniedError
		if err := s.ownerCheck(ctx, p, access.Publish, c, current); errors.As(err, &refused) || errors.Is(err, ErrNotFound) {
			m := i18n.M("server.releases.mayNotPublish", "title", title)
			if refused != nil {
				out = append(out, ReleaseProblem{Item: key, Code: "denied", Message: refused.Decision.Reason, Text: refused.Decision.Text})
			} else {
				out = append(out, releaseProblem(key, "denied", m))
			}
			continue
		} else if err != nil {
			return nil, err
		}
		if it.Conflict {
			out = append(out, releaseProblem(key, "conflict", i18n.M("server.releases.conflict", "title", title)))
		}
		if schedules {
			own, err := schedulesOf(ctx, c.Name, []string{it.RecordID})
			if err != nil {
				return nil, err
			}
			for _, sc := range own[it.RecordID] {
				if sc.Action == SchedulePublish {
					out = append(out, releaseProblem(key, "scheduled", i18n.M("server.releases.ownSchedule", "title", title)))
				}
			}
		}
		if it.Action != ReleasePublish {
			continue
		}
		problem, err := s.pinnedProblem(ctx, p, c, it, current, title)
		if err != nil {
			return nil, err
		}
		if problem != nil {
			problem.Item = key
			out = append(out, *problem)
		}
	}
	return out, nil
}

// pinnedProblem checks the version an item pins as publishing it would:
// every rule, unique values against the other records, and the review
// workflow's gate. It returns nil when it may be published.
func (s *Store) pinnedProblem(ctx context.Context, p access.Principal, c *pannierschema.Collection, it ReleaseItem, current Record, title any) (*ReleaseProblem, error) {
	v, err := version.Get(ctx, c.Name, it.RecordID, it.Version)
	if errors.Is(err, version.ErrNotFound) {
		pr := releaseProblem("", "missing", i18n.M("server.releases.noVersion", "title", title, "version", it.Version))
		return &pr, nil
	}
	if err != nil {
		return nil, err
	}
	record, _, _, err := s.snapshotOf(c, v, nil, nil)
	if err != nil {
		return nil, err
	}
	for _, f := range c.Fields {
		if _, ok := record[f.Name]; !ok && f.RenamedFrom != "" {
			record[f.Name] = record[f.RenamedFrom]
		}
	}
	input, err := jsonInput(c, record)
	if err != nil {
		return nil, err
	}
	values, errs := c.Validate(input, pannierschema.Create, nil)
	if err := s.checkDatabase(ctx, c, values, it.RecordID, &errs); err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		problems := i18n.Sentences{}
		for _, pr := range errs {
			problems = append(problems, pr.Message)
		}
		pr := releaseProblem("", "invalid", i18n.M("server.releases.invalid", "title", title, "problems", problems))
		return &pr, nil
	}
	var refused *DeniedError
	if err := s.gate(ctx, p, c, it.RecordID, current, it.Version, ""); errors.As(err, &refused) {
		return &ReleaseProblem{Code: "approval", Message: refused.Decision.Reason, Text: refused.Decision.Text}, nil
	} else if err != nil {
		return nil, err
	}
	return nil, nil
}

// releaseWarnings lists what need not stop a release but is worth knowing:
// records its items link to that are neither published nor in it, which
// read as empty links once it is published (as ADR 0024 offers "publish
// both").
func (s *Store) releaseWarnings(ctx context.Context, p access.Principal, items []ReleaseItem) ([]ReleaseProblem, error) {
	out := []ReleaseProblem{}
	in := map[string]bool{}
	for _, it := range items {
		if it.Action == ReleasePublish {
			in[it.key()] = true
		}
	}
	for _, it := range items {
		if it.Action != ReleasePublish || it.Missing {
			continue
		}
		links, err := s.UnpublishedLinks(ctx, p, it.Collection, it.RecordID)
		var refused *DeniedError
		if errors.As(err, &refused) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			if in[l.Collection+"/"+l.ID] {
				continue
			}
			linked := l
			pr := releaseProblem(it.key(), "link", i18n.M("server.releases.unpublishedLink", "title", orDash(l.Title)))
			pr.Linked = &linked
			out = append(out, pr)
		}
	}
	return out, nil
}

// orDash is a record's title in a message, or a dash when it has none.
func orDash(v any) any {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return "—"
}

// allowRelease checks that p may publish, schedule or revert a release:
// update on access.Releases and publish on every collection it touches, so
// a release grants nothing a role does not already have.
func (s *Store) allowRelease(ctx context.Context, p access.Principal, items []ReleaseItem) error {
	if d := s.decide(ctx, p, access.Update, access.Releases); !d.Allowed {
		return &DeniedError{Decision: d}
	}
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it.Collection] || s.reg.Collection(it.Collection) == nil {
			continue
		}
		seen[it.Collection] = true
		if d, _, err := s.reach(ctx, p, access.Publish, it.Collection); err != nil {
			return err
		} else if !d.Allowed {
			return &DeniedError{Decision: d}
		}
	}
	return nil
}

// inRelease returns ctx for the writes of publishing or reverting a
// release: one changeset, whose row says the release did it, the
// release's ID on each record's hook event, and on each record's publish
// or unpublish version (ADR 0052), marked reverted for a revert.
func inRelease(ctx context.Context, id string, reverted bool) context.Context {
	o, _ := audit.OriginOf(ctx)
	o.Via, o.Release = audit.Release, id
	ctx = audit.WithOrigin(ctx, o)
	return withRelease(version.WithChangeset(ctx), id, reverted)
}

// PublishRelease publishes every item of a release in one transaction and
// one changeset: each publish item's pinned version is published, each
// unpublish item unpublished. All or nothing. revision is the release's
// revision the caller saw; a release changed since is refused with a
// ConflictError. A release with blockers (a conflict, a record deleted, a
// pinned version that does not validate or is not approved) is refused with
// a ReleaseBlockedError listing each. It needs update on access.Releases
// and publish on every collection the release touches. Hooks run per
// record with Event.Release set.
func (s *Store) PublishRelease(ctx context.Context, p access.Principal, id string, revision int64) (ReleaseDetail, error) {
	rel, err := findRelease(ctx, id)
	if err != nil {
		return ReleaseDetail{}, err
	}
	items, err := itemsOf(ctx, rel.ID)
	if err != nil {
		return ReleaseDetail{}, err
	}
	if err := s.allowRelease(ctx, p, items); err != nil {
		return ReleaseDetail{}, err
	}
	ctx = inRelease(ctx, rel.ID, false)
	err = db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, id, revision)
		if err != nil {
			return err
		}
		if rel.Status != ReleaseOpen && rel.Status != ReleaseReverted {
			return NewConflictError(i18n.M("server.releases.notOpen", "title", rel.Title))
		}
		return s.publishRelease(ctx, p, p, rel)
	})
	if err != nil {
		return ReleaseDetail{}, err
	}
	return s.Release(ctx, p, id)
}

// publishRelease publishes rel in the caller's transaction, as actor,
// checking what checker may do: the person who publishes, or for a
// scheduled release whoever scheduled it, while the system publishes.
func (s *Store) publishRelease(ctx context.Context, actor, checker access.Principal, rel Release) error {
	items, err := itemsOf(ctx, rel.ID)
	if err != nil {
		return err
	}
	// The items' rows before anything about them is read: the blockers, and
	// the published version each item will go back to on a revert, are
	// decided on the records as they are once locked.
	if err := s.lockItems(ctx, items); err != nil {
		return err
	}
	blockers, err := s.releaseBlockers(ctx, checker, rel, items, false)
	if err != nil {
		return err
	}
	if len(blockers) > 0 {
		return &ReleaseBlockedError{Problems: blockers}
	}
	for _, it := range items {
		c := s.reg.Collection(it.Collection)
		current, err := s.find(ctx, working(c), it.RecordID)
		if err != nil {
			return err
		}
		var previous any
		if pv, ok := current[PublishedVersionKey].(int64); ok {
			previous = pv
		}
		switch it.Action {
		case ReleasePublish:
			_, err = s.publish(ctx, actor, c, it.RecordID, PublishOptions{Version: it.Version})
		case ReleaseUnpublish:
			_, err = s.unpublish(ctx, actor, c, it.RecordID)
		}
		if err != nil {
			return err
		}
		if _, err := itemQuery(rel.ID, c.Name, it.RecordID).Update(ctx, db.Values{"previous": previous}); err != nil {
			return err
		}
	}
	now := s.clock(ctx).UTC().Truncate(time.Microsecond)
	changeset := version.ChangesetOf(ctx)
	if err := s.touchRelease(ctx, rel.ID, db.Values{
		"status": string(ReleasePublished), "published_at": now, "published_changeset_id": changeset,
		"reverted_changeset_id": nil, "publish_at": nil, "error": nil, "error_text": nil,
	}); err != nil {
		return err
	}
	if _, err := removeSchedules(ctx, ReleaseTable, rel.ID, ""); err != nil {
		return err
	}
	after, err := s.appendRelease(ctx, actor, rel.ID, version.Published, []string{"status"})
	if err != nil {
		return err
	}
	items, err = itemsOf(ctx, rel.ID)
	if err != nil {
		return err
	}
	return s.tellRelease(ctx, ReleaseChange{Kind: ReleaseChangePublished, Release: after, Items: items, Actor: actor, ChangesetID: changeset})
}

// ScheduleRelease sets when a release is published. The release must have
// no blockers now, and is checked again when it runs; until then its items
// cannot change, and none of its records may have a publish schedule of
// its own. at must lie in the future. It needs what PublishRelease needs.
func (s *Store) ScheduleRelease(ctx context.Context, p access.Principal, id string, at time.Time, revision int64) (ReleaseDetail, error) {
	rel, err := findRelease(ctx, id)
	if err != nil {
		return ReleaseDetail{}, err
	}
	items, err := itemsOf(ctx, rel.ID)
	if err != nil {
		return ReleaseDetail{}, err
	}
	if err := s.allowRelease(ctx, p, items); err != nil {
		return ReleaseDetail{}, err
	}
	now := s.clock(ctx)
	if !at.After(now) {
		return ReleaseDetail{}, invalidField("publish_at", i18n.M("server.schedule.publishPast"))
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, id, revision)
		if err != nil {
			return err
		}
		if rel.Status != ReleaseOpen && rel.Status != ReleaseReverted {
			return NewConflictError(i18n.M("server.releases.notOpen", "title", rel.Title))
		}
		items, err := itemsOf(ctx, rel.ID)
		if err != nil {
			return err
		}
		// The items' rows before their blockers and schedules are read,
		// so a schedule of an item's own set meanwhile is seen.
		if err := s.lockItems(ctx, items); err != nil {
			return err
		}
		blockers, err := s.releaseBlockers(ctx, p, rel, items, true)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			return &ReleaseBlockedError{Problems: blockers}
		}
		if _, err := removeSchedules(ctx, ReleaseTable, rel.ID, ""); err != nil {
			return err
		}
		// The schedule pins the revision the release will have, so a
		// change to it (only by unscheduling) is seen when it runs.
		if err := db.Table(ScheduleTable).Insert(ctx, db.Values{
			"id": uuid.Must(uuid.NewV7()).String(), "subject": ReleaseTable, "subject_id": rel.ID,
			"action": string(SchedulePublish), "version": rel.Revision + 1, "run_at": at.UTC(),
			"actor_kind": string(p.Kind), "actor_id": nullString(p.ID), "actor_name": p.Name,
			"actor_role": nullString(string(p.Role)), "created_at": now.UTC(),
		}); err != nil {
			return err
		}
		if err := s.touchRelease(ctx, rel.ID, db.Values{
			"status": string(ReleaseScheduled), "publish_at": at.UTC(), "error": nil, "error_text": nil,
		}); err != nil {
			return err
		}
		_, err = s.appendRelease(ctx, p, rel.ID, version.Updated, []string{"publish_at", "status"})
		return err
	})
	if err != nil {
		return ReleaseDetail{}, err
	}
	return s.Release(ctx, p, id)
}

// UnscheduleRelease cancels a release's schedule: it is open again. It
// needs update on access.Releases. Unscheduling a release that is not
// scheduled does nothing.
func (s *Store) UnscheduleRelease(ctx context.Context, p access.Principal, id string) (ReleaseDetail, error) {
	if d := s.decide(ctx, p, access.Update, access.Releases); !d.Allowed {
		return ReleaseDetail{}, &DeniedError{Decision: d}
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, id, 0)
		if err != nil {
			return err
		}
		if rel.Status != ReleaseScheduled {
			return nil
		}
		if _, err := removeSchedules(ctx, ReleaseTable, rel.ID, ""); err != nil {
			return err
		}
		if err := s.touchRelease(ctx, rel.ID, db.Values{"status": string(ReleaseOpen), "publish_at": nil}); err != nil {
			return err
		}
		_, err = s.appendRelease(ctx, p, rel.ID, version.Updated, []string{"publish_at", "status"})
		return err
	})
	if err != nil {
		return ReleaseDetail{}, err
	}
	return s.Release(ctx, p, id)
}

// scheduledReleaseOf returns the title of a scheduled release that holds
// the record, or "" when none does: such a record cannot have a publish
// schedule of its own.
func scheduledReleaseOf(ctx context.Context, collection, id string) (string, error) {
	if !releasesReady(ctx) {
		return "", nil
	}
	titles, err := db.Table(ReleaseTable).
		Join(ReleaseItemTable, ReleaseItemTable+".release_id", "=", ReleaseTable+".id").
		WhereEq(ReleaseItemTable+".subject", collection).WhereEq(ReleaseItemTable+".subject_id", id).
		WhereEq(ReleaseTable+".status", string(ReleaseScheduled)).
		Limit(1).Pluck[string](ctx, ReleaseTable+".title")
	if err != nil || len(titles) == 0 {
		return "", err
	}
	return titles[0], nil
}

// runReleaseSchedule publishes a scheduled release that is due, as the
// system named after whoever scheduled it, after checking that they may
// still publish every collection in it. It returns why it failed, or the
// zero Message.
func (s *Store) runReleaseSchedule(ctx context.Context, sc Schedule) (i18n.Message, error) {
	author, err := s.scheduleAuthor(ctx, sc)
	switch {
	case errors.Is(err, ErrNotFound):
		return s.failRelease(ctx, sc, i18n.M("server.schedule.failed.authorGone", "name", sc.ActorName))
	case errors.Is(err, ErrDeactivated):
		return s.failRelease(ctx, sc, i18n.M("server.schedule.failed.authorDeactivated", "name", sc.ActorName))
	}
	var refused *DeniedError
	if errors.As(err, &refused) {
		return s.failRelease(ctx, sc, i18n.M("server.schedule.failed.mayNotPublish", "name", sc.ActorName, "reason", decisionText(refused.Decision)))
	}
	if err != nil {
		return i18n.Message{}, err
	}
	items, err := itemsOf(ctx, sc.RecordID)
	if err != nil {
		return i18n.Message{}, err
	}
	if err := s.allowRelease(ctx, author, items); errors.As(err, &refused) {
		return s.failRelease(ctx, sc, i18n.M("server.schedule.failed.mayNotPublish", "name", sc.ActorName, "reason", decisionText(refused.Decision)))
	} else if err != nil {
		return i18n.Message{}, err
	}
	system := access.SystemPrincipal("Schedule set by " + sc.ActorName)
	ctx = inRelease(ctx, sc.RecordID, false)
	err = db.Transaction(ctx, func(ctx context.Context) error {
		// The release's row before its schedule, as ScheduleRelease and
		// UnscheduleRelease lock them (docs/hooks.md, "Locks").
		rel, lockErr := lockRelease(ctx, sc.RecordID, 0)
		if lockErr != nil && !errors.Is(lockErr, ErrNotFound) {
			return lockErr
		}
		n, err := db.Table(ScheduleTable).WhereEq("id", sc.id).Delete(ctx)
		if err != nil || n == 0 {
			return err // Carried out by another run already, or unscheduled.
		}
		if lockErr != nil {
			return lockErr
		}
		if rel.Status != ReleaseScheduled {
			return nil
		}
		return s.publishRelease(ctx, system, author, rel)
	})
	if err == nil {
		return i18n.Message{}, nil
	}
	var blocked *ReleaseBlockedError
	if errors.As(err, &blocked) {
		problems := i18n.Sentences{}
		for _, pr := range blocked.Problems {
			if pr.Text.IsZero() {
				problems = append(problems, i18n.M("server.schedule.failed.asWritten", "reason", pr.Message))
			} else {
				problems = append(problems, pr.Text)
			}
		}
		return s.failRelease(ctx, sc, i18n.M("server.releases.failed", "problems", problems))
	}
	for _, it := range items {
		if c := s.reg.Collection(it.Collection); c != nil {
			if reason := failureReason(c, err); !reason.IsZero() {
				return s.failRelease(ctx, sc, reason)
			}
			break
		}
	}
	return i18n.Message{}, err
}

// failRelease returns a scheduled release to open with the reason its
// schedule failed, and returns the reason.
func (s *Store) failRelease(ctx context.Context, sc Schedule, reason i18n.Message) (i18n.Message, error) {
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// The release's row before its schedule (docs/hooks.md, "Locks").
		rel, err := lockRelease(ctx, sc.RecordID, 0)
		gone := errors.Is(err, ErrNotFound)
		if err != nil && !gone {
			return err
		}
		if _, err := db.Table(ScheduleTable).WhereEq("id", sc.id).Delete(ctx); err != nil || gone {
			return err // A release that is gone has only its schedule to drop.
		}
		text, err := i18n.Encode(reason)
		if err != nil {
			return err
		}
		if err := s.touchRelease(ctx, rel.ID, db.Values{
			"status": string(ReleaseOpen), "publish_at": nil, "error": i18n.English(reason), "error_text": string(text),
		}); err != nil {
			return err
		}
		system := access.SystemPrincipal("Schedule set by " + sc.ActorName)
		after, err := s.appendRelease(ctx, system, rel.ID, version.Updated, []string{"error", "publish_at", "status"})
		if err != nil {
			return err
		}
		after.Text = reason
		// The system tells of it, named after whoever scheduled it, as for
		// a record's failed schedule: they hear of it too.
		return s.tellRelease(ctx, ReleaseChange{Kind: ReleaseChangeFailed, Release: after, Actor: system})
	})
	return reason, err
}

// RevertResult is what RevertRelease did.
type RevertResult struct {
	Release ReleaseDetail `json:"release"`
	// Skipped lists the items left alone ("collection/id"): their published
	// state changed after the release published them, and they were not
	// chosen, or their record was deleted.
	Skipped []string `json:"skipped"`
}

// RevertRelease undoes a published release in one changeset: each item's
// record gets back the published state the release replaced (the content
// published before, or unpublished when it was not published). Items whose
// published state changed after the release are left alone unless named in
// include ("collection/id"). A previous version that no longer validates is
// refused with the reason, and nothing is reverted. The release becomes
// reverted, and may be changed and published again. It needs what
// PublishRelease needs.
func (s *Store) RevertRelease(ctx context.Context, p access.Principal, id string, revision int64, include []string) (RevertResult, error) {
	rel, err := findRelease(ctx, id)
	if err != nil {
		return RevertResult{}, err
	}
	items, err := itemsOf(ctx, rel.ID)
	if err != nil {
		return RevertResult{}, err
	}
	if err := s.allowRelease(ctx, p, items); err != nil {
		return RevertResult{}, err
	}
	skipped := []string{}
	ctx = inRelease(ctx, rel.ID, true)
	err = db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, id, revision)
		if err != nil {
			return err
		}
		if rel.Status != ReleasePublished {
			return NewConflictError(i18n.M("server.releases.notPublished", "title", rel.Title))
		}
		items, err := itemsOf(ctx, rel.ID)
		if err != nil {
			return err
		}
		// The items' rows before what changed since the release is read:
		// a publish that commits meanwhile is seen, not overwritten.
		if err := s.lockItems(ctx, items); err != nil {
			return err
		}
		if err := s.itemStates(ctx, rel, items); err != nil {
			return err
		}
		chosen := map[string]bool{}
		for _, key := range include {
			chosen[key] = true
		}
		for _, it := range items {
			c := s.reg.Collection(it.Collection)
			if c == nil || !c.Drafts || it.Missing || (it.ChangedSincePublished && !chosen[it.key()]) {
				skipped = append(skipped, it.key())
				continue
			}
			if it.Previous == nil {
				_, err = s.unpublish(ctx, p, c, it.RecordID)
			} else {
				_, err = s.publish(ctx, p, c, it.RecordID, PublishOptions{Version: *it.Previous})
			}
			if err != nil {
				return err
			}
		}
		// What is published now is what the release starts from if it is
		// published again, so that is not a conflict.
		byCollection := map[string][]string{}
		for _, it := range items {
			byCollection[it.Collection] = append(byCollection[it.Collection], it.RecordID)
		}
		for _, name := range slices.Sorted(maps.Keys(byCollection)) {
			live, err := latestPublishes(ctx, name, byCollection[name])
			if err != nil {
				return err
			}
			for _, rid := range byCollection[name] {
				if _, err := itemQuery(rel.ID, name, rid).Update(ctx, db.Values{"base": live[rid]}); err != nil {
					return err
				}
			}
		}
		changeset := version.ChangesetOf(ctx)
		if err := s.touchRelease(ctx, rel.ID, db.Values{"status": string(ReleaseReverted), "reverted_changeset_id": changeset}); err != nil {
			return err
		}
		after, err := s.appendRelease(ctx, p, rel.ID, version.Updated, []string{"status"})
		if err != nil {
			return err
		}
		items, err = itemsOf(ctx, rel.ID)
		if err != nil {
			return err
		}
		return s.tellRelease(ctx, ReleaseChange{Kind: ReleaseChangeReverted, Release: after, Items: items, Actor: p, ChangesetID: changeset})
	})
	if err != nil {
		return RevertResult{}, err
	}
	detail, err := s.Release(ctx, p, id)
	return RevertResult{Release: detail, Skipped: skipped}, err
}
