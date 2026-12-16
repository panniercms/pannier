package pannier

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/dashboard"
	"github.com/panniercms/pannier/schema"
)

// Widgets an application puts on the admin's Home dashboard (ADR 0047,
// phase 2). A widget is registered in Config.Widgets with Go: who may see
// it, and a function the server runs for each reader to load its data. It
// ships no JavaScript: Load returns one of a few views the admin already
// draws (WidgetFigures, WidgetList, WidgetLinks, WidgetText), so a widget
// can never run code in the admin or show HTML. See docs/dashboard.md.
//
//	pannier.Config{
//		Widgets: []pannier.Widget{{
//			ID:          "shop.orders",
//			Title:       "Orders today",
//			Description: "Orders placed since midnight.",
//			Sizes:       []pannier.WidgetSize{pannier.WidgetSmall, pannier.WidgetMedium},
//			Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
//				return c.Can(ctx, access.Read, "orders")
//			},
//			Load: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) (pannier.WidgetView, error) {
//				page, err := c.Collection("orders").Where("placed_at", pannier.Gte, midnight).Limit(1).List(ctx)
//				if err != nil {
//					return nil, err
//				}
//				return pannier.WidgetFigures{{Label: "Orders", Value: page.Total}}, nil
//			},
//		}},
//	}

// Widget is a dashboard widget an application registers in Config.Widgets.
type Widget struct {
	// ID names the widget in saved layouts: a prefix of the application's
	// and a dot, then lowercase letters, digits and dashes, such as
	// "shop.orders". The dot keeps it apart from Pannier's own widgets.
	// Changing it drops the widget from the layouts that hold it.
	ID string
	// Title and Description are what the gallery shows, in English. The
	// application's translation files (Config.AdminTranslations) give them
	// in other languages under "_widget.<ID>.title" and
	// "_widget.<ID>.description"; pannier:translations writes the keys.
	Title       string
	Description string
	// Sizes are the sizes the widget takes; Size, one of them, is the one
	// it takes when added, the first of Sizes when empty.
	Sizes []WidgetSize
	Size  WidgetSize
	// Multiple lets a layout hold the widget more than once, each with
	// its own settings.
	Multiple bool
	// Settings are set per placed widget, in the widget's settings form.
	Settings []WidgetSetting
	// Allowed reports whether the reader may see the widget with these
	// settings; c is the content as the reader sees it. A widget someone
	// may not see is neither shown nor offered, and a default layout that
	// holds it leaves it out for them. Nil allows everyone signed in.
	Allowed func(ctx context.Context, c *Content, s WidgetSettings) bool
	// Load returns what the widget shows, for the reader: c is the content
	// as they see it, so a widget never shows more than they may read.
	// It runs on the server for each page that holds the widget. An error
	// or a panic is reported and shows in this widget's card alone; the
	// rest of the page loads. ctx carries the reader's language
	// (i18n.LanguageOf), for labels written at run time.
	Load func(ctx context.Context, c *Content, s WidgetSettings) (WidgetView, error)
}

// WidgetSize is how wide a widget is in the dashboard's grid: on a wide
// screen small takes a third, medium half, wide two thirds and full the
// whole row; a tablet has two columns and a phone one.
type WidgetSize string

// The sizes of a widget.
const (
	WidgetSmall  WidgetSize = "small"
	WidgetMedium WidgetSize = "medium"
	WidgetWide   WidgetSize = "wide"
	WidgetFull   WidgetSize = "full"
)

// WidgetSettingKind is what a widget's setting holds.
type WidgetSettingKind string

// The kinds of setting, as Pannier's own widgets have them.
const (
	// SettingChoice is one of the setting's Options.
	SettingChoice WidgetSettingKind = "choice"
	// SettingNumber is a whole number from Min to Max.
	SettingNumber WidgetSettingKind = "number"
	// SettingText is plain text of at most MaxLength characters, with
	// line breaks when Multiline.
	SettingText WidgetSettingKind = "text"
	// SettingLink is an http or https address, or a path on the site.
	SettingLink WidgetSettingKind = "link"
)

// WidgetSetting is one setting of a widget.
type WidgetSetting struct {
	// Name is its key in WidgetSettings: lowercase letters, digits and
	// underscores.
	Name string
	// Label is what the settings form calls it, in English; translated
	// under "_widget.<ID>.setting.<Name>".
	Label    string
	Kind     WidgetSettingKind
	Required bool
	// Default is the value of a setting left empty: a string, or an int
	// for a number.
	Default any
	// Min and Max bound a number.
	Min, Max int
	// MaxLength bounds a text or a link, in characters.
	MaxLength int
	// Multiline lets a text hold line breaks.
	Multiline bool
	// Options are the choices of a SettingChoice. Each label is
	// translated under "_widget.<ID>.setting.<Name>.option.<Value>".
	Options []WidgetOption
}

// WidgetOption is one choice of a SettingChoice.
type WidgetOption struct {
	Value string
	Label string
}

// WidgetSettings are a placed widget's settings, by name, checked against
// the widget's Settings: strings, and ints for numbers.
type WidgetSettings map[string]any

// String returns a setting as text, "" when it is not set.
func (s WidgetSettings) String(name string) string { return dashboard.Settings(s).String(name) }

// Int returns a number setting, 0 when it is not set.
func (s WidgetSettings) Int(name string) int { return dashboard.Settings(s).Int(name) }

// WidgetView is what a widget shows: WidgetFigures, WidgetList,
// WidgetLinks or WidgetText. The admin draws each with Pannier's own
// components; text is always shown as plain text, never as HTML.
type WidgetView interface {
	view() (map[string]any, error)
}

// Limits of the views, so a widget stays a card: more is an error, shown
// in the widget's card.
const (
	maxWidgetFigures = 12
	maxWidgetItems   = 50
	maxWidgetLinks   = 24
	maxWidgetText    = 5000
)

// WidgetFigure is one labelled figure, such as "Orders: 12".
type WidgetFigure struct {
	Label string
	// Value is a number, formatted in the reader's language, or a string
	// shown as it is ("€1,204").
	Value any
	// Note is a short line under the figure, such as "since midnight".
	Note string
	// Link, when set, makes the figure a link: http, https or a path on
	// the site.
	Link string
}

// WidgetFigures are a few labelled figures side by side, like the media
// library's card. One to twelve.
type WidgetFigures []WidgetFigure

func (v WidgetFigures) view() (map[string]any, error) {
	if len(v) == 0 || len(v) > maxWidgetFigures {
		return nil, fmt.Errorf("WidgetFigures holds %d figures; give 1 to %d", len(v), maxWidgetFigures)
	}
	out := make([]map[string]any, len(v))
	for i, f := range v {
		if strings.TrimSpace(f.Label) == "" {
			return nil, fmt.Errorf("figure %d has no Label", i)
		}
		value, err := figureValue(f.Value)
		if err != nil {
			return nil, fmt.Errorf("figure %q: %w", f.Label, err)
		}
		if err := checkLink(f.Link); err != nil {
			return nil, fmt.Errorf("figure %q: %w", f.Label, err)
		}
		out[i] = map[string]any{"label": f.Label, "value": value, "note": f.Note, "link": f.Link}
	}
	return map[string]any{"view": "figures", "figures": out}, nil
}

// figureValue is v as JSON sends it: a number or a string.
func figureValue(v any) (any, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case nil:
		return nil, errors.New("its Value is not set")
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint(), nil
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.New("its Value is not a finite number")
		}
		return f, nil
	}
	return nil, fmt.Errorf("its Value is a %T; give a number or a string", v)
}

// WidgetItem is one row of a WidgetList.
type WidgetItem struct {
	Title string
	// Meta is a short line under the title, such as who and when.
	Meta string
	// Link, when set, makes the row a link: http, https or a path on the
	// site, such as a record's page in the admin.
	Link string
}

// WidgetList is rows with a title, a line under it and a link, like
// "Latest in a collection". At most fifty.
type WidgetList struct {
	Items []WidgetItem
	// Empty is said when there are no items; "Nothing yet." when empty.
	Empty string
	// More and MoreLink, when both are set, are a link at the top of the
	// card, such as "All orders".
	More     string
	MoreLink string
}

func (v WidgetList) view() (map[string]any, error) {
	if len(v.Items) > maxWidgetItems {
		return nil, fmt.Errorf("WidgetList holds %d items; give at most %d", len(v.Items), maxWidgetItems)
	}
	items := make([]map[string]any, len(v.Items))
	for i, it := range v.Items {
		if strings.TrimSpace(it.Title) == "" {
			return nil, fmt.Errorf("item %d has no Title", i)
		}
		if err := checkLink(it.Link); err != nil {
			return nil, fmt.Errorf("item %q: %w", it.Title, err)
		}
		items[i] = map[string]any{"title": it.Title, "meta": it.Meta, "link": it.Link}
	}
	if err := checkLink(v.MoreLink); err != nil {
		return nil, fmt.Errorf("MoreLink: %w", err)
	}
	more := map[string]any(nil)
	if v.More != "" && v.MoreLink != "" {
		more = map[string]any{"label": v.More, "link": v.MoreLink}
	}
	return map[string]any{"view": "list", "items": items, "empty": v.Empty, "more": more}, nil
}

// WidgetLink is one button of WidgetLinks.
type WidgetLink struct {
	Label string
	// Link is http, https or a path on the site.
	Link string
}

// WidgetLinks are buttons, like "Quick create". One to twenty-four.
type WidgetLinks []WidgetLink

func (v WidgetLinks) view() (map[string]any, error) {
	if len(v) == 0 || len(v) > maxWidgetLinks {
		return nil, fmt.Errorf("WidgetLinks holds %d links; give 1 to %d", len(v), maxWidgetLinks)
	}
	out := make([]map[string]any, len(v))
	for i, l := range v {
		if strings.TrimSpace(l.Label) == "" || l.Link == "" {
			return nil, fmt.Errorf("link %d needs a Label and a Link", i)
		}
		if err := checkLink(l.Link); err != nil {
			return nil, fmt.Errorf("link %q: %w", l.Label, err)
		}
		out[i] = map[string]any{"label": l.Label, "link": l.Link}
	}
	return map[string]any{"view": "links", "links": out}, nil
}

// WidgetText is a short plain text, its line breaks kept, with an
// optional link, like a Note. Never read as HTML or Markdown.
type WidgetText struct {
	Text     string
	Link     string
	LinkText string
}

func (v WidgetText) view() (map[string]any, error) {
	if utf8.RuneCountInString(v.Text) > maxWidgetText {
		return nil, fmt.Errorf("WidgetText is longer than %d characters", maxWidgetText)
	}
	if err := checkLink(v.Link); err != nil {
		return nil, fmt.Errorf("WidgetText: %w", err)
	}
	return map[string]any{"view": "text", "text": v.Text, "link": v.Link, "linkText": v.LinkText}, nil
}

// checkLink refuses a link that is not http, https or a path on the site,
// such as javascript:.
func checkLink(link string) error {
	if link != "" && !dashboard.SafeLink(link) {
		return fmt.Errorf("the link %q must start with https://, http:// or /", link)
	}
	return nil
}

// --- Registration ----------------------------------------------------------

var settingNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func settingName(s string) bool { return settingNamePattern.MatchString(s) }

// checkWidgets checks the application's widgets when Pannier starts: an ID
// with a prefix and a dot, registered once; a title; sizes Pannier knows,
// the default among them; a Load; settings that are well formed.
func checkWidgets(widgets []Widget) error {
	reg := &dashboard.Registry{}
	for _, w := range widgets {
		if !strings.Contains(w.ID, ".") {
			return fmt.Errorf("pannier: Widgets: the widget ID %q needs a prefix and a dot, such as \"shop.orders\"", w.ID)
		}
		if strings.TrimSpace(w.Title) == "" {
			return fmt.Errorf("pannier: Widgets: the widget %q has no Title", w.ID)
		}
		if err := checkWidgetSettings(w); err != nil {
			return err
		}
		d := dashboardWidget(nil, w)
		if err := reg.Register(d); err != nil {
			return fmt.Errorf("pannier: Widgets: %w", err)
		}
	}
	return nil
}

func checkWidgetSettings(w Widget) error {
	seen := map[string]bool{}
	for _, s := range w.Settings {
		if !settingName(s.Name) || seen[s.Name] {
			return fmt.Errorf("pannier: Widgets: the widget %q has a setting named %q; use lowercase letters, digits and underscores, once each", w.ID, s.Name)
		}
		seen[s.Name] = true
		if strings.TrimSpace(s.Label) == "" {
			return fmt.Errorf("pannier: Widgets: the setting %q of the widget %q has no Label", s.Name, w.ID)
		}
		switch s.Kind {
		case SettingChoice:
			if len(s.Options) == 0 {
				return fmt.Errorf("pannier: Widgets: the choice %q of the widget %q has no Options", s.Name, w.ID)
			}
			if d, ok := s.Default.(string); s.Default != nil && (!ok || !slices.ContainsFunc(s.Options, func(o WidgetOption) bool { return o.Value == d })) {
				return fmt.Errorf("pannier: Widgets: the Default of the choice %q of the widget %q is not one of its Options", s.Name, w.ID)
			}
		case SettingNumber:
			if s.Min > s.Max {
				return fmt.Errorf("pannier: Widgets: the number %q of the widget %q has Min above Max", s.Name, w.ID)
			}
			if d, ok := s.Default.(int); s.Default != nil && (!ok || d < s.Min || d > s.Max) {
				return fmt.Errorf("pannier: Widgets: the Default of the number %q of the widget %q must be an int from Min to Max", s.Name, w.ID)
			}
		case SettingText, SettingLink:
			if _, ok := s.Default.(string); s.Default != nil && !ok {
				return fmt.Errorf("pannier: Widgets: the Default of the setting %q of the widget %q must be a string", s.Name, w.ID)
			}
		default:
			return fmt.Errorf("pannier: Widgets: the setting %q of the widget %q has an unknown Kind %q", s.Name, w.ID, s.Kind)
		}
	}
	return nil
}

// widgetLabel is a label of an application's widget, translated under key.
func widgetLabel(key, text string) i18n.Message {
	return i18n.M("server.dashboard.label", "label", i18n.Label{Key: key, Text: text})
}

// dashboardWidget is w as the dashboard registers it: its labels
// translatable, its settings as the dashboard's, and Allowed and Load
// given the reader's content by g. A nil g is for checking only.
func dashboardWidget(g *Pannier, w Widget) dashboard.Widget {
	prefix := "_widget." + w.ID + "."
	sizes := make([]dashboard.Size, len(w.Sizes))
	for i, s := range w.Sizes {
		sizes[i] = dashboard.Size(s)
	}
	size := dashboard.Size(w.Size)
	if size == "" && len(sizes) > 0 {
		size = sizes[0]
	}
	d := dashboard.Widget{
		ID: w.ID, Title: widgetLabel(prefix+"title", w.Title), Description: widgetLabel(prefix+"description", w.Description),
		Sizes: sizes, Size: size, Multiple: w.Multiple,
	}
	for _, s := range w.Settings {
		key := prefix + "setting." + s.Name
		setting := dashboard.Setting{
			Name: s.Name, Label: widgetLabel(key, s.Label), Kind: dashboard.SettingKind(s.Kind),
			Required: s.Required, Default: s.Default, Min: s.Min, Max: s.Max, MaxLength: s.MaxLength, Multiline: s.Multiline,
		}
		if len(s.Options) > 0 {
			options := slices.Clone(s.Options)
			setting.Options = func(_ context.Context, _ access.Principal, label func(i18n.Message) string) []dashboard.Option {
				out := make([]dashboard.Option, len(options))
				for i, o := range options {
					out[i] = dashboard.Option{Value: o.Value, Label: label(widgetLabel(key+".option."+o.Value, o.Label))}
				}
				return out
			}
		}
		d.Settings = append(d.Settings, setting)
	}
	if w.Allowed != nil {
		allowed := w.Allowed
		d.Allowed = func(ctx context.Context, p access.Principal, s dashboard.Settings) bool {
			return allowed(ctx, g.As(p), WidgetSettings(s))
		}
	}
	if w.Load != nil {
		load := w.Load
		d.Load = func(ctx context.Context, p access.Principal, s dashboard.Settings) (any, error) {
			v, err := load(ctx, g.As(p), WidgetSettings(s))
			if err != nil {
				return nil, err
			}
			if v == nil || (reflect.ValueOf(v).Kind() == reflect.Pointer && reflect.ValueOf(v).IsNil()) {
				return nil, errors.New("the widget's Load returned no view")
			}
			return v.view()
		}
	}
	return d
}

// adminWidgets are the application's widgets as the admin registers them.
func (g *Pannier) adminWidgets() []dashboard.Widget {
	out := make([]dashboard.Widget, len(g.cfg.Widgets))
	for i, w := range g.cfg.Widgets {
		out[i] = dashboardWidget(g, w)
	}
	return out
}

// widgetLabels are the labels of the application's widgets, for its
// translation files: title, description, and each setting and option.
func (g *Pannier) widgetLabels() []schema.LabelText {
	var out []schema.LabelText
	for _, w := range g.cfg.Widgets {
		prefix := "_widget." + w.ID + "."
		out = append(out, schema.LabelText{Key: prefix + "title", Text: w.Title})
		if w.Description != "" {
			out = append(out, schema.LabelText{Key: prefix + "description", Text: w.Description})
		}
		for _, s := range w.Settings {
			key := prefix + "setting." + s.Name
			out = append(out, schema.LabelText{Key: key, Text: s.Label})
			for _, o := range s.Options {
				out = append(out, schema.LabelText{Key: key + ".option." + o.Value, Text: o.Label})
			}
		}
	}
	return out
}

// Can reports whether the content's reader may take action on subject: a
// collection's name, or one of Pannier's own such as access.Media. For a
// widget's Allowed, and anything else that shows or hides by permission.
func (c *Content) Can(ctx context.Context, action access.Action, subject string) bool {
	if c.err != nil {
		return false
	}
	return c.g.store.Can(ctx, c.p, action, subject).Allowed
}
