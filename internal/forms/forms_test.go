package forms_test

import (
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/schema"
)

func definition() *forms.Definition {
	rec := map[string]any{
		"id": "0192-form", "slug": "apply", "title": "Apply", "_version": int64(3), "status": "open",
		"fields": []any{
			map[string]any{"_type": "form_text", "name": "name", "label": "Name", "required": true, "max_length": 5},
			map[string]any{"_type": "form_email", "name": "email", "label": "Email"},
			map[string]any{"_type": "form_textarea", "name": "about", "label": "About"},
			map[string]any{"_type": "form_number", "name": "age", "label": "Age", "min": "18", "max": "99"},
			map[string]any{"_type": "form_number", "name": "height", "label": "Height", "decimals": 2},
			map[string]any{"_type": "form_select", "name": "team", "label": "Team", "required": true,
				"options": []any{map[string]any{"value": "a", "label": "A"}, map[string]any{"value": "b", "label": "B"}}},
			map[string]any{"_type": "form_select", "name": "days", "label": "Days", "display": "checkboxes",
				"options": []any{map[string]any{"value": "mon", "label": "Mon"}, map[string]any{"value": "tue", "label": "Tue"}}},
			map[string]any{"_type": "form_checkbox", "name": "news", "label": "News"},
			map[string]any{"_type": "form_checkbox", "name": "adult", "label": "Adult", "required": true},
			map[string]any{"_type": "form_date", "name": "start", "label": "Start", "min": "2026-01-01", "max": "2026-12-31"},
			map[string]any{"_type": "form_date", "name": "visit", "label": "Visit", "not_in_past": true},
			map[string]any{"_type": "form_consent", "name": "privacy", "label": "Privacy", "required": true,
				"text": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "I agree."}}}}}},
			map[string]any{"_type": "form_message", "text": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Thanks."}}}}}},
		},
	}
	d := forms.Parse(rec)
	return &d
}

var check = forms.Check{Now: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC), Messages: forms.DefaultMessages, Chain: []string{"en"}}

func valid() map[string]any {
	return map[string]any{
		"name": "Ada", "email": "ada@example.com", "about": "Hi", "age": "42", "height": "1.75",
		"team": "a", "days": []any{"tue", "mon"}, "news": "0", "adult": []any{"0", "1"},
		"start": "2026-03-01", "visit": "2026-06-02", "privacy": "1",
	}
}

func TestEveryBlockTypeAcceptsAValidAnswer(t *testing.T) {
	d := definition()
	values, errs := d.Validate(valid(), check)
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs.Map())
	}
	if values["age"] != int64(42) || values["height"] != "1.75" || values["news"] != false || values["adult"] != true {
		t.Fatalf("values %#v", values)
	}
	if days, _ := values["days"].([]string); strings.Join(days, ",") != "mon,tue" {
		t.Fatalf("days %v, want in the options' order", values["days"])
	}
	consent, _ := values["privacy"].(map[string]any)
	if consent["given"] != true || consent["text"] != "I agree." || consent["at"] != "2026-06-01T12:00:00Z" {
		t.Fatalf("consent %v", consent)
	}
	if _, ok := values["message"]; ok {
		t.Fatal("a message block took a value")
	}
	data, err := d.Encode(values)
	if err != nil || !strings.HasPrefix(string(data), `{"name":"Ada","email":`) {
		t.Fatalf("encoded %s, %v", data, err)
	}
}

func TestEveryBlockTypeRefusesAnInvalidAnswer(t *testing.T) {
	cases := []struct {
		field string
		value any
		want  string
	}{
		{"name", "", "This field is required."},
		{"name", "Adalovelace", "Use at most 5 characters."},
		{"email", "ada", "Enter an email address, such as ada@example.com."},
		{"age", "twelve", "Enter a whole number."},
		{"age", "12", "Enter a number of at least 18."},
		{"age", "120", "Enter a number of at most 99."},
		{"height", "1.755", "Use at most 2 digits after the point."},
		{"team", "c", "Choose one of the options."},
		{"team", "", "Choose one of the options."},
		{"days", []any{"wed"}, "Choose one of the options."},
		{"adult", "0", "Tick this box to continue."},
		{"start", "2025-12-31", "Enter a date on or after 2026-01-01."},
		{"start", "2027-01-01", "Enter a date on or before 2026-12-31."},
		{"start", "March", "Enter a date, such as 2026-03-01."},
		{"visit", "2026-05-31", "Enter a date that is not in the past."},
		{"privacy", "0", "You need to agree to continue."},
		{"nickname", "x", "This form has no field named nickname."},
	}
	for _, c := range cases {
		in := valid()
		in[c.field] = c.value
		_, errs := definition().Validate(in, check)
		got := errs.Map()[c.field]
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s = %v: %v, want %q", c.field, c.value, got, c.want)
		}
	}
}

func TestAFieldsOwnMessageReplacesTheDefault(t *testing.T) {
	d := definition()
	d.Fields[0].ErrorMessage = "Tell us your name."
	in := valid()
	in["name"] = ""
	_, errs := d.Validate(in, check)
	if got := errs.Map()["name"]; len(got) != 1 || got[0] != "Tell us your name." {
		t.Fatalf("%v", got)
	}
}

func TestMessagesFollowTheChainThenEnglish(t *testing.T) {
	m := forms.DefaultMessages.With(forms.Messages{
		"de": {forms.MsgRequired: "Pflichtfeld."},
		"sv": {forms.MsgRequired: "Obligatoriskt."},
	})
	if got := m.Text([]string{"de-AT", "el"}, forms.MsgRequired); got != "Pflichtfeld." {
		t.Fatalf("de-AT: %q", got)
	}
	if got := m.Text([]string{"de-AT", "el"}, forms.MsgChoose); got != "Bitte wählen Sie eine der Optionen." {
		t.Fatalf("keeps the rest of German: %q", got)
	}
	if got := m.Text([]string{"sv-FI", "el"}, forms.MsgRequired); got != "Obligatoriskt." {
		t.Fatalf("sv-FI: %q", got)
	}
	if got := m.Text([]string{"sv-FI", "el"}, forms.MsgChoose); got != "Επιλέξτε μία από τις επιλογές." {
		t.Fatalf("falls to el: %q", got)
	}
	if got := m.Text([]string{"sv"}, forms.MsgTooMany, "count", 5); got != "Too many submissions. Try again in 5 minutes." {
		t.Fatalf("English plural: %q", got)
	}
}

func TestCompileGivesTheSchemasRules(t *testing.T) {
	c := definition().Compile()
	if c.Field("name") == nil || c.Field("days") != nil || c.Field("message") != nil {
		t.Fatalf("compiled fields: %v", c.Fields)
	}
	if c.Field("height").Kind != schema.KindDecimal || c.Field("age").Kind != schema.KindInteger {
		t.Fatal("numbers compile to their kinds")
	}
}

func TestPlaceholdersAreReplacedOnceAndLinesAreCleaned(t *testing.T) {
	got := forms.Placeholders("{form}: {name} {unknown}", map[string]string{"form": "Contact", "name": "{form} Eve"})
	if got != "Contact: {form} Eve {unknown}" {
		t.Fatalf("%q", got)
	}
	if got := forms.Line("A\r\nBcc: x@example.com\t\x00B"); got != "A Bcc: x@example.com B" {
		t.Fatalf("%q", got)
	}
	if got := forms.Line(strings.Repeat("é", 300)); len([]rune(got)) != forms.MaxSubject {
		t.Fatalf("%d runes", len([]rune(got)))
	}
}

func TestCellsCannotRunAsFormulas(t *testing.T) {
	for in, want := range map[string]string{
		"=SUM(A1)": "'=SUM(A1)", "+1": "'+1", "-1": "'-1", "@x": "'@x", "\tx": "'\tx", "\rx": "'\rx", "plain": "plain", "": "",
	} {
		if got := forms.Cell(in); got != want {
			t.Errorf("Cell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChecksOnAForm(t *testing.T) {
	values := map[string]any{
		"fields": []any{
			map[string]any{"_type": "form_consent", "name": "privacy", "label": "P", "default": true},
			map[string]any{"_type": "form_select", "name": "topic", "label": "T", "options": []any{
				map[string]any{"value": "a", "label": "A"}, map[string]any{"value": "a", "label": "B"},
			}},
		},
		"confirmation": "redirect", "redirect_url": "https://example.com/thanks",
		"redirect_record": map[string]any{"type": "record", "collection": "pages", "id": "1"},
	}
	problems := forms.CheckForm(values, true)
	fields := map[string]bool{}
	for _, p := range problems {
		fields[p.Field] = true
	}
	for _, want := range []string{"fields.0.default", "fields.1.options.1.value", "redirect_url"} {
		if !fields[want] {
			t.Errorf("no problem on %s: %v", want, problems)
		}
	}
}

func TestLocalesMustShareTheStructure(t *testing.T) {
	en := []map[string]any{{"_type": "form_text", "name": "name", "label": "Name"}, {"_type": "form_email", "name": "email", "label": "Email"}}
	fr := []map[string]any{{"_type": "form_text", "name": "name", "label": "Nom"}, {"_type": "form_email", "name": "email", "label": "Email"}}
	if m := forms.CheckLocale(en, fr, "English", "French"); !m.IsZero() {
		t.Fatalf("labels may differ: %v", m)
	}
	fr[1]["required"] = true
	if m := forms.CheckLocale(en, fr, "English", "French"); m.Key != "server.forms.localeDiffers" {
		t.Fatalf("rules may not differ: %v", m)
	}
	if m := forms.CheckLocale(en, fr[:1], "English", "French"); m.Key != "server.forms.localeMissing" {
		t.Fatalf("a missing field: %v", m)
	}
}

func TestHoneypotNamesDifferPerForm(t *testing.T) {
	a, b := forms.HoneypotName("form-a"), forms.HoneypotName("form-b")
	if a == b || a != forms.HoneypotName("form-a") || !forms.ValidName(a) {
		t.Fatalf("%q, %q", a, b)
	}
}

// The captcha's messages are shipped, in Greek as in English.
func TestTheCaptchaMessagesAreTranslated(t *testing.T) {
	if got := forms.DefaultMessages.Text([]string{"el"}, forms.MsgCaptchaMissing); got != "Επιβεβαιώστε ότι δεν είστε ρομπότ." {
		t.Errorf("Greek captcha message: %q", got)
	}
}
