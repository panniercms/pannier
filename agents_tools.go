package pannier

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/mcp"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// The agent tools (ADR 0039, section 3): a fixed list, the collection as
// an argument, the same for every site. Each is a plain function on the
// local API, as the token sees the content. Tools the token can never use
// are left out of its list. Users, roles, tokens, the audit log and form
// submissions have no tool in any phase.

// agentMaxList is the most records a list returns.
const agentMaxList = 50

// agentTools returns the tools t may use, in a fixed order.
func (g *Pannier) agentTools(ctx context.Context, t *accounts.Token) []mcp.Tool {
	p := t.Principal()
	anyCollection := func(action access.Action) bool {
		for _, c := range g.Registry().Collections() {
			// Own records count (ADR 0043).
			if d, _, err := g.store.Reach(ctx, p, action, c.Name); err == nil && d.Allowed {
				return true
			}
		}
		return false
	}
	media := func(action access.Action) bool { return g.store.Can(ctx, p, action, access.Media).Allowed }
	publish, del := anyCollection(access.Publish), anyCollection(access.Delete)
	write := anyCollection(access.Create) || anyCollection(access.Update)
	var out []mcp.Tool
	for _, at := range agentToolList() {
		switch at.name {
		case "create_record", "update_record", "restore_version":
			if !write {
				continue
			}
		case "publish_record", "unpublish_record", "schedule_record":
			if !publish {
				continue
			}
		case "delete_record":
			if !del {
				continue
			}
		case "list_media", "get_media":
			if !media(access.Read) {
				continue
			}
		case "upload_media":
			if !media(access.Create) {
				continue
			}
		case "update_media":
			if !media(access.Update) {
				continue
			}
		}
		out = append(out, g.adapt(t, at))
	}
	return out
}

// Schema pieces shared by the tools.
var (
	sCollection = map[string]any{"type": "string", "description": "The collection's name, as describe_content lists it."}
	sID         = map[string]any{"type": "string", "description": "The record's ID."}
	sLocale     = map[string]any{"type": "string", "description": "A locale code from describe_content, such as \"el\". Reads resolve fallbacks; writes go to that locale's values. Defaults to the default locale."}
	sFields     = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Only these fields, such as [\"title\", \"slug\"]. Ask for fewer to keep results small."}
	sExpand     = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Relation and media fields to read in full rather than as IDs, such as [\"author\", \"cover\"]."}
	sDraft      = map[string]any{"type": "boolean", "description": "Read working copies (drafts) rather than published copies. Defaults to true where the token may read drafts."}
	sFormat     = map[string]any{"type": "string", "enum": []string{"json", "markdown"}, "description": "How rich text is returned: Pannier's JSON (the default) or Markdown."}
	sVersion    = map[string]any{"type": "integer", "minimum": 1, "description": "The record's _version as you last read it. A record saved since is refused, so you never overwrite someone's change."}
)

func object(required []string, props map[string]any) map[string]any {
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func agentToolList() []agentTool {
	return []agentTool{
		{
			name: "describe_content", title: "Describe the content", readOnly: true,
			description: "Lists the collections this token may read: each one's fields (name, kind, label, help, required, options, targets, localized, rules), whether it has drafts, the admin sidebar group it is in (when not Content), its locales and its address pattern, and what this token may do there, with the reason for each \"no\". Also says how values are written and whom the token acts for. Call it first.",
			input:       object(nil, map[string]any{"collection": map[string]any{"type": "string", "description": "Describe only this collection."}}),
			run:         describeContent,
		},
		{
			name: "list_records", title: "List records", readOnly: true, content: true,
			description: "A page of a collection's records, newest first unless sort says otherwise. filter is an object of field paths to a value (equals) or to {operator: value}, with the REST API's operators: eq, ne, lt, lte, gt, gte, contains, starts, in, nin, null, any, all, none. At most 50 records a call; has_more says whether there are more.",
			input: object([]string{"collection"}, map[string]any{
				"collection": sCollection,
				"filter":     map[string]any{"type": "object", "description": "Such as {\"status\": \"published\", \"title\": {\"contains\": \"spring\"}, \"author.name\": {\"in\": [\"Ada\", \"Grace\"]}}."},
				"sort":       map[string]any{"type": "string", "description": "A field to sort by, such as \"title\"; prefix - for descending, such as \"-_updated_at\"."},
				"search":     map[string]any{"type": "string", "description": "Text the title contains."},
				"fields":     sFields, "expand": sExpand, "locale": sLocale, "draft": sDraft, "format": sFormat,
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": agentMaxList, "description": "At most 50; defaults to 20."},
				"offset": map[string]any{"type": "integer", "minimum": 0},
			}),
			run: listRecords,
		},
		{
			name: "get_record", title: "Get a record", readOnly: true, content: true,
			description: "One record by ID, or the record of a single collection without an ID. version or at read it as it was in the past.",
			input: object([]string{"collection"}, map[string]any{
				"collection": sCollection, "id": sID, "fields": sFields, "expand": sExpand, "locale": sLocale, "draft": sDraft, "format": sFormat,
				"version": map[string]any{"type": "integer", "minimum": 1, "description": "Read this version of the record."},
				"at":      map[string]any{"type": "string", "format": "date-time", "description": "Read the record as it was at this time, such as 2026-12-01T09:00:00Z."},
			}),
			run: getRecord,
		},
		{
			name: "search", title: "Search", readOnly: true, content: true,
			description: "Finds records by title across every collection this token reads, in every locale, as the admin's search does. Returns each match's collection, ID and title.",
			input: object([]string{"text"}, map[string]any{
				"text":  map[string]any{"type": "string", "minLength": 1},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 20, "description": "Matches from each collection; defaults to 5."},
			}),
			run: searchRecords,
		},
		{
			name: "create_record", title: "Create a record", write: true, content: true,
			description: "Creates a record from values, saved as a draft where the collection has drafts. Rich text may be Markdown or Pannier's JSON. A collection without drafts is live at once and needs the publish permission.",
			input: object([]string{"collection", "values"}, map[string]any{
				"collection": sCollection, "locale": sLocale, "format": sFormat,
				"values": map[string]any{"type": "object", "description": "Field names to values, in the formats describe_content gives."},
			}),
			run: createRecord,
		},
		{
			name: "update_record", title: "Update a record", write: true, content: true, idempotent: true,
			description: "Changes some fields of a record's working copy. Give the record's _version as you last read it: a record saved since is refused. Rich text may be Markdown or Pannier's JSON.",
			input: object([]string{"collection", "id", "version", "values"}, map[string]any{
				"collection": sCollection, "id": sID, "version": sVersion, "locale": sLocale, "format": sFormat,
				"values": map[string]any{"type": "object", "description": "Only the fields to change."},
			}),
			run: updateRecord,
		},
		{
			name: "publish_record", title: "Publish a record", write: true, content: true,
			description: "Publishes a record's working copy, or an earlier version of it, on the site.",
			input: object([]string{"collection", "id"}, map[string]any{
				"collection": sCollection, "id": sID, "version": sVersion,
			}),
			run: publishRecord,
		},
		{
			name: "unpublish_record", title: "Unpublish a record", write: true, content: true, destructive: true,
			description: "Takes a record off the site. Its working copy stays.",
			input:       object([]string{"collection", "id"}, map[string]any{"collection": sCollection, "id": sID}),
			run:         unpublishRecord,
		},
		{
			name: "schedule_record", title: "Schedule a record", write: true,
			description: "Sets when a record is published or unpublished, or cancels a schedule.",
			input: object([]string{"collection", "id"}, map[string]any{
				"collection": sCollection, "id": sID, "version": sVersion,
				"publish_at":   map[string]any{"type": "string", "format": "date-time"},
				"unpublish_at": map[string]any{"type": "string", "format": "date-time"},
				"cancel":       map[string]any{"type": "string", "enum": []string{"publish", "unpublish", "both"}},
			}),
			run: scheduleRecord,
		},
		{
			name: "delete_record", title: "Delete a record", write: true, destructive: true,
			description: "Deletes a record. It stays in its history and can be restored. A record others point to is refused.",
			input:       object([]string{"collection", "id"}, map[string]any{"collection": sCollection, "id": sID}),
			run:         deleteRecord,
		},
		{
			name: "list_versions", title: "List versions", readOnly: true,
			description: "A record's history: each version's number, operation, who made it, when, through what, and the fields it changed.",
			input:       object([]string{"collection", "id"}, map[string]any{"collection": sCollection, "id": sID}),
			run:         listVersions,
		},
		{
			name: "restore_version", title: "Restore a version", write: true, content: true,
			description: "Makes a record's working copy what it was at an earlier version, as a new version.",
			input: object([]string{"collection", "id", "version"}, map[string]any{
				"collection": sCollection, "id": sID,
				"version": map[string]any{"type": "integer", "minimum": 1, "description": "The version to restore."},
			}),
			run: restoreVersion,
		},
		{
			name: "used_by", title: "Used by", readOnly: true, content: true,
			description: "The records whose relations, links or rich text point at a record: what stops it from being deleted.",
			input: object([]string{"collection", "id"}, map[string]any{
				"collection": sCollection, "id": sID,
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": agentMaxList},
			}),
			run: usedBy,
		},
		{
			name: "list_media", title: "List media", readOnly: true, content: true,
			description: "A page of the media library, newest first. type keeps a kind of file, such as \"image/\"; missing_alt keeps images without alt text, in locale when given (its own, without fallback).",
			input: object(nil, map[string]any{
				"search":      map[string]any{"type": "string", "description": "Text in the file name, alt text or caption, in any locale."},
				"type":        map[string]any{"type": "string"},
				"missing_alt": map[string]any{"type": "boolean"},
				"locale":      sLocale,
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": agentMaxList},
				"offset":      map[string]any{"type": "integer", "minimum": 0},
			}),
			run: listMedia,
		},
		{
			name: "get_media", title: "Get a media item", readOnly: true, content: true,
			description: "One item of the media library: its file, size, alt text and caption (in locale), focal point and image variants.",
			input:       object([]string{"id"}, map[string]any{"id": sID, "locale": sLocale}),
			run:         getMedia,
		},
		{
			name: "upload_media", title: "Upload media", write: true, content: true,
			description: "Adds a file to the media library from its bytes in base64, with a file name, alt text and a caption. Its type is judged from the bytes, and must be one the library accepts.",
			input: object([]string{"filename", "data"}, map[string]any{
				"filename": map[string]any{"type": "string"},
				"data":     map[string]any{"type": "string", "contentEncoding": "base64", "description": "The file, base64-encoded."},
				"alt":      map[string]any{"type": "string", "description": "What the image shows, for people who cannot see it, in locale."},
				"caption":  map[string]any{"type": "string", "description": "A caption to show with the file, in locale."},
				"locale":   sLocale,
				"focal_point": map[string]any{"type": "object", "properties": map[string]any{
					"x": map[string]any{"type": "number", "minimum": 0, "maximum": 1}, "y": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				}},
			}),
			run: uploadMedia,
		},
		{
			name: "update_media", title: "Update a media item", write: true, content: true, idempotent: true,
			description: "Changes a media item's alt text or caption (in locale; null clears that locale's, so it falls back), focal point or file name.",
			input: object([]string{"id"}, map[string]any{
				"id":       sID,
				"alt":      map[string]any{"type": []string{"string", "null"}},
				"caption":  map[string]any{"type": []string{"string", "null"}},
				"locale":   sLocale,
				"filename": map[string]any{"type": "string"},
				"focal_point": map[string]any{"type": []string{"object", "null"}, "properties": map[string]any{
					"x": map[string]any{"type": "number", "minimum": 0, "maximum": 1}, "y": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				}},
			}),
			run: updateMedia,
		},
	}
}

// --- Reads --------------------------------------------------------------------

// collection returns the named collection, or a refusal the model can act
// on. It notes the name for the audit trail.
func (c *agentCall) collection(name string) (*schema.Collection, error) {
	c.param = name
	col := c.g.Registry().Collection(name)
	if col == nil {
		return nil, store.ErrUnknownCollection
	}
	return col, nil
}

// draft is the draft argument, or working copies where the token may read
// them.
func (c *agentCall) draft(ctx context.Context, col *schema.Collection, draft *bool) bool {
	if draft != nil {
		return *draft
	}
	return col.Drafts && c.can(ctx, access.Preview, col.Name).Allowed
}

type readArgs struct {
	Collection string   `json:"collection"`
	ID         string   `json:"id"`
	Fields     []string `json:"fields"`
	Expand     []string `json:"expand"`
	Locale     string   `json:"locale"`
	Draft      *bool    `json:"draft"`
	Format     string   `json:"format"`
}

func describeContent(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		Collection string `json:"collection"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	reg := c.g.Registry()
	// true, "own" for the records the token's user owns only (ADR 0043),
	// or why not.
	may := func(action access.Action, subject string) any {
		d := c.can(ctx, action, subject)
		if d.Allowed {
			if _, owner, err := c.g.store.Reach(ctx, c.p(), action, subject); err == nil && owner != "" {
				return "own"
			}
			return true
		}
		return d.Reason
	}
	var cols []map[string]any
	for _, col := range reg.Collections() {
		if args.Collection != "" && col.Name != args.Collection {
			continue
		}
		if !c.can(ctx, access.Read, col.Name).Allowed {
			continue
		}
		hide := c.p().Scopes.HidesPrivate(col.Name)
		// The role's field rules (ADR 0043): hidden fields are left out,
		// read-only ones marked.
		rules, _, err := c.g.store.FieldRulesFor(ctx, c.p(), col.Name)
		if err != nil {
			return nil, err
		}
		var fields []map[string]any
		for _, f := range col.Fields {
			if f.Private && hide || rules.State(f.Name) == access.FieldHidden {
				continue
			}
			fields = append(fields, describeFieldAs(f, f.Name, rules))
		}
		entry := map[string]any{
			"name": col.Name, "label": col.Label, "singular": col.Singular, "single": col.Single,
			"drafts": col.Drafts, "tree": col.Tree, "title_field": col.TitleField, "fields": fields,
		}
		if r := c.g.routes[col.Name]; r != nil {
			entry["address"] = r.pattern()
		}
		// Where editors find it in the admin's sidebar, so an agent can
		// point them there; left out for the default group, Content.
		if col.Group != "" {
			entry["group"] = col.Group
		}
		can := map[string]any{"read": may(access.Read, col.Name), "create": may(access.Create, col.Name), "update": may(access.Update, col.Name), "delete": may(access.Delete, col.Name)}
		if col.Drafts {
			can["read_drafts"] = may(access.Preview, col.Name)
			can["publish"] = may(access.Publish, col.Name)
		} else if d := c.can(ctx, access.Publish, col.Name); !d.Allowed {
			// A save is live at once, so writing here is publishing.
			for _, k := range []string{"create", "update"} {
				if can[k] == true {
					can[k] = i18n.English(i18n.M("server.agents.liveAtOnce", "collection", col.Label))
				}
			}
		}
		entry["may"] = can
		cols = append(cols, entry)
	}
	if args.Collection != "" && len(cols) == 0 {
		if reg.Collection(args.Collection) == nil {
			return nil, store.ErrUnknownCollection
		}
		return nil, &store.DeniedError{Decision: c.can(ctx, access.Read, args.Collection)}
	}
	out := map[string]any{"collections": cols}
	if locales := reg.Locales(); len(locales) > 0 {
		var list []map[string]any
		for _, l := range locales {
			list = append(list, map[string]any{"code": l.Code, "label": l.Label, "fallback": l.Fallback})
		}
		out["locales"] = list
		out["default_locale"] = reg.DefaultLocale()
	}
	out["media"] = map[string]any{"read": may(access.Read, access.Media), "upload": may(access.Create, access.Media), "update": may(access.Update, access.Media)}
	who := map[string]any{"token": c.tok.Name, "role": c.tok.Role}
	if u, err := accounts.FindUser(ctx, c.tok.UserID); err == nil {
		who["user"] = u.Name
	}
	out["acting_for"] = who
	out["values"] = valueFormats
	return out, nil
}

// valueFormats says how values are written, in a few sentences (ADR 0019).
const valueFormats = "Values are JSON. text, longtext, slug, email, url and select are strings; color is \"#rrggbb\". " +
	"integer is a number; decimal is a string such as \"12.50\". date is \"2006-01-02\" and datetime \"2006-01-02T15:04:05Z\" in UTC. " +
	"relation and media are the ID of a record or media item; relations is a list of IDs. " +
	"richtext may be written as Markdown (headings ## to ####, **bold**, *italic*, `code`, links, lists, quotes, fenced code, and images as ![alt](media:<id>)) or as Pannier's JSON document. " +
	"group and blocks are lists of objects; each block has \"_type\". link is an object with \"kind\" and a record, address or file. " +
	"Records carry id and _version; give _version back as version when you update."

// describeField describes a field for describe_content.
// describeFieldAs describes field f for a caller whose role has these
// field rules (ADR 0043): path is f's rule path; hidden sub-fields are left
// out and read-only ones marked "readOnly".
func describeFieldAs(f *schema.Field, path string, rules access.FieldRules) map[string]any {
	out := map[string]any{"name": f.Name, "kind": f.Kind, "label": f.Label}
	switch {
	case rules.State(path) == access.FieldReadOnly:
		out["readOnly"] = true
		out["readOnly_text"] = i18n.English(i18n.M("server.fields.readOnlyNote"))
	case f.SetByCode:
		// The application works it out (ADR 0050); a write may not set it.
		out["readOnly"] = true
		out["readOnly_text"] = i18n.English(i18n.M("server.store.setByCodeLocked"))
	}
	if f.Help != "" {
		out["help"] = f.Help
	}
	if f.Required {
		out["required"] = true
	}
	if f.Unique {
		out["unique"] = true
	}
	if f.Localized {
		out["localized"] = true
	}
	if f.MaxLength > 0 {
		out["max_length"] = f.MaxLength
	}
	if len(f.Options) > 0 {
		out["options"] = f.Options
	}
	if f.Target != "" {
		out["target"] = f.Target
	}
	if len(f.Targets) > 0 {
		out["targets"] = f.Targets
	}
	if f.Kind == schema.KindRichText && f.Images {
		out["images"] = true
	}
	if f.When != nil {
		out["shown_when"] = f.When
		if m := f.WhenMessage(); !m.IsZero() {
			out["shown_when_text"] = i18n.English(m)
		}
	}
	if f.RequiredWhen != nil {
		out["required_when"] = f.RequiredWhen
		if m := f.RequiredWhenMessage(); !m.IsZero() {
			out["required_when_text"] = i18n.English(m)
		}
	}
	if len(f.Fields) > 0 {
		var subs []map[string]any
		for _, sub := range f.Fields {
			if rules.State(path+"."+sub.Name) != access.FieldHidden {
				subs = append(subs, describeFieldAs(sub, path+"."+sub.Name, rules))
			}
		}
		out["fields"] = subs
	}
	if len(f.Blocks) > 0 {
		var blocks []map[string]any
		for _, b := range f.Blocks {
			var subs []map[string]any
			for _, sub := range b.Fields {
				if at := path + "." + b.Name + "." + sub.Name; rules.State(at) != access.FieldHidden {
					subs = append(subs, describeFieldAs(sub, at, rules))
				}
			}
			blocks = append(blocks, map[string]any{"type": b.Name, "label": b.Label, "fields": subs})
		}
		out["blocks"] = blocks
	}
	return out
}

func listRecords(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		readArgs
		Filter map[string]any `json:"filter"`
		Sort   string         `json:"sort"`
		Search string         `json:"search"`
		Limit  int            `json:"limit"`
		Offset int            `json:"offset"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	col, err := c.collection(args.Collection)
	if err != nil {
		return nil, err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 20
	}
	q := &Query{c: c.c, collection: col.Name, opts: store.ListOptions{
		Limit: min(limit, agentMaxList), Offset: max(args.Offset, 0), Sort: args.Sort, Search: args.Search,
		Fields: args.Fields, Expand: args.Expand, Locale: args.Locale, Draft: c.draft(ctx, col, args.Draft),
	}}
	for path, cond := range args.Filter {
		ops, ok := cond.(map[string]any)
		if !ok {
			ops = map[string]any{"eq": cond}
		}
		for op, v := range ops {
			values, isList := v.([]any)
			if !isList {
				values = []any{v}
			}
			q = q.Where(path, Op(op), values...)
		}
	}
	page, err := q.List(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, r := range page.Items {
		items = append(items, c.output(col, r, args.Format))
	}
	return map[string]any{
		"data": items, "total": page.Total, "offset": page.Offset, "limit": page.Limit, "has_more": page.HasMore(),
	}, nil
}

func getRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		readArgs
		Version int64  `json:"version"`
		At      string `json:"at"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	col, err := c.collection(args.Collection)
	if err != nil {
		return nil, err
	}
	opts := store.ReadOptions{Expand: args.Expand, Fields: args.Fields, Locale: args.Locale, Draft: c.draft(ctx, col, args.Draft)}
	id := args.ID
	if id == "" {
		if !col.Single {
			return nil, invalidArgs(i18n.M("server.agents.idRequired"))
		}
		rec, err := (&SingleQuery{q: Query{c: c.c, collection: col.Name, opts: store.ListOptions{Expand: opts.Expand, Fields: opts.Fields, Locale: opts.Locale, Draft: opts.Draft}}}).Get(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": c.output(col, rec, args.Format)}, nil
	}
	var rec store.Record
	switch {
	case args.Version > 0:
		rec, err = c.g.store.GetVersion(ctx, c.p(), col.Name, id, args.Version, opts)
	case args.At != "":
		at, perr := time.Parse(time.RFC3339Nano, args.At)
		if perr != nil {
			return nil, invalidArgs(i18n.M("server.agents.at"))
		}
		rec, err = c.g.store.GetAt(ctx, c.p(), col.Name, id, at, opts)
	default:
		rec, err = c.g.store.Get(ctx, c.p(), col.Name, id, opts)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": c.output(col, rec, args.Format)}, nil
}

func searchRecords(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		Text  string `json:"text"`
		Limit int    `json:"limit"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return nil, invalidArgs(i18n.M("server.agents.searchText"))
	}
	limit := args.Limit
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	reg := c.g.Registry()
	matches := []map[string]any{}
	for _, col := range reg.Collections() {
		if col.TitleField == "" || !c.can(ctx, access.Read, col.Name).Allowed {
			continue
		}
		opts := store.ListOptions{Limit: limit, Search: text, Sort: "-" + schema.UpdatedAtKey, Fields: []string{"id", col.TitleField}, Draft: c.draft(ctx, col, nil)}
		if f := col.Field(col.TitleField); f != nil && f.Localized && len(reg.Locales()) > 0 {
			opts.Locale = schema.AllLocales
		}
		page, err := c.g.store.List(ctx, c.p(), col.Name, opts)
		if err != nil {
			// A title hidden from the token, or a collection it may not
			// read after all: nothing to find there.
			continue
		}
		for _, r := range page.Items {
			title := r[col.TitleField]
			if m, ok := title.(map[string]any); ok {
				// Every locale's value: the first one set.
				for _, code := range reg.LocaleCodes() {
					if v, ok := m[code]; ok && v != nil {
						title = v
						break
					}
				}
			}
			matches = append(matches, map[string]any{"collection": col.Name, "id": r["id"], "title": title})
		}
	}
	return map[string]any{"data": matches}, nil
}

// --- Writes -------------------------------------------------------------------

type writeArgs struct {
	Collection string         `json:"collection"`
	ID         string         `json:"id"`
	Version    int64          `json:"version"`
	Locale     string         `json:"locale"`
	Format     string         `json:"format"`
	Values     map[string]any `json:"values"`
}

// mayWrite refuses a write the token may not make as an agent: in a
// collection without drafts, where every save is live, it needs the
// publish permission; and only a token that may publish may ask to with
// "_publish" (ADR 0039, drafts by default).
func (c *agentCall) mayWrite(ctx context.Context, col *schema.Collection, values map[string]any) error {
	if !col.Drafts {
		if d := c.can(ctx, access.Publish, col.Name); !d.Allowed {
			return refuse("publish", i18n.M("server.agents.liveAtOnce", "collection", col.Label))
		}
		return nil
	}
	if _, ok := values["_publish"]; ok {
		if d := c.can(ctx, access.Publish, col.Name); !d.Allowed {
			return refuse("publish", i18n.M("server.agents.draftsOnly"))
		}
	}
	return nil
}

func createRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args writeArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID != "" || args.Version != 0 {
		return nil, invalidArgs(i18n.M("server.agents.createArgs"))
	}
	col, err := c.collection(args.Collection)
	if err != nil {
		return nil, err
	}
	if err := c.mayWrite(ctx, col, args.Values); err != nil {
		return nil, err
	}
	values, err := c.input(ctx, col, args.Values)
	if err != nil {
		return nil, err
	}
	rec, err := (&Query{c: c.c, collection: col.Name, opts: store.ListOptions{Locale: args.Locale}}).Create(ctx, values)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": c.output(col, rec, args.Format)}, nil
}

func updateRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args writeArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	col, err := c.collection(args.Collection)
	if err != nil {
		return nil, err
	}
	if args.ID == "" {
		return nil, invalidArgs(i18n.M("server.agents.idRequired"))
	}
	if args.Version < 1 {
		return nil, invalidArgs(i18n.M("server.agents.versionRequired"))
	}
	if err := c.mayWrite(ctx, col, args.Values); err != nil {
		return nil, err
	}
	values, err := c.input(ctx, col, args.Values)
	if err != nil {
		return nil, err
	}
	values[schema.VersionKey] = float64(args.Version)
	rec, err := (&Query{c: c.c, collection: col.Name, opts: store.ListOptions{Locale: args.Locale}}).Update(ctx, args.ID, values)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": c.output(col, rec, args.Format)}, nil
}

// draftsOnly refuses publishing, unpublishing, scheduling and deleting
// without the permission, saying which scope is missing.
func (c *agentCall) needs(ctx context.Context, action access.Action, col *schema.Collection) error {
	if d := c.can(ctx, action, col.Name); !d.Allowed {
		key := "server.agents.draftsOnly"
		if action == access.Delete {
			key = "server.agents.noDelete"
		}
		return refuse(string(action), i18n.M(key))
	}
	return nil
}

type recordArgs struct {
	Collection  string `json:"collection"`
	ID          string `json:"id"`
	Version     int64  `json:"version"`
	PublishAt   string `json:"publish_at"`
	UnpublishAt string `json:"unpublish_at"`
	Cancel      string `json:"cancel"`
	Limit       int    `json:"limit"`
}

// record reads the arguments that name a record, and checks the token may
// take action on its collection.
func (c *agentCall) record(ctx context.Context, raw json.RawMessage, action access.Action) (*schema.Collection, recordArgs, error) {
	var args recordArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, args, err
	}
	col, err := c.collection(args.Collection)
	if err != nil {
		return nil, args, err
	}
	if args.ID == "" {
		return nil, args, invalidArgs(i18n.M("server.agents.idRequired"))
	}
	if action != "" {
		if err := c.needs(ctx, action, col); err != nil {
			return nil, args, err
		}
	}
	return col, args, nil
}

func publishRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, access.Publish)
	if err != nil {
		return nil, err
	}
	rec, err := (&Query{c: c.c, collection: col.Name}).Publish(ctx, args.ID, store.PublishOptions{Expect: args.Version})
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": c.output(col, rec, "")}, nil
}

func unpublishRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, access.Publish)
	if err != nil {
		return nil, err
	}
	rec, err := (&Query{c: c.c, collection: col.Name}).Unpublish(ctx, args.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": c.output(col, rec, "")}, nil
}

func scheduleRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, access.Publish)
	if err != nil {
		return nil, err
	}
	q := &Query{c: c.c, collection: col.Name}
	switch args.Cancel {
	case "":
	case "publish", "unpublish", "both":
		action := store.ScheduleAction(args.Cancel)
		if args.Cancel == "both" {
			action = ""
		}
		if err := q.CancelSchedule(ctx, args.ID, action); err != nil {
			return nil, err
		}
		return map[string]any{"cancelled": args.Cancel}, nil
	default:
		return nil, invalidArgs(i18n.M("server.agents.cancel"))
	}
	in := store.ScheduleInput{Expect: args.Version}
	for _, v := range []struct {
		text string
		into **time.Time
	}{{args.PublishAt, &in.PublishAt}, {args.UnpublishAt, &in.UnpublishAt}} {
		if v.text == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, v.text)
		if err != nil {
			return nil, invalidArgs(i18n.M("server.agents.at"))
		}
		*v.into = &at
	}
	if in.PublishAt == nil && in.UnpublishAt == nil {
		return nil, invalidArgs(i18n.M("server.agents.scheduleWhen"))
	}
	list, err := q.Schedule(ctx, args.ID, in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"schedules": list}, nil
}

func deleteRecord(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, access.Delete)
	if err != nil {
		return nil, err
	}
	if err := (&Query{c: c.c, collection: col.Name}).Delete(ctx, args.ID); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": args.ID, "restore": "list_versions shows its history; a person can restore it from there."}, nil
}

func listVersions(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, "")
	if err != nil {
		return nil, err
	}
	versions, err := c.g.store.History(ctx, c.p(), col.Name, args.ID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, v := range versions {
		ids = append(ids, v.ChangesetID)
	}
	sets, err := audit.Changesets(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(versions))
	for _, v := range versions {
		entry := map[string]any{
			"version": v.Number, "op": v.Op, "by": map[string]any{"kind": v.ActorKind, "name": v.ActorName},
			"at": v.CreatedAt.UTC().Format(time.RFC3339), "changed": hideChanged(col, v, c.p()),
		}
		if cs, ok := sets[v.ChangesetID]; ok {
			entry["via"] = cs.Via
			if cs.Client != "" {
				entry["client"] = cs.Client
			}
		}
		out = append(out, entry)
	}
	return map[string]any{"data": out}, nil
}

// hideChanged leaves private fields out of a version's changed fields when
// the token does not see them.
func hideChanged(col *schema.Collection, v version.Version, p access.Principal) []string {
	if !p.Scopes.HidesPrivate(col.Name) {
		return v.Changed
	}
	return slices.DeleteFunc(slices.Clone(v.Changed), func(name string) bool {
		f := col.Field(name)
		return f != nil && f.Private
	})
}

func restoreVersion(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, access.Update)
	if err != nil {
		return nil, err
	}
	if args.Version < 1 {
		return nil, invalidArgs(i18n.M("server.agents.versionRequired"))
	}
	if err := c.mayWrite(ctx, col, nil); err != nil {
		return nil, err
	}
	q := &Query{c: c.c, collection: col.Name}
	if err := q.c.canWrite(); err != nil {
		return nil, err
	}
	restored, err := c.g.store.RestoreVersion(q.c.origin(ctx), q.c.p, col.Name, args.ID, args.Version)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"data": c.output(col, restored.Record, "")}
	if len(restored.Message) > 0 {
		// Fields the role may not change keep their values (ADR 0043).
		var notes []string
		for _, m := range restored.Message {
			notes = append(notes, i18n.English(m))
		}
		out["not_restored"] = notes
	}
	return out, nil
}

func usedBy(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	col, args, err := c.record(ctx, raw, "")
	if err != nil {
		return nil, err
	}
	limit := args.Limit
	if limit <= 0 || limit > agentMaxList {
		limit = 20
	}
	used, err := c.g.store.UsedBy(ctx, c.p(), col.Name, args.ID, limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": used.Records, "total": used.Total}, nil
}

// --- Media --------------------------------------------------------------------

func listMedia(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		Search     string `json:"search"`
		Type       string `json:"type"`
		MissingAlt bool   `json:"missing_alt"`
		Locale     string `json:"locale"`
		Limit      int    `json:"limit"`
		Offset     int    `json:"offset"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	c.param = access.Media
	limit := args.Limit
	if limit <= 0 || limit > agentMaxList {
		limit = 20
	}
	q := store.MediaQuery{Search: args.Search, Type: args.Type, Limit: limit, Offset: max(args.Offset, 0), Locale: args.Locale}
	if !args.MissingAlt {
		page, err := c.g.store.ListMedia(ctx, c.p(), q)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": page.Items, "total": page.Total, "offset": page.Offset, "limit": page.Limit, "has_more": page.Offset+len(page.Items) < page.Total}, nil
	}
	// Images without alt text: read the library a page at a time and keep
	// those, so an agent can fill them in.
	if q.Type == "" {
		q.Type = "image/"
	}
	var items []store.Record
	skipped, scanned := 0, 0
	for from := 0; len(items) < limit && scanned < 5000; from += 100 {
		// A locale's own alt text, so an agent fills in each language.
		page, err := c.g.store.ListMedia(ctx, c.p(), store.MediaQuery{Search: q.Search, Type: q.Type, Limit: 100, Offset: from, Locale: q.Locale, NoFallback: q.Locale != ""})
		if err != nil {
			return nil, err
		}
		for _, r := range page.Items {
			if alt, _ := r["alt"].(string); strings.TrimSpace(alt) != "" {
				continue
			}
			if skipped < q.Offset {
				skipped++
				continue
			}
			if len(items) < limit {
				items = append(items, r)
			}
		}
		scanned += len(page.Items)
		if len(page.Items) < 100 {
			break
		}
	}
	return map[string]any{"data": items, "offset": q.Offset, "limit": limit}, nil
}

func getMedia(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		ID     string `json:"id"`
		Locale string `json:"locale"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	c.param = access.Media
	rec, err := c.g.store.GetMedia(ctx, c.p(), args.ID, store.ReadOptions{Locale: args.Locale})
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": rec}, nil
}

func uploadMedia(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args struct {
		Filename   string         `json:"filename"`
		Data       string         `json:"data"`
		Alt        *string        `json:"alt"`
		Caption    *string        `json:"caption"`
		Locale     string         `json:"locale"`
		FocalPoint map[string]any `json:"focal_point"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	c.param = access.Media
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(args.Data))
	if err != nil {
		if data, err = base64.RawStdEncoding.DecodeString(strings.TrimSpace(args.Data)); err != nil {
			return nil, invalidArgs(i18n.M("server.agents.base64"))
		}
	}
	if max := c.g.agents().MaxUpload; int64(len(data)) > max {
		return nil, invalidArgs(i18n.M("server.agents.uploadTooLarge", "size", formatBytes(max)))
	}
	mime := mimetype.Detect(data)
	contentType, _, _ := strings.Cut(mime.String(), ";")
	file := store.MediaFile{
		Name: strings.TrimSpace(args.Filename), ContentType: contentType, Extension: strings.TrimPrefix(mime.Extension(), "."), Size: int64(len(data)),
		Open: func() (io.ReadSeekCloser, error) { return nopCloser{bytes.NewReader(data)}, nil },
	}
	values := map[string]any{}
	if args.Alt != nil {
		values["alt"] = *args.Alt
	}
	if args.Caption != nil {
		values["caption"] = *args.Caption
	}
	if err := c.g.mediaTextsIn(args.Locale, values); err != nil {
		return nil, err
	}
	rec, err := c.c.Upload(ctx, file, values)
	if err != nil {
		return nil, err
	}
	if args.FocalPoint != nil {
		id, _ := rec["id"].(string)
		if rec, err = c.g.store.UpdateMedia(c.c.origin(ctx), c.p(), id, map[string]any{"focal_point": args.FocalPoint}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"data": rec}, nil
}

func updateMedia(ctx context.Context, c *agentCall, raw json.RawMessage) (any, error) {
	var args map[string]any
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	c.param = access.Media
	id, _ := args["id"].(string)
	if id == "" {
		return nil, invalidArgs(i18n.M("server.agents.idRequired"))
	}
	values := map[string]any{}
	locale, _ := args["locale"].(string)
	for k, v := range args {
		switch k {
		case "id", "locale":
		case "alt", "caption", "filename", "focal_point":
			values[k] = v
		default:
			return nil, invalidArgs(i18n.M("server.agents.arguments", "error", "unknown field \""+k+"\""))
		}
	}
	if err := c.g.mediaTextsIn(locale, values); err != nil {
		return nil, err
	}
	rec, err := c.g.store.UpdateMedia(c.c.origin(ctx), c.p(), id, values)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": rec}, nil
}

// formatBytes writes a size in MiB or KiB.
func formatBytes(n int64) string {
	if n >= 1<<20 {
		return strings.TrimSuffix(strings.TrimSuffix(trimFloat(float64(n)/(1<<20)), ".0"), ".") + " MiB"
	}
	return trimFloat(float64(n)/(1<<10)) + " KiB"
}

func trimFloat(f float64) string {
	b, _ := json.Marshal(float64(int(f*10)) / 10)
	return string(b)
}

// --- Values in and out ----------------------------------------------------------

// input turns an agent's values into the store's: rich text written as
// Markdown becomes a document, in top-level fields and in the items of
// groups and blocks. Pannier's JSON is passed on as it is.
func (c *agentCall) input(ctx context.Context, col *schema.Collection, values map[string]any) (map[string]any, error) {
	if values == nil {
		return nil, invalidArgs(i18n.M("server.agents.valuesRequired"))
	}
	out := make(map[string]any, len(values))
	var problems i18n.Problems
	for k, v := range values {
		f := col.Field(k)
		if f == nil {
			out[k] = v
			continue
		}
		conv, err := markdownIn(f, v, k)
		if err != nil {
			problems.Add(err.field, err.msg)
			continue
		}
		out[k] = conv
	}
	if len(problems) > 0 {
		return nil, store.NewInvalidError(problems)
	}
	_ = ctx
	return out, nil
}

type fieldProblem struct {
	field string
	msg   i18n.Message
}

// markdownIn converts the Markdown in v, a value of f at path.
func markdownIn(f *schema.Field, v any, path string) (any, *fieldProblem) {
	switch f.Kind {
	case schema.KindRichText:
		text, ok := v.(string)
		if !ok {
			return v, nil
		}
		var image func(src string) (string, error)
		if f.Images {
			image = func(src string) (string, error) {
				id := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(src), "media:"))
				if len(id) != 36 {
					return "", &richtext.Error{Message: "an image's address must be media:<id>, the ID of a media library item"}
				}
				return id, nil
			}
		}
		doc, err := richtext.FromMarkdown(text, image)
		if err != nil {
			return nil, &fieldProblem{path, i18n.M("server.agents.markdown", "error", err.Error())}
		}
		if doc == nil {
			return nil, nil
		}
		return doc, nil
	case schema.KindGroup, schema.KindBlocks:
		items, ok := v.([]any)
		if !ok {
			return v, nil
		}
		out := make([]any, len(items))
		for i, it := range items {
			item, ok := it.(map[string]any)
			if !ok {
				out[i] = it
				continue
			}
			subs := f.Fields
			if f.Kind == schema.KindBlocks {
				subs = nil
				name, _ := item[schema.TypeField].(string)
				for _, b := range f.Blocks {
					if b.Name == name {
						subs = b.Fields
					}
				}
			}
			conv := make(map[string]any, len(item))
			for k, sv := range item {
				sf := fieldIn(subs, k)
				if sf == nil {
					conv[k] = sv
					continue
				}
				cv, p := markdownIn(sf, sv, path+"."+itoa(i)+"."+k)
				if p != nil {
					return nil, p
				}
				conv[k] = cv
			}
			out[i] = conv
		}
		return out, nil
	}
	return v, nil
}

func fieldIn(fields []*schema.Field, name string) *schema.Field {
	for _, f := range fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

// output is a record as the agent reads it: private fields left out unless
// the token was given them, here as in every read (the store hides them
// from reads already; this covers what writes return), and rich text as
// Markdown when format asks.
func (c *agentCall) output(col *schema.Collection, rec store.Record, format string) map[string]any {
	reg := c.g.Registry()
	var walk func(col *schema.Collection, rec map[string]any) map[string]any
	walk = func(col *schema.Collection, rec map[string]any) map[string]any {
		out := make(map[string]any, len(rec))
		hide := c.p().Scopes.HidesPrivate(col.Name)
		for k, v := range rec {
			f := col.Field(k)
			switch {
			case f == nil:
				out[k] = v
			case f.Private && hide:
				// left out
			case f.Kind == schema.KindRelation || f.Kind == schema.KindRelations:
				target := reg.Collection(f.Target)
				switch e := v.(type) {
				case map[string]any:
					if target != nil {
						v = walk(target, e)
					}
				case []any:
					list := make([]any, len(e))
					for i, it := range e {
						if m, ok := it.(map[string]any); ok && target != nil {
							list[i] = walk(target, m)
						} else {
							list[i] = it
						}
					}
					v = list
				case []map[string]any:
					list := make([]any, len(e))
					for i, m := range e {
						if target != nil {
							list[i] = walk(target, m)
						} else {
							list[i] = m
						}
					}
					v = list
				}
				out[k] = v
			default:
				if format == "markdown" {
					v = markdownOut(f, v)
				}
				out[k] = v
			}
		}
		return out
	}
	return walk(col, rec)
}

// markdownOut writes the rich text in v, a value of f, as Markdown.
func markdownOut(f *schema.Field, v any) any {
	switch f.Kind {
	case schema.KindRichText:
		if v == nil {
			return nil
		}
		if m, ok := v.(map[string]any); ok {
			// A localized read of every locale holds a value per locale.
			if _, isDoc := m["type"]; !isDoc {
				out := map[string]any{}
				for code, lv := range m {
					out[code] = markdownOut(f, lv)
				}
				return out
			}
		}
		doc, err := richtext.Decode(v)
		if err != nil || doc == nil {
			return v
		}
		return richtext.Markdown(doc)
	case schema.KindGroup, schema.KindBlocks:
		items, ok := v.([]any)
		if !ok {
			return v
		}
		out := make([]any, len(items))
		for i, it := range items {
			item, ok := it.(map[string]any)
			if !ok {
				out[i] = it
				continue
			}
			subs := f.Fields
			if f.Kind == schema.KindBlocks {
				name, _ := item[schema.TypeField].(string)
				subs = nil
				for _, b := range f.Blocks {
					if b.Name == name {
						subs = b.Fields
					}
				}
			}
			conv := make(map[string]any, len(item))
			for k, sv := range item {
				if sf := fieldIn(subs, k); sf != nil {
					sv = markdownOut(sf, sv)
				}
				conv[k] = sv
			}
			out[i] = conv
		}
		return out
	}
	return v
}

// pattern writes a route as the application wrote it, such as
// "/blog/{slug}", or says the application computes it.
func (r *route) pattern() string {
	if r.fn != nil {
		return "computed by the application"
	}
	var b strings.Builder
	for _, part := range r.parts {
		if slices.Contains(r.names, part) {
			b.WriteString("{" + part + "}")
		} else {
			b.WriteString(part)
		}
	}
	return b.String()
}
