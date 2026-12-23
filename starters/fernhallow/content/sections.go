package content

import "github.com/panniercms/pannier/schema"

// Icons are the small drawings the "In every stay" section may show
// (resources/views/partials/icon.html).
var Icons = []string{"cup", "bed", "wifi", "car", "dog", "clock", "drop", "map", "key", "fire", "bike", "leaf"}

// The sections pages are made of, each drawn by a partial of its name in
// resources/views/sections. An editor adds, removes and orders them, in each
// language; their pictures in the editor are in public/previews.
var (
	Story = &schema.Block{
		Name: "story", Label: "Story", Preview: "/previews/story.svg",
		Help: "Who you are: a heading and a few lines beside two photographs.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.LongText("text", schema.Required, schema.Max(900), schema.Help("An empty line starts a new paragraph.")),
			schema.Text("signature", schema.Max(80), schema.Help("The names of the people who run the house.")),
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("House"), schema.Help("The large photograph, upright.")),
			schema.Media("second_image", schema.Accept("image/*"), schema.UploadFolder("House"), schema.Label("Small photograph"), schema.Help("Set over the corner of the first.")),
		},
	}
	RoomList = &schema.Block{
		Name: "rooms", Label: "Rooms", Preview: "/previews/rooms.svg",
		Help: "Every published room, in its order, with its photograph, colour and rate.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.LongText("text", schema.Max(300)),
		},
	}
	Day = &schema.Block{
		Name: "day", Label: "A day here", Preview: "/previews/day.svg",
		Help: "Moments of a day at the house, each with a time, a line and a photograph.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.Group("moments", []*schema.Field{
				schema.Text("time", schema.Required, schema.Max(20), schema.Help("Such as “8.30” or “After supper”.")),
				schema.LongText("text", schema.Required, schema.Max(200)),
				schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("House")),
				schema.Link("link", schema.Help("A page that says more, such as Breakfast.")),
			}, schema.MinItems(2), schema.MaxItems(4)),
		},
	}
	Included = &schema.Block{
		Name: "included", Label: "In every stay", Preview: "/previews/included.svg",
		Help: "What every guest gets, each with a small drawing.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120), schema.Help("For screen readers; the page shows the list alone.")),
			schema.Group("items", []*schema.Field{
				schema.Select("icon", Icons, schema.Default("leaf")),
				schema.Text("text", schema.Required, schema.Max(60)),
			}, schema.MinItems(2), schema.MaxItems(12)),
		},
	}
	Guests = &schema.Block{
		Name: "guests", Label: "What guests say", Preview: "/previews/guests.svg",
		Help: "One quotation set large and up to three beside it. Use what guests wrote, with their leave.",
		Fields: []*schema.Field{
			schema.LongText("quote", schema.Required, schema.Max(240)),
			schema.Text("by", schema.Max(80), schema.Help("Such as “Margaret and Phil, the Mill, October”.")),
			schema.Group("more", []*schema.Field{
				schema.LongText("quote", schema.Required, schema.Max(240)),
				schema.Text("by", schema.Max(80)),
			}, schema.Label("More quotations"), schema.MaxItems(3)),
		},
	}
	Arriving = &schema.Block{
		Name: "arriving", Label: "Getting here", Preview: "/previews/arriving.svg",
		Help: "How to reach the house, beside a map or a photograph. The menu's “Getting here” leads to it.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.Group("ways", []*schema.Field{
				schema.Text("by", schema.Required, schema.Max(30), schema.Help("Such as “By train”.")),
				schema.LongText("text", schema.Required, schema.Max(240)),
			}, schema.MinItems(1), schema.MaxItems(6)),
			schema.Media("image", schema.Accept("image/*"), schema.UploadFolder("House"), schema.Help("Leave empty for the drawn map of the demo, in resources/views/partials/map.html.")),
		},
	}
	Questions = &schema.Block{
		Name: "questions", Label: "Questions", Preview: "/previews/questions.svg",
		Help: "What people ask before they book, each opening on a click.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.LongText("text", schema.Max(300)),
			schema.Group("items", []*schema.Field{
				schema.Text("question", schema.Required, schema.Max(160)),
				schema.LongText("answer", schema.Required, schema.Max(800)),
			}, schema.MinItems(1), schema.MaxItems(12)),
		},
	}
	Closing = &schema.Block{
		Name: "closing", Label: "Last word", Preview: "/previews/closing.svg",
		Help: "A photograph across the page with a few words and the button to book.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(80)),
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("House")),
		},
	}
	Text = &schema.Block{
		Name: "text", Label: "Text", Preview: "/previews/text.svg",
		Help: "Paragraphs, headings and lists.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.RichText("body", schema.Required, schema.AllowImages, schema.UploadFolder("Pages")),
		},
	}
	Split = &schema.Block{
		Name: "split", Label: "Picture and text", Preview: "/previews/split.svg",
		Help: "A photograph beside a heading and a few lines.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.RichText("body", schema.Required),
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Pages")),
			schema.Select("side", []string{"left", "right"}, schema.Default("left"), schema.Label("Picture side"), schema.Help("Where the photograph is on wide screens.")),
			schema.Link("link", schema.Label("Button")),
		},
	}
	List = &schema.Block{
		Name: "list", Label: "List", Preview: "/previews/list.svg",
		Help: "Things with a name and a line each, such as what is for breakfast or walks from the door.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Required, schema.Max(120)),
			schema.LongText("text", schema.Max(300)),
			schema.Group("items", []*schema.Field{
				schema.Text("title", schema.Required, schema.Max(80)),
				schema.LongText("text", schema.Max(240)),
				schema.Text("note", schema.Max(40), schema.Help("At the end of the line, such as “2 miles” or “in season”.")),
			}, schema.MinItems(1), schema.MaxItems(16)),
		},
	}
	Photos = &schema.Block{
		Name: "photos", Label: "Photographs", Preview: "/previews/photos.svg",
		Help: "Two to six photographs side by side.",
		Fields: []*schema.Field{
			schema.Text("heading", schema.Max(120)),
			schema.Group("items", []*schema.Field{
				schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Pages")),
				schema.Text("caption", schema.Max(120)),
			}, schema.MinItems(2), schema.MaxItems(6)),
		},
	}
)

// blocks are the sections every page may have, and sections the field that
// holds them: a whole list in each language, so a page may say more, or
// less, in one than in another.
var blocks = []*schema.Block{Story, RoomList, Day, Included, Guests, Arriving, Questions, Text, Split, List, Photos, Closing}

func sections() *schema.Field {
	return schema.Blocks("sections", blocks, schema.PageLayout, schema.Localized, schema.MaxItems(20), schema.Section("Sections"))
}
