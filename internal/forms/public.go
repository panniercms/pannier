package forms

import (
	"sync"

	"github.com/panniercms/pannier/schema"
)

// What package pannier/forms, which sites import, and the root share
// without adding names to pannier/forms (ADR 0054, step 6).

// provided records the collections pannier/forms' Collection returned, so
// the root tells them from a site's own collection called "forms".
var provided sync.Map

// Provide records c as a collection pannier/forms' Collection returned.
func Provide(c *schema.Collection) { provided.Store(c, true) }

// Provided reports whether c is a collection Provide recorded.
func Provided(c *schema.Collection) bool {
	if c == nil {
		return false
	}
	_, ok := provided.Load(c)
	return ok
}

// CaptchaKey is the key of a failed captcha in a submit's errors.
const CaptchaKey = "_captcha"

// View is what a published form (pannier/forms' Form) needs from the
// root to render itself and a site does not set: the visitor messages
// with the application's, the visitor's locale with its fallbacks, and
// where the captcha script is served.
type View struct {
	Messages Messages
	Chain    []string
	Script   string
	// FilesScript is the address of the script that checks files before a
	// form is sent; MaxFileSize and MaxUpload are the site's limits on one
	// file and on a submission's files (forms.Config).
	FilesScript            string
	MaxFileSize, MaxUpload int64
}

// Attach gives form, a *Form of pannier/forms that the root built, its
// View, and links each of its controls to it. pannier/forms sets it when
// it loads: a Form keeps them in fields of its own, which only
// pannier/forms can set. The root imports pannier/forms, so it is always
// set.
var Attach func(form any, v View)
