package forms

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Placeholders fills an editor's text, such as a notification's subject:
// {form}, {site}, {date} and a field's name in braces become their values
// (ADR 0034, section 5). They are replaced once, in one pass, so a value
// that holds "{email}" is not expanded again; an unknown name stays as
// written. They are not templates: editors never write code that runs.
func Placeholders(text string, values map[string]string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(text, '{')
		if open < 0 {
			break
		}
		end := strings.IndexByte(text[open:], '}')
		if end < 0 {
			break
		}
		name := text[open+1 : open+end]
		b.WriteString(text[:open])
		if v, ok := values[name]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(text[open : open+end+1])
		}
		text = text[open+end+1:]
	}
	b.WriteString(text)
	return b.String()
}

// Line makes text safe for one line of an email header, a subject or a
// Reply-To name: line breaks and other control characters become a
// space, runs of spaces one space, and the result is cut at MaxSubject
// characters (ADR 0034, section 5). Laravel Go refuses control characters
// in names and encodes subjects itself; this keeps subjects readable.
func Line(text string) string {
	var b strings.Builder
	space := false
	for _, r := range text {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == 0x2028 || r == 0x2029 {
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) > MaxSubject {
		out = string([]rune(out)[:MaxSubject-1]) + "…"
	}
	return out
}

// Cell makes a value safe for a CSV cell that a spreadsheet opens: one
// that starts with =, +, -, @, a tab or a carriage return gets a ' in
// front, so it cannot run as a formula (ADR 0034, section 13).
func Cell(value string) string {
	if value == "" {
		return value
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	return value
}

// Display writes a stored answer as text: a list joined with commas, a
// consent as yes or no, a box as yes or no in the given words.
func Display(v any, yes, no string) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return yes
		}
		return no
	case []string:
		return strings.Join(t, ", ")
	case []any:
		parts := make([]string, 0, len(t))
		for _, it := range t {
			parts = append(parts, Display(it, yes, no))
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		if given, ok := t["given"].(bool); ok {
			return Display(given, yes, no)
		}
	case float64:
		return formatNumber(t)
	}
	return fmt.Sprint(v)
}

// Empty reports whether a stored answer holds nothing: no value, an empty
// string or an empty list.
func Empty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	case []string:
		return len(t) == 0
	}
	return false
}
