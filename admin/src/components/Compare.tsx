import { usePage } from '@inertiajs/react';
import { ChevronDown, Columns2, Copy, Image as ImageIcon, X, type LucideIcon } from 'lucide-react';
import { Fragment, useLayoutEffect, useRef, type ReactNode } from 'react';

import { display } from '@/lib/format';
import { thumbnailURL } from '@/lib/media';
import { t } from '@/lib/i18n';
import type { DocumentProps, FieldMeta, ListItem, RichTextNode, Value } from '@/types';

import { hasValue } from './FieldCards';
import { summary } from './Locales';
import { asLink } from './LinkInput';
import { Trans } from './Trans';
import { Badge, IconButton, Menu } from './ui';
import { optionLabel } from './MultiSelectInput';

// Side-by-side compare (ADR 0029, note of 2026-12-10). While the editor
// compares the language it edits with another and has room for both, each
// field is one row: on the left its input, as always; on the right its
// value in the other language, read-only, with "Copy from …". The right
// column only shows: it has no inputs, no ids that clash with the form's,
// and nothing focusable but its Copy buttons, so the tab order goes down
// the form as it does without compare. Shared fields span both columns.

// What the right column shows: another language (ADR 0029). Comparing
// versions is a mode of its own (VersionCompare.tsx, ADR 0024, note of
// 2026-12-15), which shares the heads' look, the hatch and ValueView. The
// cells, the list rows and the buttons read their words from it.
export interface CompareSide {
    // The language the values are in, for lang and dir.
    code: string;
    dir: 'ltr' | 'rtl';
    // Names a value of the column for screen readers: "Title, English".
    fieldLabel: (field: string) => string;
    // The button that puts the value into the input on the left.
    action: string;
    actionLabel: (field: string) => string;
    actionIcon: LucideIcon;
    // What an empty value says.
    empty: string;
    // An item on the left that the column lacks, and one only it has.
    itemMissing: string;
    notHere: string;
}

// localeSide is the right column for another language; editing names the
// language of the inputs on the left.
export function localeSide(code: string, dir: 'ltr' | 'rtl', label: string, editing: string): CompareSide {
    return {
        code,
        dir,
        fieldLabel: (field) => t('locale.compareFieldLabel', { field, locale: label }),
        action: t('locale.copyFrom', { locale: label }),
        actionLabel: (field) => t('locale.copyFieldFrom', { locale: label, field }),
        actionIcon: Copy,
        empty: t('locale.notTranslated'),
        itemMissing: t('locale.itemMissing', { locale: label }),
        notHere: t('locale.notInLocaleYet', { locale: editing }),
    };
}

// The least width of either column, and the space between them. Below
// this the editor compares stacked, under each input, as before.
export const minCompareColumn = 420;
const compareGap = 32;
// The card's own padding on either side (FieldCard's sm:p-5).
const cardPadding = 40;

export function compareFits(room: number): boolean {
    return room >= 2 * minCompareColumn + compareGap + cardPadding;
}

// The two columns of a row: the card's fields, the column heads and the
// title share it, so they line up.
export const compareGridClass = 'grid grid-cols-2 items-start gap-x-8';

// The right column's cell. The rows have no rule between the columns: each
// value is its own box (ADR 0024, note of 2026-12-15).
const rightCellClass = 'relative min-w-0';

// CompareHeads name the columns, over them and sticky while the page
// scrolls: the language edited, and the other with a way to switch it on
// sites with more than two languages, and to stop comparing.
export function CompareHeads({
    editing,
    editingCode,
    other,
    otherCode,
    choices,
    onPick,
    onStop,
}: {
    editing: string;
    editingCode: string;
    other: string;
    otherCode: string;
    // The languages the right column may show instead.
    choices: { code: string; label: string }[];
    onPick: (code: string) => void;
    onStop: () => void;
}) {
    return (
        // Sticky to the scroller's edge, not to its padding (Page's pt-5
        // sm:pt-7), so nothing scrolls by above it.
        <div className="sticky -top-5 z-20 -mt-1 mb-3 bg-canvas pt-1 pb-1 sm:-top-7">
            <div
                role="group"
                aria-label={t('locale.compareColumns')}
                className={`${compareGridClass} items-center rounded-xl bg-surface px-4 py-1.5 shadow-card sm:px-5`}
            >
                <p className="flex min-h-8 min-w-0 items-center gap-1.5 text-[13px] text-subtle">
                    <Trans
                        k="locale.compareEditing"
                        params={{ locale: editing }}
                        values={{
                            b: (text) => (
                                <span lang={editingCode} className="truncate font-semibold text-fg">
                                    {text}
                                </span>
                            ),
                        }}
                    />
                </p>
                {/* A rule in the gap only as tall as the text. */}
                <div className="relative flex min-h-8 min-w-0 items-center gap-1 before:absolute before:top-1/2 before:-start-4 before:h-4 before:w-px before:-translate-y-1/2 before:bg-line">
                    <p className="flex min-w-0 items-center gap-1.5 text-[13px] text-subtle">
                        <Trans
                            k="locale.compareShown"
                            params={{ locale: other }}
                            values={{
                                b: (text) =>
                                    choices.length > 0 ? (
                                        <Menu
                                            label={t('locale.compareWith')}
                                            align="start"
                                            items={choices.map((c) => ({
                                                label: c.label,
                                                onSelect: () => onPick(c.code),
                                            }))}
                                            trigger={(props) => (
                                                <button
                                                    type="button"
                                                    {...props}
                                                    aria-label={t('locale.compareSwitch', { locale: other })}
                                                    className="-ms-2 inline-flex h-8 min-w-0 items-center gap-1.5 rounded-md px-2 font-semibold text-fg hover:bg-hover"
                                                >
                                                    <Columns2 className="size-3.5 shrink-0 text-subtle" aria-hidden />
                                                    <span lang={otherCode} className="truncate">
                                                        {text}
                                                    </span>
                                                    <ChevronDown
                                                        className="size-3.5 shrink-0 text-subtle"
                                                        aria-hidden
                                                    />
                                                </button>
                                            )}
                                        />
                                    ) : (
                                        <span className="flex min-w-0 items-center gap-1.5 font-semibold text-fg">
                                            <Columns2 className="size-3.5 shrink-0 text-subtle" aria-hidden />
                                            <span lang={otherCode} className="truncate">
                                                {text}
                                            </span>
                                        </span>
                                    ),
                            }}
                        />
                    </p>
                    <IconButton icon={X} label={t('locale.stopComparing')} onClick={onStop} className="ms-auto" />
                </div>
            </div>
        </div>
    );
}

// CompareRow is one field across both columns: its input on the left and
// its value in the other language on the right.
export function CompareRow({ left, right, hidden }: { left: ReactNode; right: ReactNode; hidden?: boolean }) {
    return (
        <div className={compareGridClass} hidden={hidden}>
            {left}
            <div className={rightCellClass}>{right}</div>
        </div>
    );
}

// ActionButton puts the column's value into the input on the left: "Copy
// from English", "Restore the live value".
function ActionButton({ side, field, onCopy }: { side: CompareSide; field: string; onCopy: () => void }) {
    const Icon = side.actionIcon;
    return (
        <button
            type="button"
            onClick={onCopy}
            aria-label={side.actionLabel(field)}
            className="-my-0.5 inline-flex h-6 shrink-0 items-center gap-1 rounded px-1.5 text-[12px] font-medium text-muted hover:bg-hover hover:text-fg"
        >
            <Icon className="size-3" aria-hidden />
            {side.action}
        </button>
    );
}

// CompareCell is a field's value in the right column: its label in the
// row the input's label takes, so the values line up, then the value.
// untranslated marks a field the language on the left has not translated
// while this one has it, with a quiet chip.
export function CompareCell({
    field,
    value,
    side,
    onCopy,
    title = false,
    untranslated = false,
}: {
    field: FieldMeta;
    value: Value | undefined;
    side: CompareSide;
    // Puts the value into the input; left out where it cannot.
    onCopy?: () => void;
    // The document's title, shown as a heading is.
    title?: boolean;
    untranslated?: boolean;
}) {
    const name = side.fieldLabel(field.label);
    const { code, dir } = side;
    if (title) {
        return (
            <div role="group" aria-label={name} className="min-w-0">
                {hasValue(value) ? (
                    <p
                        lang={code || undefined}
                        dir={dir}
                        className="text-[24px] leading-tight font-semibold tracking-[-0.02em] break-words text-muted"
                    >
                        {display(value ?? null)}
                    </p>
                ) : (
                    <p className="py-1.5 text-[14px] text-subtle italic">{side.empty}</p>
                )}
                {onCopy && (
                    <div className="mt-1 flex items-center gap-2">
                        <ActionButton side={side} field={field.label} onCopy={onCopy} />
                    </div>
                )}
            </div>
        );
    }
    return (
        <div role="group" aria-label={name} className="min-w-0 space-y-1.5">
            <div className="flex min-h-5 items-center gap-2">
                <span aria-hidden className="min-w-0 flex-1 truncate text-[13px] font-medium text-subtle">
                    {field.label}
                </span>
                {untranslated && <Badge>{t('locale.notTranslatedYet')}</Badge>}
                {onCopy && <ActionButton side={side} field={field.label} onCopy={onCopy} />}
            </div>
            <ValueView field={field} value={value} code={code} dir={dir} path={field.name} empty={side.empty} />
        </div>
    );
}

// Hatch stands in for what one side lacks: an item not in a version, a
// block not translated yet.
export function Hatch({ children }: { children: ReactNode }) {
    return (
        <p className="flex min-h-[2.125rem] items-center justify-center rounded-md px-3 text-[12px] text-subtle italic ring-1 ring-line ring-inset [background:repeating-linear-gradient(135deg,transparent_0_6px,var(--hover)_6px_7px)]">
            {children}
        </p>
    );
}

export const boxClass =
    'min-h-[2.125rem] rounded-md bg-raised px-2.5 py-1.5 text-[14px] break-words text-fg ring-1 ring-line';

// ValueView shows a value read-only, in the shape its input gives it: text
// as text, rich text formatted, a file by its name, related records by
// their titles. path is the field's place in the schema, without item
// positions, as the document's titles are keyed.
export function ValueView({
    field,
    value,
    code,
    dir,
    path,
    empty = t('locale.notTranslated'),
}: {
    field: FieldMeta;
    value: Value | undefined;
    code: string;
    dir: 'ltr' | 'rtl';
    path: string;
    // What an empty value says: a field not translated, or a sub-field
    // with no value.
    empty?: string;
}) {
    const { document } = usePage<{ document?: DocumentProps }>().props;
    if (
        value === null ||
        value === undefined ||
        (field.kind !== 'boolean' && !hasValue(value) && !Array.isArray(value))
    ) {
        if (field.readDefault !== undefined) {
            // A site string (ADR 0040) not written there: the site shows
            // its default from the code.
            return (
                <p className="text-[13px] text-subtle">
                    <span className="italic">{t('locale.compareDefault')}</span> {field.readDefault}
                </p>
            );
        }
        return <p className="py-1.5 text-[13px] text-subtle italic">{empty}</p>;
    }
    const titles = document?.titles?.[path];
    switch (field.kind) {
        case 'richtext':
            return (
                <div lang={code || undefined} dir={dir} className={`${boxClass} rich-text px-3 py-2 text-[15px]`}>
                    <RichTextView node={value as RichTextNode} />
                </div>
            );
        case 'media': {
            const ids = Array.isArray(value) ? (value as string[]) : [value as string];
            return (
                <ul className="space-y-1.5">
                    {ids.map((id) => {
                        const item = document?.media?.[id];
                        const thumb = item?.mime_type.startsWith('image/') ? thumbnailURL(item) : null;
                        return (
                            <li key={id} className={`${boxClass} flex items-center gap-2.5 py-1.5`}>
                                {thumb ? (
                                    <img src={thumb} alt="" className="size-9 shrink-0 rounded object-cover" />
                                ) : (
                                    <span className="grid size-9 shrink-0 place-items-center rounded bg-hover text-subtle">
                                        <ImageIcon className="size-4" aria-hidden />
                                    </span>
                                )}
                                <span className="min-w-0 truncate">{item?.filename ?? `${id.slice(0, 8)}…`}</span>
                            </li>
                        );
                    })}
                </ul>
            );
        }
        case 'link': {
            const link = asLink(value);
            const ref = link?.type === 'record' && link.collection && link.id ? `${link.collection}:${link.id}` : '';
            const text =
                link?.label ||
                link?._label ||
                (ref ? display(titles?.[ref] ?? null) : '') ||
                link?.url ||
                display(value);
            return (
                <p lang={code || undefined} dir={dir} className={boxClass}>
                    {text}
                </p>
            );
        }
        case 'color':
            return (
                <p className={`${boxClass} flex items-center gap-2`}>
                    <span
                        className="size-4 shrink-0 rounded ring-1 ring-line-strong"
                        style={{ background: display(value) }}
                        aria-hidden
                    />
                    {display(value)}
                </p>
            );
        case 'json':
            return (
                <pre className={`${boxClass} overflow-x-auto font-mono text-[12px] whitespace-pre-wrap`}>
                    {JSON.stringify(value, null, 2)}
                </pre>
            );
        case 'select':
            return (
                <p lang={code || undefined} dir={dir} className={boxClass}>
                    {optionLabel(field, display(value))}
                </p>
            );
        default:
            return (
                <p lang={code || undefined} dir={dir} className={`${boxClass} whitespace-pre-line`}>
                    {summary(field, value, titles)}
                </p>
            );
    }
}

// RichTextView draws a rich text document read-only, with the editor's
// typography (.rich-text). A link is underlined but not a link, so the
// column holds nothing to tab to; an image is named by its text.
export function RichTextView({ node }: { node: RichTextNode }) {
    return <>{(node.content ?? []).map((child, i) => richNode(child, i))}</>;
}

// RichNodeView draws one node of a rich text document; inline, only what
// it holds (a paragraph's text without the paragraph).
export function RichNodeView({ node, inline = false }: { node: RichTextNode; inline?: boolean }) {
    return <>{inline ? (node.content ?? []).map((child, i) => richNode(child, i)) : richNode(node, 0)}</>;
}

function richNode(node: RichTextNode, key: number): ReactNode {
    const kids = (node.content ?? []).map((child, i) => richNode(child, i));
    switch (node.type) {
        case 'text': {
            let out: ReactNode = node.text ?? '';
            for (const mark of node.marks ?? []) {
                switch (mark.type) {
                    case 'bold':
                        out = <strong>{out}</strong>;
                        break;
                    case 'italic':
                        out = <em>{out}</em>;
                        break;
                    case 'underline':
                        out = <u>{out}</u>;
                        break;
                    case 'strike':
                        out = <s>{out}</s>;
                        break;
                    case 'code':
                        out = <code>{out}</code>;
                        break;
                    case 'link':
                        out = (
                            <span
                                className="text-accent-text underline underline-offset-2"
                                title={String(mark.attrs?.href ?? '')}
                            >
                                {out}
                            </span>
                        );
                        break;
                }
            }
            return <Fragment key={key}>{out}</Fragment>;
        }
        case 'paragraph':
            return <p key={key}>{kids}</p>;
        case 'heading': {
            const level = Number(node.attrs?.level ?? 2);
            return level <= 2 ? (
                <h2 key={key}>{kids}</h2>
            ) : level === 3 ? (
                <h3 key={key}>{kids}</h3>
            ) : (
                <h4 key={key}>{kids}</h4>
            );
        }
        case 'bulletList':
            return <ul key={key}>{kids}</ul>;
        case 'orderedList':
            return (
                <ol key={key} start={Number(node.attrs?.start ?? 1)}>
                    {kids}
                </ol>
            );
        case 'listItem':
            return <li key={key}>{kids}</li>;
        case 'blockquote':
            return <blockquote key={key}>{kids}</blockquote>;
        case 'codeBlock':
            return (
                <pre key={key}>
                    <code>{kids}</code>
                </pre>
            );
        case 'horizontalRule':
            return <hr key={key} />;
        case 'hardBreak':
            return <br key={key} />;
        case 'image': {
            const text = String(node.attrs?.caption ?? '') || String(node.attrs?.alt ?? '');
            return (
                <p key={key} className="flex items-center gap-1.5 text-[13px] text-muted">
                    <ImageIcon className="size-3.5 shrink-0" aria-hidden />
                    {text ? t('locale.compareImageNamed', { text }) : t('locale.compareImage')}
                </p>
            );
        }
        default:
            return <Fragment key={key}>{kids}</Fragment>;
    }
}

// ListCompare is what a group or blocks field (ListInput) draws beside its
// items while comparing side by side: the field's Copy button in its label
// row, each item's counterpart in the other language, matched by _key, and
// the items only the other language has, each a row of its own with the
// hatch on the left.
export interface ListCompare {
    head: ReactNode;
    item: (item: ListItem, open: boolean) => ReactNode;
    rest: ReactNode;
}

// listCompare builds a ListCompare for a list field from its items in the
// right column.
export function listCompare({
    field,
    other,
    mine,
    side,
    onCopy,
}: {
    field: FieldMeta;
    other: Value | undefined;
    // The items on the left, to tell which items only the other has.
    mine: Value | undefined;
    side: CompareSide;
    onCopy?: () => void;
}): ListCompare {
    const items = Array.isArray(other) ? (other as ListItem[]) : [];
    const mineItems = Array.isArray(mine) ? (mine as ListItem[]) : [];
    const byKey = new Map(items.map((it) => [it._key, it]));
    const here = new Set(mineItems.map((it) => it._key));
    // Items copied from one language to the other keep their keys and line
    // up by them. Lists that share no key at all were written apart in each
    // language (as sample content often is): they line up by place.
    const byPlace = items.length > 0 && mineItems.length > 0 && !items.some((it) => here.has(it._key));
    const twinOf = (item: ListItem) =>
        byPlace ? items[mineItems.findIndex((it) => it._key === item._key)] : byKey.get(item._key);
    const only = byPlace ? items.slice(mineItems.length) : items.filter((it) => !here.has(it._key));
    const has = other !== null && other !== undefined;
    return {
        head: (
            <div role="group" aria-label={side.fieldLabel(field.label)} className="flex min-h-6 items-center gap-2">
                <span className="min-w-0 flex-1 truncate text-[13px] text-subtle">
                    {!has
                        ? side.empty
                        : items.length === 0
                          ? t('field.none')
                          : t('items.count', { count: items.length })}
                </span>
                {onCopy && <ActionButton side={side} field={field.label} onCopy={onCopy} />}
            </div>
        ),
        item: (item, open) => {
            const twin = twinOf(item);
            return twin ? (
                <ItemView field={field} item={twin} open={open} side={side} twinOf={item._key} />
            ) : (
                <Hatch>{side.itemMissing}</Hatch>
            );
        },
        rest:
            only.length > 0 ? (
                <ul className="space-y-2">
                    {only.map((it, i) => (
                        <li key={it._key} className={compareGridClass}>
                            <Hatch>{side.notHere}</Hatch>
                            <ItemView
                                field={field}
                                item={it}
                                open={false}
                                side={side}
                                position={mineItems.length + i + 1}
                            />
                        </li>
                    ))}
                </ul>
            ) : null,
    };
}

// useLineUp keeps an item's fields in the right column level with the same
// fields in the item's card on the left (ADR 0024, note of 2026-12-15), so
// the two cards read row by row: each field's top moves down to its twin's
// where the left one is lower, as an input is taller than its value.
function useLineUp(box: React.RefObject<HTMLDivElement | null>, list: string, key: string | undefined, open: boolean) {
    useLayoutEffect(() => {
        const right = box.current;
        if (!right || !key || !open) {
            return;
        }
        const card = window.document.querySelector<HTMLElement>(`[data-field="${CSS.escape(`${list}.${key}`)}"]`);
        if (!card) {
            return;
        }
        const align = () => {
            const rows = Array.from(right.querySelectorAll<HTMLElement>('[data-twin]'));
            for (const row of rows) {
                row.style.marginTop = '';
            }
            // Row by row, as each margin moves the rows after it.
            for (const row of rows) {
                const twin = card.querySelector<HTMLElement>(
                    `[data-field="${CSS.escape(`${list}.${key}.${row.dataset.twin ?? ''}`)}"]`,
                );
                if (!twin) continue;
                const gap = twin.getBoundingClientRect().top - row.getBoundingClientRect().top;
                if (gap > 1) {
                    row.style.marginTop = `${parseFloat(getComputedStyle(row).marginTop || '0') + gap}px`;
                }
            }
        };
        align();
        const observer = new ResizeObserver(align);
        observer.observe(card);
        return () => observer.disconnect();
    }, [box, list, key, open]);
}

// ItemView is an item of a group or blocks field in the right column: a
// card with the same header height as the item's card on the left, open
// while that one is open, with its sub-fields' values lined up with the
// left card's (twinOf is the key of the item on the left).
function ItemView({
    field,
    item,
    open,
    side,
    twinOf,
    position,
}: {
    field: FieldMeta;
    item: ListItem;
    open: boolean;
    side: CompareSide;
    twinOf?: string;
    position?: number;
}) {
    const { code, dir } = side;
    const box = useRef<HTMLDivElement>(null);
    useLineUp(box, field.name, twinOf, open);
    const block = field.kind === 'blocks' ? field.blocks?.find((b) => b.name === item._type) : undefined;
    const fields = field.kind === 'blocks' ? (block?.fields ?? []) : (field.fields ?? []);
    const first = fields.find(
        (sf) => display(item[sf.name] ?? null).trim() !== '' && typeof item[sf.name] === 'string',
    );
    const name = block?.label ?? (field.kind === 'blocks' ? (item._type ?? '') : '');
    return (
        <div
            role="group"
            aria-label={side.fieldLabel(name || field.label)}
            className="rounded-lg bg-raised ring-1 ring-line"
        >
            <div className="flex h-10 min-w-0 items-center gap-2 px-3 text-[13px]">
                {position !== undefined && (
                    <span className="w-4 shrink-0 text-end text-[12px] text-subtle tabular-nums">{position}</span>
                )}
                {name && <span className="shrink-0 font-medium">{name}</span>}
                {first && (
                    <span lang={code || undefined} dir={dir} className={`min-w-0 truncate ${name ? 'text-muted' : ''}`}>
                        {name ? `· ${display(item[first.name] ?? null)}` : display(item[first.name] ?? null)}
                    </span>
                )}
            </div>
            {open && fields.length > 0 && (
                <div ref={box} className="space-y-4 border-t border-line px-4 py-4">
                    {fields.map((sf) => (
                        <div key={sf.name} data-twin={sf.name} className="space-y-1.5">
                            <p className="text-[13px] font-medium text-subtle">{sf.label}</p>
                            {sf.kind === 'group' || sf.kind === 'blocks' ? (
                                <p lang={code || undefined} dir={dir} className={boxClass}>
                                    {hasValue(item[sf.name]) ? summary(sf, item[sf.name]) : t('field.none')}
                                </p>
                            ) : (
                                <ValueView
                                    field={sf}
                                    value={item[sf.name]}
                                    code={code}
                                    dir={dir}
                                    path={`${field.name}.${sf.name}`}
                                    empty={t('field.none')}
                                />
                            )}
                        </div>
                    ))}
                </div>
            )}
        </div>
    );
}
