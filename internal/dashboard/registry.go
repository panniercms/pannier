// Package dashboard keeps the admin's home dashboard (ADR 0047): the
// registry of widgets, the layout a person arranges for themselves, the
// site's default layout, and the checks a layout passes before it is
// saved.
//
// A layout is a list of placed widgets, each with a size and settings,
// kept as JSON with a version number so a later format can migrate it.
// Reading a layout drops what the reader may not see and what Pannier no
// longer knows, so a widget never shows to someone who lost the right to
// see it, and a removed widget never breaks a page.
//
// It does not import the HTTP layer: the admin (internal/adminui) registers
// the built-in widgets, with the functions that load their data, and calls
// Save and Resolve.
package dashboard

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
)

// Size is how wide a widget is in the dashboard's grid.
type Size string

// The sizes. On a wide screen the grid has twelve columns: a small widget
// takes four (a third), a medium one six (a half), a wide one eight (two
// thirds) and a full one all twelve. Narrower, the grid has two columns,
// and small and medium take one, wide and full both; on a phone every
// widget takes the whole width.
const (
	Small  Size = "small"
	Medium Size = "medium"
	Wide   Size = "wide"
	Full   Size = "full"
)

// Sizes lists every size, narrowest first.
var Sizes = []Size{Small, Medium, Wide, Full}

// SettingKind is what a widget's setting holds.
type SettingKind string

// The kinds of setting.
const (
	// Choice is one of the setting's Options, such as a collection.
	Choice SettingKind = "choice"
	// Number is a whole number from Min to Max.
	Number SettingKind = "number"
	// Text is plain text of at most MaxLength characters, with line
	// breaks when Multiline. It is never read as HTML.
	Text SettingKind = "text"
	// Link is an address of at most MaxLength characters: http, https,
	// or a path on the site that starts with "/".
	Link SettingKind = "link"
)

// Option is one choice of a Choice setting.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Setting is one setting of a widget, set per placed widget.
type Setting struct {
	// Name is its key in a placement's settings.
	Name string
	// Label is what the setting form calls it.
	Label i18n.Message
	Kind  SettingKind
	// Required settings must be set; others may be left empty.
	Required bool
	// Default is the value of a setting left empty: a string, or an int
	// for a Number.
	Default any
	// Min and Max bound a Number.
	Min, Max int
	// MaxLength bounds a Text or a Link, in characters.
	MaxLength int
	// Multiline lets a Text hold line breaks.
	Multiline bool
	// Options are the choices of a Choice setting that p may pick, with
	// their labels in the reader's language through label.
	Options func(ctx context.Context, p access.Principal, label func(i18n.Message) string) []Option
}

// Settings are a placed widget's settings, by name: strings, and ints for
// numbers.
type Settings map[string]any

// String returns a setting as text, "" when it is not set.
func (s Settings) String(name string) string {
	v, _ := s[name].(string)
	return v
}

// Int returns a number setting, 0 when it is not set.
func (s Settings) Int(name string) int {
	switch v := s[name].(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}

// Widget is a kind of widget that can be placed on a dashboard.
type Widget struct {
	// ID names the widget in layouts: lowercase letters, digits and dashes.
	// A widget registered by an application (ADR 0047, phase 2) has a
	// prefix and a dot, such as "shop.orders", so it never clashes with
	// one of Pannier's.
	ID string
	// Title and Description are what the gallery shows.
	Title       i18n.Message
	Description i18n.Message
	// Sizes are the sizes it may take; Size, one of them, is the one it
	// takes when added.
	Sizes []Size
	Size  Size
	// Multiple lets a layout hold the widget more than once, each with its
	// own settings, such as "Latest in a collection".
	Multiple bool
	// Settings are set per placed widget.
	Settings []Setting
	// Allowed reports whether p may see the widget with settings s. A
	// widget someone may not see is neither shown nor offered. Nil allows
	// everyone signed in.
	Allowed func(ctx context.Context, p access.Principal, s Settings) bool
	// Load returns the data the admin shows in the widget, for p. An error
	// shows in the widget's card alone; the rest of the page loads.
	Load func(ctx context.Context, p access.Principal, s Settings) (any, error)
}

// allows reports whether p may see w with settings s.
func (w Widget) allows(ctx context.Context, p access.Principal, s Settings) bool {
	return w.Allowed == nil || w.Allowed(ctx, p, s)
}

// Offered reports whether the gallery offers w to p: whether p may see it
// with its default settings, or, for a widget with a choice to make, with
// any of its choices.
func (w Widget) Offered(ctx context.Context, p access.Principal) bool {
	if w.allows(ctx, p, w.defaults()) {
		return true
	}
	for _, s := range w.Settings {
		if s.Kind != Choice || s.Options == nil {
			continue
		}
		for _, o := range s.Options(ctx, p, i18n.English) {
			settings := w.defaults()
			settings[s.Name] = o.Value
			if w.allows(ctx, p, settings) {
				return true
			}
		}
	}
	return false
}

// defaults are w's settings with every default filled in.
func (w Widget) defaults() Settings {
	out := Settings{}
	for _, s := range w.Settings {
		if s.Default != nil {
			out[s.Name] = s.Default
		}
	}
	return out
}

// Registry holds the widgets a dashboard may place, and the layout people
// start from when neither they nor an administrator arranged one.
type Registry struct {
	widgets []Widget
	byID    map[string]int
	// Default is the built-in layout.
	Default Layout
}

var widgetID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,38}(\.[a-z][a-z0-9-]{0,38})?$`)

// Register adds w. It fails on an ID that is malformed or taken, and on
// sizes that are empty or unknown.
func (r *Registry) Register(w Widget) error {
	if !widgetID.MatchString(w.ID) {
		return fmt.Errorf("dashboard: widget ID %q must be lowercase letters, digits and dashes", w.ID)
	}
	if _, taken := r.byID[w.ID]; taken {
		return fmt.Errorf("dashboard: widget %q is registered twice", w.ID)
	}
	if len(w.Sizes) == 0 || !slices.Contains(w.Sizes, w.Size) {
		return fmt.Errorf("dashboard: widget %q must list its sizes, its default among them", w.ID)
	}
	for _, s := range w.Sizes {
		if !slices.Contains(Sizes, s) {
			return fmt.Errorf("dashboard: widget %q has an unknown size %q", w.ID, s)
		}
	}
	if w.Load == nil {
		return fmt.Errorf("dashboard: widget %q has no Load", w.ID)
	}
	if r.byID == nil {
		r.byID = map[string]int{}
	}
	r.byID[w.ID] = len(r.widgets)
	r.widgets = append(r.widgets, w)
	return nil
}

// MustRegister is Register that panics, for the built-in widgets.
func (r *Registry) MustRegister(w Widget) {
	if err := r.Register(w); err != nil {
		panic(err)
	}
}

// Widget returns the widget with id.
func (r *Registry) Widget(id string) (Widget, bool) {
	i, ok := r.byID[id]
	if !ok {
		return Widget{}, false
	}
	return r.widgets[i], true
}

// Widgets returns every widget, in the order they were registered.
func (r *Registry) Widgets() []Widget { return slices.Clone(r.widgets) }
