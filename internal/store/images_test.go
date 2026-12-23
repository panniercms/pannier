package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func TestResolvePresets(t *testing.T) {
	presets, err := ResolvePresets([]ImagePreset{
		{Name: "card", Width: 800, Height: 450},
		{Name: "content", Width: 1200},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(presets) != 3 || presets[0] != DefaultThumbnail {
		t.Fatalf("the thumbnail comes first: %+v", presets)
	}
	if presets[1].Fit != FitCover || presets[1].Quality != DefaultImageQuality || presets[2].Fit != FitWithin {
		t.Errorf("defaults: %+v", presets)
	}
	again, err := ResolvePresets(presets, nil)
	if err != nil || len(again) != 3 {
		t.Errorf("resolving twice changes nothing: %+v %v", again, err)
	}
	if mine, _ := ResolvePresets([]ImagePreset{{Name: "thumbnail", Width: 200}}, nil); len(mine) != 1 || mine[0].Width != 200 {
		t.Errorf("an application may change the thumbnail's size: %+v", mine)
	}
	for _, c := range []struct {
		preset ImagePreset
		want   string
	}{
		{ImagePreset{Name: "2x", Width: 10}, "a name is a letter"},
		{ImagePreset{Name: "card-wide", Width: 10}, "a name is a letter"},
		{ImagePreset{Name: "none"}, "needs a width, a height or both"},
		{ImagePreset{Name: "huge", Width: 5000}, "sizes are 1 to 4000"},
		{ImagePreset{Name: "half", Width: 10, Fit: FitCover}, "needs both a width and a height"},
		{ImagePreset{Name: "modern", Width: 10, Format: FormatWebP}, "needs an ImageEncoder"},
		{ImagePreset{Name: "bad", Width: 10, Quality: 101}, "quality is 1 to 100"},
	} {
		if _, err := ResolvePresets([]ImagePreset{c.preset}, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.preset, err, c.want)
		}
	}
}

func TestPlanCropsRoundTheFocalPoint(t *testing.T) {
	card := ImagePreset{Name: "card", Width: 800, Height: 450, Fit: FitCover}
	square := ImagePreset{Name: "square", Width: 100, Height: 100, Fit: FitCover}
	within := ImagePreset{Name: "thumbnail", Width: 400, Height: 400, Fit: FitWithin}
	wide := ImagePreset{Name: "content", Width: 1200, Fit: FitWithin}
	for _, c := range []struct {
		name   string
		preset ImagePreset
		w, h   int
		focal  *FocalPoint
		crop   image.Rectangle
		ow, oh int
	}{
		{"centre by default", card, 1600, 1200, nil, image.Rect(0, 150, 1600, 1050), 800, 450},
		{"focal point", square, 4000, 3000, &FocalPoint{X: 0.62, Y: 0.35}, image.Rect(980, 0, 3980, 3000), 100, 100},
		{"moved back inside on the right", square, 4000, 3000, &FocalPoint{X: 1, Y: 1}, image.Rect(1000, 0, 4000, 3000), 100, 100},
		{"moved back inside at the top", card, 1000, 1000, &FocalPoint{X: 0.5, Y: 0}, image.Rect(0, 0, 1000, 563), 800, 450},
		{"a tall image", card, 900, 1600, &FocalPoint{X: 0.5, Y: 0.8}, image.Rect(0, 1027, 900, 1533), 800, 450},
		{"never larger than the original", card, 400, 300, nil, image.Rect(0, 38, 400, 263), 400, 225},
		{"within keeps the shape", within, 1600, 1067, &FocalPoint{X: 0.1, Y: 0.1}, image.Rect(0, 0, 1600, 1067), 400, 267},
		{"within, one side", wide, 3000, 1000, nil, image.Rect(0, 0, 3000, 1000), 1200, 400},
		{"within never enlarges", wide, 600, 400, nil, image.Rect(0, 0, 600, 400), 600, 400},
	} {
		crop, ow, oh := c.preset.plan(c.w, c.h, c.focal)
		if crop != c.crop || ow != c.ow || oh != c.oh {
			t.Errorf("%s: crop %v to %d×%d, want %v to %d×%d", c.name, crop, ow, oh, c.crop, c.ow, c.oh)
		}
	}
}

func TestTokenIsStable(t *testing.T) {
	card := ImagePreset{Name: "card", Width: 800, Height: 450, Fit: FitCover, Quality: 82}
	path := "media/0193a5b0-7c1d-7e2f-8a9b-0c1d2e3f4a5b.jpg"
	token := card.token(path, nil)
	// The token is part of public URLs: it must not change between
	// releases unless the pictures do (then raise resizeVersion).
	if token != "b1ccd57eefdf" {
		t.Errorf("token = %s; it changed for the same inputs", token)
	}
	if len(token) != 12 || card.token(path, nil) != token {
		t.Errorf("token %q is not 12 stable hex characters", token)
	}
	for name, other := range map[string]string{
		"focal point": card.token(path, &FocalPoint{X: 0.62, Y: 0.35}),
		"path":        card.token("media/other.jpg", nil),
		"size":        ImagePreset{Name: "card", Width: 801, Height: 450, Fit: FitCover, Quality: 82}.token(path, nil),
		"quality":     ImagePreset{Name: "card", Width: 800, Height: 450, Fit: FitCover, Quality: 90}.token(path, nil),
		"format":      ImagePreset{Name: "card", Width: 800, Height: 450, Fit: FitCover, Quality: 82, Format: FormatPNG}.token(path, nil),
	} {
		if other == token {
			t.Errorf("changing the %s keeps the token", name)
		}
	}
}

func TestOutputFormat(t *testing.T) {
	yes, no := true, false
	auto := ImagePreset{Name: "card"}
	for _, c := range []struct {
		mime        string
		transparent *bool
		preset      ImagePreset
		want        ImageFormat
	}{
		{"image/jpeg", &no, auto, FormatJPEG},
		{"image/png", &no, auto, FormatJPEG},
		{"image/png", &yes, auto, FormatPNG},
		{"image/png", nil, auto, FormatPNG},
		{"image/gif", &yes, auto, FormatPNG},
		{"image/webp", &no, auto, FormatJPEG},
		{"image/png", &yes, ImagePreset{Name: "card", Format: FormatJPEG}, FormatJPEG},
		{"image/jpeg", &no, ImagePreset{Name: "card", Format: FormatPNG}, FormatPNG},
	} {
		if got := c.preset.output(c.mime, c.transparent); got != c.want {
			t.Errorf("%s (transparent %v, %q): %s, want %s", c.mime, c.transparent, c.preset.Format, got, c.want)
		}
	}
	opaque := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range opaque.Pix {
		opaque.Pix[i] = 0xff
	}
	if hasTransparency(opaque) {
		t.Error("an opaque image has no transparency")
	}
	opaque.SetNRGBA(1, 1, color.NRGBA{A: 0x80})
	if !hasTransparency(opaque) {
		t.Error("a half-transparent pixel is transparency")
	}
}

func TestDecodeChecksThePixelLimitFirst(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	// Make the header claim 100,000 × 100,000 pixels. Decoding such an
	// image would need 40 GB; reading its header costs nothing.
	data := b.Bytes()
	ihdr := data[8+8 : 8+8+13]
	binary.BigEndian.PutUint32(ihdr[0:], 100_000)
	binary.BigEndian.PutUint32(ihdr[4:], 100_000)
	binary.BigEndian.PutUint32(data[8+8+13:], crc32.ChecksumIEEE(data[8+4:8+8+13]))
	if _, err := decodeImage(data, "image/png", DefaultImageMaxPixels); !errors.Is(err, errTooLarge) {
		t.Fatalf("decodeImage = %v, want errTooLarge", err)
	}
	if _, err := decodeImage(b.Bytes()[:20], "image/png", DefaultImageMaxPixels); err == nil {
		t.Error("a broken file decodes")
	}
}

// jpegWithOrientation returns a w×h JPEG whose EXIF data says orientation.
func jpegWithOrientation(t *testing.T, w, h, orientation int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.Set(0, 0, color.RGBA{A: 0xff}) // A black pixel in the stored top left.
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	// An APP1 segment: Exif header, a big-endian TIFF header and one IFD
	// entry, tag 0x0112 (orientation), type SHORT, count 1.
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(orientation), 0, 0, 0, 0, 0, 0}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := append([]byte{0xff, 0xe1, 0, 0}, payload...)
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	data := b.Bytes()
	return append(append(append([]byte{}, data[:2]...), segment...), data[2:]...)
}

func TestEXIFOrientation(t *testing.T) {
	for o := 1; o <= 8; o++ {
		data := jpegWithOrientation(t, 4, 2, o)
		if got := exifOrientation(bytes.NewReader(data)); got != o {
			t.Errorf("orientation %d read as %d", o, got)
		}
	}
	data := jpegWithOrientation(t, 4, 2, 6)
	img, err := decodeImage(data, "image/jpeg", DefaultImageMaxPixels)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 2 || b.Dy() != 4 {
		t.Fatalf("orientation 6 turns 4×2 into 2×4, got %v", b)
	}
	// Turned a quarter clockwise, the stored top left is now the top right.
	if r, _, _, _ := img.At(1, 0).RGBA(); r > 0x4000 {
		t.Errorf("the black pixel is not at the top right")
	}
	s := &Store{media: &MediaOptions{MaxPixels: DefaultImageMaxPixels}}
	info := s.inspect(bytes.NewReader(data), "image/jpeg")
	if info.width != 2 || info.height != 4 || info.transparent != false {
		t.Errorf("stored size %v×%v (transparent %v), want the shown 2×4", info.width, info.height, info.transparent)
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, image.NewGray(image.Rect(0, 0, 3, 1)), nil); err != nil {
		t.Fatal(err)
	}
	if got := exifOrientation(bytes.NewReader(plain.Bytes())); got != 1 {
		t.Errorf("a JPEG without EXIF: %d", got)
	}
}
