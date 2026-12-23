package api

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Records are Go maps, and encoding/json writes a map's keys in
// alphabetical order. The API wants them in a fixed, meaningful order, so a
// record is wrapped in an object that writes its keys the way the schema
// declares them:
//
//  1. the system keys: id, _version, the timestamps and authors, then the
//     keys that drafts add (_status, _published_version, _published_at,
//     _first_published_at, _schedule) and locales add (_locale, _locales,
//     _fallback), and a routed record's _url;
//  2. the collection's fields, in declared order;
//  3. any other key, alphabetically.
//
// Inside a group or blocks field an item has _key and _type first, then the
// sub-fields in declared order. An expanded relation or media item is a
// record of its own collection and follows that collection's order. Values
// are encoded by encoding/json as before, so only the order changes.

// systemKeys lead every record of a collection.
var systemKeys = append(slices.Clone(schema.SystemFields),
	store.StatusKey, store.PublishedVersionKey, store.PublishedAtKey, store.FirstPublishedAtKey, store.ScheduleKey,
	store.LocaleKey, store.LocalesKey, store.FallbackKey, schema.URLKey,
)

// mediaKeys lead a media item. An expanded item holds some of them.
var mediaKeys = []string{
	"id", schema.VersionKey, "filename", "mime_type", "size", "width", "height", "alt", "caption", "focal_point", "folder", "url",
	"variants", schema.CreatedAtKey, schema.UpdatedAtKey, schema.CreatedByKey, schema.UpdatedByKey,
}

// folderKeys lead a folder of the media library (ADR 0044).
var folderKeys = []string{
	"id", schema.VersionKey, "name", "parent", "path",
	schema.CreatedAtKey, schema.UpdatedAtKey, schema.CreatedByKey, schema.UpdatedByKey,
}

// OrderedFolder returns a folder of the media library as a value that
// encodes to JSON with its keys in order.
func OrderedFolder(rec map[string]any) json.Marshaler {
	return object{m: rec, lead: folderKeys}
}

// itemKeys lead an item of a group or blocks field.
var itemKeys = []string{schema.KeyField, schema.TypeField}

// object writes m with the keys of lead first, then those of fields, then
// the rest sorted. A key that m lacks is skipped.
type object struct {
	reg    *schema.Registry
	m      map[string]any
	lead   []string
	fields []*schema.Field
}

// OrderedRecord returns rec, a record of c, as a value that encodes to JSON
// with its keys in order. A nil c is a media item.
func OrderedRecord(reg *schema.Registry, c *schema.Collection, rec map[string]any) json.Marshaler {
	if c == nil {
		return object{reg: reg, m: rec, lead: mediaKeys}
	}
	return object{reg: reg, m: rec, lead: systemKeys, fields: c.Fields}
}

func (o object) MarshalJSON() ([]byte, error) {
	if o.m == nil {
		return []byte("null"), nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	written := map[string]bool{}
	write := func(key string, f *schema.Field) error {
		v, ok := o.m[key]
		if !ok || written[key] {
			return nil
		}
		written[key] = true
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		buf.Write(k)
		buf.WriteByte(':')
		data, err := o.value(f, v)
		buf.Write(data)
		return err
	}
	for _, key := range o.lead {
		if err := write(key, nil); err != nil {
			return nil, err
		}
	}
	for _, f := range o.fields {
		if err := write(f.Name, f); err != nil {
			return nil, err
		}
	}
	var rest []string
	for key := range o.m {
		if !written[key] {
			rest = append(rest, key)
		}
	}
	slices.Sort(rest)
	for _, key := range rest {
		if err := write(key, nil); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// value encodes v, the value of field f (nil for a system or unknown key).
func (o object) value(f *schema.Field, v any) ([]byte, error) {
	if f == nil {
		return json.Marshal(v)
	}
	if values, ok := v.(store.ByLocale); ok {
		return o.byLocale(f, values)
	}
	switch f.Kind {
	case schema.KindRelation, schema.KindMedia:
		// Expanded, the value is the record it points to.
		return json.Marshal(o.target(f, v))
	case schema.KindRelations:
		// IDs, or the records they expand to.
		switch list := v.(type) {
		case []any:
			out := make([]any, len(list))
			for i, e := range list {
				out[i] = o.target(f, e)
			}
			return json.Marshal(out)
		case []map[string]any:
			out := make([]any, len(list))
			for i, e := range list {
				out[i] = o.target(f, e)
			}
			return json.Marshal(out)
		}
		return json.Marshal(v)
	case schema.KindGroup, schema.KindBlocks:
		items, ok := v.([]map[string]any)
		if !ok {
			return json.Marshal(v)
		}
		out := make([]any, len(items))
		for i, item := range items {
			fields, known := f.ItemFieldsOf(item)
			if !known {
				out[i] = item
				continue
			}
			out[i] = object{reg: o.reg, m: item, lead: itemKeys, fields: fields}
		}
		return json.Marshal(out)
	}
	return json.Marshal(v)
}

// byLocale encodes a localized field's values by locale (?locale=*), with
// the locales in the order they are configured.
func (o object) byLocale(f *schema.Field, values store.ByLocale) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	codes := o.reg.LocaleCodes()
	for code := range values {
		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	for _, code := range codes {
		v, ok := values[code]
		if !ok {
			continue
		}
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(code)
		buf.Write(k)
		buf.WriteByte(':')
		data, err := o.value(f, v)
		if err != nil {
			return nil, err
		}
		buf.Write(data)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// target returns v, the value of a relation or media field, ordered when it
// is an expanded record.
func (o object) target(f *schema.Field, v any) any {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return v
	}
	if f.Kind == schema.KindMedia {
		return OrderedRecord(o.reg, nil, m)
	}
	if c := o.reg.Collection(f.Target); c != nil {
		return OrderedRecord(o.reg, c, m)
	}
	return v
}

// page is store.Page with ordered records.
type page struct {
	Items  []any `json:"data"`
	Total  int   `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}

// orderedPage returns p with each record ordered by c (nil for media).
func orderedPage(reg *schema.Registry, c *schema.Collection, p store.Page) page {
	out := page{Total: p.Total, Limit: p.Limit, Offset: p.Offset}
	if p.Items != nil {
		out.Items = make([]any, len(p.Items))
		for i, rec := range p.Items {
			out.Items[i] = OrderedRecord(reg, c, rec)
		}
	}
	return out
}

// orderedVersion encodes a version with the keys version.Version has, in
// the same order, and its snapshot ordered by c (nil for media).
type orderedVersion struct {
	reg *schema.Registry
	c   *schema.Collection
	v   version.Version
}

type pair struct {
	key string
	val any
}

func (o orderedVersion) MarshalJSON() ([]byte, error) {
	v := o.v
	pairs := []pair{
		{"id", v.ID}, {"subject", v.Subject}, {"subject_id", v.SubjectID},
		{"number", v.Number}, {"op", v.Op}, {"actor_kind", v.ActorKind},
	}
	if v.ActorID != "" {
		pairs = append(pairs, pair{"actor_id", v.ActorID})
	}
	snapshot := any(v.Snapshot)
	if v.Snapshot != nil {
		snapshot = OrderedRecord(o.reg, o.c, v.Snapshot)
	}
	pairs = append(pairs,
		pair{"actor_name", v.ActorName}, pair{"changeset_id", v.ChangesetID}, pair{"changed", v.Changed},
		pair{"snapshot", snapshot})
	if !v.Cause.IsZero() {
		// Why it was saved (ADR 0052), only when more than an edit.
		pairs = append(pairs, pair{"cause", v.Cause})
	}
	pairs = append(pairs, pair{"created_at", v.CreatedAt})
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range pairs {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(p.key)
		buf.Write(k)
		buf.WriteByte(':')
		data, err := json.Marshal(p.val)
		if err != nil {
			return nil, err
		}
		buf.Write(data)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// orderedVersions wraps each version for the {"data": [...]} envelope.
func orderedVersions(reg *schema.Registry, c *schema.Collection, list []version.Version) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = orderedVersion{reg: reg, c: c, v: v}
	}
	return out
}
