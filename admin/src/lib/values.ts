import type { FieldMeta, ListItem, Value } from '@/types';

import { t } from './i18n';

// Helpers for comparing field values and for the items of group and blocks
// fields (ADR 0025).

// sameValue compares two field values the way a person would: an emptied
// field equals one never filled, a sub-field left out of an item equals an
// empty one, and the order of keys in an object does not matter.
export function sameValue(a: unknown, b: unknown): boolean {
    if (isEmpty(a) && isEmpty(b)) {
        return true;
    }
    if (a === b) {
        return true;
    }
    if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) {
        return false;
    }
    if (Array.isArray(a) || Array.isArray(b)) {
        return (
            Array.isArray(a) && Array.isArray(b) && a.length === b.length && a.every((item, i) => sameValue(item, b[i]))
        );
    }
    const x = a as Record<string, unknown>;
    const y = b as Record<string, unknown>;
    return [...new Set([...Object.keys(x), ...Object.keys(y)])].every((k) => sameValue(x[k], y[k]));
}

function isEmpty(v: unknown): boolean {
    return v === null || v === undefined || v === '' || (Array.isArray(v) && v.length === 0);
}

// asItems reads a group or blocks value: a list of items, or none.
export function asItems(value: Value | undefined): ListItem[] {
    return Array.isArray(value)
        ? value.filter((v): v is ListItem => typeof v === 'object' && v !== null && typeof v._key === 'string')
        : [];
}

const keyAlphabet = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';

// newKey returns an 8-character item key, as the server makes them
// (schema/list.go), that no item in taken has. The editor gives new items
// their key itself, so it can follow them before the first save.
export function newKey(taken: Iterable<string>): string {
    const used = new Set(taken);
    for (;;) {
        const bytes = crypto.getRandomValues(new Uint8Array(8));
        const key = Array.from(bytes, (b) => keyAlphabet[b % keyAlphabet.length]).join('');
        if (!used.has(key)) {
            return key;
        }
    }
}

// emptyValue is what a field starts with in a new record or item.
export function emptyValue(field: FieldMeta): Value {
    if (field.default !== null && field.default !== undefined) {
        return field.default;
    }
    if (field.kind === 'boolean') {
        return false;
    }
    return field.kind === 'group' || field.kind === 'blocks' ? [] : null;
}

// withNewKeys copies an item, giving it and the items of its lists new
// keys, so a duplicate never shares a key with the original.
export function withNewKeys(item: ListItem, taken: Iterable<string>): ListItem {
    const copy: ListItem = { ...structuredClone(item), _key: newKey(taken) };
    for (const [name, value] of Object.entries(copy)) {
        const items = asItems(value);
        if (items.length > 0) {
            const keys: string[] = [];
            copy[name] = items.map((inner) => {
                const next = { ...inner, _key: newKey(keys) };
                keys.push(next._key);
                return next;
            });
        }
    }
    return copy;
}

// pathLabel names a dotted error path for people: "sections.0.heading"
// becomes "Sections, item 1, Heading".
export function pathLabel(fields: FieldMeta[], path: string): string {
    const parts: string[] = [];
    let level: FieldMeta[] = fields;
    for (const segment of path.split('.')) {
        if (/^\d+$/.test(segment)) {
            parts.push(t('items.pathItem', { number: Number(segment) + 1 }));
            continue;
        }
        const field = level.find((f) => f.name === segment);
        if (!field) {
            parts.push(segment);
            level = [];
            continue;
        }
        parts.push(parts.length === 0 ? field.label : field.label.toLowerCase());
        level = field.fields ?? field.blocks?.flatMap((b) => b.fields) ?? [];
    }
    return parts.join(', ');
}
