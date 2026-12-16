import { Link as InertiaLink, usePage } from '@inertiajs/react';
import { ArrowUpRight, CircleAlert, EyeOff, FileText } from 'lucide-react';
import { useEffect, useState } from 'react';

import { t } from '@/lib/i18n';
import { localeQuery } from '@/lib/locales';
import { acceptAttribute, acceptFilter, accepts, typeLabel } from '@/lib/media';
import { usePaths } from '@/lib/paths';
import type { DocumentProps, LinkKind, LinkValue, MediaItem, RelationOption, Value } from '@/types';

import { CannotOpen, useUnreachable } from './CannotOpen';
import type { FieldInputProps } from './FieldInput';
import { MediaPickerDialog, MediaThumb, UploadButton, useUploader } from './Media';
import { RecordPicker } from './RecordPicker';
import { PrivateHint, describedBy, inputClass } from './ui';

// LinkInput edits a link field (ADR 0040): what it points at (a page, an
// address or a file, chosen with a segmented control), then an optional
// label, whose placeholder is the page's title, and "Open in a new tab".
// The whole input is a fieldset named by the field's label, so a screen
// reader announces the field with each control inside it.
export function LinkInput(props: FieldInputProps & { targetOnly?: boolean }) {
    const { field, value, onChange, disabled, error, titles, targetOnly = false } = props;
    const id = `field-${field.name}`;
    const link = asLink(value);
    const kinds: LinkKind[] = field.linkKinds?.length ? field.linkKinds : ['record', 'url', 'media'];
    const [kind, setKind] = useState<LinkKind>(link?.type && kinds.includes(link.type) ? link.type : kinds[0]);
    const [problem, setProblem] = useState('');
    const shown = link && link.type === kind ? link : null;

    // emit sends the link with these parts changed. A change of target
    // drops what a read added (_url, _label, _state), which described the
    // old one. Nothing set at all is no link.
    // A picked page's title rides along as _label (which a write ignores),
    // so a list's folded card can name the entry before it is saved.
    // So does its address (_url), for a rich text link, which stores it.
    function emit(parts: Partial<LinkValue>, newTarget: boolean, read?: Pick<LinkValue, '_label' | '_url'>) {
        const base: LinkValue = shown ? { ...shown } : { type: kind, label: link?.label, new_tab: link?.new_tab };
        let next: LinkValue = { ...base, ...parts, type: kind };
        if (newTarget) {
            next = Object.fromEntries(Object.entries(next).filter(([k]) => !k.startsWith('_'))) as LinkValue;
            if (read?._label) {
                next._label = read._label;
            }
            if (read?._url) {
                next._url = read._url;
            }
        }
        for (const key of Object.keys(next) as (keyof LinkValue)[]) {
            if (next[key] === undefined || next[key] === '' || next[key] === false) {
                delete next[key];
            }
        }
        const target = next.type === 'url' ? next.url : next.id;
        onChange(!target && !next.label && !next.new_tab ? null : (next as unknown as Value));
    }

    function chooseKind(next: LinkKind) {
        setKind(next);
        setProblem('');
        props.onProblem?.(null);
        if (link && link.type !== next) {
            // The label and new tab stay; the target goes with its kind.
            const kept: LinkValue = { type: next, label: link.label, new_tab: link.new_tab };
            onChange(kept.label || kept.new_tab ? (clean(kept) as unknown as Value) : null);
        }
    }

    const shownError = error || problem || undefined;
    const ref = shown?.type === 'record' && shown.collection && shown.id ? `${shown.collection}:${shown.id}` : '';
    const [pickedTitles, setPickedTitles] = useState<Record<string, string | null>>({});
    const targetTitle =
        pickedTitles[ref] ??
        (titles?.[ref] as string | undefined) ??
        (shown && !shown.label && shown._label ? shown._label : undefined);

    return (
        <fieldset aria-describedby={describedBy(id, field.help, shownError)} className="min-w-0 space-y-2.5">
            <legend
                id={`${id}-label`}
                className={targetOnly ? 'sr-only' : 'mb-1.5 flex items-baseline gap-1 text-[13px] font-medium'}
            >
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
            </legend>
            {kinds.length > 1 && (
                <div
                    role="radiogroup"
                    aria-label={t('link.kinds', { label: field.label })}
                    className="inline-flex flex-wrap rounded-md bg-raised p-0.5 ring-1 ring-line"
                >
                    {kinds.map((k) => (
                        <label
                            key={k}
                            className={`relative cursor-pointer rounded px-3 py-1 text-[13px] transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent ${
                                kind === k
                                    ? 'bg-surface font-medium text-fg shadow-xs ring-1 ring-line-field'
                                    : 'text-muted hover:text-fg'
                            } ${disabled ? 'cursor-not-allowed opacity-60' : ''}`}
                        >
                            <input
                                type="radio"
                                name={`${id}-kind`}
                                value={k}
                                checked={kind === k}
                                disabled={disabled}
                                onChange={() => chooseKind(k)}
                                className="sr-only"
                            />
                            {kindLabel(k)}
                        </label>
                    ))}
                </div>
            )}

            {kind === 'record' && (
                <RecordTarget
                    {...props}
                    link={shown}
                    title={targetTitle}
                    onPicked={(r, title) => setPickedTitles((p) => ({ ...p, [r]: title }))}
                    emit={emit}
                />
            )}
            {kind === 'url' && (
                <UrlTarget
                    {...props}
                    link={shown}
                    emit={emit}
                    onProblem={(p) => {
                        setProblem(p ?? '');
                        props.onProblem?.(p);
                    }}
                />
            )}
            {kind === 'media' && <MediaTarget {...props} link={shown} emit={emit} onProblem={setProblem} />}

            {/* A rich text link is its text: no label, no new tab. */}
            <div className={targetOnly ? 'hidden' : 'flex flex-wrap items-end gap-x-4 gap-y-2'}>
                <div className="min-w-0 flex-1 basis-56 space-y-1">
                    <label htmlFor={`${id}-text`} className="block text-[12px] font-medium text-muted">
                        {t('link.label')}
                    </label>
                    <input
                        id={`${id}-text`}
                        type="text"
                        className={inputClass}
                        lang={props.content?.lang}
                        dir={props.content?.dir}
                        maxLength={200}
                        disabled={disabled}
                        value={link?.label ?? ''}
                        placeholder={targetTitle ?? (shown?.type === 'url' ? shown.url : '') ?? ''}
                        onChange={(e) => emit({ label: e.target.value }, false)}
                    />
                </div>
                <label className="flex h-[34px] items-center gap-2 text-[13px]">
                    <input
                        type="checkbox"
                        className="size-4 rounded border-line-field text-accent key-visible:outline-2 key-visible:outline-accent"
                        disabled={disabled}
                        checked={!!link?.new_tab}
                        onChange={(e) => emit({ new_tab: e.target.checked }, false)}
                    />
                    {t('link.newTab')}
                </label>
            </div>

            {shown?._state === 'draft' && (
                <p className="flex items-center gap-1.5 text-[13px] text-muted">
                    <EyeOff className="size-3.5 shrink-0" aria-hidden />
                    {t('link.draft')}
                </p>
            )}
            {shown?._state === 'missing' && (
                <p className="flex items-center gap-1.5 text-[13px] text-danger">
                    <CircleAlert className="size-3.5 shrink-0" aria-hidden />
                    {t('link.missing')}
                </p>
            )}
            {shownError && (
                <p id={`${id}-error`} className="text-[13px] text-danger">
                    {shownError}
                </p>
            )}
            {field.help && (
                <p id={`${id}-help`} className="text-[13px] text-muted">
                    {field.help}
                </p>
            )}
        </fieldset>
    );
}

type TargetProps = FieldInputProps & {
    link: LinkValue | null;
    emit: (parts: Partial<LinkValue>, newTarget: boolean, read?: Pick<LinkValue, '_label' | '_url'>) => void;
};

// RecordTarget picks the page: the collection first when the field may
// link to several, then the document, through the same search as a
// relation; and an optional anchor on it.
function RecordTarget(
    props: TargetProps & { title: string | undefined; onPicked: (ref: string, title: string | null) => void },
) {
    const { field, link, emit, disabled, error, title } = props;
    const paths = usePaths();
    const unreachable = useUnreachable();
    const id = `field-${field.name}`;
    const targets = field.targets ?? [];
    const [collection, setCollection] = useState(link?.collection || targets[0]?.name || '');
    const [initial, setInitial] = useState<RelationOption[]>([]);
    const [loading, setLoading] = useState(false);
    const target = targets.find((c) => c.name === collection);

    // The first documents of the chosen collection, so the list shows some
    // before anything is typed.
    useEffect(() => {
        if (!collection) {
            return;
        }
        const controller = new AbortController();
        setLoading(true);
        fetch(`${paths.root}/search?collection=${encodeURIComponent(collection)}&q=${localeQuery()}`, {
            headers: { Accept: 'application/json' },
            signal: controller.signal,
        })
            .then((r) => (r.ok ? r.json() : { results: [] }))
            .then((data: { results: RelationOption[] }) => {
                setInitial(data.results.map((r) => ({ id: r.id, title: r.title, url: r.url })));
                setLoading(false);
            })
            .catch(() => {});
        return () => controller.abort();
    }, [collection, paths.root]);

    const current = link?.collection === collection ? (link.id ?? '') : '';
    return (
        <div className="space-y-2">
            <div className="flex flex-wrap gap-2 sm:flex-nowrap">
                {targets.length > 1 && (
                    <>
                        <label htmlFor={`${id}-collection`} className="sr-only">
                            {t('link.collection', { label: field.label })}
                        </label>
                        <select
                            id={`${id}-collection`}
                            className={`${inputClass} sm:w-44 sm:shrink-0`}
                            value={collection}
                            disabled={disabled}
                            onChange={(e) => setCollection(e.target.value)}
                        >
                            {targets.map((c) => (
                                <option key={c.name} value={c.name}>
                                    {c.label}
                                </option>
                            ))}
                        </select>
                    </>
                )}
                <div className="min-w-0 flex-1">
                    <RecordPicker
                        id={id}
                        target={collection}
                        label={target?.singular ?? field.label}
                        value={current}
                        title={title}
                        initial={initial}
                        initialLoading={loading}
                        required={false}
                        disabled={disabled || !collection}
                        describedBy={describedBy(id, field.help, error)}
                        invalid={!!error}
                        onChange={(next, option) => {
                            if (!next) {
                                emit({ collection: undefined, id: undefined, fragment: undefined }, true);
                                return;
                            }
                            if (option) {
                                props.onPicked(`${collection}:${next}`, option.title);
                            }
                            emit({ collection, id: next }, true, {
                                _label: option?.title ?? undefined,
                                _url: option?.url ?? undefined,
                            });
                        }}
                        after={
                            current !== '' &&
                            (unreachable(`${collection}:${current}`) ? (
                                <CannotOpen />
                            ) : (
                                <InertiaLink
                                    href={`${paths.root}/collections/${collection}/${current}`}
                                    className="grid size-[34px] shrink-0 place-items-center rounded-md text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                                    aria-label={t('field.openRelated', { label: field.label.toLowerCase() })}
                                    title={t('common.open')}
                                >
                                    <ArrowUpRight className="size-4" aria-hidden />
                                </InertiaLink>
                            ))
                        }
                    />
                </div>
            </div>
            {current !== '' && (
                <div className="flex max-w-72 items-center rounded-md bg-surface shadow-xs ring-1 ring-line-field focus-within:ring-1 focus-within:ring-subtle key-focus-within:ring-2 key-focus-within:ring-accent">
                    <label htmlFor={`${id}-fragment`} className="sr-only">
                        {t('link.fragment')}
                    </label>
                    <span className="ps-2.5 font-mono text-[13px] text-subtle select-none" aria-hidden>
                        #
                    </span>
                    <input
                        id={`${id}-fragment`}
                        type="text"
                        className="block w-full border-0 bg-transparent py-1.5 pe-2.5 ps-1 font-mono text-[13px] text-fg placeholder:text-subtle focus:outline-none"
                        maxLength={200}
                        disabled={disabled}
                        placeholder={t('link.fragmentPlaceholder')}
                        value={link?.fragment ?? ''}
                        onChange={(e) => emit({ fragment: e.target.value.replace(/^#/, '').replace(/\s/g, '') }, false)}
                    />
                </div>
            )}
        </div>
    );
}

// safeURL mirrors richtext.SafeURL, the rule every link in Pannier follows:
// a web, mail or phone address, or a path or fragment on the same site.
export function safeURL(href: string): boolean {
    if ((href.startsWith('/') && !href.startsWith('//')) || href.startsWith('#')) {
        return true;
    }
    const scheme = /^([a-z][a-z0-9+.-]*):(.*)$/i.exec(href);
    if (!scheme) {
        return false;
    }
    const rest = scheme[2];
    switch (scheme[1].toLowerCase()) {
        case 'http':
        case 'https':
            return /^\/\/[^/?#\s]+/.test(rest);
        case 'mailto':
        case 'tel':
            return rest !== '' && !rest.startsWith('/');
    }
    return false;
}

// UrlTarget is the address: checked as it is typed, so the form does not
// save a javascript: link, and the reason is said under it.
function UrlTarget(props: TargetProps) {
    const { field, link, emit, disabled, error } = props;
    const id = `field-${field.name}`;
    const current = link?.url ?? '';
    const [touched, setTouched] = useState(false);
    const bad = current.trim() !== '' && !safeURL(current.trim());
    const report = props.onProblem;

    useEffect(() => {
        report?.(bad ? t('link.urlInvalid') : null);
        // Only a change of validity reports.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [bad]);

    return (
        <div className="space-y-1">
            <label htmlFor={id} className="sr-only">
                {t('link.urlOf', { label: field.label })}
            </label>
            <input
                id={id}
                type="text"
                inputMode="url"
                autoComplete="off"
                spellCheck={false}
                className={`${inputClass} font-mono text-[13px]`}
                maxLength={2048}
                disabled={disabled}
                placeholder={t('link.urlPlaceholder')}
                value={current}
                aria-required={field.required || undefined}
                aria-invalid={error || (bad && touched) ? true : undefined}
                aria-describedby={`${id}-urlhelp ${describedBy(id, field.help, error) ?? ''}`.trim()}
                onBlur={() => setTouched(true)}
                onChange={(e) => emit({ url: e.target.value }, true)}
            />
            <p id={`${id}-urlhelp`} className="text-[12px] text-subtle">
                {t('link.urlHelp')}
            </p>
        </div>
    );
}

// MediaTarget is the file: its name and type, and the library's picker,
// which can upload too.
function MediaTarget(props: Omit<TargetProps, 'onProblem'> & { onProblem: (p: string) => void }) {
    const { field, link, emit, disabled, error } = props;
    const { document } = usePage<{ document?: DocumentProps }>().props;
    const library = document?.library ?? null;
    const paths = usePaths();
    const id = `field-${field.name}`;
    const current = link?.id ?? '';
    const [picked, setPicked] = useState<Record<string, MediaItem>>({});
    const [open, setOpen] = useState(false);
    const item = picked[current] ?? document?.media?.[current];
    const canUpload = !disabled && !!library?.canUpload;

    function pick(next: MediaItem) {
        setPicked((p) => ({ ...p, [next.id]: next }));
        props.onProblem('');
        emit({ id: next.id }, true, { _url: next.url ?? undefined });
        setOpen(false);
    }

    const { upload, pending } = useUploader(
        (uploaded) => {
            if (accepts(field.accept, uploaded.mime_type)) {
                pick(uploaded);
            } else {
                props.onProblem(t('field.mediaWrongType', { label: field.label, type: typeLabel(uploaded.mime_type) }));
            }
        },
        { folderPath: field.uploadFolder },
    );

    return (
        <div
            id={id}
            tabIndex={-1}
            role="group"
            aria-label={t('link.fileOf', { label: field.label })}
            aria-describedby={describedBy(id, field.help, error)}
            className={`flex items-center gap-3 rounded-lg p-2 ring-1 ${error ? 'ring-danger' : 'ring-line-strong'}`}
        >
            {current !== '' && item ? (
                <MediaThumb item={item} className="size-10 shrink-0 rounded-md" />
            ) : (
                <span className="grid size-10 shrink-0 place-items-center rounded-md bg-hover text-subtle">
                    <FileText className="size-4" aria-hidden />
                </span>
            )}
            <div className="min-w-0 flex-1">
                <p className="truncate text-[13px]">
                    {current === '' ? (
                        <span className="text-subtle">{t('field.mediaNone')}</span>
                    ) : item ? (
                        <span className="font-medium">{item.filename}</span>
                    ) : (
                        <span className="text-muted">{t('field.mediaMissing', { id: current.slice(0, 8) })}</span>
                    )}
                </p>
                <div className="mt-1 flex flex-wrap items-center gap-1.5">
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
                    {current !== '' && item && (
                        <InertiaLink
                            href={`${paths.media}/${current}`}
                            className="h-7 rounded-md px-2 text-[13px] leading-7 font-medium text-muted hover:bg-hover hover:text-fg"
                        >
                            {t('field.mediaDetails')}
                        </InertiaLink>
                    )}
                    {current !== '' && !disabled && (
                        <button
                            type="button"
                            onClick={() => {
                                emit({ id: undefined }, true);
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
        </div>
    );
}

// kindLabel names a link kind on its segment.
function kindLabel(kind: LinkKind): string {
    switch (kind) {
        case 'record':
            return t('link.kind.record');
        case 'url':
            return t('link.kind.url');
    }
    return t('link.kind.media');
}

// asLink reads a field's value as a link, or null.
export function asLink(value: Value | undefined): LinkValue | null {
    if (value && typeof value === 'object' && !Array.isArray(value) && 'type' in value) {
        const type = (value as { type: unknown }).type;
        if (type === 'record' || type === 'url' || type === 'media') {
            return value as LinkValue;
        }
    }
    return null;
}

function clean(link: LinkValue): LinkValue {
    return Object.fromEntries(
        Object.entries(link).filter(([, v]) => v !== undefined && v !== '' && v !== false),
    ) as unknown as LinkValue;
}
