import { useCallback, useState } from 'react';

// The editor's Preview choices (ADR 0032, note of 2026-12-15), per user and
// kept in this browser, as the admin keeps its other preferences: whether
// Preview is open for a collection, the edit pane's width beside it and
// whether it is folded, and the preview's breakpoint. Private windows and
// blocked storage forget them with the page.
//
// They replace two older keys, read once and removed: the page layout's
// list of collections (pannier.pageLayout.<user>), which become collections
// with Preview open, and the column's breakpoint (pannier.preview), kept
// when it named one of the site's breakpoints rather than "fit".

export interface PreviewPrefs {
    open: Record<string, boolean>;
    pane: Record<string, number>;
    folded: Record<string, boolean>;
    breakpoint?: string;
}

// The part of Storage this needs, so the tests can pass a map.
export interface PrefsStorage {
    getItem(key: string): string | null;
    setItem(key: string, value: string): void;
    removeItem(key: string): void;
}

export const prefsKey = (user: string) => `pannier.preview.${user}`;
const oldLayoutKey = (user: string) => `pannier.pageLayout.${user}`;
const oldPreviewKey = 'pannier.preview';

function empty(): PreviewPrefs {
    return { open: {}, pane: {}, folded: {} };
}

function record<T>(value: unknown, keep: (v: unknown) => v is T): Record<string, T> {
    if (typeof value !== 'object' || value === null || Array.isArray(value)) {
        return {};
    }
    return Object.fromEntries(Object.entries(value).filter((e): e is [string, T] => keep(e[1])));
}

const isBool = (v: unknown): v is boolean => typeof v === 'boolean';
const isWidth = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v) && v > 0;

function parse(raw: string | null): unknown {
    try {
        return raw === null ? null : (JSON.parse(raw) as unknown);
    } catch {
        return null;
    }
}

// readPrefs returns the user's choices, moving the older keys over the
// first time.
export function readPrefs(storage: PrefsStorage, user: string): PreviewPrefs {
    const saved = parse(storage.getItem(prefsKey(user)));
    if (typeof saved === 'object' && saved !== null && !Array.isArray(saved)) {
        const s = saved as Record<string, unknown>;
        return {
            open: record(s.open, isBool),
            pane: record(s.pane, isWidth),
            folded: record(s.folded, isBool),
            ...(typeof s.breakpoint === 'string' ? { breakpoint: s.breakpoint } : {}),
        };
    }
    return migrate(storage, user);
}

function migrate(storage: PrefsStorage, user: string): PreviewPrefs {
    const prefs = empty();
    const layout = parse(storage.getItem(oldLayoutKey(user)));
    if (Array.isArray(layout)) {
        for (const c of layout) {
            if (typeof c === 'string') {
                prefs.open[c] = true;
            }
        }
    }
    const old = parse(storage.getItem(oldPreviewKey));
    if (typeof old === 'object' && old !== null) {
        const bp = (old as Record<string, unknown>).breakpoint;
        if (typeof bp === 'string' && bp !== 'fit') {
            prefs.breakpoint = bp;
        }
    }
    try {
        storage.setItem(prefsKey(user), JSON.stringify(prefs));
        storage.removeItem(oldLayoutKey(user));
        storage.removeItem(oldPreviewKey);
    } catch {
        // Kept for the page only.
    }
    return prefs;
}

// writePrefs changes some of the user's choices.
export function writePrefs(storage: PrefsStorage, user: string, change: (p: PreviewPrefs) => void): PreviewPrefs {
    const prefs = readPrefs(storage, user);
    change(prefs);
    try {
        storage.setItem(prefsKey(user), JSON.stringify(prefs));
    } catch {
        // Kept for the page only.
    }
    return prefs;
}

// The browser's storage, or a stand-in that forgets, where it is blocked.
function browserStorage(): PrefsStorage {
    try {
        return window.localStorage;
    } catch {
        return { getItem: () => null, setItem: () => undefined, removeItem: () => undefined };
    }
}

// previewOpenFor says whether Preview opens for the collection: the user's
// last choice, or byDefault (a collection with a page-layout field) before
// they made one.
export function previewOpenFor(prefs: PreviewPrefs, collection: string, byDefault: boolean): boolean {
    return prefs.open[collection] ?? byDefault;
}

// usePreviewPrefs returns the user's choices and what changes them. A
// change that is not remembered (such as compare closing the preview to
// make room) lasts until the page changes.
export function usePreviewPrefs(user: string) {
    const [prefs, setPrefs] = useState(() => readPrefs(browserStorage(), user));
    const change = useCallback(
        (fn: (p: PreviewPrefs) => void, remember = true) => {
            if (remember) {
                setPrefs(writePrefs(browserStorage(), user, fn));
                return;
            }
            setPrefs((p) => {
                const next: PreviewPrefs = {
                    ...p,
                    open: { ...p.open },
                    pane: { ...p.pane },
                    folded: { ...p.folded },
                };
                fn(next);
                return next;
            });
        },
        [user],
    );
    return [prefs, change] as const;
}

// readBreakpoint and saveBreakpoint keep the preview's breakpoint, for the
// column, which reads it once when it opens.
export function readBreakpoint(user: string): string | undefined {
    return readPrefs(browserStorage(), user).breakpoint;
}

export function saveBreakpoint(user: string, name: string) {
    writePrefs(browserStorage(), user, (p) => {
        p.breakpoint = name;
    });
}
