// Package samples makes the files the tests of form uploads send (ADR
// 0034, phase 4): good files of each allowed type, and hostile ones
// (renamed executables, polyglots, ZIP bombs, macros), written at test
// time so no malware is committed. None of them does anything when run:
// the executables are headers and zeros.
package samples

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"io"
	"strconv"
	"strings"
)

// PDF is a small PDF.
func PDF() []byte {
	return []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n")
}

// PNG is a 1×1 PNG.
func PNG() []byte {
	return []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89" +
		"\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")
}

// JPEG is the start of a JPEG: enough for its type.
func JPEG() []byte {
	return append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"), bytes.Repeat([]byte{0}, 64)...)
}

// WebP is the start of a WebP.
func WebP() []byte {
	return append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00"), bytes.Repeat([]byte{0}, 32)...)
}

// Text is plain text.
func Text() []byte { return []byte("Dear team,\nplease find my notes below.\n") }

// ELF is the header of a Linux executable, then zeros.
func ELF() []byte {
	return append([]byte("\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x3e\x00"), bytes.Repeat([]byte{0}, 128)...)
}

// EXE is the header of a Windows executable, then zeros.
func EXE() []byte {
	b := make([]byte, 256)
	copy(b, "MZ")
	b[0x3c] = 0x80
	copy(b[0x80:], "PE\x00\x00")
	return b
}

// HTML is a web page with a script.
func HTML() []byte {
	return []byte("<!DOCTYPE html><html><head><script>alert(document.cookie)</script></head><body></body></html>")
}

// SVG is an image with a script.
func SVG() []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
}

// JPEGWithZip is a JPEG with a ZIP appended: a polyglot.
func JPEGWithZip() []byte { return append(JPEG(), DOCX()...) }

// PDFWithHTML is a PDF that is also a web page.
func PDFWithHTML() []byte {
	return append(PDF(), []byte("<html><script>alert(document.cookie)</script></html>")...)
}

// Entry is a file in an archive. Method is zip.Deflate unless set.
type Entry struct {
	Name   string
	Data   []byte
	Method uint16
}

// Zip writes an archive of entries, in order.
func Zip(entries ...Entry) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	w.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	for _, e := range entries {
		method := e.Method
		if method == 0 && e.Name != "mimetype" {
			method = zip.Deflate
		}
		f, err := w.CreateHeader(&zip.FileHeader{Name: e.Name, Method: method})
		if err != nil {
			panic(err)
		}
		if _, err := f.Write(e.Data); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// docxParts are the parts Word writes first.
func docxParts() []Entry {
	return []Entry{
		{Name: "[Content_Types].xml", Data: []byte(`<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`)},
		{Name: "_rels/.rels", Data: []byte(`<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`)},
		{Name: "word/document.xml", Data: []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>My CV</w:t></w:r></w:p></w:body></w:document>`)},
	}
}

// DOCX is a small Word document.
func DOCX(more ...Entry) []byte { return Zip(append(docxParts(), more...)...) }

// ODT is a small OpenDocument text.
func ODT(more ...Entry) []byte {
	return Zip(append([]Entry{
		{Name: "mimetype", Data: []byte("application/vnd.oasis.opendocument.text"), Method: zip.Store},
		{Name: "content.xml", Data: []byte(`<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`)},
		{Name: "META-INF/manifest.xml", Data: []byte(`<?xml version="1.0"?><manifest/>`)},
	}, more...)...)
}

// DOCXWithPrefix is a Word document with bytes before its first header: a
// ZIP behind another format.
func DOCXWithPrefix() []byte { return append([]byte("GIF89a hidden in front "), DOCX()...) }

// DOCXAppended is a Word document with bytes after its end.
func DOCXAppended() []byte { return append(DOCX(), []byte("<script>appended</script>")...) }

// DOCXWithMacros is a Word document with a VBA project.
func DOCXWithMacros() []byte {
	return DOCX(Entry{Name: "word/vbaProject.bin", Data: []byte("macros")})
}

// DOCXWithActiveX is a Word document with an ActiveX control.
func DOCXWithActiveX() []byte {
	return DOCX(Entry{Name: "word/activeX/activeX1.xml", Data: []byte("<ax/>")})
}

// ODTWithScripts is an OpenDocument text with Basic macros.
func ODTWithScripts() []byte {
	return ODT(Entry{Name: "Basic/Standard/Module1.xml", Data: []byte("<script/>")})
}

// DOCXWithPath is a Word document with an entry that climbs out of its
// directory.
func DOCXWithPath(name string) []byte { return DOCX(Entry{Name: name, Data: []byte("x")}) }

// BombNested is a Word document in the style of 42.zip: sixteen entries,
// each a few kilobytes that would unpack to 4 MiB.
func BombNested() []byte {
	block := bytes.Repeat([]byte{0}, 4<<20)
	var more []Entry
	for i := range 16 {
		more = append(more, Entry{Name: "word/media/layer" + strings.Repeat("a", i+1) + ".zip", Data: block})
	}
	return DOCX(more...)
}

// BombLarge is a Word document with an entry that declares 4 GiB.
func BombLarge() []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range docxParts() {
		f, _ := w.Create(e.Name)
		_, _ = f.Write(e.Data)
	}
	raw := []byte{0x03, 0x00} // An empty deflate stream.
	f, err := w.CreateRaw(&zip.FileHeader{
		Name: "word/media/huge.bin", Method: zip.Deflate,
		CompressedSize64: uint64(len(raw)), UncompressedSize64: 4<<30 - 2,
	})
	if err != nil {
		panic(err)
	}
	_, _ = f.Write(raw)
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// BombEntries is a Word document with 100,000 entries.
func BombEntries() []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range docxParts() {
		f, _ := w.Create(e.Name)
		_, _ = f.Write(e.Data)
	}
	for i := range 100000 {
		if _, err := w.CreateHeader(&zip.FileHeader{Name: "word/x/" + strconv.Itoa(i), Method: zip.Store}); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}
