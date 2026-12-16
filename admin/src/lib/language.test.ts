import { afterEach, expect, test, vi } from 'vite-plus/test';

import { formatList, formatLocale, formatLocaleFor, locale, setLocale, t } from './i18n';
import { boot, loadLanguage, type Fetcher } from './language';

// Loading the interface language (ADR 0036, section 3) and the format
// locale (section 5).

const greek = { 'shell.home': 'Αρχική', 'login.submit': 'Σύνδεση' };

const serving =
    (body: unknown, status = 200): Fetcher =>
    () =>
        Promise.resolve({ ok: status < 300, status, json: () => Promise.resolve(body) });

afterEach(() => {
    setLocale('en');
    vi.restoreAllMocks();
});

test('the first render is in the chosen language', async () => {
    const root = { lang: 'el', dir: 'ltr' };
    let firstRender = '';
    await boot(
        root,
        '/vendor/pannier/locales/el.json?id=1',
        () => {
            firstRender = t('shell.home');
        },
        serving(greek),
    );
    expect(firstRender).toBe('Αρχική');
    expect(locale()).toBe('el');
    expect(root.lang).toBe('el');
});

test('nothing draws before the catalogue has arrived', async () => {
    let arrive: () => void = () => {};
    const slow: Fetcher = () =>
        new Promise((resolve) => {
            arrive = () => resolve({ ok: true, status: 200, json: () => Promise.resolve(greek) });
        });
    const render = vi.fn();
    const started = boot({ lang: 'el', dir: 'ltr' }, '/el.json', render, slow);
    await Promise.resolve();
    expect(render).not.toHaveBeenCalled();
    arrive();
    await started;
    expect(render).toHaveBeenCalledOnce();
});

test('a failed fetch falls back to English, says so, and still draws', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    const root = { lang: 'el', dir: 'ltr' };
    const render = vi.fn(() => t('shell.home'));
    await boot(root, '/el.json', render, () => Promise.reject(new Error('offline')));
    expect(render).toHaveReturnedWith('Dashboard');
    expect(locale()).toBe('en');
    expect(root.lang).toBe('en');
    expect(error).toHaveBeenCalledOnce();
});

test('an error status or a page without a catalogue falls back to English', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    expect(await loadLanguage('el', '/el.json', serving({}, 404))).toBe('en');
    expect(await loadLanguage('el', '/el.json', serving(['not', 'an', 'object']))).toBe('en');
    expect(await loadLanguage('el', null, serving(greek))).toBe('en');
});

test('English needs no fetch', async () => {
    const fetcher = vi.fn(serving(greek));
    expect(await loadLanguage('en', null, fetcher)).toBe('en');
    expect(fetcher).not.toHaveBeenCalled();
});

test('a key the catalogue lacks falls back to English', async () => {
    await loadLanguage('el', '/el.json', serving(greek));
    expect(t('login.submit')).toBe('Σύνδεση');
    expect(t('login.remember')).toBe('Keep me signed in on this device');
});

test('the format locale takes the region from the browser', () => {
    expect(formatLocaleFor('en', ['en-GB', 'en'])).toBe('en-GB');
    expect(formatLocaleFor('en', ['de-DE'])).toBe('en');
    expect(formatLocaleFor('en', [])).toBe('en');
    expect(formatLocaleFor('pt-PT', ['pt-BR', 'en'])).toBe('pt-BR');
    expect(formatLocaleFor('el', ['de', 'el-GR'])).toBe('el-GR');
    expect(formatLocaleFor('de', ['de-at'])).toBe('de-AT');
    expect(formatLocaleFor('el', ['not a tag', 'el-CY'])).toBe('el-CY');
});

test('setLocale sets the format locale, and an explicit one wins', () => {
    setLocale('en', {}, 'en-GB');
    expect(formatLocale()).toBe('en-GB');
    expect(locale()).toBe('en');
});

test('lists are written in the interface language', () => {
    setLocale('en', {}, 'en-GB');
    expect(formatList(['title', 'slug', 'body'])).toBe('title, slug, and body');
    expect(formatList(['draft', 'published'], 'disjunction')).toBe('draft or published');
    setLocale('el', greek, 'el');
    expect(formatList(['α', 'β', 'γ'])).toBe('α, β και γ');
});
