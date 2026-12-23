package pannier

import (
	"context"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// MediaService reads and changes the media library as one principal
// (Content.Media), with the checks of the API's /media. Content.Upload adds
// a file to it.
type MediaService struct{ c *Content }

// Media returns the media library as the content's principal sees it:
//
//	page, err := cms.System("Gallery").Media().List(ctx, store.MediaQuery{Type: "image/", Limit: 24})
func (c *Content) Media() *MediaService { return &MediaService{c: c} }

// List returns one page of the library's items, newest first unless q says
// otherwise.
func (s *MediaService) List(ctx context.Context, q store.MediaQuery) (store.Page, error) {
	if err := s.c.canRead(false); err != nil {
		return store.Page{}, err
	}
	return s.c.g.store.ListMedia(ctx, s.c.p, q)
}

// Get returns one item. Options, when given, choose the locale of its alt
// text and caption.
func (s *MediaService) Get(ctx context.Context, id string, opts ...store.ReadOptions) (store.Record, error) {
	if err := s.c.canRead(false); err != nil {
		return nil, err
	}
	return s.c.g.store.GetMedia(ctx, s.c.p, id, opts...)
}

// Folders returns every folder of the library, by path.
func (s *MediaService) Folders(ctx context.Context) ([]store.Record, error) {
	if err := s.c.canRead(false); err != nil {
		return nil, err
	}
	return s.c.g.store.MediaFolders(ctx, s.c.p)
}

// Update changes an item's "alt", "caption", "filename", "folder" or
// "focal_point", as the API's PATCH does. The file itself never changes;
// upload a new one.
func (s *MediaService) Update(ctx context.Context, id string, values map[string]any) (store.Record, error) {
	if err := s.c.canWrite(); err != nil {
		return nil, err
	}
	return s.c.g.store.UpdateMedia(s.c.origin(ctx), s.c.p, id, values)
}

// Delete removes an item and its file. It is refused while a record uses
// the item.
func (s *MediaService) Delete(ctx context.Context, id string) error {
	if err := s.c.canWrite(); err != nil {
		return err
	}
	return s.c.g.store.DeleteMedia(s.c.origin(ctx), s.c.p, id)
}

// Versions returns an item's versions, newest first.
func (s *MediaService) Versions(ctx context.Context, id string) ([]version.Version, error) {
	if err := s.c.canRead(true); err != nil {
		return nil, err
	}
	return s.c.g.store.MediaHistory(ctx, s.c.p, id)
}
