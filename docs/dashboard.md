# The dashboard

The Dashboard (the rail's first item) is a page of widgets ([ADR 0047](adr/0047-dashboard.md)). Each person arranges their
own; people who may update the default dashboard set the layouts others start from, for the
whole site and per role. Applications add widgets of their own from Go
([below](#widgets-from-go)).

## Arranging your dashboard

Select **Edit dashboard**. Each widget gets a bar with:

- a grip to drag it to another place;
- its size: **Small**, **Medium**, **Wide** or **Full width**, from the sizes it takes;
- **Move earlier** and **Move later** (or focus the widget and press Alt with an arrow key);
- its settings, for a widget that has some (a list's collection, a note's text);
- **Remove**.

**Add widget** opens the gallery, which names and describes every widget you may see. **Done**
saves the layout to your account, so it follows you to any browser; **Cancel** puts back what
was there. **Reset to default** removes your own layout.

Each move, size change, addition and removal is read out to screen readers.

## The widgets

| Widget | Shows | Who sees it |
| --- | --- | --- |
| Continue where you left off | the documents you opened lately in this browser | everyone |
| Content activity | saves and publishes per day | everyone |
| Coming up | what is scheduled to be published or unpublished, and schedules that failed | people who may read drafts |
| Publishing pipeline | drafts, changes and schedules per collection | people who may read drafts |
| Needs attention | stale drafts, images without alternative text | everyone |
| Top contributors | who saved the most | everyone |
| Media library | files and space used | people who may read the media library |
| Recent activity | the latest changes | everyone |
| Collections | every collection you may read | everyone |
| Latest in a collection | the newest records of a collection you choose (1 to 10) | people who may read that collection |
| My drafts | records you own that are drafts or changed since published | people who may read drafts |
| Waiting for my review | what My reviews lists | people who may approve in a workflow |
| Quick create | a New button for each collection you may create in | people who may create |
| Note | a text, with an optional link, shown as plain text | everyone |
| Today | who arrives, leaves and stays today in a collection with a timeline, and the lanes free ([below](#today)) | people who may read that collection |

Lists, notes and Today can be added more than once. Everything a widget counts or lists is limited to
what you may see. A widget that could not be loaded says so in its own card; the rest of the
page loads.

## Today

For a collection with a timeline view ([docs/applications.md](applications.md#views)), such
as a guesthouse's bookings, **Today** shows the day as the timeline's phone agenda does:

- **Arriving**: records whose start is today;
- **Leaving**: records whose end is today;
- **Staying**: records that started before today and end after it;
- **Free tonight** (**Free today** with dates and times): the lanes nothing takes today,
  such as rooms with nobody in them tonight.

Each list has its count and its first eight rows: the lane (the room), the timeline's bar
text (`BarText`, such as the guest's name and how many guests) and the record's title (the
booking's reference). A row opens its record, and a free lane its own record; **Open the
timeline** shows the rest, from this week's Monday. A record the timeline's `NoOverlap`
rule leaves out (a cancelled booking, with `Unless`) is not listed and leaves its lane
free, as on the timeline.

Today is the day in the server's time zone (`TZ`, shown on the System page). With dates, a
stay from the 18th to the 20th arrives on the 18th, stays on the 19th and leaves on the
20th, whatever the zone. With dates and times, the day runs from midnight to midnight in
the server's zone, and a range that ends at midnight leaves the day before.

The widget reads through the list query as you may: someone who reads only their own
records sees only those, and someone who may not read the collection is neither shown nor
offered it. A collection that opens in its timeline (`DefaultView: schema.TimelineView`)
puts its Today first in Pannier's built-in dashboard, so Fernhallow House's Home opens on
the day's guests.

## Sizes

The grid follows the width of the page:

- wide (56rem of content and more): twelve columns. Small takes a third, medium a half, wide
  two thirds, full the whole row;
- a tablet: two columns. Small and medium take one, wide and full both;
- a phone: one column.

Widgets keep their order at every width.

## The default dashboard

People who have not arranged their own dashboard start from a default, chosen in this order:

1. the default of their role, when one was set;
2. the site's default, when one was set;
3. Pannier's built-in one.

**Reset to default** removes your own layout, so you see whichever of these applies to you.
A person has one role ([ADR 0015](adr/0015-roles-are-data.md)), so there is never more than one
role's default to choose from.

To change a default, select **Edit dashboard**, then **Edit the default** (or open
`/admin/?layout=default`). **Default for** picks which one you edit: **Everyone (site
default)** or a role (`/admin/?layout=default&role=editor`). Picking another one leaves what
you did not save. A role without a default of its own opens on the site's default, so you
start from what its people see today. **Done** saves it; **Reset to built-in** (the site's) or
**Reset to site default** (a role's) removes it. Each person still sees only the widgets they
may, so a default made by an administrator never shows an editor more than their role allows.

Setting a default needs **update** on **Default dashboard** in the roles matrix
(`pannier:role editor --allow @dashboard=update`). Administrators have it. Each change is in the
audit log (`dashboard.default_saved`, `dashboard.default_reset`, with the role for a role's
default). Deleting a role deletes its default, which the audit log also records
(`dashboard.default_reset` with `roleDeleted`).

## When a permission changes

A widget that needs a permission someone loses is hidden from their next page load and is not
offered in the gallery. It stays in their saved layout and comes back with the permission,
unless they save their layout in between.

## Widgets from Go

An application adds its own widgets in `pannier.Config.Widgets` ([ADR 0047](adr/0047-dashboard.md),
phase 2). They appear in the gallery beside Pannier's, with the same sizes, settings, editing
and permission rules. A widget ships no JavaScript: its `Load` runs on the server, for each
reader, and returns one of four views the admin draws with its own components.

```go
import (
	"context"
	"fmt"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
)

var orders = pannier.Widget{
	// A prefix and a dot keep it apart from Pannier's widgets.
	ID:          "shop.orders",
	Title:       "Orders today",
	Description: "Orders placed since midnight.",
	Sizes:       []pannier.WidgetSize{pannier.WidgetSmall, pannier.WidgetMedium},
	Size:        pannier.WidgetSmall, // the first of Sizes when empty
	Settings: []pannier.WidgetSetting{
		{Name: "count", Label: "How many", Kind: pannier.SettingNumber, Default: 5, Min: 1, Max: 10},
	},
	// Who may see it; nil for everyone signed in. c is the content as the
	// reader sees it.
	Allowed: func(ctx context.Context, c *pannier.Content, _ pannier.WidgetSettings) bool {
		return c.Can(ctx, access.Read, "orders")
	},
	Load: func(ctx context.Context, c *pannier.Content, s pannier.WidgetSettings) (pannier.WidgetView, error) {
		page, err := c.Collection("orders").Sort("-created_at").Limit(s.Int("count")).List(ctx)
		if err != nil {
			return nil, err // shown as "This widget could not be loaded." in its card alone
		}
		list := pannier.WidgetList{More: "All orders", MoreLink: "/admin/collections/orders"}
		for _, o := range page.Items {
			list.Items = append(list.Items, pannier.WidgetItem{
				Title: fmt.Sprint(o["number"]), Meta: fmt.Sprint(o["customer"]),
				Link: fmt.Sprintf("/admin/collections/orders/%v", o["id"]),
			})
		}
		return list, nil
	},
}

var Pannier = pannier.MustNew(pannier.Config{
	// …
	Widgets: []pannier.Widget{orders},
})
```

### The views

| View | Shows | Like |
| --- | --- | --- |
| `WidgetFigures{{Label, Value, Note, Link}, …}` | one to twelve labelled figures; a number is formatted in the reader's language, a string shown as it is | Media library |
| `WidgetList{Items: []WidgetItem{{Title, Meta, Link}}, Empty, More, MoreLink}` | up to fifty rows, a title and a line under it, each a link when it has one | Latest in a collection |
| `WidgetLinks{{Label, Link}, …}` | one to twenty-four buttons | Quick create |
| `WidgetText{Text, Link, LinkText}` | plain text, its line breaks kept, with a link | Note |

Everything is shown as plain text, never as HTML or Markdown. A link is `http`, `https` or a
path on the site (`/admin/collections/orders`); a path opens in the same tab, an address in a
new one. A view that breaks these rules, a `Load` that returns an error or nil, and one that
panics are reported in the log and show "This widget could not be loaded." in that widget's
card; the rest of the page loads.

### What is checked, and when

At start, `pannier.New` refuses a widget whose ID has no prefix and dot or is registered twice,
one without a title, `Load` or sizes, an unknown size, a default size it does not take, and a
setting that is malformed (its name, its kind, a choice without options, a default out of
range). When a layout is saved, a placement is checked as Pannier's own are: its size, its
settings, and whether the person saving may see it.

`Load` reads with the reader's `*Content`, so it never shows more than they may read through
the local API ([docs/local-api.md](local-api.md)). Code that reads the database directly must
check permissions itself, with `c.Can`.

### Settings

Settings have the kinds Pannier's own widgets have: `SettingChoice` (with `Options`),
`SettingNumber` (`Min`, `Max`), `SettingText` (`MaxLength`, `Multiline`) and `SettingLink`. They
are checked before a layout is saved, and `Load` reads them with `s.String(name)` and
`s.Int(name)`. A setting the widget no longer has is dropped; a placement whose settings no
longer pass is hidden until its owner saves again.

### Labels in other languages

The title, description, setting labels and option labels are translated like the rest of the
labels you write in Go ([docs/translating.md](translating.md)), under these keys of
`lang/<tag>.json`:

```json
{
  "_widget.shop.orders.title": "Commandes du jour",
  "_widget.shop.orders.description": "Les commandes depuis minuit.",
  "_widget.shop.orders.setting.count": "Combien"
}
```

`pannier:translations --lang fr` adds the missing keys, and `pannier:doctor` reports what a file
lacks. Labels `Load` writes at run time (a figure's label, an empty list's text) are the
application's own: `i18n.LanguageOf(ctx)` gives the reader's admin language.

### Examples

- The reference app's "Recently published" (`app/content/widgets.go`): a list of the newest
  published articles, with a setting for how many. The admin's tests place it.
- The Journal's "The Journal at a glance" (`starters/journal/content/widgets.go`): figures for
  published articles, those dated this month, and authors.

### Changing a widget

Changing a widget's ID drops it from every saved layout that holds it. Removing a size makes
placements of that size take the default; removing a widget drops its placements when layouts
are read, without writing anything.
