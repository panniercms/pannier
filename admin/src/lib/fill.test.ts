import { describe, expect, test } from 'vite-plus/test';

import { copyValue, fillCounts, planFill } from '@/lib/fill';
import type { FieldMeta, ListItem, Value } from '@/types';

const text = (name: string, extra: Partial<FieldMeta> = {}) =>
    ({ name, label: name, kind: 'text', localized: true, ...extra }) as FieldMeta;

const sections = {
    name: 'sections',
    label: 'Sections',
    kind: 'blocks',
    localized: true,
    blocks: [
        {
            name: 'callout',
            label: 'Callout',
            help: '',
            fields: [text('heading', { localized: false }), text('note', { localized: false, locked: true })],
        },
    ],
} as FieldMeta;

const fields: FieldMeta[] = [
    text('title'),
    text('subtitle'),
    text('slug', { locked: true }),
    text('author', { localized: false, kind: 'relation' }),
    text('flag', { kind: 'boolean' }),
    sections,
];

describe('planFill', () => {
    const english: Record<string, Value> = {
        title: 'Hello',
        subtitle: 'World',
        slug: 'hello',
        author: 'a1',
        flag: false,
        sections: [{ _key: 'k1', _type: 'callout', heading: 'Hi', note: 'en note' }],
    };

    test('an empty translation takes every localized field it may change', () => {
        const plan = planFill(fields, english, { title: null, subtitle: null, slug: null, flag: null }, 'empty');
        expect(plan.filled).toEqual(['title', 'subtitle', 'flag', 'sections']);
        expect(plan.conflicts).toEqual([]);
        // A read-only field and a shared one are left alone.
        expect(plan.values).not.toHaveProperty('slug');
        expect(plan.values).not.toHaveProperty('author');
        expect(plan.values.flag).toBe(false);
    });

    test('items keep their keys, and a read-only sub-field is not copied into a new item', () => {
        const plan = planFill(fields, english, {}, 'empty');
        expect(plan.values.sections).toEqual([{ _key: 'k1', _type: 'callout', heading: 'Hi' }]);
    });

    test('a read-only sub-field keeps the value the same item has here', () => {
        const here = [{ _key: 'k1', _type: 'callout', heading: 'Bonjour', note: 'fr note' }];
        expect(copyValue(sections, english.sections ?? null, here)).toEqual([
            { _key: 'k1', _type: 'callout', heading: 'Hi', note: 'fr note' },
        ]);
    });

    test('fields with a value of their own are conflicts, kept unless all are replaced', () => {
        const current = { title: 'Bonjour', subtitle: null, flag: null, sections: null };
        const empty = planFill(fields, english, current, 'empty');
        expect(empty.conflicts).toEqual(['title']);
        expect(empty.filled).not.toContain('title');
        const all = planFill(fields, english, current, 'all');
        expect(all.filled).toContain('title');
        expect(all.values.title).toBe('Hello');
    });

    test('a field the other locale has not translated, or that already matches, is left alone', () => {
        const plan = planFill(
            fields,
            { title: null, subtitle: 'World' },
            { title: 'Bonjour', subtitle: 'World' },
            'all',
        );
        expect(plan.filled).toEqual([]);
        expect(plan.conflicts).toEqual([]);
    });

    test('the copy is not shared with the source', () => {
        const plan = planFill(fields, english, {}, 'all');
        (plan.values.sections as ListItem[])[0]!.heading = 'changed';
        expect((english.sections as ListItem[])[0]!.heading).toBe('Hi');
    });
});

test('fillCounts counts what each locale would fill', () => {
    const values = { title: { en: 'Hello', de: null }, subtitle: { en: 'World', de: 'Welt' } };
    expect(fillCounts(fields, values, ['en', 'de'], {})).toEqual({ en: 2, de: 1 });
});
