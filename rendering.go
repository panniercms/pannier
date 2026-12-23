package pannier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/storage"
	"go.laravel.com/urls"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/richtext"
)

// Rendering on the server (ADR 0030): helpers for media items and rich
// text that an application's handlers and views call, so its pages show a
// preset's variant (ADR 0026) rather than the original file.

// Media is a media library item as a read returns it: an expanded media
// field, or an image's "file" in rich text. MediaOf makes one from a record.
type Media struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Alt      string `json:"alt"`
	// Caption is the library item's caption, in the read's locale. A rich
	// text image keeps its own caption; this is the item's.
	Caption    string            `json:"caption"`
	Filename   string            `json:"filename"`
	Size       int64             `json:"size"`
	FocalPoint *store.FocalPoint `json:"focal_point"`
	// Variants holds each image preset's variant by preset name. It is nil
	// for a file Pannier cannot resize, such as an SVG or a PDF.
	Variants map[string]Variant `json:"variants"`
}

// Variant is one image preset's variant of a media item.
type Variant struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// MediaOf returns the media item that v holds: a store.Record (an expanded
// media field), its JSON form, a Media, a *Media or an expanded
// Ref[Media] (a media field of a generated type). It reports false for
// anything else, such as nil or an ID of a field that was not expanded.
func MediaOf(v any) (Media, bool) {
	switch m := v.(type) {
	case Media:
		return m, m.ID != "" || m.URL != ""
	case *Media:
		if m == nil {
			return Media{}, false
		}
		return *m, m.ID != "" || m.URL != ""
	case Ref[Media]:
		return MediaOf(m.Value)
	case *Ref[Media]:
		if m == nil {
			return Media{}, false
		}
		return MediaOf(m.Value)
	case map[string]any:
		return mediaFromMap(m), m != nil
	}
	return Media{}, false
}

func mediaFromMap(r map[string]any) Media {
	m := Media{
		ID: text(r["id"]), URL: text(r["url"]), MimeType: text(r["mime_type"]),
		Width: number(r["width"]), Height: number(r["height"]), Alt: text(r["alt"]), Caption: text(r["caption"]),
		Filename: text(r["filename"]), Size: int64(number(r["size"])),
	}
	if f, ok := r["focal_point"].(map[string]any); ok {
		m.FocalPoint = &store.FocalPoint{X: decimal(f["x"]), Y: decimal(f["y"])}
	}
	if vs, ok := r["variants"].(map[string]any); ok {
		m.Variants = make(map[string]Variant, len(vs))
		for name, v := range vs {
			if v, ok := v.(map[string]any); ok {
				m.Variants[name] = Variant{URL: text(v["url"]), Width: number(v["width"]), Height: number(v["height"])}
			}
		}
	}
	return m
}

// Variant returns the item's variant in preset. A file Pannier cannot
// resize, or a read that left the variants out, gives the original file,
// so a view always has something to show.
func (m Media) Variant(preset string) Variant {
	if v, ok := m.Variants[preset]; ok && v.URL != "" {
		return v
	}
	return Variant{URL: m.URL, Width: m.Width, Height: m.Height}
}

// Srcset returns a srcset of the item's variants in presets, by width
// ("…/card.jpg 800w, …/card_2x.jpg 1600w"), each width once. Without
// variants it lists the original with its width, or returns "" when the
// width is not known.
func (m Media) Srcset(presets ...string) string {
	var (
		parts []string
		seen  = map[int]bool{}
	)
	for _, p := range presets {
		v, ok := m.Variants[p]
		if !ok || v.URL == "" || seen[v.Width] {
			continue
		}
		seen[v.Width] = true
		parts = append(parts, v.URL+" "+strconv.Itoa(v.Width)+"w")
	}
	if len(parts) == 0 && m.URL != "" && m.Width > 0 {
		return m.URL + " " + strconv.Itoa(m.Width) + "w"
	}
	return strings.Join(parts, ", ")
}

// ObjectPosition returns the item's focal point as a CSS object-position,
// such as "30% 65%", so an image cropped by CSS (object-fit: cover) keeps
// what matters in view. An item without a focal point is centred.
func (m Media) ObjectPosition() string {
	x, y := 0.5, 0.5
	if m.FocalPoint != nil {
		x, y = m.FocalPoint.X, m.FocalPoint.Y
	}
	return percent(x) + " " + percent(y)
}

func percent(f float64) string {
	return strconv.FormatFloat(min(max(f, 0), 1)*100, 'f', -1, 64) + "%"
}

// viewFuncs returns the functions Pannier adds to every view (ADR 0030).
// Their names and behaviour are public API:
//
//	{{richtext .body}}                       rich text as HTML, images at their original size
//	{{richtext .body "content" "content_2x"}} images from the first preset, with a srcset of all
//	{{variant .cover "card"}}                 the URL of a media item's variant
//	{{srcset .cover "card" "card_2x"}}        a srcset of its variants
//	{{focal .cover}}                          its focal point as a CSS object-position
//	{{seo ._seo}}                             every head tag of a page (ADR 0033, docs/seo.md)
//	{{jsonld .Person}}                        structured data of package seo's types, in a <script>
//	{{range menu "main"}}                     a menu's entries in the view's language (ADR 0040, docs/menus.md)
//	{{breadcrumbs ._breadcrumbs}}             a tree page's breadcrumbs as a <nav> (ADR 0040, docs/trees.md)
//	{{str "read_more"}}                       a site string in the view's language (ADR 0040, docs/strings.md)
//	{{localdate .arrival "day"}}              a date in the view's language (ADR 0055, docs/localisation.md)
//	{{localroute "room" "slug" .slug}}        route, to the route LocalizedRoutes registered for the view's language
//	<h1{{editable .Article "title"}}>         marks a field for click-to-edit in the preview (ADR 0032, docs/preview.md)
//
// The view's language is LocaleOf(ctx): on a page, the locale of its
// address; in a job or an email, Laravel Go's current language (ADR 0055).
// A media item must be expanded; an empty one gives "". A preset name that
// is not one of the application's image presets fails the render, so a typo
// shows up in tests rather than as a broken image.
func (g *Pannier) viewFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		"seo":         g.seoFunc(ctx),
		"jsonld":      jsonldFunc,
		"menu":        g.menuFunc(ctx),
		"str":         g.strFunc(ctx),
		"richtext":    g.richtextFunc,
		"breadcrumbs": breadcrumbsFunc,
		"form":        g.formFunc(ctx),
		"localdate":   g.localdateFunc(ctx),
		"localroute":  g.localrouteFunc(ctx),
		"editable":    g.editableFunc(ctx),
		"variant": func(v any, preset string) (string, error) {
			m, ok, err := g.mediaArg("variant", v, preset)
			if !ok {
				return "", err
			}
			return m.Variant(preset).URL, nil
		},
		"srcset": func(v any, presets ...string) (string, error) {
			m, ok, err := g.mediaArg("srcset", v, presets...)
			if !ok {
				return "", err
			}
			return m.Srcset(presets...), nil
		},
		"focal": func(v any) (string, error) {
			m, ok, err := g.mediaArg("focal", v)
			if !ok {
				return "", err
			}
			return m.ObjectPosition(), nil
		},
	}
}

// richtextFunc renders a document for the richtext view function.
func (g *Pannier) richtextFunc(v any, presets ...string) (template.HTML, error) {
	if err := g.checkPresets("richtext", presets); err != nil {
		return "", err
	}
	doc, err := document(v)
	if err != nil {
		return "", err
	}
	opts := richtext.Options{}
	if len(presets) > 0 {
		opts.ImagePreset, opts.Srcset = presets[0], presets
	}
	return richtext.HTMLWith(doc, opts), nil
}

// document returns the rich text document v holds: a *richtext.Node as a
// read returns it, or its JSON form. It does not normalize the document,
// which would drop the images' files.
func document(v any) (*richtext.Node, error) {
	switch d := v.(type) {
	case nil:
		return nil, nil
	case *richtext.Node:
		return d, nil
	case richtext.Node:
		return &d, nil
	case string:
		return richtext.FromText(d), nil
	case map[string]any:
		data, err := json.Marshal(d)
		if err != nil {
			return nil, err
		}
		var doc richtext.Node
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, errors.New("pannier: richtext was given a map that is not a rich text document")
		}
		return &doc, nil
	}
	return nil, fmt.Errorf("pannier: richtext needs a rich text document, not a %T", v)
}

// mediaArg reads the media item a view function was given. It reports
// false, with no error, for an empty value, so a view may pass a field that
// is not set.
func (g *Pannier) mediaArg(fn string, v any, presets ...string) (Media, bool, error) {
	if err := g.checkPresets(fn, presets); err != nil {
		return Media{}, false, err
	}
	switch x := v.(type) {
	case nil:
		return Media{}, false, nil
	case *Media:
		if x == nil {
			return Media{}, false, nil
		}
	case *Ref[Media]:
		if x == nil {
			return Media{}, false, nil
		}
		v = *x
	}
	if ref, isRef := v.(Ref[Media]); isRef && ref.Value == nil {
		v = ref.ID
	}
	if id, isID := v.(string); isID {
		if id == "" {
			return Media{}, false, nil
		}
		return Media{}, false, fmt.Errorf("pannier: %s was given the ID %q; expand the media field to read its item", fn, id)
	}
	m, ok := MediaOf(v)
	if !ok {
		if mv, isMap := v.(map[string]any); isMap && mv == nil {
			return Media{}, false, nil
		}
		return Media{}, false, fmt.Errorf("pannier: %s needs a media item, not a %T", fn, v)
	}
	return m, true, nil
}

// checkPresets returns an error naming a preset that does not exist.
func (g *Pannier) checkPresets(fn string, presets []string) error {
	names := g.presetNames()
	for _, p := range presets {
		if !slices.Contains(names, p) {
			return fmt.Errorf("pannier: %s was given the image preset %q, which does not exist; the presets are %s", fn, p, strings.Join(names, ", "))
		}
	}
	return nil
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

func number(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func decimal(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

// mediaDisk adapts a Laravel Go disk to store.MediaDisk, which the core
// packages define without importing Laravel Go's storage.
type mediaDisk struct{ *storage.Disk }

func (d mediaDisk) ReadStream(ctx context.Context, path string) (io.ReadCloser, error) {
	f, err := d.Disk.ReadStream(ctx, path)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Files lists every file under directory, at any depth.
func (d mediaDisk) Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.AllFiles(ctx, directory)
}

// variantURL makes a variant's URL absolute: at the request's host during
// a request, at APP_URL elsewhere, or a plain path when ctx carries no
// application, as when a program calls Store with a plain context.
func variantURL(ctx context.Context, path string) (link string) {
	link = "/api/v1/" + path
	defer func() {
		if recover() != nil {
			link = "/api/v1/" + path
		}
	}()
	return urls.To(ctx, link)
}
