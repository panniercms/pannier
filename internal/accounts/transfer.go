package accounts

import (
	"context"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
)

// TransferRecords gives every record the user with ID from owns to the
// user with ID to, or to nobody when to is empty (ADR 0043): when they
// leave, or before they are deleted. Records of collections the actor may
// not update all of stay where they are, and are counted. It records one
// audit event, records.transferred, with the new owner's name (to_name);
// each record moved also gets a version
// whose only change is _owner.
func TransferRecords(ctx context.Context, s *store.Store, actor access.Principal, from, to string) (store.Transfer, error) {
	var out store.Transfer
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		if out, err = s.TransferRecords(ctx, actor, from, to); err != nil {
			return err
		}
		if out.Total() == 0 && len(out.Left) == 0 {
			return nil
		}
		data := map[string]any{"to": to, "count": out.Total(), "moved": out.Moved, "left": out.Left}
		if u, err := FindUser(ctx, from); err == nil {
			data["title"] = u.Name
		}
		// The new owner by name, as Activity says it.
		if to != "" {
			if u, err := FindUser(ctx, to); err == nil {
				data["to_name"] = u.Name
			}
		}
		_, err = audit.Record(ctx, audit.Event{
			Event: audit.RecordsTransferred, Subject: User{}.TableName(), SubjectID: from, Data: data,
		}.Actor(actor))
		return err
	})
	return out, err
}
