package adminui

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The media library page shows the files of one folder (ADR 0044) as a
// grid or a table, with the folder tree beside them and the open item's
// details in a dialog over it. Uploads go through fetch and answer with JSON, so the
// same endpoint serves the library page and the pickers in the document
// editor without leaving the page.

const mediaPageLimit = 60

func (h *Handlers) media(r *web.Request) *web.Response {
	return h.mediaPage(r, "")
}

func (h *Handlers) mediaItem(r *web.Request) *web.Response {
	return h.mediaPage(r, r.PathValue("id"))
}

func (h *Handlers) mediaPage(r *web.Request, id string) *web.Response {
	p := principal(r)
	library, err := h.mediaList(r)
	if err != nil {
		return h.fail(r, err)
	}
	var selected any
	if id != "" {
		locale := h.contentLocale(r)
		item, err := h.Store.GetMedia(r, p, id, store.ReadOptions{Locale: locale})
		if err != nil {
			return h.fail(r, err)
		}
		history, err := h.Store.MediaHistory(r, p, id)
		if err != nil {
			return h.fail(r, err)
		}
		entries := make([]map[string]any, 0, len(history))
		vias, err := backgroundVias(r, history)
		if err != nil {
			return h.fail(r, err)
		}
		for _, v := range history {
			e := historyEntry(v)
			if via, ok := vias[v.ChangesetID]; ok {
				e["via"] = via
			}
			entries = append(entries, e)
		}
		usedBy, err := h.Store.MediaUsedBy(r, p, id, h.contentLocale(r), usedByLimit)
		if err != nil {
			return h.fail(r, err)
		}
		selected = map[string]any{"item": item, "history": entries, "usedBy": usedBy}
		if h.localesOn() {
			texts, fallback, err := h.mediaTexts(r, id, locale)
			if err != nil {
				return h.fail(r, err)
			}
			sel := selected.(map[string]any)
			sel["texts"], sel["fallback"] = texts, fallback
		}
	}
	folders, err := h.mediaFolders(r)
	if err != nil {
		return h.fail(r, err)
	}
	types, maxSize, _ := h.Store.MediaLimits()
	return inertia.Render("Media", inertia.Props{
		"library":  library,
		"folders":  folders,
		"selected": selected,
		"can":      h.decisions(r, access.Media),
		"limits":   map[string]any{"types": types, "maxSize": maxSize},
		"crops":    coverPresets(h.Store.Presets()),
	})
}

// mediaTexts returns an item's alt text and caption in every locale, null
// where a locale has none, for the dialog to edit the locale on view and
// mark the empty ones; and for each text the locale on view lacks, the
// value it falls back to and the locale that gives it, which the dialog
// shows as a fallback and never saves.
func (h *Handlers) mediaTexts(r *web.Request, id, locale string) (map[string]any, map[string]any, error) {
	all, err := h.Store.GetMedia(r, principal(r), id, store.ReadOptions{Locale: schema.AllLocales})
	if err != nil {
		return nil, nil, err
	}
	reg := h.Store.Registry()
	texts, fallback := map[string]any{}, map[string]any{}
	for _, key := range []string{"alt", "caption"} {
		byLocale, _ := all[key].(store.ByLocale)
		texts[key] = byLocale
		if byLocale[locale] != nil {
			continue
		}
		for _, code := range reg.Chain(locale, true) {
			if v := byLocale[code]; v != nil {
				fallback[key] = map[string]any{"locale": code, "value": v}
				break
			}
		}
	}
	return texts, fallback, nil
}

// mediaTextsIn turns the alt text and caption of a write from the admin
// into the content locale's (?locale=), as the API does: one text there
// is the default locale's.
func (h *Handlers) mediaTextsIn(r *web.Request, input map[string]any) {
	locale := h.contentLocale(r)
	if locale == "" || locale == h.Store.Registry().DefaultLocale() {
		return
	}
	for _, key := range []string{"alt", "caption"} {
		if v, ok := input[key]; ok {
			if _, isObject := v.(map[string]any); !isObject {
				input[key] = map[string]any{locale: v}
			}
		}
	}
}

// coverPresets lists the presets that crop, so the focal point editor can
// show each crop before it is saved.
func coverPresets(presets []store.ImagePreset) []map[string]any {
	out := []map[string]any{}
	for _, p := range presets {
		if p.Fit == store.FitCover {
			out = append(out, map[string]any{"name": p.Name, "width": p.Width, "height": p.Height})
		}
	}
	return out
}

// mediaFolders lists the library's folders for the tree, each with how
// many files it holds directly; the top level's count is under "root".
func (h *Handlers) mediaFolders(r *web.Request) (map[string]any, error) {
	p := principal(r)
	folders, err := h.Store.MediaFolders(r, p)
	if err != nil {
		return nil, err
	}
	counts, err := h.Store.MediaFolderCounts(r, p)
	if err != nil {
		return nil, err
	}
	list := make([]map[string]any, 0, len(folders))
	for _, f := range folders {
		id, _ := f["id"].(string)
		list = append(list, map[string]any{
			"id": id, "name": f["name"], "parent": f["parent"], "path": f["path"], "files": counts[id],
		})
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	// rootFiles are the files in no folder, total those of the whole
	// library, which the top level lists.
	return map[string]any{"list": list, "rootFiles": counts[""], "total": total, "maxDepth": store.MediaFolderMaxDepth}, nil
}

// mediaList reads the library page's folder, search, type filter, order
// and offset from the query string. The top level lists every file of the
// library, in whatever folder (ADR 0044, note of 2026-12-15); a folder
// narrows it: without a search or a filter to the folder's own files, with
// one to the folder's and those of the folders under it, or the whole
// library with all=1 (section 8). Besides the page it returns what the
// list view shows: how many records use each file, and who uploaded it.
func (h *Handlers) mediaList(r *web.Request) (map[string]any, error) {
	q := r.URL.Query()
	p := principal(r)
	offset, _ := strconv.Atoi(q.Get("offset"))
	sort := q.Get("sort")
	if _, ok := store.MediaSorts[strings.TrimPrefix(sort, "-")]; !ok {
		sort = ""
	}
	search := strings.TrimSpace(q.Get("search"))
	filtering := search != "" || q.Get("type") != ""
	all := q.Get("all") == "1"
	var folder any
	query := store.MediaQuery{
		Search: search, Type: q.Get("type"), Sort: sort, Limit: mediaPageLimit, Offset: offset,
		Deep: filtering, Locale: h.contentLocale(r),
	}
	if id := q.Get("folder"); id != "" {
		// A folder that is gone (deleted in another tab) shows the top
		// level.
		if f, err := h.Store.MediaFolder(r, p, id); err == nil {
			folder = f
			query.Folder = id
			if filtering && all {
				query.Folder, query.Deep = "", false
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	page, err := h.Store.ListMedia(r, p, query)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(page.Items))
	shown := []string{}
	for _, item := range page.Items {
		id, _ := item["id"].(string)
		ids = append(ids, id)
		// Who made an item is hidden from some readers (store.HidesPrivate).
		if _, ok := item[schema.CreatedByKey]; ok {
			shown = append(shown, id)
		}
	}
	uses, err := h.Store.MediaUseCounts(r, p, ids)
	if err != nil {
		return nil, err
	}
	uploaders, err := version.Creators(r, access.Media, shown)
	if err != nil {
		uploaders = map[string]version.Saver{}
	}
	return map[string]any{
		"page": page, "search": q.Get("search"), "type": q.Get("type"), "sort": sort,
		"uses": uses, "uploaders": uploaders,
		// The folder on view, or nil at the top level; whether the list
		// holds the files of the folders under it too, and whether a
		// search covers the whole library from inside a folder.
		"folder": folder, "deep": query.Deep || query.Folder == "", "all": all && folder != nil,
	}, nil
}

// searchMedia answers the media pickers with one page of the library.
// folder keeps one folder (an ID, or "root" for the files in no folder):
// without a search, the folder's own files; with one, the folder's and
// those of the folders inside it (ADR 0044, section 8). all=1 searches the
// whole library. The type filter is the field's, so it does not widen the
// list on its own as the page's filter does. Without folder, the whole
// library, which is where the picker opens at the top level.
func (h *Handlers) searchMedia(r *web.Request) *web.Response {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	search := strings.TrimSpace(q.Get("q"))
	query := store.MediaQuery{Search: search, Type: q.Get("type"), Limit: 30, Offset: offset, Locale: h.contentLocale(r)}
	wholeLibrary := search != "" && q.Get("all") == "1"
	if folder := q.Get("folder"); folder != "" && !wholeLibrary {
		query.Folder, query.Deep = folder, search != ""
		if folder == store.MediaRoot && search != "" {
			query.Folder, query.Deep = "", false
		}
	}
	page, err := h.Store.ListMedia(r, principal(r), query)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(page)
}

// listMediaFolders answers the media pickers with the library's folders,
// as the library page's tree has them.
func (h *Handlers) listMediaFolders(r *web.Request) *web.Response {
	folders, err := h.mediaFolders(r)
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(folders)
}

// mediaUploadInput is the admin's upload form: the API's, and the path of
// the field's upload folder (schema.UploadFolder), made on the first
// upload. The public API takes the folder's ID only (ADR 0044).
type mediaUploadInput struct {
	File       *web.Upload `json:"file"`
	Alt        *string     `json:"alt"`
	Folder     *string     `json:"folder"`
	FolderPath *string     `json:"folder_path"`
}

// uploadMedia adds a file and answers with the new item as JSON, or with
// the API's JSON errors.
func (h *Handlers) uploadMedia(r *web.Request) *web.Response {
	form, err := r.Bind[mediaUploadInput]()
	if err != nil {
		return web.Fail(err)
	}
	input := api.UploadInput{File: form.File, Alt: form.Alt, Folder: form.Folder}.Input()
	if form.FolderPath != nil && strings.TrimSpace(*form.FolderPath) != "" {
		input["folder_path"] = *form.FolderPath
	}
	// Alt text written while editing a language is that language's.
	h.mediaTextsIn(r, input)
	item, err := h.Store.UploadMedia(r, principal(r), api.MediaFile(form.File), input)
	var invalid *store.InvalidError
	if errors.As(err, &invalid) {
		// Answer with JSON whatever the request accepts: the pickers read
		// the message, and a redirect would lose it.
		errs := h.fieldErrors(r, invalid)
		message := h.text(r, i18n.M("server.media.notUploaded"))
		if len(errs) > 0 && len(errs[0].Messages) > 0 {
			message = errs[0].Messages[0]
		}
		return web.JSON(map[string]any{"message": message, "errors": errs}).
			WithStatus(http.StatusUnprocessableEntity)
	}
	if err != nil {
		return api.Fail(err)
	}
	return web.JSON(item).WithStatus(http.StatusCreated)
}

func (h *Handlers) updateMedia(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	// The alt text AI wrote, saved unedited (ADR 0053).
	ctx := withAI(r, access.Media, r.PathValue("id"), aiNote(input))
	h.mediaTextsIn(r, input)
	item, err := h.Store.UpdateMedia(ctx, principal(r), r.PathValue("id"), input)
	if err != nil {
		return h.fail(r, err)
	}
	if _, moving := input["folder"]; moving && len(input) == 1 {
		// A move says where to; the file stays open where it now is.
		folder, _ := item["folder"].(map[string]any)
		if folder == nil {
			h.flash(r, i18n.M("server.media.movedRoot"))
		} else {
			h.flash(r, i18n.M("server.media.moved", "folder", folder["name"]))
		}
		return web.Back()
	}
	h.flash(r, i18n.M("server.media.saved"))
	return web.Back()
}

// moveMedia moves the selected files to a folder, or the top level, in
// one transaction (ADR 0044, phase 2): {"ids": [...], "folder": id|null}.
// The page stays where it was; the files that left it are gone from it.
func (h *Handlers) moveMedia(r *web.Request) *web.Response {
	type moveInput struct {
		IDs    []string `json:"ids"`
		Folder *string  `json:"folder"`
	}
	input, err := jsonbody.Decode[moveInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if input.Folder != nil && *input.Folder == "" {
		input.Folder = nil
	}
	p := principal(r)
	n, err := h.Store.MoveMedia(r, p, input.IDs, input.Folder)
	if err != nil {
		return h.fail(r, err)
	}
	switch {
	case n == 0:
		h.flash(r, i18n.M("server.media.movedNone"))
	case input.Folder == nil:
		h.flash(r, i18n.M("server.media.movedManyRoot", "count", n))
	default:
		name := ""
		if f, err := h.Store.MediaFolder(r, p, *input.Folder); err == nil {
			name, _ = f["name"].(string)
		}
		h.flash(r, i18n.M("server.media.movedMany", "count", n, "folder", name))
	}
	return web.Back()
}

// createMediaFolder adds a folder and opens it.
func (h *Handlers) createMediaFolder(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	folder, err := h.Store.CreateMediaFolder(r, principal(r), input)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mediaFolders.created", "name", folder["name"]))
	return web.Redirect(h.Path + "/media?folder=" + url.QueryEscape(folder["id"].(string)))
}

// updateMediaFolder renames or moves a folder.
func (h *Handlers) updateMediaFolder(r *web.Request) *web.Response {
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	folder, err := h.Store.UpdateMediaFolder(r, principal(r), r.PathValue("id"), input)
	if err != nil {
		return h.fail(r, err)
	}
	if _, renamed := input["name"]; renamed {
		h.flash(r, i18n.M("server.mediaFolders.renamed", "name", folder["name"]))
	} else {
		h.flash(r, i18n.M("server.mediaFolders.moved", "name", folder["name"]))
	}
	return web.Back()
}

// destroyMediaFolder deletes a folder, with move=1 after moving what it
// holds to its parent, and shows the parent.
func (h *Handlers) destroyMediaFolder(r *web.Request) *web.Response {
	p := principal(r)
	folder, err := h.Store.MediaFolder(r, p, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	if err := h.Store.DeleteMediaFolder(r, p, r.PathValue("id"), r.URL.Query().Get("move") == "1"); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.mediaFolders.deleted", "name", folder["name"]))
	to := h.Path + "/media"
	if parent, _ := folder["parent"].(string); parent != "" {
		to += "?folder=" + url.QueryEscape(parent)
	}
	return web.Redirect(to)
}

func (h *Handlers) destroyMedia(r *web.Request) *web.Response {
	if err := h.Store.DeleteMedia(r, principal(r), r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.media.deleted"))
	return web.Redirect(h.Path + "/media" + mediaQuery(r))
}

// mediaQuery keeps the library's folder, search, filter and order on a
// redirect.
func mediaQuery(r *web.Request) string {
	in := r.URL.Query()
	out := url.Values{}
	for _, k := range []string{"folder", "search", "type", "sort", "all"} {
		if v := strings.TrimSpace(in.Get(k)); v != "" {
			out.Set(k, v)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "?" + out.Encode()
}

// documentMedia returns the library items a record's media fields point
// at, by ID, so the editor can show previews: those inside the items of
// groups and blocks too. Items the user may not read are left out. More
// records may follow, such as a localized record's values in every locale
// (store.ByLocale), for the side-by-side compare (ADR 0029).
func (h *Handlers) documentMedia(r *web.Request, c *schema.Collection, records ...store.Record) map[string]store.Record {
	ids := []string{}
	for _, record := range records {
		for _, f := range c.Fields {
			for _, v := range eachLocale(record[f.Name]) {
				switch {
				case f.Kind == schema.KindMedia:
					ids = append(ids, linkedIDs(v)...)
				case f.Kind == schema.KindLink:
					ids = append(ids, linkMedia(v)...)
				case f.IsList():
					schema.WalkItems(f, v, f.Name, func(sf *schema.Field, item map[string]any, _, _ string) {
						switch sf.Kind {
						case schema.KindMedia:
							ids = append(ids, linkedIDs(item[sf.Name])...)
						case schema.KindLink:
							ids = append(ids, linkMedia(item[sf.Name])...)
						}
					})
				}
			}
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	items, err := h.Store.GetMediaItems(r, principal(r), ids, store.ReadOptions{Locale: h.contentLocale(r)})
	if err != nil {
		return map[string]store.Record{}
	}
	return items
}

// eachLocale returns a value read in every locale as its values, in
// locale order, and any other value as itself.
func eachLocale(v any) []any {
	by, ok := v.(store.ByLocale)
	if !ok {
		return []any{v}
	}
	out := make([]any, 0, len(by))
	for _, code := range slices.Sorted(maps.Keys(by)) {
		out = append(out, by[code])
	}
	return out
}

// linkMedia returns the media item a link points at, if it does.
func linkMedia(v any) []string {
	if kind, _, id, ok := schema.LinkTarget(v); ok && kind == schema.LinkMedia {
		return []string{id}
	}
	return nil
}

// libraryProps tells the document editor's media pickers what the library
// takes and whether the user may upload, or is nil when the collection has
// no media fields.
func (h *Handlers) libraryProps(r *web.Request, c *schema.Collection) any {
	types, maxSize, ok := h.Store.MediaLimits()
	hasMedia := slices.ContainsFunc(c.Fields, func(f *schema.Field) bool { return f.Kind == schema.KindMedia }) ||
		slices.ContainsFunc(c.ItemReferences(), func(it schema.ItemField) bool { return it.Field.Kind == schema.KindMedia }) ||
		len(c.ImageFields()) > 0 ||
		slices.ContainsFunc(c.LinkFields(), func(it schema.ItemField) bool { return it.Field.AllowsLink(schema.LinkMedia) }) ||
		hasRichText(c)
	if !ok || !hasMedia {
		return nil
	}
	p := principal(r)
	return map[string]any{
		"types": types, "maxSize": maxSize,
		"canRead":   h.Store.Can(r, p, access.Read, access.Media).Allowed,
		"canUpload": h.Store.Can(r, p, access.Create, access.Media).Allowed,
		// An image field's Alt text changes the library's item (ADR 0053).
		"canUpdate": h.Store.Can(r, p, access.Update, access.Media).Allowed,
	}
}

// hasRichText reports whether c has a rich text field, at any depth: its
// links may point at a file in the library.
func hasRichText(c *schema.Collection) bool {
	rich := func(f *schema.Field) bool { return f.Kind == schema.KindRichText }
	return slices.ContainsFunc(c.Fields, rich) ||
		slices.ContainsFunc(c.ItemFields(), func(it schema.ItemField) bool { return rich(it.Field) })
}

// linkTargets are the collections a rich text link may point at (ADR
// 0040's default for link fields): the routed ones the user may read, or
// nil for a collection without rich text.
func (h *Handlers) linkTargets(r *web.Request, c *schema.Collection) []map[string]any {
	if !hasRichText(c) {
		return nil
	}
	lb := h.labels(r)
	p := principal(r)
	// Collections of many records first: a single page (the home page) is
	// rarely what a link is looking for.
	targets := []map[string]any{}
	for _, single := range []bool{false, true} {
		for _, tc := range h.Store.Registry().Collections() {
			if tc.Single != single || !h.Routed[tc.Name] || !h.Store.Can(r, p, access.Read, tc.Name).Allowed {
				continue
			}
			targets = append(targets, map[string]any{"name": tc.Name, "label": lb.plural(tc), "singular": lb.singular(tc)})
		}
	}
	return targets
}
