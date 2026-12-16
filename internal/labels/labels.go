// Package labels reads an application's translations of the labels its
// developers write in Go (ADR 0036, section 4a): collection and field
// names, help, section and tab titles, select options and block types.
//
// An application passes a file system of JSON files, one per language,
// named by the language's BCP 47 tag (el.json, pt-PT.json), in any folder:
//
//	{
//	  "articles": "Άρθρα",
//	  "articles.singular": "Άρθρο",
//	  "articles.title": "Τίτλος",
//	  "articles.status.option.draft": "Πρόχειρο"
//	}
//
// The keys are the ones schema.Collection.Labels lists. A key a file lacks
// is shown as written in Go. The package imports nothing of HTTP, so the
// admin, pannier:doctor and pannier:translations share it.
package labels

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"golang.org/x/text/language"

	"github.com/panniercms/pannier/schema"
)

// File is one language's translations.
type File struct {
	// Tag is the language, in canonical form ("pt-PT").
	Tag string
	// Path is where the file is in the file system it was read from.
	Path string
	// Text holds the translations by key.
	Text map[string]string
}

// Translations are the files of an application, by language. The zero
// value and nil have none: every label is shown as written.
type Translations struct {
	files map[string]*File
}

// Load reads every <tag>.json file in fsys, at any depth. A nil fsys has
// none. A file that is not a JSON object of strings, a name that is not a
// language tag, and two files for one language are errors: the
// application would start with labels that silently stay English.
func Load(fsys fs.FS) (*Translations, error) {
	t := &Translations{files: map[string]*File{}}
	if fsys == nil {
		return t, nil
	}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Ext(name) != ".json" {
			return nil
		}
		base := strings.TrimSuffix(path.Base(name), ".json")
		tag, err := language.Parse(base)
		if err != nil {
			return fmt.Errorf("labels: %s: the name is not a language tag such as el.json or pt-PT.json", name)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("labels: %w", err)
		}
		text, err := parse(data)
		if err != nil {
			return fmt.Errorf("labels: %s: %w", name, err)
		}
		canonical := tag.String()
		if other, ok := t.files[canonical]; ok {
			return fmt.Errorf("labels: %s and %s are both for %s; keep one", other.Path, name, canonical)
		}
		t.files[canonical] = &File{Tag: canonical, Path: name, Text: text}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// parse reads a file: one JSON object of strings.
func parse(data []byte) (map[string]string, error) {
	var raw map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("not a JSON object of labels: %w", err)
	}
	out := make(map[string]string, len(raw))
	for key, value := range raw {
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("%q is not text; each value is a label, as a string", key)
		}
		if strings.TrimSpace(text) == "" {
			// An empty value is a key a translator has not done yet.
			continue
		}
		out[key] = text
	}
	return out, nil
}

// Text returns the translation of key in the language tag.
func (t *Translations) Text(tag, key string) (string, bool) {
	if t == nil || key == "" {
		return "", false
	}
	f, ok := t.files[tag]
	if !ok {
		return "", false
	}
	text, ok := f.Text[key]
	return text, ok
}

// Has reports whether there is a file for the language tag.
func (t *Translations) Has(tag string) bool {
	if t == nil {
		return false
	}
	_, ok := t.files[tag]
	return ok
}

// Files lists the files, by tag.
func (t *Translations) Files() []*File {
	if t == nil {
		return nil
	}
	out := make([]*File, 0, len(t.files))
	for _, tag := range slices.Sorted(maps.Keys(t.files)) {
		out = append(out, t.files[tag])
	}
	return out
}

// Keys lists every label of the collections, in their order, then the
// extra labels (an application's dashboard widgets, ADR 0047), without
// duplicates: what a translation file may hold.
func Keys(collections []*schema.Collection, extra ...schema.LabelText) []schema.LabelText {
	var out []schema.LabelText
	seen := map[string]bool{}
	add := func(l schema.LabelText) {
		if seen[l.Key] {
			return
		}
		seen[l.Key] = true
		out = append(out, l)
	}
	for _, c := range collections {
		for _, l := range c.Labels() {
			add(l)
		}
	}
	for _, l := range extra {
		add(l)
	}
	return out
}

// Coverage is how much of the labels one file translates.
type Coverage struct {
	File *File
	// Translated and Total count the labels a translator writes (not the
	// fields Pannier translates itself).
	Translated, Total int
	// Missing are the keys of those labels the file lacks, in order.
	Missing []string
	// Stale are keys the file has that no label has any more: a field
	// renamed or removed, in sorted order.
	Stale []string
}

// Check measures each file against the collections' labels.
func (t *Translations) Check(collections []*schema.Collection, extra ...schema.LabelText) []Coverage {
	keys := Keys(collections, extra...)
	known := make(map[string]bool, len(keys))
	for _, k := range keys {
		known[k.Key] = true
	}
	var out []Coverage
	for _, f := range t.Files() {
		c := Coverage{File: f}
		for _, k := range keys {
			if k.Builtin {
				continue
			}
			c.Total++
			if _, ok := f.Text[k.Key]; ok {
				c.Translated++
			} else {
				c.Missing = append(c.Missing, k.Key)
			}
		}
		for _, key := range slices.Sorted(maps.Keys(f.Text)) {
			if !known[key] {
				c.Stale = append(c.Stale, key)
			}
		}
		out = append(out, c)
	}
	return out
}

// Write returns a translation file for a translator: every label a
// developer wrote, in the collections' order, with existing's text where
// it has some and the English otherwise; with english false, missing
// labels are left empty instead, so a translator sees what is left. Keys
// existing has that no label has any more are kept at the end, so nothing
// a translator wrote is lost; pannier:doctor reports them.
func Write(collections []*schema.Collection, existing map[string]string, english bool, extra ...schema.LabelText) []byte {
	var buf bytes.Buffer
	buf.WriteString("{\n")
	first := true
	entry := func(key, text string) {
		if !first {
			buf.WriteString(",\n")
		}
		first = false
		k, _ := json.Marshal(key)
		v, _ := marshal(text)
		buf.WriteString("  ")
		buf.Write(k)
		buf.WriteString(": ")
		buf.Write(v)
	}
	seen := map[string]bool{}
	for _, l := range Keys(collections, extra...) {
		if l.Builtin {
			continue
		}
		seen[l.Key] = true
		text, ok := existing[l.Key]
		if !ok {
			text = ""
			if english {
				text = l.Text
			}
		}
		entry(l.Key, text)
	}
	for _, key := range slices.Sorted(maps.Keys(existing)) {
		if !seen[key] {
			entry(key, existing[key])
		}
	}
	buf.WriteString("\n}\n")
	return buf.Bytes()
}

// marshal writes s as JSON without escaping <, > and &, which labels may
// hold and translators should see as written.
func marshal(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Parse reads one translation file's contents, as Load does.
func Parse(data []byte) (map[string]string, error) { return parse(data) }
