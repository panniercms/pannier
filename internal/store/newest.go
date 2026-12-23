package store

import (
	"context"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Newest returns the newest version number of a record that p may see, and
// that of its newest save (create or update), which is the version its
// working copy holds. The admin's presence heartbeat (ADR 0028) asks for
// them, so an editor learns of someone else's save before saving itself.
//
// They follow the rules of history and reads: in a collection with drafts,
// a user who may not preview sees the published copy, so both numbers are
// that copy's version, and a record never published is ErrNotFound.
func (s *Store) Newest(ctx context.Context, p access.Principal, collection, id string) (latest, saved int64, err error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return 0, 0, ErrUnknownCollection
	}
	if p.Kind != access.Guest && s.decide(ctx, p, historyAction(c), c.Name).Allowed {
		latest, saved, err = version.Newest(ctx, c.Name, id)
		if err == nil && latest == 0 {
			err = ErrNotFound
		}
		return latest, saved, err
	}
	record, err := s.Get(ctx, p, c.Name, id)
	if err != nil {
		return 0, 0, err
	}
	n, _ := record[schema.VersionKey].(int64)
	return n, n, nil
}
