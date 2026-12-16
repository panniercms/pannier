import type { FieldMeta, ListItem, Value } from '@/types';

import { hasValue } from '@/components/FieldCards';
import { sameValue } from '@/lib/values';

// Filling a translation from another locale (ADR 0029, note of
// 2026-12-10): the editor copies each localized field's value in one locale
// into the form of the locale on view, as unsaved changes the editor
// reviews and saves. Nothing here talks to the server: the editor already
// has every locale's values (DocumentLocale.values), and the server has
// left out of them, inside items too, every field the role may not read
// (ADR 0043).
//
// What is copied, and what is left alone:
//
//   - only localized fields; a shared field is the same in every locale
//   - not a field the role may read but not change (locked), nor one that
//     is shown but never edited (readOnly)
//   - not a field the other locale has not translated (null there): it
//     would only empty the field, which is not what filling means
//   - lists keep their items' _keys, so compare and the server line items
//     up across locales; a read-only sub-field of an item takes the value
//     the same item has here, or none in an item not here yet, as the
//     server's restore does (store.keepLocked), so the save is accepted
//   - rich text and relations are copied as stored

export type FillMode = 'empty' | 'all';

export interface FillPlan {
    // The fields the fill sets, with their new values, in form order.
    values: Record<string, Value>;
    // Their names, in form order.
    filled: string[];
    // The fields that have a value of their own here that differs from the
    // other locale's: "only empty fields" leaves them, "replace all"
    // overwrites them.
    conflicts: string[];
}

// fillable reports whether the fill may change a field at all.
export function fillable(field: FieldMeta): boolean {
    return !!field.localized && !field.locked && !field.readOnly;
}

// holds reports whether a form value counts as written: a boolean's false
// is a value, while it is null where the locale has not translated it.
function holds(field: FieldMeta, value: Value | undefined): boolean {
    if (field.kind === 'boolean') {
        return value !== null && value !== undefined;
    }
    return hasValue(value);
}

// planFill works out what filling the form from another locale does.
// source maps each field to its value in that locale (null where it is not
// translated); current is the form's values now.
export function planFill(
    fields: FieldMeta[],
    source: Record<string, Value | undefined>,
    current: Record<string, Value | undefined>,
    mode: FillMode,
): FillPlan {
    const plan: FillPlan = { values: {}, filled: [], conflicts: [] };
    for (const f of fields) {
        if (!fillable(f)) {
            continue;
        }
        const from = source[f.name];
        if (from === null || from === undefined) {
            continue;
        }
        const here = current[f.name] ?? null;
        const next = copyValue(f, from, here);
        if (sameValue(next, here)) {
            continue;
        }
        if (holds(f, here)) {
            plan.conflicts.push(f.name);
            if (mode === 'empty') {
                continue;
            }
        }
        plan.values[f.name] = next;
        plan.filled.push(f.name);
    }
    return plan;
}

// copyValue is the other locale's value as this locale's form takes it: a
// deep copy, with a list's read-only sub-fields kept as they are here.
export function copyValue(field: FieldMeta, from: Value, here: Value): Value {
    const copy = structuredClone(from);
    if ((field.kind !== 'group' && field.kind !== 'blocks') || !Array.isArray(copy)) {
        return copy;
    }
    const before = new Map((Array.isArray(here) ? (here as ListItem[]) : []).map((item) => [item._key, item] as const));
    return (copy as ListItem[]).map((item) => {
        const subs =
            field.kind === 'group'
                ? (field.fields ?? [])
                : (field.blocks?.find((b) => b.name === item._type)?.fields ?? []);
        const prev = before.get(item._key);
        let out = item;
        for (const sf of subs) {
            if (!sf.locked) {
                continue;
            }
            if (out === item) {
                out = { ...item };
            }
            if (prev && sf.name in prev) {
                out[sf.name] = structuredClone(prev[sf.name] ?? null);
            } else {
                delete out[sf.name];
            }
        }
        return out;
    }) as Value;
}

// fillCounts says, for each locale a form may be filled from, how many
// fields filling from it would set at most (replacing all).
export function fillCounts(
    fields: FieldMeta[],
    values: Record<string, Record<string, Value>>,
    codes: string[],
    current: Record<string, Value | undefined>,
): Record<string, number> {
    return Object.fromEntries(
        codes.map((code) => {
            const source = Object.fromEntries(fields.map((f) => [f.name, values[f.name]?.[code] ?? null]));
            return [code, planFill(fields, source, current, 'all').filled.length];
        }),
    );
}
