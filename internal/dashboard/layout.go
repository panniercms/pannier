package dashboard

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
)

// Version is the version of the layout format this Pannier writes. A
// layout of an older version is migrated when it is read; one of a newer
// version, from a Pannier that was rolled back, is not understood and the
// default shows in its place.
const Version = 1

// MaxWidgets is how many widgets a layout may hold.
const MaxWidgets = 24

// Layout is a dashboard: its widgets in reading order.
type Layout struct {
	Version int         `json:"version"`
	Widgets []Placement `json:"widgets"`
}

// Placement is one widget on a dashboard.
type Placement struct {
	// ID tells this placement apart from others of the same widget:
	// lowercase letters, digits and dashes, unique in the layout.
	ID string `json:"id"`
	// Widget is the widget's ID in the registry.
	Widget   string   `json:"widget"`
	Size     Size     `json:"size"`
	Settings Settings `json:"settings,omitempty"`
}

var placementID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Check returns what is wrong with l, as p would save it: an unknown
// version, too many widgets, a widget that is unknown or that p may not
// see, a size the widget does not take, a widget placed twice that may be
// placed once, and settings that are missing or out of range. It also
// normalises the settings in place: defaults filled in, numbers as ints.
func (r *Registry) Check(ctx context.Context, p access.Principal, l *Layout) i18n.Problems {
	var problems i18n.Problems
	if l.Version != Version {
		problems.Add("version", i18n.M("server.dashboard.version", "version", Version))
		return problems
	}
	if len(l.Widgets) > MaxWidgets {
		problems.Add("widgets", i18n.M("server.dashboard.tooMany", "count", MaxWidgets))
		return problems
	}
	ids := map[string]bool{}
	placed := map[string]bool{}
	for i := range l.Widgets {
		w := &l.Widgets[i]
		field := fmt.Sprintf("widgets.%d", i)
		if !placementID.MatchString(w.ID) || ids[w.ID] {
			problems.Add(field+".id", i18n.M("server.dashboard.badID"))
			continue
		}
		ids[w.ID] = true
		def, ok := r.Widget(w.Widget)
		if !ok {
			problems.Add(field+".widget", i18n.M("server.dashboard.unknownWidget", "widget", w.Widget))
			continue
		}
		if !def.Multiple && placed[def.ID] {
			problems.Add(field+".widget", i18n.M("server.dashboard.once", "widget", def.Title))
			continue
		}
		placed[def.ID] = true
		if !containsSize(def.Sizes, w.Size) {
			problems.Add(field+".size", i18n.M("server.dashboard.size", "widget", def.Title))
			continue
		}
		settings, bad := checkSettings(ctx, p, def, w.Settings)
		if len(bad) > 0 {
			for _, b := range bad {
				problems.Add(field+".settings."+b.Field, b.Message)
			}
			continue
		}
		w.Settings = settings
		if !def.allows(ctx, p, settings) {
			// As if it did not exist: what someone may not see is never
			// named to them.
			problems.Add(field+".widget", i18n.M("server.dashboard.unknownWidget", "widget", w.Widget))
		}
	}
	return problems
}

func containsSize(sizes []Size, s Size) bool {
	for _, x := range sizes {
		if x == s {
			return true
		}
	}
	return false
}

// checkSettings returns w's settings from in, normalised, or what is wrong
// with them. Settings w does not have are dropped.
func checkSettings(ctx context.Context, p access.Principal, w Widget, in Settings) (Settings, i18n.Problems) {
	out := Settings{}
	var problems i18n.Problems
	for _, s := range w.Settings {
		raw, set := in[s.Name]
		if !set || raw == nil || raw == "" {
			if s.Required && s.Default == nil {
				problems.Add(s.Name, i18n.M("server.dashboard.required", "setting", s.Label))
			} else if s.Default != nil {
				out[s.Name] = s.Default
			}
			continue
		}
		switch s.Kind {
		case Number:
			n, ok := whole(raw)
			if !ok || n < s.Min || n > s.Max {
				problems.Add(s.Name, i18n.M("server.dashboard.number", "setting", s.Label, "min", s.Min, "max", s.Max))
				continue
			}
			out[s.Name] = n
		case Choice:
			v, ok := raw.(string)
			if !ok || s.Options == nil || !hasOption(s.Options(ctx, p, i18n.English), v) {
				problems.Add(s.Name, i18n.M("server.dashboard.choice", "setting", s.Label))
				continue
			}
			out[s.Name] = v
		case Text, Link:
			v, ok := raw.(string)
			if !ok {
				problems.Add(s.Name, i18n.M("server.dashboard.text", "setting", s.Label))
				continue
			}
			v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
			if !s.Multiline {
				v = strings.Join(strings.Fields(v), " ")
			}
			if s.MaxLength > 0 && utf8.RuneCountInString(v) > s.MaxLength {
				problems.Add(s.Name, i18n.M("server.dashboard.tooLong", "setting", s.Label, "count", s.MaxLength))
				continue
			}
			if s.Kind == Link && v != "" && !SafeLink(v) {
				problems.Add(s.Name, i18n.M("server.dashboard.link", "setting", s.Label))
				continue
			}
			if v == "" {
				if s.Required {
					problems.Add(s.Name, i18n.M("server.dashboard.required", "setting", s.Label))
				}
				continue
			}
			out[s.Name] = v
		}
	}
	return out, problems
}

func whole(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		if n != math.Trunc(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return int(n), true
	}
	return 0, false
}

func hasOption(options []Option, v string) bool {
	for _, o := range options {
		if o.Value == v {
			return true
		}
	}
	return false
}

// SafeLink reports whether v is an http or https address, or a path on
// the site: never javascript: or data:.
func SafeLink(v string) bool {
	if strings.HasPrefix(v, "/") {
		return !strings.HasPrefix(v, "//") && !strings.ContainsAny(v, " \\")
	}
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// Resolve is l as p sees it: the placements of widgets Pannier no longer
// knows, that p may not see, or whose settings are no longer valid are
// dropped, a size the widget no longer takes becomes its default, and a
// widget placed more often than it may be is kept once. Nothing is written:
// the stored layout keeps the dropped placements until its owner saves.
func (r *Registry) Resolve(ctx context.Context, p access.Principal, l Layout) Layout {
	out := Layout{Version: Version, Widgets: []Placement{}}
	ids := map[string]bool{}
	placed := map[string]bool{}
	for _, w := range l.Widgets {
		if len(out.Widgets) == MaxWidgets {
			break
		}
		def, ok := r.Widget(w.Widget)
		if !ok || ids[w.ID] || !placementID.MatchString(w.ID) || (!def.Multiple && placed[def.ID]) {
			continue
		}
		if !containsSize(def.Sizes, w.Size) {
			w.Size = def.Size
		}
		settings, bad := checkSettings(ctx, p, def, w.Settings)
		if len(bad) > 0 || !def.allows(ctx, p, settings) {
			continue
		}
		w.Settings = settings
		ids[w.ID], placed[def.ID] = true, true
		out.Widgets = append(out.Widgets, w)
	}
	return out
}

// migrate brings a stored layout to Version. There is one version so far;
// a later one adds its step here (ADR 0047). ok is false for a version
// this Pannier does not know.
func migrate(l Layout) (Layout, bool) {
	switch l.Version {
	case Version:
		return l, true
	}
	return Layout{}, false
}
