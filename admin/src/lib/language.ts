import { en } from '@/locales/en';

import { setLocale } from './i18n';

// Starting the admin in its language (ADR 0036, section 3). The server
// writes the language in <html lang> and adds a preload of its catalogue
// (<link rel="preload" data-pannier-catalogue>), so the browser fetches it
// beside app.js. The admin waits for it and only then draws, so nothing
// shows in English first. English is built in and needs no fetch.

export type Fetcher = (url: string) => Promise<{ ok: boolean; status: number; json: () => Promise<unknown> }>;

// loadLanguage switches t() to tag's catalogue at href and returns the
// language the admin is now in: tag, or English when there is no
// catalogue to fetch or the fetch fails. A failure is logged, never shown
// as a blank page.
export async function loadLanguage(tag: string, href: string | null, fetcher: Fetcher = fetch): Promise<string> {
    if (tag === '' || tag === 'en') {
        setLocale('en', en);
        return 'en';
    }
    try {
        if (!href) {
            throw new Error('the page names no catalogue');
        }
        const res = await fetcher(href);
        if (!res.ok) {
            throw new Error(`the server answered ${res.status}`);
        }
        const catalogue = await res.json();
        if (!catalogue || typeof catalogue !== 'object' || Array.isArray(catalogue)) {
            throw new Error('the catalogue is not an object');
        }
        setLocale(tag, catalogue as Record<string, unknown>);
        return tag;
    } catch (err) {
        console.error(`The admin could not load its ${tag} messages, so it is in English:`, err);
        setLocale('en', en);
        return 'en';
    }
}

// boot loads the page's language, then draws the admin with render.
export async function boot(
    root: { lang: string; dir: string },
    href: string | null,
    render: () => unknown,
    fetcher?: Fetcher,
): Promise<void> {
    const shown = await loadLanguage(root.lang, href, fetcher);
    if (shown !== root.lang) {
        // The page is in English after all: say so to the browser.
        root.lang = shown;
        root.dir = 'ltr';
    }
    await render();
}
