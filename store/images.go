package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"regexp"
	"slices"

	"golang.org/x/image/draw"
)

// Image variants (ADR 0026): resized copies of the library's images, made
// on their first request from named presets. Everything here is pure Go,
// so the binary stays static and cgo-free.

// Fit says how a preset fits an image into its size.
type Fit string

const (
	// FitCover fills Width × Height exactly, cropping round the focal
	// point. It is the default when a preset gives both sizes.
	FitCover Fit = "cover"
	// FitWithin scales the image to fit inside the size, never cropping.
	// It is the default when a preset gives only one size.
	FitWithin Fit = "within"
)

// ImageFormat is the file format a preset writes.
type ImageFormat string

const (
	// FormatAuto writes PNG when the original can be transparent and has
	// transparent pixels, and JPEG otherwise.
	FormatAuto ImageFormat = ""
	FormatJPEG ImageFormat = "jpeg"
	FormatPNG  ImageFormat = "png"
	// FormatWebP and FormatAVIF are not built in: a preset that asks for
	// them needs an ImageEncoder.
	FormatWebP ImageFormat = "webp"
	FormatAVIF ImageFormat = "avif"
)

// ImagePreset is a named size that images are resized to. A variant is
// never larger than its original.
type ImagePreset struct {
	// Name identifies the preset in URLs and in the API: a letter, then
	// letters, digits or underscores, at most 32 characters.
	Name string
	// Width and Height are in pixels, 1 to 4,000. Give one or both.
	Width, Height int
	// Fit defaults to FitCover when both sizes are given, else FitWithin.
	Fit Fit
	// Format defaults to FormatAuto.
	Format ImageFormat
	// Quality is the JPEG quality, 1 to 100. It defaults to 82.
	Quality int
}

// ImageEncoder writes images in formats Pannier does not write itself,
// such as WebP or AVIF. An application may back it with a cgo or
// WebAssembly library of its choosing; Pannier calls it only for presets
// whose Format is FormatWebP or FormatAVIF.
type ImageEncoder interface {
	Encode(w io.Writer, img image.Image, format ImageFormat) error
}

// ThumbnailPreset names the preset the admin uses for grids and pickers.
// Pannier always has it; an application may change its size by listing a
// preset with this name.
const ThumbnailPreset = "thumbnail"

// DefaultThumbnail is the thumbnail preset unless an application changes it.
var DefaultThumbnail = ImagePreset{Name: ThumbnailPreset, Width: 400, Height: 400, Fit: FitWithin}

// Defaults for the image options.
const (
	// DefaultImageMaxPixels is the largest image, in pixels, that gets
	// variants: 40 megapixels, about 160 MB in memory while resizing.
	DefaultImageMaxPixels = 40_000_000
	// DefaultImageWorkers is how many variants a process makes at once.
	DefaultImageWorkers = 2
	// DefaultImageQuality is the JPEG quality of a preset that sets none.
	DefaultImageQuality = 82
	// MaxPresetSize is the largest width or height a preset may have.
	MaxPresetSize = 4000
)

// resizeVersion is the version of the resizing code. It is part of every
// variant's token, so raising it after a change that alters the pictures
// gives every variant a new URL.
const resizeVersion = 1

var presetName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

// ResolvePresets checks an application's presets and returns them with
// their defaults filled in, the built-in thumbnail first unless the
// application changes it. A preset in WebP or AVIF needs an encoder.
func ResolvePresets(presets []ImagePreset, encoder ImageEncoder) ([]ImagePreset, error) {
	out := make([]ImagePreset, 0, len(presets)+1)
	if !slices.ContainsFunc(presets, func(p ImagePreset) bool { return p.Name == ThumbnailPreset }) {
		out = append(out, DefaultThumbnail)
	}
	seen := map[string]bool{}
	for _, p := range presets {
		if !presetName.MatchString(p.Name) {
			return nil, fmt.Errorf("store: image preset %q: a name is a letter, then letters, digits or underscores, at most 32 characters", p.Name)
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("store: image preset %q is listed twice", p.Name)
		}
		seen[p.Name] = true
		if p.Width == 0 && p.Height == 0 {
			return nil, fmt.Errorf("store: image preset %q needs a width, a height or both", p.Name)
		}
		for _, n := range []int{p.Width, p.Height} {
			if n < 0 || n > MaxPresetSize {
				return nil, fmt.Errorf("store: image preset %q: sizes are 1 to %d pixels", p.Name, MaxPresetSize)
			}
		}
		switch p.Fit {
		case "":
			p.Fit = FitWithin
			if p.Width > 0 && p.Height > 0 {
				p.Fit = FitCover
			}
		case FitCover:
			if p.Width == 0 || p.Height == 0 {
				return nil, fmt.Errorf("store: image preset %q: FitCover needs both a width and a height", p.Name)
			}
		case FitWithin:
		default:
			return nil, fmt.Errorf("store: image preset %q: unknown fit %q", p.Name, p.Fit)
		}
		switch p.Format {
		case FormatAuto, FormatJPEG, FormatPNG:
		case FormatWebP, FormatAVIF:
			if encoder == nil {
				return nil, fmt.Errorf("store: image preset %q writes %s, which needs an ImageEncoder", p.Name, p.Format)
			}
		default:
			return nil, fmt.Errorf("store: image preset %q: unknown format %q", p.Name, p.Format)
		}
		if p.Quality == 0 {
			p.Quality = DefaultImageQuality
		}
		if p.Quality < 1 || p.Quality > 100 {
			return nil, fmt.Errorf("store: image preset %q: quality is 1 to 100", p.Name)
		}
		out = append(out, p)
	}
	return out, nil
}

// FocalPoint is the part of an image that matters most when it is cropped,
// from 0 to 1 measured from the top left. A nil focal point is the centre.
type FocalPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// center returns the point, or the centre for nil.
func (f *FocalPoint) center() (float64, float64) {
	if f == nil {
		return 0.5, 0.5
	}
	return f.X, f.Y
}

// plan works out a variant of an image of w×h: which part of the image it
// shows and how large it is. Cover takes the largest rectangle of the
// preset's shape, centred on the focal point and moved back inside the
// image; within shows the whole image. Neither makes the image larger.
func (p ImagePreset) plan(w, h int, focal *FocalPoint) (crop image.Rectangle, outW, outH int) {
	if w <= 0 || h <= 0 {
		return image.Rectangle{}, 0, 0
	}
	if p.Fit != FitCover {
		scale := 1.0
		if p.Width > 0 {
			scale = min(scale, float64(p.Width)/float64(w))
		}
		if p.Height > 0 {
			scale = min(scale, float64(p.Height)/float64(h))
		}
		return image.Rect(0, 0, w, h), max(1, round(float64(w)*scale)), max(1, round(float64(h)*scale))
	}
	cw, ch := w, h
	if w*p.Height > h*p.Width {
		cw = round(float64(h) * float64(p.Width) / float64(p.Height))
	} else {
		ch = round(float64(w) * float64(p.Height) / float64(p.Width))
	}
	cw, ch = min(max(cw, 1), w), min(max(ch, 1), h)
	fx, fy := focal.center()
	x := min(max(round(fx*float64(w)-float64(cw)/2), 0), w-cw)
	y := min(max(round(fy*float64(h)-float64(ch)/2), 0), h-ch)
	crop = image.Rect(x, y, x+cw, y+ch)
	if cw <= p.Width {
		return crop, cw, ch
	}
	return crop, p.Width, p.Height
}

func round(f float64) int { return int(math.Round(f)) }

// token is the part of a variant's URL that changes whenever its picture
// would: the original's path, the preset's settings, the focal point and
// the version of the resizing code.
func (p ImagePreset) token(path string, focal *FocalPoint) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "pannier variant %d\x00%s\x00%d\x00%d\x00%s\x00%s\x00%d\x00", resizeVersion, path, p.Width, p.Height, p.Fit, p.Format, p.Quality)
	if focal != nil {
		_, _ = fmt.Fprintf(h, "%.4f,%.4f", focal.X, focal.Y)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// output returns the format a preset writes for an original of mimeType.
// transparent says whether the original has transparent pixels; nil means
// it is not known, which counts as yes for a type that can have them.
func (p ImagePreset) output(mimeType string, transparent *bool) ImageFormat {
	if p.Format != FormatAuto {
		return p.Format
	}
	if canBeTransparent(mimeType) && (transparent == nil || *transparent) {
		return FormatPNG
	}
	return FormatJPEG
}

// extension returns a format's file extension.
func (f ImageFormat) extension() string {
	if f == FormatJPEG {
		return "jpg"
	}
	return string(f)
}

// ContentType returns a format's MIME type.
func (f ImageFormat) ContentType() string { return "image/" + string(f) }

// resizable reports whether Pannier can read images of this type.
func resizable(mimeType string) bool {
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

func canBeTransparent(mimeType string) bool {
	switch mimeType {
	case "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

// errTooLarge is returned for an image over the pixel limit.
var errTooLarge = errors.New("store: the image is too large to resize")

// decodeImage reads an image, refusing one over maxPixels before decoding
// it, and turns a JPEG the way its EXIF orientation says.
func decodeImage(data []byte, mimeType string, maxPixels int) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > int64(maxPixels) {
		return nil, errTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if mimeType == "image/jpeg" {
		img = orient(img, exifOrientation(bytes.NewReader(data)))
	}
	return img, nil
}

// render makes a variant of img and encodes it in format.
func render(img image.Image, p ImagePreset, focal *FocalPoint, format ImageFormat, encoder ImageEncoder) ([]byte, error) {
	b := img.Bounds()
	crop, w, h := p.plan(b.Dx(), b.Dy(), focal)
	crop = crop.Add(b.Min)
	var dst draw.Image
	if format == FormatJPEG {
		// JPEG has no transparency: what was transparent becomes white.
		rgba := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(rgba, rgba.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.CatmullRom.Scale(rgba, rgba.Bounds(), img, crop, draw.Over, nil)
		dst = rgba
	} else {
		nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(nrgba, nrgba.Bounds(), img, crop, draw.Src, nil)
		dst = nrgba
	}
	var out bytes.Buffer
	var err error
	switch format {
	case FormatJPEG:
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: p.Quality})
	case FormatPNG:
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, dst)
	default:
		if encoder == nil {
			return nil, fmt.Errorf("store: no ImageEncoder for %s", format)
		}
		err = encoder.Encode(&out, dst, format)
	}
	return out.Bytes(), err
}

// hasTransparency reports whether an image has a pixel that is not fully
// opaque.
func hasTransparency(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return !o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return true
			}
		}
	}
	return false
}

// exifOrientation reads the orientation tag (1 to 8) of a JPEG's EXIF
// data, or returns 1 when it has none. It reads only the segments before
// the image data.
func exifOrientation(r io.Reader) int {
	br := bufio.NewReader(r)
	var marker [2]byte
	if _, err := io.ReadFull(br, marker[:]); err != nil || marker != [2]byte{0xff, 0xd8} {
		return 1
	}
	for {
		if _, err := io.ReadFull(br, marker[:]); err != nil || marker[0] != 0xff {
			return 1
		}
		for marker[1] == 0xff { // Fill bytes.
			b, err := br.ReadByte()
			if err != nil {
				return 1
			}
			marker[1] = b
		}
		switch {
		case marker[1] == 0xda || marker[1] == 0xd9: // Start of scan or end of image.
			return 1
		case marker[1] >= 0xd0 && marker[1] <= 0xd7 || marker[1] == 0x01: // No length.
			continue
		}
		var length [2]byte
		if _, err := io.ReadFull(br, length[:]); err != nil {
			return 1
		}
		n := int(binary.BigEndian.Uint16(length[:])) - 2
		if n < 0 {
			return 1
		}
		if marker[1] != 0xe1 {
			if _, err := br.Discard(n); err != nil {
				return 1
			}
			continue
		}
		segment := make([]byte, n)
		if _, err := io.ReadFull(br, segment); err != nil {
			return 1
		}
		if o, ok := tiffOrientation(segment); ok {
			return o
		}
	}
}

// tiffOrientation reads the orientation from an APP1 segment that holds
// EXIF data.
func tiffOrientation(seg []byte) (int, bool) {
	tiff, ok := bytes.CutPrefix(seg, []byte("Exif\x00\x00"))
	if !ok || len(tiff) < 8 {
		return 0, false
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, false
	}
	if order.Uint16(tiff[2:]) != 42 {
		return 0, false
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 0, false
	}
	entries := int(order.Uint16(tiff[ifd:]))
	for i := range entries {
		at := ifd + 2 + i*12
		if at+12 > len(tiff) {
			return 0, false
		}
		if order.Uint16(tiff[at:]) != 0x0112 {
			continue
		}
		// A SHORT, stored in the first two bytes of the value.
		if order.Uint16(tiff[at+2:]) != 3 {
			return 0, false
		}
		o := int(order.Uint16(tiff[at+8:]))
		if o < 1 || o > 8 {
			return 0, false
		}
		return o, true
	}
	return 0, false
}

// swapsSides reports whether an EXIF orientation turns the image a
// quarter, so its shown width is its stored height.
func swapsSides(orientation int) bool { return orientation >= 5 && orientation <= 8 }

// orient turns and flips img as its EXIF orientation says, so it shows
// upright.
func orient(img image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dw, dh := w, h
	if swapsSides(orientation) {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch orientation {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			si, di := src.PixOffset(sx, sy), dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
