import { ArrowRight, Image as ImageIcon, Link2 } from 'lucide-react';
import type { ReactNode } from 'react';

import {
    dateDelta,
    lineDiff,
    numberDelta,
    richDiff,
    setDiff,
    side as sideOf,
    strings,
    wordDiff,
    type Chip,
    type FieldDiff,
    type RichBlock,
    type Seg,
} from '@/lib/compareDiff';
import { display, relatedTitles } from '@/lib/format';
import { formatLocale, formatNumber, t } from '@/lib/i18n';
import { thumbnailURL } from '@/lib/media';
import type { FieldMeta, MediaItem, Titles, Value } from '@/types';

import { Hatch, RichNodeView, boxClass } from './Compare';

export { Hatch };
import { hasValue } from './FieldCards';
import { asLink } from './LinkInput';
import { optionLabel } from './MultiSelectInput';

// A value as the comparison of versions shows it (ADR 0024, note of
// 2026-12-15), for each kind of field: on the start side (before) with what
// the newer side removed struck through, on the end side (after) with what
// it added underlined, inline (before → after, for narrow screens), or
// once, for a field that is the same in both. Colour is never alone: a
// removal is struck through and an addition underlined, and a screen
// reader hears "removed:" and "added:".

export type DiffSide = 'before' | 'after' | 'inline' | 'single';

// What a side's values point at: the titles of related records, by the
// field's schema path, and media items by ID.
export interface Lookup {
    titles: Titles;
    media: Record<string, MediaItem>;
}

// The tints of a removal and an addition, from the admin's danger and
// success tokens.
export const delClass = 'rounded-sm bg-danger-soft line-through decoration-danger decoration-1';
export const insClass = 'rounded-sm bg-success-soft underline decoration-success decoration-2 underline-offset-2';

function Mark({ op, children }: { op: Seg['op']; children: ReactNode }) {
    if (op === 'same') {
        return <>{children}</>;
    }
    return op === 'del' ? (
        <del className={`${delClass} no-underline`}>
            <span className="sr-only">{t('compare.removedText')} </span>
            {children}
        </del>
    ) : (
        <ins className={`${insClass} no-underline`}>
            <span className="sr-only">{t('compare.addedText')} </span>
            {children}
        </ins>
    );
}

export function Words({ segs }: { segs: Seg[] }) {
    return (
        <>
            {segs.map((s, i) => (
                <Mark key={i} op={s.op}>
                    {s.text}
                </Mark>
            ))}
        </>
    );
}

// The box of a value of a side: its ring in the colour of what happened
// to it, when the whole value was replaced.
function edge(op: Seg['op'] | null): string {
    return op === 'del' ? 'ring-danger/60' : op === 'ins' ? 'ring-success/60' : 'ring-line';
}

function Empty() {
    return <p className="py-1.5 text-[13px] text-subtle italic">{t('compare.empty')}</p>;
}

// Arrow between before and after, inline; it points the other way right
// to left.
function Arrow() {
    return <ArrowRight className="size-3.5 shrink-0 text-subtle rtl:-scale-x-100" aria-hidden />;
}

function ChipView({ chip, label, icon }: { chip: Chip; label: string; icon?: ReactNode }) {
    const tone =
        chip.op === 'del'
            ? 'bg-danger-soft ring-danger/40 line-through decoration-danger'
            : chip.op === 'ins'
              ? 'bg-success-soft ring-success/40'
              : 'bg-surface ring-line';
    return (
        <li
            className={`inline-flex max-w-full items-center gap-1.5 rounded-md px-2 py-0.5 text-[13px] text-fg ring-1 ${tone}`}
        >
            {chip.op !== 'same' && (
                <span className="sr-only">{chip.op === 'del' ? t('compare.removedText') : t('compare.addedText')}</span>
            )}
            {icon}
            <span className="min-w-0 truncate">{label}</span>
        </li>
    );
}

function Chips({ chips, label }: { chips: Chip[]; label: (value: string) => string }) {
    if (chips.length === 0) {
        return <Empty />;
    }
    return (
        <ul className={`${boxClass} flex flex-wrap gap-1.5`}>
            {chips.map((c, i) => (
                <ChipView key={`${c.value}-${i}`} chip={c} label={label(c.value)} />
            ))}
        </ul>
    );
}

function MediaList({ chips, lookup }: { chips: Chip[]; lookup: Lookup }) {
    if (chips.length === 0) {
        return <Empty />;
    }
    return (
        <ul className="space-y-1.5">
            {chips.map((c, i) => {
                const item = lookup.media[c.value];
                const thumb = item?.mime_type.startsWith('image/') ? thumbnailURL(item) : null;
                const ring =
                    c.op === 'del'
                        ? 'ring-2 ring-danger'
                        : c.op === 'ins'
                          ? 'ring-2 ring-success'
                          : 'ring-1 ring-line-strong/40';
                const facts = item
                    ? [item.mime_type, item.width && item.height ? `${item.width}×${item.height}` : '']
                          .filter(Boolean)
                          .join(' · ')
                    : '';
                return (
                    <li
                        key={`${c.value}-${i}`}
                        className={`${boxClass} flex items-center gap-3 py-1.5 ${edge(c.op === 'same' ? null : c.op)}`}
                    >
                        {thumb ? (
                            <img src={thumb} alt="" className={`h-12 w-16 shrink-0 rounded object-cover ${ring}`} />
                        ) : (
                            <span
                                className={`grid h-12 w-16 shrink-0 place-items-center rounded bg-hover text-subtle ${ring}`}
                            >
                                <ImageIcon className="size-4" aria-hidden />
                            </span>
                        )}
                        <span className="min-w-0">
                            <span className="block truncate">
                                {c.op !== 'same' && (
                                    <span className="sr-only">
                                        {c.op === 'del' ? t('compare.removedText') : t('compare.addedText')}{' '}
                                    </span>
                                )}
                                {item?.filename ?? `${c.value.slice(0, 8)}…`}
                            </span>
                            {facts && <span className="block truncate text-[12px] text-subtle">{facts}</span>}
                        </span>
                    </li>
                );
            })}
        </ul>
    );
}

// A rich text block: the editor's typography, with its words marked when
// it changed, or tinted whole when it was added or removed.
function Block({ block, words, op }: { block: RichBlock; words?: Seg[]; op: Seg['op'] }) {
    const body = words ? <Words segs={words} /> : <RichNodeView node={block.node} inline />;
    const tint = op === 'del' ? delClass : op === 'ins' ? insClass : '';
    const inner = words || op === 'same' ? body : <Mark op={op}>{body}</Mark>;
    switch (block.kind) {
        case 'h2':
            return <h2 className={words ? '' : tint}>{inner}</h2>;
        case 'h3':
            return <h3 className={words ? '' : tint}>{inner}</h3>;
        case 'h4':
            return <h4 className={words ? '' : tint}>{inner}</h4>;
        case 'bullet':
            return (
                <ul>
                    <li className={words ? '' : tint}>{inner}</li>
                </ul>
            );
        case 'ordered':
            return (
                <ol>
                    <li className={words ? '' : tint}>{inner}</li>
                </ol>
            );
        case 'quote':
            return (
                <blockquote>
                    <p className={words ? '' : tint}>{inner}</p>
                </blockquote>
            );
        case 'p':
            return <p className={words ? '' : tint}>{inner}</p>;
        default:
            return <div className={words ? '' : tint}>{words ? body : <RichNodeView node={block.node} />}</div>;
    }
}

function FormattingMark() {
    return (
        <span className="ms-1.5 inline-flex h-5 items-center rounded bg-warning-soft px-1.5 align-middle text-[11px] font-medium text-warning not-italic no-underline">
            {t('compare.formattingChanged')}
        </span>
    );
}

function RichDiff({
    before,
    after,
    at,
    code,
    dir,
}: {
    before: Value | undefined;
    after: Value | undefined;
    at: DiffSide;
    code: string;
    dir: 'ltr' | 'rtl';
}) {
    const rows = richDiff(before, after);
    const out: ReactNode[] = [];
    rows.forEach((r, i) => {
        if (r.op === 'same') {
            const b = at === 'before' ? r.before : r.after;
            if (b) out.push(<Block key={i} block={b} op="same" />);
        } else if (r.op === 'changed' && r.words && r.before && r.after) {
            const words =
                at === 'before' ? sideOf(r.words, 'before') : at === 'after' ? sideOf(r.words, 'after') : r.words;
            out.push(<Block key={i} block={at === 'before' ? r.before : r.after} words={words} op="same" />);
        } else if (r.op === 'formatting' && r.before && r.after) {
            const b = at === 'before' ? r.before : r.after;
            out.push(
                <div key={i} className="relative">
                    <Block block={b} op="same" />
                    {at !== 'before' && <FormattingMark />}
                </div>,
            );
        } else if (r.op === 'removed' && r.before && at !== 'after') {
            out.push(<Block key={i} block={r.before} op="del" />);
        } else if (r.op === 'added' && r.after && at !== 'before') {
            out.push(<Block key={i} block={r.after} op="ins" />);
        }
    });
    if (out.length === 0) {
        return <Empty />;
    }
    return (
        <div lang={code || undefined} dir={dir} className={`${boxClass} rich-text px-3 py-2 text-[15px]`}>
            {out}
        </div>
    );
}

// The words of a single value: a text, a select's choice, a link.
function linkText(
    value: Value | undefined,
    titles: Record<string, Value> | undefined,
): { text: string; target: string } {
    const link = asLink(value ?? null);
    const ref = link?.type === 'record' && link.collection && link.id ? `${link.collection}:${link.id}` : '';
    const title = ref ? display(titles?.[ref] ?? null) : '';
    const text = link?.label || link?._label || title || link?.url || display(value ?? null);
    const target = link?.type === 'url' ? (link.url ?? '') : title;
    return { text, target: target && target !== text ? target : '' };
}

function Plain({
    children,
    code,
    dir,
    op = null,
    className = '',
}: {
    children: ReactNode;
    code: string;
    dir: 'ltr' | 'rtl';
    op?: Seg['op'] | null;
    className?: string;
}) {
    return (
        <p lang={code || undefined} dir={dir} className={`${boxClass} ${edge(op)} ${className}`}>
            {children}
        </p>
    );
}

// The difference of a number or a date, after the newer value: "+15",
// "+2 days".
function Delta({ field, before, after }: { field: FieldMeta; before: Value | undefined; after: Value | undefined }) {
    let text = '';
    if (field.kind === 'integer' || field.kind === 'decimal') {
        const d = numberDelta(before, after);
        if (d !== null && d !== 0) {
            text = formatNumber(d, {
                signDisplay: 'always',
                maximumFractionDigits: field.kind === 'decimal' ? Math.max(field.places, 0) || 6 : 0,
            });
        }
    } else if (field.kind === 'date' || field.kind === 'datetime') {
        const d = dateDelta(before, after);
        if (d) {
            text = new Intl.NumberFormat(formatLocale(), {
                style: 'unit',
                unit: d.unit,
                unitDisplay: 'long',
                signDisplay: 'always',
            }).format(d.n);
        }
    }
    return text ? <span className="ms-2 text-[12px] font-medium text-subtle tabular-nums">({text})</span> : null;
}

// DiffValue shows one field's value, or both, as the side asks.
export function DiffValue({
    diff,
    at,
    lookups,
    code,
    dir,
}: {
    diff: FieldDiff;
    at: DiffSide;
    lookups: { before: Lookup; after: Lookup };
    // The content's language, for lang and dir.
    code: string;
    dir: 'ltr' | 'rtl';
}) {
    const { field, before, after } = diff;
    const changed = diff.status === 'changed';
    // The side a single value is read from: the older one only on the start
    // side (an item removed); otherwise the newer.
    const which: 'before' | 'after' = at === 'before' ? 'before' : 'after';
    const one = which === 'before' ? before : after;
    const titlesOf = (l: Lookup) => l.titles[diff.schemaPath] ?? l.titles[field.name];
    const titles = { ...titlesOf(lookups.before), ...titlesOf(lookups.after) };
    const media = { titles: {}, media: { ...lookups.before.media, ...lookups.after.media } };

    // Inline, a value that is not text reads as before → after.
    const pair = (render: (which: 'before' | 'after') => ReactNode) =>
        at === 'inline' && changed ? (
            <div className="flex flex-wrap items-center gap-2">
                <div className="min-w-0">{render('before')}</div>
                <Arrow />
                <div className="min-w-0">{render('after')}</div>
            </div>
        ) : (
            render(at === 'before' ? 'before' : 'after')
        );

    switch (field.kind) {
        case 'richtext':
            if (!changed) {
                return hasValue(one ?? null) ? (
                    <RichDiff before={one} after={one} at="after" code={code} dir={dir} />
                ) : (
                    <Empty />
                );
            }
            return <RichDiff before={before} after={after} at={at} code={code} dir={dir} />;
        case 'media': {
            const sets = setDiff(strings(before), strings(after));
            if (!changed) {
                return <MediaList chips={sets[which].map((c) => ({ ...c, op: 'same' }))} lookup={media} />;
            }
            return pair((which) => <MediaList chips={sets[which]} lookup={media} />);
        }
        case 'relation':
        case 'relations':
        case 'multiselect': {
            const sets = setDiff(strings(before), strings(after));
            const label = (v: string) =>
                field.kind === 'multiselect' ? optionLabel(field, v) : relatedTitles(v, titles) || `${v.slice(0, 8)}…`;
            if (!changed) {
                return <Chips chips={sets[which].map((c) => ({ ...c, op: 'same' }))} label={label} />;
            }
            return pair((which) => <Chips chips={sets[which]} label={label} />);
        }
        case 'select':
        case 'boolean': {
            const label = (v: Value | undefined) =>
                field.kind === 'boolean' ? display(!!v) : optionLabel(field, display(v ?? null));
            const show = (which: 'before' | 'after') => {
                const v = which === 'before' ? before : after;
                if (field.kind !== 'boolean' && !hasValue(v ?? null)) return <Empty />;
                return (
                    <ul className={`${boxClass} flex flex-wrap gap-1.5`}>
                        <ChipView
                            chip={{ value: '', op: changed ? (which === 'before' ? 'del' : 'ins') : 'same' }}
                            label={label(v)}
                        />
                    </ul>
                );
            };
            return changed ? pair(show) : show(which);
        }
        case 'color': {
            const show = (which: 'before' | 'after') => {
                const v = which === 'before' ? before : after;
                if (!hasValue(v ?? null)) return <Empty />;
                return (
                    <Plain
                        code=""
                        dir="ltr"
                        op={changed ? (which === 'before' ? 'del' : 'ins') : null}
                        className="flex items-center gap-2"
                    >
                        <span
                            className="size-4 shrink-0 rounded ring-1 ring-line-strong"
                            style={{ background: display(v ?? null) }}
                            aria-hidden
                        />
                        {display(v ?? null)}
                    </Plain>
                );
            };
            return changed ? pair(show) : show(which);
        }
        case 'link': {
            const show = (which: 'before' | 'after') => {
                const v = which === 'before' ? before : after;
                if (!hasValue(v ?? null)) return <Empty />;
                const { text, target } = linkText(v, titles);
                return (
                    <Plain
                        code={code}
                        dir={dir}
                        op={changed ? (which === 'before' ? 'del' : 'ins') : null}
                        className="flex items-center gap-2"
                    >
                        <Link2 className="size-3.5 shrink-0 text-subtle" aria-hidden />
                        <span className="min-w-0 truncate">{text}</span>
                        {target && <span className="min-w-0 truncate text-[12px] text-subtle">· {target}</span>}
                    </Plain>
                );
            };
            return changed ? pair(show) : show(which);
        }
        case 'json': {
            const text = (v: Value | undefined) => (hasValue(v ?? null) ? JSON.stringify(v, null, 2) : '');
            const segs = changed ? lineDiff(text(before), text(after)) : [{ op: 'same' as const, text: text(one) }];
            const shown = at === 'before' ? sideOf(segs, 'before') : at === 'after' ? sideOf(segs, 'after') : segs;
            if (shown.every((s) => s.text === '')) return <Empty />;
            return (
                <pre className={`${boxClass} overflow-x-auto font-mono text-[12px] whitespace-pre-wrap`}>
                    <Words segs={shown} />
                </pre>
            );
        }
        case 'integer':
        case 'decimal':
        case 'date':
        case 'datetime': {
            const show = (which: 'before' | 'after') => {
                const v = which === 'before' ? before : after;
                if (!hasValue(v ?? null)) return <Empty />;
                return (
                    <Plain
                        code=""
                        dir={dir}
                        op={changed ? (which === 'before' ? 'del' : 'ins') : null}
                        className="tabular-nums"
                    >
                        {display(v ?? null)}
                        {changed && which === 'after' && <Delta field={field} before={before} after={after} />}
                    </Plain>
                );
            };
            return changed ? pair(show) : show(which);
        }
        default: {
            // Text of every kind: words marked.
            const a = display(before ?? null);
            const b = display(after ?? null);
            if (!changed) {
                const text = display(one ?? null);
                return text ? (
                    <Plain code={code} dir={dir} className="whitespace-pre-line">
                        {text}
                    </Plain>
                ) : (
                    <Empty />
                );
            }
            const segs = wordDiff(a, b);
            const shown = at === 'before' ? sideOf(segs, 'before') : at === 'after' ? sideOf(segs, 'after') : segs;
            if (shown.length === 0) return <Empty />;
            return (
                <Plain code={code} dir={dir} className="whitespace-pre-line">
                    <Words segs={shown} />
                </Plain>
            );
        }
    }
}

// oneLine sums a value up in a few words, for the announcement of a
// change and the list of changes.
export function oneLine(field: FieldMeta, value: Value | undefined, lookup: Lookup, schemaPath: string): string {
    if (!hasValue(value ?? null) && field.kind !== 'boolean') {
        return t('compare.empty');
    }
    let text: string;
    switch (field.kind) {
        case 'relation':
        case 'relations':
            text = relatedTitles(value, lookup.titles[schemaPath] ?? lookup.titles[field.name]);
            break;
        case 'multiselect':
            text = strings(value)
                .map((v) => optionLabel(field, v))
                .join(', ');
            break;
        case 'select':
            text = optionLabel(field, display(value ?? null));
            break;
        case 'media':
            text = strings(value)
                .map((id) => lookup.media[id]?.filename ?? id.slice(0, 8))
                .join(', ');
            break;
        case 'link':
            text = linkText(value, lookup.titles[schemaPath]).text;
            break;
        case 'json':
            text = JSON.stringify(value);
            break;
        default:
            text = display(value ?? null);
    }
    return text.length > 80 ? `${text.slice(0, 79)}…` : text;
}
