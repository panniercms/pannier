package store

import (
	"context"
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

// Folders in the media library (ADR 0044) are virtual: rows of their own
// table that items point at with folder_id. Moving a file or a folder
// changes a column, never a file's path, a URL or a variant. Folders nest
// to MediaFolderMaxDepth; an item is in one folder, or at the root.
//
// Folders follow the media library's permissions: read lists them, create
// adds one, update renames, moves and deletes them and moves files between
// them. Every change is a version under access.MediaFolders, so history
// and Activity show it.

// MediaFolderTable is the media library's folders.
var MediaFolderTable = brand.Table("media_folders")

// MediaFolderMaxDepth is how deep folders nest: a folder at the root is at
// depth 1.
const MediaFolderMaxDepth = pannierschema.MediaFolderMaxDepth

// MediaFolderNameMax is the longest folder name, in characters.
const MediaFolderNameMax = pannierschema.MediaFolderNameMax

// MediaFoldersMigration creates the folders' table and gives each item of
// the library a folder, null (the root) for every file there is.
var MediaFoldersMigration = db.Migration{
	Name: "2026_12_10_000700_create_pannier_media_folders_table",
	Run: func(ctx context.Context) error {
		if err := schema.Create(ctx, MediaFolderTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.BigInteger("version")
			table.UUID("parent_id").Nullable().Index()
			table.String("name").Length(MediaFolderNameMax * 4)
			// The parent and the name in lower case: names are unique among
			// siblings, compared without case, also when two editors save at
			// once.
			table.String("name_key").Length(40 + MediaFolderNameMax*4).Unique()
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
			table.String("created_by").Length(100).Nullable()
			table.String("updated_by").Length(100).Nullable()
		}); err != nil {
			return err
		}
		return schema.Alter(ctx, MediaTable, func(table *schema.Blueprint) {
			table.UUID("folder_id").Nullable().Index()
		})
	},
}

// mediaFolderRow is a row of the folders' table.
type mediaFolderRow struct {
	ID        string    `db:"id"`
	Version   int64     `db:"version"`
	ParentID  *string   `db:"parent_id"`
	Name      string    `db:"name"`
	NameKey   string    `db:"name_key"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	CreatedBy *string   `db:"created_by"`
	UpdatedBy *string   `db:"updated_by"`
}

// folderIndex is every folder by ID. A library has at most a few hundred,
// so paths, depths and subtrees are worked out from all of them at once.
type folderIndex map[string]mediaFolderRow

func loadFolders(ctx context.Context) (folderIndex, error) {
	var rows []mediaFolderRow
	if err := db.Table(MediaFolderTable).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	ix := make(folderIndex, len(rows))
	for _, r := range rows {
		ix[r.ID] = r
	}
	return ix, nil
}

// chain returns the folder and its ancestors, the root's child first. It
// stops at a folder that is missing, and at a loop, which the store never
// writes.
func (ix folderIndex) chain(id string) []mediaFolderRow {
	var out []mediaFolderRow
	seen := map[string]bool{}
	for at := id; at != "" && !seen[at]; {
		r, ok := ix[at]
		if !ok {
			break
		}
		seen[at] = true
		out = append(out, r)
		at = deref(r.ParentID)
	}
	slices.Reverse(out)
	return out
}

// path returns the names from the root to the folder.
func (ix folderIndex) path(id string) []string {
	chain := ix.chain(id)
	names := make([]string, len(chain))
	for i, r := range chain {
		names[i] = r.Name
	}
	return names
}

// subtree returns the folder and every folder under it.
func (ix folderIndex) subtree(id string) []string {
	children := map[string][]string{}
	for _, r := range ix {
		if r.ParentID != nil {
			children[*r.ParentID] = append(children[*r.ParentID], r.ID)
		}
	}
	out := []string{id}
	for i := 0; i < len(out); i++ {
		out = append(out, children[out[i]]...)
	}
	return out
}

// height is how many levels the folder and those under it take: 1 for a
// folder with no folders inside.
func (ix folderIndex) height(id string) int {
	h := 0
	for _, sub := range ix.subtree(id) {
		h = max(h, len(ix.chain(sub))-len(ix.chain(id))+1)
	}
	return h
}

// ref is the folder as an item of the library shows it: its ID, name and
// path, or nil at the root.
func (ix folderIndex) ref(id *string) any {
	if id == nil {
		return nil
	}
	r, ok := ix[*id]
	if !ok {
		return nil
	}
	return map[string]any{"id": r.ID, "name": r.Name, "path": ix.path(r.ID)}
}

// folderRecord is a folder as the API returns it.
func (ix folderIndex) record(r mediaFolderRow) Record {
	return Record{
		"id":                       r.ID,
		pannierschema.VersionKey:   r.Version,
		"name":                     r.Name,
		"parent":                   plain(r.ParentID),
		"path":                     ix.path(r.ID),
		pannierschema.CreatedAtKey: plain(r.CreatedAt),
		pannierschema.UpdatedAtKey: plain(r.UpdatedAt),
		pannierschema.CreatedByKey: plain(r.CreatedBy),
		pannierschema.UpdatedByKey: plain(r.UpdatedBy),
	}
}

// folderSnapshot is what a version of a folder holds.
func (ix folderIndex) snapshot(r mediaFolderRow) Record {
	return clean(ix.record(r))
}

// nameKey is what makes a name unique among its siblings.
func nameKey(parent *string, name string) string {
	return deref(parent) + "/" + strings.ToLower(name)
}

// MediaFolders returns every folder of the library, by path.
func (s *Store) MediaFolders(ctx context.Context, p access.Principal) ([]Record, error) {
	hide, err := s.readMedia(ctx, p)
	if err != nil {
		return nil, err
	}
	if s.media == nil {
		return nil, ErrNoMedia
	}
	ix, err := loadFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(ix))
	for _, r := range ix {
		rec := ix.record(r)
		if hide {
			for _, key := range pannierschema.AuthorKeys {
				delete(rec, key)
			}
		}
		out = append(out, rec)
	}
	slices.SortFunc(out, func(a, b Record) int {
		return comparePaths(a["path"].([]string), b["path"].([]string))
	})
	return out, nil
}

// comparePaths orders folders as a tree: a parent before its folders, and
// siblings by name, ignoring case.
func comparePaths(a, b []string) int {
	for i := range min(len(a), len(b)) {
		x, y := strings.ToLower(a[i]), strings.ToLower(b[i])
		if x != y {
			return strings.Compare(x, y)
		}
		if a[i] != b[i] {
			return strings.Compare(a[i], b[i])
		}
	}
	return len(a) - len(b)
}

// MediaFolderCounts returns how many files each folder holds directly, by
// folder ID, with the root's under "". A folder with no files is missing.
func (s *Store) MediaFolderCounts(ctx context.Context, p access.Principal) (map[string]int, error) {
	if _, err := s.readMedia(ctx, p); err != nil {
		return nil, err
	}
	var rows []struct {
		FolderID *string `db:"folder_id"`
		N        int64   `db:"n"`
	}
	if err := db.Table(MediaTable).Select("folder_id").SelectRaw("count(*) as n").GroupBy("folder_id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[deref(r.FolderID)] = int(r.N)
	}
	return out, nil
}

// MediaFolder returns one folder.
func (s *Store) MediaFolder(ctx context.Context, p access.Principal, id string) (Record, error) {
	hide, err := s.readMedia(ctx, p)
	if err != nil {
		return nil, err
	}
	ix, err := loadFolders(ctx)
	if err != nil {
		return nil, err
	}
	r, ok := ix[id]
	if !ok {
		return nil, ErrNotFound
	}
	rec := ix.record(r)
	if hide {
		for _, key := range pannierschema.AuthorKeys {
			delete(rec, key)
		}
	}
	return rec, nil
}

// folderInput validates a folder's name and parent. Either may be missing
// on an update; parent is nil for the root.
type folderInput struct {
	name      string
	hasName   bool
	parent    *string
	hasParent bool
}

func readFolderInput(input map[string]any, create bool) (folderInput, i18n.Problems) {
	var in folderInput
	var errs i18n.Problems
	for key, raw := range input {
		switch key {
		case "name":
			s, ok := raw.(string)
			s = strings.TrimSpace(s)
			switch {
			case !ok || s == "":
				errs.Add("name", i18n.M("server.mediaFolders.nameRequired"))
			case utf8.RuneCountInString(s) > MediaFolderNameMax:
				errs.Add("name", i18n.M("server.mediaFolders.nameTooLong", "count", MediaFolderNameMax))
			case strings.ContainsAny(s, "/") || strings.ContainsFunc(s, isControl):
				errs.Add("name", i18n.M("server.mediaFolders.nameChars"))
			default:
				in.name, in.hasName = s, true
			}
		case "parent":
			in.hasParent = true
			if raw == nil {
				continue
			}
			s, ok := raw.(string)
			if !ok || !looksLikeUUID(s) {
				errs.Add("parent", i18n.M("server.mediaFolders.parentInvalid"))
				continue
			}
			in.parent = &s
		default:
			errs.Add(key, i18n.M("server.mediaFolders.unknownField", "field", key))
		}
	}
	if create && !in.hasName && errs.Messages("name") == nil {
		errs.Add("name", i18n.M("server.mediaFolders.nameRequired"))
	}
	return in, errs
}

// placeFolder checks that a folder called name may sit under parent:
// the parent exists, is not the folder or one under it, the tree stays
// within the depth limit, and no sibling has the name.
func placeFolder(ctx context.Context, ix folderIndex, id string, parent *string, name string) error {
	depth := 0
	if parent != nil {
		if _, ok := ix[*parent]; !ok {
			return invalidField("parent", i18n.M("server.mediaFolders.parentGone"))
		}
		if id != "" && slices.Contains(ix.subtree(id), *parent) {
			return invalidField("parent", i18n.M("server.mediaFolders.intoItself"))
		}
		depth = len(ix.chain(*parent))
	}
	height := 1
	if id != "" {
		height = ix.height(id)
	}
	if depth+height > MediaFolderMaxDepth {
		return invalidField("parent", i18n.M("server.mediaFolders.tooDeep", "count", MediaFolderMaxDepth))
	}
	taken := db.Table(MediaFolderTable).WhereEq("name_key", nameKey(parent, name))
	if id != "" {
		taken = taken.WhereNe("id", id)
	}
	n, err := taken.Count(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return invalidField("name", i18n.M("server.mediaFolders.nameTaken", "name", name))
	}
	return nil
}

// CreateMediaFolder adds a folder: input has "name" and may have "parent",
// a folder's ID or null for the root.
func (s *Store) CreateMediaFolder(ctx context.Context, p access.Principal, input map[string]any) (Record, error) {
	if err := s.allowMedia(ctx, p, access.Create); err != nil {
		return nil, err
	}
	if s.media == nil {
		return nil, ErrNoMedia
	}
	in, errs := readFolderInput(input, true)
	if errs != nil {
		return nil, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		ix, err := loadFolders(ctx)
		if err != nil {
			return nil, err
		}
		if err := placeFolder(ctx, ix, "", in.parent, in.name); err != nil {
			return nil, err
		}
		r, err := insertFolder(ctx, p, ix, in.parent, in.name)
		if err != nil {
			return nil, err
		}
		return ix.record(r), nil
	})
}

// insertFolder writes a new folder that placeFolder has allowed, adds it
// to ix and records its version.
func insertFolder(ctx context.Context, p access.Principal, ix folderIndex, parent *string, name string) (mediaFolderRow, error) {
	now := time.Now().UTC()
	r := mediaFolderRow{
		ID: uuid.Must(uuid.NewV7()).String(), Version: 1, ParentID: parent, Name: name,
		NameKey: nameKey(parent, name), CreatedAt: now, UpdatedAt: now,
	}
	actor := actorRef(p)
	r.CreatedBy, r.UpdatedBy = &actor, &actor
	if err := db.Table(MediaFolderTable).Insert(ctx, db.Values{
		"id": r.ID, "version": r.Version, "parent_id": r.ParentID, "name": r.Name, "name_key": r.NameKey,
		"created_at": now, "updated_at": now, "created_by": actor, "updated_by": actor,
	}); err != nil {
		return mediaFolderRow{}, uniqueConflict(err)
	}
	ix[r.ID] = r
	changed := []string{"name", "parent"}
	if _, err := version.Append(ctx, p, access.MediaFolders, r.ID, version.Created, changed, ix.snapshot(r)); err != nil {
		return mediaFolderRow{}, err
	}
	return r, nil
}

// readFolderPath reads a folder's path, such as "Covers" or
// "Campaigns/Spring" (schema.UploadFolder), into its names.
func readFolderPath(raw any) ([]string, *i18n.Message) {
	s, ok := raw.(string)
	if !ok {
		m := i18n.M("server.mediaFolders.pathInvalid", "count", MediaFolderMaxDepth)
		return nil, &m
	}
	names, err := pannierschema.SplitFolderPath(s)
	if err != nil {
		m := i18n.M("server.mediaFolders.pathInvalid", "count", MediaFolderMaxDepth)
		return nil, &m
	}
	return names, nil
}

// folderAt returns the ID of the folder at names, compared without case as
// names are among siblings, making each folder on the way that is missing
// (ADR 0044, schema.UploadFolder). It runs in the caller's transaction;
// each folder it makes is a version under access.MediaFolders.
func folderAt(ctx context.Context, p access.Principal, ix folderIndex, names []string) (string, error) {
	var parent *string
	for _, name := range names {
		id := ix.child(parent, name)
		if id == "" {
			if err := placeFolder(ctx, ix, "", parent, name); err != nil {
				return "", err
			}
			r, err := insertFolder(ctx, p, ix, parent, name)
			if err != nil {
				return "", err
			}
			id = r.ID
		}
		parent = &id
	}
	if parent == nil {
		return "", invalidField("folder_path", i18n.M("server.mediaFolders.pathInvalid", "count", MediaFolderMaxDepth))
	}
	return *parent, nil
}

// MediaFolderAt returns the folder at path, such as "Covers" or
// "Campaigns/Spring", making it and the folders above it when they are
// missing, as an upload from a field with schema.UploadFolder does. Making
// a folder needs create on the media library; finding one, read. It joins
// the caller's transaction when there is one.
func (s *Store) MediaFolderAt(ctx context.Context, p access.Principal, path string) (Record, error) {
	if err := s.allowMedia(ctx, p, access.Read); err != nil {
		return nil, err
	}
	names, problem := readFolderPath(path)
	if problem != nil {
		return nil, invalidField("folder_path", *problem)
	}
	return db.TransactionValue(version.InChangeset(ctx), func(ctx context.Context) (Record, error) {
		ix, err := loadFolders(ctx)
		if err != nil {
			return nil, err
		}
		if id, ok := ix.find(names); ok {
			return ix.record(ix[id]), nil
		}
		if err := s.allowMedia(ctx, p, access.Create); err != nil {
			return nil, err
		}
		if s.media == nil {
			return nil, ErrNoMedia
		}
		id, err := folderAt(ctx, p, ix, names)
		if err != nil {
			return nil, err
		}
		return ix.record(ix[id]), nil
	})
}

// find returns the ID of the folder at names, compared without case, if
// there is one.
func (ix folderIndex) find(names []string) (string, bool) {
	var parent *string
	for _, name := range names {
		id := ix.child(parent, name)
		if id == "" {
			return "", false
		}
		parent = &id
	}
	return deref(parent), parent != nil
}

// child returns the ID of the folder called name, compared without case,
// directly inside parent (nil for the root), or "".
func (ix folderIndex) child(parent *string, name string) string {
	key := nameKey(parent, name)
	for _, r := range ix {
		if r.NameKey == key {
			return r.ID
		}
	}
	return ""
}

// UpdateMediaFolder renames a folder ("name") or moves it ("parent", a
// folder's ID or null for the root). The files inside keep their
// addresses.
func (s *Store) UpdateMediaFolder(ctx context.Context, p access.Principal, id string, input map[string]any) (Record, error) {
	if err := s.allowMedia(ctx, p, access.Update); err != nil {
		return nil, err
	}
	in, errs := readFolderInput(input, false)
	if errs != nil {
		return nil, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		ix, err := loadFolders(ctx)
		if err != nil {
			return nil, err
		}
		current, ok := ix[id]
		if !ok {
			return nil, ErrNotFound
		}
		next := current
		var changed []string
		if in.hasName && in.name != current.Name {
			next.Name = in.name
			changed = append(changed, "name")
		}
		if in.hasParent && deref(in.parent) != deref(current.ParentID) {
			next.ParentID = in.parent
			changed = append(changed, "parent")
		}
		if len(changed) == 0 {
			return ix.record(current), nil
		}
		if err := placeFolder(ctx, ix, id, next.ParentID, next.Name); err != nil {
			return nil, err
		}
		return s.writeFolder(ctx, p, ix, current, next, changed)
	})
}

// writeFolder saves next over current and records the version.
func (s *Store) writeFolder(ctx context.Context, p access.Principal, ix folderIndex, current, next mediaFolderRow, changed []string) (Record, error) {
	now := time.Now().UTC()
	actor := actorRef(p)
	next.Version = current.Version + 1
	next.NameKey = nameKey(next.ParentID, next.Name)
	next.UpdatedAt, next.UpdatedBy = now, &actor
	if _, err := db.Table(MediaFolderTable).WhereEq("id", current.ID).Update(ctx, db.Values{
		"name": next.Name, "parent_id": next.ParentID, "name_key": next.NameKey, "version": next.Version,
		"updated_at": now, "updated_by": actor,
	}); err != nil {
		return nil, uniqueConflict(err)
	}
	ix[next.ID] = next
	if _, err := version.Append(ctx, p, access.MediaFolders, next.ID, version.Updated, changed, ix.snapshot(next)); err != nil {
		return nil, err
	}
	return ix.record(next), nil
}

// DeleteMediaFolder deletes a folder. It refuses while the folder holds
// files or folders, saying how many, unless moveContents is true: then
// they move to the folder's parent first, in the same transaction. Files
// are never deleted with a folder.
func (s *Store) DeleteMediaFolder(ctx context.Context, p access.Principal, id string, moveContents bool) error {
	if err := s.allowMedia(ctx, p, access.Update); err != nil {
		return err
	}
	return db.Transaction(version.InChangeset(ctx), func(ctx context.Context) error {
		ix, err := loadFolders(ctx)
		if err != nil {
			return err
		}
		folder, ok := ix[id]
		if !ok {
			return ErrNotFound
		}
		var children []mediaFolderRow
		for _, r := range ix {
			if deref(r.ParentID) == id {
				children = append(children, r)
			}
		}
		files, err := db.Table(MediaTable).WhereEq("folder_id", id).OrderBy("id").Pluck[string](ctx, "id")
		if err != nil {
			return err
		}
		if (len(children) > 0 || len(files) > 0) && !moveContents {
			return NewConflictError(folderNotEmpty(folder.Name, len(files), len(children)))
		}
		// The folder goes first, so a folder inside it with the same name
		// can take its place.
		if _, err := db.Table(MediaFolderTable).WhereEq("id", id).Delete(ctx); err != nil {
			return err
		}
		snapshot := ix.snapshot(folder)
		delete(ix, id)
		slices.SortFunc(children, func(a, b mediaFolderRow) int { return strings.Compare(a.Name, b.Name) })
		for _, child := range children {
			next := child
			next.ParentID = folder.ParentID
			taken, err := db.Table(MediaFolderTable).WhereEq("name_key", nameKey(next.ParentID, next.Name)).Count(ctx)
			if err != nil {
				return err
			}
			if taken > 0 {
				return NewConflictError(i18n.M("server.mediaFolders.moveUpClash", "name", child.Name))
			}
			if _, err := s.writeFolder(ctx, p, ix, child, next, []string{"parent"}); err != nil {
				return err
			}
		}
		for _, file := range files {
			if _, _, err := s.updateMedia(ctx, p, file, map[string]any{"folder": plain(folder.ParentID)}, ix); err != nil {
				return err
			}
		}
		_, err = version.Append(ctx, p, access.MediaFolders, id, version.Deleted, nil, snapshot)
		return err
	})
}

// MediaMoveMax is how many files one MoveMedia call moves at most: more
// than a page of the admin's library, few enough for one transaction.
const MediaMoveMax = 500

// MoveMedia moves the items ids into folder, a folder's ID, or nil for the
// top level (ADR 0044, phase 2). It is all or nothing: one transaction and
// one changeset, with a version per file that moves, so the Activity page
// shows the move as one entry. Each file is an update of the item, so
// @media hooks run for it as for a move from its dialog. Files already in
// the folder are left as they are. It returns how many files moved.
func (s *Store) MoveMedia(ctx context.Context, p access.Principal, ids []string, folder *string) (int, error) {
	if err := s.allowMedia(ctx, p, access.Update); err != nil {
		return 0, err
	}
	if s.media == nil {
		return 0, ErrNoMedia
	}
	var errs i18n.Problems
	seen := map[string]bool{}
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if !looksLikeUUID(id) {
			errs.Add("ids", i18n.M("server.media.moveIDs"))
			break
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	switch {
	case len(ids) == 0:
		errs.Add("ids", i18n.M("server.media.moveNone"))
	case len(unique) > MediaMoveMax:
		errs.Add("ids", i18n.M("server.media.moveTooMany", "count", MediaMoveMax))
	}
	if folder != nil && !looksLikeUUID(*folder) {
		errs.Add("folder", i18n.M("server.mediaFolders.folderInvalid"))
	}
	if errs != nil {
		return 0, NewInvalidError(errs)
	}
	moved := 0
	err := db.Transaction(version.InChangeset(ctx), func(ctx context.Context) error {
		ix, err := loadFolders(ctx)
		if err != nil {
			return err
		}
		if folder != nil {
			if _, ok := ix[*folder]; !ok {
				return invalidField("folder", i18n.M("server.mediaFolders.gone"))
			}
		}
		// Every file must still be there: a move that leaves some behind
		// would say it moved what it did not.
		found, err := db.Table(MediaTable).WhereIn("id", unique).Count(ctx)
		if err != nil {
			return err
		}
		if missing := len(unique) - found; missing > 0 {
			return invalidField("ids", i18n.M("server.media.moveGone", "count", missing))
		}
		for _, id := range unique {
			before, err := findMedia(ctx, id)
			if err != nil {
				return err
			}
			if sameFolder(before.FolderID, folder) {
				continue
			}
			if _, _, err := s.updateMedia(ctx, p, id, map[string]any{"folder": plain(folder)}, ix); err != nil {
				return err
			}
			moved++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return moved, nil
}

// folderNotEmpty says what is in a folder that cannot be deleted.
func folderNotEmpty(name string, files, folders int) i18n.Message {
	switch {
	case folders == 0:
		return i18n.M("server.mediaFolders.notEmptyFiles", "folder", name, "count", files)
	case files == 0:
		return i18n.M("server.mediaFolders.notEmptyFolders", "folder", name, "count", folders)
	}
	return i18n.M("server.mediaFolders.notEmpty", "folder", name,
		"files", i18n.M("server.mediaFolders.fileCount", "count", files),
		"folders", i18n.M("server.mediaFolders.folderCount", "count", folders))
}

// MediaFolderHistory returns a folder's versions, newest first.
func (s *Store) MediaFolderHistory(ctx context.Context, p access.Principal, id string) ([]version.Version, error) {
	if p.Kind == access.Guest {
		return nil, &DeniedError{Decision: guestHistory}
	}
	if err := s.allowMedia(ctx, p, access.Read); err != nil {
		return nil, err
	}
	versions, err := version.List(ctx, access.MediaFolders, id)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	return recordVersions(versions), nil
}

// folderFilter narrows a list of the library to q's folder.
func folderFilter(ctx context.Context, query *db.Query, folder string, deep bool) (*db.Query, error) {
	switch folder {
	case "":
		return query, nil
	case MediaRoot:
		if deep {
			return query, nil
		}
		return query.WhereNull("folder_id"), nil
	}
	ix, err := loadFolders(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := ix[folder]; !ok {
		return nil, invalidField("folder", i18n.M("server.mediaFolders.gone"))
	}
	if deep {
		return query.WhereIn("folder_id", ix.subtree(folder)), nil
	}
	return query.WhereEq("folder_id", folder), nil
}

// MediaRoot names the library's root in MediaQuery.Folder: the files in
// no folder.
const MediaRoot = "root"

// sameFolder reports whether two folder IDs are the same place.
func sameFolder(a, b *string) bool { return deref(a) == deref(b) }

// folderValue reads an item's "folder": a folder's ID, or nil for the
// root.
func folderValue(raw any) (*string, bool) {
	if raw == nil {
		return nil, true
	}
	if p, ok := raw.(*string); ok {
		// As a hook may leave it in Event.Values.
		if p == nil {
			return nil, true
		}
		raw = *p
	}
	s, ok := raw.(string)
	if !ok || !looksLikeUUID(s) {
		return nil, false
	}
	return &s, true
}
