import type { FieldMeta, RichTextNode, Value } from '@/types';

import { formatLocale, t } from './i18n';

// Formatting helpers shared by every page.

export function display(value: Value | undefined): string {
    if (value === null || value === undefined) {
        return '';
    }
    if (typeof value === 'boolean') {
        return value ? t('value.yes') : t('value.no');
    }
    if (Array.isArray(value)) {
        // The items of a group or blocks field are objects: count them.
        const ids = value.filter((v): v is string => typeof v === 'string');
        if (ids.length < value.length) {
            return t('items.count', { count: value.length });
        }
        return ids.join(', ');
    }
    if (typeof value === 'object') {
        return plainText(value);
    }
    if (typeof value === 'string' && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(value)) {
        return formatDate(value);
    }
    return String(value);
}

// relatedTitles names the records a relation or many-to-many value points
// at, in order: by title where titles has one, else by the start of the
// ID, as the relation inputs show them.
export function relatedTitles(value: Value | undefined, titles: Record<string, Value> | undefined): string {
    const ids = Array.isArray(value)
        ? value.filter((v): v is string => typeof v === 'string')
        : typeof value === 'string' && value !== ''
          ? [value]
          : [];
    return ids.map((id) => display(titles?.[id] ?? null) || `${id.slice(0, 8)}…`).join(', ');
}

// formatNumber writes an integer or decimal field's value as the table
// shows it: in the format locale, a decimal with its places ("1,290.00").
export function formatNumber(field: Pick<FieldMeta, 'kind' | 'places'>, value: Value | undefined): string {
    const places = field.kind === 'decimal' ? field.places || 0 : 0;
    return Number(value).toLocaleString(formatLocale(), {
        minimumFractionDigits: places,
        maximumFractionDigits: places || 20,
    });
}

// formatDay writes a date field's value ("2026-12-19") as the table shows
// it, in the format locale's medium style.
export function formatDay(value: string): string {
    const [y, m, d] = value.split('-').map(Number);
    return y && m && d ? new Date(y, m - 1, d).toLocaleDateString(formatLocale(), { dateStyle: 'medium' }) : value;
}

export function formatDate(value: unknown): string {
    if (typeof value !== 'string' || value === '') {
        return '';
    }
    return new Date(value).toLocaleString(formatLocale(), { dateStyle: 'medium', timeStyle: 'short' });
}

const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 365 * 24 * 3600],
    ['month', 30 * 24 * 3600],
    ['week', 7 * 24 * 3600],
    ['day', 24 * 3600],
    ['hour', 3600],
    ['minute', 60],
];

// The formatter follows the current language, so it is made when used.
const relative = () => new Intl.RelativeTimeFormat(formatLocale(), { numeric: 'auto', style: 'short' });

// timeAgo says how long ago a time was: "3 min. ago", "yesterday".
export function timeAgo(value: unknown): string {
    if (typeof value !== 'string' || value === '') {
        return '';
    }
    const seconds = (new Date(value).getTime() - Date.now()) / 1000;
    if (Math.abs(seconds) < 45) {
        return t('time.justNow');
    }
    for (const [unit, size] of units) {
        if (Math.abs(seconds) >= size) {
            return relative().format(Math.round(seconds / size), unit);
        }
    }
    return relative().format(Math.round(seconds / 60), 'minute');
}

export function initials(name: string): string {
    const parts = name.trim().split(/\s+/).filter(Boolean);
    if (parts.length === 0) {
        return '?';
    }
    const first = parts[0]?.charAt(0) ?? '';
    const last = parts.length > 1 ? (parts[parts.length - 1]?.charAt(0) ?? '') : '';
    return (first + last).toUpperCase();
}

// hue turns a name into a stable colour hue, so each collection and person
// keeps the same colour everywhere.
export function hue(name: string): number {
    let h = 0;
    for (let i = 0; i < name.length; i++) {
        h = (h * 31 + name.charCodeAt(i)) % 360;
    }
    return h;
}

export function opVerb(op: 'create' | 'update' | 'delete' | 'publish' | 'unpublish'): string {
    switch (op) {
        case 'create':
            return t('op.created');
        case 'update':
            return t('op.updated');
        case 'publish':
            return t('op.published');
        case 'unpublish':
            return t('op.unpublished');
    }
    return t('op.deleted');
}

// plainText flattens a rich text document to its words.
export function plainText(node: RichTextNode): string {
    if (node.type === 'text') {
        return node.text ?? '';
    }
    const parts = (node.content ?? []).map(plainText);
    return node.type === 'doc' ? parts.filter(Boolean).join(' ') : parts.join('');
}
