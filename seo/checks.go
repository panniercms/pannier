package seo

// The editor's search engine checks (ADR 0033, section 6): a short, fixed
// list of suggestions shown in the Search engines card. None blocks a save
// or a publish, and there is no score. pannier's Site.Checks turns any of
// them off by these names.
const (
	// CheckTitle: the page has no title at all.
	CheckTitle = "title"
	// CheckDuplicateTitle and CheckDuplicateDescription: another published
	// record of the collection, in the same locale, has the same title or
	// description.
	CheckDuplicateTitle       = "duplicate_title"
	CheckDuplicateDescription = "duplicate_description"
	// CheckDescription: no description and nothing to fall back to.
	CheckDescription = "description"
	// CheckShareImage: no share image, one smaller than 1200 by 630, or
	// one without alt text.
	CheckShareImage = "share_image"
	// CheckAltText: an image in a media or rich text field has no alt
	// text. Empty alt text marks a decorative image, which passes.
	CheckAltText = "alt_text"
	// CheckHidden: a published page, or one about to be, asks search
	// engines to leave it out.
	CheckHidden = "hidden"
	// CheckCanonical: the canonical URL is another page (information).
	CheckCanonical = "canonical"
	// CheckURLChange: publishing moves the page to a new address.
	CheckURLChange = "url_change"
	// CheckSameURL: another page has the same address, or a redirect
	// leaves from it.
	CheckSameURL = "same_url"
)

// Checks lists the checks' names, in the order the editor shows them.
var Checks = []string{
	CheckTitle, CheckDuplicateTitle, CheckDescription, CheckDuplicateDescription, CheckShareImage,
	CheckAltText, CheckHidden, CheckCanonical, CheckURLChange, CheckSameURL,
}
