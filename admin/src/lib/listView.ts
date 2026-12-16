import { router } from '@inertiajs/react';

import type { CollectionMeta, FieldKind, FieldMeta, ListFilter } from '@/types';

import { isListParam } from './paths';

// The view of a collection's table lives in the URL, so a link or a
// reload opens the same one (internal/adminui/table.go): search, sort,
// offset, limit, status and ADR 0023's filters, filter[path][op]=value.

// visitView changes the view in the URL and reloads the list only. A
// change of what is shown starts again at the first page.
export function visitView(change: (params: URLSearchParams) => void, { replace = false, keepPage = false } = {}) {
    const params = new URLSearchParams(window.location.search);
    change(params);
    if (!keepPage) {
        params.delete('offset');
    }
    for (const [k, v] of Array.from(params)) {
        if (v === '' && isListParam(k)) {
            params.delete(k);
        }
    }
    const qs = params.toString();
    router.get(`${window.location.pathname}${qs ? `?${qs}` : ''}`, undefined, {
        only: ['list'],
        preserveState: true,
        preserveScroll: true,
        replace,
    });
}

// filterParam is the query parameter of one condition.
export function filterParam(path: string, op: string): string {
    return op === 'eq' ? `filter[${path}]` : `filter[${path}][${op}]`;
}

// setFilter replaces every condition on path with conditions.
export function setFilter(params: URLSearchParams, path: string, conditions: ListFilter[]) {
    clearFilter(params, path);
    for (const c of conditions) {
        for (const v of c.values) {
            params.append(filterParam(path, c.op), v);
        }
    }
}

export function clearFilter(params: URLSearchParams, path?: string) {
    for (const k of Array.from(params.keys())) {
        if (!k.startsWith('filter[')) {
            continue;
        }
        if (path === undefined || k === `filter[${path}]` || k.startsWith(`filter[${path}][`)) {
            params.delete(k);
        }
    }
}

// --- What can be filtered, and how -----------------------------------------

// firstPublishedKey is when a record of a collection with drafts was first
// published (ADR 0024): the table can show it as a column, sort and filter
// by it.
export const firstPublishedKey = '_first_published_at';

// A filter kind groups the field kinds whose filters work alike; each has
// its own editor (components/TableFilters.tsx).
export type FilterKind =
    | 'text'
    | 'plain'
    | 'select'
    | 'multiselect'
    | 'boolean'
    | 'number'
    | 'date'
    | 'relation'
    | 'relations'
    | 'media';

// A filterable thing: a field, or the time a record was created, last
// edited or, with drafts, first published.
export interface Filterable {
    path: string;
    label: string;
    kind: FilterKind;
    // Date-time values compare as instants; date values as days.
    dateTime: boolean;
    // System timestamps are never empty, except when a record was first
    // published, for one never published.
    nullable: boolean;
    field?: FieldMeta;
}

const filterKinds: Partial<Record<FieldKind, FilterKind>> = {
    text: 'text',
    slug: 'text',
    longtext: 'text',
    email: 'plain',
    url: 'plain',
    color: 'plain',
    select: 'select',
    multiselect: 'multiselect',
    boolean: 'boolean',
    integer: 'number',
    decimal: 'number',
    date: 'date',
    datetime: 'date',
    relation: 'relation',
    relations: 'relations',
    media: 'media',
};

// filterables lists what the table can filter collection by, in the
// order of its fields, then the created, edited and first published times.
// The title is searched instead.
export function filterables(
    collection: CollectionMeta,
    labels: { created: string; updated: string; firstPublished: string },
): Filterable[] {
    const out: Filterable[] = [];
    for (const field of collection.fields) {
        const kind = filterKinds[field.kind];
        if (!kind || field.name === collection.titleField) {
            continue;
        }
        out.push({
            path: field.name,
            label: field.label,
            kind,
            dateTime: field.kind === 'datetime',
            nullable: true,
            field,
        });
    }
    out.push({ path: '_created_at', label: labels.created, kind: 'date', dateTime: true, nullable: false });
    out.push({ path: '_updated_at', label: labels.updated, kind: 'date', dateTime: true, nullable: false });
    if (collection.drafts) {
        out.push({
            path: firstPublishedKey,
            label: labels.firstPublished,
            kind: 'date',
            dateTime: true,
            nullable: true,
        });
    }
    return out;
}

// --- Dates -----------------------------------------------------------------

// A day as YYYY-MM-DD in the browser's time zone.
export function localDay(d: Date): string {
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

// dayStart returns the instant a local day starts, as RFC 3339 in UTC.
export function dayStart(day: string, plusDays = 0): string {
    const [y, m, d] = day.split('-').map(Number);
    const at = new Date(y ?? 1970, (m ?? 1) - 1, (d ?? 1) + plusDays);
    return at.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// dayOf returns the local day an RFC 3339 instant falls on; with before,
// the day of the instant just before it (the end of a range is the start
// of the next day).
export function dayOf(value: string, before = false): string {
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) {
        return value;
    }
    return localDay(new Date(d.getTime() - (before ? 1 : 0)));
}
