package openapi

import (
	"fmt"
	"strings"

	"github.com/panniercms/pannier/schema"
)

// Content localisation (ADR 0029). Only collections with localized fields
// change: their records gain _locale, _locales and _fallback, their reads
// and writes take ?locale= (reads also ?fallback=), and each has an
// AllLocales record and input, which ?locale=* returns and takes, with
// every localized field an object keyed by locale code.

// usesLocales reports whether any collection has localized fields.
func usesLocales(reg *schema.Registry) bool {
	for _, c := range reg.Collections() {
		if c.IsLocalized() {
			return true
		}
	}
	return false
}

// localeSchemas returns the Locale schema, the configured codes.
func localeSchemas(reg *schema.Registry) Object {
	var labels []string
	for _, l := range reg.Locales() {
		labels = append(labels, fmt.Sprintf("%s (%s)", l.Code, l.Label))
	}
	return Object{
		"Locale": Object{
			"type": "string", "enum": reg.LocaleCodes(),
			"description": "A locale content is written in: " + strings.Join(labels, ", ") + ". The default is " + reg.DefaultLocale() + ".",
		},
	}
}

// localeProperties adds the keys a localized record has to a record
// schema's properties, and returns the required ones. all is a read of
// every locale, which has no _fallback.
func localeProperties(props Object, all, defaults bool) []string {
	props["_locale"] = Object{"$ref": "#/components/schemas/Locale", "readOnly": true, "description": "The locale the localized fields are in."}
	props["_locales"] = Object{"type": "array", "items": ref("Locale"), "readOnly": true,
		"description": "The locales the record has values in, the default always among them."}
	if all {
		props["_locale"] = Object{"const": schema.AllLocales, "readOnly": true, "description": "Every locale: each localized field is an object keyed by locale code."}
		return []string{"_locale", "_locales"}
	}
	props["_fallback"] = Object{"type": "object", "additionalProperties": ref("Locale"), "readOnly": true,
		"description": "The localized fields whose value comes from another locale than the one asked for, and that locale."}
	if defaults {
		// Site strings (ADR 0040) end their chain at the default from Go.
		props["_fallback"] = Object{"type": "object", "additionalProperties": Object{"anyOf": []any{ref("Locale"), Object{"const": "default"}}}, "readOnly": true,
			"description": "The localized fields whose value comes from another locale than the one asked for, and that locale, or default for a field that reads as its default."}
	}
	return []string{"_fallback", "_locale", "_locales"}
}

// hasReadDefaults reports whether a field of c has a ReadDefault.
func hasReadDefaults(c *schema.Collection) bool {
	for _, f := range c.Fields {
		if f.ReadDefault != nil {
			return true
		}
	}
	return false
}

// localizedNote describes a localized field.
const localizedNote = "Localized: holds a value per locale."

// byLocale is the schema of a localized field's values in every locale.
// Only the default locale's may be required. In another locale, null is a
// missing translation, also for a list, which is never null otherwise.
func byLocale(reg *schema.Registry, f *schema.Field, readField func(*schema.Field) *schema.Field, input bool) Object {
	props := Object{}
	for _, code := range reg.LocaleCodes() {
		g := readField(f)
		if code != reg.DefaultLocale() && g.Required {
			loose := *g
			loose.Required = false
			g = &loose
		}
		s := fieldSchema(reg, g, input)
		if code != reg.DefaultLocale() {
			if t, ok := s["type"].(string); ok {
				s["type"] = []string{t, "null"}
			}
		}
		props[code] = s
	}
	s := Object{"type": "object", "title": f.Label, "description": localizedNote + " By locale code.", "properties": props, "additionalProperties": false}
	if !input {
		s["required"] = reg.LocaleCodes()
	}
	return s
}

// allLocalesSchema is recordSchema for a read with ?locale=*.
func allLocalesSchema(reg *schema.Registry, c *schema.Collection, draft bool) Object {
	s := recordSchema(reg, c, draft)
	props := s["properties"].(Object)
	for _, f := range c.LocalizedFields() {
		props[f.Name] = byLocale(reg, f, func(f *schema.Field) *schema.Field { return ReadField(reg, f, draft) }, false)
	}
	required, _ := s["required"].([]string)
	s["required"] = append(required, localeProperties(props, true, false)...)
	s["title"] = fmt.Sprint(s["title"], " (every locale)")
	desc, _ := s["description"].(string)
	s["description"] = strings.TrimSpace(desc + " As ?locale=* returns it.")
	return s
}

// allLocalesInput is inputSchema for a write with ?locale=*. Nothing is
// required: a locale left out keeps its values, and null removes one.
func allLocalesInput(reg *schema.Registry, c *schema.Collection) Object {
	s := inputSchema(reg, c)
	props := s["properties"].(Object)
	for _, f := range c.LocalizedFields() {
		if !writable(f) {
			continue
		}
		props[f.Name] = byLocale(reg, f, func(f *schema.Field) *schema.Field { return f }, true)
	}
	delete(s, "required")
	s["title"] = c.Singular + " input in every locale"
	s["description"] = "As ?locale=* takes it: each localized field an object keyed by locale code. A locale left out keeps its values; null removes one. The default locale's required fields apply."
	return s
}

// writable reports whether input may set f: not a sequence, which Pannier
// fills, nor a field the application's code sets (ADR 0050). A localized
// one of those is in the records only.
func writable(f *schema.Field) bool { return f.Sequence == "" && !f.SetByCode }

// localize adds what a localized collection's API has to the document.
func localize(reg *schema.Registry, c *schema.Collection, name, base string, tag []string, schemas, paths Object) {
	// The records and inputs.
	for _, n := range []string{name, name + "Draft"} {
		rec, ok := schemas[n].(Object)
		if !ok {
			continue
		}
		props := rec["properties"].(Object)
		for _, f := range c.LocalizedFields() {
			s := props[f.Name].(Object)
			desc, _ := s["description"].(string)
			s["description"] = strings.TrimSpace(desc + " " + localizedNote)
		}
		required, _ := rec["required"].([]string)
		rec["required"] = append(required, localeProperties(props, false, hasReadDefaults(c))...)
	}
	for _, f := range c.LocalizedFields() {
		if !writable(f) {
			continue
		}
		s := schemas[name+"Input"].(Object)["properties"].(Object)[f.Name].(Object)
		desc, _ := s["description"].(string)
		s["description"] = strings.TrimSpace(desc + " " + localizedNote + " Sets the value in the locale the write names.")
	}
	schemas[name+"AllLocales"] = allLocalesSchema(reg, c, false)
	schemas[name+"AllLocalesInput"] = allLocalesInput(reg, c)
	schemas[name+"AllLocalesPage"] = pageSchema(name + "AllLocales")
	all, allPage, allWritten := ref(name+"AllLocales"), ref(name+"AllLocalesPage"), ref(name+"AllLocales")
	if c.Drafts {
		schemas[name+"DraftAllLocales"] = allLocalesSchema(reg, c, true)
		schemas[name+"DraftAllLocalesPage"] = pageSchema(name + "DraftAllLocales")
		all = Object{"anyOf": []any{ref(name + "AllLocales"), ref(name + "DraftAllLocales")}}
		allPage = Object{"anyOf": []any{ref(name + "AllLocalesPage"), ref(name + "DraftAllLocalesPage")}}
		allWritten = ref(name + "DraftAllLocales")
	}

	// Reads take ?locale= and ?fallback=; writes ?locale=.
	readParams := []Object{localeParam(reg, true), fallbackParam()}
	writeParam := localeParam(reg, false)
	either := func(op Object, also any) {
		res := op["responses"].(Object)
		for _, status := range []string{"200", "201"} {
			r, ok := res[status].(Object)
			if !ok {
				continue
			}
			media := r["content"].(Object)["application/json"].(Object)
			media["schema"] = Object{"anyOf": []any{media["schema"], also}}
		}
	}
	list := paths[base].(Object)["get"].(Object)
	list["parameters"] = append(list["parameters"].([]Object), readParams...)
	either(list, allPage)
	get := paths[base+"/{id}"].(Object)["get"].(Object)
	get["parameters"] = append(get["parameters"].([]Object), readParams...)
	either(get, all)
	for _, op := range []Object{paths[base].(Object)["post"].(Object), paths[base+"/{id}"].(Object)["patch"].(Object)} {
		op["parameters"] = []Object{writeParam}
		op["requestBody"] = Object{"required": true, "content": Object{"application/json": Object{"schema": Object{
			"anyOf": []any{op["requestBody"].(Object)["content"].(Object)["application/json"].(Object)["schema"], ref(name + "AllLocalesInput")},
		}}}}
		either(op, allWritten)
	}
	filter := list["parameters"].([]Object)
	for _, p := range filter {
		if p["name"] == "filter" {
			p["description"] = fmt.Sprint(p["description"], " filter[_locales][any|all|none]=de,el keeps records by the locales they have values in.")
		}
	}

	written := ref(name)
	if c.Drafts {
		written = ref(name + "Draft")
	}
	paths[base+"/{id}/locales/{locale}"] = Object{
		"parameters": []Object{idParam(), {"name": "locale", "in": "path", "required": true, "schema": ref("Locale")}},
		"delete": Object{
			"operationId": "delete" + name + "Locale",
			"summary":     "Remove the values of " + article(c) + " in one locale",
			"description": "The localized fields then read their fallback's values. The default locale cannot be removed; delete the record instead. Returns the record in that locale.",
			"tags":        tag,
			"responses":   responses("200", written, "401", "403", "404", "422"),
		},
	}
}

// localeParam documents ?locale=. A read may ask for every locale with *;
// so may a write.
func localeParam(reg *schema.Registry, read bool) Object {
	desc := "Write the localized fields in this locale; the default is " + reg.DefaultLocale() + ". Shared fields change in every locale. * takes every locale, as AllLocalesInput."
	if read {
		desc = "Return the localized fields in this locale, falling back along its chain to the default locale (" + reg.DefaultLocale() + "). * returns every locale, as AllLocales."
	}
	return Object{"name": "locale", "in": "query", "description": desc,
		"schema": Object{"type": "string", "enum": append(append([]string{}, reg.LocaleCodes()...), schema.AllLocales)}}
}

func fallbackParam() Object {
	return queryParam("fallback", "boolean", "false returns only the locale's own values: a localized field without one is null. Default true.")
}
