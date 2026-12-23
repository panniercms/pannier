import { useEffect, useState } from 'react';

import type { DocumentLocale, FieldMeta, HistoryEntry, MediaItem, PannierRecord, Titles, Value } from '@/types';

import { fallbackOf } from './locales';

// A version's values, for comparing versions (ADR 0024, notes of
// 2026-12-11 and 2026-12-15): what GET …/versions/{n}/values answers. The
// server leaves out the fields the role hides, as History does.
export interface VersionValues {
    number: number;
    values: Record<string, Value>;
    titles: Titles;
    unreachable: string[];
    media: Record<string, MediaItem>;
}

export type VersionLoad =
    | { state: 'idle' }
    | { state: 'loading' }
    | { state: 'ready'; data: VersionValues }
    | { state: 'failed'; message: string };

// A version never changes, so its values are kept for the session: a save
// starts a new editor, which shows them again at once.
const cache = new Map<string, VersionValues>();

export function versionValuesURL(root: string, collection: string, id: string, n: number, locale: string): string {
    const base = `${root}/collections/${encodeURIComponent(collection)}/${encodeURIComponent(id)}/versions/${n}/values`;
    return locale ? `${base}?${new URLSearchParams({ locale })}` : base;
}

// useVersionValues loads a version's values while url is not null.
export function useVersionValues(url: string | null): VersionLoad {
    const [load, setLoad] = useState<{ url: string; load: VersionLoad } | null>(null);
    useEffect(() => {
        if (url === null || cache.has(url)) {
            return;
        }
        let gone = false;
        setLoad({ url, load: { state: 'loading' } });
        void (async () => {
            try {
                const res = await fetch(url, {
                    credentials: 'same-origin',
                    headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
                });
                const body = (await res.json().catch(() => ({}))) as Partial<VersionValues> & { message?: string };
                if (!res.ok || !body.values) {
                    throw new Error(body.message || `HTTP ${res.status}`);
                }
                const data: VersionValues = {
                    number: body.number ?? 0,
                    values: body.values,
                    titles: body.titles ?? {},
                    unreachable: body.unreachable ?? [],
                    media: body.media ?? {},
                };
                cache.set(url, data);
                if (!gone) {
                    setLoad({ url, load: { state: 'ready', data } });
                }
            } catch (e) {
                if (!gone) {
                    setLoad({ url, load: { state: 'failed', message: e instanceof Error ? e.message : String(e) } });
                }
            }
        })();
        return () => {
            gone = true;
        };
    }, [url]);
    if (url === null) {
        return { state: 'idle' };
    }
    const kept = cache.get(url);
    if (kept) {
        return { state: 'ready', data: kept };
    }
    return load?.url === url ? load.load : { state: 'loading' };
}

// liveEntry is the number of the row in History that is marked Live: the
// newest publish, which is the one the site shows, or the published save
// itself when the history does not reach back to its publish. history is
// newest first.
export function liveEntry(history: readonly HistoryEntry[], published: number): number {
    return history.find((v) => v.op === 'publish')?.number ?? published;
}

// VersionRow is a version of a record as the comparison's version menus
// list it (ADR 0024, note of 2026-12-15): a save (a create,
// an edit or a delete), with the publishes and unpublishes that followed
// it as events on it, newest first. A publish adds a version number of its
// own, but it publishes the save before it, so listing it as a version of
// its own read as newer than what is live.
export interface VersionRow {
    entry: HistoryEntry;
    events: HistoryEntry[];
}

export function versionRows(history: readonly HistoryEntry[]): VersionRow[] {
    const rows: VersionRow[] = [];
    // history is newest first: the events come before the save they follow.
    let pending: HistoryEntry[] = [];
    for (const v of history) {
        if (v.op === 'publish' || v.op === 'unpublish') {
            pending.push(v);
            continue;
        }
        rows.push({ entry: v, events: pending });
        pending = [];
    }
    // Events older than any save (a history cut short) stay rows of their own.
    for (const v of pending) {
        rows.push({ entry: v, events: [] });
    }
    return rows;
}

// startValues are a record's values as the editor's form starts from them
// (the draft side of a comparison too): a localized field's own value in
// the locale on view, empty where it is not translated rather than the
// fallback a read gives; a site string read as its default from the code,
// empty.
export function startValues(
    fields: readonly FieldMeta[],
    record: PannierRecord,
    loc: DocumentLocale | undefined,
): Record<string, Value> {
    const values: Record<string, Value> = {};
    const fallback = fallbackOf(record);
    for (const f of fields) {
        values[f.name] = record[f.name] ?? null;
        if (loc && f.localized) {
            values[f.name] = loc.values[f.name]?.[loc.current] ?? null;
        }
        if (
            f.readDefault !== undefined &&
            (fallback[f.name] === 'default' || (!loc && values[f.name] === f.readDefault))
        ) {
            values[f.name] = null;
        }
    }
    return values;
}
