// The admin's interface languages (ADR 0036): one entry per catalogue in
// this directory, and the one place that lists them. The build writes this
// list to dist/locales/index.json, so the server reads the same one, and
// every catalogue but English to dist/locales/<tag>.json (scripts/catalogues.ts).
//
// - tag: a BCP 47 tag in canonical form, the catalogue's file name.
// - name: the language's name in itself, written by hand and capitalised as
//   a picker shows it (Intl.DisplayNames varies by browser).
// - dir: "ltr" or "rtl".
//
// The catalogues besides English are translated with AI and are final;
// corrections are welcome (ADR 0036, note of 2026-12-15; docs/translating.md).
//
// Adding a language: add its catalogue and a line here (docs/translating.md).

export interface Language {
    tag: string;
    name: string;
    dir: 'ltr' | 'rtl';
}

export const languages = [
    { tag: 'en', name: 'English', dir: 'ltr' },
    { tag: 'de', name: 'Deutsch', dir: 'ltr' },
    { tag: 'fr', name: 'Français', dir: 'ltr' },
    { tag: 'it', name: 'Italiano', dir: 'ltr' },
    { tag: 'es', name: 'Español', dir: 'ltr' },
    { tag: 'pl', name: 'Polski', dir: 'ltr' },
    { tag: 'ro', name: 'Română', dir: 'ltr' },
    { tag: 'nl', name: 'Nederlands', dir: 'ltr' },
    { tag: 'ru', name: 'Русский', dir: 'ltr' },
    { tag: 'uk', name: 'Українська', dir: 'ltr' },
    { tag: 'el', name: 'Ελληνικά', dir: 'ltr' },
    { tag: 'pt-PT', name: 'Português', dir: 'ltr' },
    { tag: 'hu', name: 'Magyar', dir: 'ltr' },
    { tag: 'cs', name: 'Čeština', dir: 'ltr' },
] as const satisfies readonly Language[];
