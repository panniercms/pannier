package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // Images are read from GIF,
	_ "image/jpeg" // JPEG,
	_ "image/png"  // PNG
	"io"
	"iter"
	"log/slog"
	"maps"
	"math"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"
	_ "golang.org/x/image/webp" // and WebP files.

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// The media library is one table of files (ADR 0021). Its items are not a
// collection, but they are checked, written and versioned the same way:
// permission, validation, row and version in one transaction.

// MediaDisk is where the media library keeps its files and their
// variants. Pannier adapts Laravel Go's *storage.Disk to it; tests may use
// any implementation.
type MediaDisk interface {
	WriteStream(ctx context.Context, path string, r io.Reader) error
	// ReadStream opens a file for reading. A missing file is an error that
	// matches fs.ErrNotExist.
	ReadStream(ctx context.Context, path string) (io.ReadCloser, error)
	Exists(ctx context.Context, path string) (bool, error)
	// Files lists every file under directory, at any depth, by its full
	// path on the disk.
	Files(ctx context.Context, directory string) iter.Seq2[string, error]
	Delete(ctx context.Context, path string) error
	// DeleteDirectory deletes a directory and everything in it. A missing
	// directory is not an error.
	DeleteDirectory(ctx context.Context, path string) error
	URL(ctx context.Context, path string) (string, error)
}

// MediaOptions configure the media library.
type MediaOptions struct {
	// Disk stores the files.
	Disk MediaDisk
	// DiskName is recorded with each item, so a later move to another disk
	// knows where every file is.
	DiskName string
	// Types lists the accepted MIME types, judged from the file's bytes. It
	// defaults to DefaultMediaTypes.
	Types []string
	// MaxSize is the largest accepted file in bytes. It defaults to
	// DefaultMediaMaxSize.
	MaxSize int64

	// Presets are the sizes images are resized to (ADR 0026). The built-in
	// thumbnail is added unless listed; see ResolvePresets.
	Presets []ImagePreset
	// MaxPixels is the largest image, in pixels, that gets variants. It
	// defaults to DefaultImageMaxPixels.
	MaxPixels int
	// Workers is how many variants are made at once. It defaults to
	// DefaultImageWorkers.
	Workers int
	// Encoder writes the formats Pannier does not, such as WebP.
	Encoder ImageEncoder
	// VariantURL returns the public URL of a path under the API, such as
	// "media/<id>/variants/card/<token>.jpg". It defaults to a path under
	// /api/v1.
	VariantURL func(ctx context.Context, path string) string
}

// DefaultMediaTypes are the file types the library accepts unless told
// otherwise. SVG and HTML are left out on purpose: browsers run the scripts
// they can hold, and the files are served from the site's own domain.
var DefaultMediaTypes = []string{
	"image/jpeg", "image/png", "image/gif", "image/webp", "image/avif",
	"application/pdf", "video/mp4", "video/webm", "audio/mpeg",
}

// DefaultMediaMaxSize is 16 MiB, Laravel Go's default upload limit.
const DefaultMediaMaxSize = 16 << 20

// WithMedia sets up the media library. It panics when the presets are not
// valid; check them first with ResolvePresets to get an error instead.
func WithMedia(o MediaOptions) Option {
	return func(s *Store) {
		if len(o.Types) == 0 {
			o.Types = DefaultMediaTypes
		}
		if o.MaxSize <= 0 {
			o.MaxSize = DefaultMediaMaxSize
		}
		presets, err := ResolvePresets(o.Presets, o.Encoder)
		if err != nil {
			panic(err)
		}
		o.Presets = presets
		if o.MaxPixels <= 0 {
			o.MaxPixels = DefaultImageMaxPixels
		}
		if o.Workers <= 0 {
			o.Workers = DefaultImageWorkers
		}
		if o.VariantURL == nil {
			o.VariantURL = func(_ context.Context, p string) string { return "/api/v1/" + p }
		}
		s.media = &o
		s.workers = make(chan struct{}, o.Workers)
	}
}

// MediaLimits returns the accepted types and the largest file size, for
// an upload form to check before sending. ok is false without a library.
func (s *Store) MediaLimits() (types []string, maxSize int64, ok bool) {
	if s.media == nil {
		return nil, 0, false
	}
	return slices.Clone(s.media.Types), s.media.MaxSize, true
}

// MediaFile is an uploaded file. The HTTP layer fills it in from the
// request. ContentType and Extension must come from the file's bytes, never
// from the name the client sent.
type MediaFile struct {
	// Name is the file name the client sent. It is shown to editors and
	// never used as a path.
	Name        string
	ContentType string
	// Extension is the extension that matches ContentType, without a dot.
	Extension string
	Size      int64
	Open      func() (io.ReadSeekCloser, error)
}

// ErrNoMedia is returned when the store has no media library.
var ErrNoMedia = errors.New("store: the media library is not set up")

// MediaTable is the media library's table.
var MediaTable = brand.Table("media")

// MediaMigration creates the media library's table.
var MediaMigration = db.Migration{
	Name: "2026_12_07_000010_create_pannier_media_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, MediaTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.BigInteger("version")
			table.String("disk").Length(64)
			table.String("path").Length(512)
			table.String("filename").Length(255)
			table.String("mime_type").Length(127).Index()
			table.BigInteger("size")
			table.Integer("width").Nullable()
			table.Integer("height").Nullable()
			table.String("alt").Length(500).Nullable()
			table.Timestamp("created_at").Index()
			table.Timestamp("updated_at")
			table.String("created_by").Length(100).Nullable()
			table.String("updated_by").Length(100).Nullable()
		})
	},
}

// MediaFocalMigration adds the focal point to the media library's table
// (ADR 0026), and whether each image has transparent pixels, which decides
// the format of its variants without reading the file.
var MediaFocalMigration = db.Migration{
	Name: "2026_12_08_000051_add_focal_point_to_pannier_media",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, MediaTable, func(table *schema.Blueprint) {
			table.Double("focal_x").Nullable()
			table.Double("focal_y").Nullable()
			table.Boolean("transparent").Nullable()
		})
	},
}

// mediaRow is a row of the media table.
type mediaRow struct {
	ID          string
	Version     int64
	Disk        string
	Path        string
	Filename    string
	MimeType    string
	Size        int64
	Width       *int64
	Height      *int64
	Alt         *string
	Caption     *string
	FocalX      *float64
	FocalY      *float64
	Transparent *bool
	FolderID    *string `db:"folder_id"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	CreatedBy   *string
	UpdatedBy   *string
}

// focal returns the row's focal point, or nil for the centre.
func (r mediaRow) focal() *FocalPoint {
	if r.FocalX == nil || r.FocalY == nil {
		return nil
	}
	return &FocalPoint{X: *r.FocalX, Y: *r.FocalY}
}

// mediaRecord turns a row into what the API returns. The URLs are worked
// out now, from the disk and the presets, so moving to a CDN or changing a
// preset changes every URL at once; the folder's path too, so renaming a
// folder is one write.
func (s *Store) mediaRecord(ctx context.Context, r mediaRow) Record {
	return s.mediaRecordIn(ctx, r, nil)
}

// mediaRecordIn is mediaRecord with the folders read already; nil reads
// them when the item is in a folder.
func (s *Store) mediaRecordIn(ctx context.Context, r mediaRow, folders folderIndex) Record {
	rec := s.mediaBase(ctx, r)
	rec["folder"] = nil
	if r.FolderID != nil {
		if folders == nil {
			folders, _ = loadFolders(ctx)
		}
		rec["folder"] = folders.ref(r.FolderID)
	}
	return rec
}

// mediaBase is mediaRecord without the folder, for an expanded media field
// or a link, which do not show it.
func (s *Store) mediaBase(ctx context.Context, r mediaRow) Record {
	rec := Record{
		"id":                       r.ID,
		pannierschema.VersionKey:   r.Version,
		"filename":                 r.Filename,
		"mime_type":                r.MimeType,
		"size":                     r.Size,
		"width":                    plainInt(r.Width),
		"height":                   plainInt(r.Height),
		"alt":                      plain(r.Alt),
		"caption":                  plain(r.Caption),
		"focal_point":              nil,
		"url":                      nil,
		"variants":                 s.variantsRecord(ctx, r),
		pannierschema.CreatedAtKey: plain(r.CreatedAt),
		pannierschema.UpdatedAtKey: plain(r.UpdatedAt),
		pannierschema.CreatedByKey: plain(r.CreatedBy),
		pannierschema.UpdatedByKey: plain(r.UpdatedBy),
	}
	if f := r.focal(); f != nil {
		rec["focal_point"] = map[string]any{"x": f.X, "y": f.Y}
	}
	if s.media != nil {
		if url, err := s.media.Disk.URL(ctx, r.Path); err == nil {
			rec["url"] = url
		}
	}
	return rec
}

// mediaSnapshot is what a version of an item holds: its record without
// the variants, which are derived from the rest, with the system fields
// under their column names, as a record's snapshot has them (clean).
func (s *Store) mediaSnapshot(ctx context.Context, r mediaRow) (Record, error) {
	return s.mediaSnapshotIn(ctx, r, nil)
}

// mediaSnapshotIn is mediaSnapshot with the folders read already. With
// locales, the alt text and caption are objects keyed by every locale, as
// a localized field's are in a record's snapshot (ADR 0029).
func (s *Store) mediaSnapshotIn(ctx context.Context, r mediaRow, folders folderIndex) (Record, error) {
	rec := s.mediaRecordIn(ctx, r, folders)
	delete(rec, "variants")
	if err := s.mediaSnapshotTexts(ctx, rec, r); err != nil {
		return nil, err
	}
	return clean(rec), nil
}

// mediaRecordFor is mediaRecord without the system fields that name who
// made the item when hide is true (see readMedia).
func (s *Store) mediaRecordFor(ctx context.Context, r mediaRow, hide bool, folders folderIndex) Record {
	rec := s.mediaRecordIn(ctx, r, folders)
	if hide {
		for _, key := range pannierschema.AuthorKeys {
			delete(rec, key)
		}
	}
	return rec
}

// readMedia returns an error unless p may read the media library, and
// reports whether who made each item is hidden from p, as it is for a
// record (HidesPrivate).
func (s *Store) readMedia(ctx context.Context, p access.Principal) (bool, error) {
	d := s.decide(ctx, p, access.Read, access.Media)
	if !d.Allowed {
		return false, &DeniedError{Decision: d}
	}
	return HidesPrivate(p, d), nil
}

func plainInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

// MediaQuery filters the media library.
type MediaQuery struct {
	// Search matches file names and alt text.
	Search string
	// Type keeps items whose MIME type starts with it, such as "image/".
	Type string
	// Sort names the order, one of MediaSorts, with a leading "-" for
	// descending; empty (or unknown) is newest first.
	Sort string
	// Folder keeps one folder's items, by its ID, or MediaRoot's (the
	// files in no folder). Empty is the whole library.
	Folder string
	// Deep includes the items of the folders under Folder; at MediaRoot,
	// the whole library.
	Deep   bool
	Limit  int
	Offset int
	// Locale and NoFallback give the alt text and caption in a locale, as
	// ReadOptions does for a record's localized fields: along the
	// locale's chain, or only its own with NoFallback, or every locale's
	// with schema.AllLocales. Empty is the default locale.
	Locale     string
	NoFallback bool
}

// MediaSorts are the orders ListMedia takes, by the key MediaQuery.Sort
// names them with. A file name sorts ignoring case; "pixels" sorts by
// width times height, a file with no size counting as the smallest.
var MediaSorts = map[string]string{
	"filename":    "lower(filename)",
	"mime_type":   "mime_type",
	"size":        "size",
	"pixels":      "coalesce(width * height, -1)",
	"_created_at": "created_at",
}

// orderMedia orders q by sort, then newest first as a tiebreak.
func orderMedia(q *db.Query, sort string) *db.Query {
	key, desc := strings.CutPrefix(sort, "-")
	if expr, ok := MediaSorts[key]; ok {
		dir := " asc"
		if desc {
			dir = " desc"
		}
		q = q.OrderByRaw(expr + dir)
	}
	return q.OrderByDesc("created_at").OrderByDesc("id")
}

// ListMedia returns one page of the media library, in q.Sort's order.
func (s *Store) ListMedia(ctx context.Context, p access.Principal, q MediaQuery) (Page, error) {
	hide, err := s.readMedia(ctx, p)
	if err != nil {
		return Page{}, err
	}
	if q.Limit <= 0 || q.Limit > 100 {
		q.Limit = 40
	}
	q.Offset = max(q.Offset, 0)
	view, err := s.viewOf(q.Locale, !q.NoFallback)
	if err != nil {
		return Page{}, err
	}
	query := db.Table(MediaTable)
	if q.Search != "" {
		// File names, and alt text and captions in every locale.
		query = s.whereMediaText(query, "%"+escapeLike(q.Search)+"%")
	}
	if q.Type != "" {
		// MIME types are stored in lower case, and compared ignoring case.
		query = whereLike(query, escapeLike(q.Type)+"%", "mime_type")
	}
	query, err = folderFilter(ctx, query, q.Folder, q.Deep)
	if err != nil {
		return Page{}, err
	}
	total, err := query.Count(ctx)
	if err != nil {
		return Page{}, err
	}
	var rows []mediaRow
	if err := orderMedia(query, q.Sort).Limit(q.Limit).Offset(q.Offset).GetInto(ctx, &rows); err != nil {
		return Page{}, err
	}
	folders, err := loadFolders(ctx)
	if err != nil {
		return Page{}, err
	}
	texts, err := s.textsOf(ctx, rows, view)
	if err != nil {
		return Page{}, err
	}
	items := make([]Record, len(rows))
	for i, r := range rows {
		items[i] = s.mediaRecordFor(ctx, r, hide, folders)
		s.localizeMedia(items[i], r, texts, view)
	}
	return Page{Items: items, Total: total, Limit: q.Limit, Offset: q.Offset}, nil
}

// GetMedia returns one item of the media library. Options, when given,
// choose the locale of its alt text and caption (Locale and NoFallback);
// the default locale's without.
func (s *Store) GetMedia(ctx context.Context, p access.Principal, id string, opts ...ReadOptions) (Record, error) {
	hide, err := s.readMedia(ctx, p)
	if err != nil {
		return nil, err
	}
	view, err := s.mediaView(opts)
	if err != nil {
		return nil, err
	}
	r, err := findMedia(ctx, id)
	if err != nil {
		return nil, err
	}
	texts, err := s.textsOf(ctx, []mediaRow{r}, view)
	if err != nil {
		return nil, err
	}
	rec := s.mediaRecordFor(ctx, r, hide, nil)
	s.localizeMedia(rec, r, texts, view)
	return rec, nil
}

// mediaView returns the locale view read options ask for, nil for the
// default locale.
func (s *Store) mediaView(opts []ReadOptions) (*localeView, error) {
	if len(opts) == 0 {
		return nil, nil
	}
	return s.viewOf(opts[0].Locale, !opts[0].NoFallback)
}

// GetMediaItems returns the items with these IDs, by ID. Missing IDs are
// left out. Options choose the locale of their texts, as for GetMedia; the
// other locales' texts cost one more query, whatever the number of items.
func (s *Store) GetMediaItems(ctx context.Context, p access.Principal, ids []string, opts ...ReadOptions) (map[string]Record, error) {
	hide, err := s.readMedia(ctx, p)
	if err != nil {
		return nil, err
	}
	view, err := s.mediaView(opts)
	if err != nil {
		return nil, err
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	out := map[string]Record{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []mediaRow
	if err := db.Table(MediaTable).WhereIn("id", ids).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	folders, err := loadFolders(ctx)
	if err != nil {
		return nil, err
	}
	texts, err := s.textsOf(ctx, rows, view)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = s.mediaRecordFor(ctx, r, hide, folders)
		s.localizeMedia(out[r.ID], r, texts, view)
	}
	return out, nil
}

// UploadMedia adds a file to the library. input may set "alt" and
// "caption" (one text, the default locale's, or with locales an object
// keyed by locale), and "folder", the ID of the folder it goes in, or "folder_path", the folder's
// path, such as "Covers" or "Campaigns/Spring", which is made in the same
// transaction when it is missing (ADR 0044, schema.UploadFolder).
func (s *Store) UploadMedia(ctx context.Context, p access.Principal, f MediaFile, input map[string]any) (Record, error) {
	if err := s.allowMedia(ctx, p, access.Create); err != nil {
		return nil, err
	}
	if s.media == nil {
		return nil, ErrNoMedia
	}
	if f.Open == nil {
		return nil, invalidField("file", i18n.M("server.media.chooseFile"))
	}
	if f.Size > s.media.MaxSize {
		return nil, invalidField("file", i18n.M("server.media.tooLarge", "size", formatSize(s.media.MaxSize)))
	}
	if !slices.Contains(s.media.Types, f.ContentType) {
		return nil, invalidField("file", i18n.M("server.media.typeRefused", "type", f.ContentType, "types", describeTypes(s.media.Types)))
	}
	// "folder_path" names the folder by its path, made on this upload when
	// it is missing (schema.UploadFolder, ADR 0044). It is read here, not
	// by mediaValues: hooks see the folder the file goes in, not the path.
	var folderPath []string
	var pathProblem *i18n.Message
	if raw, ok := input["folder_path"]; ok {
		input = maps.Clone(input)
		delete(input, "folder_path")
		folderPath, pathProblem = readFolderPath(raw)
	}
	values, errs := s.mediaValues(input, false)
	values["filename"] = forms.CleanFilename(f.Name, f.Extension)
	if pathProblem != nil {
		errs.Add("folder_path", *pathProblem)
	} else if _, ok := values["folder"]; ok && folderPath != nil {
		errs.Add("folder_path", i18n.M("server.mediaFolders.folderOrPath"))
	}
	if errs != nil {
		return nil, NewInvalidError(errs)
	}

	id := uuid.Must(uuid.NewV7()).String()
	ext := f.Extension
	if ext == "" {
		ext = "bin"
	}
	filePath := path.Join("media", id+"."+ext)

	file, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // Read-only; a close error loses nothing.
	info := s.inspect(file, f.ContentType)
	stored := false
	storeFile := func(ctx context.Context) error {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := s.media.Disk.WriteStream(ctx, filePath, file); err != nil {
			return fmt.Errorf("store: write %s: %w", filePath, err)
		}
		stored = true
		return nil
	}
	view := f
	event := Event{Op: version.Created, Collection: mediaSubject, Principal: p, Values: maps.Clone(values), File: &view}
	if !s.hasBefore(&event) {
		// No hook looks at the file first, so it is stored before the
		// transaction, which then stays short.
		if err := storeFile(ctx); err != nil {
			return nil, err
		}
	}

	txCtx := ctx
	if folderPath != nil {
		// The folders it makes and the file are one change in Activity.
		txCtx = version.InChangeset(ctx)
	}
	record, err := db.TransactionValue(txCtx, func(ctx context.Context) (Record, error) {
		if !stored {
			// BeforeWrite hooks see the file before it is stored, and may
			// refuse it.
			if err := s.before(ctx, &event); err != nil {
				return nil, err
			}
			if event.Values != nil && !sameValues(event.Values, values) {
				name := values["filename"]
				var errs i18n.Problems
				if values, errs = s.mediaValues(event.Values, true); errs == nil {
					if _, ok := values["focal_point"]; ok {
						errs.Add("focal_point", i18n.M("server.media.focalLater"))
					}
				}
				if errs != nil {
					return nil, NewInvalidError(errs)
				}
				if _, ok := values["filename"]; !ok {
					values["filename"] = name
				}
			}
			if err := storeFile(ctx); err != nil {
				return nil, err
			}
		}
		folders, err := loadFolders(ctx)
		if err != nil {
			return nil, err
		}
		if _, ok := values["folder"]; !ok && folderPath != nil {
			// A hook that chose a folder wins over the field's path.
			id, err := folderAt(ctx, p, folders, folderPath)
			if err != nil {
				return nil, err
			}
			values["folder"] = &id
		}
		if raw, ok := values["folder"]; ok {
			folder, _ := raw.(*string)
			if folder != nil {
				if _, ok := folders[*folder]; !ok {
					return nil, invalidField("folder", i18n.M("server.mediaFolders.gone"))
				}
			}
			delete(values, "folder")
			if folder != nil {
				values["folder_id"] = *folder
			}
		}
		texts := s.splitMediaTexts(values)
		if err := s.allowMediaLocales(ctx, p, access.Create, texts); err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		row := db.Values{
			"id": id, "version": int64(1), "disk": s.media.DiskName, "path": filePath,
			"mime_type": f.ContentType, "size": f.Size, "width": info.width, "height": info.height,
			"transparent": info.transparent,
			"created_at":  now, "updated_at": now, "created_by": actorRef(p), "updated_by": actorRef(p),
		}
		maps.Copy(row, db.Values(values))
		maps.Copy(row, db.Values(texts.main))
		if err := db.Table(MediaTable).Insert(ctx, row); err != nil {
			return nil, err
		}
		sideChanged, err := s.writeMediaTexts(ctx, p, id, texts, now)
		if err != nil {
			return nil, err
		}
		r, err := findMedia(ctx, id)
		if err != nil {
			return nil, err
		}
		if _, ok := values["folder_id"]; ok {
			delete(values, "folder_id")
			values["folder"] = true
		}
		changed := slices.Collect(maps.Keys(values))
		for key := range texts.main {
			changed = append(changed, s.mediaChangedKey(key))
		}
		changed = append(changed, sideChanged...)
		slices.Sort(changed)
		snapshot, err := s.mediaSnapshotIn(ctx, r, folders)
		if err != nil {
			return nil, err
		}
		v, err := version.Append(ctx, p, access.Media, id, version.Created, changed, snapshot)
		if err != nil {
			return nil, err
		}
		event.ID, event.Record = id, s.mediaRecordIn(ctx, r, folders)
		return event.Record, s.finish(ctx, &event, v)
	})
	if err != nil {
		// The row was not written, so the file has no owner.
		if stored {
			if delErr := s.media.Disk.Delete(context.WithoutCancel(ctx), filePath); delErr != nil {
				slog.ErrorContext(ctx, "pannier: could not remove an orphaned media file", "path", filePath, "error", delErr)
			}
		}
		return nil, err
	}
	return record, nil
}

// mediaSubject is the media library as hooks see it (Event.Collection):
// a collection value named access.Media, with no fields.
var mediaSubject = &pannierschema.Collection{Name: access.Media, Label: "Media", Singular: "Media item"}

// UpdateMedia changes an item's details: "alt" and "caption" (one text,
// the default locale's, or with locales an object keyed by locale, where
// null clears a locale's), "filename", "folder" (a
// folder's ID, or null for the root; ADR 0044) and, for an image of known
// size, "focal_point" ({"x": 0.62, "y": 0.35}, or null for the centre).
// The file itself cannot be replaced; upload a new one. A new focal point
// gives the item's variants new URLs and deletes the old ones. Moving an
// item to another folder changes no URL.
func (s *Store) UpdateMedia(ctx context.Context, p access.Principal, id string, input map[string]any) (Record, error) {
	if err := s.allowMedia(ctx, p, access.Update); err != nil {
		return nil, err
	}
	focalChanged := false
	record, err := db.TransactionValue(ctx, func(ctx context.Context) (Record, error) {
		record, focal, err := s.updateMedia(ctx, p, id, input, nil)
		focalChanged = focal
		return record, err
	})
	if err != nil {
		return nil, err
	}
	if focalChanged {
		s.deleteVariants(ctx, id)
	}
	return record, nil
}

// updateMedia is UpdateMedia inside its transaction, after the permission
// check. folders are the library's folders, or nil to read them. It
// reports whether the focal point changed, whose old variants the caller
// deletes once the transaction is done.
func (s *Store) updateMedia(ctx context.Context, p access.Principal, id string, input map[string]any, folders folderIndex) (Record, bool, error) {
	current, err := findMedia(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if folders == nil {
		if folders, err = loadFolders(ctx); err != nil {
			return nil, false, err
		}
	}
	check := func(input map[string]any) (map[string]any, error) {
		values, errs := s.mediaValues(input, true)
		if _, ok := values["focal_point"]; ok && (current.Width == nil || current.Height == nil) {
			errs.Add("focal_point", i18n.M("server.media.focalSize"))
		}
		if raw, ok := values["folder"]; ok {
			if folder, _ := raw.(*string); folder != nil {
				if _, ok := folders[*folder]; !ok {
					errs.Add("folder", i18n.M("server.mediaFolders.gone"))
				}
			}
		}
		if errs != nil {
			return nil, NewInvalidError(errs)
		}
		return values, nil
	}
	values, err := check(input)
	if err != nil {
		return nil, false, err
	}
	event := Event{Op: version.Updated, Collection: mediaSubject, Principal: p, ID: id, Values: maps.Clone(values), Previous: s.mediaRecordIn(ctx, current, folders)}
	if err := s.before(ctx, &event); err != nil {
		return nil, false, err
	}
	if event.Values != nil && !sameValues(event.Values, values) {
		if values, err = check(event.Values); err != nil {
			return nil, false, err
		}
	}
	texts := s.splitMediaTexts(values)
	if err := s.allowMediaLocales(ctx, p, access.Update, texts); err != nil {
		return nil, false, err
	}
	maps.Copy(values, texts.main)
	before := map[string]any{"alt": plain(current.Alt), "caption": plain(current.Caption), "filename": current.Filename}
	changes := db.Values{}
	var changed []string
	focalChanged := false
	for name, value := range values {
		switch name {
		case "focal_point":
			focal, _ := value.(*FocalPoint)
			if sameFocal(current.focal(), focal) {
				continue
			}
			changes["focal_x"], changes["focal_y"] = nil, nil
			if focal != nil {
				changes["focal_x"], changes["focal_y"] = focal.X, focal.Y
			}
			focalChanged = true
		case "folder":
			folder, _ := value.(*string)
			if sameFolder(current.FolderID, folder) {
				continue
			}
			changes["folder_id"] = plain(folder)
		default:
			if before[name] == value {
				continue
			}
			changes[name] = value
		}
		changed = append(changed, s.mediaChangedKey(name))
	}
	now := time.Now().UTC()
	sideChanged, err := s.writeMediaTexts(ctx, p, id, texts, now)
	if err != nil {
		return nil, false, err
	}
	changed = append(changed, sideChanged...)
	if len(changed) == 0 {
		return s.mediaRecordIn(ctx, current, folders), false, nil
	}
	slices.Sort(changed)
	changes["version"] = current.Version + 1
	changes["updated_at"] = now
	changes["updated_by"] = actorRef(p)
	if _, err := db.Table(MediaTable).WhereEq("id", id).Update(ctx, changes); err != nil {
		return nil, false, err
	}
	r, err := findMedia(ctx, id)
	if err != nil {
		return nil, false, err
	}
	snapshot, err := s.mediaSnapshotIn(ctx, r, folders)
	if err != nil {
		return nil, false, err
	}
	v, err := version.Append(mediaCause(ctx, id, changed), p, access.Media, id, version.Updated, changed, snapshot)
	if err != nil {
		return nil, false, err
	}
	event.Record = s.mediaRecordIn(ctx, r, folders)
	return event.Record, focalChanged, s.finish(ctx, &event, v)
}

func sameFocal(a, b *FocalPoint) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// DeleteMedia removes an item and its file. It refuses while a record's
// media field points at the item. The item's details stay in its history.
func (s *Store) DeleteMedia(ctx context.Context, p access.Principal, id string) error {
	if err := s.allowMedia(ctx, p, access.Delete); err != nil {
		return err
	}
	var filePath string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		current, err := findMedia(ctx, id)
		if err != nil {
			return err
		}
		item := s.mediaRecord(ctx, current)
		event := Event{Op: version.Deleted, Collection: mediaSubject, Principal: p, ID: id, Previous: item, Record: item}
		if err := s.before(ctx, &event); err != nil {
			return err
		}
		for _, ref := range s.reg.MediaFields() {
			// A published copy counts too: deleting the file would break the
			// page the site shows.
			for _, src := range copiesOf(ref.Collection) {
				q := db.Table(src.table).WhereEq(ref.Field.Name, id)
				if ref.Field.Localized {
					// In any locale (ADR 0029).
					q = db.Table(src.table).WhereGroup(func(w *db.Query) *db.Query {
						return w.WhereEq(ref.Field.Name, id).OrWhereGroup(func(w *db.Query) *db.Query {
							return w.WhereIn("id", db.Table(src.sideTable()).Select("record_id").WhereEq(ref.Field.Name, id))
						})
					})
				}
				n, err := q.Count(ctx)
				if err != nil {
					return err
				}
				if n == 0 {
					continue
				}
				return NewConflictError(usedBy(nil, n, src.published, ref.Collection.PluralLabel()))
			}
		}
		// Media fields inside the items of groups and blocks, both copies.
		if err := s.inUseInItems(ctx, access.Media, id, nil, true); err != nil {
			return err
		}
		record, err := s.mediaSnapshot(ctx, current)
		if err != nil {
			return err
		}
		// Its alt text and captions in other locales go with it; the
		// foreign key would delete them too, where the database keeps it.
		if _, err := db.Table(MediaLocalesTable).WhereEq("media_id", id).Delete(ctx); err != nil {
			return err
		}
		if _, err := db.Table(MediaTable).WhereEq("id", id).Delete(ctx); err != nil {
			return err
		}
		filePath = current.Path
		v, err := version.Append(ctx, p, access.Media, id, version.Deleted, nil, record)
		if err != nil {
			return err
		}
		return s.finish(ctx, &event, v)
	})
	if err != nil {
		return err
	}
	if s.media != nil {
		if err := s.media.Disk.Delete(ctx, filePath); err != nil {
			// The item is gone; a file left behind only costs space.
			slog.ErrorContext(ctx, "pannier: could not delete a media file", "path", filePath, "error", err)
		}
		s.deleteVariants(ctx, id)
	}
	return nil
}

// MediaHistory returns an item's versions, newest first.
func (s *Store) MediaHistory(ctx context.Context, p access.Principal, id string) ([]version.Version, error) {
	if p.Kind == access.Guest {
		return nil, &DeniedError{Decision: guestHistory}
	}
	if err := s.allowMedia(ctx, p, access.Read); err != nil {
		return nil, err
	}
	versions, err := version.List(ctx, access.Media, id)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	return recordVersions(versions), nil
}

func (s *Store) allowMedia(ctx context.Context, p access.Principal, action access.Action) error {
	if d := s.decide(ctx, p, action, access.Media); !d.Allowed {
		return &DeniedError{Decision: d}
	}
	return nil
}

func findMedia(ctx context.Context, id string) (mediaRow, error) {
	var r mediaRow
	if !looksLikeUUID(id) {
		return r, ErrNotFound
	}
	if err := db.Table(MediaTable).WhereEq("id", id).FirstInto(ctx, &r); err != nil {
		if db.IsNotFound(err) {
			return r, ErrNotFound
		}
		return r, err
	}
	return r, nil
}

// checkMedia adds errors for media fields that point at items that do not
// exist, or at files of a type the field does not accept.
func checkMedia(ctx context.Context, c *pannierschema.Collection, f *pannierschema.Field, id string, errs *i18n.Problems) error {
	r, err := findMedia(ctx, id)
	if errors.Is(err, ErrNotFound) {
		errs.Add(f.Name, i18n.M("server.store.mediaGone", "field", c.FieldLabel(f).InSentence()))
		return nil
	}
	if err != nil {
		return err
	}
	if !f.Accepts(r.MimeType) {
		errs.Add(f.Name, i18n.M("server.store.mediaType", "field", c.FieldLabel(f).InSentence(), "types", describeTypes(f.Accept), "type", r.MimeType))
	}
	return nil
}

// mediaValues validates the editable details of an item. "alt" and
// "caption" come out as one text (nil or a string), the default locale's,
// or as a map of locale codes to texts (mediaTextValue).
func (s *Store) mediaValues(input map[string]any, update bool) (map[string]any, i18n.Problems) {
	values := map[string]any{}
	var errs i18n.Problems
	for key, raw := range input {
		switch key {
		case "alt", "caption":
			if v, ok := s.mediaTextValue(key, raw, &errs); ok {
				values[key] = v
			}
		case "filename":
			if !update {
				continue
			}
			s, _ := raw.(string)
			s = strings.TrimSpace(s)
			switch {
			case s == "":
				errs.Add("filename", i18n.M("server.media.filenameRequired"))
			case utf8.RuneCountInString(s) > 255:
				errs.Add("filename", i18n.M("server.media.filenameTooLong"))
			case strings.ContainsAny(s, `/\`) || strings.ContainsFunc(s, isControl):
				errs.Add("filename", i18n.M("server.media.filenameChars"))
			default:
				values["filename"] = s
			}
		case "focal_point":
			if !update {
				continue
			}
			if fp, ok := raw.(*FocalPoint); ok {
				// As a hook leaves it in Event.Values.
				raw = nil
				if fp != nil {
					raw = map[string]any{"x": fp.X, "y": fp.Y}
				}
			}
			if raw == nil {
				values["focal_point"] = (*FocalPoint)(nil)
				continue
			}
			focal, ok := focalPoint(raw)
			if !ok {
				errs.Add("focal_point", i18n.M("server.media.focalFormat"))
				continue
			}
			values["focal_point"] = focal
		case "folder":
			folder, ok := folderValue(raw)
			if !ok {
				errs.Add("folder", i18n.M("server.mediaFolders.folderInvalid"))
				continue
			}
			values["folder"] = folder
		case "file":
			// The file itself, handled by the caller.
		default:
			errs.Add(key, i18n.M("server.media.unknownField", "field", key))
		}
	}
	return values, errs
}

// focalPoint reads a focal point from JSON input, rounded to four places
// so that the same point always gives the same variant URLs.
func focalPoint(raw any) (*FocalPoint, bool) {
	m, ok := raw.(map[string]any)
	if !ok || len(m) != 2 {
		return nil, false
	}
	var xy [2]float64
	for i, key := range []string{"x", "y"} {
		var f float64
		switch n := m[key].(type) {
		case float64:
			f = n
		case int:
			f = float64(n)
		case int64:
			f = float64(n)
		case json.Number:
			v, err := n.Float64()
			if err != nil {
				return nil, false
			}
			f = v
		default:
			return nil, false
		}
		if math.IsNaN(f) || f < 0 || f > 1 {
			return nil, false
		}
		xy[i] = math.Round(f*10000) / 10000
	}
	return &FocalPoint{X: xy[0], Y: xy[1]}, true
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// imageInfo is what Pannier stores about an image's pixels. Each value is
// nil when it is not known.
type imageInfo struct {
	width, height, transparent any
}

// inspect reads an image's shown width and height (a JPEG turned as its
// EXIF orientation says) from its header, and, for a type that can be
// transparent, whether it has transparent pixels, which takes decoding it.
// It returns nils for files that are not images Go can read; an image over
// the pixel limit is not decoded.
func (s *Store) inspect(r io.ReadSeeker, contentType string) imageInfo {
	var info imageInfo
	if !strings.HasPrefix(contentType, "image/") {
		return info
	}
	config, _, err := image.DecodeConfig(r)
	if err != nil {
		return info
	}
	info.width, info.height = config.Width, config.Height
	if contentType == "image/jpeg" {
		if _, err := r.Seek(0, io.SeekStart); err == nil && swapsSides(exifOrientation(r)) {
			info.width, info.height = config.Height, config.Width
		}
		info.transparent = false
	}
	if !canBeTransparent(contentType) || int64(config.Width)*int64(config.Height) > int64(s.media.MaxPixels) {
		return info
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return info
	}
	if img, _, err := image.Decode(r); err == nil {
		info.transparent = hasTransparency(img)
	}
	return info
}

func describeTypes(types []string) string {
	names := make([]string, 0, len(types))
	for _, t := range types {
		names = append(names, typeName(t))
	}
	names = slices.Compact(names)
	if len(names) > 1 {
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	return strings.Join(names, "")
}

func typeName(t string) string {
	switch t {
	case "image/*":
		return "images"
	case "video/*":
		return "videos"
	case "audio/*":
		return "audio"
	case "application/pdf":
		return "PDF"
	case "audio/mpeg":
		return "MP3"
	}
	if family, sub, ok := strings.Cut(t, "/"); ok && family != "application" {
		return strings.ToUpper(sub)
	}
	return t
}

func formatSize(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MB", n>>20)
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// ImageCopy is a resized copy of a media library image, made to be sent
// somewhere the original should not go (ADR 0053, section 4).
type ImageCopy struct {
	// Data is the copy, encoded as MediaType: image/jpeg, or image/png for
	// an image that may be transparent.
	Data      []byte
	MediaType string
	// Width and Height are the copy's.
	Width, Height int
}

// ErrNotImage is a media item that is not an image Pannier can resize.
var ErrNotImage = errors.New("store: the file is not an image Pannier can resize")

// ImageForAI returns a copy of the image id that fits within longEdge
// pixels on its longer side (it is never enlarged), for alt text (ADR
// 0053). It needs read on the media library; the original file is read
// only here and never leaves the server.
func (s *Store) ImageForAI(ctx context.Context, p access.Principal, id string, longEdge int) (ImageCopy, error) {
	if s.media == nil {
		return ImageCopy{}, ErrNoMedia
	}
	if _, err := s.readMedia(ctx, p); err != nil {
		return ImageCopy{}, err
	}
	r, err := findMedia(ctx, id)
	if err != nil {
		return ImageCopy{}, err
	}
	if !resizable(r.MimeType) {
		return ImageCopy{}, ErrNotImage
	}
	data, err := s.readOriginal(ctx, r)
	if err != nil {
		return ImageCopy{}, err
	}
	img, err := decodeImage(data, r.MimeType, s.media.MaxPixels)
	if err != nil {
		return ImageCopy{}, fmt.Errorf("%w: %w", ErrNotImage, err)
	}
	format := FormatJPEG
	if canBeTransparent(r.MimeType) && hasTransparency(img) {
		format = FormatPNG
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if m := max(w, h); m > longEdge {
		w, h = max(1, w*longEdge/m), max(1, h*longEdge/m)
	}
	out, err := render(img, ImagePreset{Width: w, Height: h, Fit: FitWithin, Quality: 80}, nil, format, nil)
	if err != nil {
		return ImageCopy{}, fmt.Errorf("%w: %w", ErrNotImage, err)
	}
	return ImageCopy{Data: out, MediaType: format.ContentType(), Width: w, Height: h}, nil
}

// mediaCause returns ctx for the version of an update to the media item
// id: with an "ai" cause when the form that saved it reports AI's alt
// text, kept as long as the update changes it (ADR 0053).
func mediaCause(ctx context.Context, id string, changed []string) context.Context {
	n, ok := ctx.Value(aiNoteKey{}).(aiNote)
	if !ok || n.collection != access.Media || n.id != id {
		return ctx
	}
	return version.WithCause(ctx, version.Cause{AI: aiSaved(n, changed)})
}
