import { describe, expect, test } from 'vite-plus/test';

import {
    changeGroup,
    changesOf,
    dateDelta,
    diffField,
    diffRecord,
    diffSeq,
    lineDiff,
    numberDelta,
    restoreValue,
    richBlocks,
    richDiff,
    setDiff,
    side,
    strings,
    tokens,
    valueAt,
    wordDiff,
} from '@/lib/compareDiff';
import type { FieldMeta, ListItem, RichText, RichTextNode, Value } from '@/types';

// The comparison of versions (ADR 0024, note of 2026-12-15): what changed
// between two records, at every depth, and what undoing one change writes.

const field = (name: string, kind: FieldMeta['kind'] = 'text', extra: Partial<FieldMeta> = {}) =>
    ({ name, label: name[0]?.toUpperCase() + name.slice(1), kind, ...extra }) as FieldMeta;

const features = field('items', 'group', { fields: [field('title'), field('text'), field('icon', 'select')] });

const sections = field('sections', 'blocks', {
    blocks: [
        { name: 'hero', label: 'Hero', help: '', fields: [field('note'), field('image', 'media')] },
        { name: 'features', label: 'Features', help: '', fields: [field('heading'), features] },
        { name: 'cta', label: 'Call to action', help: '', fields: [field('heading')] },
    ],
});

const block = (key: string, type: string, values: Record<string, Value> = {}): ListItem => ({
    _key: key,
    _type: type,
    ...values,
});

const doc = (...paragraphs: (string | RichTextNode)[]): RichText => ({
    type: 'doc',
    content: paragraphs.map((p) =>
        typeof p === 'string' ? { type: 'paragraph', content: p ? [{ type: 'text', text: p }] : [] } : p,
    ),
});

const joined = (segs: { op: string; text: string }[], op: string) =>
    segs
        .filter((s) => s.op === op)
        .map((s) => s.text)
        .join('|');

describe('sequences and words', () => {
    test('diffSeq keeps the longest common run', () => {
        const steps = diffSeq(['a', 'b', 'c', 'd'], ['a', 'c', 'd', 'e']);
        expect(steps.map((s) => s.op)).toEqual(['same', 'del', 'same', 'same', 'ins']);
    });

    test('tokens keep words with apostrophes whole and split punctuation', () => {
        expect(tokens("Don't stop, now!")).toEqual(["Don't", ' ', 'stop', ',', ' ', 'now', '!']);
    });

    test('an added phrase at the end', () => {
        const segs = wordDiff('About Tidewell', 'About Tidewell, since 2014');
        expect(joined(segs, 'same')).toBe('About Tidewell');
        expect(joined(segs, 'ins')).toBe(', since 2014');
        expect(joined(segs, 'del')).toBe('');
    });

    test('a replaced word in the middle', () => {
        const segs = wordDiff('Small on purpose.', 'Small by choice.');
        expect(joined(segs, 'del')).toBe('on purpose');
        expect(joined(segs, 'ins')).toBe('by choice');
        expect(segs[segs.length - 1]).toEqual({ op: 'same', text: '.' });
    });

    test('a space between two changes joins them into one', () => {
        const segs = wordDiff('red car', 'blue bike');
        expect(segs).toEqual([
            { op: 'del', text: 'red car' },
            { op: 'ins', text: 'blue bike' },
        ]);
    });

    test('punctuation alone can change', () => {
        const segs = wordDiff('Dates agreed, and kept.', 'Dates agreed, and kept!');
        expect(joined(segs, 'del')).toBe('.');
        expect(joined(segs, 'ins')).toBe('!');
    });

    test('whitespace changes are marked as changes of space', () => {
        const segs = wordDiff('one two', 'one  two');
        expect(joined(segs, 'del')).toBe(' ');
        expect(joined(segs, 'ins')).toBe('  ');
    });

    test('right-to-left text is diffed by its words', () => {
        const segs = wordDiff('שלום עולם', 'שלום לכולם');
        expect(joined(segs, 'del')).toBe('עולם');
        expect(joined(segs, 'ins')).toBe('לכולם');
    });

    test('Greek and accented words stay whole', () => {
        expect(tokens('Καλημέρα κόσμε')).toEqual(['Καλημέρα', ' ', 'κόσμε']);
        expect(tokens('déjà vu')).toEqual(['déjà', ' ', 'vu']);
    });

    test('side keeps what each side shows', () => {
        const segs = wordDiff('a b', 'a c');
        expect(
            side(segs, 'before')
                .map((s) => s.text)
                .join(''),
        ).toBe('a b');
        expect(
            side(segs, 'after')
                .map((s) => s.text)
                .join(''),
        ).toBe('a c');
    });

    test('lineDiff compares JSON line by line', () => {
        const segs = lineDiff('{\n  "a": 1,\n  "b": 2\n}', '{\n  "a": 1,\n  "b": 3\n}');
        expect(joined(segs, 'del')).toBe('  "b": 2\n');
        expect(joined(segs, 'ins')).toBe('  "b": 3\n');
    });
});

describe('sets, numbers and dates', () => {
    test('setDiff marks kept, removed and added values in each side’s order', () => {
        const d = setDiff(['a', 'b', 'c'], ['c', 'a', 'd']);
        expect(d.before).toEqual([
            { value: 'a', op: 'same' },
            { value: 'b', op: 'del' },
            { value: 'c', op: 'same' },
        ]);
        expect(d.after.map((c) => c.op)).toEqual(['same', 'same', 'ins']);
    });

    test('strings reads one ID or a list', () => {
        expect(strings('abc')).toEqual(['abc']);
        expect(strings(['a', 'b'])).toEqual(['a', 'b']);
        expect(strings(null)).toEqual([]);
        expect(strings('')).toEqual([]);
    });

    test('numberDelta for integers and decimals', () => {
        expect(numberDelta(100, 115)).toBe(15);
        expect(numberDelta('0.1', '0.3')).toBe(0.2);
        expect(numberDelta(null, 3)).toBeNull();
    });

    test('dateDelta in days for dates and hours for times', () => {
        expect(dateDelta('2026-03-28', '2026-03-30')).toEqual({ n: 2, unit: 'day' });
        expect(dateDelta('2026-03-30', '2026-03-28')).toEqual({ n: -2, unit: 'day' });
        expect(dateDelta('2026-01-01T09:00:00Z', '2026-01-01T12:00:00Z')).toEqual({ n: 3, unit: 'hour' });
        expect(dateDelta('2026-01-01T09:00:00Z', '2026-01-01T09:30:00Z')).toEqual({ n: 30, unit: 'minute' });
        expect(dateDelta('2026-01-01', '2026-01-01')).toBeNull();
    });
});

describe('rich text', () => {
    test('lists and quotes split into their parts', () => {
        const value = doc('Intro', {
            type: 'bulletList',
            content: [
                { type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'One' }] }] },
                { type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Two' }] }] },
            ],
        });
        expect(richBlocks(value).map((b) => `${b.kind}:${b.text}`)).toEqual(['p:Intro', 'bullet:One', 'bullet:Two']);
    });

    test('a changed paragraph gets a word diff', () => {
        const rows = richDiff(doc('First.', 'We share one table.'), doc('First.', 'We share one long table.'));
        expect(rows.map((r) => r.op)).toEqual(['same', 'changed']);
        expect(joined(rows[1]?.words ?? [], 'ins')).toBe('long ');
    });

    test('an added and a removed paragraph', () => {
        const rows = richDiff(doc('Keep.', 'Old ending here.'), doc('New opening line.', 'Keep.'));
        expect(rows.map((r) => r.op)).toEqual(['added', 'same', 'removed']);
    });

    test('marks alone changing reads as formatting changed', () => {
        const bold = doc({
            type: 'paragraph',
            content: [{ type: 'text', text: 'Hello world', marks: [{ type: 'bold' }] }],
        });
        const rows = richDiff(doc('Hello world'), bold);
        expect(rows.map((r) => r.op)).toEqual(['formatting']);
    });

    test('a paragraph that became a heading is removed and added', () => {
        const heading = doc({ type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: 'Title' }] });
        const rows = richDiff(doc('Title'), heading);
        expect(rows.map((r) => r.op).sort()).toEqual(['added', 'removed']);
    });

    test('a rich text field is changed when only a mark changed', () => {
        const d = diffField(
            field('body', 'richtext'),
            doc('Hi'),
            doc({ type: 'paragraph', content: [{ type: 'text', text: 'Hi', marks: [{ type: 'italic' }] }] }),
            ['body'],
            'body',
        );
        expect(d.status).toBe('changed');
        expect(d.changes).toBe(1);
    });
});

describe('fields of every kind', () => {
    const fields = [
        field('title'),
        field('count', 'integer'),
        field('price', 'decimal'),
        field('day', 'date'),
        field('featured', 'boolean'),
        field('side', 'select', { options: ['left', 'right'] }),
        field('tags', 'multiselect', { options: ['a', 'b', 'c'] }),
        field('author', 'relation'),
        field('related', 'relations'),
        field('image', 'media'),
        field('cta', 'link'),
        field('data', 'json'),
        field('colour', 'color'),
    ];
    const before: Record<string, Value> = {
        title: 'Hello',
        count: 1,
        price: '9.50',
        day: '2026-01-01',
        featured: false,
        side: 'right',
        tags: ['a', 'b'],
        author: 'u1',
        related: ['r1', 'r2'],
        image: 'm1',
        cta: { type: 'url', url: 'https://example.com' },
        data: { a: 1 } as unknown as Value,
        colour: '#ff0000',
    };

    test('identical values are the same, every kind', () => {
        const diffs = diffRecord(fields, before, structuredClone(before));
        expect(diffs.every((d) => d.status === 'same' && d.changes === 0)).toBe(true);
        expect(changesOf(diffs)).toEqual([]);
    });

    test('each changed kind is one change', () => {
        const after: Record<string, Value> = {
            title: 'Hello there',
            count: 2,
            price: '10.00',
            day: '2026-01-03',
            featured: true,
            side: 'left',
            tags: ['b', 'c'],
            author: 'u2',
            related: ['r2'],
            image: 'm2',
            cta: { type: 'url', url: 'https://example.org' },
            data: { a: 2 } as unknown as Value,
            colour: '#00ff00',
        };
        const changes = changesOf(diffRecord(fields, before, after));
        expect(changes.map((c) => c.id)).toEqual(fields.map((f) => f.name));
        expect(changes.every((c) => c.kind === 'changed')).toBe(true);
    });

    test('empty and never filled are the same', () => {
        const diffs = diffRecord(
            [field('title'), field('tags', 'multiselect')],
            { title: '', tags: [] },
            { title: null, tags: null },
        );
        expect(diffs.every((d) => d.status === 'same')).toBe(true);
    });

    test('a link’s read-only keys do not make it differ when the target is the same', () => {
        const d = diffField(
            field('cta', 'link'),
            { type: 'url', url: 'https://a.test' },
            { type: 'url', url: 'https://a.test' },
            ['cta'],
            'cta',
        );
        expect(d.status).toBe('same');
    });

    test('a field missing from both sides (hidden from the role) is left out', () => {
        const diffs = diffRecord([field('title'), field('secret')], { title: 'a' }, { title: 'a' });
        expect(diffs.map((d) => d.field.name)).toEqual(['title']);
    });
});

describe('blocks and items', () => {
    const hero = block('h1', 'hero', { note: 'About Tidewell', image: 'm1' });
    const feat = block('f1', 'features', {
        heading: 'What we believe',
        items: [
            { _key: 'i1', title: 'Plain words', text: 'No jargon.', icon: 'leaf' },
            { _key: 'i2', title: 'On time', text: 'Dates agreed, and kept.', icon: 'clock' },
        ],
    });
    const clients = block('c1', 'cta', { heading: 'Clients' });
    const team = block('t1', 'cta', { heading: 'Team' });
    const cta = block('x1', 'cta', { heading: 'Have a project in mind?' });

    test('a change inside a block is marked at the field', () => {
        const after = [{ ...hero, note: 'About Tidewell, since 2014' }, feat];
        const [d] = diffRecord([sections], { sections: [hero, feat] }, { sections: after });
        expect(d?.changes).toBe(1);
        expect(d?.items?.[0]?.status).toBe('changed');
        expect(d?.items?.[0]?.fields.find((f) => f.field.name === 'note')?.status).toBe('changed');
        expect(d?.items?.[1]?.status).toBe('same');
        const changes = changesOf(d ? [d] : []);
        expect(changes).toHaveLength(1);
        expect(changes[0]?.path).toEqual(['sections', 'h1', 'note']);
        expect(changes[0]?.trail).toEqual([{ label: 'Hero', item: true }]);
    });

    test('an added block is one change, with its fields marked added', () => {
        const [d] = diffRecord([sections], { sections: [hero] }, { sections: [hero, cta] });
        const added = d?.items?.[1];
        expect(added?.status).toBe('added');
        expect(added?.from).toBeNull();
        expect(added?.to).toBe(2);
        expect(added?.fields.every((f) => f.status === 'added')).toBe(true);
        expect(changesOf(d ? [d] : []).map((c) => c.kind)).toEqual(['added']);
    });

    test('a removed block stays where it was, after the block it followed', () => {
        const [d] = diffRecord([sections], { sections: [hero, cta, team] }, { sections: [hero, team] });
        expect(d?.items?.map((it) => `${it.key}:${it.status}`)).toEqual(['h1:same', 'x1:removed', 't1:same']);
        expect(d?.items?.[1]?.from).toBe(2);
    });

    test('a removed first block comes first', () => {
        const [d] = diffRecord([sections], { sections: [cta, hero] }, { sections: [hero] });
        expect(d?.items?.map((it) => it.key)).toEqual(['x1', 'h1']);
    });

    test('only the block that was moved is marked, not the one it shifted', () => {
        // Clients moved from 5 to 4: Team only shifted.
        const a = block('a', 'cta'),
            b = block('b', 'cta'),
            c = block('c', 'cta');
        const [d] = diffRecord(
            [sections],
            { sections: [a, b, c, team, clients] },
            { sections: [a, b, c, clients, team] },
        );
        const moved = d?.items?.filter((it) => it.moved);
        expect(moved?.map((it) => it.key)).toEqual(['c1']);
        expect(moved?.[0]?.moved).toBe('up');
        expect(moved?.[0]?.from).toBe(5);
        expect(moved?.[0]?.to).toBe(4);
        expect(d?.items?.find((it) => it.key === 't1')?.moved).toBeNull();
        expect(changesOf(d ? [d] : []).map((c) => `${c.kind}:${c.label}`)).toEqual(['moved:Call to action · Clients']);
    });

    test('a block moved down to the end', () => {
        const [d] = diffRecord([sections], { sections: [clients, hero, team] }, { sections: [hero, team, clients] });
        const moved = d?.items?.filter((it) => it.moved);
        expect(moved?.map((it) => `${it.key}:${it.moved}`)).toEqual(['c1:down']);
    });

    test('a shift caused by a removal is not a move', () => {
        const [d] = diffRecord([sections], { sections: [hero, cta, team] }, { sections: [hero, team] });
        expect(d?.items?.some((it) => it.moved)).toBe(false);
    });

    test('a moved block with a change inside counts both', () => {
        const [d] = diffRecord(
            [sections],
            { sections: [hero, team] },
            { sections: [{ ...team, heading: 'Our team' }, hero] },
        );
        expect(d?.changes).toBe(2);
        expect(
            changesOf(d ? [d] : [])
                .map((c) => c.kind)
                .sort(),
        ).toEqual(['changed', 'moved']);
    });

    test('items nested in a block: changed, added, and unchanged ones', () => {
        const after = block('f1', 'features', {
            heading: 'What we believe',
            items: [
                { _key: 'i1', title: 'Plain words', text: 'No jargon.', icon: 'leaf' },
                { _key: 'i2', title: 'On time', text: 'Dates agreed, and kept, every time.', icon: 'clock' },
                { _key: 'i3', title: 'Close by', text: 'A short walk.', icon: 'compass' },
            ],
        });
        const [d] = diffRecord([sections], { sections: [feat] }, { sections: [after] });
        const changes = changesOf(d ? [d] : []);
        expect(changes.map((c) => `${c.kind}:${c.path.join('.')}`)).toEqual([
            'changed:sections.f1.items.i2.text',
            'added:sections.f1.items.i3',
        ]);
        expect(changeGroup(changes[0] as (typeof changes)[number])).toEqual({
            group: ['Features', 'Items'],
            rest: ['On time'],
        });
        expect(changeGroup(changes[1] as (typeof changes)[number]).group).toEqual(['Features', 'Items']);
        expect(d?.items?.[0]?.fields.find((f) => f.field.name === 'items')?.items?.map((it) => it.status)).toEqual([
            'same',
            'changed',
            'added',
        ]);
    });

    test('a changed top-level field has no group', () => {
        const changes = changesOf(diffRecord([field('title')], { title: 'a' }, { title: 'b' }));
        expect(changeGroup(changes[0] as (typeof changes)[number])).toEqual({ group: [], rest: [] });
    });

    test('the type of a block names it; a group item goes by its text', () => {
        const [d] = diffRecord([features], { items: [] }, { items: [{ _key: 'i9', title: 'Close by' }] });
        expect(changesOf(d ? [d] : [])[0]?.label).toBe('Close by');
    });
});

describe('restoring one change', () => {
    const hero = block('h1', 'hero', { note: 'Old note', image: 'm1' });
    const team = block('t1', 'cta', { heading: 'Team' });
    const cta = block('x1', 'cta', { heading: 'Call' });
    const clients = block('c1', 'cta', { heading: 'Clients' });

    test('a top-level field takes the older value', () => {
        const before = { title: 'Old' };
        const after = { title: 'New' };
        const [c] = changesOf(diffRecord([field('title')], before, after));
        expect(restoreValue(c!, before, after)).toEqual({ field: 'title', value: 'Old' });
    });

    test('a field inside a block takes the older value, the rest of the draft stays', () => {
        const before = { sections: [hero, team] };
        const after = {
            sections: [
                { ...hero, note: 'New note', image: 'm2' },
                { ...team, heading: 'Our team' },
            ],
        };
        const changes = changesOf(diffRecord([sections], before, after));
        const note = changes.find((c) => c.id === 'sections.h1.note');
        const out = restoreValue(note!, before, after);
        expect(out.field).toBe('sections');
        expect(out.value).toEqual([
            { ...hero, image: 'm2' },
            { ...team, heading: 'Our team' },
        ]);
        // The draft's own value is not changed in place.
        expect((after.sections[0] as ListItem).note).toBe('New note');
    });

    test('an added block is removed', () => {
        const before = { sections: [hero] };
        const after = { sections: [hero, cta] };
        const [c] = changesOf(diffRecord([sections], before, after));
        expect(restoreValue(c!, before, after).value).toEqual([hero]);
    });

    test('a removed block is put back where it was', () => {
        const before = { sections: [hero, cta, team] };
        const after = { sections: [hero, team] };
        const [c] = changesOf(diffRecord([sections], before, after));
        expect(c?.kind).toBe('removed');
        expect(restoreValue(c!, before, after).value).toEqual([hero, cta, team]);
    });

    test('a moved block moves back', () => {
        const a = block('a', 'cta');
        const before = { sections: [a, team, clients] };
        const after = { sections: [clients, a, team] };
        const changes = changesOf(diffRecord([sections], before, after));
        expect(changes.map((c) => c.id)).toEqual(['sections.c1']);
        expect(restoreValue(changes[0]!, before, after).value).toEqual([a, team, clients]);
    });

    test('a nested item is restored inside its block', () => {
        const feat = (items: ListItem[]) => block('f1', 'features', { heading: 'H', items });
        const before = { sections: [feat([{ _key: 'i1', title: 'A', text: 'old' }])] };
        const after = {
            sections: [
                feat([
                    { _key: 'i1', title: 'A', text: 'new' },
                    { _key: 'i2', title: 'B' },
                ]),
            ],
        };
        const changes = changesOf(diffRecord([sections], before, after));
        const text = restoreValue(
            changes.find((c) => c.kind === 'changed')!,
            before,
            after,
        );
        expect(valueAt({ sections: text.value }, ['sections', 'f1', 'items', 'i1', 'text'])).toBe('old');
        const added = restoreValue(
            changes.find((c) => c.kind === 'added')!,
            before,
            after,
        );
        expect(valueAt({ sections: added.value }, ['sections', 'f1', 'items'])).toEqual([
            { _key: 'i1', title: 'A', text: 'new' },
        ]);
    });

    test('valueAt reads through keys', () => {
        const values = { sections: [hero] };
        expect(valueAt(values, ['sections', 'h1', 'note'])).toBe('Old note');
        expect(valueAt(values, ['sections', 'nope', 'note'])).toBeUndefined();
    });
});

describe('reads', () => {
    test('a link differs only in what a person changes, not in what a read adds', () => {
        const a = { type: 'record', collection: 'pages', id: 'p1', label: 'Visit us' } as Value;
        const b = { ...(a as object), _url: 'https://x.test/contact', _label: 'Contact' } as Value;
        expect(diffField(field('link', 'link'), a, b, ['link'], 'link').status).toBe('same');
    });

    test('a group item is named by its text, not by a choice before it', () => {
        const [d] = diffRecord(
            [features],
            { items: [] },
            { items: [{ _key: 'k', icon: 'leaf', title: 'Built to last' }] },
        );
        expect(changesOf(d ? [d] : [])[0]?.label).toBe('Built to last');
    });
});

describe('names', () => {
    test('blocks of one type are told apart by their text', () => {
        const callouts = field('notes', 'blocks', {
            blocks: [{ name: 'callout', label: 'Callout', help: '', fields: [field('heading')] }],
        });
        const items = [block('a', 'callout', { heading: 'Tip' }), block('b', 'callout', { heading: 'Note' })];
        const [d] = diffRecord([callouts], { notes: items }, { notes: [items[0] as ListItem] });
        expect(changesOf(d ? [d] : []).map((c) => c.label)).toEqual(['Callout · Note']);
        const [one] = diffRecord([sections], { sections: [] }, { sections: [block('h', 'hero', { note: 'Hi' })] });
        expect(changesOf(one ? [one] : []).map((c) => c.label)).toEqual(['Hero']);
    });
});
