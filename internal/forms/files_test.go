package forms_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/forms/samples"
)

var everyType = forms.FileTypes

func checkBytes(t *testing.T, data []byte, name string, accept ...string) (forms.CheckedFile, *forms.Refusal) {
	t.Helper()
	if len(accept) == 0 {
		accept = everyType
	}
	return forms.CheckFile(bytes.NewReader(data), int64(len(data)), name, accept)
}

func TestCheckFileAcceptsEachTypeOfTheAllowList(t *testing.T) {
	for _, c := range []struct {
		data          []byte
		name          string
		typ, mime, as string
	}{
		{samples.PDF(), "cv.pdf", forms.FilePDF, "application/pdf", "cv.pdf"},
		{samples.PNG(), "photo.PNG", forms.FilePNG, "image/png", "photo.PNG"},
		{samples.JPEG(), "photo.jpeg", forms.FileJPEG, "image/jpeg", "photo.jpeg"},
		{samples.JPEG(), "photo.jpg", forms.FileJPEG, "image/jpeg", "photo.jpg"},
		{samples.WebP(), "photo.webp", forms.FileWebP, "image/webp", "photo.webp"},
		{samples.Text(), "notes.txt", forms.FileText, "text/plain", "notes.txt"},
		{samples.DOCX(), "cv.docx", forms.FileDOCX, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "cv.docx"},
		{samples.ODT(), "cv.odt", forms.FileODT, "application/vnd.oasis.opendocument.text", "cv.odt"},
		// A name without an extension gets the type's first.
		{samples.PDF(), "cv", forms.FilePDF, "application/pdf", "cv.pdf"},
		{samples.JPEG(), "photo.", forms.FileJPEG, "image/jpeg", "photo.jpg"},
	} {
		got, refusal := checkBytes(t, c.data, c.name)
		if refusal != nil {
			t.Errorf("%s: refused with %s", c.name, refusal.Key)
			continue
		}
		if got.Type.Name != c.typ || got.MIME != c.mime || got.Name != c.as {
			t.Errorf("%s: got %s %s %q, want %s %s %q", c.name, got.Type.Name, got.MIME, got.Name, c.typ, c.mime, c.as)
		}
		if len(got.SHA256) != 64 {
			t.Errorf("%s: SHA-256 %q", c.name, got.SHA256)
		}
	}
}

func TestCheckFileRefusesWhatTheFieldDoesNotAccept(t *testing.T) {
	if _, r := checkBytes(t, samples.PNG(), "photo.png", forms.FilePDF); r == nil || r.Key != forms.MsgFileType {
		t.Fatalf("a PNG for a PDF field: %+v", r)
	}
	if _, r := checkBytes(t, samples.DOCX(), "cv.docx", forms.FilePDF); r == nil || r.Key != forms.MsgFileType {
		t.Fatalf("a DOCX for a PDF field: %+v", r)
	}
	if _, r := checkBytes(t, samples.ODT(), "cv.odt", forms.FileDOCX); r == nil || r.Key != forms.MsgFileType {
		t.Fatalf("an ODT for a DOCX field: %+v", r)
	}
}

// Risk: a renamed executable (cv.pdf holding a Windows or ELF binary; cv.exe
// holding a PDF; cv\u202Efdp.exe).
func TestCheckFileRefusesRenamedExecutables(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		key  string
	}{
		{"cv.pdf", samples.EXE(), forms.MsgFileType},
		{"cv.pdf", samples.ELF(), forms.MsgFileType},
		{"cv.exe", samples.PDF(), forms.MsgFileName},
		{"cv\u202Efdp.exe", samples.PDF(), forms.MsgFileName},
		{"cv.pdf.exe", samples.PDF(), forms.MsgFileName},
		{"page.html", samples.HTML(), forms.MsgFileType},
		{"page.pdf", samples.HTML(), forms.MsgFileType},
		{"logo.svg", samples.SVG(), forms.MsgFileType},
		{"logo.png", samples.SVG(), forms.MsgFileType},
		{"empty.pdf", nil, forms.MsgFileType},
	} {
		got, r := checkBytes(t, c.data, c.name)
		if r == nil {
			t.Errorf("%q accepted as %s %q", c.name, got.MIME, got.Name)
			continue
		}
		if r.Key != c.key {
			t.Errorf("%q refused with %s, want %s", c.name, r.Key, c.key)
		}
	}
	// The message names the extension and the type.
	_, r := checkBytes(t, samples.PDF(), "cv.exe")
	text := r.Text(forms.DefaultMessages, []string{"en"})
	if text != "The file's name ends in .exe, but it is a PDF file. Rename it and choose it again." {
		t.Fatalf("message: %q", text)
	}
}

// Risk: a polyglot (a JPEG with a ZIP appended; a PDF that is also HTML; a
// DOCX with bytes before its first header).
func TestCheckFileJudgesPolyglotsByTheirLeadingBytes(t *testing.T) {
	got, r := checkBytes(t, samples.JPEGWithZip(), "photo.jpg")
	if r != nil || got.MIME != "image/jpeg" || got.Extension != "jpg" {
		t.Fatalf("JPEG with a ZIP: %+v %+v", got, r)
	}
	got, r = checkBytes(t, samples.PDFWithHTML(), "cv.pdf")
	if r != nil || got.MIME != "application/pdf" {
		t.Fatalf("PDF with HTML: %+v %+v", got, r)
	}
	for name, data := range map[string][]byte{
		"a DOCX with a prefix":       samples.DOCXWithPrefix(),
		"a DOCX with bytes appended": samples.DOCXAppended(),
	} {
		if got, r := checkBytes(t, data, "cv.docx", forms.FileDOCX, forms.FilePDF); r == nil {
			t.Errorf("%s accepted as %s", name, got.MIME)
		}
	}
}

// countingReader counts the bytes read from a file.
type countingReader struct {
	r    io.ReaderAt
	read atomic.Int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.read.Add(int64(n))
	return n, err
}

// Risk: a ZIP bomb in a DOCX (a nested archive in the style of 42.zip, an
// entry declaring 4 GiB, 100,000 entries).
func TestCheckFileRefusesZipBombsByWhatTheyDeclare(t *testing.T) {
	for name, data := range map[string][]byte{
		"42.zip style":    samples.BombNested(),
		"4 GiB declared":  samples.BombLarge(),
		"100,000 entries": samples.BombEntries(),
	} {
		r := &countingReader{r: bytes.NewReader(data)}
		got, refusal := forms.CheckFile(r, int64(len(data)), "cv.docx", []string{forms.FileDOCX})
		if refusal == nil {
			t.Errorf("%s accepted as %s", name, got.MIME)
			continue
		}
		if refusal.Key != forms.MsgFileRefused {
			t.Errorf("%s refused with %s", name, refusal.Key)
		}
		if n := r.read.Load(); n >= 64<<10 {
			t.Errorf("%s: the check read %d bytes of a %d-byte file", name, n, len(data))
		}
	}
}

func TestCheckFileRefusesActiveContentAndPathsInArchives(t *testing.T) {
	for name, data := range map[string][]byte{
		"macros":             samples.DOCXWithMacros(),
		"ActiveX":            samples.DOCXWithActiveX(),
		"Basic in an ODT":    samples.ODTWithScripts(),
		"a climbing entry":   samples.DOCXWithPath("word/../../etc/passwd"),
		"an absolute entry":  samples.DOCXWithPath("/etc/passwd"),
		"a backslash entry":  samples.DOCXWithPath(`word\..\x`),
		"a drive letter":     samples.DOCXWithPath("C:/x"),
		"a ZIP without word": samples.Zip(samples.Entry{Name: "a.txt", Data: []byte("x")}),
		"an ODT with a compressed mimetype": samples.Zip(
			samples.Entry{Name: "mimetype", Data: []byte("application/vnd.oasis.opendocument.text"), Method: 8},
			samples.Entry{Name: "content.xml", Data: []byte("<x/>")}),
		"an ODT with another mimetype": samples.Zip(
			samples.Entry{Name: "mimetype", Data: []byte("application/vnd.oasis.opendocument.spreadsheet")},
			samples.Entry{Name: "content.xml", Data: []byte("<x/>")}),
		"a repeated entry": samples.DOCX(samples.Entry{Name: "word/document.xml", Data: []byte("again")}),
	} {
		if got, r := checkBytes(t, data, "cv.docx", forms.FileDOCX, forms.FileODT); r == nil {
			t.Errorf("%s accepted as %s", name, got.MIME)
		}
	}
}

func TestCheckFileNeverOpensAnEntryButAnODTsMimetype(t *testing.T) {
	// A DOCX whose document part is not valid deflate data passes: the
	// check reads the directory, never an entry.
	data := samples.DOCX()
	at := bytes.Index(data, []byte("word/document.xml"))
	corrupt := bytes.Clone(data)
	for i := at + len("word/document.xml"); i < at+len("word/document.xml")+8 && i < len(corrupt); i++ {
		corrupt[i] ^= 0xff
	}
	if _, r := checkBytes(t, corrupt, "cv.docx", forms.FileDOCX); r != nil {
		t.Fatalf("a DOCX with a corrupt entry was refused (%s): the check decompressed it", r.Key)
	}
}

// Risk: a path in a file name.
func TestCleanFilenameKeepsTheLastElementWithoutFormatCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"../../x.pdf":           "x.pdf",
		`..\..\x.pdf`:           "x.pdf",
		"/etc/x.pdf":            "x.pdf",
		`C:\x.pdf`:              "x.pdf",
		"x\x00.pdf":             "x.pdf",
		"cv\u202Efdp.exe":       "cvfdp.exe",
		"cv\u200b\u2066.p":      "cv.p",
		"  spaced.pdf  ":        "spaced.pdf",
		"":                      "file.pdf",
		"..":                    "file.pdf",
		"Lebenslauf_Müller.pdf": "Lebenslauf_Müller.pdf",
	} {
		if got := forms.CleanFilename(in, "pdf"); got != want {
			t.Errorf("CleanFilename(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("ä", 300) + ".pdf"
	if got := forms.CleanFilename(long, "pdf"); len([]rune(got)) != 255 || !strings.HasSuffix(got, ".pdf") {
		t.Fatalf("a long name: %d characters", len([]rune(got)))
	}
}

func TestFileHelpersForTheDefinition(t *testing.T) {
	if got := forms.AcceptAttribute([]string{forms.FilePDF, forms.FileJPEG}); got != "application/pdf,.pdf,image/jpeg,.jpg,.jpeg" {
		t.Fatalf("accept attribute: %q", got)
	}
	for n, want := range map[int64]string{5 << 20: "5 MB", 25 << 20: "25 MB", 2621440: "2.5 MB", 300 << 10: "300 KB", 10: "10 B"} {
		if got := forms.FormatSize(n); got != want {
			t.Errorf("FormatSize(%d) = %q, want %q", n, got, want)
		}
	}
}

// FuzzCheckFile feeds CheckFile any bytes and name, starting from the
// samples: it must never panic, never take a refused type, and an
// accepted name must end with one of its type's extensions and hold no
// path or format character.
func FuzzCheckFile(f *testing.F) {
	for _, seed := range [][]byte{
		samples.PDF(), samples.PNG(), samples.JPEG(), samples.WebP(), samples.Text(), samples.DOCX(), samples.ODT(),
		samples.EXE(), samples.ELF(), samples.HTML(), samples.SVG(), samples.JPEGWithZip(), samples.PDFWithHTML(),
		samples.DOCXWithPrefix(), samples.DOCXWithMacros(), samples.ODTWithScripts(),
	} {
		f.Add(seed, "cv.pdf")
		f.Add(seed, "cv\u202Efdp.exe")
	}
	f.Fuzz(func(t *testing.T, data []byte, name string) {
		got, refusal := forms.CheckFile(bytes.NewReader(data), int64(len(data)), name, forms.FileTypes)
		if refusal != nil {
			return
		}
		if !slices.Contains(forms.FileTypes, got.Type.Name) {
			t.Fatalf("accepted a type off the list: %+v", got)
		}
		if !slices.Contains(got.Type.Extensions, got.Extension) || !strings.HasSuffix(strings.ToLower(got.Name), "."+got.Extension) {
			t.Fatalf("name %q does not end with its type's extension %v", got.Name, got.Type.Extensions)
		}
		if strings.ContainsAny(got.Name, "/\\\x00") || strings.ContainsFunc(got.Name, func(r rune) bool { return r < 0x20 || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) }) {
			t.Fatalf("name %q holds a path or a format character", got.Name)
		}
	})
}

// uploadOf makes an upload of data, held in a temporary file as Laravel
// Go holds one.
func uploadOf(t *testing.T, field, name string, data []byte) forms.Upload {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return forms.Upload{Field: field, Name: name, Size: int64(len(data)), Open: func() (forms.UploadFile, error) { return os.Open(path) }}
}

func fileForm(fields ...map[string]any) *forms.Definition {
	list := []any{map[string]any{"_type": "form_text", "name": "name", "label": "Name"}}
	for _, f := range fields {
		list = append(list, f)
	}
	d := forms.Parse(map[string]any{"id": "f", "slug": "jobs", "status": "open", forms.FieldFields: list})
	return &d
}

func TestValidateWithFilesChecksRequiredCountSizeAndType(t *testing.T) {
	d := fileForm(
		map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "required": true, "accept": []any{"pdf", "docx"}, "max_size_mb": 1},
		map[string]any{"_type": "form_file", "name": "photos", "label": "Photos", "accept": []any{"jpeg", "png"}, "max_files": 2},
	)
	c := forms.Check{Messages: forms.DefaultMessages, Chain: []string{"en"}, Now: time.Now()}
	limits := forms.FileLimits{MaxFileSize: 20 << 20, MaxUpload: 25 << 20}
	errorsOf := func(input map[string]any, files ...forms.Upload) map[string][]string {
		_, _, errs := forms.ValidateWithFiles(d, input, files, c, limits)
		return errs.Map()
	}
	want := func(got map[string][]string, field, msg string) {
		t.Helper()
		if !slices.Contains(got[field], msg) {
			t.Fatalf("%s: got %v, want %q", field, got, msg)
		}
	}
	// A required file field with no file, as a JSON body sends.
	want(errorsOf(map[string]any{"name": "Ada"}), "cv", "Choose a file.")
	want(errorsOf(map[string]any{"name": "Ada", "cv": "cv.pdf"}), "cv", "Choose a file.")
	pdf := uploadOf(t, "cv", "cv.pdf", samples.PDF())
	// One byte over the field's megabyte.
	big := uploadOf(t, "cv", "cv.pdf", append(samples.PDF(), bytes.Repeat([]byte(" "), 1<<20+1-len(samples.PDF()))...))
	want(errorsOf(nil, big), "cv", "Choose a file of at most 1 MB.")
	// max_files + 1.
	jpeg := samples.JPEG()
	want(errorsOf(nil, pdf, uploadOf(t, "photos", "a.jpg", jpeg), uploadOf(t, "photos", "b.jpg", jpeg), uploadOf(t, "photos", "c.jpg", jpeg)),
		"photos", "Choose at most 2 files.")
	// A type the field does not take.
	want(errorsOf(nil, uploadOf(t, "cv", "cv.png", samples.PNG())), "cv", "Choose a file of one of these types: PDF, DOCX.")
	// A file under a field that takes none, and under no field.
	want(errorsOf(nil, pdf, uploadOf(t, "name", "x.pdf", samples.PDF())), "name", "This answer is not valid.")
	want(errorsOf(nil, pdf, uploadOf(t, "other", "x.pdf", samples.PDF())), "other", "This form has no field named other.")
	// All files over MaxUpload.
	_, _, errs := forms.ValidateWithFiles(d, nil, []forms.Upload{pdf, uploadOf(t, "photos", "a.jpg", jpeg)}, c, forms.FileLimits{MaxFileSize: 1 << 20, MaxUpload: 100})
	want(errs.Map(), "cv", "The files are too large: at most 100 B in all.")

	// Accepted, in the order sent, with the values without the files.
	values, accepted, errs := forms.ValidateWithFiles(d, map[string]any{"name": "Ada"}, []forms.Upload{uploadOf(t, "photos", "a.jpg", jpeg), pdf}, c, limits)
	if len(errs) > 0 {
		t.Fatal(errs.Map())
	}
	if len(accepted) != 2 || accepted[0].Field != "photos" || accepted[1].Field != "cv" || accepted[1].CheckedFile.Name != "cv.pdf" {
		t.Fatalf("accepted: %+v", accepted)
	}
	if _, ok := values["cv"]; ok || values["name"] != "Ada" {
		t.Fatalf("values: %v", values)
	}
}

func TestValidateWithFilesKeepsTheReasonOverAFieldsOwnMessage(t *testing.T) {
	d := fileForm(map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "required": true, "accept": []any{"pdf"}, "error_message": "Attach your CV."})
	c := forms.Check{Messages: forms.DefaultMessages, Chain: []string{"en"}}
	_, _, errs := forms.ValidateWithFiles(d, nil, nil, c, forms.FileLimits{})
	if got := errs.Map()["cv"]; len(got) != 1 || got[0] != "Attach your CV." {
		t.Fatalf("no file: %v", got)
	}
	_, _, errs = forms.ValidateWithFiles(d, nil, []forms.Upload{uploadOf(t, "cv", "cv.exe", samples.PDF())}, c, forms.FileLimits{})
	if got := errs.Map()["cv"]; len(got) != 1 || !strings.Contains(got[0], ".exe") {
		t.Fatalf("a refused file: %v", got)
	}
}

func TestFileFieldInTheDefinition(t *testing.T) {
	d := fileForm(map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "accept": []any{"docx", "pdf"}, "max_size_mb": 2, "max_files": 3})
	f := d.Field("cv")
	if f == nil || !f.IsFile() || !d.HasFiles() {
		t.Fatalf("field: %+v", f)
	}
	if !slices.Equal(f.Accept, []string{"pdf", "docx"}) || f.MaxSize != 2<<20 || f.MaxFiles != 3 ||
		f.AcceptTypes != "application/pdf,.pdf,application/vnd.openxmlformats-officedocument.wordprocessingml.document,.docx" {
		t.Fatalf("field: %+v", f)
	}
	if bytes, files := d.UploadLimit(1<<20, 25<<20); bytes != 3<<20 || files != 3 {
		t.Fatalf("upload limit capped at 1 MiB a file: %d bytes, %d files", bytes, files)
	}
	// The defaults: every type, 5 MiB, one file.
	d = fileForm(map[string]any{"_type": "form_file", "name": "cv", "label": "CV"})
	f = d.Field("cv")
	if !slices.Equal(f.Accept, forms.FileTypes) || f.MaxSize != forms.DefaultFileSize || f.MaxFiles != 1 {
		t.Fatalf("defaults: %+v", f)
	}
	// A file field is no column of the compiled collection.
	if d.Compile().Field("cv") != nil {
		t.Fatal("the file field was compiled")
	}
}

func TestCheckFormRefusesFileFieldsOutOfRange(t *testing.T) {
	file := func(extra map[string]any) map[string]any {
		item := map[string]any{"_type": "form_file", "name": "cv", "label": "CV"}
		for k, v := range extra {
			item[k] = v
		}
		return item
	}
	problems := func(items ...map[string]any) []string {
		list := make([]any, 0, len(items))
		for _, it := range items {
			list = append(list, it)
		}
		var keys []string
		for _, p := range forms.CheckForm(map[string]any{forms.FieldFields: list}, false, 10<<20) {
			keys = append(keys, p.Field+" "+p.Message.Key)
		}
		return keys
	}
	for _, c := range []struct {
		item map[string]any
		want string
	}{
		{file(map[string]any{"accept": []any{}}), "fields.0.accept server.forms.accept"},
		{file(map[string]any{"max_size_mb": 0}), "fields.0.max_size_mb server.forms.maxSize"},
		{file(map[string]any{"max_size_mb": 11}), "fields.0.max_size_mb server.forms.maxSize"},
		{file(map[string]any{"max_files": 0}), "fields.0.max_files server.forms.maxFiles"},
		{file(map[string]any{"max_files": 6}), "fields.0.max_files server.forms.maxFiles"},
		{file(map[string]any{"default": "cv.pdf"}), "fields.0.default server.forms.fileDefault"},
	} {
		if got := problems(c.item); !slices.Contains(got, c.want) {
			t.Errorf("%v: got %v, want %s", c.item, got, c.want)
		}
	}
	if got := problems(file(map[string]any{"accept": []any{"pdf"}, "max_size_mb": 10, "max_files": 5})); len(got) > 0 {
		t.Fatalf("a valid file field: %v", got)
	}
	var six []map[string]any
	for i := range 6 {
		six = append(six, map[string]any{"_type": "form_file", "name": "f" + string(rune('a'+i)), "label": "F"})
	}
	if got := problems(six...); !slices.Contains(got, "fields.5.name server.forms.tooManyFileFields") {
		t.Fatalf("six file fields: %v", got)
	}
}

func TestFileFieldLimitsAreStructureAcrossLocales(t *testing.T) {
	en := []map[string]any{{"_type": "form_file", "name": "cv", "label": "CV", "accept": []any{"pdf"}, "max_size_mb": 1}}
	same := []map[string]any{{"_type": "form_file", "name": "cv", "label": "Lebenslauf", "help": "PDF", "accept": []any{"pdf"}, "max_size_mb": 1}}
	if m := forms.CheckLocale(en, same, "English", "Deutsch"); !m.IsZero() {
		t.Fatalf("labels may differ: %v", m)
	}
	for _, other := range []map[string]any{
		{"_type": "form_file", "name": "cv", "label": "CV", "accept": []any{"pdf", "docx"}, "max_size_mb": 1},
		{"_type": "form_file", "name": "cv", "label": "CV", "accept": []any{"pdf"}, "max_size_mb": 2},
		{"_type": "form_file", "name": "cv", "label": "CV", "accept": []any{"pdf"}, "max_size_mb": 1, "max_files": 2},
	} {
		if m := forms.CheckLocale(en, []map[string]any{other}, "English", "Deutsch"); m.Key != "server.forms.localeDiffers" {
			t.Errorf("%v: %v", other, m)
		}
	}
}

func TestFileFieldNameIsKeptOnceThereAreSubmissions(t *testing.T) {
	used := forms.UsedBy([]map[string]any{{"_type": "form_file", "_key": "k1", "name": "cv"}})
	renamed := map[string]any{forms.FieldFields: []any{map[string]any{"_type": "form_file", "_key": "k1", "name": "resume"}}}
	if p := forms.CheckNames(renamed, used); len(p) != 1 || p[0].Message.Key != "server.forms.renamed" {
		t.Fatalf("renamed: %v", p)
	}
	retyped := map[string]any{forms.FieldFields: []any{map[string]any{"_type": "form_text", "_key": "k2", "name": "cv"}}}
	if p := forms.CheckNames(retyped, used); len(p) != 1 || p[0].Message.Key != "server.forms.retyped" {
		t.Fatalf("retyped: %v", p)
	}
}

// A visitor chooses the name's length, so cleaning a long one must cost
// what reading it does. Laravel Go stops at 16 KiB of part headers; this
// does not rely on it.
func TestCleanFilenameIsQuickOnALongName(t *testing.T) {
	start := time.Now()
	got := forms.CleanFilename(strings.Repeat("ä", 1<<20)+".pdf", "pdf")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a name of a million characters took %s", took)
	}
	if n := utf8.RuneCountInString(got); n != 255 || !strings.HasSuffix(got, "ä.pdf") {
		t.Errorf("cleaned to %d characters ending %q", n, got[len(got)-8:])
	}
}

// An editor gives a field's largest file in whole megabytes. A site whose
// own limit is not one rounds up, and never leaves an editor without a
// number to give; the site's limit still applies to each file.
func TestAFileFieldsSizeIsInMegabytes(t *testing.T) {
	refused := func(size any, maxFile int64) bool {
		list := []any{map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "max_size_mb": size}}
		return len(forms.CheckForm(map[string]any{forms.FieldFields: list}, false, maxFile)) > 0
	}
	for _, c := range []struct {
		size    any
		maxFile int64
		want    bool
	}{
		{20, 20 << 20, false}, {21, 20 << 20, true}, {5 << 20, 20 << 20, true},
		{3, 5 << 19, false}, {4, 5 << 19, true}, {1, 500 << 10, false}, {2, 500 << 10, true},
	} {
		if got := refused(c.size, c.maxFile); got != c.want {
			t.Errorf("%v MB on a site that takes %d bytes: refused %v, want %v", c.size, c.maxFile, got, c.want)
		}
	}
	d := fileForm(map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "max_size_mb": 3})
	if got := d.Field("cv").MaxSize; got != 3<<20 {
		t.Errorf("the definition gives %d bytes, want 3 MiB", got)
	}
}
