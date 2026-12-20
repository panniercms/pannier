package content

import (
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// Strings are what the templates themselves say, such as "Opening hours"
// or "What is included" (ADR 0040): each is written here in English, which
// the site shows in every language until an editor writes it in the admin,
// under Site strings. A template shows one with {{str "hours"}}, filling in a placeholder with
// {{str "rating" "rating" 5}}; Go code with
// pannier.From(r).Site().StringIn(r, "services", locale). A string added
// here works at once, in every language; `go run . pannier:migrate` gives it
// its column.
var Strings = sitestrings.Collection(
	sitestrings.String("skip_to_content", "Skip to content", schema.Label("Skip link"), schema.Section("Navigation"), schema.Help("The first link on every page, for keyboard users.")),
	sitestrings.String("menu", "Menu", schema.Section("Navigation"), schema.Help("The main menu's name for screen readers, and its button on phones.")),
	sitestrings.String("language", "Language", schema.Section("Navigation"), schema.Help("The name screen readers give the language switcher.")),
	sitestrings.String("breadcrumb", "Breadcrumb", schema.Section("Navigation"), schema.Help("The name screen readers give the links to the pages above a page.")),
	sitestrings.String("home", "Home", schema.Section("Navigation"), schema.Help("The first of the breadcrumbs on a service's page.")),
	sitestrings.String("services", "Services", schema.Section("Services"), schema.Help("The breadcrumb to the Services page, on a service's page.")),
	sitestrings.String("price", "Price", schema.Section("Services"), schema.Help("Beside a service's price, on its page.")),
	sitestrings.String("duration", "Takes", schema.Section("Services"), schema.Help("Beside how long a service takes, on its page.")),
	sitestrings.String("includes", "What is included", schema.Section("Services")),
	sitestrings.String("service_cta_title", "Thinking about {service}?", schema.Label("Call to action, heading"), schema.Section("Services"),
		schema.Help("At the foot of a service's page. {service} is the service's name. The button leads where the header button does (Site settings).")),
	sitestrings.String("service_cta_text", "Tell us a little about your business. We answer within two working days, and the first call is free.", schema.Label("Call to action, text"), schema.Section("Services"), sitestrings.Long),
	sitestrings.String("clients_say", "What clients say", schema.Section("Services"), schema.Help("Above the testimonials on a service's page.")),
	sitestrings.String("other_services", "Other services", schema.Section("Services")),
	sitestrings.String("figures", "In numbers", schema.Section("Blocks"), schema.Help("The name screen readers give the hero's figures.")),
	sitestrings.String("rating", "Rated {rating} out of 5", schema.Section("Blocks"), schema.Help("For screen readers, beside a testimonial's stars. {rating} is the number of stars.")),
	sitestrings.String("open", "Open {days}", schema.Label("Opening hours, on the picture"), schema.Section("Blocks"),
		schema.Help("On Calm's hero picture, from the first line of the opening hours. {days} are its days.")),
	sitestrings.String("visit", "Visit", schema.Section("Contact"), schema.Help("Above the address, on the Contact page and in the footer.")),
	sitestrings.String("write", "Write or call", schema.Section("Contact"), schema.Help("Above the email address and phone number.")),
	sitestrings.String("hours", "Opening hours", schema.Section("Contact")),
	sitestrings.String("map_link", "Open in a map", schema.Section("Contact"), schema.Help("The link to the address on a map.")),
	sitestrings.String("follow", "Follow", schema.Section("Footer"), schema.Help("Above the links to the business's profiles.")),
	sitestrings.String("footer_menu", "Studio", schema.Label("Footer menu"), schema.Section("Footer"), schema.Help("Above the footer menu, and its name for screen readers.")),
	sitestrings.String("copyright", "© {year} {site}.", schema.Section("Footer"), schema.Help("{year} is this year, {site} the site's name.")),
	sitestrings.String("made_with", "Made with Pannier.", schema.Label("Credit"), schema.Section("Footer")),
	sitestrings.String("untranslated_notice", "This page has not been translated yet, so parts of it are in English.", schema.Label("Untranslated page"), schema.Section("Pages"), sitestrings.Long,
		schema.Help("Shown above a page or service that has no text in the page's language yet.")),
	sitestrings.String("preview_notice", "Preview: this page shows the working copy, which may not be published yet.", schema.Section("Pages"), sitestrings.Long),
	sitestrings.String("not_found_title", "Page not found", schema.Label("Title"), schema.Section("Page not found")),
	sitestrings.String("not_found_text", "There is nothing at this address. It may have moved, or it may not be published yet. These may help:", schema.Label("Text"), schema.Section("Page not found"), sitestrings.Long),
	sitestrings.String("not_found_home", "Back to the home page", schema.Label("Link home"), schema.Section("Page not found")),
)
