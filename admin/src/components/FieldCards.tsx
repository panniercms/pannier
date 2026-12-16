import { Plus } from 'lucide-react';
import type { ReactNode } from 'react';

import { cardClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { FieldMeta, RichTextNode, Value } from '@/types';

// The editor's fields in cards (docs/admin-layout.md). A field's section
// names its card; fields without one share the first card, which has no
// title. A collapsed field that is empty waits as a "+ Label" button at the
// foot of its card until someone opens it.

export interface FieldGroup {
    // The card's title; empty for the first card.
    title: string;
    fields: FieldMeta[];
}

// groupFields puts fields into cards: the untitled one first, then each
// section in the order its first field is declared.
export function groupFields(fields: FieldMeta[]): FieldGroup[] {
    const groups: FieldGroup[] = [{ title: '', fields: [] }];
    for (const field of fields) {
        const title = field.section?.trim() ?? '';
        let group = groups.find((g) => g.title === title);
        if (!group) {
            group = { title, fields: [] };
            groups.push(group);
        }
        group.fields.push(field);
    }
    return groups.filter((g) => g.fields.length > 0);
}

// hasValue reports whether a field holds something worth showing: text,
// a choice, true, a list with items, or rich text with any content.
export function hasValue(value: Value | undefined): boolean {
    if (value === null || value === undefined || value === '' || value === false) {
        return false;
    }
    if (Array.isArray(value)) {
        return value.length > 0;
    }
    if (typeof value === 'object' && 'type' in value && value.type === 'doc') {
        return !isBlank(value);
    }
    return true;
}

// isBlank reports whether a rich text node is empty paragraphs only.
function isBlank(node: RichTextNode): boolean {
    if (node.text) {
        return false;
    }
    if (node.type !== 'doc' && node.type !== 'paragraph') {
        return false;
    }
    return (node.content ?? []).every(isBlank);
}

// Half-width fields (schema.Half, ADR 0041) share a row in pairs once the
// card is at least 32rem wide; on a narrower card (a phone, or the editor
// beside a preview) every field is full width. fieldsGridClass goes on the
// element that holds the fields, inside an element with @container, and
// fieldWidthClass on each field's own element.
export const fieldsGridClass = 'grid grid-cols-1 gap-x-4 @min-[32rem]:grid-cols-2';

export function fieldWidthClass(field: Pick<FieldMeta, 'half'>): string {
    return field.half ? 'min-w-0' : 'min-w-0 @min-[32rem]:col-span-2';
}

// FieldCard draws one card of fields. shows says whether a collapsed field
// is open; onOpen opens one, and is left out when nothing can be added,
// such as on a version shown read-only, which then leaves empty collapsed
// fields out altogether. lead is shown above the fields, such as the
// search-result preview. side lays the fields out one per row, as rows of
// the side-by-side compare (Compare.tsx) are, rather than in pairs.
export function FieldCard({
    group,
    shows,
    render,
    onOpen,
    lead,
    side = false,
    id,
}: {
    // An id for the card, to bring the cursor to it.
    id?: string;
    group: FieldGroup;
    shows: (field: FieldMeta) => boolean;
    render: (field: FieldMeta) => ReactNode;
    onOpen?: (field: FieldMeta) => void;
    lead?: ReactNode;
    side?: boolean;
}) {
    const open = group.fields.filter((f) => !f.collapsed || shows(f));
    const folded = onOpen ? group.fields.filter((f) => f.collapsed && !shows(f)) : [];
    if (open.length === 0 && folded.length === 0 && !lead) {
        return null;
    }
    return (
        <section
            id={id}
            tabIndex={id ? -1 : undefined}
            aria-label={group.title || undefined}
            className={`${cardClass} ${id ? 'scroll-mt-4 outline-none' : ''}`}
        >
            {group.title && <h2 className="px-4 pt-4 text-[14px] font-semibold sm:px-5">{group.title}</h2>}
            {lead}
            {open.length > 0 && (
                <div className="@container p-4 sm:p-5">
                    <div className={`${side ? 'grid grid-cols-1' : fieldsGridClass} gap-y-6`}>{open.map(render)}</div>
                </div>
            )}
            {onOpen && folded.length > 0 && (
                <div
                    role="group"
                    aria-label={t('editor.moreFields')}
                    className={`flex flex-wrap gap-1.5 px-4 pb-3.5 sm:px-5 ${open.length > 0 ? '-mt-1' : 'pt-3'}`}
                >
                    {folded.map((f) => (
                        <button
                            key={f.name}
                            type="button"
                            onClick={() => onOpen(f)}
                            title={f.help || undefined}
                            aria-label={t('editor.addField', { label: f.label })}
                            // A long label wraps inside the chip, beside its icon,
                            // rather than spilling out of a fixed height.
                            className="inline-flex min-h-7 max-w-full items-start gap-1 rounded-md bg-hover py-1 pe-2.5 ps-2 text-start text-[13px] leading-5 text-muted transition-colors hover:bg-line hover:text-fg"
                        >
                            <Plus className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                            <span className="min-w-0">{f.label}</span>
                        </button>
                    ))}
                </div>
            )}
        </section>
    );
}
