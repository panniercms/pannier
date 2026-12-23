package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/version"
)

// variant is one preset's variant of a library item.
type variant struct {
	preset ImagePreset
	format ImageFormat
	// name is the last part of its URL: "<token>.<ext>".
	name string
	// path is where it is kept on the media disk.
	path          string
	width, height int
}

// variantsRoot holds every variant, in a folder per item.
const variantsRoot = "media/variants"

func variantDir(id string) string { return variantsRoot + "/" + id }

// variantsOf returns an item's variants, one per preset, or nil when Pannier
// cannot resize it: a file that is not a JPEG, PNG, GIF or WebP image, of
// unknown size, or over the pixel limit. It works them out from the row
// alone, without reading the file.
func (s *Store) variantsOf(r mediaRow) []variant {
	if s.media == nil || !resizable(r.MimeType) || r.Width == nil || r.Height == nil {
		return nil
	}
	w, h := int(*r.Width), int(*r.Height)
	if w <= 0 || h <= 0 || int64(w)*int64(h) > int64(s.media.MaxPixels) {
		return nil
	}
	focal := r.focal()
	out := make([]variant, 0, len(s.media.Presets))
	for _, p := range s.media.Presets {
		_, vw, vh := p.plan(w, h, focal)
		format := p.output(r.MimeType, r.Transparent)
		name := p.token(r.Path, focal) + "." + format.extension()
		out = append(out, variant{
			preset: p, format: format, name: name, width: vw, height: vh,
			path: variantDir(r.ID) + "/" + p.Name + "-" + name,
		})
	}
	return out
}

// variantURL returns a variant's public URL.
func (s *Store) variantURL(ctx context.Context, id string, v variant) string {
	return s.media.VariantURL(ctx, "media/"+id+"/variants/"+v.preset.Name+"/"+v.name)
}

// variantsRecord returns what the API shows of an item's variants: each
// preset's URL and size, or nil when Pannier cannot resize the item.
func (s *Store) variantsRecord(ctx context.Context, r mediaRow) any {
	vs := s.variantsOf(r)
	if vs == nil {
		return nil
	}
	out := make(map[string]any, len(vs))
	for _, v := range vs {
		out[v.preset.Name] = map[string]any{"url": s.variantURL(ctx, r.ID, v), "width": int64(v.width), "height": int64(v.height)}
	}
	return out
}

// Presets returns the image presets, the built-in thumbnail included, or
// nil without a media library.
func (s *Store) Presets() []ImagePreset {
	if s.media == nil {
		return nil
	}
	return slices.Clone(s.media.Presets)
}

// VariantFile is what the variant route serves: a file on the media disk,
// or a redirect to the variant's current URL.
type VariantFile struct {
	// Path is the variant's path on the media disk.
	Path        string
	ContentType string
	// Redirect is the current URL, when the request named an old token.
	Redirect string
}

// errCannotResize marks an original Pannier could not read or resize.
var errCannotResize = errors.New("store: the image cannot be resized")

// MediaVariant returns the variant of item id in preset that file names
// ("<token>.<ext>"), making it first if it does not exist yet. A file name
// with an old token gets a redirect to the current one. An unknown item or
// preset, or an item Pannier cannot resize, is ErrNotFound.
//
// It checks no permission: variants are as public as the originals on the
// media disk (ADR 0026). At most MediaOptions.Workers variants are made at
// once, and concurrent requests for the same variant wait for one result.
func (s *Store) MediaVariant(ctx context.Context, id, preset, file string) (VariantFile, error) {
	if s.media == nil {
		return VariantFile{}, ErrNoMedia
	}
	r, err := findMedia(ctx, id)
	if err != nil {
		return VariantFile{}, err
	}
	for _, v := range s.variantsOf(r) {
		if v.preset.Name != preset {
			continue
		}
		if file != v.name {
			return VariantFile{Redirect: s.variantURL(ctx, r.ID, v)}, nil
		}
		if err := s.ensureVariant(ctx, r, v); errors.Is(err, errCannotResize) {
			return VariantFile{}, ErrNotFound
		} else if err != nil {
			return VariantFile{}, err
		}
		return VariantFile{Path: v.path, ContentType: v.format.ContentType()}, nil
	}
	return VariantFile{}, ErrNotFound
}

// ensureVariant makes a variant unless the disk has it. Requests for the
// same variant share one attempt, which goes on if the first requester
// gives up, so its work is not lost.
func (s *Store) ensureVariant(ctx context.Context, r mediaRow, v variant) error {
	results := s.flight.DoChan(v.path, func() (any, error) {
		ctx := context.WithoutCancel(ctx)
		if ok, err := s.media.Disk.Exists(ctx, v.path); err != nil || ok {
			return nil, err
		}
		s.workers <- struct{}{}
		defer func() { <-s.workers }()
		data, err := s.renderVariant(ctx, r, v)
		if err != nil {
			return nil, err
		}
		return nil, s.media.Disk.WriteStream(ctx, v.path, bytes.NewReader(data))
	})
	select {
	case res := <-results:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// renderVariant reads an item's file and makes one variant of it.
func (s *Store) renderVariant(ctx context.Context, r mediaRow, v variant) ([]byte, error) {
	data, err := s.readOriginal(ctx, r)
	if err != nil {
		return nil, err
	}
	img, err := decodeImage(data, r.MimeType, s.media.MaxPixels)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errCannotResize, r.Path, err)
	}
	out, err := render(img, v.preset, r.focal(), v.format, s.media.Encoder)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errCannotResize, r.Path, err)
	}
	return out, nil
}

// readOriginal reads an item's file into memory.
func (s *Store) readOriginal(ctx context.Context, r mediaRow) ([]byte, error) {
	file, err := s.media.Disk.ReadStream(ctx, r.Path)
	if err != nil {
		return nil, fmt.Errorf("store: read %s: %w", r.Path, err)
	}
	defer func() { _ = file.Close() }() // Read-only; a close error loses nothing.
	return io.ReadAll(file)
}

// deleteVariants removes an item's variants after a change that makes them
// stale. They come back on demand; a failure only leaves files for
// pannier:media prune.
func (s *Store) deleteVariants(ctx context.Context, id string) {
	if s.media == nil {
		return
	}
	if err := s.media.Disk.DeleteDirectory(context.WithoutCancel(ctx), variantDir(id)); err != nil {
		slog.ErrorContext(ctx, "pannier: could not delete an item's variants", "id", id, "error", err)
	}
}

// eachMediaRow calls fn with every row of the media library, in batches,
// in order of ID.
func eachMediaRow(ctx context.Context, fn func(r mediaRow) error) error {
	after := ""
	for {
		var rows []mediaRow
		q := db.Table(MediaTable).OrderBy("id").Limit(500)
		if after != "" {
			q = q.WhereGt("id", after)
		}
		if err := q.GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			if err := fn(r); err != nil {
				return err
			}
		}
		if len(rows) < 500 {
			return nil
		}
		after = rows[len(rows)-1].ID
	}
}

// PruneResult lists the files PruneMedia deleted, or would delete.
type PruneResult struct {
	// Variants are variant files that no current item, preset and token
	// name, such as those of a preset that was changed or removed.
	Variants []string
	// Orphans are files under media/ that no item points at.
	Orphans []string
}

// orphanGrace keeps a file that was uploaded moments ago from counting as
// an orphan: an upload writes its file before its row.
const orphanGrace = time.Hour

// PruneMedia deletes variant files that no current (item, preset, token)
// names, and files under media/ that no item points at, apart from files
// uploaded in the last hour. With dryRun it only lists them.
func (s *Store) PruneMedia(ctx context.Context, dryRun bool) (PruneResult, error) {
	var result PruneResult
	if s.media == nil {
		return result, ErrNoMedia
	}
	wanted := map[string]bool{}
	err := eachMediaRow(ctx, func(r mediaRow) error {
		wanted[r.Path] = true
		for _, v := range s.variantsOf(r) {
			wanted[v.path] = true
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	now := time.Now()
	for file, err := range s.media.Disk.Files(ctx, "media") {
		if err != nil {
			return result, err
		}
		if wanted[file] {
			continue
		}
		if strings.HasPrefix(file, variantsRoot+"/") {
			result.Variants = append(result.Variants, file)
			continue
		}
		if recentUpload(file, now) {
			continue
		}
		result.Orphans = append(result.Orphans, file)
	}
	slices.Sort(result.Variants)
	slices.Sort(result.Orphans)
	if dryRun {
		return result, nil
	}
	for _, file := range slices.Concat(result.Variants, result.Orphans) {
		if err := s.media.Disk.Delete(ctx, file); err != nil {
			return result, err
		}
	}
	return result, nil
}

// recentUpload reports whether file is named after an item ID made in the
// last hour. Item IDs are UUIDv7s, which hold the time they were made.
func recentUpload(file string, now time.Time) bool {
	name := path.Base(file)
	name = strings.TrimSuffix(name, path.Ext(name))
	id, err := uuid.Parse(name)
	if err != nil || id.Version() != 7 {
		return false
	}
	sec, nsec := id.Time().UnixTime()
	return now.Sub(time.Unix(sec, nsec)) < orphanGrace
}

// WarmProgress reports on one variant that WarmVariants made or could not
// make.
type WarmProgress struct {
	ID, Preset string
	// Made is false when the variant existed already.
	Made bool
	Err  error
}

// WarmVariants makes the variants that do not exist yet, of every preset
// or only the one named, for example after a deploy. It reports each
// variant it made or could not make to progress, and goes on after an
// item it cannot resize.
func (s *Store) WarmVariants(ctx context.Context, preset string, progress func(WarmProgress)) error {
	if s.media == nil {
		return ErrNoMedia
	}
	if preset != "" && !slices.ContainsFunc(s.media.Presets, func(p ImagePreset) bool { return p.Name == preset }) {
		return fmt.Errorf("there is no image preset named %q", preset)
	}
	return eachMediaRow(ctx, func(r mediaRow) error {
		for _, v := range s.variantsOf(r) {
			if preset != "" && v.preset.Name != preset {
				continue
			}
			exists, err := s.media.Disk.Exists(ctx, v.path)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
			err = s.ensureVariant(ctx, r, v)
			if err != nil && !errors.Is(err, errCannotResize) {
				return err
			}
			if progress != nil {
				progress(WarmProgress{ID: r.ID, Preset: v.preset.Name, Made: err == nil, Err: err})
			}
		}
		return nil
	})
}

// RefreshProgress reports on one item whose details RefreshMedia changed.
type RefreshProgress struct {
	ID       string
	Filename string
	// Changed lists the details that changed: width, height, transparent.
	Changed []string
}

// RefreshMedia reads every image again and corrects the size and
// transparency stored with it: sizes stored before Pannier applied EXIF
// orientation are swapped for some phone photos. A correction is written
// and versioned like any other change, by the system principal.
func (s *Store) RefreshMedia(ctx context.Context, progress func(RefreshProgress)) error {
	if s.media == nil {
		return ErrNoMedia
	}
	actor := access.SystemPrincipal("Media refresh")
	return eachMediaRow(ctx, func(r mediaRow) error {
		if !strings.HasPrefix(r.MimeType, "image/") {
			return nil
		}
		data, err := s.readOriginal(ctx, r)
		if err != nil {
			slog.WarnContext(ctx, "pannier: could not read a media file", "path", r.Path, "error", err)
			return nil
		}
		info := s.inspect(bytes.NewReader(data), r.MimeType)
		changes := db.Values{}
		if !sameInt(r.Width, info.width) {
			changes["width"] = info.width
		}
		if !sameInt(r.Height, info.height) {
			changes["height"] = info.height
		}
		if !sameBool(r.Transparent, info.transparent) {
			changes["transparent"] = info.transparent
		}
		if len(changes) == 0 {
			return nil
		}
		changed := slices.Sorted(maps.Keys(changes))
		err = db.Transaction(ctx, func(ctx context.Context) error {
			changes["version"] = r.Version + 1
			changes["updated_at"] = time.Now().UTC()
			changes["updated_by"] = actorRef(actor)
			if _, err := db.Table(MediaTable).WhereEq("id", r.ID).Update(ctx, changes); err != nil {
				return err
			}
			updated, err := findMedia(ctx, r.ID)
			if err != nil {
				return err
			}
			snapshot, err := s.mediaSnapshot(ctx, updated)
			if err != nil {
				return err
			}
			_, err = version.Append(ctx, actor, access.Media, r.ID, version.Updated, changed, snapshot)
			return err
		})
		if err != nil {
			return err
		}
		if progress != nil {
			progress(RefreshProgress{ID: r.ID, Filename: r.Filename, Changed: changed})
		}
		return nil
	})
}

func sameInt(a *int64, b any) bool {
	n, ok := b.(int)
	if a == nil || !ok {
		return a == nil && !ok
	}
	return *a == int64(n)
}

func sameBool(a *bool, b any) bool {
	v, ok := b.(bool)
	if a == nil || !ok {
		return a == nil && !ok
	}
	return *a == v
}
