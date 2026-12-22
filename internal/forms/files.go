package forms

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"
)

// The files visitors send (ADR 0034, phase 4). A file is judged from its
// bytes against an allow-list, and its name must agree with what it is.
// Nothing here decompresses or decodes a visitor's file: DOCX and ODT,
// which are ZIP archives, are judged by their central directory alone,
// and the only bytes of an entry ever read are an ODT's 64-byte mimetype.

// FileType is a kind of file a file field may take: its name in a field's
// accept, the MIME type judged from its bytes, the extensions its name may
// end with (the first is added to a name without one), and how a visitor
// message names it.
type FileType struct {
	Name       string
	MIME       string
	Extensions []string
	Label      string
}

// The names of the allow-list's types.
const (
	FilePDF  = "pdf"
	FilePNG  = "png"
	FileJPEG = "jpeg"
	FileWebP = "webp"
	FileText = "text"
	FileDOCX = "docx"
	FileODT  = "odt"
)

// The MIME types of DOCX and ODT.
const (
	mimeDOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	mimeODT  = "application/vnd.oasis.opendocument.text"
)

// allowList is every kind of file a form may take, in the order a field's
// accept lists them. SVG, HTML, executables, archives, legacy Office files
// and anything else are refused because they are not here.
var allowList = []FileType{
	{Name: FilePDF, MIME: "application/pdf", Extensions: []string{"pdf"}, Label: "PDF"},
	{Name: FilePNG, MIME: "image/png", Extensions: []string{"png"}, Label: "PNG"},
	{Name: FileJPEG, MIME: "image/jpeg", Extensions: []string{"jpg", "jpeg"}, Label: "JPEG"},
	{Name: FileWebP, MIME: "image/webp", Extensions: []string{"webp"}, Label: "WebP"},
	{Name: FileText, MIME: "text/plain", Extensions: []string{"txt"}, Label: "TXT"},
	{Name: FileDOCX, MIME: mimeDOCX, Extensions: []string{"docx"}, Label: "DOCX"},
	{Name: FileODT, MIME: mimeODT, Extensions: []string{"odt"}, Label: "ODT"},
}

// FileTypes are the names of the allow-list's types, in its order: a file
// field's accept is a choice of them, and all of them by default.
var FileTypes = func() []string {
	out := make([]string, 0, len(allowList))
	for _, t := range allowList {
		out = append(out, t.Name)
	}
	return out
}()

// FileTypeNamed returns the allow-list's type called name.
func FileTypeNamed(name string) (FileType, bool) {
	for _, t := range allowList {
		if t.Name == name {
			return t, true
		}
	}
	return FileType{}, false
}

// FileTypeLabel names the allow-list's type of the MIME type mime for a
// person, such as "PDF", or "" for a type not on it.
func FileTypeLabel(mime string) string {
	for _, t := range allowList {
		if t.MIME == mime {
			return t.Label
		}
	}
	return ""
}

// AcceptAttribute is the HTML accept attribute of a file input that takes
// the types accept names: each MIME type and its extensions, such as
// "application/pdf,.pdf,image/jpeg,.jpg,.jpeg".
func AcceptAttribute(accept []string) string {
	var parts []string
	for _, name := range accept {
		if t, ok := FileTypeNamed(name); ok {
			parts = append(parts, t.MIME)
			for _, ext := range t.Extensions {
				parts = append(parts, "."+ext)
			}
		}
	}
	return strings.Join(parts, ",")
}

// FileLabels names the types accept names for a visitor, such as "PDF,
// DOCX".
func FileLabels(accept []string) string {
	var labels []string
	for _, name := range accept {
		if t, ok := FileTypeNamed(name); ok {
			labels = append(labels, t.Label)
		}
	}
	return strings.Join(labels, ", ")
}

// FormatSize writes a number of bytes as a visitor reads it: "5 MB",
// "2.5 MB", "300 KB". A megabyte here is 2²⁰ bytes, as the limits are.
func FormatSize(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MB", n>>20)
	case n >= 1<<20:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<20)), ".0") + " MB"
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+(1<<10)-1)>>10)
	}
	return fmt.Sprintf("%d B", n)
}

// CleanFilename makes the name a browser sent safe to show and to offer as
// a download name: its last element only, without control characters or
// Unicode format characters (category Cf, such as the bidirectional
// overrides U+202A–U+202E and U+2066–U+2069 and zero-width characters, so
// "cv\u202Efdp.exe" cannot pass as "cvexe.pdf"), at most 255 characters.
// A name left empty becomes "file" with ext. It is never used as a path.
func CleanFilename(name, ext string) string {
	name = strings.ReplaceAll(name, "\x00", "")
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || name == "/" {
		name = "file"
		if ext != "" {
			name += "." + ext
		}
	}
	// The end is kept, with the extension. The length is counted once: a
	// visitor chooses it, so the work must not grow with its square.
	for extra := utf8.RuneCountInString(name) - 255; extra > 0; extra-- {
		_, size := utf8.DecodeRuneInString(name)
		name = name[size:]
	}
	return name
}

// CheckedFile is a file CheckFile accepted.
type CheckedFile struct {
	// Type is the allow-list's type, and MIME its MIME type.
	Type FileType
	MIME string
	// Extension is the extension the name ends with, without the dot.
	Extension string
	// Name is the cleaned name, with the type's extension when the
	// visitor's had none.
	Name string
	// SHA256 is the file's hash, in hex.
	SHA256 string
}

// Refusal is why a file was refused, as a visitor message key and its
// parameters.
type Refusal struct {
	Key    string
	Params []any
}

// Text writes the refusal in the first locale of chain.
func (r Refusal) Text(m Messages, chain []string) string { return m.Text(chain, r.Key, r.Params...) }

// The limits of the ZIP directory check.
const (
	zipMaxEntries      = 1000
	zipMaxDirectory    = 512 << 10
	zipMaxUncompressed = 100 << 20
	zipRatioFrom       = 1 << 20
	zipMaxRatio        = 100
	odtMimetypeMax     = 64
)

// CheckFile judges a file a visitor sent, of size bytes read from r, named
// name, for a field that accepts the types accept names. In order: the
// type comes from the bytes (with the library and version Laravel Go's
// Upload.ContentType uses) and must be on accept; the name is cleaned; its
// extension must be one of the type's (a name without one gets the
// type's first); a DOCX or ODT must pass the ZIP directory check; and the
// SHA-256 is computed by reading the file once. It returns the accepted
// file, or the refusal for the visitor.
func CheckFile(r io.ReaderAt, size int64, name string, accept []string) (CheckedFile, *Refusal) {
	refuseType := &Refusal{Key: MsgFileType, Params: []any{"types", FileLabels(accept)}}
	if size <= 0 {
		return CheckedFile{}, refuseType
	}
	detected, err := mimetype.DetectReader(io.NewSectionReader(r, 0, size))
	if err != nil {
		return CheckedFile{}, refuseType
	}
	mime, _, _ := strings.Cut(detected.String(), ";")
	var t FileType
	switch mime {
	case "application/zip", mimeDOCX, mimeODT:
		// mimetype only guesses a ZIP's format from the local headers in
		// its first bytes; the central directory decides.
		format, refusal := checkZip(r, size, mime)
		if refusal != nil {
			if !slices.Contains(accept, FileDOCX) && !slices.Contains(accept, FileODT) {
				return CheckedFile{}, refuseType
			}
			return CheckedFile{}, refusal
		}
		t, _ = FileTypeNamed(format)
	default:
		found := false
		for _, candidate := range allowList {
			if candidate.MIME == mime && candidate.Name != FileDOCX && candidate.Name != FileODT {
				t, found = candidate, true
				break
			}
		}
		if !found {
			return CheckedFile{}, refuseType
		}
	}
	if !slices.Contains(accept, t.Name) {
		return CheckedFile{}, refuseType
	}
	clean := CleanFilename(name, t.Extensions[0])
	clean = strings.TrimRight(clean, ". ")
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(clean), "."))
	switch {
	case clean == "":
		clean, ext = "file."+t.Extensions[0], t.Extensions[0]
	case ext == "" || strings.ContainsAny(ext, " "):
		clean, ext = clean+"."+t.Extensions[0], t.Extensions[0]
	case !slices.Contains(t.Extensions, ext):
		return CheckedFile{}, &Refusal{Key: MsgFileName, Params: []any{"ext", ext, "type", t.Label}}
	}
	if utf8.RuneCountInString(clean) > 255 {
		clean = CleanFilename(clean, ext)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(r, 0, size)); err != nil {
		return CheckedFile{}, &Refusal{Key: MsgFileRefused}
	}
	return CheckedFile{Type: t, MIME: t.MIME, Extension: ext, Name: clean, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// checkZip judges a ZIP archive by its central directory, without
// extracting anything, and returns which format it is: FileDOCX or
// FileODT. guessed is what mimetype read from its first bytes, which
// breaks a tie.
func checkZip(r io.ReaderAt, size int64, guessed string) (string, *Refusal) {
	refused := &Refusal{Key: MsgFileRefused}
	// The first local header is at byte 0: nothing comes before the
	// archive.
	var head [4]byte
	if _, err := r.ReadAt(head[:], 0); err != nil || string(head[:]) != "PK\x03\x04" {
		return "", refused
	}
	// The end of central directory record and its comment end the file:
	// nothing is appended. The record is the last 22 bytes and the
	// comment, at most 64 KiB.
	// A short comment is found in the last kilobyte; only an archive with
	// a long one costs a read of the last 64 KiB.
	var buf []byte
	var tail int64
	end := -1
	for _, want := range []int64{1 << 10, 22 + 0xffff} {
		tail = min(size, want)
		buf = make([]byte, tail)
		if _, err := r.ReadAt(buf, size-tail); err != nil && err != io.EOF {
			return "", refused
		}
		for i := len(buf) - 22; i >= 0; i-- {
			if string(buf[i:i+4]) == "PK\x05\x06" && int(binary.LittleEndian.Uint16(buf[i+20:])) == len(buf)-i-22 {
				end = i
				break
			}
		}
		if end >= 0 || tail == size {
			break
		}
	}
	if end < 0 {
		return "", refused
	}
	record := buf[end:]
	entries := binary.LittleEndian.Uint16(record[10:])
	dirSize := binary.LittleEndian.Uint32(record[12:])
	dirOffset := binary.LittleEndian.Uint32(record[16:])
	// A document never needs ZIP64, which is how an archive declares more
	// than 65,535 entries or 4 GiB: refused, before its directory is read.
	if entries == 0xffff || dirSize == 0xffffffff || dirOffset == 0xffffffff {
		return "", refused
	}
	if entries == 0 || entries > zipMaxEntries || dirSize > zipMaxDirectory ||
		int64(dirOffset)+int64(dirSize) != size-tail+int64(end) {
		return "", refused
	}
	zr, err := zip.NewReader(r, size)
	if err != nil || len(zr.File) != int(entries) {
		return "", refused
	}
	seen := map[string]bool{}
	var total uint64
	for _, f := range zr.File {
		name := f.Name
		if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) || strings.ContainsRune(name, 0) ||
			(len(name) > 1 && name[1] == ':') || slices.Contains(strings.Split(name, "/"), "..") || seen[name] {
			return "", refused
		}
		seen[name] = true
		// A ZIP bomb is refused by what it declares, never by unpacking
		// it.
		total += f.UncompressedSize64
		if total > zipMaxUncompressed {
			return "", refused
		}
		if f.UncompressedSize64 > zipRatioFrom && f.UncompressedSize64 > zipMaxRatio*max(f.CompressedSize64, 1) {
			return "", refused
		}
		lower := strings.ToLower(name)
		if lower == "word/vbaproject.bin" || strings.HasPrefix(lower, "word/activex/") ||
			strings.HasPrefix(lower, "basic/") || strings.HasPrefix(lower, "scripts/") {
			return "", refused
		}
	}
	docx := seen["[Content_Types].xml"] && seen["word/document.xml"]
	odt := seen["content.xml"] && odtMimetype(zr.File[0])
	switch {
	case docx && odt && guessed == mimeODT:
		return FileODT, nil
	case docx:
		return FileDOCX, nil
	case odt:
		return FileODT, nil
	}
	return "", refused
}

// odtMimetype reports whether f is an ODT's mimetype entry: named
// mimetype, stored uncompressed, at most 64 bytes, reading exactly the
// ODT's MIME type. Its raw bytes are the only bytes of an entry read.
func odtMimetype(f *zip.File) bool {
	if f.Name != "mimetype" || f.Method != zip.Store || f.CompressedSize64 > odtMimetypeMax || f.UncompressedSize64 != f.CompressedSize64 {
		return false
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(raw, odtMimetypeMax+1))
	return err == nil && bytes.Equal(b, []byte(mimeODT))
}
