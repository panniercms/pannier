import { usePage } from '@inertiajs/react';
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Copy, GripVertical, Plus, Trash2 } from 'lucide-react';
import {
    useContext,
    useEffect,
    useRef,
    useState,
    type DragEvent,
    type KeyboardEvent as ReactKeyboardEvent,
    type ReactNode,
} from 'react';

import { display } from '@/lib/format';
import { t } from '@/lib/i18n';
import { isHidden, isRequired, scope, type Scope } from '@/lib/rules';
import { RevealContext } from '@/lib/reveal';
import { RuleRoot, useAnnounceShown } from '@/lib/useRules';
import { dropIndex, duplicateItem, itemErrors, moveItem, nearLimit, newItem } from '@/lib/blocks';
import { asItems, sameValue } from '@/lib/values';
import type { BlockMeta, DocumentProps, FieldMeta, ListItem, Value } from '@/types';

import { CommentMarker } from './Comments';
import FieldInput, { markerInLabelRow, type FieldInputProps } from './FieldInput';
import { BlockChooser } from './BlockPicker';
import { compareGridClass } from './Compare';
import { fieldWidthClass, fieldsGridClass } from './FieldCards';
import { asLink } from './LinkInput';
import { useToast } from './Toasts';
import { Badge, Changed, PrivateHint, describedBy } from './ui';

// GroupInput edits a repeatable group: a list of items with the same
// sub-fields, such as the questions of an FAQ. BlocksInput edits a list
// whose items each take one of several block types, such as the sections
// of a page. Both are the same list of collapsible cards (ADR 0025); the
// sub-fields inside a card are drawn by FieldInput, so every kind of input
// works inside items, lists one level deeper included.
export function GroupInput(props: FieldInputProps) {
    return <ListInput {...props} />;
}

export function BlocksInput(props: FieldInputProps) {
    return <ListInput {...props} />;
}

// Lists with more items than this start with their cards folded.
const openUpTo = 3;

function ListInput(props: FieldInputProps) {
    const { field, value, error, disabled, onChange } = props;
    const path = props.path ?? field.name;
    // The path without item positions, as relation options are keyed.
    const schemaPath = path
        .split('.')
        .filter((s) => !/^\d+$/.test(s))
        .join('.');
    const errors = props.errors ?? {};
    const items = asItems(value);
    const isBlocks = field.kind === 'blocks';
    const blocks = field.blocks ?? [];
    const max = field.maxItems ?? 100;
    const min = field.minItems ?? 0;
    const atMax = items.length >= max;
    const id = `field-${field.name}`;
    const toast = useToast();
    const { document } = usePage<{ document?: DocumentProps }>().props;

    const [openByDefault] = useState(items.length <= openUpTo);
    const [open, setOpen] = useState<Record<string, boolean>>({});
    const isOpen = (item: ListItem) => open[item._key] ?? openByDefault;
    const [announcement, setAnnouncement] = useState('');
    // The card a pointer is dragging, and where it would land: the
    // position of the card it goes before (items.length for the end).
    const [drag, setDrag] = useState<{ key: string; to: number | null } | null>(null);
    // Cards are draggable only while the pointer holds their grip, so text
    // inside them can still be selected.
    const [armed, setArmed] = useState<string | null>(null);

    // Undo runs after later edits, so it works on the latest value.
    const latest = useRef({ items, onChange });
    latest.current = { items, onChange };

    // Focus to move once the list has drawn its new state.
    const focusNext = useRef<(() => void) | null>(null);
    useEffect(() => {
        const run = focusNext.current;
        focusNext.current = null;
        run?.();
    });

    const saved = props.saved === undefined ? null : new Map(asItems(props.saved).map((it) => [it._key, it]));

    const errorsOf = (i: number) => itemErrors(errors, path, i);

    // Open the cards that hold an error, so the message can be seen.
    const errorSignature = Object.keys(errors)
        .filter((k) => k.startsWith(`${path}.`))
        .join('|');
    useEffect(() => {
        const withErrors = items.filter((_, i) => errorsOf(i).length > 0);
        if (withErrors.length > 0) {
            setOpen((o) => ({ ...o, ...Object.fromEntries(withErrors.map((it) => [it._key, true])) }));
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps -- only when the errors change
    }, [errorSignature]);

    // A click in the preview (ADR 0032) unfolds the card of the item it
    // names, so its field can take the cursor.
    const reveal = useContext(RevealContext);
    useEffect(() => {
        if (!reveal?.path.startsWith(`${field.name}.`)) {
            return;
        }
        const key = reveal.path.slice(field.name.length + 1).split('.')[0] ?? '';
        if (items.some((it) => it._key === key)) {
            setOpen((o) => ({ ...o, [key]: true }));
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps -- only for a new request
    }, [reveal?.n]);

    const blockOf = (item: ListItem): BlockMeta | undefined => blocks.find((b) => b.name === item._type);
    const fieldsOf = (item: ListItem): FieldMeta[] => (isBlocks ? (blockOf(item)?.fields ?? []) : (field.fields ?? []));
    // Rules on sub-fields (ADR 0041) read the item's other sub-fields, and
    // with a leading "/" the record's top-level fields.
    const root = useContext(RuleRoot);
    const scopeOf = (item: ListItem): Scope | null => (root ? scope(fieldsOf(item), item, root) : null);
    useAnnounceShown(
        root
            ? items.flatMap((item) => {
                  const s = scopeOf(item);
                  return fieldsOf(item)
                      .filter((sf) => sf.when && s && !isHidden(sf, s))
                      .map((sf) => ({ key: `${item._key}.${sf.name}`, label: sf.label, within: item._key }));
              })
            : [],
        items.map((item) => item._key),
    );
    const itemId = (item: ListItem) => `${id}-${item._key}`;
    // What an item is called in messages and button labels.
    const kindOf = (item: ListItem) =>
        isBlocks ? (blockOf(item)?.label ?? item._type ?? t('items.kindBlock')) : t('items.kindItem');
    const nameOf = (item: ListItem, i: number) => t('items.name', { kind: kindOf(item), number: i + 1 });

    function focusItem(key: string, part: 'toggle' | 'body' | 'up' | 'down') {
        focusNext.current = () => {
            const target = window.document.getElementById(`${id}-${key}-${part}`);
            if (part === 'body') {
                target
                    ?.querySelector<HTMLElement>(
                        'input:not([type=hidden]), textarea, select, [contenteditable=true], button',
                    )
                    ?.focus();
            } else {
                target?.focus();
            }
        };
    }

    function add(block?: BlockMeta) {
        if (atMax) {
            return;
        }
        const item = newItem(
            field.fields ?? [],
            items.map((it) => it._key),
            block,
        );
        onChange([...items, item]);
        setOpen((o) => ({ ...o, [item._key]: true }));
        focusItem(item._key, 'body');
    }

    function move(from: number, to: number, keepFocus?: 'toggle' | 'up' | 'down') {
        const item = items[from];
        if (!item || to < 0 || to >= items.length || to === from) {
            return;
        }
        onChange(moveItem(items, from, to));
        setAnnouncement(t('items.moved', { kind: kindOf(item), position: to + 1, total: items.length }));
        if (keepFocus) {
            focusItem(item._key, keepFocus);
        }
    }

    function duplicate(i: number) {
        const item = items[i];
        if (!item || atMax) {
            return;
        }
        const { items: next, copy } = duplicateItem(items, i);
        if (!copy) {
            return;
        }
        onChange(next);
        setOpen((o) => ({ ...o, [copy._key]: true }));
        setAnnouncement(t('items.duplicated', { kind: kindOf(item), position: i + 2 }));
        focusItem(copy._key, 'toggle');
    }

    function remove(i: number) {
        const item = items[i];
        if (!item) {
            return;
        }
        const name = nameOf(item, i);
        onChange(items.filter((_, j) => j !== i));
        const after = items[i + 1] ?? items[i - 1];
        focusNext.current = () =>
            (after
                ? window.document.getElementById(`${id}-${after._key}-toggle`)
                : window.document.getElementById(`${id}-add`)
            )?.focus();
        toast(t('items.removed', { name: name.toLowerCase(), field: field.label.toLowerCase() }), 'success', {
            label: t('common.undo'),
            undo: true,
            onSelect: () => {
                const now = latest.current.items;
                if (now.some((it) => it._key === item._key)) {
                    return;
                }
                const next = [...now];
                next.splice(Math.min(i, now.length), 0, item);
                latest.current.onChange(next);
                setAnnouncement(t('items.restored', { name: name.toLowerCase(), field: field.label.toLowerCase() }));
                focusItem(item._key, 'toggle');
            },
        });
    }

    function onHeaderKey(e: ReactKeyboardEvent, i: number) {
        if (disabled || !e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) {
            return;
        }
        e.preventDefault();
        e.stopPropagation();
        move(i, e.key === 'ArrowUp' ? i - 1 : i + 1, 'toggle');
    }

    // Dragging with a pointer. Events from a list inside an item bubble up
    // to this one; a list handles only the drags of its own cards.
    function onDragOver(e: DragEvent, i: number) {
        if (!drag) {
            return;
        }
        e.preventDefault();
        e.stopPropagation();
        e.dataTransfer.dropEffect = 'move';
        const box = e.currentTarget.getBoundingClientRect();
        const to = e.clientY > box.top + box.height / 2 ? i + 1 : i;
        if (drag.to !== to) {
            setDrag({ ...drag, to });
        }
    }

    function onDrop(e: DragEvent) {
        if (!drag) {
            return;
        }
        e.preventDefault();
        e.stopPropagation();
        const from = items.findIndex((it) => it._key === drag.key);
        if (from >= 0 && drag.to !== null) {
            move(from, dropIndex(from, drag.to));
        }
        setDrag(null);
        setArmed(null);
    }

    const allOpen = items.every(isOpen);
    const hints: ReactNode[] = [];
    if (min > 0) {
        hints.push(
            <span key="min" className={items.length > 0 && items.length < min ? 'text-warning' : ''}>
                {t('items.atLeast', { min })}
            </span>,
        );
    }
    // The count only near the limit, where it helps: "28 of 30".
    if (nearLimit(items.length, max)) {
        hints.push(
            <span key="count" className="tabular-nums">
                {t('items.countOf', { count: items.length, max })}
            </span>,
        );
    }

    // Side by side (Compare.tsx): each row has the other language's part
    // beside it, in a second column; the label's row gets the field's Copy
    // button, each item its counterpart.
    const cmp = props.compare;
    const beside = (left: ReactNode, right: ReactNode) =>
        cmp ? (
            <div className={compareGridClass}>
                <div className="min-w-0">{left}</div>
                <div className="min-w-0">{right}</div>
            </div>
        ) : (
            left
        );
    const labelRow = (
        <div className="flex min-h-6 items-center gap-2">
            <span id={`${id}-label`} className="flex items-baseline gap-1 text-[13px] font-medium">
                {field.label}
                {field.required && (
                    <>
                        <span className="text-danger" aria-hidden="true">
                            *
                        </span>
                        <span className="sr-only">{t('ui.required')}</span>
                    </>
                )}
                {field.private && <PrivateHint />}
                {props.labelHint}
            </span>
            <span className="flex-1" />
            {items.length > 1 && (
                <button
                    type="button"
                    onClick={() => setOpen(Object.fromEntries(items.map((it) => [it._key, !allOpen])))}
                    className="rounded px-1 text-[12px] text-muted hover:bg-hover hover:text-fg"
                >
                    {allOpen ? t('items.collapseAll') : t('items.expandAll')}
                </button>
            )}
            <CommentMarker path={field.name} place="row" />
        </div>
    );

    return (
        <div
            role="group"
            aria-labelledby={`${id}-label`}
            aria-describedby={describedBy(id, field.help, error)}
            className="space-y-2"
        >
            {beside(labelRow, cmp?.head)}
            {field.help &&
                beside(
                    <p id={`${id}-help`} className="-mt-0.5 text-[13px] text-muted">
                        {field.help}
                    </p>,
                    null,
                )}

            {items.length > 0 && (
                <ol aria-label={field.label} className="space-y-2">
                    {items.map((item, i) => {
                        const rules = scopeOf(item);
                        const fields = fieldsOf(item).filter((sf) => !rules || !isHidden(sf, rules));
                        const block = blockOf(item);
                        const problems = errorsOf(i);
                        const itemError =
                            errors[`${path}.${i}`] ?? errors[`${path}.${i}._type`] ?? errors[`${path}.${i}._key`];
                        const savedItem = saved?.get(item._key);
                        const state = !saved
                            ? null
                            : !savedItem
                              ? 'new'
                              : sameValue(item, savedItem)
                                ? null
                                : 'changed';
                        const unfolded = isOpen(item);
                        const base = itemId(item);
                        const label = nameOf(item, i);
                        // Side by side, the item's card and its counterpart
                        // share the list item.
                        const Card = cmp ? 'div' : 'li';
                        const cardEl = (
                            <Card
                                key={item._key}
                                data-field={`${field.name}.${item._key}`}
                                draggable={!disabled && armed === item._key}
                                onDragStart={(e) => {
                                    e.stopPropagation();
                                    e.dataTransfer.effectAllowed = 'move';
                                    e.dataTransfer.setData('text/plain', label);
                                    setDrag({ key: item._key, to: null });
                                }}
                                onDragOver={(e) => onDragOver(e, i)}
                                onDrop={onDrop}
                                onDragEnd={() => {
                                    setDrag(null);
                                    setArmed(null);
                                }}
                                className={`relative rounded-lg bg-surface ring-1 transition-opacity ${
                                    problems.length > 0 ? 'ring-danger' : 'ring-line-strong'
                                } ${drag?.key === item._key ? 'opacity-50' : ''}`}
                            >
                                {drag && drag.to === i && <DropLine at="top" />}
                                {drag && drag.to === items.length && i === items.length - 1 && <DropLine at="bottom" />}
                                <div
                                    className="group flex h-10 items-center gap-0.5 pe-1 ps-1"
                                    onKeyDown={(e) => onHeaderKey(e, i)}
                                >
                                    {!disabled && (
                                        <span
                                            aria-hidden="true"
                                            title={t('items.dragToMove')}
                                            onPointerDown={() => setArmed(item._key)}
                                            onPointerUp={() => setArmed(null)}
                                            className="grid h-8 w-5 shrink-0 cursor-grab place-items-center rounded text-subtle hover:text-fg active:cursor-grabbing"
                                        >
                                            <GripVertical className="size-3.5" />
                                        </span>
                                    )}
                                    <button
                                        id={`${base}-toggle`}
                                        type="button"
                                        aria-expanded={unfolded}
                                        aria-controls={`${base}-body`}
                                        aria-keyshortcuts={disabled ? undefined : 'Alt+ArrowUp Alt+ArrowDown'}
                                        title={disabled ? undefined : t('items.altArrowsMove')}
                                        onClick={() => setOpen((o) => ({ ...o, [item._key]: !unfolded }))}
                                        className={`flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md text-start hover:bg-hover ${disabled ? 'px-2' : 'px-1'}`}
                                    >
                                        <ChevronRight
                                            className={`size-3.5 shrink-0 text-subtle transition-transform ${unfolded ? 'rotate-90 rtl:-rotate-90' : ''}`}
                                            aria-hidden
                                        />
                                        <span className="w-4 shrink-0 text-end text-[12px] text-subtle tabular-nums">
                                            {i + 1}
                                        </span>
                                        {isBlocks && (
                                            <span className="shrink-0 text-[13px] font-medium">
                                                {block?.label ?? item._type}
                                            </span>
                                        )}
                                        <ItemSummary
                                            fields={fields}
                                            item={item}
                                            schemaPath={schemaPath}
                                            document={document}
                                            strong={!isBlocks}
                                        />
                                        <LinkState fields={fields} item={item} />
                                        {state && (
                                            <span
                                                className="size-1.5 shrink-0 rounded-full bg-accent"
                                                title={t(
                                                    state === 'new' ? 'items.stateNewTitle' : 'items.stateChangedTitle',
                                                )}
                                            >
                                                <span className="sr-only">
                                                    {t(state === 'new' ? 'items.stateNew' : 'items.stateChanged')}
                                                </span>
                                            </span>
                                        )}
                                        {problems.length > 0 && (
                                            <span className="shrink-0 text-[12px] text-danger">
                                                {t('items.problems', { count: problems.length })}
                                            </span>
                                        )}
                                    </button>
                                    {!disabled && (
                                        <span className="flex shrink-0 items-center">
                                            <ItemButton
                                                id={`${base}-up`}
                                                label={t('items.moveUp', { name: label.toLowerCase() })}
                                                inactive={i === 0}
                                                onClick={() => move(i, i - 1, 'up')}
                                            >
                                                <ArrowUp className="size-3.5" aria-hidden />
                                            </ItemButton>
                                            <ItemButton
                                                id={`${base}-down`}
                                                label={t('items.moveDown', { name: label.toLowerCase() })}
                                                inactive={i === items.length - 1}
                                                onClick={() => move(i, i + 1, 'down')}
                                            >
                                                <ArrowDown className="size-3.5" aria-hidden />
                                            </ItemButton>
                                            <ItemButton
                                                label={t('items.duplicate', { name: label.toLowerCase() })}
                                                inactive={atMax}
                                                onClick={() => duplicate(i)}
                                            >
                                                <Copy className="size-3.5" aria-hidden />
                                            </ItemButton>
                                            <ItemButton
                                                label={t('items.remove', { name: label.toLowerCase() })}
                                                danger
                                                onClick={() => remove(i)}
                                            >
                                                <Trash2 className="size-3.5" aria-hidden />
                                            </ItemButton>
                                        </span>
                                    )}
                                </div>
                                {/* Folded cards stay mounted, so an editor's
                                    unsaved state (such as JSON that does not
                                    parse yet) is kept. */}
                                <div
                                    id={`${base}-body`}
                                    hidden={!unfolded}
                                    className="@container space-y-5 border-t border-line px-4 py-4"
                                >
                                    {itemError && <p className="text-[13px] text-danger">{itemError}</p>}
                                    {fieldsOf(item).length === 0 && !itemError && (
                                        <p className="text-[13px] text-subtle">{t('items.blockNothing')}</p>
                                    )}
                                    <ItemFields
                                        listName={field.name}
                                        path={path}
                                        schemaPath={schemaPath}
                                        item={item}
                                        index={i}
                                        fields={fields}
                                        rules={rules}
                                        label={label}
                                        errors={errors}
                                        disabled={disabled}
                                        savedItem={saved ? (savedItem ?? null) : undefined}
                                        problemAt={props.problemAt}
                                        onChange={(next) =>
                                            onChange(items.map((it) => (it._key === item._key ? next : it)))
                                        }
                                    />
                                </div>
                            </Card>
                        );
                        return cmp ? (
                            <li key={item._key} className={compareGridClass}>
                                {cardEl}
                                <div className="min-w-0">{cmp.item(item, unfolded)}</div>
                            </li>
                        ) : (
                            cardEl
                        );
                    })}
                </ol>
            )}

            {cmp?.rest}
            {disabled && items.length === 0 && <p className="text-[13px] text-subtle">{t('field.none')}</p>}
            {!disabled &&
                beside(
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                        {isBlocks ? (
                            <BlockChooser
                                label={t('items.blocksFor', { label: field.label.toLowerCase() })}
                                blocks={blocks}
                                onPick={add}
                                trigger={(triggerProps) => (
                                    <AddButton {...triggerProps} id={`${id}-add`} disabled={atMax} invalid={!!error}>
                                        {t('items.addTo', { label: field.label.toLowerCase() })}
                                        <ChevronDown className="size-3.5 opacity-70" aria-hidden />
                                    </AddButton>
                                )}
                            />
                        ) : (
                            <AddButton id={`${id}-add`} disabled={atMax} invalid={!!error} onClick={() => add()}>
                                {t('items.addItem')}
                            </AddButton>
                        )}
                        {hints.length > 0 && (
                            <span className="flex gap-2 text-[12px] text-subtle">
                                {hints.map((h, i) => (
                                    <span key={i} className="flex gap-2">
                                        {i > 0 && <span aria-hidden="true">·</span>}
                                        {h}
                                    </span>
                                ))}
                            </span>
                        )}
                    </div>,
                    null,
                )}
            {error && (
                <p id={`${id}-error`} className="text-[13px] text-danger">
                    {error}
                </p>
            )}
            <p className="sr-only" aria-live="polite">
                {announcement}
            </p>
        </div>
    );
}

// ItemFields draws the sub-fields of one item: inside its card in the list,
// and in the page layout's side column for the selected block (ADR 0032,
// phase 3), with the same change marks, errors, rules and comment markers.
// path is the list's path with positions (errors are keyed by position),
// listName the field's name, which data-field paths use with item keys.
export function ItemFields({
    listName,
    path,
    schemaPath,
    item,
    index,
    fields,
    rules,
    label,
    errors,
    disabled,
    savedItem,
    problemAt,
    onChange,
}: {
    listName: string;
    path: string;
    schemaPath: string;
    item: ListItem;
    index: number;
    fields: FieldMeta[];
    rules: Scope | null;
    // The item's name in messages, such as "Hero 2".
    label: string;
    errors: Record<string, string>;
    disabled?: boolean;
    // The item as last saved, null for a new one; undefined for a new record.
    savedItem: ListItem | null | undefined;
    problemAt?: FieldInputProps['problemAt'];
    onChange: (item: ListItem) => void;
}) {
    const { document } = usePage<{ document?: DocumentProps }>().props;
    if (fields.length === 0) {
        return null;
    }
    return (
        <div className={`${fieldsGridClass} gap-y-5`}>
            {fields.map((sf) => {
                const at = `${path}.${index}.${sf.name}`;
                const report = problemAt?.(`${path}.${item._key}.${sf.name}`);
                const sub = schemaPath + '.' + sf.name;
                return (
                    <div
                        key={sf.name}
                        data-field={`${listName}.${item._key}.${sf.name}`}
                        className={`group/field relative ${fieldWidthClass(sf)} ${sf.when ? 'animate-field-in' : ''}`}
                    >
                        <Changed
                            marked={!!savedItem && !sameValue(item[sf.name], savedItem[sf.name])}
                            className="-start-2.5"
                        >
                            <FieldInput
                                field={{
                                    ...sf,
                                    name: `${listName}.${item._key}.${sf.name}`,
                                    required: sf.required || (!!rules && isRequired(sf, rules)),
                                }}
                                value={item[sf.name] ?? null}
                                values={item as Record<string, Value>}
                                error={errors[at]}
                                errors={errors}
                                path={at}
                                disabled={!!disabled}
                                options={document?.options?.[sub] ?? []}
                                titles={document?.titles?.[sub]}
                                saved={savedItem ? (savedItem[sf.name] ?? null) : undefined}
                                problemAt={problemAt}
                                onProblem={
                                    report &&
                                    ((problem) => report(problem && t('items.problemIn', { name: label, problem })))
                                }
                                onChange={(next) => onChange({ ...item, [sf.name]: next })}
                            />
                        </Changed>
                        {!markerInLabelRow(sf) && <CommentMarker path={`${listName}.${item._key}.${sf.name}`} />}
                    </div>
                );
            })}
        </div>
    );
}

function AddButton({
    children,
    invalid,
    ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & { invalid?: boolean }) {
    return (
        <button
            type="button"
            {...props}
            aria-invalid={invalid || undefined}
            title={props.disabled ? t('items.listFull') : undefined}
            className="inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg disabled:cursor-not-allowed disabled:opacity-40 aria-invalid:ring-danger"
        >
            <Plus className="size-4" aria-hidden />
            {children}
        </button>
    );
}

// ItemButton is one of a card's actions. They show on hover and focus,
// and always on touch screens. An inactive one (moving the first card up)
// stays focusable, so pressing it again does not lose focus.
function ItemButton({
    id,
    label,
    inactive,
    danger,
    onClick,
    children,
}: {
    id?: string;
    label: string;
    inactive?: boolean;
    danger?: boolean;
    onClick: () => void;
    children: ReactNode;
}) {
    return (
        <button
            id={id}
            type="button"
            aria-label={label}
            title={label}
            aria-disabled={inactive || undefined}
            onClick={() => !inactive && onClick()}
            className={`grid size-7 shrink-0 place-items-center rounded text-subtle opacity-0 ${
                inactive
                    ? 'cursor-not-allowed group-focus-within:opacity-30 group-hover:opacity-30 focus-visible:opacity-30 [@media(hover:none)]:opacity-30'
                    : `group-focus-within:opacity-100 group-hover:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100 ${
                          danger ? 'hover:bg-danger-soft hover:text-danger' : 'hover:bg-hover hover:text-fg'
                      }`
            }`}
        >
            {children}
        </button>
    );
}

function DropLine({ at }: { at: 'top' | 'bottom' }) {
    return (
        <span
            aria-hidden="true"
            className={`pointer-events-none absolute inset-x-0 h-0.5 rounded-full bg-accent ${at === 'top' ? '-top-[5px]' : '-bottom-[5px]'}`}
        />
    );
}

// ItemSummary says what a card holds while it is folded: its first filled
// text, else how many entries its first list or many-to-many holds, else
// its file's name.
function ItemSummary({
    fields,
    item,
    schemaPath,
    document,
    strong,
}: {
    fields: FieldMeta[];
    item: ListItem;
    schemaPath: string;
    document?: DocumentProps;
    strong: boolean;
}) {
    const text = itemSummary(fields, item, schemaPath, document);
    if (!text) {
        return strong ? (
            <span className="min-w-0 truncate text-[13px] text-subtle italic">{t('items.empty')}</span>
        ) : null;
    }
    return (
        <span className={`min-w-0 truncate text-[13px] ${strong ? 'text-fg' : 'text-muted'}`}>
            {strong ? text : `· ${text}`}
        </span>
    );
}

// LinkState marks a folded card whose link does not lead anywhere for
// visitors: its page is not published (a menu leaves the entry out until it
// is), or no longer exists. The open card says the same under the link.
function LinkState({ fields, item }: { fields: FieldMeta[]; item: ListItem }) {
    for (const f of fields) {
        const link = f.kind === 'link' ? asLink(item[f.name]) : null;
        if (link?._state === 'draft') {
            return (
                <span className="shrink-0" title={t('link.draft')}>
                    <Badge tone="warning">{t('items.linkDraft')}</Badge>
                </span>
            );
        }
        if (link?._state === 'missing') {
            return (
                <span className="shrink-0" title={t('link.missing')}>
                    <Badge tone="danger">{t('items.linkMissing')}</Badge>
                </span>
            );
        }
    }
    return null;
}

const textKinds = new Set([
    'text',
    'longtext',
    'slug',
    'select',
    'email',
    'url',
    'richtext',
    'integer',
    'decimal',
    'date',
]);

// itemSummary is what an item holds, in a few words: its first filled text,
// else how many entries its first list holds, a related record's title, a
// file's name or a link's label. Empty when it has none of them.
export function itemSummary(fields: FieldMeta[], item: ListItem, schemaPath: string, document?: DocumentProps): string {
    for (const f of fields) {
        const v = item[f.name];
        if (textKinds.has(f.kind) && v !== undefined) {
            const s = display(v).trim();
            if (s) {
                return s.length > 80 ? `${s.slice(0, 80)}…` : s;
            }
        }
    }
    for (const f of fields) {
        const v = item[f.name];
        if (f.kind === 'relation' && typeof v === 'string' && v) {
            const key = `${schemaPath}.${f.name}`;
            const title =
                document?.options?.[key]?.find((o) => o.id === v)?.title ?? document?.titles?.[key]?.[v] ?? null;
            if (title) {
                return display(title);
            }
        }
        if ((f.kind === 'relations' || f.kind === 'group' || f.kind === 'blocks') && Array.isArray(v) && v.length) {
            return t('items.summaryCount', { label: f.label, count: v.length });
        }
        if (f.kind === 'media' && typeof v === 'string' && v) {
            const file = document?.media?.[v]?.filename;
            if (file) {
                return file;
            }
        }
        const link = f.kind === 'link' ? asLink(v) : null;
        if (link) {
            // A page the reader may not see as published still has its
            // title among the document's titles.
            const ref = link.type === 'record' && link.collection && link.id ? `${link.collection}:${link.id}` : '';
            const known = ref
                ? (document?.titles?.[`${schemaPath}.${f.name}`]?.[ref] as string | undefined)
                : undefined;
            const title = link.label || link._label || known || link.url;
            if (title) {
                return title.length > 80 ? `${title.slice(0, 80)}…` : title;
            }
        }
    }
    return '';
}
