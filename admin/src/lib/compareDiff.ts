import type { BlockMeta, FieldMeta, ListItem, RichTextNode, Value } from '@/types';

import { asItems, sameValue } from './values';

// The change tree of comparing two versions of a record (ADR 0024, note
// of 2026-12-15): which fields, blocks, list items and fields inside them
// changed, were added, removed or moved, and the word-level differences
// inside text. Pure functions, so the mode (components/VersionCompare.tsx)
// draws what they find and the tests check them without a browser.
//
// "Before" is the older version, on the start side; "after" the newer,
// usually the draft, on the end side.

// --- Sequences --------------------------------------------------------------

export type SegOp = 'same' | 'del' | 'ins';

export interface Seg {
    op: SegOp;
    text: string;
}

// Past this many cells the longest common subsequence costs too much to
// work out in the browser; the two sides are then shown as replaced.
const maxCells = 4_000_000;

// diffSeq lines two sequences up by their longest common subsequence: each
// step keeps an element of both (same), drops one of a (del) or adds one
// of b (ins), in order.
export function diffSeq<T>(a: readonly T[], b: readonly T[], eq: (x: T, y: T) => boolean = Object.is) {
    const out: { op: SegOp; a?: T; b?: T }[] = [];
    let start = 0;
    while (start < a.length && start < b.length && eq(a[start] as T, b[start] as T)) {
        out.push({ op: 'same', a: a[start], b: b[start] });
        start++;
    }
    let endA = a.length;
    let endB = b.length;
    const tail: { op: SegOp; a?: T; b?: T }[] = [];
    while (endA > start && endB > start && eq(a[endA - 1] as T, b[endB - 1] as T)) {
        endA--;
        endB--;
        tail.unshift({ op: 'same', a: a[endA], b: b[endB] });
    }
    const n = endA - start;
    const m = endB - start;
    if (n === 0 || m === 0 || n * m > maxCells) {
        for (let i = start; i < endA; i++) out.push({ op: 'del', a: a[i] });
        for (let j = start; j < endB; j++) out.push({ op: 'ins', b: b[j] });
        return [...out, ...tail];
    }
    // lengths[i][j]: the longest common subsequence of a[i..] and b[j..].
    const w = m + 1;
    const lengths = new Uint32Array((n + 1) * w);
    for (let i = n - 1; i >= 0; i--) {
        for (let j = m - 1; j >= 0; j--) {
            lengths[i * w + j] = eq(a[start + i] as T, b[start + j] as T)
                ? (lengths[(i + 1) * w + j + 1] ?? 0) + 1
                : Math.max(lengths[(i + 1) * w + j] ?? 0, lengths[i * w + j + 1] ?? 0);
        }
    }
    let i = 0;
    let j = 0;
    while (i < n && j < m) {
        if (eq(a[start + i] as T, b[start + j] as T)) {
            out.push({ op: 'same', a: a[start + i], b: b[start + j] });
            i++;
            j++;
        } else if ((lengths[(i + 1) * w + j] ?? 0) >= (lengths[i * w + j + 1] ?? 0)) {
            out.push({ op: 'del', a: a[start + i] });
            i++;
        } else {
            out.push({ op: 'ins', b: b[start + j] });
            j++;
        }
    }
    for (; i < n; i++) out.push({ op: 'del', a: a[start + i] });
    for (; j < m; j++) out.push({ op: 'ins', b: b[start + j] });
    return [...out, ...tail];
}

// Words (letters and digits, with an apostrophe inside), runs of spaces,
// and each other character on its own, so punctuation changes on its own.
const tokenPattern = /\s+|[\p{L}\p{M}\p{N}_]+(?:['’][\p{L}\p{M}\p{N}_]+)*|[^\s]/gu;

export function tokens(text: string): string[] {
    return text.match(tokenPattern) ?? [];
}

// merge joins neighbouring segments of the same kind, and puts the removed
// text of a change before the added text.
function merge(segs: Seg[]): Seg[] {
    const out: Seg[] = [];
    let dels = '';
    let ins = '';
    const flush = () => {
        if (dels) out.push({ op: 'del', text: dels });
        if (ins) out.push({ op: 'ins', text: ins });
        dels = '';
        ins = '';
    };
    for (const s of segs) {
        if (s.text === '') continue;
        if (s.op === 'del') dels += s.text;
        else if (s.op === 'ins') ins += s.text;
        else {
            flush();
            const last = out[out.length - 1];
            if (last?.op === 'same') last.text += s.text;
            else out.push({ ...s });
        }
    }
    flush();
    return out;
}

// wordDiff marks what changed between two texts, word by word. A space
// kept between two changes joins them, so "red car" → "blue bike" reads as
// one replacement rather than two.
export function wordDiff(before: string, after: string): Seg[] {
    const steps = diffSeq(tokens(before), tokens(after));
    let segs = merge(steps.map((s) => ({ op: s.op, text: (s.op === 'ins' ? s.b : s.a) ?? '' })));
    for (;;) {
        const i = segs.findIndex(
            (s, k) =>
                s.op === 'same' &&
                /^\s+$/.test(s.text) &&
                k > 0 &&
                k < segs.length - 1 &&
                segs[k - 1]?.op !== 'same' &&
                segs[k + 1]?.op !== 'same',
        );
        if (i < 0) break;
        const space = segs[i]?.text ?? '';
        segs = merge([
            ...segs.slice(0, i),
            { op: 'del', text: space },
            { op: 'ins', text: space },
            ...segs.slice(i + 1),
        ]);
    }
    return segs;
}

// lineDiff marks what changed between two texts line by line, for JSON.
export function lineDiff(before: string, after: string): Seg[] {
    const lines = (s: string) => s.match(/[^\n]*\n|[^\n]+$/g) ?? [];
    const steps = diffSeq(lines(before), lines(after));
    return merge(steps.map((s) => ({ op: s.op, text: (s.op === 'ins' ? s.b : s.a) ?? '' })));
}

// side keeps the segments one side shows: the start side what was kept
// and removed, the end side what was kept and added.
export function side(segs: Seg[], which: 'before' | 'after'): Seg[] {
    return segs.filter((s) => s.op === 'same' || s.op === (which === 'before' ? 'del' : 'ins'));
}

// --- Sets: relations, multi-selects, media ----------------------------------

export interface Chip {
    value: string;
    op: SegOp;
}

// setDiff marks, for each side, the values it shares with the other
// (same), and those only it has: removed on the start side, added on the
// end side. Each side keeps its own order.
export function setDiff(before: readonly string[], after: readonly string[]): { before: Chip[]; after: Chip[] } {
    const inAfter = new Set(after);
    const inBefore = new Set(before);
    return {
        before: before.map((value) => ({ value, op: inAfter.has(value) ? 'same' : 'del' })),
        after: after.map((value) => ({ value, op: inBefore.has(value) ? 'same' : 'ins' })),
    };
}

// strings reads a value as a list of strings: the IDs of relations and
// media, a multi-select's options; one value is a list of one.
export function strings(value: Value | undefined): string[] {
    if (Array.isArray(value)) {
        return value.filter((v): v is string => typeof v === 'string');
    }
    return typeof value === 'string' && value !== '' ? [value] : [];
}

// --- Numbers and dates ------------------------------------------------------

// numberDelta is after minus before, or null when either is not a number.
export function numberDelta(before: Value | undefined, after: Value | undefined): number | null {
    const num = (v: Value | undefined) =>
        typeof v === 'number' ? v : typeof v === 'string' && v.trim() !== '' ? Number(v) : NaN;
    const a = num(before);
    const b = num(after);
    if (!Number.isFinite(a) || !Number.isFinite(b)) return null;
    // Rounded to what decimals store, so 0.1 + 0.2 reads as 0.3.
    return Math.round((b - a) * 1e9) / 1e9;
}

// dateDelta is how far after moved from before: in days for a date, and
// for a time in days, hours or minutes, whichever is whole and largest.
export function dateDelta(
    before: Value | undefined,
    after: Value | undefined,
): { n: number; unit: 'day' | 'hour' | 'minute' } | null {
    const time = (v: Value | undefined) => {
        if (typeof v !== 'string' || v === '') return NaN;
        // A plain date is midnight UTC, so a summer time change does not
        // make a day 23 hours long.
        return Date.parse(/^\d{4}-\d{2}-\d{2}$/.test(v) ? `${v}T00:00:00Z` : v);
    };
    const a = time(before);
    const b = time(after);
    if (!Number.isFinite(a) || !Number.isFinite(b) || a === b) return null;
    const minutes = Math.round((b - a) / 60_000);
    if (minutes % 1440 === 0) return { n: minutes / 1440, unit: 'day' };
    if (minutes % 60 === 0) return { n: minutes / 60, unit: 'hour' };
    return { n: minutes, unit: 'minute' };
}

// --- Rich text --------------------------------------------------------------

// RichBlock is a paragraph-like part of a rich text document: a
// paragraph, a heading, one item of a list, a paragraph of a quote, a code
// block, an image or a rule. Lists and quotes are split into their parts so
// that one changed item does not mark the whole list.
export interface RichBlock {
    kind: string;
    node: RichTextNode;
    text: string;
    // Equal for two blocks only when they are the same, marks included.
    sig: string;
}

function textOf(node: RichTextNode): string {
    if (node.type === 'text') return node.text ?? '';
    if (node.type === 'hardBreak') return '\n';
    if (node.type === 'image') return String(node.attrs?.caption ?? '') || String(node.attrs?.alt ?? '');
    return (node.content ?? []).map(textOf).join('');
}

export function richBlocks(doc: Value | undefined): RichBlock[] {
    const out: RichBlock[] = [];
    const add = (kind: string, node: RichTextNode) =>
        out.push({ kind, node, text: textOf(node), sig: `${kind}:${JSON.stringify(node)}` });
    const walk = (nodes: RichTextNode[], within: string) => {
        for (const node of nodes) {
            switch (node.type) {
                case 'bulletList':
                case 'orderedList':
                    for (const item of node.content ?? []) {
                        add(node.type === 'bulletList' ? 'bullet' : 'ordered', item);
                    }
                    break;
                case 'blockquote':
                    walk(node.content ?? [], 'quote');
                    break;
                case 'heading':
                    add(`h${Math.min(Math.max(Number(node.attrs?.level ?? 2), 2), 4)}`, node);
                    break;
                case 'paragraph':
                    add(within || 'p', node);
                    break;
                default:
                    add(node.type, node);
            }
        }
    };
    if (doc && typeof doc === 'object' && !Array.isArray(doc)) {
        walk((doc as RichTextNode).content ?? [], '');
    }
    return out;
}

export type RichOp = 'same' | 'changed' | 'formatting' | 'added' | 'removed';

export interface RichRow {
    op: RichOp;
    before?: RichBlock;
    after?: RichBlock;
    // For a changed block: its words, kept, removed and added.
    words?: Seg[];
}

// How alike two texts are, from 0 to 1, by the words they share.
function likeness(a: string, b: string): number {
    const wa = tokens(a).filter((w) => /\S/.test(w));
    const wb = tokens(b).filter((w) => /\S/.test(w));
    if (wa.length === 0 && wb.length === 0) return 1;
    const left = new Map<string, number>();
    for (const w of wa) left.set(w, (left.get(w) ?? 0) + 1);
    let common = 0;
    for (const w of wb) {
        const n = left.get(w) ?? 0;
        if (n > 0) {
            common++;
            left.set(w, n - 1);
        }
    }
    return (2 * common) / (wa.length + wb.length);
}

// richDiff lines up two rich text documents block by block. A block that
// is the same in both is kept; a removed block and an added one of the
// same kind that read alike are one changed block, with a word diff, or
// "formatting changed" when only their marks differ; the rest were removed
// or added.
export function richDiff(before: Value | undefined, after: Value | undefined): RichRow[] {
    const steps = diffSeq(richBlocks(before), richBlocks(after), (x, y) => x.sig === y.sig);
    const rows: RichRow[] = [];
    let dels: RichBlock[] = [];
    let ins: RichBlock[] = [];
    const flush = () => {
        let from = 0;
        const paired = new Map<number, number>();
        dels.forEach((d, i) => {
            for (let j = from; j < ins.length; j++) {
                const a = ins[j] as RichBlock;
                if (a.kind === d.kind && (d.text === a.text || likeness(d.text, a.text) >= 0.4)) {
                    paired.set(i, j);
                    from = j + 1;
                    return;
                }
            }
        });
        let j = 0;
        dels.forEach((d, i) => {
            const k = paired.get(i);
            if (k === undefined) {
                rows.push({ op: 'removed', before: d });
                return;
            }
            for (; j < k; j++) rows.push({ op: 'added', after: ins[j] });
            const a = ins[k] as RichBlock;
            rows.push(
                d.text === a.text
                    ? { op: 'formatting', before: d, after: a }
                    : { op: 'changed', before: d, after: a, words: wordDiff(d.text, a.text) },
            );
            j = k + 1;
        });
        for (; j < ins.length; j++) rows.push({ op: 'added', after: ins[j] });
        dels = [];
        ins = [];
    };
    for (const s of steps) {
        if (s.op === 'del' && s.a) dels.push(s.a);
        else if (s.op === 'ins' && s.b) ins.push(s.b);
        else {
            flush();
            rows.push({ op: 'same', before: s.a, after: s.b });
        }
    }
    flush();
    return rows;
}

// --- The change tree --------------------------------------------------------

export type FieldStatus = 'same' | 'changed' | 'added' | 'removed';

// FieldDiff is a field's two values and what changed. path is where the
// value is: the field's name, then for each list an item's _key and the
// sub-field's name ("sections", "k1", "heading"). schemaPath is the field's
// place in the schema, without keys, as titles of related records are
// keyed ("sections.heading").
export interface FieldDiff {
    field: FieldMeta;
    path: string[];
    schemaPath: string;
    // added or removed when its item was.
    status: FieldStatus;
    before: Value | undefined;
    after: Value | undefined;
    // A group or blocks field's items, in the order the mode shows them.
    items?: ItemDiff[];
    // How many changes it holds, as the counter counts them.
    changes: number;
}

// ItemDiff is an item of a group or blocks field: where it was and is
// (positions from 1), whether it was moved by the person rather than
// shifted by others, and its fields.
export interface ItemDiff {
    key: string;
    path: string[];
    status: FieldStatus;
    moved: 'up' | 'down' | null;
    from: number | null;
    to: number | null;
    block?: BlockMeta;
    before?: ListItem;
    after?: ListItem;
    fields: FieldDiff[];
    changes: number;
}

export function isList(field: FieldMeta): boolean {
    return field.kind === 'group' || field.kind === 'blocks';
}

// subFields are an item's fields: its block type's, or the group's.
export function subFields(field: FieldMeta, item: ListItem | undefined): { block?: BlockMeta; fields: FieldMeta[] } {
    if (field.kind === 'blocks') {
        const block = field.blocks?.find((b) => b.name === item?._type);
        return { block, fields: block?.fields ?? [] };
    }
    return { fields: field.fields ?? [] };
}

// diffRecord compares two records' values field by field. A field missing
// from both (hidden from the role) is left out.
export function diffRecord(
    fields: readonly FieldMeta[],
    before: Record<string, Value | undefined>,
    after: Record<string, Value | undefined>,
): FieldDiff[] {
    return fields
        .filter((f) => f.name in before || f.name in after)
        .map((f) => diffField(f, before[f.name], after[f.name], [f.name], f.name));
}

// comparable is the part of a value a person changes: a link without the
// keys a read adds (_url, _label, _state), which a save ignores.
function comparable(field: FieldMeta, value: Value | undefined): Value {
    if (field.kind === 'link' && value && typeof value === 'object' && !Array.isArray(value)) {
        return Object.fromEntries(Object.entries(value).filter(([k]) => !k.startsWith('_'))) as Value;
    }
    return value ?? null;
}

export function diffField(
    field: FieldMeta,
    before: Value | undefined,
    after: Value | undefined,
    path: string[],
    schemaPath: string,
    inherited?: 'added' | 'removed',
): FieldDiff {
    if (isList(field)) {
        const items = diffItems(field, asItems(before), asItems(after), path, schemaPath, inherited);
        const changes = items.reduce((n, it) => n + it.changes, 0);
        return {
            field,
            path,
            schemaPath,
            status: inherited ?? (changes > 0 ? 'changed' : 'same'),
            before,
            after,
            items,
            changes,
        };
    }
    const same = sameValue(comparable(field, before), comparable(field, after));
    return {
        field,
        path,
        schemaPath,
        status: inherited ?? (same ? 'same' : 'changed'),
        before,
        after,
        changes: inherited || same ? 0 : 1,
    };
}

function itemFields(
    field: FieldMeta,
    before: ListItem | undefined,
    after: ListItem | undefined,
    path: string[],
    schemaPath: string,
    inherited?: 'added' | 'removed',
) {
    const { block, fields } = subFields(field, after ?? before);
    return {
        block,
        fields: fields.map((sf) =>
            diffField(
                sf,
                before?.[sf.name],
                after?.[sf.name],
                [...path, sf.name],
                `${schemaPath}.${sf.name}`,
                inherited,
            ),
        ),
    };
}

// stableKeys are the keys of the items that kept their order: the longest
// run of shared keys in the same order on both sides. The other shared
// items were moved; the items between them only shifted. Where two runs
// are as long (two neighbours swapped), the item that went up is the one
// marked as moved, as a person moves an item up to put it first.
function stableKeys(before: ListItem[], after: ListItem[]): Set<string> {
    const at = new Map(after.map((it, i) => [it._key, i]));
    const shared = before.filter((it) => at.has(it._key)).map((it) => ({ key: it._key, to: at.get(it._key) ?? 0 }));
    // The longest decreasing run from the end, by patience sorting: ties
    // keep the later items, which went down.
    const seq = [...shared].reverse().map((s) => ({ key: s.key, v: -s.to }));
    const tails: number[] = [];
    const prev: number[] = [];
    seq.forEach((s, i) => {
        let lo = 0;
        let hi = tails.length;
        while (lo < hi) {
            const mid = (lo + hi) >> 1;
            if ((seq[tails[mid] as number]?.v ?? 0) < s.v) lo = mid + 1;
            else hi = mid;
        }
        prev[i] = lo > 0 ? (tails[lo - 1] as number) : -1;
        tails[lo] = i;
    });
    const keep = new Set<string>();
    for (let i = tails[tails.length - 1] ?? -1; i >= 0; i = prev[i] ?? -1) {
        keep.add(seq[i]?.key ?? '');
    }
    return keep;
}

function diffItems(
    field: FieldMeta,
    before: ListItem[],
    after: ListItem[],
    path: string[],
    schemaPath: string,
    inherited?: 'added' | 'removed',
): ItemDiff[] {
    if (inherited) {
        const list = inherited === 'added' ? after : before;
        return list.map((it, i) => {
            const b = inherited === 'removed' ? it : undefined;
            const a = inherited === 'added' ? it : undefined;
            const p = [...path, it._key];
            return {
                key: it._key,
                path: p,
                status: inherited,
                moved: null,
                from: b ? i + 1 : null,
                to: a ? i + 1 : null,
                before: b,
                after: a,
                ...itemFields(field, b, a, p, schemaPath, inherited),
                changes: 0,
            };
        });
    }
    const beforeAt = new Map(before.map((it, i) => [it._key, i]));
    const afterAt = new Map(after.map((it, i) => [it._key, i]));
    const stable = stableKeys(before, after);
    const make = (key: string): ItemDiff => {
        const bi = beforeAt.get(key);
        const ai = afterAt.get(key);
        const b = bi === undefined ? undefined : before[bi];
        const a = ai === undefined ? undefined : after[ai];
        const p = [...path, key];
        if (!b || !a) {
            const status = b ? 'removed' : 'added';
            return {
                key,
                path: p,
                status,
                moved: null,
                from: bi === undefined ? null : bi + 1,
                to: ai === undefined ? null : ai + 1,
                before: b,
                after: a,
                ...itemFields(field, b, a, p, schemaPath, status),
                changes: 1,
            };
        }
        const inner = itemFields(field, b, a, p, schemaPath);
        const innerChanges = inner.fields.reduce((n, f) => n + f.changes, 0);
        const moved = stable.has(key) ? null : (ai ?? 0) < (bi ?? 0) ? 'up' : 'down';
        return {
            key,
            path: p,
            status: innerChanges > 0 ? 'changed' : 'same',
            moved,
            from: (bi ?? 0) + 1,
            to: (ai ?? 0) + 1,
            before: b,
            after: a,
            ...inner,
            changes: innerChanges + (moved ? 1 : 0),
        };
    };
    // The newer order, with each removed item after the item it followed.
    const removedAfter = new Map<string, ListItem[]>();
    let anchor = '';
    for (const it of before) {
        if (afterAt.has(it._key)) {
            anchor = it._key;
            continue;
        }
        removedAfter.set(anchor, [...(removedAfter.get(anchor) ?? []), it]);
    }
    const order = [
        ...(removedAfter.get('') ?? []),
        ...after.flatMap((it) => [it, ...(removedAfter.get(it._key) ?? [])]),
    ];
    return order.map((it) => make(it._key));
}

// --- Changes, in order ------------------------------------------------------

export type ChangeKind = 'changed' | 'added' | 'removed' | 'moved';

// A step of the trail to a change: an item (its name) or a list field
// inside an item (its label).
export interface TrailStep {
    label: string;
    item: boolean;
}

// Change is one change the counter steps through: a field that changed,
// or an item added, removed or moved. Changes inside an item that was
// added or removed are part of that one change.
export interface Change {
    id: string;
    kind: ChangeKind;
    path: string[];
    trail: TrailStep[];
    label: string;
    field?: FieldDiff;
    item?: ItemDiff;
    // The list field an item change belongs to.
    list?: FieldDiff;
}

// itemName names an item: its block type's label and its first line of
// text, or for a group's item its first line of text, else "Item n".
export function itemName(
    field: FieldMeta,
    item: ListItem | undefined,
    position: number,
): { kind: string; text: string } {
    const { block, fields } = subFields(field, item);
    // A line of text names it, not a choice such as an icon.
    const filled = (sf: FieldMeta) => {
        const v = item?.[sf.name];
        return typeof v === 'string' && v.trim() !== '';
    };
    const textual = (sf: FieldMeta) => ['text', 'longtext', 'email', 'url', 'slug'].includes(sf.kind);
    const first = fields.find((sf) => textual(sf) && filled(sf)) ?? fields.find(filled);
    const value = first ? item?.[first.name] : undefined;
    const text = typeof value === 'string' ? (value.trim().split('\n')[0] ?? '') : '';
    return { kind: block?.label ?? (field.kind === 'blocks' ? (item?._type ?? '') : ''), text: text || `${position}` };
}

// itemLabel is an item's one name: a block's type, or with several blocks
// of that type in the list, its type and its text ("Callout · Tip"); a
// group item's text.
export function itemLabel(field: FieldMeta, item: ItemDiff, siblings: readonly ItemDiff[] = []): string {
    const name = itemName(field, item.after ?? item.before, item.to ?? item.from ?? 0);
    if (!name.kind) return name.text;
    const kindOf = (it: ItemDiff) => (it.after ?? it.before)?._type;
    const twins = siblings.filter((it) => kindOf(it) === kindOf(item)).length;
    return twins > 1 ? `${name.kind} · ${name.text}` : name.kind;
}

export function changesOf(diffs: readonly FieldDiff[]): Change[] {
    const out: Change[] = [];
    const walk = (fd: FieldDiff, trail: TrailStep[]) => {
        if (fd.changes === 0) return;
        if (!fd.items) {
            out.push({
                id: fd.path.join('.'),
                kind: 'changed',
                path: fd.path,
                trail,
                label: fd.field.label,
                field: fd,
            });
            return;
        }
        const here = trail.length > 0 ? [...trail, { label: fd.field.label, item: false }] : trail;
        for (const it of fd.items) {
            if (it.changes === 0) continue;
            const label = itemLabel(fd.field, it, fd.items);
            if (it.status === 'added' || it.status === 'removed' || it.moved) {
                out.push({
                    id: it.path.join('.'),
                    kind: it.status === 'added' || it.status === 'removed' ? it.status : 'moved',
                    path: it.path,
                    trail: here,
                    label,
                    item: it,
                    list: fd,
                });
            }
            if (it.status === 'added' || it.status === 'removed') continue;
            for (const f of it.fields) walk(f, [...here, { label, item: true }]);
        }
    };
    for (const fd of diffs) walk(fd, []);
    return out;
}

// changeGroup splits a change's trail for the list of changes: the heading
// it goes under (up to its top-level item, and the lists inside it that
// follow), and the rest, which goes before its own label.
export function changeGroup(change: Change): { group: string[]; rest: string[] } {
    const first = change.trail.findIndex((s) => s.item);
    if (first < 0) return { group: change.trail.map((s) => s.label), rest: [] };
    let end = first + 1;
    while (end < change.trail.length && !change.trail[end]?.item) end++;
    return {
        group: change.trail.slice(0, end).map((s) => s.label),
        rest: change.trail.slice(end).map((s) => s.label),
    };
}

// --- Restoring --------------------------------------------------------------

function findItem(list: Value | undefined, key: string): ListItem | undefined {
    return asItems(list).find((it) => it._key === key);
}

// valueAt reads the value at a path in a record's values.
export function valueAt(values: Record<string, Value | undefined>, path: readonly string[]): Value | undefined {
    let value: Value | undefined = values[path[0] ?? ''];
    for (let i = 1; i + 1 < path.length; i += 2) {
        const item = findItem(value, path[i] ?? '');
        if (!item) return undefined;
        value = item[path[i + 1] ?? ''];
    }
    return value;
}

// update returns a copy of value with the list at path (pairs of key and
// field after the top-level field) changed by fn.
function updateList(value: Value | undefined, path: readonly string[], fn: (items: ListItem[]) => ListItem[]): Value {
    const items = asItems(value).map((it) => ({ ...it }));
    if (path.length === 0) return fn(items);
    const [key, name, ...rest] = path;
    return items.map((it) => (it._key === key ? { ...it, [name ?? '']: updateList(it[name ?? ''], rest, fn) } : it));
}

// placeLike puts item into items where it stood in order: after the
// nearest item before it in that order that items still has, else first.
function placeLike(items: ListItem[], item: ListItem, order: ListItem[]): ListItem[] {
    const rest = items.filter((it) => it._key !== item._key);
    const at = order.findIndex((it) => it._key === item._key);
    for (let i = at - 1; i >= 0; i--) {
        const k = rest.findIndex((it) => it._key === order[i]?._key);
        if (k >= 0) return [...rest.slice(0, k + 1), item, ...rest.slice(k + 1)];
    }
    return [item, ...rest];
}

// restoreValue works out what undoing one change writes: the top-level
// field it is in and that field's new value, the newer side's value with
// the older side's put back in that one place. A changed field takes the
// older value; an added item goes, a removed item comes back where it was,
// a moved item moves back.
export function restoreValue(
    change: Change,
    before: Record<string, Value | undefined>,
    after: Record<string, Value | undefined>,
): { field: string; value: Value } {
    const top = change.path[0] ?? '';
    const now = after[top] ?? null;
    if (change.kind === 'changed') {
        const old = structuredClone(valueAt(before, change.path) ?? null);
        if (change.path.length === 1) return { field: top, value: old };
        // ["sections", "k1", "heading"]: the list is sections, the item k1.
        const listPath = change.path.slice(1, -2);
        const key = change.path[change.path.length - 2] ?? '';
        const name = change.path[change.path.length - 1] ?? '';
        return {
            field: top,
            value: updateList(now, listPath, (items) =>
                items.map((it) => (it._key === key ? { ...it, [name]: old } : it)),
            ),
        };
    }
    const key = change.path[change.path.length - 1] ?? '';
    const listPath = change.path.slice(1, -1);
    const oldList = asItems(valueAt(before, change.path.slice(0, -1)));
    return {
        field: top,
        value: updateList(now, listPath, (items) => {
            if (change.kind === 'added') return items.filter((it) => it._key !== key);
            const item =
                change.kind === 'removed'
                    ? structuredClone(oldList.find((it) => it._key === key))
                    : items.find((it) => it._key === key);
            return item ? placeLike(items, item, oldList) : items;
        }),
    };
}
