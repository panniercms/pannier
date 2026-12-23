package adminui

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Bulk actions on the table's selection: publish, unpublish, duplicate or
// delete.
//
// Each record goes through the store on its own, exactly as from its
// editor: permission, validation, hooks, the write and its version, in a
// transaction of its own. A record that is refused does not stop the
// others, and the answer says what happened to each, so nothing fails
// silently. The versions written share one changeset.

// bulkLimit is the most records one bulk action takes.
const bulkLimit = 1000

// The bulk actions.
const (
	bulkPublish   = "publish"
	bulkUnpublish = "unpublish"
	bulkDuplicate = "duplicate"
	bulkDelete    = "delete"
	// bulkRun runs the record action Run names (ADR 0050).
	bulkRun = "run"
)

// bulkInput names the records: IDs from the table's page, or every record
// that matches the list's view, which the request's query string carries.
type bulkInput struct {
	Action string   `json:"action"`
	IDs    []string `json:"ids"`
	All    bool     `json:"all"`
	// Run and Input are the record action of a "run" and its form's
	// values (ADR 0050).
	Run   string         `json:"run"`
	Input map[string]any `json:"input"`
}

// bulkResult is what a bulk action did: how many records it changed, how
// many needed no change (publishing what is published already), and each
// record it could not change, with why.
type bulkResult struct {
	Action    string        `json:"action"`
	Done      int           `json:"done"`
	Unchanged int           `json:"unchanged"`
	Refused   []bulkRefusal `json:"refused"`
}

type bulkRefusal struct {
	ID     string `json:"id"`
	Title  any    `json:"title"`
	Reason string `json:"reason"`
}

func (h *Handlers) bulk(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || c.Single {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[bulkInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	switch in.Action {
	case bulkPublish, bulkUnpublish:
		if !c.Drafts {
			key := "server.bulk.noDraftsPublish"
			if in.Action == bulkUnpublish {
				key = "server.bulk.noDraftsUnpublish"
			}
			return bulkProblem(http.StatusUnprocessableEntity, h.text(r, i18n.M(key, "collection", c.PluralLabel())))
		}
	case bulkDelete, bulkDuplicate:
	case bulkRun:
		return h.bulkAction(r, c, in)
	default:
		return bulkProblem(http.StatusUnprocessableEntity, h.text(r, i18n.M("server.bulk.chooseAnAction")))
	}
	records, missing, err := h.bulkRecords(r, c, in)
	if err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			return bulkProblem(http.StatusForbidden, h.reason(r, denied.Decision))
		}
		var invalid *store.InvalidError
		if errors.As(err, &invalid) {
			return bulkProblem(http.StatusUnprocessableEntity, h.refusal(r, err))
		}
		return web.Fail(err)
	}

	p := principal(r)
	ctx := version.InChangeset(r.Context())
	result := bulkResult{Action: in.Action, Refused: []bulkRefusal{}}
	for _, id := range missing {
		result.Refused = append(result.Refused, bulkRefusal{ID: id, Reason: h.text(r, i18n.M("server.bulk.hidden"))})
	}
	for _, record := range records {
		id := record["id"].(string)
		status, _ := record[store.StatusKey].(string)
		var err error
		switch {
		case in.Action == bulkPublish && status == store.StatusPublished,
			in.Action == bulkUnpublish && status == store.StatusDraft:
			result.Unchanged++
			continue
		case in.Action == bulkPublish:
			_, err = h.Store.Publish(ctx, p, c.Name, id, store.PublishOptions{})
		case in.Action == bulkUnpublish:
			_, err = h.Store.Unpublish(ctx, p, c.Name, id)
		case in.Action == bulkDuplicate:
			// A copy each, without the pages under it: those are copied
			// from the tree or the editor, with "Duplicate with subpages".
			_, err = h.Store.Duplicate(ctx, p, c.Name, id, h.duplicateOptions(r, false))
		default:
			err = h.Store.Delete(ctx, p, c.Name, id)
		}
		if err != nil {
			result.Refused = append(result.Refused, bulkRefusal{ID: id, Title: record[c.TitleField], Reason: h.bulkReason(r, err)})
			continue
		}
		result.Done++
	}
	return web.JSON(result)
}

// bulkRecords returns the records a bulk action takes, as the table shows
// them, and the IDs it was given that no longer exist or that the user
// may not see.
func (h *Handlers) bulkRecords(r *web.Request, c *schema.Collection, in bulkInput) ([]store.Record, []string, error) {
	p := principal(r)
	if in.All {
		opts, _, _, err := h.listPage(r, c)
		if err != nil {
			return nil, nil, err
		}
		opts.Limit, opts.Offset = 100, 0
		var records []store.Record
		for {
			page, err := h.Store.List(r, p, c.Name, opts)
			if err != nil {
				return nil, nil, err
			}
			if page.Total > bulkLimit {
				return nil, nil, tooMany(page.Total)
			}
			records = append(records, page.Items...)
			opts.Offset += len(page.Items)
			if len(page.Items) == 0 || opts.Offset >= page.Total {
				return records, nil, nil
			}
		}
	}

	// The IDs once each, in the order the table showed them.
	var ids []string
	for _, id := range in.IDs {
		if id = strings.ToLower(strings.TrimSpace(id)); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil, invalidIDs(i18n.M("server.bulk.chooseRecords"))
	}
	if len(ids) > bulkLimit {
		return nil, nil, tooMany(len(ids))
	}
	valid := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return uuid.Validate(id) != nil })
	found := map[string]store.Record{}
	for chunk := range slices.Chunk(valid, store.MaxFilterValues) {
		page, err := h.Store.List(r, p, c.Name, store.ListOptions{
			Limit: len(chunk), Draft: h.draft(r, c),
			Filters: []store.Filter{{Path: "id", Op: "in", Values: chunk}},
		})
		if err != nil {
			return nil, nil, err
		}
		for _, item := range page.Items {
			found[item["id"].(string)] = item
		}
	}
	var records []store.Record
	var missing []string
	for _, id := range ids {
		if record, ok := found[id]; ok {
			records = append(records, record)
		} else {
			missing = append(missing, id)
		}
	}
	return records, missing, nil
}

func tooMany(n int) error {
	return invalidIDs(i18n.M("server.bulk.tooMany", "max", bulkLimit, "count", n))
}

func invalidIDs(m i18n.Message) *store.InvalidError {
	var errs i18n.Problems
	errs.Add("ids", m)
	return store.NewInvalidError(errs)
}

// bulkReason says in one sentence why a record was refused. A hook's own
// failure is logged, as for any other write from the admin.
func (h *Handlers) bulkReason(r *web.Request, err error) string {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
	)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return h.text(r, i18n.M("server.bulk.gone"))
	case errors.As(err, &invalid), errors.As(err, &denied), errors.As(err, &conflict):
		return h.refusal(r, err)
	}
	laravel.Report(r, err)
	if hookFailed(err) {
		return h.text(r, notSaved)
	}
	return h.text(r, i18n.M("server.error.server"))
}

// bulkProblem refuses the whole request with a message.
func bulkProblem(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}
