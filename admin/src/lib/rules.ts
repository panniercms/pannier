import type { FieldKind } from '@/types';

// Rules (ADR 0041, docs/rules.md): a field shown only while a rule holds
// (When) or required only while one holds (RequiredWhen). This evaluator
// is the admin's twin of schema/rules.go, which the store runs on every
// write; both run the vectors in schema/testdata/rules, so they cannot
// drift apart. Change both together.

export interface Rule {
    field?: string;
    op?: string;
    value?: unknown;
    and?: Rule[];
    or?: Rule[];
    not?: Rule;
}

// What a rule needs of a field: its name and kind, and its own rules.
export interface RuleField {
    name: string;
    kind: FieldKind;
    required?: boolean;
    when?: Rule | null;
    requiredWhen?: Rule | null;
    keepWhenHidden?: boolean;
    fields?: RuleField[];
    blocks?: { name: string; fields: RuleField[] }[];
}

type Values = Record<string, unknown>;

// A scope is what rules are evaluated against: sibling fields and their
// values, and for an item's sub-fields the record's top level (root), which
// names starting with "/" read. A field hidden by its own rule reads as
// empty.
export interface Scope {
    fields: RuleField[];
    values: Values;
    root: Scope | null;
    hidden: Map<string, boolean>;
    busy: Set<string>;
}

export function scope(fields: RuleField[], values: Values, root: Scope | null = null): Scope {
    return { fields, values, root, hidden: new Map(), busy: new Set() };
}

function lookup(s: Scope, name: string): [RuleField | undefined, unknown] {
    let sc = s;
    if (name.startsWith('/')) {
        name = name.slice(1);
        if (s.root) {
            sc = s.root;
        }
    }
    const f = sc.fields.find((x) => x.name === name);
    if (!f || isHidden(f, sc)) {
        return [f, null];
    }
    return [f, sc.values[name]];
}

// isHidden reports whether f's When rule fails in s.
export function isHidden(f: RuleField, s: Scope): boolean {
    if (!f.when) {
        return false;
    }
    const known = s.hidden.get(f.name);
    if (known !== undefined) {
        return known;
    }
    if (s.busy.has(f.name)) {
        return false; // A cycle, which the registry refuses at startup.
    }
    s.busy.add(f.name);
    const h = !holds(f.when, s);
    s.busy.delete(f.name);
    s.hidden.set(f.name, h);
    return h;
}

// isRequired reports whether a shown field must have a value: Required, or
// RequiredWhen while its rule holds.
export function isRequired(f: RuleField, s: Scope): boolean {
    return !!f.required || (!!f.requiredWhen && holds(f.requiredWhen, s));
}

export function holds(r: Rule | null | undefined, s: Scope): boolean {
    if (!r) {
        return true;
    }
    if (r.not) {
        return !holds(r.not, s);
    }
    if (r.and) {
        return r.and.every((sub) => holds(sub, s));
    }
    if (r.or) {
        return r.or.some((sub) => holds(sub, s));
    }
    const [f, v] = lookup(s, r.field ?? '');
    if (!f) {
        return false;
    }
    return matches(f, r.op ?? '', r.value, v);
}

function matches(f: RuleField, op: string, want: unknown, v: unknown): boolean {
    const empty = blank(f, v);
    if (op === 'null') {
        return empty === (want === true);
    }
    if (f.kind === 'relations' || f.kind === 'multiselect') {
        // Options compare as text, case and all; IDs ignoring case.
        const have = f.kind === 'multiselect' ? textList(v) : idList(v);
        const wants = f.kind === 'multiselect' ? textList(want) : idList(want);
        const hits = wants.filter((w) => have.includes(w)).length;
        switch (op) {
            case 'eq':
            case 'any':
                return hits > 0;
            case 'ne':
            case 'none':
                return hits === 0;
            case 'all':
                return wants.length > 0 && hits === wants.length;
        }
        return false;
    }
    if (empty) {
        return op === 'ne' || op === 'nin';
    }
    switch (op) {
        case 'eq':
            return equalAs(f, v, want);
        case 'ne':
            return !equalAs(f, v, want);
        case 'in':
        case 'nin': {
            const found = asList(want).some((w) => equalAs(f, v, w));
            return found === (op === 'in');
        }
        case 'lt':
        case 'lte':
        case 'gt':
        case 'gte': {
            const c = compareAs(f, v, want);
            if (c === null) {
                return false;
            }
            return op === 'lt' ? c < 0 : op === 'lte' ? c <= 0 : op === 'gt' ? c > 0 : c >= 0;
        }
        case 'contains':
        case 'starts': {
            const have = lower(text(v));
            const needle = lower(text(want));
            return op === 'contains' ? have.includes(needle) : have.startsWith(needle);
        }
    }
    return false;
}

// lower lower-cases each character on its own, as Go's strings.ToLower
// does (no context-dependent forms), and turns a final sigma into σ, as
// the server's search and rules do, so "ΛΌΓΟΣ" contains "λόγος".
function lower(s: string): string {
    return Array.from(s, (c) => c.toLowerCase())
        .join('')
        .replaceAll('ς', 'σ');
}

// blank reports whether v leaves f empty: null, "", an empty list or an
// empty rich text document.
export function blank(f: Pick<RuleField, 'kind'>, v: unknown): boolean {
    if (v === null || v === undefined || v === '') {
        return true;
    }
    if (Array.isArray(v)) {
        return v.length === 0;
    }
    if (f.kind === 'richtext' && typeof v === 'object') {
        return emptyDoc(v as { type?: string; content?: unknown[] });
    }
    return false;
}

// emptyDoc reports whether a rich text document holds nothing but empty
// paragraphs, as richtext.IsEmpty does.
function emptyDoc(doc: { type?: string; content?: unknown[] }): boolean {
    return (doc.content ?? []).every((block) => {
        const b = block as { type?: string; content?: unknown[] };
        return b.type === 'paragraph' && (b.content ?? []).length === 0;
    });
}

function asList(v: unknown): unknown[] {
    if (v === null || v === undefined) {
        return [];
    }
    return Array.isArray(v) ? v : [v];
}

function idList(v: unknown): string[] {
    return asList(v)
        .filter((x): x is string => typeof x === 'string')
        .map((x) => x.trim().toLowerCase());
}

function textList(v: unknown): string[] {
    return asList(v).filter((x): x is string => typeof x === 'string');
}

function text(v: unknown): string {
    return typeof v === 'string' ? v : String(v);
}

// linkRef is what a link points at, as schema.LinkRef writes it:
// "collection:id" or "media:id", in lower case; "" for an address.
function linkRef(v: unknown): string {
    if (!v || typeof v !== 'object' || Array.isArray(v)) {
        return '';
    }
    const link = v as { type?: unknown; collection?: unknown; id?: unknown };
    const id = typeof link.id === 'string' ? link.id.toLowerCase() : '';
    if (!/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(id)) {
        return '';
    }
    if (link.type === 'media') {
        return `media:${id}`;
    }
    if (link.type === 'record' && typeof link.collection === 'string' && link.collection !== '') {
        return `${link.collection.toLowerCase()}:${id}`;
    }
    return '';
}

function equalAs(f: RuleField, a: unknown, b: unknown): boolean {
    switch (f.kind) {
        case 'integer':
        case 'decimal':
        case 'datetime':
            return compareAs(f, a, b) === 0;
        case 'boolean':
            return typeof a === 'boolean' && typeof b === 'boolean' && a === b;
        case 'relation':
        case 'media':
            return text(a).toLowerCase() === text(b).toLowerCase();
        case 'link': {
            const ref = linkRef(a);
            return ref !== '' && ref === text(b).trim().toLowerCase();
        }
        case 'color':
            return expandColor(text(a)) === expandColor(text(b));
    }
    return text(a) === text(b);
}

function compareAs(f: RuleField, a: unknown, b: unknown): number | null {
    switch (f.kind) {
        case 'integer':
        case 'decimal': {
            const x = decimal(a);
            const y = decimal(b);
            return x && y ? compareDecimals(x, y) : null;
        }
        case 'datetime': {
            const x = instant(a);
            const y = instant(b);
            return x === null || y === null ? null : Math.sign(x - y);
        }
    }
    const x = text(a);
    const y = text(b);
    return x < y ? -1 : x > y ? 1 : 0;
}

interface Decimal {
    negative: boolean;
    whole: string; // without leading zeros
    fraction: string; // without trailing zeros
}

// decimal reads an exact number from a number or decimal text.
function decimal(v: unknown): Decimal | null {
    let s: string;
    if (typeof v === 'number') {
        if (!Number.isFinite(v)) {
            return null;
        }
        s = String(v);
        if (/e/i.test(s)) {
            s = v.toFixed(20);
        }
    } else if (typeof v === 'string') {
        s = v.trim();
    } else {
        return null;
    }
    const m = /^([+-]?)(\d*)(?:\.(\d*))?$/.exec(s);
    if (!m || (m[2] === '' && (m[3] ?? '') === '')) {
        return null;
    }
    const whole = (m[2] ?? '').replace(/^0+/, '');
    const fraction = (m[3] ?? '').replace(/0+$/, '');
    const zero = whole === '' && fraction === '';
    return { negative: m[1] === '-' && !zero, whole, fraction };
}

function compareDecimals(a: Decimal, b: Decimal): number {
    if (a.negative !== b.negative) {
        return a.negative ? -1 : 1;
    }
    const sign = a.negative ? -1 : 1;
    if (a.whole.length !== b.whole.length) {
        return a.whole.length < b.whole.length ? -sign : sign;
    }
    if (a.whole !== b.whole) {
        return a.whole < b.whole ? -sign : sign;
    }
    const n = Math.max(a.fraction.length, b.fraction.length);
    const x = a.fraction.padEnd(n, '0');
    const y = b.fraction.padEnd(n, '0');
    return x === y ? 0 : x < y ? -sign : sign;
}

// instant reads a date-time to the millisecond. Only full RFC 3339 times,
// with a zone, as the API sends them.
function instant(v: unknown): number | null {
    if (typeof v !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.test(v.trim())) {
        return null;
    }
    const t = Date.parse(v.trim());
    return Number.isNaN(t) ? null : t;
}

function expandColor(s: string): string {
    s = s.trim().toLowerCase();
    if (s.length === 4 && s.startsWith('#')) {
        return `#${s[1]}${s[1]}${s[2]}${s[2]}${s[3]}${s[3]}`;
    }
    return s;
}

// --- In the form ---------------------------------------------------------

// hasRules reports whether any field, or sub-field at any depth, has a rule.
export function hasRules(fields: RuleField[]): boolean {
    return fields.some(
        (f) =>
            !!f.when ||
            !!f.requiredWhen ||
            hasRules(f.fields ?? []) ||
            (f.blocks ?? []).some((b) => hasRules(b.fields)),
    );
}

// itemFields returns the sub-fields of one item of list field f.
export function itemFields(f: RuleField, item: Values): RuleField[] {
    if (f.kind === 'group') {
        return f.fields ?? [];
    }
    return f.blocks?.find((b) => b.name === item._type)?.fields ?? [];
}

// hiddenNames returns the names of the fields that their rules hide.
export function hiddenNames(s: Scope): Set<string> {
    return new Set(s.fields.filter((f) => isHidden(f, s)).map((f) => f.name));
}

// isHiddenPath reports whether the value at path ("sections.0.link") is
// hidden: its top-level field, or a sub-field in its item, at any depth.
export function isHiddenPath(top: Scope, path: string): boolean {
    const parts = path.split('.');
    let s = top;
    for (let i = 0; i < parts.length; i += 2) {
        const f = s.fields.find((x) => x.name === parts[i]);
        if (!f) {
            return false;
        }
        if (isHidden(f, s)) {
            return true;
        }
        const index = parts[i + 1];
        if (index === undefined || !/^\d+$/.test(index)) {
            return false;
        }
        const items = s.values[f.name];
        const item = Array.isArray(items) ? (items[Number(index)] as Values | undefined) : undefined;
        if (!item || typeof item !== 'object') {
            return false;
        }
        s = scope(itemFields(f, item), item, top);
    }
    return false;
}

// withoutHidden returns the values a save sends: without the top-level
// fields that rules hide (the server clears them when no locale shows
// them), and with hidden sub-fields of items emptied, since a list is
// sent whole. Fields with keepWhenHidden are sent as they are.
export function withoutHidden(fields: RuleField[], values: Values, ruleValues: Values = values): Values {
    const top = scope(fields, ruleValues);
    const out: Values = {};
    for (const [name, v] of Object.entries(values)) {
        const f = fields.find((x) => x.name === name);
        if (f && f.when && !f.keepWhenHidden && isHidden(f, top)) {
            continue;
        }
        out[name] = f && (f.kind === 'group' || f.kind === 'blocks') ? clearItems(f, v, top) : v;
    }
    return out;
}

function clearItems(f: RuleField, v: unknown, root: Scope): unknown {
    if (!Array.isArray(v)) {
        return v;
    }
    return v.map((raw) => {
        const item = raw as Values;
        const fields = itemFields(f, item);
        const s = scope(fields, item, root);
        const out: Values = { ...item };
        for (const sf of fields) {
            if (sf.when && !sf.keepWhenHidden && isHidden(sf, s)) {
                out[sf.name] = sf.kind === 'group' || sf.kind === 'blocks' ? [] : sf.kind === 'relations' ? [] : null;
            } else if (sf.kind === 'group' || sf.kind === 'blocks') {
                out[sf.name] = clearItems(sf, item[sf.name], root);
            }
        }
        return out;
    });
}
