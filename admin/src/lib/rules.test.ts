import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, test } from 'vite-plus/test';

import { holds, isHiddenPath, scope, withoutHidden, type Rule, type RuleField } from '@/lib/rules';
import type { FieldKind } from '@/types';

// The shared vectors (schema/testdata/rules), which the Go evaluator runs
// too: a difference between the two fails one of the builds.
interface VectorField {
    kind: FieldKind;
    places?: number;
    options?: string[];
    when?: Rule;
}

interface Vector {
    name: string;
    fields: Record<string, VectorField>;
    root?: Record<string, VectorField>;
    rule: Rule;
    cases: { values: Record<string, unknown>; rootValues?: Record<string, unknown>; holds: boolean }[];
}

const dir = fileURLToPath(new URL('../../../schema/testdata/rules/', import.meta.url));
const files = readdirSync(dir).filter((name) => name.endsWith('.json'));

const toFields = (spec: Record<string, VectorField>): RuleField[] =>
    Object.keys(spec)
        .sort()
        .map((name) => ({ name, kind: spec[name]!.kind, when: spec[name]!.when }));

describe('rule vectors', () => {
    test('there are vectors to run', () => {
        expect(files.length).toBeGreaterThan(5);
    });
    for (const file of files) {
        const vectors = JSON.parse(readFileSync(dir + file, 'utf8')) as Vector[];
        for (const v of vectors) {
            test(`${file}: ${v.name}`, () => {
                const fields = toFields(v.fields);
                const rootFields = v.root ? toFields(v.root) : null;
                v.cases.forEach((c, i) => {
                    const root = rootFields ? scope(rootFields, c.rootValues ?? {}) : null;
                    expect(holds(v.rule, scope(fields, c.values, root)), `case ${i}: ${JSON.stringify(c.values)}`).toBe(
                        c.holds,
                    );
                });
            });
        }
    }
});

describe('the form', () => {
    const fields: RuleField[] = [
        { name: 'type', kind: 'select' },
        { name: 'video_url', kind: 'url', when: { field: 'type', op: 'eq', value: 'video' } },
        { name: 'sale', kind: 'decimal', when: { field: 'type', op: 'eq', value: 'video' }, keepWhenHidden: true },
        {
            name: 'links',
            kind: 'group',
            fields: [
                { name: 'label', kind: 'text' },
                { name: 'note', kind: 'text', when: { field: '/type', op: 'eq', value: 'video' } },
                { name: 'href', kind: 'url', when: { field: 'label', op: 'null', value: false } },
            ],
        },
    ];

    test('a save leaves out hidden fields and empties hidden sub-fields', () => {
        const values = {
            type: 'article',
            video_url: 'https://example.com/v',
            sale: '5.00',
            links: [{ _key: 'a', label: null, note: 'x', href: 'https://example.com' }],
        };
        expect(withoutHidden(fields, values)).toEqual({
            type: 'article',
            sale: '5.00',
            links: [{ _key: 'a', label: null, note: null, href: null }],
        });
    });

    test('an error inside a hidden sub-field is hidden too', () => {
        const top = scope(fields, {
            type: 'video',
            links: [
                { _key: 'a', label: null },
                { _key: 'b', label: 'x' },
            ],
        });
        expect(isHiddenPath(top, 'links.0.href')).toBe(true);
        expect(isHiddenPath(top, 'links.1.href')).toBe(false);
        expect(isHiddenPath(top, 'links.1.note')).toBe(false);
        expect(isHiddenPath(top, 'video_url')).toBe(false);
        expect(isHiddenPath(scope(fields, { type: 'article' }), 'video_url')).toBe(true);
    });
});
