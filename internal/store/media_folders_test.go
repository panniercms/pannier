package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// Folders in the media library (ADR 0044).

func mkFolder(ctx context.Context, t *testing.T, s *store.Store, input map[string]any) string {
	t.Helper()
	rec, err := s.CreateMediaFolder(ctx, editor, input)
	if err != nil {
		t.Fatal(err)
	}
	return rec["id"].(string)
}

func folderOf(item store.Record) map[string]any {
	f, _ := item["folder"].(map[string]any)
	return f
}

func TestMediaFoldersCreateRenameMove(t *testing.T) {
	ctx, s, _ := setupMedia(t)

	campaigns := mkFolder(ctx, t, s, map[string]any{"name": "  Campaigns "})
	y2027 := mkFolder(ctx, t, s, map[string]any{"name": "2027", "parent": campaigns})
	spring := mkFolder(ctx, t, s, map[string]any{"name": "Spring", "parent": y2027})
	logos := mkFolder(ctx, t, s, map[string]any{"name": "Logos"})

	// Names: required, unique among siblings ignoring case, no slashes.
	for _, tc := range []struct {
		input map[string]any
		field string
	}{
		{map[string]any{"name": ""}, "name"},
		{map[string]any{}, "name"},
		{map[string]any{"name": "a/b"}, "name"},
		{map[string]any{"name": strings.Repeat("x", 101)}, "name"},
		{map[string]any{"name": "campaigns"}, "name"},
		{map[string]any{"name": "X", "parent": "0192e2b4-0000-7000-8000-000000000000"}, "parent"},
		{map[string]any{"name": "X", "parent": "nope"}, "parent"},
		{map[string]any{"name": "X", "colour": "red"}, "colour"},
	} {
		if _, err := s.CreateMediaFolder(ctx, editor, tc.input); !isInvalid(err, tc.field) {
			t.Errorf("%v: %v", tc.input, err)
		}
	}
	// The same name in another folder is fine.
	mkFolder(ctx, t, s, map[string]any{"name": "spring", "parent": campaigns})

	// A viewer reads the tree but changes nothing.
	if _, err := s.CreateMediaFolder(ctx, viewer, map[string]any{"name": "Nope"}); err == nil {
		t.Error("a viewer created a folder")
	}
	folders, err := s.MediaFolders(ctx, viewer)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range folders {
		paths = append(paths, strings.Join(f["path"].([]string), "/"))
	}
	if want := []string{"Campaigns", "Campaigns/2027", "Campaigns/2027/Spring", "Campaigns/spring", "Logos"}; !slices.Equal(paths, want) {
		t.Errorf("tree = %v, want %v", paths, want)
	}

	// A file in Spring shows its folder's path, which follows a rename.
	item, err := s.UploadMedia(ctx, editor, file("tulips.png", "image/png", "png", pngBytes(t, 4, 4)), map[string]any{"folder": spring})
	if err != nil {
		t.Fatal(err)
	}
	if f := folderOf(item); f["id"] != spring || !slices.Equal(f["path"].([]string), []string{"Campaigns", "2027", "Spring"}) {
		t.Fatalf("folder = %v", item["folder"])
	}
	url := item["url"]
	if _, err := s.UpdateMediaFolder(ctx, editor, y2027, map[string]any{"name": "Year 2027"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetMedia(ctx, viewer, item["id"].(string))
	if p := folderOf(got)["path"].([]string); !slices.Equal(p, []string{"Campaigns", "Year 2027", "Spring"}) {
		t.Errorf("path after rename = %v", p)
	}

	// Moving: not into itself or below, nor past the depth limit.
	if _, err := s.UpdateMediaFolder(ctx, editor, campaigns, map[string]any{"parent": spring}); !isInvalid(err, "parent") {
		t.Errorf("into a folder below: %v", err)
	}
	if _, err := s.UpdateMediaFolder(ctx, editor, campaigns, map[string]any{"parent": campaigns}); !isInvalid(err, "parent") {
		t.Errorf("into itself: %v", err)
	}
	if _, err := s.UpdateMediaFolder(ctx, editor, y2027, map[string]any{"parent": logos}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetMedia(ctx, viewer, item["id"].(string))
	if p := folderOf(got)["path"].([]string); !slices.Equal(p, []string{"Logos", "Year 2027", "Spring"}) {
		t.Errorf("path after move = %v", p)
	}
	if got["url"] != url {
		t.Errorf("moving a folder changed a file's address: %v, was %v", got["url"], url)
	}
	// A sibling's name, ignoring case, is taken.
	if _, err := s.UpdateMediaFolder(ctx, editor, logos, map[string]any{"name": "CAMPAIGNS"}); !isInvalid(err, "name") {
		t.Errorf("rename to a sibling's name: %v", err)
	}

	// Each change is a version under @media-folders.
	versions, err := version.List(ctx, access.MediaFolders, y2027)
	if err != nil || len(versions) != 3 || versions[0].Op != version.Updated || !slices.Equal(versions[0].Changed, []string{"parent"}) {
		t.Fatalf("versions = %+v %v", versions, err)
	}
	if history, err := s.MediaFolderHistory(ctx, editor, y2027); err != nil || len(history) != 3 {
		t.Errorf("history = %d %v", len(history), err)
	}
}

func TestMediaFoldersDepthLimit(t *testing.T) {
	ctx, s, _ := setupMedia(t)
	var parent any
	var ids []string
	for i := range store.MediaFolderMaxDepth {
		id := mkFolder(ctx, t, s, map[string]any{"name": "Level " + string(rune('A'+i)), "parent": parent})
		ids = append(ids, id)
		parent = id
	}
	if _, err := s.CreateMediaFolder(ctx, editor, map[string]any{"name": "Too deep", "parent": parent}); !isInvalid(err, "parent") {
		t.Errorf("a ninth level: %v", err)
	}
	// Moving a folder with one level under it to depth 8 is refused too.
	other := mkFolder(ctx, t, s, map[string]any{"name": "Other"})
	mkFolder(ctx, t, s, map[string]any{"name": "Inside", "parent": other})
	if _, err := s.UpdateMediaFolder(ctx, editor, other, map[string]any{"parent": ids[6]}); !isInvalid(err, "parent") {
		t.Errorf("a move past the limit: %v", err)
	}
	if _, err := s.UpdateMediaFolder(ctx, editor, other, map[string]any{"parent": ids[5]}); err != nil {
		t.Errorf("a move to the limit: %v", err)
	}
}

func TestMediaFoldersListAndMoveFiles(t *testing.T) {
	ctx, s, disk := setupMedia(t)
	campaigns := mkFolder(ctx, t, s, map[string]any{"name": "Campaigns"})
	spring := mkFolder(ctx, t, s, map[string]any{"name": "Spring", "parent": campaigns})

	upload := func(name, folder string) string {
		input := map[string]any{}
		if folder != "" {
			input["folder"] = folder
		}
		item, err := s.UploadMedia(ctx, editor, file(name, "image/png", "png", pngBytes(t, 2, 2)), input)
		if err != nil {
			t.Fatal(err)
		}
		return item["id"].(string)
	}
	top := upload("top.png", "")
	brief := upload("brief.png", campaigns)
	tulips := upload("tulips.png", spring)

	if _, err := s.UploadMedia(ctx, editor, file("x.png", "image/png", "png", pngBytes(t, 1, 1)), map[string]any{"folder": "0192e2b4-0000-7000-8000-000000000000"}); !isInvalid(err, "folder") {
		t.Errorf("an upload to a missing folder: %v", err)
	}
	if disk.count() != 3 {
		t.Errorf("a refused upload left its file: %d files", disk.count())
	}

	ids := func(q store.MediaQuery) []string {
		t.Helper()
		page, err := s.ListMedia(ctx, viewer, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, item := range page.Items {
			out = append(out, item["id"].(string))
		}
		slices.Sort(out)
		return out
	}
	sorted := func(v ...string) []string { slices.Sort(v); return v }
	for name, tc := range map[string]struct {
		q    store.MediaQuery
		want []string
	}{
		"whole library":      {store.MediaQuery{}, sorted(top, brief, tulips)},
		"root":               {store.MediaQuery{Folder: store.MediaRoot}, sorted(top)},
		"root, deep":         {store.MediaQuery{Folder: store.MediaRoot, Deep: true}, sorted(top, brief, tulips)},
		"campaigns":          {store.MediaQuery{Folder: campaigns}, sorted(brief)},
		"campaigns, deep":    {store.MediaQuery{Folder: campaigns, Deep: true}, sorted(brief, tulips)},
		"search in folder":   {store.MediaQuery{Folder: campaigns, Deep: true, Search: "tulip"}, sorted(tulips)},
		"search not outside": {store.MediaQuery{Folder: spring, Deep: true, Search: "top"}, nil},
	} {
		if got := ids(tc.q); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if _, err := s.ListMedia(ctx, viewer, store.MediaQuery{Folder: "0192e2b4-0000-7000-8000-000000000000"}); !isInvalid(err, "folder") {
		t.Errorf("listing a missing folder: %v", err)
	}

	// Moving a file is a version that changes "folder" and nothing on disk.
	before, _ := s.GetMedia(ctx, viewer, top)
	moved, err := s.UpdateMedia(ctx, editor, top, map[string]any{"folder": spring})
	if err != nil {
		t.Fatal(err)
	}
	if folderOf(moved)["id"] != spring || moved["_version"] != int64(2) || moved["url"] != before["url"] {
		t.Errorf("moved = %v", moved)
	}
	if h, _ := s.MediaHistory(ctx, viewer, top); !slices.Equal(h[0].Changed, []string{"folder"}) {
		t.Errorf("changed = %v", h[0].Changed)
	}
	if same, _ := s.UpdateMedia(ctx, editor, top, map[string]any{"folder": spring}); same["_version"] != int64(2) {
		t.Errorf("moving to the same folder made a version")
	}
	if back, err := s.UpdateMedia(ctx, editor, top, map[string]any{"folder": nil}); err != nil || back["folder"] != nil {
		t.Errorf("to the top level: %v %v", back["folder"], err)
	}
	for _, bad := range []any{"nope", 12, "0192e2b4-0000-7000-8000-000000000000"} {
		if _, err := s.UpdateMedia(ctx, editor, top, map[string]any{"folder": bad}); !isInvalid(err, "folder") {
			t.Errorf("folder %v: %v", bad, err)
		}
	}
	if _, err := s.UpdateMedia(ctx, viewer, top, map[string]any{"folder": spring}); err == nil {
		t.Error("a viewer moved a file")
	}

	counts, err := s.MediaFolderCounts(ctx, viewer)
	if err != nil || counts[""] != 1 || counts[campaigns] != 1 || counts[spring] != 1 {
		t.Errorf("counts = %v %v", counts, err)
	}
}

func TestMediaFoldersDelete(t *testing.T) {
	ctx, s, disk := setupMedia(t)
	campaigns := mkFolder(ctx, t, s, map[string]any{"name": "Campaigns"})
	spring := mkFolder(ctx, t, s, map[string]any{"name": "Spring", "parent": campaigns})
	// A folder inside Spring with Spring's own name may move up into its
	// place.
	inner := mkFolder(ctx, t, s, map[string]any{"name": "spring", "parent": spring})
	empty := mkFolder(ctx, t, s, map[string]any{"name": "Empty"})
	var files []string
	for _, name := range []string{"a.png", "b.png"} {
		item, err := s.UploadMedia(ctx, editor, file(name, "image/png", "png", pngBytes(t, 2, 2)), map[string]any{"folder": spring})
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, item["id"].(string))
	}

	if err := s.DeleteMediaFolder(ctx, viewer, empty, false); err == nil {
		t.Error("a viewer deleted a folder")
	}
	if err := s.DeleteMediaFolder(ctx, editor, empty, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMediaFolder(ctx, editor, empty, false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}

	// Not empty: refused, saying what is inside.
	var conflict *store.ConflictError
	if err := s.DeleteMediaFolder(ctx, editor, spring, false); !errors.As(err, &conflict) ||
		conflict.Message != "Spring has 2 files and 1 folder. Move or delete them first." {
		t.Fatalf("deleting a folder with files: %v", err)
	}

	// Moving the contents up: the files and the folder go to Campaigns, in
	// one changeset, and no file is deleted.
	if err := s.DeleteMediaFolder(ctx, editor, spring, true); err != nil {
		t.Fatal(err)
	}
	if disk.count() != 2 {
		t.Errorf("deleting a folder deleted files: %d left", disk.count())
	}
	for _, id := range files {
		item, err := s.GetMedia(ctx, viewer, id)
		if err != nil || folderOf(item)["id"] != campaigns {
			t.Errorf("%s: folder %v %v", id, item["folder"], err)
		}
	}
	f, err := s.MediaFolder(ctx, viewer, inner)
	if err != nil || f["parent"] != campaigns || !slices.Equal(f["path"].([]string), []string{"Campaigns", "spring"}) {
		t.Errorf("inner = %v %v", f, err)
	}
	deleted, err := version.List(ctx, access.MediaFolders, spring)
	if err != nil || deleted[0].Op != version.Deleted {
		t.Fatalf("versions: %v %v", deleted, err)
	}
	moved, _ := version.List(ctx, access.Media, files[0])
	if moved[0].ChangesetID != deleted[0].ChangesetID {
		t.Error("the move and the delete are not one changeset")
	}

	// A clash in the parent rolls everything back.
	clash := mkFolder(ctx, t, s, map[string]any{"name": "Clash", "parent": campaigns})
	mkFolder(ctx, t, s, map[string]any{"name": "Clash"})
	if err := s.DeleteMediaFolder(ctx, editor, campaigns, true); !errors.As(err, &conflict) {
		t.Fatalf("a clash: %v", err)
	}
	if _, err := s.MediaFolder(ctx, viewer, campaigns); err != nil {
		t.Errorf("a refused delete removed the folder: %v", err)
	}
	if f, _ := s.MediaFolder(ctx, viewer, clash); f["parent"] != campaigns {
		t.Errorf("a refused delete moved a folder: %v", f["parent"])
	}
}

// Moving many files at once (ADR 0044, phase 2): all or nothing, one
// changeset, a version per file that moves, and hooks for each.
func TestMoveMedia(t *testing.T) {
	var hooked []string
	refuse := ""
	ctx, s, _ := setupMedia(t, store.WithHooks(access.Media, store.Hooks{
		Ops: []version.Op{version.Updated},
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			if e.Previous["filename"] == refuse {
				return errors.New("not this one")
			}
			return nil
		},
		AfterWrite: func(_ context.Context, e store.Event) {
			hooked = append(hooked, e.Record["filename"].(string))
		},
	}))
	spring := mkFolder(ctx, t, s, map[string]any{"name": "Spring"})
	logos := mkFolder(ctx, t, s, map[string]any{"name": "Logos"})
	upload := func(name, folder string) string {
		input := map[string]any{}
		if folder != "" {
			input["folder"] = folder
		}
		item, err := s.UploadMedia(ctx, editor, file(name, "image/png", "png", pngBytes(t, 2, 2)), input)
		if err != nil {
			t.Fatal(err)
		}
		return item["id"].(string)
	}
	a, b, c := upload("a.png", ""), upload("b.png", ""), upload("c.png", spring)

	// Validation and permissions first; nothing moves.
	missing := "0192e2b4-0000-7000-8000-000000000000"
	for _, tc := range []struct {
		ids    []string
		folder *string
		field  string
	}{
		{nil, &spring, "ids"},
		{[]string{"nope"}, &spring, "ids"},
		{[]string{a, missing}, &spring, "ids"},
		{[]string{a}, &missing, "folder"},
		{[]string{a}, ptr("nope"), "folder"},
	} {
		if _, err := s.MoveMedia(ctx, editor, tc.ids, tc.folder); !isInvalid(err, tc.field) {
			t.Errorf("%v to %v: %v", tc.ids, tc.folder, err)
		}
	}
	many := make([]string, store.MediaMoveMax+1)
	for i := range many {
		many[i] = fmt.Sprintf("0192e2b4-0000-7000-8000-%012d", i)
	}
	if _, err := s.MoveMedia(ctx, editor, many, &spring); !isInvalid(err, "ids") {
		t.Errorf("too many: %v", err)
	}
	if _, err := s.MoveMedia(ctx, viewer, []string{a}, &spring); err == nil {
		t.Error("a viewer moved files")
	}

	// A hook that refuses one file refuses the whole move.
	refuse = "b.png"
	if _, err := s.MoveMedia(ctx, editor, []string{a, b}, &logos); err == nil {
		t.Error("a refused move went through")
	}
	if got, _ := s.GetMedia(ctx, viewer, a); folderOf(got) != nil {
		t.Errorf("a moved although the move was refused: %v", folderOf(got))
	}
	refuse, hooked = "", nil

	// Duplicates count once; a file already there stays as it is.
	n, err := s.MoveMedia(ctx, editor, []string{a, b, a, c}, &spring)
	if err != nil || n != 2 {
		t.Fatalf("moved %d: %v", n, err)
	}
	if !slices.Equal(hooked, []string{"a.png", "b.png"}) {
		t.Errorf("hooks ran for %v", hooked)
	}
	va, _ := version.List(ctx, access.Media, a)
	vb, _ := version.List(ctx, access.Media, b)
	vc, _ := version.List(ctx, access.Media, c)
	if len(vc) != 1 || va[0].ChangesetID != vb[0].ChangesetID || !slices.Equal(va[0].Changed, []string{"folder"}) {
		t.Errorf("versions: a %v, b %v, c %d", va[0], vb[0], len(vc))
	}
	for _, id := range []string{a, b, c} {
		if got, _ := s.GetMedia(ctx, viewer, id); folderOf(got)["id"] != spring {
			t.Errorf("%s is in %v", id, folderOf(got))
		}
	}

	// And back to the top level.
	if n, err := s.MoveMedia(ctx, editor, []string{a, b, c}, nil); err != nil || n != 3 {
		t.Fatalf("to the top: %d %v", n, err)
	}
	if got, _ := s.GetMedia(ctx, viewer, c); got["folder"] != nil {
		t.Errorf("c is in %v", got["folder"])
	}
}

func ptr(s string) *string { return &s }

// An upload names its folder by path (schema.UploadFolder, ADR 0044, phase
// 3): the folders are made on the first upload, in the same transaction,
// each a version; later uploads find them, comparing names without case.
func TestUploadMediaFolderPath(t *testing.T) {
	ctx, s, _ := setupMedia(t)
	png := pngBytes(t, 4, 4)

	first, err := s.UploadMedia(ctx, editor, file("a.png", "image/png", "png", png), map[string]any{"folder_path": "Campaigns / Spring"})
	if err != nil {
		t.Fatal(err)
	}
	f := folderOf(first)
	if f == nil || !slices.Equal(f["path"].([]string), []string{"Campaigns", "Spring"}) {
		t.Fatalf("folder = %v", f)
	}
	folders, err := s.MediaFolders(ctx, editor)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 {
		t.Fatalf("%d folders, want 2", len(folders))
	}
	// One changeset: the folders made and the file.
	uploaded, err := version.List(ctx, access.Media, first["id"].(string))
	if err != nil || len(uploaded) != 1 {
		t.Fatalf("file's history %v, %v", uploaded, err)
	}
	for _, folder := range folders {
		history, err := version.List(ctx, access.MediaFolders, folder["id"].(string))
		if err != nil || len(history) != 1 || history[0].Op != version.Created {
			t.Errorf("%v: history %v, %v", folder["path"], history, err)
			continue
		}
		if history[0].ChangesetID != uploaded[0].ChangesetID {
			t.Errorf("%v: changeset %s, the file's %s", folder["path"], history[0].ChangesetID, uploaded[0].ChangesetID)
		}
	}

	// The same path in another case finds the same folder; one level of it
	// is a folder of its own.
	second, err := s.UploadMedia(ctx, editor, file("b.png", "image/png", "png", png), map[string]any{"folder_path": "campaigns/SPRING"})
	if err != nil {
		t.Fatal(err)
	}
	if folderOf(second)["id"] != f["id"] {
		t.Errorf("second upload went to %v, want %v", folderOf(second), f)
	}
	third, err := s.UploadMedia(ctx, editor, file("c.png", "image/png", "png", png), map[string]any{"folder_path": "Campaigns"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(folderOf(third)["path"].([]string), []string{"Campaigns"}) {
		t.Errorf("third = %v", folderOf(third))
	}
	if folders, _ := s.MediaFolders(ctx, editor); len(folders) != 2 {
		t.Errorf("%d folders after finding them, want 2", len(folders))
	}

	// A bad path, or both a folder and a path, is refused and makes nothing.
	spring := f["id"].(string)
	for _, input := range []map[string]any{
		{"folder_path": ""},
		{"folder_path": "a//b"},
		{"folder_path": strings.Repeat("a/", 9) + "a"},
		{"folder_path": strings.Repeat("x", 101)},
		{"folder_path": 3},
		{"folder_path": "Other", "folder": spring},
	} {
		if _, err := s.UploadMedia(ctx, editor, file("d.png", "image/png", "png", png), input); !isInvalid(err, "folder_path") {
			t.Errorf("%v: %v", input, err)
		}
	}
	if folders, _ := s.MediaFolders(ctx, editor); len(folders) != 2 {
		t.Errorf("%d folders after refused uploads, want 2", len(folders))
	}

	// A role that cannot upload makes no folder either.
	if _, err := s.UploadMedia(ctx, viewer, file("f.png", "image/png", "png", png), map[string]any{"folder_path": "Viewer"}); err == nil {
		t.Error("a viewer uploaded")
	}

	// MediaFolderAt finds a folder for a reader, and makes one only for
	// someone who may create.
	at, err := s.MediaFolderAt(ctx, viewer, "CAMPAIGNS/spring")
	if err != nil || at["id"] != spring {
		t.Errorf("MediaFolderAt = %v, %v", at, err)
	}
	var denied *store.DeniedError
	if _, err := s.MediaFolderAt(ctx, viewer, "Logos"); !errors.As(err, &denied) {
		t.Errorf("viewer made a folder: %v", err)
	}
	logos, err := s.MediaFolderAt(ctx, editor, "Logos")
	if err != nil || !slices.Equal(logos["path"].([]string), []string{"Logos"}) {
		t.Errorf("MediaFolderAt = %v, %v", logos, err)
	}
}
