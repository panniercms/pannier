import type { BlockMeta, FieldMeta, ListItem } from '@/types';

import { emptyValue, newKey, withNewKeys } from './values';

// The changes the editor makes to the items of a group or blocks field
// (ADR 0025): the card list (ListInput) and the page layout's outline (ADR
// 0032, phase 3) both make them, so a reorder or an insert is the same
// change to the form wherever it starts. Each returns a new list and
// leaves the one it was given as it was.

// moveItem moves the item at from to the position to, counted in the list
// as it is before the move. Out of range, or to where it is, it returns
// the list unchanged.
export function moveItem(items: ListItem[], from: number, to: number): ListItem[] {
    const item = items[from];
    if (!item || to < 0 || to >= items.length || to === from) {
        return items;
    }
    const next = [...items];
    next.splice(from, 1);
    next.splice(to, 0, item);
    return next;
}

// dropIndex turns a drop position, the place of the item a dragged one
// goes before (items.length for the end), into moveItem's to.
export function dropIndex(from: number, before: number): number {
    return before > from ? before - 1 : before;
}

// newItem makes an empty item: of a block type in a blocks field, or of a
// group's fields, with a key no item in taken has.
export function newItem(fields: FieldMeta[], taken: Iterable<string>, block?: BlockMeta): ListItem {
    const item: ListItem = { _key: newKey(taken) };
    if (block) {
        item._type = block.name;
    }
    for (const sf of block ? block.fields : fields) {
        item[sf.name] = emptyValue(sf);
    }
    return item;
}

// insertItem puts item at position at (0 for the start, items.length for
// the end).
export function insertItem(items: ListItem[], at: number, item: ListItem): ListItem[] {
    const next = [...items];
    next.splice(Math.max(0, Math.min(at, items.length)), 0, item);
    return next;
}

// duplicateItem puts a copy of the item at i right after it, with new keys
// for it and the items of its lists, and returns the copy too.
export function duplicateItem(items: ListItem[], i: number): { items: ListItem[]; copy: ListItem | null } {
    const item = items[i];
    if (!item) {
        return { items, copy: null };
    }
    const copy = withNewKeys(
        item,
        items.map((it) => it._key),
    );
    return { items: insertItem(items, i + 1, copy), copy };
}

// removeItem takes out the item at i.
export function removeItem(items: ListItem[], i: number): ListItem[] {
    return i < 0 || i >= items.length ? items : items.filter((_, j) => j !== i);
}

// itemErrors returns the error keys of the item at position i of the list
// at path: errors are keyed by position (sections.2.heading), as the
// server sends them.
export function itemErrors(errors: Record<string, string>, path: string, i: number): string[] {
    const at = `${path}.${i}`;
    return Object.keys(errors).filter((k) => k === at || k.startsWith(`${at}.`));
}

// nearLimit reports whether a list of count items, of at most max, is close
// enough to its limit for its count to be worth showing ("28 of 30"): within
// a tenth of it, or two, whichever is more.
export function nearLimit(count: number, max: number): boolean {
    return max - count <= Math.max(2, Math.ceil(max / 10));
}
