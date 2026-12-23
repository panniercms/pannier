package adminui

import (
	"errors"
	"net/http"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
)

// duplicate creates a copy of a record and opens it; with ?with=subpages,
// in a tree collection, a copy of the page and every page under it. The
// copies are made by Store.Duplicate, through the same create as a record
// an editor types in: permission check, validation, hooks and a version
// each, in one transaction. In a collection with drafts they start as
// drafts.
func (h *Handlers) duplicate(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if c.Single {
		h.flashError(r, h.text(r, i18n.M("server.document.singleNoDuplicate", "collection", c.PluralLabel())))
		return web.Back()
	}
	subpages := c.Tree && r.URL.Query().Get("with") == "subpages"
	copies, err := h.Store.Duplicate(r, principal(r), c.Name, r.PathValue("id"), h.duplicateOptions(r, subpages))
	if err != nil {
		// The errors are about the copy, which has no form open to show
		// them beside, so the first one is the message.
		var invalid *store.InvalidError
		if errors.As(err, &invalid) {
			h.flashError(r, h.text(r, i18n.M("server.document.copyNotCreated", "reason", h.refusal(r, err))))
			return web.Back()
		}
		return h.fail(r, err)
	}
	if c.Drafts && !h.draft(r, c) {
		// They see published copies only, so the new draft would be a 404.
		h.flash(r, i18n.M("server.document.duplicatedHidden", "document", c.SingularLabel()))
		return web.Redirect(h.collectionURL(r, c))
	}
	if subpages {
		h.flash(r, i18n.M("server.document.duplicatedWithSubpages", "document", c.SingularLabel(), "count", len(copies)-1))
	} else {
		h.flash(r, i18n.M("server.document.duplicated", "document", c.SingularLabel()))
	}
	return web.Redirect(h.documentURL(r, c, copies[0]["id"]))
}

// duplicateOptions are the options of a duplicate the person makes: the
// copy's title in their language, or in each locale's for a localized
// title.
func (h *Handlers) duplicateOptions(r *web.Request, subpages bool) store.DuplicateOptions {
	return store.DuplicateOptions{Subpages: subpages, CopyTitle: h.Languages.CopyTitle(h.language(r).Tag)}
}
