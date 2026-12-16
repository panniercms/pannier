import { describe, expect, test } from 'vite-plus/test';

import { prefsKey, previewOpenFor, readPrefs, writePrefs, type PrefsStorage } from '@/lib/previewPrefs';

function memory(entries: Record<string, string> = {}): PrefsStorage & { data: Map<string, string> } {
    const data = new Map(Object.entries(entries));
    return {
        data,
        getItem: (k) => data.get(k) ?? null,
        setItem: (k, v) => void data.set(k, v),
        removeItem: (k) => void data.delete(k),
    };
}

describe('preview prefs', () => {
    test('the page layout and a chosen breakpoint move over, once', () => {
        const storage = memory({
            'pannier.pageLayout.u1': JSON.stringify(['pages', 'landing']),
            'pannier.preview': JSON.stringify({ breakpoint: 'tablet', width: 640 }),
        });
        const prefs = readPrefs(storage, 'u1');
        expect(prefs.open).toEqual({ pages: true, landing: true });
        expect(prefs.breakpoint).toBe('tablet');
        expect(storage.data.has('pannier.pageLayout.u1')).toBe(false);
        expect(storage.data.has('pannier.preview')).toBe(false);
        expect(JSON.parse(storage.data.get(prefsKey('u1'))!)).toMatchObject({ open: { pages: true } });
    });

    test('"fit the column", the old default, is not kept', () => {
        const storage = memory({ 'pannier.preview': JSON.stringify({ breakpoint: 'fit' }) });
        expect(readPrefs(storage, 'u1').breakpoint).toBeUndefined();
    });

    test('a page-layout collection opens by default until the user chooses', () => {
        const storage = memory();
        expect(previewOpenFor(readPrefs(storage, 'u1'), 'pages', true)).toBe(true);
        expect(previewOpenFor(readPrefs(storage, 'u1'), 'articles', false)).toBe(false);
        writePrefs(storage, 'u1', (p) => {
            p.open.pages = false;
            p.pane.pages = 420;
        });
        const prefs = readPrefs(storage, 'u1');
        expect(previewOpenFor(prefs, 'pages', true)).toBe(false);
        expect(prefs.pane.pages).toBe(420);
        // Another user's choices are their own.
        expect(previewOpenFor(readPrefs(storage, 'u2'), 'pages', true)).toBe(true);
    });

    test('broken or foreign values are dropped', () => {
        const storage = memory({
            [prefsKey('u1')]: JSON.stringify({ open: { pages: 'yes', a: true }, pane: { pages: -3, b: 400 } }),
        });
        const prefs = readPrefs(storage, 'u1');
        expect(prefs.open).toEqual({ a: true });
        expect(prefs.pane).toEqual({ b: 400 });
        expect(readPrefs(memory({ [prefsKey('u1')]: '{' }), 'u1').open).toEqual({});
    });
});
