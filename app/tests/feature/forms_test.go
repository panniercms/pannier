package feature_test

import (
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"
)

// A page with a form section renders pannier::form, which posts to
// Pannier's web route without JavaScript (ADR 0034, section 8).

func contactPage(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	text := func(s string) map[string]any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": s}}}}}
	}
	form, err := sys.Collection("forms").Create(ctx, map[string]any{
		"title": "Write to us", "slug": "contact", "submit_label": "Send message",
		"confirmation_message": text("Thanks, we got your message."),
		"fields": []any{
			map[string]any{"_type": "form_text", "name": "name", "label": "Your name", "required": true, "help": "As you would like us to call you."},
			map[string]any{"_type": "form_email", "name": "email", "label": "Email", "required": true},
			map[string]any{"_type": "form_select", "name": "topic", "label": "Topic", "display": "radio",
				"options": []any{map[string]any{"value": "hello", "label": "Saying hello"}, map[string]any{"value": "help", "label": "Asking for help"}}},
			map[string]any{"_type": "form_textarea", "name": "message", "label": "Message", "required": true},
			map[string]any{"_type": "form_consent", "name": "privacy", "label": "I agree", "required": true, "text": text("We keep your message for six months.")},
		},
		"_publish": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("pages").Create(ctx, map[string]any{
		"title": "Contact", "slug": "contact", "_publish": true,
		"sections": []any{map[string]any{"_type": "form", "form": form["id"]}},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAContactPageTakesSubmissionsWithoutJavaScript(t *testing.T) {
	client := newSite(t)
	contactPage(t, client)

	page := client.Get("/pages/contact").AssertOK().
		AssertSee("Write to us").
		AssertSeeHTML(`<label for="pannier-form-contact-name">Your name <span class="pannier-required">(required)</span></label>`).
		AssertSeeHTML(`<p class="pannier-help" id="pannier-form-contact-name-help">As you would like us to call you.</p>`).
		AssertSeeHTML(`<legend>Topic</legend>`).
		AssertSee("Send message")
	if !strings.Contains(page.Body, `name="_token"`) {
		t.Fatal("no CSRF field")
	}

	// A wrong answer comes back to the page, tied to its field.
	browser := client.From("/pages/contact").WithoutRedirects()
	browser.Post("/forms/contact", url.Values{"_form": {"pannier-form-contact"}, "email": {"nope"}, "name": {"Ada"}}).
		AssertRedirect("/pages/contact")
	browser.Get("/pages/contact").AssertOK().
		AssertSee("There is a problem").
		AssertSeeHTML(`<a href="#pannier-form-contact-email">Email: Enter an email address, such as ada@example.com.</a>`).
		AssertSeeHTML(`aria-describedby="pannier-form-contact-email-error" aria-invalid="true" autofocus`).
		AssertSeeHTML(`value="Ada"`)

	browser.Post("/forms/contact", url.Values{
		"_form": {"pannier-form-contact"}, "name": {"Ada"}, "email": {"ada@example.com"}, "topic": {"hello"},
		"message": {"Hello there"}, "privacy": {"0", "1"},
	}).AssertRedirect("/pages/contact")
	browser.Get("/pages/contact").AssertOK().AssertSee("Thanks, we got your message.").AssertDontSee("Send message")
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
}
