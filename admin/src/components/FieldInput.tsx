import { Link, usePage } from '@inertiajs/react';
import { ArrowDown, ArrowUp, ArrowUpRight, ImagePlus, Lock, Plus, Sparkles, WandSparkles, X } from 'lucide-react';
import { createContext, useContext, useEffect, useRef, useState, type ComponentType, type ReactNode } from 'react';

import { display, formatDay, formatNumber } from '@/lib/format';
import { t } from '@/lib/i18n';
import { useContentLocales } from '@/lib/locales';
import { KnownMedia, acceptAttribute, acceptFilter, accepts, typeLabel } from '@/lib/media';
import { announce } from '@/lib/navigation';
import { usePaths } from '@/lib/paths';
import { useTreeField, useTreePath, type TreeField } from '@/lib/tree';
import type {
    CollectionMeta,
    DocumentProps,
    FieldKind,
    FieldMeta,
    MediaItem,
    RelationOption,
    RichText,
    SharedProps,
    Value,
} from '@/types';

import { AltTextDialog, useAI } from './AI';
import type { ListCompare } from './Compare';
import { LinkInput } from './LinkInput';
import { CannotOpen, useUnreachable } from './CannotOpen';
import { BlocksInput, GroupInput } from './ListInput';
import { DropZone, MediaPickerDialog, MediaThumb, UploadButton, mediaSummary, useUploader } from './Media';
import MultiSelectInput, { limitHint, optionLabel } from './MultiSelectInput';

import { RecordPicker, RecordSearch, toggledPick, usePopover } from './RecordPicker';
import RichTextEditor from './RichTextEditor';
import { Trans } from './Trans';
import { CodeKeyActions, useCodeKey } from './CodeKey';
import { Badge, Field, PrivateHint, SkeletonText, describedBy, inputClass, optionTone } from './ui';

export interface FieldInputProps {
    field: FieldMeta;
    value: Value;
    error?: string;
    disabled: boolean;
    options: RelationOption[];
    // Titles of the related documents the value points at, by ID.
    titles?: Record<string, Value>;
    // Every value in the form, for inputs that depend on another field.
    values: Record<string, Value>;
    onChange: (value: Value) => void;
    // Reports a problem only the browser can see, such as text that is not
    // JSON yet; the form does not save while a field has one.
    onProblem?: (problem: string | null) => void;
    // The title field is drawn as the document's heading.
    isTitle?: boolean;
    // What an empty title shows instead of "Untitled", such as its
    // fallback in another locale.
    placeholder?: string;
    // A quiet mark after the label: whether the field is the same in every
    // language (ADR 0029). Only top-level fields have one.
    labelHint?: ReactNode;

    // For fields that hold items (groups and blocks, ADR 0025), and the
    // sub-fields inside them. Inside an item, field.name is the item's
    // place in the form (sections.<key>.heading), so ids and radio groups
    // stay unique; the schema name is the last part.
    //
    // path is where the value sits in the record, with item positions, as
    // the server keys its errors: "sections.0.heading". It defaults to the
    // field's name.
    path?: string;
    // Every error in the form, by dotted path, so a list can put each one
    // under the sub-field it is about.
    errors?: Record<string, string>;
    // Reports a problem of a sub-field inside an item, keyed by its path,
    // as onProblem does for a top-level field.
    problemAt?: (path: string) => (problem: string | null) => void;
    // The saved value, so a list can mark the items and sub-fields that
    // changed; undefined for a new record, where nothing is marked.
    saved?: Value;
    // The language of the value, set by FieldInput (useContentLanguage).
    content?: ContentLanguage;
    // For a top-level group or blocks field while the editor compares side
    // by side (Compare.tsx): what goes beside its label and its items.
    compare?: ListCompare;
}

// ContentLanguage is the language of the content an input edits (ADR 0036,
// section 3): its lang and dir, so the browser spell-checks it and screen
// readers read it in that language, whatever the admin's own language. An
// empty lang says it is unknown, which is true and better than the
// interface language.
export interface ContentLanguage {
    lang: string;
    dir: 'ltr' | 'rtl';
}

const ContentLanguageContext = createContext<ContentLanguage | null>(null);

// useContentLanguage is a top-level field's content language: the content
// locale on view for a localized field, the default locale for a field
// that is the same in every language. Fields inside a group or block take
// their top-level field's.
function useContentLanguage(field: FieldMeta): ContentLanguage {
    const outer = useContext(ContentLanguageContext);
    const { pannier } = usePage<SharedProps>().props;
    const locales = useContentLocales();
    if (outer) {
        return outer;
    }
    const content = pannier.content ?? { code: '', dir: 'ltr' };
    const code = field.localized && locales.on ? locales.current : content.code;
    const dir = locales.locales.find((l) => l.code === code)?.dir ?? (code === content.code ? content.dir : 'ltr');
    return { lang: code, dir };
}

function inputFor(field: FieldMeta): ComponentType<FieldInputProps> {
    if (field.setByCode) {
        return CodeValue;
    }
    return field.input === 'recordRef'
        ? RecordRefInput
        : field.input === 'locale'
          ? LocaleInput
          : field.usedInCode
            ? CodeKeyInput
            : (fieldInputs[field.kind] ?? TextInput);
}

// markerInLabelRow says whether the field's input puts the comment marker
// in its own label row (CommentMarker, place "row"), because that row ends
// in an action of its own: Expand all on a group or blocks field, the
// switch of a yes/no field. Every other field has the marker in its box's
// top right corner, where its label row has nothing.
export function markerInLabelRow(field: FieldMeta): boolean {
    const input = inputFor(field);
    return input === GroupInput || input === BlocksInput;
}

// FieldInput draws the input for one field, chosen by its kind from
// fieldInputs. Adding a field kind in Go (schema/field.go) means adding an
// entry there; the registry is also where admin extensions will plug in
// their own inputs (see docs/adr/0016-extension-points.md).
export default function FieldInput(props: FieldInputProps) {
    const Input = inputFor(props.field);
    const content = useContentLanguage(props.field);
    // A read-only field (such as a redirect's source) shows its value only.
    // A field the role may read but not change (ADR 0043) is locked: a
    // native input is read-only (aria-readonly, so screen readers still
    // read it and it stays in the tab order); anything else is disabled.
    // Either way it never changes, and its reason is its description.
    const locked = !!props.field.locked;
    const disabled = props.disabled || !!props.field.readOnly || (locked && !readOnlyKinds.has(props.field.kind));
    const onChange = locked ? () => {} : props.onChange;
    return (
        <ContentLanguageContext.Provider value={content}>
            <Input {...props} disabled={disabled} onChange={onChange} content={content} />
            {locked && props.field.lockedReason && (
                <p
                    id={`field-${props.field.name}-locked`}
                    className="mt-1.5 flex items-start gap-1.5 text-[13px] text-muted"
                >
                    <Lock className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                    {props.field.lockedReason}
                </p>
            )}
        </ContentLanguageContext.Provider>
    );
}

// readOnlyKinds are the kinds drawn as one native text input, which can be
// read-only rather than disabled.
const readOnlyKinds = new Set<FieldKind>(['text', 'longtext', 'slug', 'integer', 'decimal', 'email', 'url', 'json']);

const ltrKinds = new Set<FieldKind>(['slug', 'email', 'url']);

function common({ field, error, disabled, content }: FieldInputProps) {
    const id = `field-${field.name}`;
    const locked = !!field.locked;
    const described = [describedBy(id, field.help, error), locked && field.lockedReason ? `${id}-locked` : '']
        .filter(Boolean)
        .join(' ');
    return {
        id,
        name: field.name,
        lang: content?.lang,
        // An address, a slug or an email reads left to right in every
        // language, also in a right-to-left admin.
        dir: ltrKinds.has(field.kind) ? 'ltr' : content?.dir,
        disabled,
        readOnly: locked || undefined,
        'aria-readonly': locked || undefined,
        'aria-invalid': error ? true : undefined,
        'aria-describedby': described || undefined,
        'aria-required': field.required || undefined,
    };
}

function text(value: Value): string {
    return value === null || value === undefined || typeof value === 'object' ? '' : String(value);
}

function Labelled({ props, children }: { props: FieldInputProps; children: React.ReactNode }) {
    const { field, error } = props;
    return (
        <Field
            id={`field-${field.name}`}
            label={field.label}
            help={field.help}
            error={error}
            required={field.required}
            isPrivate={field.private}
            hint={props.labelHint}
        >
            {children}
        </Field>
    );
}

function TextInput(props: FieldInputProps) {
    const { field, value, onChange, isTitle } = props;
    if (isTitle) {
        return (
            <div className="space-y-1.5">
                <label htmlFor={`field-${field.name}`} className="sr-only">
                    {field.label}
                </label>
                <textarea
                    {...common(props)}
                    rows={1}
                    maxLength={field.maxLength || undefined}
                    placeholder={props.placeholder || t('common.untitled')}
                    value={text(value)}
                    onChange={(e) => onChange(e.target.value.replace(/\n/g, ' '))}
                    // A heading that shows it can be edited: a field's edge and
                    // a text cursor on hover, the field's focus ring while
                    // editing; read-only, it is a plain heading. The padding
                    // sits outside the column, so the text keeps its place
                    // (and the width it may take is the column plus that).
                    className="-my-1 -ms-2 block w-full max-w-full resize-none rounded-md border-0 bg-transparent px-2 py-1 text-[24px] leading-tight font-semibold tracking-[-0.02em] text-fg transition-[background-color,box-shadow] [field-sizing:content] placeholder:text-subtle supports-[field-sizing:content]:w-auto supports-[field-sizing:content]:max-w-[calc(100%+0.5rem)] supports-[field-sizing:content]:min-w-[6ch] focus:outline-none enabled:cursor-text enabled:hover:bg-surface enabled:hover:shadow-xs enabled:hover:ring-1 enabled:hover:ring-line-field enabled:focus:bg-surface enabled:focus:ring-1 enabled:focus:ring-subtle enabled:key-focus:ring-2 enabled:key-focus:ring-accent aria-invalid:ring-1 aria-invalid:ring-danger disabled:text-fg"
                />
                {props.error && (
                    <p id={`field-${field.name}-error`} className="text-[13px] text-danger">
                        {props.error}
                    </p>
                )}
            </div>
        );
    }
    return (
        <Labelled props={props}>
            <input
                {...common(props)}
                type="text"
                className={inputClass}
                maxLength={field.maxLength || undefined}
                placeholder={field.readDefault}
                value={text(value)}
                onChange={(e) => onChange(e.target.value)}
            />
        </Labelled>
    );
}

function LongTextInput(props: FieldInputProps) {
    return (
        <Labelled props={props}>
            <textarea
                {...common(props)}
                rows={6}
                className={`${inputClass} min-h-36 resize-y leading-relaxed [field-sizing:content]`}
                placeholder={props.field.readDefault}
                value={text(props.value)}
                onChange={(e) => props.onChange(e.target.value)}
            />
        </Labelled>
    );
}

// CodeKeyInput is a value the site's code asks for (schema.UsedInCode),
// such as a menu's key: typed as usual while new, then read-only with
// Copy and Change…, which says what a change breaks before it unlocks the
// input. A slug keeps its Generate button for when it is unlocked.
function CodeKeyInput(props: FieldInputProps) {
    const { field, value, values, onChange, disabled } = props;
    const current = text(value);
    const key = useCodeKey(current);
    const locked = key.locked && !field.locked;
    const source = field.source ? text(values[field.source] ?? null) : '';
    const id = `field-${field.name}`;
    return (
        <Labelled props={props}>
            <div className="flex gap-2">
                <input
                    {...common(props)}
                    type="text"
                    readOnly={locked || !!field.locked || undefined}
                    aria-readonly={locked || !!field.locked || undefined}
                    className={`${inputClass} min-w-0 flex-1 font-mono text-[13px] ${locked ? 'bg-raised text-muted' : ''}`}
                    maxLength={field.maxLength || undefined}
                    placeholder={field.source ? t('field.slugPlaceholder', { source: field.source }) : ''}
                    value={current}
                    onChange={(e) => onChange(e.target.value)}
                />
                {locked ? (
                    <CodeKeyActions
                        inputId={id}
                        label={field.label}
                        value={current}
                        warning={field.help}
                        disabled={disabled}
                        onUnlock={key.unlock}
                    />
                ) : (
                    field.kind === 'slug' &&
                    field.source && (
                        <button
                            type="button"
                            disabled={disabled || !!field.locked || source === ''}
                            onClick={() => onChange(slugify(source))}
                            className="inline-flex h-[34px] items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg disabled:opacity-40"
                        >
                            <WandSparkles className="size-3.5" aria-hidden />
                            {t('field.generate')}
                        </button>
                    )
                )}
            </div>
        </Labelled>
    );
}

export function slugify(s: string): string {
    return s
        .normalize('NFKD')
        .replace(/[̀-ͯ]/g, '')
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-+|-+$/g, '');
}

function SlugInput(props: FieldInputProps) {
    const { field, value, values, onChange, disabled } = props;
    const source = field.source ? text(values[field.source] ?? null) : '';
    return (
        <Labelled props={props}>
            <div className="flex gap-2">
                <div className="flex flex-1 items-center rounded-md bg-surface shadow-xs ring-1 ring-line-field focus-within:ring-1 focus-within:ring-subtle key-focus-within:ring-2 key-focus-within:ring-accent">
                    <span className="ps-2.5 font-mono text-[13px] text-subtle select-none">/</span>
                    <input
                        {...common(props)}
                        type="text"
                        className="block w-full border-0 bg-transparent py-1.5 pe-2.5 ps-0.5 font-mono text-[13px] text-fg placeholder:text-subtle focus:outline-none"
                        maxLength={field.maxLength || undefined}
                        placeholder={field.source ? t('field.slugPlaceholder', { source: field.source }) : ''}
                        value={text(value)}
                        onChange={(e) => onChange(e.target.value)}
                    />
                </div>
                {field.source && (
                    <button
                        type="button"
                        disabled={disabled || !!field.locked || source === ''}
                        onClick={() => onChange(slugify(source))}
                        className="inline-flex h-[34px] items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg disabled:opacity-40"
                    >
                        <WandSparkles className="size-3.5" aria-hidden />
                        {t('field.generate')}
                    </button>
                )}
            </div>
        </Labelled>
    );
}

// ShownValue is a field shown as its value rather than an input, for a
// value people do not change: its label, the value, and its help; the lock
// line under it (FieldInput) says where the value comes from.
function ShownValue({ props, children }: { props: FieldInputProps; children: ReactNode }) {
    const { field } = props;
    const id = `field-${field.name}`;
    return (
        <div
            role="group"
            aria-labelledby={`${id}-label`}
            aria-describedby={
                [field.lockedReason ? `${id}-locked` : '', field.help ? `${id}-help` : ''].filter(Boolean).join(' ') ||
                undefined
            }
        >
            <span id={`${id}-label`} className="mb-1.5 flex items-baseline gap-1 text-[13px] font-medium">
                {field.label}
                {field.private && <PrivateHint />}
                {props.labelHint}
            </span>
            {children}
            {field.help && (
                <p id={`${id}-help`} className="mt-1.5 text-[13px] text-muted">
                    {field.help}
                </p>
            )}
        </div>
    );
}

// CodeValue is a field the application works out (schema.SetByCode), such
// as a booking's total: its value as the table writes it, or a dash until
// the application fills it in.
function CodeValue(props: FieldInputProps) {
    const { field, value } = props;
    const empty = value === null || value === undefined || value === '' || (Array.isArray(value) && value.length === 0);
    let shown: ReactNode;
    if (empty) {
        shown = <span className="text-subtle">—</span>;
    } else if (field.kind === 'select') {
        shown = <Badge tone={optionTone(field, text(value))}>{optionLabel(field, text(value))}</Badge>;
    } else if (field.kind === 'integer' || field.kind === 'decimal') {
        shown = formatNumber(field, value);
    } else if (field.kind === 'date') {
        shown = formatDay(text(value));
    } else {
        shown = display(value);
    }
    return (
        <ShownValue props={props}>
            <p className="text-[15px] font-medium text-fg tabular-nums">{shown}</p>
        </ShownValue>
    );
}

function SelectInput(props: FieldInputProps) {
    const { field, value, onChange, disabled } = props;
    const choices = field.options ?? [];
    const current = text(value);
    // A field the record's actions set (schema.SetByActions) shows its
    // state as the badge the table and the timeline use; the reason under
    // it says where to change it.
    if (field.setByActions) {
        return (
            <ShownValue props={props}>
                <Badge tone={optionTone(field, current)}>{current ? optionLabel(field, current) : '—'}</Badge>
            </ShownValue>
        );
    }
    // An optional select with a default has no use for "None": the default
    // is what an unset value does. It is offered only while the value is
    // empty, named after the default, so the saved state still shows.
    const fallback = typeof field.default === 'string' && choices.includes(field.default) ? field.default : '';
    const offerNone = !field.required && (fallback === '' || current === '');
    const noneLabel = fallback ? t('field.noneDefault', { option: optionLabel(field, fallback) }) : t('field.none');
    // A few choices read best as a segmented control; more go in a list.
    if (choices.length > 0 && choices.length <= 4) {
        return (
            <fieldset aria-describedby={describedBy(`field-${field.name}`, field.help, props.error)}>
                <legend className="mb-1.5 flex items-baseline gap-1 text-[13px] font-medium">
                    {field.label}
                    {field.required && (
                        <span className="text-danger" aria-hidden="true">
                            *
                        </span>
                    )}
                    {field.private && <PrivateHint />}
                    {props.labelHint}
                </legend>
                <div className="inline-flex flex-wrap rounded-md bg-raised p-0.5 ring-1 ring-line">
                    {offerNone && (
                        <Segment
                            name={field.name}
                            label={noneLabel}
                            written={fallback !== ''}
                            checked={current === ''}
                            disabled={disabled}
                            onChange={() => onChange(null)}
                        />
                    )}
                    {choices.map((choice) => (
                        <Segment
                            key={choice}
                            name={field.name}
                            label={optionLabel(field, choice)}
                            written
                            checked={current === choice}
                            disabled={disabled}
                            onChange={() => onChange(choice)}
                        />
                    ))}
                </div>
                {props.error && (
                    <p id={`field-${field.name}-error`} className="mt-1.5 text-[13px] text-danger">
                        {props.error}
                    </p>
                )}
                {field.help && (
                    <p id={`field-${field.name}-help`} className="mt-1.5 text-[13px] text-muted">
                        {field.help}
                    </p>
                )}
            </fieldset>
        );
    }
    return (
        <Labelled props={props}>
            <select
                {...common(props)}
                className={inputClass}
                value={current}
                onChange={(e) => onChange(e.target.value || null)}
            >
                {/* Without an empty choice the browser shows the first option
                    while the value is still empty. */}
                {(offerNone || current === '') && (
                    <option value="" disabled={field.required}>
                        {field.required ? t('field.choose') : fallback ? noneLabel : '—'}
                    </option>
                )}
                {choices.map((option) => (
                    <option key={option} value={option}>
                        {optionLabel(field, option)}
                    </option>
                ))}
            </select>
        </Labelled>
    );
}

// written marks a label to show as written (an option's label from the
// application's translations); plain values are capitalised.
function Segment({
    name,
    label,
    written = false,
    checked,
    disabled,
    onChange,
}: {
    name: string;
    label: string;
    written?: boolean;
    checked: boolean;
    disabled: boolean;
    onChange: () => void;
}) {
    return (
        <label
            className={`relative cursor-pointer rounded px-3 py-1 text-[13px] ${written ? '' : 'capitalize'} transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent ${
                checked ? 'bg-surface font-medium text-fg shadow-xs ring-1 ring-line-field' : 'text-muted hover:text-fg'
            } ${disabled ? 'cursor-not-allowed opacity-60' : ''}`}
        >
            <input
                type="radio"
                name={name}
                checked={checked}
                disabled={disabled}
                onChange={onChange}
                className="sr-only"
            />
            {label}
        </label>
    );
}

// TreePathHint says where a tree page will be: the path its parent and slug
// make, as the editor changes them. The picker is described by it.
function TreePathHint({ id, tree, parent, slug }: { id: string; tree: TreeField; parent: string; slug: string }) {
    const path = useTreePath(tree.pathURL, parent, slug);
    if (path === undefined) {
        return <SkeletonText className="mt-1 text-[12px]" width="12rem" />;
    }
    if (path === false) {
        return null;
    }
    return (
        <p id={id} className="mt-1 text-[12px] text-muted">
            {path === null ? (
                t('tree.noPath')
            ) : (
                <Trans k="tree.pathIs" values={{ path: <code className="font-mono break-all text-fg">{path}</code> }} />
            )}
        </p>
    );
}

function RelationInput(props: FieldInputProps) {
    const { field, value, onChange, options, titles, error, disabled } = props;
    const paths = usePaths();
    const unreachable = useUnreachable();
    const current = text(value);
    // Titles of documents picked in this session, which the page does not know.
    const [picked, setPicked] = useState<Record<string, string | null>>({});
    const id = `field-${field.name}`;
    // A tree page's parent (ADR 0040): not the page itself nor one under it.
    const treeField = useTreeField();
    const tree =
        treeField && field.name === treeField.parentField && field.target === treeField.collection ? treeField : null;
    const title =
        picked[current] ??
        options.find((o) => o.id === current)?.title ??
        (titles?.[current] as string | undefined) ??
        (tree?.titles[current] as string | undefined);
    return (
        <Labelled props={props}>
            <RecordPicker
                exclude={tree?.exclude}
                id={id}
                target={field.target}
                label={field.label}
                value={current}
                title={title}
                initial={options}
                required={field.required}
                disabled={disabled}
                describedBy={
                    [describedBy(id, field.help, error), tree ? `${id}-path` : ''].filter(Boolean).join(' ') ||
                    undefined
                }
                invalid={!!error}
                onChange={(next, option) => {
                    if (next && option) {
                        setPicked((p) => ({ ...p, [next]: option.title }));
                    }
                    onChange(next);
                }}
                after={
                    current !== '' &&
                    (unreachable(current) ? (
                        <CannotOpen />
                    ) : (
                        <Link
                            href={`${paths.root}/collections/${field.target}/${current}`}
                            className="grid size-[34px] shrink-0 place-items-center rounded-md text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                            aria-label={t('field.openRelated', { label: field.label.toLowerCase() })}
                            title={t('common.open')}
                        >
                            <ArrowUpRight className="size-4" aria-hidden />
                        </Link>
                    ))
                }
            />
            {tree && (
                <TreePathHint
                    id={`${id}-path`}
                    tree={tree}
                    parent={current}
                    slug={text(props.values[tree.slugField])}
                />
            )}
        </Labelled>
    );
}

// LocaleInput chooses one of the content locales by name, or none for
// every language, such as a redirect's Language (ADR 0033).
function LocaleInput(props: FieldInputProps) {
    const { field, value, onChange } = props;
    const current = text(value);
    const choices = field.options ?? [];
    return (
        <Labelled props={props}>
            <select
                {...common(props)}
                className={inputClass}
                value={current}
                onChange={(e) => onChange(e.target.value || null)}
            >
                <option value="">{t('redirects.everyLanguage')}</option>
                {/* A code the site no longer has stays visible until changed. */}
                {current !== '' && !choices.includes(current) && <option value={current}>{current}</option>}
                {choices.map((code) => (
                    <option key={code} value={code}>
                        {field.optionLabels?.[code] ?? code}
                    </option>
                ))}
            </select>
        </Labelled>
    );
}

// RecordRefInput picks a page for a text field that holds one as
// "collection:id", such as a redirect's to_record (ADR 0033): the
// collection first, from those with addresses on the site, then the page,
// through the same search as a relation.
function RecordRefInput(props: FieldInputProps) {
    const { field, value, onChange, titles, error, disabled } = props;
    const paths = usePaths();
    const unreachable = useUnreachable();
    const targets = field.targets ?? [];
    const current = text(value);
    const [refCollection = '', refId = ''] = current.includes(':') ? current.split(':', 2) : [];
    const [collection, setCollection] = useState(refCollection || targets[0]?.name || '');
    const [picked, setPicked] = useState<Record<string, string | null>>({});
    const [initial, setInitial] = useState<RelationOption[]>([]);
    const [loading, setLoading] = useState(false);
    const id = `field-${field.name}`;
    const target = targets.find((c) => c.name === collection);

    // The first documents of the chosen collection, so the list shows
    // some before anything is typed.
    useEffect(() => {
        if (!collection) {
            return;
        }
        const controller = new AbortController();
        setLoading(true);
        fetch(`${paths.root}/search?collection=${encodeURIComponent(collection)}&q=`, {
            headers: { Accept: 'application/json' },
            signal: controller.signal,
        })
            .then((r) => (r.ok ? r.json() : { results: [] }))
            .then((data: { results: { id: string; title: string | null }[] }) => {
                setInitial(data.results.map((r) => ({ id: r.id, title: r.title })));
                setLoading(false);
            })
            .catch(() => {});
        return () => controller.abort();
    }, [collection, paths.root]);

    const shown = refCollection === collection ? refId : '';
    const title = picked[current] ?? (titles?.[current] as string | undefined);
    return (
        <Labelled props={props}>
            <div className="flex flex-wrap gap-2 sm:flex-nowrap">
                <label htmlFor={`${id}-collection`} className="sr-only">
                    {t('field.refCollection', { label: field.label })}
                </label>
                <select
                    id={`${id}-collection`}
                    className={`${inputClass} sm:w-44 sm:shrink-0`}
                    value={collection}
                    disabled={disabled || targets.length < 2}
                    onChange={(e) => setCollection(e.target.value)}
                >
                    {targets.map((c) => (
                        <option key={c.name} value={c.name}>
                            {c.label}
                        </option>
                    ))}
                </select>
                <div className="min-w-0 flex-1">
                    <RecordPicker
                        id={id}
                        target={collection}
                        label={target?.singular ?? field.label}
                        value={shown}
                        title={title}
                        initial={initial}
                        initialLoading={loading}
                        required={false}
                        disabled={disabled || !collection}
                        describedBy={describedBy(id, field.help, error)}
                        invalid={!!error}
                        onChange={(next, option) => {
                            if (!next) {
                                onChange(null);
                                return;
                            }
                            const ref = `${collection}:${next}`;
                            if (option) {
                                setPicked((p) => ({ ...p, [ref]: option.title }));
                            }
                            onChange(ref);
                        }}
                        after={
                            current !== '' &&
                            refCollection !== '' &&
                            (unreachable(current) ? (
                                <CannotOpen />
                            ) : (
                                <Link
                                    href={`${paths.root}/collections/${refCollection}/${refId}`}
                                    className="grid size-[34px] shrink-0 place-items-center rounded-md text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                                    aria-label={t('field.openRelated', { label: field.label.toLowerCase() })}
                                    title={t('common.open')}
                                >
                                    <ArrowUpRight className="size-4" aria-hidden />
                                </Link>
                            ))
                        }
                    />
                </div>
            </div>
        </Labelled>
    );
}

// RelationsInput edits a many-to-many field: an ordered list of documents,
// added through the same search as a single relation. The search stays open
// so several documents can be added in a row; picking a chosen one again
// removes it.
function RelationsInput(props: FieldInputProps) {
    const { field, value, onChange, options, titles, error, disabled } = props;
    const paths = usePaths();
    const unreachable = useUnreachable();
    const ids = Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [];
    const [picked, setPicked] = useState<Record<string, string | null>>({});
    const { open, setOpen, box } = usePopover();
    const add = useRef<HTMLButtonElement>(null);
    const id = `field-${field.name}`;
    const label = field.label.toLowerCase();
    // How many it takes (ADR 0055); at the most, the search offers no more.
    const max = field.maxItems ?? 0;
    const full = max > 0 && ids.length >= max;
    const limit = limitHint(field);

    function titleOf(item: string): string {
        const title =
            picked[item] ?? options.find((o) => o.id === item)?.title ?? (titles?.[item] as string | undefined);
        return title || `${item.slice(0, 8)}…`;
    }

    function change(next: string[]) {
        onChange(next.length === 0 ? null : next);
    }

    // Moving or removing a document keeps focus in the list, where the
    // button used was, and says what happened (WCAG 2.4.3, 4.1.3): the
    // button can go (an end of the list) or move with its row.
    function focusLater(target: () => HTMLElement | null | undefined) {
        requestAnimationFrame(() => (target() ?? add.current)?.focus());
    }

    function move(from: number, to: number) {
        const next = [...ids];
        const [item] = next.splice(from, 1);
        if (item !== undefined) {
            next.splice(to, 0, item);
            change(next);
            const way = to < from ? 'up' : 'down';
            const back = to < from ? 'down' : 'up';
            focusLater(
                () =>
                    window.document.getElementById(`${id}-${item}-${way}`) ??
                    window.document.getElementById(`${id}-${item}-${back}`),
            );
            announce(t('field.movedTo', { title: titleOf(item), position: to + 1, total: next.length }));
        }
    }

    function remove(item: string) {
        const at = ids.indexOf(item);
        const after = ids[at + 1] ?? ids[at - 1];
        change(ids.filter((x) => x !== item));
        focusLater(() => (after ? window.document.getElementById(`${id}-${after}-remove`) : null));
        announce(t('field.removed', { title: titleOf(item) }));
    }

    function close() {
        setOpen(false);
        add.current?.focus();
    }

    return (
        <Labelled props={props}>
            <div ref={box} className="relative">
                {ids.length > 0 && (
                    <ul
                        aria-label={field.label}
                        className="mb-2 divide-y divide-line overflow-hidden rounded-md ring-1 ring-line-strong"
                    >
                        {ids.map((item, i) => (
                            <li
                                key={item}
                                className="group flex h-9 items-center gap-1 bg-surface pe-1 ps-2.5 text-[13px]"
                            >
                                {unreachable(item) ? (
                                    // Not a link: it would lead to a page that
                                    // is not found (ADR 0043).
                                    <span className="flex min-w-0 flex-1 items-center gap-1.5 text-muted">
                                        <Lock className="size-3.5 shrink-0" aria-hidden />
                                        <span className="truncate">{titleOf(item)}</span>
                                    </span>
                                ) : (
                                    <Link
                                        href={`${paths.root}/collections/${field.target}/${item}`}
                                        className="min-w-0 flex-1 truncate hover:underline"
                                    >
                                        {titleOf(item)}
                                    </Link>
                                )}
                                {!disabled && (
                                    <>
                                        <RowButton
                                            id={`${id}-${item}-up`}
                                            label={t('field.moveUp', { title: titleOf(item) })}
                                            hidden={i === 0}
                                            onClick={() => move(i, i - 1)}
                                        >
                                            <ArrowUp className="size-3.5" aria-hidden />
                                        </RowButton>
                                        <RowButton
                                            id={`${id}-${item}-down`}
                                            label={t('field.moveDown', { title: titleOf(item) })}
                                            hidden={i === ids.length - 1}
                                            onClick={() => move(i, i + 1)}
                                        >
                                            <ArrowDown className="size-3.5" aria-hidden />
                                        </RowButton>
                                        <RowButton
                                            id={`${id}-${item}-remove`}
                                            label={t('field.removeItem', { title: titleOf(item) })}
                                            onClick={() => remove(item)}
                                        >
                                            <X className="size-3.5" aria-hidden />
                                        </RowButton>
                                    </>
                                )}
                            </li>
                        ))}
                    </ul>
                )}
                {!disabled && (
                    <button
                        ref={add}
                        id={id}
                        type="button"
                        aria-haspopup="listbox"
                        aria-expanded={open}
                        // Named by its own text ("Add tags"), which already
                        // says the field, not by the field's label ("Tags"):
                        // the name must contain what is shown (WCAG 2.5.3).
                        aria-labelledby={`${id}-add-text`}
                        aria-describedby={
                            [describedBy(id, field.help, error), limit && `${id}-limit`].filter(Boolean).join(' ') ||
                            undefined
                        }
                        aria-invalid={error ? true : undefined}
                        onClick={() => setOpen(!open)}
                        className="inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg aria-invalid:ring-danger"
                    >
                        <Plus className="size-4" aria-hidden />
                        <span id={`${id}-add-text`}>{field.addLabel || t('field.add', { label })}</span>
                    </button>
                )}
                {disabled && ids.length === 0 && <p className="text-[13px] text-subtle">{t('field.none')}</p>}
                {open && (
                    <RecordSearch
                        target={field.target}
                        label={field.label}
                        initial={options}
                        selected={ids}
                        full={full}
                        onPick={(option) => {
                            setPicked((p) => ({ ...p, [option.id]: option.title }));
                            change(toggledPick(ids, option.id, max));
                        }}
                        onClose={close}
                    />
                )}
            </div>
            {limit && !disabled && (
                <p id={`${id}-limit`} className="text-[12px] text-muted">
                    {limit}
                </p>
            )}
        </Labelled>
    );
}

function RowButton({
    id,
    label,
    hidden,
    onClick,
    children,
}: {
    id?: string;
    label: string;
    hidden?: boolean;
    onClick: () => void;
    children: React.ReactNode;
}) {
    if (hidden) {
        return <span className="size-6 shrink-0" aria-hidden />;
    }
    return (
        <button
            id={id}
            type="button"
            onClick={onClick}
            aria-label={label}
            title={label}
            className="grid size-6 shrink-0 place-items-center rounded text-subtle opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 hover:bg-hover hover:text-fg focus-visible:opacity-100 [@media(hover:none)]:opacity-100"
        >
            {children}
        </button>
    );
}

// MediaInput points a field at an item of the media library: a preview of
// the chosen file, and a dialog that searches the library or uploads a new
// file. Dropping a file on the field uploads it and picks it.
function MediaInput(props: FieldInputProps) {
    const { field, value, onChange, error, disabled } = props;
    const { document, collection } = usePage<{ document?: DocumentProps; collection?: CollectionMeta }>().props;
    // Alt text from AI (ADR 0053), for an image the server can resize.
    const ai = useAI();
    const [altOpen, setAltOpen] = useState(false);
    const library = document?.library ?? null;
    const paths = usePaths();
    const current = text(value);
    const [picked, setPicked] = useState<Record<string, MediaItem>>({});
    const [open, setOpen] = useState(false);
    const [problem, setProblem] = useState('');
    const id = `field-${field.name}`;
    const known = useContext(KnownMedia);
    const item = picked[current] ?? document?.media?.[current] ?? known[current];
    const canUpload = !disabled && !!library?.canUpload;

    function pick(next: MediaItem) {
        setPicked((p) => ({ ...p, [next.id]: next }));
        setProblem('');
        onChange(next.id);
        setOpen(false);
    }

    const { upload, pending } = useUploader(
        (uploaded) => {
            if (accepts(field.accept, uploaded.mime_type)) {
                pick(uploaded);
            } else {
                setProblem(t('field.mediaWrongType', { label: field.label, type: typeLabel(uploaded.mime_type) }));
            }
        },
        { folderPath: field.uploadFolder },
    );

    return (
        <Labelled props={{ ...props, error: error || problem || undefined }}>
            <DropZone onFiles={(f) => void upload(Array.from(f).slice(0, 1))} disabled={!canUpload}>
                {/* A div cannot take the label's for=: the group carries its
                    name, so the buttons inside are read with the field's. */}
                <div
                    id={id}
                    tabIndex={-1}
                    role="group"
                    aria-labelledby={`${id}-label`}
                    aria-describedby={describedBy(id, field.help, error || problem)}
                    className={`flex items-center gap-3 rounded-lg p-2 ring-1 ${
                        error || problem ? 'ring-danger' : 'ring-line-strong'
                    }`}
                >
                    {current === '' ? (
                        <span className="grid size-16 shrink-0 place-items-center rounded-md bg-hover text-subtle">
                            <ImagePlus className="size-5" aria-hidden />
                        </span>
                    ) : item ? (
                        <MediaThumb item={item} className="size-16 shrink-0 rounded-md" />
                    ) : (
                        <span className="size-16 shrink-0 rounded-md bg-hover" aria-hidden />
                    )}
                    <div className="min-w-0 flex-1">
                        {current === '' ? (
                            <p className="text-[13px] text-subtle">
                                {canUpload ? t('field.mediaNoneUpload') : t('field.mediaNone')}
                            </p>
                        ) : item ? (
                            <>
                                <p className="truncate text-[13px] font-medium">{item.filename}</p>
                                <p className="truncate text-[12px] text-subtle">{mediaSummary(item)}</p>
                            </>
                        ) : (
                            <p className="truncate text-[13px] text-muted">
                                {t('field.mediaMissing', { id: current.slice(0, 8) })}
                            </p>
                        )}
                        <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                            {library?.canRead && !disabled && (
                                <button
                                    type="button"
                                    onClick={() => setOpen(true)}
                                    className="h-7 rounded-md px-2 text-[13px] font-medium text-accent-text hover:bg-hover"
                                >
                                    {current === '' ? t('field.choose') : t('field.mediaReplace')}
                                </button>
                            )}
                            {canUpload && current === '' && (
                                <UploadButton
                                    onFiles={(f) => void upload(Array.from(f).slice(0, 1))}
                                    accept={acceptAttribute(field.accept, library?.types ?? [])}
                                    multiple={false}
                                    pending={pending}
                                />
                            )}
                            {current !== '' &&
                                item &&
                                ai &&
                                library?.canRead &&
                                item.mime_type.startsWith('image/') &&
                                item.variants !== null && (
                                    <button
                                        type="button"
                                        onClick={() => setAltOpen(true)}
                                        className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-[13px] font-medium text-muted hover:bg-hover hover:text-fg"
                                        aria-label={t('ai.altText.actionFor', { label: field.label.toLowerCase() })}
                                    >
                                        <Sparkles className="size-3.5" aria-hidden />
                                        {t('ai.altText.action')}
                                    </button>
                                )}
                            {current !== '' && item && (
                                <Link
                                    href={`${paths.media}/${current}`}
                                    className="h-7 rounded-md px-2 text-[13px] leading-7 font-medium text-muted hover:bg-hover hover:text-fg"
                                >
                                    {t('field.mediaDetails')}
                                </Link>
                            )}
                            {current !== '' && !disabled && (
                                <button
                                    type="button"
                                    onClick={() => {
                                        onChange(null);
                                        // The button goes with the file: focus moves
                                        // to the field's group, not to the page.
                                        requestAnimationFrame(() => window.document.getElementById(id)?.focus());
                                    }}
                                    className="h-7 rounded-md px-2 text-[13px] font-medium text-muted hover:bg-hover hover:text-danger"
                                    aria-label={t('field.removeThe', { label: field.label.toLowerCase() })}
                                >
                                    {t('common.remove')}
                                </button>
                            )}
                        </div>
                    </div>
                </div>
            </DropZone>
            {library?.canRead && (
                <MediaPickerDialog
                    open={open}
                    onClose={() => setOpen(false)}
                    onPick={pick}
                    label={field.label}
                    accept={field.accept}
                    typeFilter={acceptFilter(field.accept)}
                    libraryTypes={library.types}
                    canUpload={canUpload}
                    uploadFolder={field.uploadFolder}
                    selected={current}
                />
            )}
            {item && ai && (
                <AltTextDialog
                    item={item}
                    open={altOpen}
                    onClose={() => setAltOpen(false)}
                    canEdit={!disabled && !!library?.canUpdate}
                    record={
                        document?.record && collection
                            ? {
                                  collection: collection.name,
                                  id: document.record.id,
                                  locale: document.locale?.current,
                              }
                            : undefined
                    }
                />
            )}
        </Labelled>
    );
}

function RichTextInput(props: FieldInputProps) {
    const { field, value, onChange, error, disabled } = props;
    const id = `field-${field.name}`;
    const doc =
        value !== null && typeof value === 'object' && !Array.isArray(value) && value.type === 'doc'
            ? (value as RichText)
            : null;
    const { document } = usePage<{ document?: DocumentProps }>().props;
    const library = document?.library ?? null;
    const images =
        field.images && library?.canRead
            ? { ...library, canUpload: !disabled && library.canUpload, uploadFolder: field.uploadFolder }
            : null;
    return (
        <Labelled props={props}>
            <RichTextEditor
                id={id}
                lang={props.content?.lang}
                dir={props.content?.dir}
                value={doc}
                label={field.label}
                disabled={disabled}
                images={images}
                describedBy={describedBy(id, field.help, error)}
                invalid={!!error}
                onChange={onChange}
            />
        </Labelled>
    );
}

function BooleanInput(props: FieldInputProps) {
    const { value, onChange } = props;
    const on = value === true;
    // Laid out like every other field: the label, the switch where an
    // input would be (at an input's height, so it lines up with one beside
    // it), then the error and the help.
    return (
        <Labelled props={props}>
            <div className="flex h-[34px] items-center gap-2.5">
                <button
                    {...common(props)}
                    type="button"
                    role="switch"
                    aria-checked={on}
                    onClick={() => onChange(!on)}
                    className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors key-visible:outline-2 key-visible:outline-offset-2 key-visible:outline-accent disabled:opacity-50 ${
                        on ? 'bg-accent' : 'bg-line-field'
                    }`}
                >
                    <span
                        className={`inline-block size-4 rounded-full shadow-sm transition-transform ${
                            // The knob moves toward the end: right, or left right to left.
                            on
                                ? 'ltr:translate-x-[18px] rtl:-translate-x-[18px] bg-accent-fg'
                                : 'ltr:translate-x-0.5 rtl:-translate-x-0.5 bg-white'
                        }`}
                    />
                </button>
                {/* The state in words, for those who do not read the switch's
                    colour; screen readers hear aria-checked instead. */}
                <span aria-hidden="true" className="text-[13px] text-muted">
                    {on ? t('value.yes') : t('value.no')}
                </span>
            </div>
        </Labelled>
    );
}

function IntegerInput(props: FieldInputProps) {
    return (
        <Labelled props={props}>
            <input
                {...common(props)}
                type="number"
                step={1}
                inputMode="numeric"
                className={`${inputClass} max-w-48 tabular-nums`}
                value={text(props.value)}
                onChange={(e) => props.onChange(e.target.value === '' ? null : Number(e.target.value))}
            />
        </Labelled>
    );
}

// DecimalInput keeps the value as text: the API sends decimals as strings so
// that no digit is lost, and the server checks and pads it on save.
function DecimalInput(props: FieldInputProps) {
    const { field } = props;
    return (
        <Labelled props={props}>
            <input
                {...common(props)}
                type="text"
                inputMode="decimal"
                autoComplete="off"
                placeholder={field.places > 0 ? `0.${'0'.repeat(field.places)}` : '0'}
                className={`${inputClass} max-w-48 tabular-nums`}
                value={text(props.value)}
                onChange={(e) => props.onChange(e.target.value.trim() === '' ? null : e.target.value.replace(',', '.'))}
            />
        </Labelled>
    );
}

function DateInput(props: FieldInputProps) {
    return (
        <Labelled props={props}>
            <input
                {...common(props)}
                type="date"
                className={`${inputClass} max-w-48 tabular-nums`}
                value={text(props.value)}
                onChange={(e) => props.onChange(e.target.value === '' ? null : e.target.value)}
            />
        </Labelled>
    );
}

// DateTimeInput edits an instant in the editor's own time zone. The API
// stores and sends it in UTC.
function DateTimeInput(props: FieldInputProps) {
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    return (
        <Labelled props={props}>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <input
                    {...common(props)}
                    type="datetime-local"
                    step={1}
                    className={`${inputClass} max-w-64 tabular-nums`}
                    value={toLocalInput(props.value)}
                    onChange={(e) => props.onChange(fromLocalInput(e.target.value))}
                />
                <span className="text-[12px] text-subtle">{zone}</span>
            </div>
        </Labelled>
    );
}

// toLocalInput turns "2026-03-01T07:30:00Z" into the local
// "2026-03-01T09:30:00" a datetime-local input expects.
export function toLocalInput(value: Value): string {
    if (typeof value !== 'string' || value === '') {
        return '';
    }
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) {
        return '';
    }
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function fromLocalInput(local: string): Value {
    if (local === '') {
        return null;
    }
    const d = new Date(local);
    return Number.isNaN(d.getTime()) ? null : d.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// JsonInput edits any JSON value as text. The text stays local while it does
// not parse, so a half-typed value is never sent; the problem shows under the
// field. When it parses, leaving the field tidies it with two-space indents.
function JsonInput(props: FieldInputProps) {
    const { value, onChange } = props;
    const compact = value === null || value === undefined ? '' : JSON.stringify(value);
    const pretty = value === null || value === undefined ? '' : JSON.stringify(value, null, 2);
    const [draft, setDraft] = useState(pretty);
    const [synced, setSynced] = useState(compact);
    const [problem, setProblem] = useState('');
    if (compact !== synced) {
        // The record changed from outside (a reload or a reset).
        setSynced(compact);
        setDraft(pretty);
        setProblem('');
    }
    const parse = (source: string): { ok: true; value: Value } | { ok: false; message: string } => {
        if (source.trim() === '') {
            return { ok: true, value: null };
        }
        try {
            return { ok: true, value: JSON.parse(source) as Value };
        } catch (e) {
            return { ok: false, message: e instanceof Error ? e.message : t('field.jsonInvalid') };
        }
    };
    const { onProblem } = props;
    useEffect(() => {
        onProblem?.(problem ? t('field.jsonNotYet', { label: props.field.label }) : null);
        return () => onProblem?.(null);
        // eslint-disable-next-line react-hooks/exhaustive-deps -- report only when the problem changes
    }, [problem]);
    const shown = props.error ?? (problem ? t('field.jsonCantSave', { problem }) : undefined);
    return (
        <Labelled props={{ ...props, error: shown }}>
            <textarea
                {...common({ ...props, error: shown })}
                rows={8}
                spellCheck={false}
                autoComplete="off"
                className={`${inputClass} min-h-40 resize-y font-mono text-[13px] leading-relaxed [field-sizing:content]`}
                value={draft}
                onChange={(e) => {
                    const next = e.target.value;
                    setDraft(next);
                    const result = parse(next);
                    if (result.ok) {
                        setProblem('');
                        setSynced(result.value === null ? '' : JSON.stringify(result.value));
                        onChange(result.value);
                    } else {
                        setProblem(result.message);
                    }
                }}
                onBlur={() => {
                    const result = parse(draft);
                    if (result.ok && result.value !== null) {
                        setDraft(JSON.stringify(result.value, null, 2));
                    }
                }}
            />
        </Labelled>
    );
}

function EmailInput(props: FieldInputProps) {
    const { field, value, onChange } = props;
    return (
        <Labelled props={props}>
            <input
                {...common(props)}
                type="email"
                autoComplete="off"
                className={inputClass}
                maxLength={field.maxLength || undefined}
                value={text(value)}
                onChange={(e) => onChange(e.target.value === '' ? null : e.target.value)}
            />
        </Labelled>
    );
}

// isWebAddress mirrors the server's rule: http or https, with a host.
function isWebAddress(value: string): boolean {
    try {
        const url = new URL(value.trim());
        return (url.protocol === 'http:' || url.protocol === 'https:') && url.hostname !== '';
    } catch {
        return false;
    }
}

function UrlInput(props: FieldInputProps) {
    const { field, value, onChange } = props;
    const current = text(value).trim();
    return (
        <Labelled props={props}>
            <div className="flex items-center gap-2">
                <input
                    {...common(props)}
                    type="url"
                    autoComplete="off"
                    /* i18n-ignore: a URL scheme */
                    placeholder="https://"
                    className={inputClass}
                    maxLength={field.maxLength || undefined}
                    value={text(value)}
                    onChange={(e) => onChange(e.target.value === '' ? null : e.target.value)}
                />
                {isWebAddress(current) && (
                    <a
                        href={current}
                        target="_blank"
                        rel="noopener"
                        className="inline-flex h-[34px] shrink-0 items-center gap-1 rounded-md px-2.5 text-[13px] text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                    >
                        {t('common.open')}
                        <ArrowUpRight className="size-4" aria-hidden />
                    </a>
                )}
            </div>
        </Labelled>
    );
}

// fullHex turns "#abc" or "#AABBCC" into "#aabbcc", or '' for anything else.
function fullHex(value: string): string {
    const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value.trim());
    if (!m?.[1]) {
        return '';
    }
    const hex = m[1].toLowerCase();
    return '#' + (hex.length === 3 ? hex.replace(/./g, (c) => c + c) : hex);
}

// ColorInput pairs a native colour swatch with the hex text; the server
// stores the colour as lower-case "#rrggbb".
function ColorInput(props: FieldInputProps) {
    const { field, value, onChange, disabled } = props;
    const current = text(value);
    return (
        <Labelled props={props}>
            <div className="flex items-center gap-2">
                <input
                    type="color"
                    aria-label={t('field.pickColor', { label: field.label.toLowerCase() })}
                    disabled={disabled}
                    className="block h-[34px] w-11 shrink-0 cursor-pointer rounded-md border-0 bg-surface p-1 shadow-xs ring-1 ring-line-field focus:ring-1 focus:ring-subtle key-focus:ring-2 key-focus:ring-accent focus:outline-none disabled:cursor-default disabled:bg-raised"
                    value={fullHex(current) || '#000000'}
                    onChange={(e) => onChange(e.target.value)}
                />
                <input
                    {...common(props)}
                    type="text"
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="#000000"
                    maxLength={7}
                    className={`${inputClass} max-w-40 font-mono tabular-nums`}
                    value={current}
                    onChange={(e) => onChange(e.target.value.trim() === '' ? null : e.target.value.trim())}
                />
            </div>
        </Labelled>
    );
}

export const fieldInputs: Record<FieldKind, ComponentType<FieldInputProps>> = {
    text: TextInput,
    longtext: LongTextInput,
    slug: SlugInput,
    select: SelectInput,
    multiselect: MultiSelectInput,
    boolean: BooleanInput,
    integer: IntegerInput,
    decimal: DecimalInput,
    date: DateInput,
    datetime: DateTimeInput,
    relation: RelationInput,
    relations: RelationsInput,
    richtext: RichTextInput,
    media: MediaInput,
    json: JsonInput,
    email: EmailInput,
    url: UrlInput,
    color: ColorInput,
    group: GroupInput,
    blocks: BlocksInput,
    link: LinkInput,
};
