import { usePage } from '@inertiajs/react';

import type { ContentLocale, PannierRecord, SharedProps } from '@/types';

// Content locales (ADR 0029): the languages a site's content is written
// in, not the admin's own language (lib/i18n.ts). The locale on view is in
// the address, ?locale=el, beside the list's view (lib/paths.ts), so the
// table, the editor, its previous and next and its way back show the same
// one. A site with one locale has none, and nothing of this shows.

export interface ContentLocales {
    // More than one locale: the admin offers them.
    on: boolean;
    locales: ContentLocale[];
    // The default locale's code; empty without locales.
    defaultCode: string;
    // The locale on view, from the address; the default without one.
    current: string;
    // A locale's label, as written, or its code for one that is unknown.
    label: (code: string) => string;
}

export function useContentLocales(): ContentLocales {
    const { pannier } = usePage<SharedProps>().props;
    const locales = pannier.locales ?? [];
    const defaultCode = locales.find((l) => l.default)?.code ?? '';
    const asked = currentLocale();
    const current = locales.some((l) => l.code === asked) ? asked : defaultCode;
    return {
        on: locales.length > 1,
        locales,
        defaultCode,
        current,
        label: (code) => locales.find((l) => l.code === code)?.label ?? code,
    };
}

// currentLocale is ?locale= in the page's address, or "".
export function currentLocale(): string {
    if (typeof window === 'undefined') {
        return '';
    }
    return new URLSearchParams(window.location.search).get('locale') ?? '';
}

// localeQuery is "&locale=…" for a request made on behalf of the page,
// such as a search, or "".
export function localeQuery(): string {
    const code = currentLocale();
    return code ? `&locale=${encodeURIComponent(code)}` : '';
}

// withLocale returns the page's address with the content locale set; the
// default locale is left out, so its addresses stay as they were.
export function withLocale(code: string, defaultCode: string): string {
    const params = new URLSearchParams(window.location.search);
    if (code === defaultCode) {
        params.delete('locale');
    } else {
        params.set('locale', code);
    }
    const qs = params.toString();
    return `${window.location.pathname}${qs ? `?${qs}` : ''}`;
}

// fallbackOf maps each field of a record whose value came from another
// locale to that locale's code (_fallback, ADR 0029).
export function fallbackOf(record: PannierRecord | null | undefined): Record<string, string> {
    const value = (record as Record<string, unknown> | null | undefined)?._fallback;
    return value && typeof value === 'object' ? (value as Record<string, string>) : {};
}
