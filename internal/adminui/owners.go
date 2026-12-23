package adminui

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Who owns records, on Users (ADR 0043, section 2): deactivating keeps a
// user's records theirs; "Transfer records…" gives them to someone else or
// to nobody; deleting a user asks which, never silently.

// ownedRecords lists what the user with this ID owns, by collection, for
// the user's menu and the dialogs: name, label and count.
func (h *Handlers) ownedRecords(r *web.Request, userID string) ([]map[string]any, error) {
	counts, err := h.Store.OwnedRecords(r, userID)
	if err != nil {
		return nil, err
	}
	lb := h.labels(r)
	out := []map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		c := h.Store.Registry().Collection(name)
		out = append(out, map[string]any{"name": name, "label": lb.plural(c), "count": counts[name]})
	}
	return out, nil
}

// transferInput is the Transfer records dialog, and the choice the delete
// dialog makes: the user to give the records to, or "" for nobody.
type transferInput struct {
	To string `json:"to"`
}

// transferRecords gives every record a user owns to someone else, or to
// nobody. It needs what changing the user needs (@users update and a role
// that covers theirs); each collection's records move only when the
// actor may update all of them.
func (h *Handlers) transferRecords(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[transferInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	if in.To == u.ID {
		return h.fail(r, store.Invalid("to", h.text(r, i18n.M("server.users.transferSelf"))))
	}
	out, err := accounts.TransferRecords(r, h.Store, principal(r), u.ID, in.To)
	if err != nil {
		return h.fail(r, err)
	}
	h.flashTransfer(r, u, in.To, out)
	return web.Back()
}

// flashTransfer says what a transfer did, and what it left.
func (h *Handlers) flashTransfer(r *web.Request, u accounts.User, to string, out store.Transfer) {
	who := h.text(r, i18n.M("server.users.nobody"))
	if to != "" {
		if next, err := accounts.FindUser(r, to); err == nil {
			who = next.Name
		}
	}
	m := i18n.M("server.users.transferred", "count", out.Total(), "user", u.Name, "to", who)
	left := 0
	for _, n := range out.Left {
		left += n
	}
	if left > 0 {
		m = i18n.M("server.users.transferredSome", "count", out.Total(), "user", u.Name, "to", who, "left", left)
	}
	h.flash(r, m)
}

// deleteChoice is what the delete dialog chose for the user's records
// (ADR 0043): Records "transfer" to To, or "none" for nobody. A user who
// owns records is not deleted without a choice.
type deleteChoice struct {
	Records string `json:"records"`
	To      string `json:"to"`
}

// readDeleteChoice reads the delete dialog's choice, and checks it when
// the user owns records: ok is false when there is nothing to settle.
func (h *Handlers) readDeleteChoice(r *web.Request, u accounts.User) (deleteChoice, bool, error) {
	var choice deleteChoice
	if r.ContentLength > 0 {
		var err error
		if choice, err = jsonbody.Decode[deleteChoice](r); err != nil {
			return choice, false, err
		}
	}
	owned, err := h.Store.OwnedRecords(r, u.ID)
	if err != nil || len(owned) == 0 {
		return choice, false, err
	}
	switch choice.Records {
	case "transfer":
		if choice.To == "" || choice.To == u.ID {
			return choice, false, store.Invalid("to", h.text(r, i18n.M("server.users.transferTo")))
		}
	case "none":
		choice.To = ""
	default:
		return choice, false, store.Invalid("records", h.text(r, i18n.M("server.users.recordsChoice", "user", u.Name)))
	}
	return choice, true, nil
}

// deleteWithRecords deletes a user, giving the records they own where the
// dialog chose first, in one transaction.
func (h *Handlers) deleteWithRecords(r *web.Request, u accounts.User) error {
	choice, settle, err := h.readDeleteChoice(r, u)
	if err != nil {
		return err
	}
	return db.Transaction(r, func(ctx context.Context) error {
		if settle {
			if _, err := accounts.TransferRecords(ctx, h.Store, principal(r), u.ID, choice.To); err != nil {
				return err
			}
		}
		return accounts.DeleteUser(ctx, principal(r), u.ID)
	})
}

// ownerOptions lists the active people records can be given to, for the
// dialogs: id and name.
func ownerOptions(r *web.Request, except string) ([]map[string]any, error) {
	list, err := accounts.ListUsersWith(r, accounts.StatusActive)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, u := range list {
		if u.ID != except && !u.IsService() {
			out = append(out, map[string]any{"id": u.ID, "name": u.Name})
		}
	}
	return out, nil
}

// canRecord is can for one record (ADR 0043): an action a role holds only
// for its own records is refused, with the owner's name, on someone else's.
func (h *Handlers) canRecord(r *web.Request, c *schema.Collection, record store.Record, out map[string]any) (map[string]any, error) {
	actions := []access.Action{access.Update, access.Delete}
	if c.Drafts {
		actions = append(actions, access.Publish, access.Preview)
	}
	for _, a := range actions {
		d, err := h.Store.CanRecord(r, principal(r), a, c.Name, record)
		if err != nil {
			return nil, err
		}
		out[string(a)] = h.decision(r, d)
	}
	return out, nil
}

// withoutDrafts is can for someone else's record of a collection whose
// drafts the role reads for its own records only (ADR 0043): the editor
// shows the published copy, read-only, and says why.
func (h *Handlers) withoutDrafts(r *web.Request, c *schema.Collection, id string) (map[string]any, error) {
	out := h.can(r, c)
	working, err := h.Store.Get(r, access.SystemPrincipal("Admin"), c.Name, id, store.ReadOptions{Draft: true, Fields: []string{"id", schema.OwnerKey}})
	if errors.Is(err, store.ErrNotFound) {
		return out, nil // Gone: the page's own read says so.
	} else if err != nil {
		return nil, err
	}
	d, err := h.Store.CanRecord(r, principal(r), access.Preview, c.Name, working)
	if err != nil {
		return nil, err
	}
	out[string(access.Preview)] = h.decision(r, d)
	return out, nil
}

// ownersUsed reports whether who owns a record of c means something, so
// the admin shows its owner controls (the Owner row of the details rail
// and the table's Mine): when a role reaches some of its records only as
// their owner (an own grant, ADR 0043), or when it has drafts, which My
// drafts lists by owner. A single's one record belongs to nobody, and a
// data collection such as bookings has no owners to show until a role is
// given its own records. The store keeps every record's owner either way,
// so giving a role an own grant later shows them as they were.
func (h *Handlers) ownersUsed(r *web.Request, c *schema.Collection) (bool, error) {
	if c.Single {
		return false, nil
	}
	if c.Drafts {
		return true, nil
	}
	policy, err := accounts.LoadPolicy(r)
	if err != nil {
		return false, err
	}
	return policy.OwnGranted(c.Name), nil
}

// ownerProps is the record's owner for the details rail (ADR 0043): who,
// and whether the editor may give the record to someone else, which needs
// update on every record, with whom to. It is nil where owners mean
// nothing (ownersUsed).
func (h *Handlers) ownerProps(r *web.Request, c *schema.Collection, record store.Record) (map[string]any, error) {
	if _, shown := record[schema.OwnerKey]; !shown || c.Single {
		return nil, nil
	}
	if used, err := h.ownersUsed(r, c); err != nil || !used {
		return nil, err
	}
	ref, _ := record[schema.OwnerKey].(string)
	id := access.OwnerID(ref)
	out := map[string]any{"id": id, "name": nil}
	if id != "" {
		if u, err := accounts.FindUser(r, id); err == nil {
			out["name"] = u.Name
		} else {
			out["name"] = h.text(r, i18n.M("server.access.ownerSomeone"))
		}
	}
	change := h.Store.Can(r, principal(r), access.Update, c.Name)
	out["change"] = change.Allowed
	if change.Allowed {
		options, err := ownerOptions(r, "")
		if err != nil {
			return nil, err
		}
		out["options"] = options
	} else {
		label := string(principal(r).Role)
		if policy, err := accounts.LoadPolicy(r); err == nil {
			if role, ok := policy.Role(principal(r).Role); ok && role.Label != "" {
				label = role.Label
			}
		}
		out["reason"] = h.text(r, i18n.M("server.access.ownerLocked", "role", label, "subject", access.SubjectText(c.Name)))
	}
	return out, nil
}
