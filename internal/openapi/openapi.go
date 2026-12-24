// Package openapi describes Pannier's REST API as an OpenAPI 3.1 document,
// generated from the collections. The document is served at
// /api/v1/openapi.json and written by the pannier:generate command.
package openapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Options sets the parts of the document that do not come from the models.
type Options struct {
	// Title defaults to "<product> API".
	Title string
	// Version is the API document's version, such as the application's
	// release. It defaults to "0.0.0".
	Version string
	// BasePath is where the collection routes live. It defaults to "/api/v1".
	BasePath string
	// ImagePresets names the image presets, which are the properties of
	// every image's variants. It defaults to the built-in thumbnail.
	ImagePresets []string
	// Routed names the collections whose records have a URL on the site
	// (pannier.Config.Site.Routes), which gives them _url. With any, the
	// site's sitemaps and robots.txt are documented under /seo/.
	Routed []string
	// Sitemaps names the routed collections with sitemap files. It
	// defaults to Routed.
	Sitemaps []string
	// SitePages says the site lists pages that are not records, which have
	// a sitemap file of their own.
	SitePages bool
	// Redirects names the collection redirects.Collection gave, whose rules
	// /seo/redirect and /seo/redirects answer with (ADR 0033), or "".
	Redirects string
	// Forms says the registry has forms.Collection(): the forms' definition,
	// submit and submissions endpoints are described (ADR 0034).
	Forms bool
	// Menus names the collection menus.Collection gave, whose records have
	// _menu (ADR 0040), or "".
	Menus string
	// Actions are the application's record actions (ADR 0050), whose
	// POST /{collection}/{id}/actions/{action} is described.
	Actions []Action
}

// Action is a record action as the document describes it.
type Action struct {
	ID         string
	Collection string
	Label      string
	Confirm    string
	Fields     []*schema.Field
}

// Object is a JSON object. Generators build the document from nested
// Objects; encoding/json sorts their keys, so output is stable.
type Object = map[string]any

// Build returns the OpenAPI document for the collections in reg.
func Build(reg *schema.Registry, opts Options) Object {
	if opts.Title == "" {
		opts.Title = brand.Name + " API"
	}
	if opts.Version == "" {
		opts.Version = "0.0.0"
	}
	if opts.BasePath == "" {
		opts.BasePath = "/api/v1"
	}
	if len(opts.ImagePresets) == 0 {
		opts.ImagePresets = []string{"thumbnail"}
	}

	paths := Object{}
	schemas := Object{
		"ValidationError": Object{
			"type":     "object",
			"required": []string{"message", "errors"},
			"properties": Object{
				"message": Object{"type": "string"},
				"errors": Object{
					"type":                 "object",
					"additionalProperties": Object{"type": "array", "items": Object{"type": "string"}},
				},
			},
		},
		"Error": Object{
			"type":       "object",
			"required":   []string{"message"},
			"properties": Object{"message": Object{"type": "string"}},
		},
		"Version":      versionSchema(reg),
		"VersionCause": versionCauseSchema(),
	}

	if usesRichText(reg) {
		maps.Copy(schemas, richTextSchemas())
	}
	maps.Copy(schemas, mediaSchemas(reg, opts.ImagePresets))
	maps.Copy(paths, mediaPaths(reg, opts.BasePath))
	maps.Copy(schemas, auditSchemas())
	maps.Copy(paths, auditPaths(opts.BasePath))
	maps.Copy(schemas, webhookAPISchemas())
	maps.Copy(paths, webhookAPIPaths(opts.BasePath))
	if usesDrafts(reg) {
		maps.Copy(schemas, workflowSchemas())
		maps.Copy(paths, workflowPaths(opts.BasePath))
		maps.Copy(schemas, releaseSchemas())
		maps.Copy(paths, releasePaths(opts.BasePath))
	}
	if len(reg.Collections()) > 0 {
		maps.Copy(schemas, commentSchemas())
	}

	if usesDrafts(reg) {
		maps.Copy(schemas, draftSchemas())
	}
	if usesLocales(reg) {
		maps.Copy(schemas, localeSchemas(reg))
	}
	if usesTrees(reg) {
		maps.Copy(schemas, treeSchemas())
	}
	if usesSEO(reg) {
		maps.Copy(schemas, seoSchemas())
		maps.Copy(paths, seoPaths(reg, opts.BasePath))
	}
	if len(opts.Routed) > 0 || opts.SitePages {
		sitemaps := opts.Sitemaps
		if sitemaps == nil {
			sitemaps = opts.Routed
		}
		var collections []*schema.Collection
		for _, name := range sitemaps {
			if c := reg.Collection(name); c != nil {
				collections = append(collections, c)
			}
		}
		maps.Copy(schemas, sitemapSchemas())
		maps.Copy(paths, sitemapPaths(opts.BasePath, collections, opts.SitePages))
	}
	if opts.Redirects != "" && reg.Collection(opts.Redirects) != nil {
		maps.Copy(schemas, redirectSchemas())
		maps.Copy(paths, redirectPaths(opts.BasePath, reg.Collection(opts.Redirects)))
	}
	if opts.Menus != "" && reg.Collection(opts.Menus) != nil {
		schemas["MenuItem"] = menuItemSchema()
	}
	if opts.Forms && reg.Collection("forms") != nil {
		maps.Copy(schemas, formSchemas())
		maps.Copy(paths, formPaths(opts.BasePath))
	}
	for _, b := range Blocks(reg) {
		schemas[BlockTypeName(b)] = itemSchema(reg, b.Fields, b, false)
		schemas[BlockTypeName(b)+"Input"] = itemSchema(reg, b.Fields, b, true)
	}

	for _, c := range reg.Collections() {
		name := TypeName(c)
		schemas[name] = recordSchema(reg, c, false)
		schemas[name+"Input"] = inputSchema(reg, c)
		schemas[name+"Page"] = pageSchema(name)
		// What a read returns, and what a write returns: for a collection
		// with drafts, reads return published copies unless they ask for
		// drafts, and writes return the working copy.
		read, page, written := ref(name), ref(name+"Page"), ref(name)
		routed := slices.Contains(opts.Routed, c.Name)
		computedProperties(c, routed, schemas[name].(Object))
		if c.Name == opts.Menus {
			menuProperty(schemas[name].(Object))
		}
		if c.Drafts {
			schemas[name+"Draft"] = recordSchema(reg, c, true)
			computedProperties(c, routed, schemas[name+"Draft"].(Object))
			schemas[name+"DraftPage"] = pageSchema(name + "Draft")
			read = Object{"anyOf": []any{ref(name), ref(name + "Draft")}}
			page = Object{"anyOf": []any{ref(name + "Page"), ref(name + "DraftPage")}}
			written = ref(name + "Draft")
		}

		base := opts.BasePath + "/" + c.Name
		tag := []string{c.Label}
		list := publicRead(Object{
			"operationId": "list" + name,
			"summary":     "List " + strings.ToLower(c.Label),
			"tags":        tag,
			"parameters": append([]Object{
				queryParam("limit", "integer", "Records per page, 1 to 100. Default 25."),
				queryParam("offset", "integer", "Number of records to skip."),
				queryParam("sort", "string", sortNote(c)),
				queryParam("search", "string", "Keep records whose "+c.TitleField+" contains this text."),
				filterParam(c),
			}, readParams(c)...),
			"responses": responses("200", page, "401", "403", "422"),
		})
		create := Object{
			"operationId": "create" + name,
			"summary":     "Create " + article(c),
			"tags":        tag,
			"requestBody": body(name + "Input"),
			"responses":   responses("201", written, "401", "403", "422"),
		}
		if c.Single {
			list["summary"] = "Get " + article(c) + ", as a list of at most one record"
			list["description"] = singleNote(c) + " " + list["description"].(string)
			list["x-pannier-single"] = true
			create["description"] = singleNote(c) + " While it exists, creating it again is refused with a 422 keyed " + schema.CollectionKey + "."
			create["x-pannier-single"] = true
		}
		paths[base] = Object{"get": list, "post": create}
		paths[base+"/{id}"] = Object{
			"parameters": []Object{idParam()},
			"get": publicRead(Object{
				"operationId": "get" + name,
				"summary":     "Get " + article(c) + ", optionally as it was at a version or time",
				"tags":        tag,
				"parameters": append([]Object{
					queryParam("version", "integer", "Return the record as it was at this version number. Needs a token."),
					queryParamFormat("at", "string", "date-time", "Return the record as it was at this time (RFC 3339). Needs a token."),
				}, readParams(c)...),
				"responses": responses("200", read, "401", "403", "404", "422"),
			}),
			"patch": Object{
				"operationId": "update" + name,
				"summary":     "Update " + article(c) + ". Fields left out keep their values.",
				"tags":        tag,
				"requestBody": body(name + "Input"),
				"responses":   responses("200", written, "401", "403", "404", "409", "422"),
			},
			"delete": Object{
				"operationId": "delete" + name,
				"summary":     "Delete " + article(c) + ". Its history is kept.",
				"tags":        tag,
				"responses":   responses("204", nil, "401", "403", "404", "409"),
			},
		}
		paths[base+"/{id}/versions"] = Object{
			"parameters": []Object{idParam()},
			"get": Object{
				"operationId": "list" + name + "Versions",
				"summary":     "List every version of " + article(c) + ", newest first",
				"tags":        tag,
				"responses": responses("200", Object{
					"type":       "object",
					"required":   []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("Version")}},
				}, "401", "403", "404"),
			},
		}
		if !c.Single && c.Name != opts.Redirects {
			paths[base+"/{id}/duplicate"] = duplicatePath(c, name, tag, written)
		}
		maps.Copy(paths, commentPaths(c, base, name, tag))
		if p := actionPath(c, name, tag, written, opts.Actions); p != nil {
			paths[base+"/{id}/actions/{action}"] = p
		}
		if c.Drafts {
			draftParam := queryParam("draft", "boolean",
				"Return working copies, drafts included, with their publishing status. Needs a token whose role may preview "+c.Name+".")
			releaseParam := queryParamFormat("release", "string", "uuid",
				"Read the published copies with this release laid over them: what the site shows once it is published. Needs a token whose role may read @releases and preview "+c.Name+"; records may not validate yet. Ignored with draft.")
			list["parameters"] = append(list["parameters"].([]Object), draftParam, releaseParam)
			get := paths[base+"/{id}"].(Object)["get"].(Object)
			get["parameters"] = append(get["parameters"].([]Object), draftParam, releaseParam)
			desc, _ := create["description"].(string)
			create["description"] = strings.TrimSpace(desc + " " + draftsNote(c))
			paths[base+"/{id}"].(Object)["delete"].(Object)["description"] = "Deleting a published record also takes it off the site, which needs permission to publish."
			maps.Copy(paths, publishPaths(c, base, name, tag))
			maps.Copy(paths, reviewPaths(c, base, name, tag))
		}
		if c.IsLocalized() {
			localize(reg, c, name, base, tag, schemas, paths)
		}
	}

	hooks, hookSchemas := webhookSection()
	maps.Copy(schemas, hookSchemas)
	return Object{
		"openapi":  "3.1.0",
		"info":     Object{"title": opts.Title, "version": opts.Version},
		"paths":    paths,
		"webhooks": hooks,
		"components": Object{
			"schemas": schemas,
			"securitySchemes": Object{
				"token": Object{
					"type":        "http",
					"scheme":      "bearer",
					"description": "An API token, created on the admin's Account page or with the " + brand.Slug + ":token command. Tokens expire (90 days unless chosen otherwise), may be narrowed by permissions, and may be rate limited.",
				},
			},
		},
		"security": []Object{{"token": []string{}}},
	}
}

// JSON returns the document as indented JSON.
func JSON(reg *schema.Registry, opts Options) ([]byte, error) {
	out, err := json.MarshalIndent(Build(reg, opts), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// fieldSchema returns the JSON Schema of one field's value, as reads return
// it, or with input the schema of what a write
// takes, which differs inside the items of groups and blocks: a new item
// has no _key yet. reg, when given, says which relations point at
// collections with drafts.
func fieldSchema(reg *schema.Registry, f *schema.Field, input bool) Object {
	s := Object{"title": f.Label}
	if f.Help != "" {
		s["description"] = f.Help
	}
	if f.ReadDefault != nil && !input {
		// A site string (ADR 0040), which reads as its default until
		// someone writes it.
		s["default"] = f.ReadDefault
		s["description"] = strings.TrimSpace(f.Help + " Reads as the default while it has no value, nor one in a locale it falls back to.")
	}
	defer addRules(s, f)
	// A required field is never stored empty, so only optional fields
	// allow null. A field a rule hides (When) is empty while hidden.
	if f.Required && f.When != nil {
		loose := *f
		loose.Required = false
		f = &loose
	}
	typ := func(name string) any {
		if f.Required {
			return name
		}
		return []string{name, "null"}
	}
	switch f.Kind {
	case schema.KindBoolean:
		s["type"] = typ("boolean")
	case schema.KindInteger:
		s["type"] = typ("integer")
	case schema.KindSelect:
		s["type"] = typ("string")
		s["enum"] = anySlice(f.Options)
		if !f.Required {
			s["enum"] = append(anySlice(f.Options), nil)
		}
	case schema.KindDecimal:
		s["type"] = typ("string")
		s["format"] = "decimal"
		s["pattern"] = decimalPattern(f.Places)
		s["description"] = strings.TrimSpace(fmt.Sprintf("%s A decimal number with %s after the point, sent as a string.", f.Help, digits(f.Places)))
	case schema.KindDate:
		s["type"] = typ("string")
		s["format"] = "date"
	case schema.KindDateTime:
		s["type"] = typ("string")
		s["format"] = "date-time"
	case schema.KindJSON:
		// Any JSON value: no type restriction.
		s["description"] = strings.TrimSpace(f.Help + " Any JSON value.")
	case schema.KindColor:
		s["type"] = typ("string")
		s["pattern"] = "^#([0-9a-fA-F]{6}|[0-9a-fA-F]{3})$"
		s["description"] = strings.TrimSpace(f.Help + ` A colour such as "#1a2b3c"; the short form "#abc" is also accepted and stored in full, in lower case.`)
	case schema.KindRelations:
		// Always a list, never null: no links is an empty list.
		s["type"] = "array"
		s["items"] = Object{"type": "string", "format": "uuid"}
		s["uniqueItems"] = true
		minItems := f.MinItems
		if f.Required && minItems < 1 {
			minItems = 1
		}
		if minItems > 0 {
			s["minItems"] = minItems
		}
		if f.MaxItems > 0 {
			s["maxItems"] = f.MaxItems
		}
		s["description"] = strings.TrimSpace(fmt.Sprintf("%s The IDs of records in %s, in order.", f.Help, f.Target))
	case schema.KindMultiSelect:
		// Always a list in the order of the options, never null: none
		// selected is an empty list (ADR 0041).
		s["type"] = "array"
		s["items"] = Object{"type": "string", "enum": anySlice(f.Options)}
		s["uniqueItems"] = true
		minItems := f.MinItems
		if f.Required && minItems < 1 {
			minItems = 1
		}
		if minItems > 0 {
			s["minItems"] = minItems
		}
		if f.MaxItems > 0 {
			s["maxItems"] = f.MaxItems
		}
		s["description"] = strings.TrimSpace(f.Help + " Some of the options, in their order; an empty list for none.")
	case schema.KindRichText:
		if f.Required {
			s["$ref"] = "#/components/schemas/RichText"
		} else {
			s["anyOf"] = []any{ref("RichText"), Object{"type": "null"}}
		}
		s["description"] = strings.TrimSpace(f.Help + " A rich text document.")
	case schema.KindMedia:
		s["type"] = typ("string")
		s["format"] = "uuid"
		accepts := ""
		if len(f.Accept) > 0 {
			accepts = " Accepts " + strings.Join(f.Accept, ", ") + "."
		}
		s["description"] = strings.TrimSpace(f.Help + " The ID of an item in the media library; GET /media/{id} returns its URL." + accepts)
	case schema.KindRelation:
		s["type"] = typ("string")
		s["format"] = "uuid"
		s["description"] = strings.TrimSpace(fmt.Sprintf("%s The ID of a record in %s.", f.Help, f.Target))
	case schema.KindLink:
		variants := linkVariants(f, input)
		if f.Required {
			s["oneOf"] = variants
		} else {
			s["oneOf"] = append(variants, Object{"type": "null"})
		}
		s["discriminator"] = Object{"propertyName": "type"}
		s["description"] = strings.TrimSpace(f.Help + " A link to " + linkKindsText(f) + ". Reads add _url and _label, null when the target is not there for the reader (docs/links.md).")
	case schema.KindGroup, schema.KindBlocks:
		// Always a list in reads, never null: no items is an empty list. A
		// write may send null for no items.
		s["type"] = "array"
		if input && !f.Required {
			s["type"] = []string{"array", "null"}
		}
		s["maxItems"] = f.ItemLimit()
		if f.MinItems > 0 {
			s["minItems"] = f.MinItems
		} else if f.Required {
			s["minItems"] = 1
		}
		if f.Kind == schema.KindGroup {
			s["items"] = itemSchema(reg, f.Fields, nil, input)
			s["description"] = strings.TrimSpace(f.Help + " A list of items, each with a _key that identifies it across saves.")
			break
		}
		refs := make([]any, len(f.Blocks))
		mapping := Object{}
		for i, b := range f.Blocks {
			name := BlockTypeName(b)
			if input {
				name += "Input"
			}
			refs[i] = ref(name)
			mapping[b.Name] = "#/components/schemas/" + name
		}
		s["items"] = Object{"oneOf": refs, "discriminator": Object{"propertyName": schema.TypeField, "mapping": mapping}}
		s["description"] = strings.TrimSpace(f.Help + " A list of blocks: each item's _type names its block type.")
	default:
		s["type"] = typ("string")
		if limit := f.MaxLen(); limit > 0 {
			s["maxLength"] = limit
		}
		switch f.Kind {
		case schema.KindEmail:
			s["format"] = "email"
		case schema.KindURL:
			s["format"] = "uri"
			s["pattern"] = "^[Hh][Tt][Tt][Pp][Ss]?://"
		}
		if f.Kind == schema.KindSlug {
			s["pattern"] = "^[a-z0-9]+(?:-[a-z0-9]+)*$"
		}
	}
	return s
}

// addRules documents f's rules (ADR 0041): the rule as JSON in
// x-pannier-when or x-pannier-required-when, for tools, and RuleNote in the
// description, for people and agents. JSON Schema's if/then cannot say it
// for a PATCH, which sends only some fields.
func addRules(s Object, f *schema.Field) {
	if f.When != nil {
		s["x-pannier-when"] = f.When
	}
	if f.RequiredWhen != nil {
		s["x-pannier-required-when"] = f.RequiredWhen
	}
	if note := RuleNote(f); note != "" {
		desc, _ := s["description"].(string)
		s["description"] = strings.TrimSpace(desc + " " + note)
	}
}

// RuleNote describes f's rules in English sentences, such as "Only used
// when type is video.", or returns "" for a field without rules. The type
// generators use it as a doc comment.
func RuleNote(f *schema.Field) string {
	var notes []string
	if f.When != nil {
		if f.Required {
			notes = append(notes, "Only used, and then required, when "+i18n.English(f.WhenMessage())+".")
		} else {
			notes = append(notes, "Only used when "+i18n.English(f.WhenMessage())+".")
		}
		if f.KeepWhenHidden {
			notes = append(notes, "Kept while hidden.")
		} else {
			notes = append(notes, "Cleared when a save hides it; a write that sets it then is refused.")
		}
	}
	if f.RequiredWhen != nil {
		notes = append(notes, "Required when "+i18n.English(f.RequiredWhenMessage())+".")
	}
	return strings.Join(notes, " ")
}

// recordSchema describes a record of c as reads return it. For a collection
// with drafts it describes the published copy, or with draft the working
// copy, whose fields may all be empty because Required is checked when it
// is published.
func recordSchema(reg *schema.Registry, c *schema.Collection, draft bool) Object {
	props := Object{
		"id":                Object{"type": "string", "format": "uuid", "readOnly": true},
		schema.VersionKey:   Object{"type": "integer", "readOnly": true, "description": "Counts this record's changes from 1."},
		schema.CreatedAtKey: Object{"type": "string", "format": "date-time", "readOnly": true},
		schema.UpdatedAtKey: Object{"type": "string", "format": "date-time", "readOnly": true},
		schema.CreatedByKey: Object{"type": []string{"string", "null"}, "readOnly": true, "description": authorNote},
		schema.UpdatedByKey: Object{"type": []string{"string", "null"}, "readOnly": true, "description": authorNote},
		schema.OwnerKey:     Object{"type": []string{"string", "null"}, "description": ownerNote},
	}
	// Who made a record is left out for some callers, so never required.
	required := slices.DeleteFunc(slices.Clone(schema.SystemFields), func(key string) bool { return slices.Contains(schema.AuthorKeys, key) })
	for _, f := range c.Fields {
		props[f.Name] = fieldSchema(reg, ReadField(reg, f, draft), false)
		if !draft && PointsAtDrafts(reg, f) {
			s := props[f.Name].(Object)
			desc, _ := s["description"].(string)
			s["description"] = strings.TrimSpace(desc + " " + HiddenNote)
		}
		if f.Sequence != "" {
			// Filled in by Pannier (ADR 0050), never written.
			s := props[f.Name].(Object)
			s["readOnly"] = true
			desc, _ := s["description"].(string)
			s["description"] = strings.TrimSpace(desc + " " + SequenceNote(f))
		}
		if f.SetByCode {
			// Worked out by the application (ADR 0050), never written.
			s := props[f.Name].(Object)
			s["readOnly"] = true
			desc, _ := s["description"].(string)
			s["description"] = strings.TrimSpace(desc + " " + SetByCodeNote)
		}
		if f.Private {
			// Left out for some callers, so never required.
			s := props[f.Name].(Object)
			desc, _ := s["description"].(string)
			s["description"] = strings.TrimSpace(desc + " " + privateNote)
			continue
		}
		required = append(required, f.Name)
	}
	for _, f := range c.ReverseFields() {
		// Computed on read and never written (ADR 0041); not required,
		// since a list computes it only when fields names it.
		props[f.Name] = ReverseSchema(reg, c, f)
	}
	s := Object{"type": "object", "title": c.Singular, "required": required, "properties": props}
	// Data collections and their rules (ADR 0050).
	if c.IsData() {
		s["x-pannier-kind"] = string(schema.Data)
	}
	if !c.KeepsSnapshots() {
		s["x-pannier-history"] = string(schema.ChangesOnly)
	}
	if len(c.Rules) > 0 {
		names := make([]string, len(c.Rules))
		for i, r := range c.Rules {
			names[i] = r.Name()
		}
		s["x-pannier-rules"] = names
	}
	if c.Single {
		s["title"] = c.Label
		s["description"] = singleNote(c)
		s["x-pannier-single"] = true
	}
	if c.Drafts {
		s["x-pannier-drafts"] = true
		desc, _ := s["description"].(string)
		if draft {
			s["title"] = fmt.Sprint(s["title"], " (working copy)")
			s["description"] = strings.TrimSpace(desc + " The working copy, as ?draft=true and every write return it. Required fields may be empty until it is published.")
			extra := draftProperties()
			maps.Copy(props, extra)
			required = append(required, slices.Sorted(maps.Keys(extra))...)
		} else {
			s["description"] = strings.TrimSpace(desc + " The published copy, as reads return it unless they ask for drafts.")
			props[publishedAtKey] = Object{"type": "string", "format": "date-time", "readOnly": true, "description": "When this copy was published."}
			props[firstPublishedAtKey] = Object{"type": "string", "format": "date-time", "readOnly": true, "description": firstPublishedNote}
			required = append(required, publishedAtKey, firstPublishedAtKey)
		}
		s["required"] = required
	}
	return s
}

// ReverseSchema describes a reverse field's value (ADR 0041): read-only,
// left out of the create and update schemas, which have no such property.
func ReverseSchema(reg *schema.Registry, c *schema.Collection, f *schema.Field) Object {
	via := reg.ReverseVia(f)
	what := f.Target
	if via != nil {
		what = fmt.Sprintf("records of %s whose %s points at this record", f.Target, via.Name)
	}
	s := Object{
		"title": f.Label, "type": "object", "readOnly": true,
		"description": strings.TrimSpace(fmt.Sprintf("%s The %s: how many, the IDs of the first %d by %s (records with expand=%s), and the address of the full list. "+
			"Read-only: set %s on each record instead. A read of one record has it unless fields leaves it out; a list only when fields or expand names it.",
			f.Help, what, f.Limit(), f.SortOrder(), f.Name, f.Via)),
		"required": []string{schema.ReverseTotalKey, schema.ReverseItemsKey, schema.ReverseMoreKey},
		"properties": Object{
			schema.ReverseTotalKey: Object{"type": "integer", "minimum": 0, "description": "How many records point here, of those the reader may read."},
			schema.ReverseItemsKey: Object{"type": "array", "maxItems": f.Limit(), "items": Object{"type": "string", "format": "uuid"}},
			schema.ReverseMoreKey:  Object{"type": "string", "description": "The list of every such record, in the same order: a path under this API with its query."},
		},
		"x-pannier-reverse": Object{"collection": f.Target, "field": f.Via},
	}
	return s
}

// ReadField returns f as a read sees it. In a working copy no field is
// required yet. A relation to a collection with drafts reads as empty when
// it points at a record that is not published, so it is never required
// there either.
func ReadField(reg *schema.Registry, f *schema.Field, draft bool) *schema.Field {
	if !f.Required {
		return f
	}
	if !draft && !PointsAtDrafts(reg, f) {
		return f
	}
	loose := *f
	loose.Required = false
	return &loose
}

// singleNote explains a single collection (x-pannier-single) to API readers.
// SetByCodeNote describes a field the application's code sets
// (schema.SetByCode, ADR 0050).
const SetByCodeNote = "Worked out by the application; it cannot be set."

// SequenceNote describes a sequence field (ADR 0050).
func SequenceNote(f *schema.Field) string {
	return fmt.Sprintf("Filled in when the record is created, from the pattern %q; it cannot be set.", f.Sequence)
}

func singleNote(c *schema.Collection) string {
	return fmt.Sprintf("%s is a single collection: it holds at most one record, read through the list and changed by its ID.", c.Label)
}

func inputSchema(reg *schema.Registry, c *schema.Collection) Object {
	props := Object{}
	var required []string
	for _, f := range c.Fields {
		if !writable(f) {
			// Pannier or the application fills it (ADR 0050); input may
			// not set it.
			continue
		}
		props[f.Name] = fieldSchema(reg, f, true)
		if f.Required && f.When == nil && f.Default == nil && f.Source == "" {
			required = append(required, f.Name)
		}
	}
	s := Object{
		"type":                 "object",
		"title":                c.Singular + " input",
		"description":          "Required fields apply when creating. When updating, send only the fields to change.",
		"properties":           props,
		"additionalProperties": false,
	}
	if c.Drafts {
		s["description"] = "Saves the working copy, whose required fields may be empty until it is published. When updating, send only the fields to change."
		props["_publish"] = Object{"type": "boolean", "writeOnly": true,
			"description": "Also publish the record, in the same change. Needs permission to publish, and the required fields. In a collection with a review workflow a new save is not approved yet, so this needs _bypass_reason."}
		props["_bypass_reason"] = Object{"type": "string", "writeOnly": true, "maxLength": 500,
			"description": "With _publish, in a collection with a review workflow: why this save is published without approval. Only a role with full access may."}
		required = nil
	}
	if required != nil {
		s["required"] = required
	}
	return s
}

// PointsAtDrafts reports whether f links to a collection with drafts. A read
// of published copies leaves out links to records that are not published.
func PointsAtDrafts(reg *schema.Registry, f *schema.Field) bool {
	if f.Kind != schema.KindRelation && f.Kind != schema.KindRelations {
		return false
	}
	target := reg.Collection(f.Target)
	return target != nil && target.Drafts
}

// HiddenNote describes a link to a collection with drafts in a read of
// published copies.
const HiddenNote = "Leaves out records that are not published, unless the read asks for drafts."

// The keys that drafts add to records (package store).
const (
	statusKey           = "_status"
	publishedVersionKey = "_published_version"
	publishedAtKey      = "_published_at"
	firstPublishedAtKey = "_first_published_at"
	scheduleKey         = "_schedule"
)

// firstPublishedNote describes _first_published_at.
const firstPublishedNote = "When the record was first published. Publishing again does not change it, and it stays after an unpublish."

// draftsNote explains a collection with drafts (x-pannier-drafts).
func draftsNote(c *schema.Collection) string {
	return fmt.Sprintf("%s has drafts: a save changes the working copy, and visitors see the published copy until it is published.", c.Label)
}

// draftProperties are what a working copy says about publishing.
func draftProperties() Object {
	return Object{
		statusKey: Object{"type": "string", "enum": []string{"draft", "published", "changed"}, "readOnly": true,
			"description": "draft: not published. published: the published copy holds the latest save. changed: published, and saved since."},
		publishedVersionKey: Object{"type": []string{"integer", "null"}, "readOnly": true,
			"description": "The number of the version whose content is published."},
		publishedAtKey: Object{"type": []string{"string", "null"}, "format": "date-time", "readOnly": true,
			"description": "When the record was last published."},
		firstPublishedAtKey: Object{"type": []string{"string", "null"}, "format": "date-time", "readOnly": true,
			"description": firstPublishedNote + " Null for a record never published."},
		scheduleKey: Object{"anyOf": []any{ref("ScheduleSummary"), Object{"type": "null"}}, "readOnly": true},
	}
}

// draftSchemas are the schemas that publishing shares between collections.
func draftSchemas() Object {
	dateTime := Object{"type": "string", "format": "date-time"}
	return Object{
		"ScheduleSummary": Object{
			"type":        "object",
			"description": "The record's planned publish and unpublish. A schedule that failed keeps its error until it is set again or cancelled.",
			"properties": Object{
				"publish_at":   dateTime,
				"version":      Object{"type": "integer", "description": "The version that will be published: the latest save when the schedule was set."},
				"unpublish_at": dateTime,
				"error":        Object{"type": "string"},
			},
		},
		"Schedule": Object{
			"type":     "object",
			"required": []string{"collection", "record_id", "action", "at", "actor_kind", "actor_name", "created_at"},
			"properties": Object{
				"collection": Object{"type": "string"},
				"record_id":  Object{"type": "string", "format": "uuid"},
				"action":     Object{"type": "string", "enum": []string{"publish", "unpublish"}},
				"version":    Object{"type": "integer", "description": "For a publish, the version it publishes."},
				"at":         dateTime,
				"actor_kind": Object{"type": "string", "enum": []string{"user", "token"}},
				"actor_id":   Object{"type": "string"},
				"actor_name": Object{"type": "string"},
				"created_at": dateTime,
				"error":      Object{"type": "string", "description": "Why it failed. A failed schedule is not tried again."},
				"failed_at":  dateTime,
			},
		},
		"ScheduleInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"description":          "Give publish_at, unpublish_at or both: times in the future, with a UTC offset. Each replaces the planned publish or unpublish; the one left out is kept.",
			"properties": Object{
				"publish_at":   dateTime,
				"unpublish_at": dateTime,
				"_version":     Object{"type": "integer", "description": "The version you last saw. The schedule is refused with a 409 when the record has changed since."},
			},
		},
	}
}

// publishPaths are the publishing routes of c, a collection with drafts.
func publishPaths(c *schema.Collection, base, name string, tag []string) Object {
	params := []Object{idParam()}
	return Object{
		base + "/{id}/publish": Object{
			"parameters": params,
			"post": Object{
				"operationId": "publish" + name,
				"summary":     "Publish " + article(c),
				"description": "Copies the working copy, or an earlier save, to the published copy, after checking every rule, required fields included. Publishing what is already published changes nothing.",
				"tags":        tag,
				"requestBody": Object{"required": false, "content": Object{"application/json": Object{"schema": Object{
					"type": "object", "additionalProperties": false,
					"properties": Object{
						"_version": Object{"type": "integer",
							"description": "The version you last saw. Publishing is refused with a 409 when the record has been saved since."},
						"version": Object{"type": "integer",
							"description": "Publish the record as it was at this earlier save instead. The working copy stays as it is."},
						"_bypass_reason": Object{"type": "string", "maxLength": 500,
							"description": "In a collection with a review workflow: why this version is published without approval. Only a role with full access may; agents never. Kept as the change's note in the activity log."},
					},
				}}}},
				"responses": responses("200", ref(name), "401", "403", "404", "409", "422"),
			},
		},
		base + "/{id}/unpublish": Object{
			"parameters": params,
			"post": Object{
				"operationId": "unpublish" + name,
				"summary":     "Take " + article(c) + " off the site",
				"description": "Removes the published copy. The working copy stays, as a draft.",
				"tags":        tag,
				"responses":   responses("200", ref(name+"Draft"), "401", "403", "404"),
			},
		},
		base + "/{id}/schedule": Object{
			"parameters": params,
			"put": Object{
				"operationId": "schedule" + name,
				"summary":     "Plan when " + article(c) + " is published or taken off the site",
				"description": "A scheduled publish publishes the latest save at the time it is set, which must pass every rule now, required fields included. It runs as whoever set it, and only while they may still publish.",
				"tags":        tag,
				"requestBody": body("ScheduleInput"),
				"responses": responses("200", Object{
					"type":       "object",
					"required":   []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("Schedule")}},
				}, "401", "403", "404", "409", "422"),
			},
			"delete": Object{
				"operationId": "unschedule" + name,
				"summary":     "Cancel the schedule of " + article(c),
				"tags":        tag,
				"parameters": []Object{{"name": "action", "in": "query",
					"description": "Cancel only the planned publish or unpublish. Without it, both are cancelled.",
					"schema":      Object{"type": "string", "enum": []string{"publish", "unpublish"}}}},
				"responses": responses("204", nil, "401", "403", "404"),
			},
		},
	}
}

// duplicatePath documents POST /{collection}/{id}/duplicate
// (docs/duplicating.md).
func duplicatePath(c *schema.Collection, name string, tag []string, written Object) Object {
	desc := "Creates a copy through the same checks, hooks and version as a create, and answers the copies, the record's first. " +
		"The copy's title gets \"(copy)\" (in each locale's language for a localized title, and in the language the token's user chose in the admin for one that is not); " +
		"a unique slug gets -copy, or -copy-2 and so on; other unique values are left empty. " +
		"Without permission to preview drafts, the published copy is copied."
	if c.Drafts {
		desc += " The copies start as drafts."
	}
	if c.IsLocalized() {
		desc += " A localized record is copied in every locale."
	}
	params := []Object{idParam(), queryParam("locale", "string", "Return the copies in this locale, as a read in it does.")}
	if c.Tree {
		desc += " A page keeps its parent, with a slug free among its siblings; with=subpages copies every page under it too, keeping its place under the new copy, with its title and slug, in one transaction (at most 500 pages)."
		params = append(params, Object{"name": "with", "in": "query",
			"description": "subpages: copy the pages under the page too.",
			"schema":      Object{"type": "string", "enum": []string{"subpages"}}})
	}
	return Object{
		"parameters": params,
		"post": Object{
			"operationId": "duplicate" + name,
			"summary":     "Duplicate " + article(c),
			"description": desc,
			"tags":        tag,
			"responses": responses("201", Object{
				"type":       "object",
				"required":   []string{"data"},
				"properties": Object{"data": Object{"type": "array", "items": written}},
			}, "401", "403", "404", "422"),
		},
	}
}

// actionPath documents POST /{collection}/{id}/actions/{action} for the
// record actions of c (ADR 0050, section 3), or is nil without any.
func actionPath(c *schema.Collection, name string, tag []string, written Object, list []Action) Object {
	var ids, lines []string
	input := Object{}
	for _, a := range list {
		if a.Collection != c.Name {
			continue
		}
		ids = append(ids, a.ID)
		line := "- " + a.ID + ": " + strings.TrimRight(a.Label, ".…") + "."
		if a.Confirm != "" {
			line += " The admin asks first: \"" + a.Confirm + "\""
		}
		var fields []string
		for _, f := range a.Fields {
			fields = append(fields, f.Name)
			if _, ok := input[f.Name]; !ok {
				input[f.Name] = fieldSchema(nil, f, true)
			}
		}
		if len(fields) > 0 {
			line += " Input: " + strings.Join(fields, ", ") + "."
		}
		lines = append(lines, line)
	}
	if len(ids) == 0 {
		return nil
	}
	return Object{
		"parameters": []Object{idParam(), {"name": "action", "in": "path", "required": true,
			"description": "The action's ID.", "schema": Object{"type": "string", "enum": anySlice(ids)}}},
		"post": Object{
			"operationId": "run" + name + "Action",
			"summary":     "Run a record action on " + article(c),
			"description": "Runs one of the application's record actions as the token: it needs run on @actions/<action> (or @actions) in the token's role, and the action must apply to the record as it is now (409 otherwise). " +
				"Its writes go through the token's permissions, validation and rules in one transaction, refused whole, and are recorded with the origin \"action\". Answers the action's message and the record after it.\n\n" +
				strings.Join(lines, "\n"),
			"tags": tag,
			"requestBody": Object{"required": false, "content": Object{"application/json": Object{"schema": Object{
				"type": "object",
				"properties": Object{"input": Object{
					"type": "object", "description": "The values of the action's form, when it has one.",
					"properties": input, "additionalProperties": false,
				}},
			}}}},
			"responses": responses("200", Object{
				"type":     "object",
				"required": []string{"message"},
				"properties": Object{
					"message": Object{"type": "string", "description": "What the action answered, or empty."},
					"data":    written,
				},
			}, "401", "403", "404", "409", "422"),
		},
	}
}

func pageSchema(item string) Object {
	return Object{
		"type":     "object",
		"required": []string{"data", "total", "limit", "offset"},
		"properties": Object{
			"data":   Object{"type": "array", "items": ref(item)},
			"total":  Object{"type": "integer"},
			"limit":  Object{"type": "integer"},
			"offset": Object{"type": "integer"},
		},
	}
}

func usesDrafts(reg *schema.Registry) bool {
	for _, c := range reg.Collections() {
		if c.Drafts {
			return true
		}
	}
	return false
}

func versionSchema(reg *schema.Registry) Object {
	snapshot := Object{"type": "object", "description": "The whole record after this change. For a publish, the copy that was published."}
	if slices.ContainsFunc(reg.Collections(), func(c *schema.Collection) bool { return !c.KeepsSnapshots() }) {
		// A collection that keeps changes only (ADR 0050).
		snapshot = Object{"type": []string{"object", "null"}, "description": "The whole record after this change. For a publish, the copy that was published. Null in a collection whose history keeps changes only (x-pannier-history: changes): the version names the fields that changed, not their values."}
	}
	return Object{
		"type":     "object",
		"required": []string{"id", "number", "op", "actor_kind", "actor_name", "changeset_id", "changed", "snapshot", "created_at"},
		"properties": Object{
			"id":           Object{"type": "string", "format": "uuid"},
			"subject":      Object{"type": "string"},
			"subject_id":   Object{"type": "string", "format": "uuid"},
			"number":       Object{"type": "integer"},
			"op":           Object{"type": "string", "enum": []string{"create", "update", "delete", "publish", "unpublish"}},
			"actor_kind":   Object{"type": "string", "enum": []string{"user", "token", "system"}},
			"actor_id":     Object{"type": "string"},
			"actor_name":   Object{"type": "string"},
			"changeset_id": Object{"type": "string", "format": "uuid"},
			"changed":      Object{"type": "array", "items": Object{"type": "string"}},
			"snapshot":     snapshot,
			"cause":        ref("VersionCause"),
			"created_at":   Object{"type": "string", "format": "date-time"},
		},
	}
}

// versionCauseSchema is why a version was saved (ADR 0052).
func versionCauseSchema() Object {
	return Object{
		"type":        "object",
		"description": "Why the version was saved, when it was more than an edit (ADR 0052). Absent for a plain edit and for versions saved before Pannier kept it. More keys may be added; ignore the ones you do not know.",
		"properties": Object{
			"restored_from":    Object{"type": "integer", "description": "The version a restore brought back, also when it created a deleted record again."},
			"copy_of":          Object{"type": "string", "format": "uuid", "description": "The record a duplicate copies."},
			"release":          Object{"type": "string", "format": "uuid", "description": "The release whose publish or revert made this publish or unpublish."},
			"reverted":         Object{"type": "boolean", "description": "Set, with release, when a release's revert put the record back as it was before the release."},
			"without_approval": Object{"type": "boolean", "description": "Set on a publish a review workflow had not approved, by someone allowed to skip it. The reason they gave is the changeset's note."},
			"removed_locale":   Object{"type": "string", "description": "The locale whose translation this update removed, so its localized fields fall back again."},
			"ai": Object{
				"type":        "object",
				"description": "Set on a save that included suggestions AI made in the admin's form (ADR 0053), as the person's own client reported them.",
				"properties": Object{
					"tasks":  Object{"type": "array", "items": Object{"type": "string"}, "description": "The tasks that made them, such as translate or alt_text."},
					"fields": Object{"type": "array", "items": Object{"type": "string"}, "description": "The fields AI filled that the person saved without editing them."},
					"model":  Object{"type": "string", "description": "The provider and model, such as anthropic/claude-opus-5-5."},
				},
				"required": []string{"tasks", "fields", "model"},
			},
		},
	}
}

func responses(success string, content any, errorStatuses ...string) Object {
	out := Object{}
	if content == nil {
		out[success] = Object{"description": "Done."}
	} else {
		out[success] = Object{"description": "Success.", "content": Object{"application/json": Object{"schema": content}}}
	}
	descriptions := map[string]string{
		"401": "No valid API token was sent: it is wrong, revoked or expired (the message says when it expired), or its user is deactivated.",
		"403": "The token may not do this: its role, its permissions or its user's role leave it out.",
		"404": "No record has this ID.",
		"409": "The change conflicts with other records.",
		"422": "The input is invalid.",
	}
	for _, status := range errorStatuses {
		schemaName := "Error"
		if status == "422" {
			schemaName = "ValidationError"
		}
		out[status] = Object{
			"description": descriptions[status],
			"content":     Object{"application/json": Object{"schema": ref(schemaName)}},
		}
	}
	if _, ok := out["401"]; ok {
		out["429"] = Object{
			"description": "Too many requests with this token, when tokens are limited (TokenRateLimit, or the token's own limit). Retry after the seconds in the Retry-After header.",
			"content":     Object{"application/json": Object{"schema": ref("Error")}},
		}
	}
	return out
}

// privateNote describes a private field in a record schema.
const privateNote = "Private: left out of responses to callers without a token, and to tokens that can read this collection only through the Public role."

// authorNote describes _created_by and _updated_by, which are left out
// where private fields are.
// ownerNote describes _owner (ADR 0043).
const ownerNote = "The user who owns the record, as user:<id>, or null for nobody. Roles that may update only their own records reach the records they own. Set it to give the record to someone else, which needs update on every record. Left out of responses to callers without a token, and to tokens that can read this only through the Public role."

const authorNote = "Who created the record (_created_by) or last changed it (_updated_by), such as user:<id>. Left out of responses to callers without a token, and to tokens that can read this only through the Public role."

// publicRead marks a read that works without a token: the Public role then
// decides what may be read, and guests are rate limited per IP address.
// Responses carry an ETag, so a request with If-None-Match may get a 304.
func publicRead(op Object) Object {
	op["security"] = []Object{{}, {"token": []string{}}}
	op["description"] = "Works without a token: the Public role then decides what may be read, and private fields are left out."
	res := op["responses"].(Object)
	res["401"].(Object)["description"] = "The API token sent is wrong, revoked or expired, or its user is deactivated. Send none to read as a guest."
	res["403"].(Object)["description"] = "The role may not do this: the token's role or the Public role, or without a token the Public role alone."
	res["304"] = Object{"description": "Not modified: the response still matches the ETag sent in If-None-Match."}
	res["429"] = Object{
		"description": "Too many requests: without a token, from this IP address; with one, from this token when tokens are limited. Retry after the seconds in the Retry-After header.",
		"content":     Object{"application/json": Object{"schema": ref("Error")}},
	}
	return op
}

func body(schemaName string) Object {
	return Object{"required": true, "content": Object{"application/json": Object{"schema": ref(schemaName)}}}
}

// linkVariants returns the schema of each kind of link f takes. Reads add
// _url, _label and _state; a write may send them back, and they are
// ignored.
func linkVariants(f *schema.Field, input bool) []any {
	text := func(limit int) Object { return Object{"type": []string{"string", "null"}, "maxLength": limit} }
	common := func(kind schema.LinkKind, props Object, required ...string) Object {
		props["type"] = Object{"const": string(kind)}
		props["label"] = text(schema.MaxLinkLabel)
		props["new_tab"] = Object{"type": "boolean"}
		props["_url"] = Object{"type": []string{"string", "null"}, "readOnly": true, "description": "Where the link goes for this reader, or null."}
		props["_label"] = Object{"type": []string{"string", "null"}, "readOnly": true, "description": "The label, else the target's title, else the address."}
		if !input {
			props["_state"] = Object{"type": "string", "enum": []any{schema.LinkDraft, schema.LinkMissing}, "readOnly": true,
				"description": "Why a link does not resolve, for readers who may preview drafts."}
			props["_record"] = Object{"readOnly": true, "description": "The target record or media item, with expand."}
		}
		return Object{"type": "object", "required": append([]string{"type"}, required...), "properties": props, "additionalProperties": false}
	}
	var out []any
	for _, kind := range f.Kinds() {
		switch kind {
		case schema.LinkRecord:
			out = append(out, common(kind, Object{
				"collection": Object{"type": "string", "enum": anySlice(f.Targets)},
				"id":         Object{"type": "string", "format": "uuid"},
				"fragment":   text(schema.MaxLinkFragment),
			}, "collection", "id"))
		case schema.LinkURL:
			out = append(out, common(kind, Object{
				"url": Object{"type": "string", "maxLength": schema.MaxLinkURL,
					"description": "https:, http:, mailto:, tel:, a path starting with / or a fragment starting with #."},
			}, "url"))
		case schema.LinkMedia:
			out = append(out, common(kind, Object{"id": Object{"type": "string", "format": "uuid"}}, "id"))
		}
	}
	return out
}

// linkKindsText names what a link field may point at, for a description.
func linkKindsText(f *schema.Field) string {
	var parts []string
	for _, kind := range f.Kinds() {
		switch kind {
		case schema.LinkRecord:
			parts = append(parts, "a record in "+strings.Join(f.Targets, ", "))
		case schema.LinkURL:
			parts = append(parts, "an address")
		case schema.LinkMedia:
			parts = append(parts, "a file in the media library")
		}
	}
	switch len(parts) {
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " or " + parts[1]
	}
	return parts[0] + ", " + parts[1] + " or " + parts[2]
}

func ref(name string) Object { return Object{"$ref": "#/components/schemas/" + name} }

func idParam() Object {
	return Object{"name": "id", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}}
}

// sortNote documents sort for c's list.
func sortNote(c *schema.Collection) string {
	note := "Field to sort by. Prefix with - for descending. Default -_created_at."
	if c.Drafts {
		note += " Also " + publishedAtKey + " and " + firstPublishedAtKey + " (" + publishedAtKey + " not with draft=true)."
	}
	return note
}

// filterParam documents filter[<path>][<op>]=<value> (ADR 0023). OpenAPI's
// deepObject style describes one level of brackets, so the operators and
// paths are in the description.
func filterParam(c *schema.Collection) Object {
	var fields []string
	for _, f := range c.Fields {
		switch {
		case f.Kind == schema.KindRichText:
		case f.Private:
			fields = append(fields, f.Name+" (private)")
		case f.IsList():
			fields = append(fields, f.Name+" (null only)")
		default:
			fields = append(fields, f.Name)
		}
	}
	system := "id, _created_at, _updated_at, "
	if c.Drafts {
		system += firstPublishedAtKey + ", "
	}
	if c.Tree {
		system += schema.PathKey + " (eq, starts, null), "
	}
	return Object{
		"name": "filter", "in": "query", "style": "deepObject", "explode": true,
		"description": "Keep records that match every condition: filter[field]=value, or filter[field][op]=value with op one of " +
			"eq, ne, in, nin, lt, lte, gt, gte, contains, starts, null, any, all, none. Repeat a parameter for several values. " +
			"A path may go through one relation, many-to-many or media field, such as filter[author.name]. " +
			"Fields: " + system + strings.Join(fields, ", ") + ".",
		"schema": Object{
			"type": "object",
			"additionalProperties": Object{"oneOf": []any{
				Object{"type": "string"},
				Object{"type": "object", "additionalProperties": Object{"type": "string"}},
			}},
		},
	}
}

// readParams documents expand and fields, which a list and a single read
// both take.
func readParams(c *schema.Collection) []Object {
	var expandable []string
	for _, f := range c.Fields {
		switch f.Kind {
		case schema.KindRelation, schema.KindRelations, schema.KindMedia, schema.KindLink:
			expandable = append(expandable, f.Name)
		}
	}
	// Paths through the items of groups and blocks, which are not a hop.
	for _, it := range append(c.ItemReferences(), c.LinkFields()...) {
		if !slices.Contains(expandable, it.Path) {
			expandable = append(expandable, it.Path)
		}
	}
	fieldsNote := "Comma-separated fields to return; id is always returned. A dotted name such as author.name needs that field in expand."
	if reverse := c.ReverseFields(); len(reverse) > 0 {
		// Reverse fields (ADR 0041): expand turns their first IDs into
		// records, and a list computes them only when asked for.
		for _, f := range reverse {
			expandable = append(expandable, f.Name)
		}
		fieldsNote += " A list computes the reverse fields (" + strings.Join(names(reverse), ", ") + ") only when fields or expand names them."
	}
	params := []Object{queryParam("fields", "string", fieldsNote)}
	if len(expandable) > 0 {
		params = append([]Object{queryParam("expand", "string",
			"Comma-separated fields to replace with the record or media item they point to, three hops at most (such as room.photo.image): "+
				strings.Join(expandable, ", ")+".")}, params...)
	}
	return params
}

// names returns the fields' names.
func names(fields []*schema.Field) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.Name
	}
	return out
}

func queryParam(name, typ, description string) Object {
	return Object{"name": name, "in": "query", "description": description, "schema": Object{"type": typ}}
}

func queryParamFormat(name, typ, format, description string) Object {
	p := queryParam(name, typ, description)
	p["schema"].(Object)["format"] = format
	return p
}

// TypeName returns the Go-style type name used for a collection in generated
// code, such as "BlogPost" for a collection whose singular is "Blog post".
func TypeName(c *schema.Collection) string {
	var b strings.Builder
	for _, word := range strings.FieldsFunc(c.Singular, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	}) {
		b.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}
	return b.String()
}

// article names one record of c: "an article", or for a single collection
// "the site settings".
func article(c *schema.Collection) string {
	noun := c.Singular
	if c.Single {
		return "the " + strings.ToLower(c.Label)
	}
	if noun == "" {
		return "a record"
	}
	switch strings.ToLower(noun[:1]) {
	case "a", "e", "i", "o", "u":
		return "an " + strings.ToLower(noun)
	}
	return "a " + strings.ToLower(noun)
}

func anySlice(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

// decimalPattern matches the strings a decimal field with places digits
// after the point sends.
func decimalPattern(places int) string {
	if places == 0 {
		return `^-?\d+$`
	}
	return fmt.Sprintf(`^-?\d+\.\d{%d}$`, places)
}

func digits(n int) string {
	if n == 1 {
		return "1 digit"
	}
	return fmt.Sprintf("%d digits", n)
}

func usesRichText(reg *schema.Registry) bool {
	for _, c := range reg.Collections() {
		for _, f := range c.Fields {
			if f.Kind == schema.KindRichText {
				return true
			}
		}
		for _, it := range c.ItemFields() {
			if it.Field.Kind == schema.KindRichText {
				return true
			}
		}
	}
	return false
}

// richTextSchemas describe Pannier's rich text format (package richtext).
func richTextSchemas() Object {
	attrs := Object{"type": "object", "additionalProperties": true}
	return Object{
		"RichText": Object{
			"type":        "object",
			"description": "A rich text document: blocks of text with marks such as bold and links. Never HTML.",
			"required":    []string{"type"},
			"properties": Object{
				"type":    Object{"const": "doc"},
				"content": Object{"type": "array", "items": ref("RichTextNode")},
			},
		},
		"RichTextNode": Object{
			"type":     "object",
			"required": []string{"type"},
			"properties": Object{
				"type": Object{"type": "string", "enum": anySlice(richtext.NodeTypes)},
				"attrs": Object{
					"anyOf":       []any{ref("RichTextImageAttrs"), attrs},
					"description": "The node's attributes. An image's are RichTextImageAttrs.",
				},
				"content": Object{"type": "array", "items": ref("RichTextNode")},
				"text":    Object{"type": "string", "description": "The text of a text node."},
				"marks":   Object{"type": "array", "items": ref("RichTextMark")},
			},
		},
		"RichTextMark": Object{
			"type":     "object",
			"required": []string{"type"},
			"properties": Object{
				"type":  Object{"type": "string", "enum": anySlice(richtext.MarkTypes)},
				"attrs": attrs,
			},
		},
		"RichTextImageAttrs": Object{
			"type":        "object",
			"description": "The attributes of an image node, which only fields that allow images hold.",
			"required":    []string{"media"},
			"properties": Object{
				"media":   Object{"type": "string", "format": "uuid", "description": "The ID of an image in the media library."},
				"alt":     Object{"type": []string{"string", "null"}, "maxLength": richtext.MaxCaption, "description": "Alt text for this use of the image. Null uses the item's own; an empty string marks the image as decorative."},
				"caption": Object{"type": []string{"string", "null"}, "maxLength": richtext.MaxCaption, "description": "Plain text shown under the image."},
				"decorative": Object{
					"type":        []string{"boolean", "null"},
					"writeOnly":   true,
					"description": "True marks the image as decorative, as an empty alt does: it is stored as alt \"\" and not kept. A request's empty strings are read as null, so a request marks an image decorative with this.",
				},
				"file": Object{
					"anyOf":       []any{ref("ExpandedMedia"), Object{"type": "null"}},
					"readOnly":    true,
					"description": "The item the image shows, added to every response; null when it no longer exists. Ignored on write.",
				},
			},
		},
	}
}

// mediaSchemas describe the media library (ADR 0021), with the alt text
// and caption per locale when the site has locales (ADR 0055, section 6).
func mediaSchemas(reg *schema.Registry, presets []string) Object {
	properties := Object{
		"id":                Object{"type": "string", "format": "uuid", "readOnly": true},
		schema.VersionKey:   Object{"type": "integer", "readOnly": true},
		"filename":          Object{"type": "string", "description": "The name the file was uploaded with. Shown to editors and offered as a download name."},
		"mime_type":         Object{"type": "string", "readOnly": true, "description": "Judged from the file's bytes, such as image/png."},
		"size":              Object{"type": "integer", "readOnly": true, "description": "In bytes."},
		"width":             Object{"type": []string{"integer", "null"}, "readOnly": true, "description": "In pixels, for images, as the image is shown."},
		"height":            Object{"type": []string{"integer", "null"}, "readOnly": true, "description": "In pixels, for images, as the image is shown."},
		"alt":               Object{"type": []string{"string", "null"}, "maxLength": 500, "description": "Text that describes an image for people who cannot see it." + mediaLocaleNote(reg)},
		"caption":           Object{"type": []string{"string", "null"}, "maxLength": 500, "description": "A caption to show with the file. An image in rich text keeps its own." + mediaLocaleNote(reg)},
		"focal_point":       Object{"anyOf": []any{ref("FocalPoint"), Object{"type": "null"}}, "description": "The part of an image that matters most when it is cropped. Null is the centre."},
		"folder":            Object{"anyOf": []any{ref("MediaFolderRef"), Object{"type": "null"}}, "description": "The folder the file is in, or null at the library's top level. Moving a file changes no URL."},
		"url":               Object{"type": []string{"string", "null"}, "format": "uri", "readOnly": true, "description": "Where the file is served."},
		"variants":          Object{"anyOf": []any{ref("MediaVariants"), Object{"type": "null"}}, "readOnly": true, "description": "The image resized to each preset. Null for files that cannot be resized."},
		schema.CreatedAtKey: Object{"type": "string", "format": "date-time", "readOnly": true},
		schema.UpdatedAtKey: Object{"type": "string", "format": "date-time", "readOnly": true},
		schema.CreatedByKey: Object{"type": []string{"string", "null"}, "readOnly": true, "description": authorNote},
		schema.UpdatedByKey: Object{"type": []string{"string", "null"}, "readOnly": true, "description": authorNote},
	}
	summary := Object{}
	summaryFields := []string{"id", "url", "mime_type", "width", "height", "alt", "caption", "filename", "size", "focal_point", "variants"}
	for _, name := range summaryFields {
		summary[name] = properties[name]
	}
	variants := Object{}
	for _, name := range presets {
		variants[name] = ref("MediaVariant")
	}
	out := Object{
		"Media": Object{
			"type":        "object",
			"description": "A file in the media library.",
			"required":    []string{"id", schema.VersionKey, "filename", "mime_type", "size", "width", "height", "alt", "caption", "focal_point", "folder", "url", "variants", schema.CreatedAtKey, schema.UpdatedAtKey},
			"properties":  properties,
		},
		"ExpandedMedia": Object{
			"type":        "object",
			"description": "A media item as an expanded media field, or an image in rich text, shows it.",
			"required":    summaryFields,
			"properties":  summary,
		},
		"FocalPoint": Object{
			"type":                 "object",
			"description":          "A point in an image, from 0 to 1 measured from the top left. In CSS: object-position: x% y%.",
			"required":             []string{"x", "y"},
			"additionalProperties": false,
			"properties": Object{
				"x": Object{"type": "number", "minimum": 0, "maximum": 1},
				"y": Object{"type": "number", "minimum": 0, "maximum": 1},
			},
		},
		"MediaVariant": Object{
			"type":        "object",
			"description": "An image resized to a preset. The URL changes whenever the picture would, so it may be cached forever.",
			"required":    []string{"url", "width", "height"},
			"properties": Object{
				"url":    Object{"type": "string", "format": "uri"},
				"width":  Object{"type": "integer"},
				"height": Object{"type": "integer"},
			},
		},
		"MediaVariants": Object{
			"type":                 "object",
			"description":          "An image's variants, by the application's image presets.",
			"required":             presets,
			"additionalProperties": false,
			"properties":           variants,
		},
		"MediaPage": Object{
			"type":     "object",
			"required": []string{"data", "total", "limit", "offset"},
			"properties": Object{
				"data":   Object{"type": "array", "items": ref("Media")},
				"total":  Object{"type": "integer"},
				"limit":  Object{"type": "integer"},
				"offset": Object{"type": "integer"},
			},
		},
		"MediaInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"properties": Object{
				"filename":    Object{"type": "string", "maxLength": 255},
				"alt":         Object{"type": []string{"string", "null"}, "maxLength": 500},
				"caption":     Object{"type": []string{"string", "null"}, "maxLength": 500},
				"focal_point": Object{"anyOf": []any{ref("FocalPoint"), Object{"type": "null"}}, "description": "Only for images of known size. Null is the centre."},
				"folder":      Object{"type": []string{"string", "null"}, "format": "uuid", "description": "Moves the file: a folder's ID, or null for the top level. Its URL does not change."},
			},
		},
		"MediaFolderRef": Object{
			"type":        "object",
			"description": "The folder a file is in.",
			"required":    []string{"id", "name", "path"},
			"properties": Object{
				"id":   Object{"type": "string", "format": "uuid"},
				"name": Object{"type": "string"},
				"path": Object{"type": "array", "items": Object{"type": "string"}, "description": "The names from the top level to the folder, such as [\"Campaigns\", \"2027\", \"Spring\"]."},
			},
		},
		"MediaFolder": Object{
			"type":        "object",
			"description": "A folder of the media library. Folders are virtual: a file's URL never depends on its folder.",
			"required":    []string{"id", schema.VersionKey, "name", "parent", "path", schema.CreatedAtKey, schema.UpdatedAtKey},
			"properties": Object{
				"id":                Object{"type": "string", "format": "uuid", "readOnly": true},
				schema.VersionKey:   Object{"type": "integer", "readOnly": true},
				"name":              Object{"type": "string", "minLength": 1, "maxLength": 100, "description": "Unique among the folders beside it, ignoring case. No slashes."},
				"parent":            Object{"type": []string{"string", "null"}, "format": "uuid", "description": "The folder it is in, or null at the top level. Folders nest at most 8 levels deep."},
				"path":              Object{"type": "array", "items": Object{"type": "string"}, "readOnly": true, "description": "The names from the top level to the folder."},
				schema.CreatedAtKey: Object{"type": "string", "format": "date-time", "readOnly": true},
				schema.UpdatedAtKey: Object{"type": "string", "format": "date-time", "readOnly": true},
				schema.CreatedByKey: Object{"type": []string{"string", "null"}, "readOnly": true, "description": authorNote},
				schema.UpdatedByKey: Object{"type": []string{"string", "null"}, "readOnly": true, "description": authorNote},
			},
		},
		"MediaFolderInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"properties": Object{
				"name":   Object{"type": "string", "minLength": 1, "maxLength": 100},
				"parent": Object{"type": []string{"string", "null"}, "format": "uuid", "description": "A folder's ID, or null for the top level."},
			},
		},
	}
	if len(reg.Locales()) == 0 {
		return out
	}
	// ?locale=* gives and takes the texts as objects keyed by locale.
	texts := Object{"type": "object", "additionalProperties": false, "properties": Object{}}
	for _, code := range reg.LocaleCodes() {
		texts["properties"].(Object)[code] = Object{"type": []string{"string", "null"}, "maxLength": 500}
	}
	texts["description"] = "A text in each locale, null where a locale has none."
	all := maps.Clone(properties)
	all["alt"], all["caption"] = ref("MediaTexts"), ref("MediaTexts")
	input := maps.Clone(out["MediaInput"].(Object)["properties"].(Object))
	input["alt"], input["caption"] = ref("MediaTexts"), ref("MediaTexts")
	out["MediaTexts"] = texts
	out["MediaAllLocales"] = Object{
		"type":        "object",
		"description": "A file in the media library, as ?locale=* gives it: its alt text and caption in every locale.",
		"required":    out["Media"].(Object)["required"],
		"properties":  all,
	}
	out["MediaAllLocalesPage"] = Object{
		"type":     "object",
		"required": []string{"data", "total", "limit", "offset"},
		"properties": Object{
			"data":   Object{"type": "array", "items": ref("MediaAllLocales")},
			"total":  Object{"type": "integer"},
			"limit":  Object{"type": "integer"},
			"offset": Object{"type": "integer"},
		},
	}
	out["MediaAllLocalesInput"] = Object{"type": "object", "additionalProperties": false, "properties": input}
	return out
}

// mediaLocaleNote says how the media library's texts follow ?locale=.
func mediaLocaleNote(reg *schema.Registry) string {
	if len(reg.Locales()) == 0 {
		return ""
	}
	return " Localized: a read gives it in ?locale=, along the locale's fallback chain; a write sets it there."
}

func mediaPaths(reg *schema.Registry, basePath string) Object {
	base := basePath + "/" + schema.MediaName
	tag := []string{"Media library"}
	out := Object{
		base: Object{
			"get": publicRead(Object{
				"operationId": "listMedia",
				"summary":     "List the media library, newest first",
				"tags":        tag,
				"parameters": []Object{
					queryParam("limit", "integer", "Items per page, 1 to 100. Default 40."),
					queryParam("offset", "integer", "Number of items to skip."),
					queryParam("search", "string", "Keep items whose file name, alt text or caption, in any locale, contains this text."),
					queryParam("type", "string", "Keep items whose type starts with this, such as image/."),
					queryParam("folder", "string", "Keep the items of one folder, by its ID, or of the top level with root. Without it, the whole library."),
					queryParam("deep", "boolean", "With folder, include the items of the folders inside it; with folder=root, the whole library."),
				},
				"responses": responses("200", ref("MediaPage"), "401", "403", "422"),
			}),
			"post": Object{
				"operationId": "uploadMedia",
				"summary":     "Upload a file to the media library",
				"tags":        tag,
				"requestBody": Object{
					"required": true,
					"content": Object{"multipart/form-data": Object{"schema": Object{
						"type":     "object",
						"required": []string{"file"},
						"properties": Object{
							"file":    Object{"type": "string", "format": "binary"},
							"alt":     Object{"type": "string", "maxLength": 500},
							"caption": Object{"type": "string", "maxLength": 500},
							"folder":  Object{"type": "string", "format": "uuid", "description": "The folder the file goes in; empty or left out for the top level."},
						},
					}}},
				},
				"responses": responses("201", ref("Media"), "401", "403", "422"),
			},
		},
		base + "/{id}": Object{
			"parameters": []Object{idParam()},
			"get": publicRead(Object{
				"operationId": "getMedia",
				"summary":     "Get an item of the media library, with its URL",
				"tags":        tag,
				"responses":   responses("200", ref("Media"), "401", "403", "404"),
			}),
			"patch": Object{
				"operationId": "updateMedia",
				"summary":     "Change an item's file name, alt text, caption or focal point, or move it to another folder",
				"tags":        tag,
				"requestBody": body("MediaInput"),
				"responses":   responses("200", ref("Media"), "401", "403", "404", "422"),
			},
			"delete": Object{
				"operationId": "deleteMedia",
				"summary":     "Delete an item and its file. Refused while a record uses it.",
				"tags":        tag,
				"responses":   responses("204", nil, "401", "403", "404", "409"),
			},
		},
		base + "/{id}/variants/{preset}/{file}": Object{
			"parameters": []Object{
				idParam(),
				{"name": "preset", "in": "path", "required": true, "schema": Object{"type": "string"}, "description": "An image preset's name."},
				{"name": "file", "in": "path", "required": true, "schema": Object{"type": "string"}, "description": "The variant's token and extension, as its URL in variants gives them."},
			},
			"get": Object{
				"operationId": "getMediaVariant",
				"summary":     "Get an image resized to a preset",
				"description": "Use the URLs in an item's variants rather than building them. The first request makes the variant. A URL with an old token is redirected to the current one. Needs no token.",
				"tags":        tag,
				"security":    []Object{},
				"responses": Object{
					"200": Object{
						"description": "The image. Cache-Control: public, max-age=31536000, immutable.",
						"content":     Object{"image/*": Object{"schema": Object{"type": "string", "format": "binary"}}},
					},
					"302": Object{"description": "The variant has a new URL, given in Location."},
					"404": Object{"description": "No such item or preset, or an item that cannot be resized.", "content": Object{"application/json": Object{"schema": ref("Error")}}},
				},
			},
		},
		basePath + "/media-folders": Object{
			"get": publicRead(Object{
				"operationId": "listMediaFolders",
				"summary":     "List every folder of the media library, a parent before the folders inside it",
				"tags":        tag,
				"responses": responses("200", Object{
					"type":       "object",
					"required":   []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("MediaFolder")}},
				}, "401", "403"),
			}),
			"post": Object{
				"operationId": "createMediaFolder",
				"summary":     "Create a folder",
				"description": "Needs create on the media library. The name is required.",
				"tags":        tag,
				"requestBody": body("MediaFolderInput"),
				"responses":   responses("201", ref("MediaFolder"), "401", "403", "422"),
			},
		},
		basePath + "/media-folders/{id}": Object{
			"parameters": []Object{idParam()},
			"patch": Object{
				"operationId": "updateMediaFolder",
				"summary":     "Rename a folder or move it into another",
				"description": "Needs update on the media library. A folder cannot move into itself or a folder inside it. The files inside keep their URLs.",
				"tags":        tag,
				"requestBody": body("MediaFolderInput"),
				"responses":   responses("200", ref("MediaFolder"), "401", "403", "404", "422"),
			},
			"delete": Object{
				"operationId": "deleteMediaFolder",
				"summary":     "Delete a folder. Refused while it holds files or folders, unless move_contents moves them to its parent first.",
				"description": "Needs update on the media library. Files are never deleted with a folder.",
				"tags":        tag,
				"parameters": []Object{
					queryParam("move_contents", "boolean", "Move the folder's files and folders to its parent, then delete it, in one transaction."),
				},
				"responses": responses("204", nil, "401", "403", "404", "409"),
			},
		},
		base + "/{id}/versions": Object{
			"parameters": []Object{idParam()},
			"get": Object{
				"operationId": "listMediaVersions",
				"summary":     "List every version of an item, newest first",
				"tags":        tag,
				"responses": responses("200", Object{
					"type":       "object",
					"required":   []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("Version")}},
				}, "401", "403", "404"),
			},
		},
	}
	if len(reg.Locales()) == 0 {
		return out
	}
	// Reads take ?locale= and ?fallback=, writes ?locale=, as records do
	// (ADR 0029); * gives and takes every locale's texts.
	either := func(op Object, also any) {
		res := op["responses"].(Object)
		for _, status := range []string{"200", "201"} {
			if r, ok := res[status].(Object); ok {
				media := r["content"].(Object)["application/json"].(Object)
				media["schema"] = Object{"anyOf": []any{media["schema"], also}}
			}
		}
	}
	readParams := []Object{mediaLocaleParam(reg, true), fallbackParam()}
	list := out[base].(Object)["get"].(Object)
	list["parameters"] = append(list["parameters"].([]Object), readParams...)
	either(list, ref("MediaAllLocalesPage"))
	get := out[base+"/{id}"].(Object)["get"].(Object)
	get["parameters"] = readParams
	either(get, ref("MediaAllLocales"))
	upload := out[base].(Object)["post"].(Object)
	upload["parameters"] = []Object{mediaLocaleParam(reg, false)}
	either(upload, ref("MediaAllLocales"))
	update := out[base+"/{id}"].(Object)["patch"].(Object)
	update["parameters"] = []Object{mediaLocaleParam(reg, false)}
	update["requestBody"] = Object{"required": true, "content": Object{"application/json": Object{"schema": Object{
		"anyOf": []any{ref("MediaInput"), ref("MediaAllLocalesInput")},
	}}}}
	either(update, ref("MediaAllLocales"))
	return out
}

// mediaLocaleParam documents ?locale= on the media library.
func mediaLocaleParam(reg *schema.Registry, read bool) Object {
	p := localeParam(reg, read)
	if read {
		p["description"] = "Return the alt text and caption in this locale, falling back along its chain to the default locale (" + reg.DefaultLocale() + "). * returns every locale's, as MediaAllLocales."
	} else {
		p["description"] = "Write the alt text and caption in this locale; the default is " + reg.DefaultLocale() + ". The file's other details are shared. * takes every locale's, as MediaAllLocalesInput. The answer is in this locale."
	}
	return p
}
