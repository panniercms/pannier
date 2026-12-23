package pannier

import (
	"context"
	"time"

	"github.com/panniercms/pannier/internal/store"
)

// Releases through the local API (ADR 0031, section 3). The site reader has
// none of these: releases are about working copies. To read the site
// through a release, pass store.ReadOptions.Release (or
// store.ListOptions.Release) with an actor that may read releases and
// preview the collections.

// ReleaseService reads and changes releases as its Content's actor, who
// needs the access.Releases permissions the store asks for, and publish on
// every collection to publish, schedule or revert one.
type ReleaseService struct{ c *Content }

// Releases returns the releases.
func (c *Content) Releases() *ReleaseService { return &ReleaseService{c: c} }

// List returns the releases, the most recently changed first.
func (r *ReleaseService) List(ctx context.Context, q store.ReleasesQuery) ([]store.Release, error) {
	if err := r.c.canRead(true); err != nil {
		return nil, err
	}
	return r.c.g.store.Releases(ctx, r.c.p, q)
}

// Get returns one release with its documents, blockers and warnings.
func (r *ReleaseService) Get(ctx context.Context, id string) (store.ReleaseDetail, error) {
	if err := r.c.canRead(true); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.Release(ctx, r.c.p, id)
}

// Of returns the releases that hold a record.
func (r *ReleaseService) Of(ctx context.Context, collection, id string) ([]store.ReleaseDetail, error) {
	if err := r.c.canRead(true); err != nil {
		return nil, err
	}
	return r.c.g.store.ReleasesOf(ctx, r.c.p, collection, id)
}

// Create makes an open release.
func (r *ReleaseService) Create(ctx context.Context, in store.ReleaseInput) (store.Release, error) {
	if err := r.c.canWrite(); err != nil {
		return store.Release{}, err
	}
	return r.c.g.store.CreateRelease(r.c.origin(ctx), r.c.p, in)
}

// Update changes a release's title and description.
func (r *ReleaseService) Update(ctx context.Context, id string, in store.ReleaseInput) (store.Release, error) {
	if err := r.c.canWrite(); err != nil {
		return store.Release{}, err
	}
	return r.c.g.store.UpdateRelease(r.c.origin(ctx), r.c.p, id, in)
}

// Delete deletes a release; what it published stays.
func (r *ReleaseService) Delete(ctx context.Context, id string) error {
	if err := r.c.canWrite(); err != nil {
		return err
	}
	return r.c.g.store.DeleteRelease(r.c.origin(ctx), r.c.p, id)
}

// Add adds a record to a release, or changes what the release does to it.
func (r *ReleaseService) Add(ctx context.Context, id string, in store.ReleaseItemInput) (store.ReleaseDetail, error) {
	if err := r.c.canWrite(); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.AddToRelease(r.c.origin(ctx), r.c.p, id, in)
}

// UpdateItem brings a document of a release up to date, which resolves a
// conflict.
func (r *ReleaseService) UpdateItem(ctx context.Context, id, collection, record string, how store.ReleaseResolve, revision int64) (store.ReleaseDetail, error) {
	if err := r.c.canWrite(); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.UpdateReleaseItem(r.c.origin(ctx), r.c.p, id, collection, record, how, revision)
}

// Remove takes a record out of a release.
func (r *ReleaseService) Remove(ctx context.Context, id, collection, record string, revision int64) (store.ReleaseDetail, error) {
	if err := r.c.canWrite(); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.RemoveFromRelease(r.c.origin(ctx), r.c.p, id, collection, record, revision)
}

// Publish publishes a release as a whole, in one transaction and one
// changeset.
func (r *ReleaseService) Publish(ctx context.Context, id string, revision int64) (store.ReleaseDetail, error) {
	if err := r.c.canWrite(); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.PublishRelease(r.c.origin(ctx), r.c.p, id, revision)
}

// Schedule sets when a release is published.
func (r *ReleaseService) Schedule(ctx context.Context, id string, at time.Time, revision int64) (store.ReleaseDetail, error) {
	if err := r.c.canWrite(); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.ScheduleRelease(r.c.origin(ctx), r.c.p, id, at, revision)
}

// Unschedule cancels a release's schedule.
func (r *ReleaseService) Unschedule(ctx context.Context, id string) (store.ReleaseDetail, error) {
	if err := r.c.canWrite(); err != nil {
		return store.ReleaseDetail{}, err
	}
	return r.c.g.store.UnscheduleRelease(r.c.origin(ctx), r.c.p, id)
}

// Revert undoes a published release; include names ("collection/id") the
// documents changed since that are reverted all the same.
func (r *ReleaseService) Revert(ctx context.Context, id string, revision int64, include []string) (store.RevertResult, error) {
	if err := r.c.canWrite(); err != nil {
		return store.RevertResult{}, err
	}
	return r.c.g.store.RevertRelease(r.c.origin(ctx), r.c.p, id, revision, include)
}
