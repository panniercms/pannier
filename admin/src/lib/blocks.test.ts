import { describe, expect, test } from 'vite-plus/test';

import {
    dropIndex,
    duplicateItem,
    insertItem,
    itemErrors,
    moveItem,
    nearLimit,
    newItem,
    removeItem,
} from '@/lib/blocks';
import type { BlockMeta, ListItem } from '@/types';

const list = (): ListItem[] => [
    { _key: 'a', _type: 'hero', heading: 'One' },
    { _key: 'b', _type: 'text', body: null },
    { _key: 'c', _type: 'hero', heading: 'Three' },
];
const keys = (items: ListItem[]) => items.map((it) => it._key);

describe('moveItem', () => {
    test('moves down and up, and leaves the list it was given', () => {
        const items = list();
        expect(keys(moveItem(items, 0, 1))).toEqual(['b', 'a', 'c']);
        expect(keys(moveItem(items, 2, 0))).toEqual(['c', 'a', 'b']);
        expect(keys(items)).toEqual(['a', 'b', 'c']);
    });

    test('out of range or in place, nothing changes', () => {
        const items = list();
        expect(moveItem(items, 0, -1)).toBe(items);
        expect(moveItem(items, 2, 3)).toBe(items);
        expect(moveItem(items, 1, 1)).toBe(items);
        expect(moveItem(items, 5, 0)).toBe(items);
    });

    test('a drop before an item further down lands just above it', () => {
        const items = list();
        // a dragged before c (position 2) ends at 1, before c.
        expect(keys(moveItem(items, 0, dropIndex(0, 2)))).toEqual(['b', 'a', 'c']);
        // a dragged to the end.
        expect(keys(moveItem(items, 0, dropIndex(0, 3)))).toEqual(['b', 'c', 'a']);
        // c dragged before a.
        expect(keys(moveItem(items, 2, dropIndex(2, 0)))).toEqual(['c', 'a', 'b']);
    });
});

describe('inserting', () => {
    const hero: BlockMeta = {
        name: 'hero',
        label: 'Hero',
        help: '',
        preview: '',
        fields: [
            { name: 'heading', kind: 'text', label: 'Heading' } as BlockMeta['fields'][number],
            { name: 'wide', kind: 'boolean', label: 'Wide' } as BlockMeta['fields'][number],
        ],
    };

    test('a new block has its type, a fresh key and empty fields', () => {
        const item = newItem([], ['a', 'b'], hero);
        expect(item._type).toBe('hero');
        expect(item._key).toMatch(/^[A-Za-z0-9]{8}$/);
        expect(item.heading).toBeNull();
        expect(item.wide).toBe(false);
    });

    test('between two blocks, at the start and at the end', () => {
        const item: ListItem = { _key: 'n', _type: 'hero' };
        expect(keys(insertItem(list(), 1, item))).toEqual(['a', 'n', 'b', 'c']);
        expect(keys(insertItem(list(), 0, item))).toEqual(['n', 'a', 'b', 'c']);
        expect(keys(insertItem(list(), 3, item))).toEqual(['a', 'b', 'c', 'n']);
        expect(keys(insertItem(list(), 99, item))).toEqual(['a', 'b', 'c', 'n']);
    });
});

describe('duplicate and remove', () => {
    test('a copy goes right after the original, with a new key', () => {
        const { items, copy } = duplicateItem(list(), 0);
        expect(copy).not.toBeNull();
        expect(items).toHaveLength(4);
        expect(items[1]).toBe(copy);
        expect(copy!._key).not.toBe('a');
        expect(copy!.heading).toBe('One');
    });

    test('remove takes out one item', () => {
        expect(keys(removeItem(list(), 1))).toEqual(['a', 'c']);
        const items = list();
        expect(removeItem(items, 7)).toBe(items);
    });
});

test('itemErrors finds an item’s errors by position', () => {
    const errors = {
        'sections.1.heading': 'Required',
        'sections.1': 'Bad block',
        'sections.10.heading': 'Required',
        title: 'Required',
    };
    expect(itemErrors(errors, 'sections', 1).sort()).toEqual(['sections.1', 'sections.1.heading']);
    expect(itemErrors(errors, 'sections', 0)).toEqual([]);
});

describe('nearLimit', () => {
    test('shows the count within a tenth of the limit, or two', () => {
        expect(nearLimit(6, 30)).toBe(false);
        expect(nearLimit(27, 30)).toBe(true);
        expect(nearLimit(30, 30)).toBe(true);
        expect(nearLimit(89, 100)).toBe(false);
        expect(nearLimit(90, 100)).toBe(true);
        expect(nearLimit(2, 5)).toBe(false);
        expect(nearLimit(3, 5)).toBe(true);
    });
});
