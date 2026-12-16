package tests

import (
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/testkit"
)

// The text Go writes for editors, in their interface language (ADR 0036,
// phase 2). The Greek comes from the committed admin build
// (admin/dist/locales/el.json).

func TestAdminMessagesInTheEditorsLanguage(t *testing.T) {
	client := newClient(t)
	ada := browser(t, client, "ada@example.com", "admin")
	ada.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")

	// A flash after a change.
	id := newArticle(t, ada, "Hello")
	ada.From("/admin/collections/articles/"+id).PatchJSON("/admin/collections/articles/"+id, map[string]any{"title": "Γεια"}).
		AssertRedirect("/admin/collections/articles/" + id).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Αποθηκεύτηκε: Article.").Etc()
		})

	// Field errors from validation and from the database.
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "", "accent": "red"}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "Το πεδίο «title» είναι υποχρεωτικό.").
		AssertJSONPath("errors.accent.0", "Το πεδίο «accent» πρέπει να είναι χρώμα, όπως #1a2b3c.")
	ada.PostJSON("/admin/collections/articles", map[string]any{"title": "Γεια", "slug": "hello"}).AssertUnprocessable().
		AssertJSONPath("errors.slug.0", "Η τιμή του πεδίου «slug» χρησιμοποιείται ήδη.")

	// A refused delete: the author is still used.
	ada.PostJSON("/admin/collections/authors", map[string]any{"name": "Grace"}).AssertRedirectContains("/admin/collections/authors/")
	var author string
	ada.Get("/admin/collections/authors").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("list.page.data.0.id", func(v string) bool { author = v; return v != "" }).Etc()
	})
	ada.From("/admin/collections/articles/"+id).PatchJSON("/admin/collections/articles/"+id, map[string]any{"author": author}).AssertRedirect("/admin/collections/articles/" + id)
	ada.From("/admin/collections/authors/" + author).Delete("/admin/collections/authors/" + author).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "Αυτό το στοιχείο (author) χρησιμοποιείται ακόμη από 1 εγγραφή στη συλλογή Articles. Αλλάξτε ή διαγράψτε την πρώτα.").Etc()
		})

	// A permission refusal, with the action in the same language.
	viewer := browser(t, client, "vera@example.com", "viewer")
	viewer.PutJSON("/admin/account/language", map[string]any{"language": "el"}).AssertRedirect("/admin/account")
	viewer.From("/admin/collections/articles/" + id).Delete("/admin/collections/articles/" + id).
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "Ο ρόλος Viewer δεν μπορεί να διαγράψει articles.").Etc()
		})
	viewer.Get("/admin/collections/articles/" + id).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.can.delete.reason", "Ο ρόλος Viewer δεν μπορεί να διαγράψει articles.").Etc()
	})

	// The API answers in English, whoever asks and in whatever language.
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "admin")).WithHeader("Accept-Language", "el")
	api.PostJSON("/api/v1/articles", map[string]any{"title": ""}).AssertUnprocessable().
		AssertJSONPath("errors.title.0", "The title field is required.")
	api.DeleteJSON("/api/v1/authors/"+author).AssertConflict().
		AssertJSONPath("message", "This author is still used by 1 record in Articles. Change or delete those first.")
}

func TestAdminSignInMessagesInTheChosenLanguage(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	greek := client.NewBrowser().WithCookie(adminuiLanguageCookie, "el")

	// Laravel Go's rules on Pannier's own forms, and the failed sign-in.
	greek.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "", "password": ""}).AssertUnprocessable().
		AssertJSONPath("errors.email.0", "Το email είναι υποχρεωτικό.").
		AssertJSONPath("errors.password.0", "Ο κωδικός πρόσβασης είναι υποχρεωτικός.")
	greek.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "wrong-password"}).AssertUnprocessable().
		AssertJSONPath("errors.signIn.0", "Λάθος email ή κωδικός πρόσβασης.")

	// English is the same messages, word for word.
	client.NewBrowser().From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "wrong-password"}).
		AssertUnprocessable().AssertJSONPath("errors.signIn.0", "Wrong email or password.")
}
