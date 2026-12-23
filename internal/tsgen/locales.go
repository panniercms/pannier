package tsgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/panniercms/pannier/internal/openapi"
	"github.com/panniercms/pannier/schema"
)

// Content localisation (ADR 0029). Only applications with localized
// fields get these types, so the others' output is unchanged.

func usesLocales(reg *schema.Registry) bool {
	for _, c := range reg.Collections() {
		if c.IsLocalized() {
			return true
		}
	}
	return false
}

// writeLocales declares Locale and the helpers that localized records use.
func writeLocales(b *strings.Builder, reg *schema.Registry) {
	codes := make([]string, len(reg.LocaleCodes()))
	for i, code := range reg.LocaleCodes() {
		codes[i] = strconv.Quote(code)
	}
	fmt.Fprintf(b, `
/** A locale content is written in. The default is %s. */
export type Locale = %s;

/** What a record of a collection with localized fields has besides its fields. */
export interface LocaleFields {
    /** The locale the localized fields are in. */
    _locale: Locale;
    /** The locales the record has values in, the default always among them. */
    _locales: Locale[];
    /** The localized fields whose value comes from another locale than the one asked for, and that locale; default for a site string that reads as its default. */
    _fallback: { [field: string]: Locale | 'default' };
}

/** A localized field's values in every locale, as ?locale=* returns them. Null is a missing translation. */
export type ByLocale<T> = { [L in Locale]: T | null };

/** Record type T as ?locale=* returns it: its localized fields K by locale. */
export type AllLocales<T, K extends keyof T> = Omit<T, K | '_locale' | '_fallback'> & { _locale: '*' } & { [P in K]: ByLocale<NonNullable<T[P]>> };

/** Input type T as ?locale=* takes it: a locale left out keeps its values, and null removes one. */
export type AllLocalesInput<T, K extends keyof T> = Omit<T, K> & { [P in K]?: Partial<ByLocale<NonNullable<T[P]>>> };
`, reg.DefaultLocale(), strings.Join(codes, " | "))
}

// localeExtends is what a record interface of c extends besides
// SystemFields.
func localeExtends(c *schema.Collection) string {
	if c.IsLocalized() {
		return ", LocaleFields"
	}
	return ""
}

// writeAllLocales declares c's types for ?locale=*.
func writeAllLocales(b *strings.Builder, c *schema.Collection) {
	if !c.IsLocalized() {
		return
	}
	name := openapi.TypeName(c)
	var names []string
	for _, f := range c.LocalizedFields() {
		names = append(names, strconv.Quote(f.Name))
	}
	fmt.Fprintf(b, "\n/** The localized fields of %s, which hold a value per locale. */\n", strings.ToLower(c.Singular))
	fmt.Fprintf(b, "export type %sLocalized = %s;\n", name, strings.Join(names, " | "))
	fmt.Fprintf(b, "export type %sAllLocales = AllLocales<%s, %sLocalized>;\n", name, name, name)
	if c.Drafts {
		fmt.Fprintf(b, "export type %sDraftAllLocales = AllLocales<%sDraft, %sLocalized>;\n", name, name, name)
	}
	fmt.Fprintf(b, "export type %sAllLocalesInput = AllLocalesInput<%sInput, %sLocalized>;\n", name, name, name)
}
