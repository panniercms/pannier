import { en, type Messages } from '@/locales/en';

// A tiny translation layer with no dependency. English is built in; the
// other languages' catalogues are fetched before the admin draws
// (lib/language.ts, ADR 0036).
//
//   t('document.save')                      -> "Save"
//   t('document.saved', { title })          -> "Saved “Home”"
//   t('list.selected', { count: 3 })        -> "3 selected"
//
// Messages are whole sentences with {name} placeholders. A message that
// depends on a number is an object with the plural categories of
// Intl.PluralRules ("one", "other", and for some languages "zero", "two",
// "few", "many"); it is picked by the `count` parameter. Never build a
// sentence from several translated fragments: word order differs between
// languages, so give the whole sentence its own message with parameters.
//
// See docs/translating.md.

export type MessageKey = keyof Messages;
export type Params = Record<string, string | number>;

// The language of the interface, chosen by the server (the user's choice,
// the browser's, the site's default) and set once before the first render.
// A key missing from its catalogue falls back to English.
let current = 'en';
let format = 'en';
let messages: Record<string, unknown> = en;
let rules = new Intl.PluralRules(current);

// setLocale switches the language of t() and of the Intl formatters. The
// format locale defaults to formatLocaleFor the browser's languages.
export function setLocale(locale: string, catalogue: Record<string, unknown> = en, formatIn?: string) {
    current = locale;
    messages = catalogue;
    rules = new Intl.PluralRules(locale);
    format = formatIn ?? formatLocaleFor(locale, browserLanguages());
}

// locale returns the interface language: messages, plurals and lists.
export function locale(): string {
    return current;
}

// formatLocale returns the locale dates, times and numbers are written in:
// the interface language with the browser's region (ADR 0036, section 5).
export function formatLocale(): string {
    return format;
}

// formatLocaleFor is the format locale for an interface language and the
// browser's languages, in order of preference: the first of them in the
// same language gives the region (en with en-GB formats as en-GB, pt-PT
// with pt-BR as pt-BR); with none, the interface language itself (en
// alone is US English). The server works it out the same way from
// Accept-Language (pannier.language.format).
export function formatLocaleFor(tag: string, preferred: readonly string[]): string {
    const language = baseLanguage(tag);
    for (const candidate of preferred) {
        if (language !== '' && baseLanguage(candidate) === language) {
            return Intl.getCanonicalLocales(candidate)[0] ?? tag;
        }
    }
    return tag;
}

function baseLanguage(tag: string): string {
    try {
        return new Intl.Locale(tag).language;
    } catch {
        return '';
    }
}

function browserLanguages(): readonly string[] {
    return typeof navigator === 'undefined' ? [] : (navigator.languages ?? [navigator.language]);
}

export function fill(text: string, params?: Params): string {
    if (!params) {
        return text;
    }
    return text.replace(/\{(\w+)\}/g, (whole, name: string) => {
        const value = params[name];
        return value === undefined ? whole : String(value);
    });
}

function pick(message: unknown, params?: Params): string | undefined {
    if (typeof message === 'string') {
        return message;
    }
    if (message && typeof message === 'object') {
        const forms = message as Record<string, string>;
        const count = params?.count;
        const category = typeof count === 'number' ? rules.select(count) : 'other';
        return forms[category] ?? forms.other;
    }
    return undefined;
}

// t looks a message up by key and fills its placeholders. A key missing from
// the current language falls back to English.
export function t(key: MessageKey, params?: Params): string {
    return fill(template(key, params), params);
}

// template returns the message with its placeholders still in it. Trans uses
// it to put markup (a <code> or a bold name) inside a translated sentence.
export function template(key: MessageKey, params?: Params): string {
    return pick(messages[key], params) ?? pick(en[key], params) ?? key;
}

// formatNumber writes a number in the format locale.
export function formatNumber(n: number, options?: Intl.NumberFormatOptions): string {
    return new Intl.NumberFormat(format, options).format(n);
}

// formatList joins words into a list in the interface language: "title,
// slug and body" as a conjunction, "draft or published" as a disjunction,
// "3 saves, 2 publishes" as units. Never join with a translated "and".
export function formatList(items: readonly string[], type: Intl.ListFormatType = 'conjunction'): string {
    return new Intl.ListFormat(current, { type, style: type === 'unit' ? 'short' : 'long' }).format(items);
}

// compare sorts words the admin sorts itself (the language picker) in the
// interface language's order.
export function compare(a: string, b: string): number {
    return new Intl.Collator(current).compare(a, b);
}
