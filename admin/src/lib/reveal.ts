import { createContext } from 'react';

import { t } from '@/lib/i18n';
import { asItems } from '@/lib/values';
import type { FieldMeta, Value } from '@/types';

// Click-to-edit (ADR 0032, phase 2). A field's place in the form is a dotted
// path, the same as in the site's data-pannier marks: a top-level field's
// name, then for a group or blocks field an item's _key and a sub-field
// (sections.b7Kq2mXa.heading). Each field's box in the form carries its path
// in data-field.

// RevealTarget is a field the form should show and focus, from a click in
// the preview. n changes on every request, so the same field can be asked
// for twice.
export interface RevealTarget {
    path: string;
    n: number;
}

// RevealContext tells the group and blocks inputs which item to unfold.
export const RevealContext = createContext<RevealTarget | null>(null);

// markLabels returns what the preview's outline says for each path of the
// record as the form holds it now, items included.
export function markLabels(fields: FieldMeta[], values: Record<string, Value>): Record<string, string> {
    const out: Record<string, string> = {};
    for (const f of fields) {
        walk(out, f.name, f, values[f.name] ?? null, '');
    }
    return out;
}

function walk(out: Record<string, string>, path: string, f: FieldMeta, value: Value, within: string) {
    out[path] = within ? t('preview.mark.sub', { field: f.label, item: within }) : f.label;
    if (f.kind !== 'group' && f.kind !== 'blocks') {
        return;
    }
    asItems(value).forEach((item, i) => {
        const block = f.kind === 'blocks' ? f.blocks?.find((b) => b.name === item._type) : undefined;
        const kind = f.kind === 'blocks' ? (block?.label ?? item._type ?? t('items.kindBlock')) : t('items.kindItem');
        const name = t('items.name', { kind, number: i + 1 });
        const at = `${path}.${item._key}`;
        out[at] = t('preview.mark.item', { field: f.label, item: name });
        for (const sf of (f.kind === 'blocks' ? block?.fields : f.fields) ?? []) {
            walk(out, `${at}.${sf.name}`, sf, (item[sf.name] as Value) ?? null, name);
        }
    });
}

const focusable = 'input:not([type=hidden]), textarea, select, [contenteditable="true"], button';

// fieldBox returns the box of the field at path in the form, or of the
// nearest field around it that is there (the item a hidden sub-field is
// in), with the path it found.
export function fieldBox(path: string): { box: HTMLElement; path: string } | null {
    const parts = path.split('.');
    while (parts.length > 0) {
        const at = parts.join('.');
        const box = window.document.querySelector<HTMLElement>(`[data-field="${CSS.escape(at)}"]`);
        if (box && !box.closest('[hidden]')) {
            return { box, path: at };
        }
        parts.pop();
    }
    return null;
}

// focusField puts the cursor in the field at path, scrolled into the middle
// of the form, and reports whether it could: an item's card gets focus on
// its header, a field on its input, or the input with an error.
export function focusField(path: string): boolean {
    const found = fieldBox(path);
    if (!found) {
        return false;
    }
    const { box } = found;
    const target =
        box.querySelector<HTMLElement>('[aria-invalid="true"]') ??
        box.querySelector<HTMLElement>(focusable) ??
        (box.tabIndex >= 0 ? box : null);
    if (!target) {
        return false;
    }
    target.focus({ preventScroll: true });
    const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    box.scrollIntoView({ block: 'center', behavior: still ? 'auto' : 'smooth' });
    return true;
}
