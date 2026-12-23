package adminui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/dashboard"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The home page is a dashboard of widgets (ADR 0047). Each person arranges
// their own; someone who may update access.Dashboard sets the layout
// everyone else starts from. The widgets are registered here, each with
// who may see it and the function that loads its data; internal/dashboard
// keeps the layouts and checks them.
//
// Each widget's data is loaded on its own, so one that fails shows an
// error in its card and the rest of the page loads. Only the widgets on the
// page are loaded. Figures two widgets share (the publishing pipeline for
// the pipeline and "Needs attention", the media figures for the media card
// and "Needs attention") are counted once per request.

// maxLatest bounds how many records "Latest in a collection" lists.
const maxLatest = 10

// myDraftsLimit is how many records "My drafts" lists, and
// reviewsLimit how many documents "Waiting for my review" lists.
const (
	myDraftsLimit = 6
	reviewsLimit  = 6
)

// dash returns the dashboard's registry, built on first use.
func (h *Handlers) dash() *dashboard.Registry {
	h.dashOnce.Do(func() { h.dashboard = h.widgets() })
	return h.dashboard
}

// homeState is what one request's widgets share: the request, the chart's
// period, and the figures more than one widget shows, counted once.
type homeState struct {
	r    *web.Request
	lb   labeller
	days int
	now  time.Time
	// history are the collections whose history p may read; previewable
	// those with drafts p may preview.
	history, previewable []*schema.Collection

	pipeline    []map[string]any
	pipelineErr error
	pipelineSet bool
	media       map[string]any
	mediaErr    error
	mediaSet    bool
}

type homeKey struct{}

// state returns the request's homeState from ctx.
func state(ctx context.Context) *homeState {
	s, _ := ctx.Value(homeKey{}).(*homeState)
	return s
}

func (s *homeState) pipelineFigures(h *Handlers) ([]map[string]any, error) {
	if !s.pipelineSet {
		s.pipeline, s.pipelineErr = h.pipeline(s.r, s.previewable, s.now, s.lb)
		s.pipelineSet = true
	}
	return s.pipeline, s.pipelineErr
}

func (s *homeState) mediaFigures(h *Handlers) (map[string]any, error) {
	if !s.mediaSet {
		s.mediaSet = true
		if h.mayReadMedia(s.r, principal(s.r)) {
			s.media, s.mediaErr = mediaFigures(s.r)
		}
	}
	return s.media, s.mediaErr
}

// collectionsFor returns the collections whose history p may read (read,
// or preview for a collection with drafts), and those of them with drafts.
func (h *Handlers) collectionsFor(ctx context.Context, p access.Principal) (history, previewable []*schema.Collection) {
	for _, c := range h.Store.Registry().Collections() {
		action := access.Read
		if c.Drafts {
			action = access.Preview
		}
		if !h.Store.Can(ctx, p, action, c.Name).Allowed {
			continue
		}
		history = append(history, c)
		if c.Drafts {
			previewable = append(previewable, c)
		}
	}
	return history, previewable
}

func names(list []*schema.Collection) []string {
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.Name
	}
	return out
}

func (h *Handlers) mayPreviewAny(ctx context.Context, p access.Principal) bool {
	_, previewable := h.collectionsFor(ctx, p)
	return len(previewable) > 0
}

func (h *Handlers) mayReadMedia(ctx context.Context, p access.Principal) bool {
	_, _, ok := h.Store.MediaLimits()
	return ok && h.Store.Can(ctx, p, access.Read, access.Media).Allowed
}

// creatable are the collections p may create records in from a button:
// not a single one, nor the site strings.
func (h *Handlers) creatable(ctx context.Context, p access.Principal) []*schema.Collection {
	var out []*schema.Collection
	for _, c := range h.Store.Registry().Collections() {
		if !c.Single && !h.isStrings(c) && h.Store.Can(ctx, p, access.Create, c.Name).Allowed {
			out = append(out, c)
		}
	}
	return out
}

// listable reports whether "Latest in a collection" may list c for p.
func (h *Handlers) listable(ctx context.Context, p access.Principal, c *schema.Collection) bool {
	return c != nil && !c.Single && !h.isStrings(c) && h.Store.Can(ctx, p, access.Read, c.Name).Allowed
}

func (h *Handlers) mayReviewAny(ctx context.Context, p access.Principal) bool {
	with, err := h.Store.WorkflowCollections(ctx)
	if err != nil {
		return false
	}
	for name := range with {
		if c := h.Store.Registry().Collection(name); c != nil && c.Drafts && h.Store.Can(ctx, p, access.Approve, c.Name).Allowed {
			return true
		}
	}
	return false
}

// widgets builds the registry of the built-in widgets, and the layout
// people start from: the cards of the home page before ADR 0047, in their
// order.
func (h *Handlers) widgets() *dashboard.Registry {
	reg := &dashboard.Registry{}
	title := func(id string) i18n.Message { return i18n.M("server.dashboard.widget." + id + ".title") }
	about := func(id string) i18n.Message { return i18n.M("server.dashboard.widget." + id + ".description") }
	none := func(context.Context, access.Principal, dashboard.Settings) (any, error) { return nil, nil }
	previewer := func(ctx context.Context, p access.Principal, _ dashboard.Settings) bool {
		return h.mayPreviewAny(ctx, p)
	}
	narrow := []dashboard.Size{dashboard.Small, dashboard.Medium, dashboard.Wide}
	broad := []dashboard.Size{dashboard.Medium, dashboard.Wide, dashboard.Full}

	reg.MustRegister(dashboard.Widget{
		ID: "continue", Title: title("continue"), Description: about("continue"),
		// The documents come from the browser (lib/recent.ts).
		Sizes: broad, Size: dashboard.Full, Load: none,
	})
	reg.MustRegister(dashboard.Widget{
		ID: "activity", Title: title("activity"), Description: about("activity"),
		Sizes: broad, Size: dashboard.Wide,
		Load: func(ctx context.Context, _ access.Principal, _ dashboard.Settings) (any, error) {
			s := state(ctx)
			since := s.now.Truncate(24*time.Hour).AddDate(0, 0, -(s.days - 1))
			activity, err := activitySeries(s.r, names(s.history), since, s.days)
			if err != nil {
				return nil, err
			}
			return map[string]any{"days": s.days, "ranges": dashboardRanges, "activity": activity}, nil
		},
	})
	reg.MustRegister(dashboard.Widget{
		// Also the "Scheduled" widget the owner asked for (ADR 0047): it
		// lists what is scheduled, so a second widget would repeat it.
		ID: "coming-up", Title: title("coming-up"), Description: about("coming-up"),
		Sizes: narrow, Size: dashboard.Small, Allowed: previewer,
		Load: func(ctx context.Context, p access.Principal, _ dashboard.Settings) (any, error) {
			s := state(ctx)
			upcoming, failed, err := h.schedules(s.r, p, s.previewable, s.lb)
			if err != nil {
				return nil, err
			}
			return map[string]any{"upcoming": upcoming, "failed": failed}, nil
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "pipeline", Title: title("pipeline"), Description: about("pipeline"),
		Sizes: narrow, Size: dashboard.Small, Allowed: previewer,
		Load: func(ctx context.Context, _ access.Principal, _ dashboard.Settings) (any, error) {
			pipeline, err := state(ctx).pipelineFigures(h)
			if err != nil {
				return nil, err
			}
			return map[string]any{"pipeline": pipeline}, nil
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "attention", Title: title("attention"), Description: about("attention"),
		Sizes: narrow, Size: dashboard.Small,
		Load: func(ctx context.Context, _ access.Principal, _ dashboard.Settings) (any, error) {
			s := state(ctx)
			pipeline, err := s.pipelineFigures(h)
			if err != nil {
				return nil, err
			}
			media, err := s.mediaFigures(h)
			if err != nil {
				return nil, err
			}
			stale := []map[string]any{}
			for _, p := range pipeline {
				if n, _ := p["stale"].(int); n > 0 {
					stale = append(stale, map[string]any{"collection": p["collection"], "label": p["label"], "stale": n})
				}
			}
			missingAlt := 0
			if media != nil {
				missingAlt, _ = media["missingAlt"].(int)
			}
			return map[string]any{"stale": stale, "staleDays": int(staleAfter.Hours() / 24), "missingAlt": missingAlt}, nil
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "contributors", Title: title("contributors"), Description: about("contributors"),
		Sizes: narrow, Size: dashboard.Small,
		Load: func(ctx context.Context, _ access.Principal, _ dashboard.Settings) (any, error) {
			s := state(ctx)
			since := s.now.Truncate(24*time.Hour).AddDate(0, 0, -(s.days - 1))
			contributors, err := topContributors(s.r, names(s.history), since)
			if err != nil {
				return nil, err
			}
			return map[string]any{"days": s.days, "contributors": contributors}, nil
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "media", Title: title("media"), Description: about("media"),
		Sizes: []dashboard.Size{dashboard.Small, dashboard.Medium}, Size: dashboard.Small,
		Allowed: func(ctx context.Context, p access.Principal, _ dashboard.Settings) bool {
			return h.mayReadMedia(ctx, p)
		},
		Load: func(ctx context.Context, _ access.Principal, _ dashboard.Settings) (any, error) {
			return state(ctx).mediaFigures(h)
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "recent", Title: title("recent"), Description: about("recent"),
		Sizes: broad, Size: dashboard.Wide,
		Load: func(ctx context.Context, _ access.Principal, _ dashboard.Settings) (any, error) {
			return h.recentActivity(state(ctx))
		},
	})
	reg.MustRegister(dashboard.Widget{
		// The collections come with the page, which the other widgets
		// use too.
		ID: "collections", Title: title("collections"), Description: about("collections"),
		Sizes: narrow, Size: dashboard.Small, Load: none,
	})

	// New in ADR 0047.
	reg.MustRegister(dashboard.Widget{
		ID: "latest", Title: title("latest"), Description: about("latest"),
		Sizes: narrow, Size: dashboard.Small, Multiple: true,
		Settings: []dashboard.Setting{
			{
				Name: "collection", Label: i18n.M("server.dashboard.setting.collection"), Kind: dashboard.Choice, Required: true,
				Options: func(ctx context.Context, p access.Principal, label func(i18n.Message) string) []dashboard.Option {
					var out []dashboard.Option
					for _, c := range h.Store.Registry().Collections() {
						if h.listable(ctx, p, c) {
							out = append(out, dashboard.Option{Value: c.Name, Label: c.Label})
						}
					}
					return out
				},
			},
			{Name: "count", Label: i18n.M("server.dashboard.setting.count"), Kind: dashboard.Number, Default: 5, Min: 1, Max: maxLatest},
		},
		Allowed: func(ctx context.Context, p access.Principal, s dashboard.Settings) bool {
			return h.listable(ctx, p, h.Store.Registry().Collection(s.String("collection")))
		},
		Load: func(ctx context.Context, p access.Principal, settings dashboard.Settings) (any, error) {
			return h.latest(state(ctx), p, settings)
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "my-drafts", Title: title("my-drafts"), Description: about("my-drafts"),
		Sizes: narrow, Size: dashboard.Small,
		Allowed: func(ctx context.Context, p access.Principal, _ dashboard.Settings) bool {
			return p.Kind == access.User && h.mayPreviewAny(ctx, p)
		},
		Load: func(ctx context.Context, p access.Principal, _ dashboard.Settings) (any, error) {
			return h.myDrafts(state(ctx), p)
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "reviews", Title: title("reviews"), Description: about("reviews"),
		Sizes: narrow, Size: dashboard.Small,
		Allowed: func(ctx context.Context, p access.Principal, _ dashboard.Settings) bool {
			return h.mayReviewAny(ctx, p)
		},
		Load: func(ctx context.Context, p access.Principal, _ dashboard.Settings) (any, error) {
			return h.waitingReviews(state(ctx), p)
		},
	})
	reg.MustRegister(dashboard.Widget{
		ID: "quick-create", Title: title("quick-create"), Description: about("quick-create"),
		Sizes: []dashboard.Size{dashboard.Small, dashboard.Medium, dashboard.Wide, dashboard.Full}, Size: dashboard.Medium,
		Allowed: func(ctx context.Context, p access.Principal, _ dashboard.Settings) bool {
			return len(h.creatable(ctx, p)) > 0
		},
		Load: func(ctx context.Context, p access.Principal, _ dashboard.Settings) (any, error) {
			s := state(ctx)
			out := []map[string]any{}
			for _, c := range h.creatable(ctx, p) {
				out = append(out, map[string]any{"name": c.Name, "label": s.lb.plural(c), "singular": s.lb.singular(c)})
			}
			return map[string]any{"collections": out}, nil
		},
	})
	reg.MustRegister(dashboard.Widget{
		// A note is shown as plain text, never as HTML.
		ID: "note", Title: title("note"), Description: about("note"),
		Sizes: []dashboard.Size{dashboard.Small, dashboard.Medium, dashboard.Wide, dashboard.Full}, Size: dashboard.Small, Multiple: true,
		Settings: []dashboard.Setting{
			{Name: "title", Label: i18n.M("server.dashboard.setting.title"), Kind: dashboard.Text, MaxLength: 80},
			{Name: "text", Label: i18n.M("server.dashboard.setting.text"), Kind: dashboard.Text, Required: true, MaxLength: 2000, Multiline: true},
			{Name: "link", Label: i18n.M("server.dashboard.setting.link"), Kind: dashboard.Link, MaxLength: 500},
			{Name: "linkText", Label: i18n.M("server.dashboard.setting.linkText"), Kind: dashboard.Text, MaxLength: 80},
		},
		Load: none,
	})
	// New in ADR 0050, phase 3 (note of 2026-12-15): today on a
	// collection's timeline.
	reg.MustRegister(h.todayWidget())

	place := func(id string, size dashboard.Size) dashboard.Placement {
		return dashboard.Placement{ID: id, Widget: id, Size: size}
	}
	// A collection that opens in its timeline puts its day first.
	reg.Default = dashboard.Layout{Version: dashboard.Version, Widgets: append(todayPlacements(h.Store.Registry().Collections()),
		place("continue", dashboard.Full),
		place("activity", dashboard.Wide),
		place("coming-up", dashboard.Small),
		place("pipeline", dashboard.Small),
		place("attention", dashboard.Small),
		place("contributors", dashboard.Small),
		place("recent", dashboard.Wide),
		place("collections", dashboard.Small),
		place("media", dashboard.Small),
	)}
	// The application's own (pannier.Config.Widgets, ADR 0047 phase 2),
	// checked when Pannier started: their IDs have a dot, so they never
	// clash with Pannier's.
	for _, w := range h.Widgets {
		reg.MustRegister(w)
	}
	return reg
}

// recentActivity is the latest changes the user may see, with the fields
// of each collection in them, to name what changed.
func (h *Handlers) recentActivity(s *homeState) (any, error) {
	r, lb := s.r, s.lb
	versions, err := h.Store.Activity(r, principal(r), 30)
	if err != nil {
		return nil, err
	}
	activity := make([]map[string]any, 0, len(versions))
	fields := map[string]any{}
	for _, v := range versions {
		c := h.Store.Registry().Collection(v.Subject)
		if c == nil {
			continue
		}
		if _, ok := fields[c.Name]; !ok {
			fields[c.Name] = h.fieldNames(r, lb, c)
		}
		// A localized title is kept per locale (ADR 0029); a version that
		// keeps changes only (ADR 0050) shows the record's title now.
		title := h.snapshotTitle(c, v.Snapshot)
		if v.Snapshot == nil {
			title = h.Store.CurrentTitle(r, c, v.SubjectID)
		}
		activity = append(activity, map[string]any{
			"collection": c.Name, "collectionLabel": lb.plural(c), "singular": lb.singular(c),
			"id": v.SubjectID, "title": title, "number": v.Number, "op": v.Op, "changesOnly": v.Snapshot == nil,
			"actor": v.ActorName, "actorKind": v.ActorKind, "changed": orEmpty(v.Changed), "createdAt": v.CreatedAt,
		})
	}
	return map[string]any{"activity": activity, "fieldNames": fields}, nil
}

// latest is "Latest in a collection": its newest records, one query.
func (h *Handlers) latest(s *homeState, p access.Principal, settings dashboard.Settings) (any, error) {
	c := h.Store.Registry().Collection(settings.String("collection"))
	if c == nil {
		return nil, store.ErrUnknownCollection
	}
	limit := min(max(settings.Int("count"), 1), maxLatest)
	page, err := h.Store.List(s.r, p, c.Name, store.ListOptions{Limit: limit, Sort: "-" + schema.CreatedAtKey, Draft: h.draft(s.r, c)})
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, rec := range page.Items {
		items = append(items, recordItem(c, rec))
	}
	return map[string]any{
		"collection": c.Name, "label": s.lb.plural(c), "singular": s.lb.singular(c), "total": page.Total,
		"canCreate": h.Store.Can(s.r, p, access.Create, c.Name).Allowed, "items": items,
	}, nil
}

// recordItem is a record as a widget lists it: its ID, title, status and
// when it was made and last changed.
func recordItem(c *schema.Collection, rec store.Record) map[string]any {
	var title any
	if c.TitleField != "" {
		title = rec[c.TitleField]
	}
	return map[string]any{
		"collection": c.Name, "id": rec["id"], "title": title, "status": rec[store.StatusKey],
		"createdAt": rec[schema.CreatedAtKey], "updatedAt": rec[schema.UpdatedAtKey],
	}
}

// myDrafts is "My drafts": the records the user owns that are drafts or
// changed since published, latest change first. One query per collection
// with drafts they may preview, each limited to what the card shows.
func (h *Handlers) myDrafts(s *homeState, p access.Principal) (any, error) {
	type found struct {
		at   string
		item map[string]any
	}
	var all []found
	total := 0
	for _, c := range s.previewable {
		if c.Single {
			continue
		}
		page, err := h.Store.List(s.r, p, c.Name, store.ListOptions{
			Limit: myDraftsLimit, Sort: "-" + schema.UpdatedAtKey, Draft: true,
			Status:  []string{store.StatusDraft, store.StatusChanged},
			Filters: []store.Filter{{Path: schema.OwnerKey, Op: "eq", Values: []string{"me"}}},
		})
		if err != nil {
			return nil, fmt.Errorf("my drafts in %s: %w", c.Name, err)
		}
		total += page.Total
		for _, rec := range page.Items {
			item := recordItem(c, rec)
			item["collectionLabel"] = s.lb.plural(c)
			all = append(all, found{at: fmt.Sprint(rec[schema.UpdatedAtKey]), item: item})
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return cmp.Compare(b.at, a.at) })
	items := make([]map[string]any, 0, myDraftsLimit)
	for i := 0; i < len(all) && i < myDraftsLimit; i++ {
		items = append(items, all[i].item)
	}
	return map[string]any{"items": items, "total": total}, nil
}

// waitingReviews is "Waiting for my review": what My reviews lists, the
// first few.
func (h *Handlers) waitingReviews(s *homeState, p access.Principal) (any, error) {
	waiting, err := h.Store.WaitingReviews(s.r, p)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, w := range waiting {
		if len(items) == reviewsLimit {
			break
		}
		c := h.Store.Registry().Collection(w.Collection)
		if c == nil {
			continue
		}
		items = append(items, map[string]any{
			"collection": w.Collection, "collectionLabel": s.lb.plural(c), "id": w.ID, "title": w.Title,
			"approvals": w.Approvals, "needed": w.Needed, "movedAt": w.MovedAt,
		})
	}
	return map[string]any{"items": items, "total": len(waiting)}, nil
}

// --- The page and its writes ------------------------------------------------

// home is the dashboard: the layout the user sees, each of its widgets'
// data, and the gallery of widgets they may add. With ?layout=default,
// someone who may update access.Dashboard edits the site's default.
func (h *Handlers) home(r *web.Request) *web.Response {
	lb := h.labels(r)
	p := principal(r)
	reg := h.dash()
	mayDefault := h.Store.Can(r, p, access.Update, access.Dashboard).Allowed
	editing := "mine"
	var (
		stored dashboard.Layout
		source dashboard.Source
		err    error
		role   access.Role
		roles  []map[string]any
	)
	if r.URL.Query().Get("layout") == "default" {
		// The site's default, or with ?role= a role's (ADR 0047).
		if err := h.guard(r, access.Update, access.Dashboard); err != nil {
			return h.fail(r, err)
		}
		editing = "default"
		role = access.Role(r.URL.Query().Get("role"))
		if roles, err = h.dashboardRoles(r); err != nil {
			return h.fail(r, err)
		}
		if role != "" && !slices.ContainsFunc(roles, func(m map[string]any) bool { return m["name"] == string(role) }) {
			return h.fail(r, store.ErrNotFound)
		}
		stored, source, err = reg.DefaultFor(r, role)
	} else {
		stored, source, err = reg.For(r, p)
	}
	if err != nil {
		return h.fail(r, err)
	}
	layout := reg.Resolve(r, p, stored)

	s := &homeState{r: r, lb: lb, days: dashboardRange(r), now: date.Now(r).UTC()}
	s.history, s.previewable = h.collectionsFor(r, p)
	ctx := context.WithValue(r, homeKey{}, s)
	data := map[string]any{}
	for _, w := range layout.Widgets {
		data[w.ID] = h.loadWidget(ctx, r, reg, p, w)
	}

	return inertia.Render("Home", inertia.Props{
		"collections": h.collections(r),
		"layout": map[string]any{
			"version": layout.Version, "widgets": layout.Widgets, "source": source, "editing": editing,
			"role": string(role),
		},
		// The roles whose default the editor may pick, while editing a
		// default.
		"roles":          roles,
		"widgets":        data,
		"gallery":        h.gallery(r, reg, p),
		"canEditDefault": mayDefault,
		"maxWidgets":     dashboard.MaxWidgets,
		// A warning when email is not set up, for people who may read the
		// Mail tool (ADR 0035).
		"mailWarning": h.mailWarning(r),
		// A webhook turned off or paused by a rule (ADR 0045).
		"webhookWarning": h.webhookWarning(r),
		// Emails that failed in the last 24 hours (ADR 0035, section 5).
		"mailFailures": h.mailFailures(r),
		// New submissions and failed notifications of the forms the reader
		// may read (ADR 0034, section 5), or nil.
		"submissions": h.failedNotifications(r),
	})
}

// loadWidget loads one widget's data: {"data": …}, or {"error": …} when
// it failed or panicked, which is reported and shown in its card alone.
func (h *Handlers) loadWidget(ctx context.Context, r *web.Request, reg *dashboard.Registry, p access.Principal, w dashboard.Placement) (out map[string]any) {
	def, _ := reg.Widget(w.Widget)
	failed := func(err error) map[string]any {
		laravel.Report(r, fmt.Errorf("dashboard: widget %s: %w", w.Widget, err))
		return map[string]any{"error": h.text(r, i18n.M("server.dashboard.failed"))}
	}
	defer func() {
		if v := recover(); v != nil {
			out = failed(fmt.Errorf("panic: %v", v))
		}
	}()
	value, err := def.Load(ctx, p, w.Settings)
	if err != nil {
		return failed(err)
	}
	return map[string]any{"data": value}
}

// gallery lists the widgets p may add, with their sizes and settings, in
// p's language.
func (h *Handlers) gallery(r *web.Request, reg *dashboard.Registry, p access.Principal) []map[string]any {
	label := func(m i18n.Message) string { return h.text(r, m) }
	out := []map[string]any{}
	for _, w := range reg.Widgets() {
		if !w.Offered(r, p) {
			continue
		}
		settings := []map[string]any{}
		for _, s := range w.Settings {
			entry := map[string]any{
				"name": s.Name, "label": label(s.Label), "kind": s.Kind, "required": s.Required,
				"default": s.Default, "min": s.Min, "max": s.Max, "maxLength": s.MaxLength, "multiline": s.Multiline,
			}
			if s.Options != nil {
				options := s.Options(r, p, label)
				lb := h.labels(r)
				for i, o := range options {
					// A collection's label in the reader's language, for
					// Pannier's own widgets; an application's label their
					// options themselves.
					if c := h.Store.Registry().Collection(o.Value); c != nil && !strings.Contains(w.ID, ".") {
						options[i].Label = lb.plural(c)
					}
				}
				entry["options"] = options
			}
			settings = append(settings, entry)
		}
		out = append(out, map[string]any{
			"id": w.ID, "title": label(w.Title), "description": label(w.Description),
			"sizes": w.Sizes, "size": w.Size, "multiple": w.Multiple, "settings": settings,
		})
	}
	return out
}

// saveDashboard keeps the user's own layout.
func (h *Handlers) saveDashboard(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[dashboard.Layout](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if _, err := h.dash().Save(r, principal(r), in); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.dashboard.saved"))
	return web.Redirect(h.Path + "/")
}

// resetDashboard drops the user's own layout: they see the default again.
func (h *Handlers) resetDashboard(r *web.Request) *web.Response {
	if err := dashboard.Reset(r, principal(r)); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.dashboard.reset"))
	return web.Redirect(h.Path + "/")
}

// saveDefaultDashboard keeps the site's default layout, or with ?role= a
// role's.
func (h *Handlers) saveDefaultDashboard(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[dashboard.Layout](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Dashboard); err != nil {
		return h.fail(r, err)
	}
	role := access.Role(r.URL.Query().Get("role"))
	if _, err := h.dash().SaveDefault(r, access.AuthorizerFunc(h.Store.Can), principal(r), role, in); err != nil {
		return h.fail(r, err)
	}
	if role != "" {
		h.flash(r, i18n.M("server.dashboard.roleDefaultSaved", "role", h.roleLabel(r, role)))
	} else {
		h.flash(r, i18n.M("server.dashboard.defaultSaved"))
	}
	return web.Redirect(h.Path + "/")
}

// resetDefaultDashboard drops the site's default layout, so people without
// their own see Pannier's again; with ?role=, a role's, so its people see
// the site's.
func (h *Handlers) resetDefaultDashboard(r *web.Request) *web.Response {
	if err := h.guard(r, access.Update, access.Dashboard); err != nil {
		return h.fail(r, err)
	}
	role := access.Role(r.URL.Query().Get("role"))
	if err := dashboard.ResetDefault(r, access.AuthorizerFunc(h.Store.Can), principal(r), role); err != nil {
		return h.fail(r, err)
	}
	if role != "" {
		h.flash(r, i18n.M("server.dashboard.roleDefaultReset", "role", h.roleLabel(r, role)))
	} else {
		h.flash(r, i18n.M("server.dashboard.defaultReset"))
	}
	return web.Redirect(h.Path + "/")
}

// dashboardRoles are the roles that may have a default dashboard: every
// role but Public, whose visitors do not sign in.
func (h *Handlers) dashboardRoles(r *web.Request) ([]map[string]any, error) {
	list, err := accounts.ListRoles(r)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, role := range list {
		if access.Role(role.Name) == access.Public {
			continue
		}
		out = append(out, map[string]any{"name": role.Name, "label": role.Label})
	}
	return out, nil
}

// roleLabel is the label of the role name, or its name when it has none.
func (h *Handlers) roleLabel(r *web.Request, name access.Role) string {
	if role, err := accounts.FindRole(r, string(name)); err == nil && role.Label != "" {
		return role.Label
	}
	return string(name)
}
