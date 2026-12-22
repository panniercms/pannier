import { Link } from '@inertiajs/react';
import {
    Check,
    ChevronDown,
    ClipboardPaste,
    Columns2,
    Copy,
    Globe,
    Languages,
    LockKeyhole,
    Sparkles,
    X,
} from 'lucide-react';
import { useId, useState, type ReactNode } from 'react';

import type { FillMode } from '@/lib/fill';
import { display, relatedTitles } from '@/lib/format';
import { formatList, t } from '@/lib/i18n';
import { visitView } from '@/lib/listView';
import { withLocale, type ContentLocales } from '@/lib/locales';
import type { DocumentLocale, FieldMeta, ListFilter, ListItem, Value } from '@/types';

import { Badge, Button, Dialog, Popover } from './ui';
import { optionLabel } from './MultiSelectInput';

// The admin's controls for content in several languages (ADR 0029): the
// editor's locale switcher and the marks and hints beside its fields, and
// the table's locale picker and "Missing in" filter. Each is drawn only
// when the site has more than one locale.

const triggerClass =
    'inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium text-muted ring-1 ring-line-field transition-colors hover:bg-hover hover:text-fg disabled:cursor-not-allowed disabled:opacity-60';
// The editor's switcher sits among the header's actions (Details, More
// actions), so it looks like them: a quiet button with no edge.
const headerTriggerClass =
    'inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-[13px] text-muted transition-colors hover:bg-hover hover:text-fg disabled:cursor-not-allowed disabled:opacity-60';

// LocaleState says what a locale lacks, as a badge: missing (no values),
// or out of date (the default locale changed since it was last edited).
function LocaleState({
    state,
    defaultLabel,
    fields,
}: {
    state: DocumentLocale['locales'][string] | undefined;
    defaultLabel: string;
    fields: string;
}) {
    if (!state) {
        return null;
    }
    if (state.missing) {
        return <Badge>{t('locale.missing')}</Badge>;
    }
    if (state.outdated.length > 0) {
        return (
            <span title={t('locale.outdatedFields', { locale: defaultLabel, fields })} className="inline-flex">
                <Badge tone="warning">{t('locale.outdated')}</Badge>
            </span>
        );
    }
    return null;
}

// LocaleSwitcher sits among the actions in the editor's header, and in
// the media library's file dialog (ADR 0055, section 6).
// It lists the locales with what each lacks, opens the record in another
// (the address changes, so the editor's unsaved-changes guard applies),
// and turns compare on and off where there is compare (onCompare).
export function LocaleSwitcher({
    locales,
    doc,
    compare,
    onCompare,
    fieldLabel,
    disabled,
    onFill,
    onTranslate,
}: {
    locales: ContentLocales;
    doc?: DocumentLocale;
    compare?: string | null;
    // Without it, the list offers no compare.
    onCompare?: (code: string | null) => void;
    fieldLabel?: (name: string) => string;
    // Why there is nothing to switch, such as a record not created yet.
    disabled?: string;
    // Opens the dialog that fills this locale from another (FillDialog),
    // where the editor may change this locale now.
    onFill?: () => void;
    // Translates the default locale into this one with AI (ADR 0053):
    // "Translate from English", where AI is on for the editor.
    onTranslate?: () => void;
}) {
    const current = doc?.current ?? locales.defaultCode;
    const currentState = doc?.locales[current];
    const defaultLabel = locales.label(locales.defaultCode);
    const fieldsOf = (code: string) =>
        formatList((doc?.locales[code]?.outdated ?? []).map((name) => (fieldLabel ? fieldLabel(name) : name)));
    const label = (
        <>
            <Languages className="size-3.5" aria-hidden />
            <span className="max-w-32 truncate">{locales.label(current)}</span>
            {currentState && !currentState.missing && currentState.outdated.length > 0 && (
                <span className="size-1.5 rounded-full bg-warning" aria-hidden />
            )}
        </>
    );
    if (disabled || !doc) {
        return (
            <span
                className={`${headerTriggerClass} cursor-default hover:bg-transparent hover:text-muted`}
                title={disabled}
            >
                {label}
            </span>
        );
    }
    return (
        <Popover
            label={t('locale.switcher')}
            className="w-72 p-1"
            trigger={(props) => (
                <button
                    type="button"
                    {...props}
                    className={headerTriggerClass}
                    title={t('locale.switcherHint', { locale: locales.label(current) })}
                >
                    {label}
                    <ChevronDown className="size-3.5 text-subtle" aria-hidden />
                </button>
            )}
        >
            {(close) => (
                <>
                    <p className="px-2 pt-1 pb-1.5 text-[11px] font-medium text-subtle">{t('locale.switcher')}</p>
                    <ul role="list">
                        {locales.locales.map((l) => {
                            const on = l.code === current;
                            return (
                                <li key={l.code}>
                                    <Link
                                        href={withLocale(l.code, locales.defaultCode)}
                                        preserveScroll
                                        aria-current={on ? 'true' : undefined}
                                        lang={l.code}
                                        onClick={close}
                                        className="flex h-8 items-center gap-2 rounded-md px-2 text-[13px] hover:bg-hover focus:bg-hover focus:outline-none"
                                    >
                                        <Check
                                            className={`size-4 shrink-0 ${on ? 'text-accent' : 'invisible'}`}
                                            aria-hidden
                                        />
                                        <span className="min-w-0 flex-1 truncate">{l.label}</span>
                                        {l.default && (
                                            <span className="text-[11px] text-subtle">{t('locale.default')}</span>
                                        )}
                                        <LocaleState
                                            state={doc.locales[l.code]}
                                            defaultLabel={defaultLabel}
                                            fields={fieldsOf(l.code)}
                                        />
                                    </Link>
                                </li>
                            );
                        })}
                    </ul>
                    {onCompare && <div role="separator" className="my-1 h-px bg-line" />}
                    {onCompare && (
                        <p className="px-2 pt-1 pb-1.5 text-[11px] font-medium text-subtle">
                            {t('locale.compareWith')}
                        </p>
                    )}
                    {onCompare &&
                        locales.locales
                            .filter((l) => l.code !== current)
                            .map((l) => (
                                <button
                                    key={l.code}
                                    type="button"
                                    aria-pressed={compare === l.code}
                                    onClick={() => {
                                        onCompare(compare === l.code ? null : l.code);
                                        close();
                                    }}
                                    className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none"
                                >
                                    <Columns2
                                        className={`size-4 shrink-0 ${compare === l.code ? 'text-accent' : 'text-subtle'}`}
                                        aria-hidden
                                    />
                                    <span className="min-w-0 flex-1 truncate">{l.label}</span>
                                    {compare === l.code && <Check className="size-3.5 text-accent" aria-hidden />}
                                </button>
                            ))}
                    {onFill && (
                        <>
                            <div role="separator" className="my-1 h-px bg-line" />
                            <button
                                type="button"
                                onClick={() => {
                                    close();
                                    onFill();
                                }}
                                className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none"
                            >
                                <ClipboardPaste className="size-4 shrink-0 text-subtle" aria-hidden />
                                <span className="min-w-0 flex-1 truncate">{t('locale.fillAction')}</span>
                            </button>
                        </>
                    )}
                    {onTranslate && (
                        <>
                            {!onFill && <div role="separator" className="my-1 h-px bg-line" />}
                            <button
                                type="button"
                                onClick={() => {
                                    close();
                                    onTranslate();
                                }}
                                className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none"
                            >
                                <Sparkles className="size-4 shrink-0 text-subtle" aria-hidden />
                                <span className="min-w-0 flex-1 truncate">
                                    {t('ai.translate.action', { locale: defaultLabel })}
                                </span>
                            </button>
                        </>
                    )}
                </>
            )}
        </Popover>
    );
}

// FillSource is a locale a translation may be filled from, with how many
// fields filling from it would set, at most.
export interface FillSource {
    code: string;
    label: string;
    count: number;
}

// FillDialog fills the form of the locale on view from another locale
// (lib/fill.ts): the editor picks the locale, and, where fields here have
// values of their own, whether to fill only the empty ones or replace
// them all. It changes the form only; the editor reviews and saves.
export function FillDialog({
    current,
    sources,
    initial,
    plan,
    fieldLabel,
    onFill,
    onClose,
}: {
    // The label of the locale on view.
    current: string;
    sources: FillSource[];
    initial: string;
    // What filling from a locale would do, replacing all.
    plan: (code: string) => { filled: string[]; conflicts: string[] };
    fieldLabel: (name: string) => string;
    onFill: (code: string, mode: FillMode) => void;
    onClose: () => void;
}) {
    const id = useId();
    const [source, setSource] = useState(initial);
    const [mode, setMode] = useState<FillMode>('empty');
    const heading = t('locale.fillTitle', { locale: current });
    const chosen = sources.find((s) => s.code === source);
    const { filled, conflicts } = plan(source);
    const count = mode === 'all' ? filled.length : filled.length - conflicts.length;
    const from = chosen?.label ?? source;
    return (
        <Dialog open onClose={onClose} title={heading} className="max-w-lg">
            <form
                onSubmit={(e) => {
                    e.preventDefault();
                    if (count > 0) {
                        onFill(source, mode);
                    }
                }}
            >
                <div className="space-y-4 p-5">
                    <div className="space-y-1.5">
                        <h2 className="text-[15px] font-semibold">{heading}</h2>
                        <p className="text-[13px] text-muted">{t('locale.fillBody')}</p>
                    </div>
                    <fieldset className="space-y-1.5">
                        <legend className="mb-1.5 text-[13px] font-medium">{t('locale.fillFrom')}</legend>
                        {sources.map((s) => (
                            <label
                                key={s.code}
                                className={`flex items-center gap-2 text-[13px] ${s.count === 0 ? 'text-subtle' : ''}`}
                            >
                                <input
                                    type="radio"
                                    name={`${id}-source`}
                                    checked={source === s.code}
                                    disabled={s.count === 0}
                                    onChange={() => setSource(s.code)}
                                    aria-describedby={`${id}-${s.code}-count`}
                                    className="size-4 accent-[var(--accent)]"
                                />
                                <span lang={s.code}>{s.label}</span>
                                <span id={`${id}-${s.code}-count`} className="text-[12px] text-subtle">
                                    {s.count === 0
                                        ? t('locale.fillNothing')
                                        : t('locale.fillCount', { count: s.count })}
                                </span>
                            </label>
                        ))}
                    </fieldset>
                    {conflicts.length > 0 && (
                        <fieldset className="space-y-1.5">
                            <legend className="mb-1.5 text-[13px]">
                                <span className="font-medium">
                                    {t('locale.fillConflicts', { count: conflicts.length, locale: current })}
                                </span>{' '}
                                <span className="text-muted">{formatList(conflicts.map(fieldLabel))}</span>
                            </legend>
                            <label className="flex items-center gap-2 text-[13px]">
                                <input
                                    type="radio"
                                    name={`${id}-mode`}
                                    checked={mode === 'empty'}
                                    onChange={() => setMode('empty')}
                                    className="size-4 accent-[var(--accent)]"
                                />
                                {t('locale.fillEmpty')}
                            </label>
                            <label className="flex items-center gap-2 text-[13px]">
                                <input
                                    type="radio"
                                    name={`${id}-mode`}
                                    checked={mode === 'all'}
                                    onChange={() => setMode('all')}
                                    className="size-4 accent-[var(--accent)]"
                                />
                                {t('locale.fillReplace', { locale: from })}
                            </label>
                        </fieldset>
                    )}
                    <p className="text-[13px] text-muted" aria-live="polite">
                        {count > 0
                            ? t('locale.fillWill', { count, locale: from })
                            : t('locale.fillNone', { locale: current })}
                    </p>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" type="button" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={count === 0}>
                        {t('locale.fillConfirm')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// CompareChip says which locale compare shows, with a way to stop.
export function CompareChip({ label, onStop }: { label: string; onStop: () => void }) {
    return (
        <span className="inline-flex h-7 items-center gap-1 rounded-md bg-accent-soft ps-2 text-[12px] font-medium text-accent-text">
            <Columns2 className="size-3.5" aria-hidden />
            <span className="max-w-40 truncate">{t('locale.comparing', { locale: label })}</span>
            <button
                type="button"
                onClick={onStop}
                aria-label={t('locale.stopComparing')}
                title={t('locale.stopComparing')}
                className="grid h-7 w-6 place-items-center rounded-e-md hover:bg-accent/10"
            >
                <X className="size-3.5" aria-hidden />
            </button>
        </span>
    );
}

// SharedMark follows the label of a field that is not localized: it is
// the same in every language. Where the user may not edit the default
// locale, it is read-only, and the mark says why.
export function SharedMark({ locked }: { locked?: string }) {
    const Icon = locked ? LockKeyhole : Globe;
    return (
        <span
            className="ms-1 inline-flex items-center gap-0.5 self-center text-[11px] leading-none font-normal text-subtle"
            title={locked ? t('locale.sharedLocked', { reason: locked }) : t('locale.sharedHint')}
        >
            <Icon className="size-3" aria-hidden />
            {t('locale.shared')}
        </span>
    );
}

// summary is one line of a value for a hint or compare: plain text, a
// rich text document's text, a list's items by their first text, or the
// records a relation points at by their titles (titles, by ID).
export function summary(field: FieldMeta, value: Value | undefined, titles?: Record<string, Value>): string {
    if (field.kind === 'relation' || field.kind === 'relations') {
        // A locale's own empty list is a value: none, not untranslated.
        if (Array.isArray(value) && value.length === 0) {
            return t('field.none');
        }
        return relatedTitles(value, titles);
    }
    if (field.kind === 'multiselect' && Array.isArray(value)) {
        const chosen = value.filter((v): v is string => typeof v === 'string');
        return chosen.length === 0 ? t('field.none') : formatList(chosen.map((o) => optionLabel(field, o)));
    }
    if (Array.isArray(value) && (field.kind === 'group' || field.kind === 'blocks')) {
        const items = value as ListItem[];
        const names = items.map((item) => {
            const first = Object.entries(item).find(
                ([k, v]) => !k.startsWith('_') && typeof v === 'string' && v.trim() !== '',
            );
            return (first?.[1] as string | undefined) ?? '';
        });
        const shown = names.filter(Boolean).slice(0, 3).join(' · ');
        return shown
            ? t('locale.items', { count: items.length, items: shown })
            : t('items.count', { count: items.length });
    }
    return display(value ?? null);
}

// FallbackHint goes under an untranslated input: the value it shows in
// its place, greyed, from the locale it falls back to, with a button that
// copies it in to translate from. Lists are copied with their items'
// keys, so compare lines the items up.
export function FallbackHint({
    field,
    value,
    from,
    onCopy,
    disabled,
    compact = false,
    titles,
}: {
    field: FieldMeta;
    value: Value;
    // The label of the locale the value comes from.
    from: string;
    onCopy: () => void;
    disabled: boolean;
    // Only where the value comes from, for an input that shows it already.
    compact?: boolean;
    // The titles of related records, by ID, for a relation field.
    titles?: Record<string, Value>;
}) {
    return (
        <div className="mt-1.5 flex items-start gap-2 text-[12px]">
            <p className="line-clamp-2 min-w-0 flex-1 text-subtle">
                {compact ? (
                    t('locale.fromOnly', { locale: from })
                ) : (
                    <>
                        <span className="font-medium">{t('locale.from', { locale: from })}</span>{' '}
                        <span className="italic">{summary(field, value, titles)}</span>
                    </>
                )}
            </p>
            {!disabled && (
                <button
                    type="button"
                    onClick={onCopy}
                    className="inline-flex h-6 shrink-0 items-center gap-1 rounded px-1.5 font-medium text-muted hover:bg-hover hover:text-fg"
                >
                    <Copy className="size-3" aria-hidden />
                    {t('locale.copyFrom', { locale: from })}
                </button>
            )}
        </div>
    );
}

// DefaultHint shows, under a site string (ADR 0040) that has no value in
// the locale nor in those it falls back to, the default from the code that
// the site shows instead, with a button that copies it in to edit.
export function DefaultHint({ value, onCopy, disabled }: { value: string; onCopy: () => void; disabled: boolean }) {
    return (
        <div className="mt-1.5 flex items-start gap-2 text-[12px]">
            <p className="line-clamp-2 min-w-0 flex-1 text-subtle">
                <span className="font-medium">{t('locale.fromDefault')}</span> <span className="italic">{value}</span>
            </p>
            {!disabled && (
                <button
                    type="button"
                    onClick={onCopy}
                    className="inline-flex h-6 shrink-0 items-center gap-1 rounded px-1.5 font-medium text-muted hover:bg-hover hover:text-fg"
                >
                    <Copy className="size-3" aria-hidden />
                    {t('locale.copyDefault')}
                </button>
            )}
        </div>
    );
}

// CompareValue shows, read-only under a localized field, its value in the
// locale compare shows.
export function CompareValue({
    field,
    value,
    label,
    code,
    titles,
}: {
    field: FieldMeta;
    value: Value | undefined;
    label: string;
    code: string;
    // The titles of related records, by ID, for a relation field.
    titles?: Record<string, Value>;
}) {
    const text = value === null || value === undefined ? '' : summary(field, value, titles);
    return (
        <div className="mt-2 rounded-md bg-raised px-2.5 py-1.5 text-[12px]">
            <span className="flex items-center gap-1 font-medium text-subtle">
                <Columns2 className="size-3" aria-hidden />
                {label}
            </span>
            {text ? (
                <p lang={code} className="line-clamp-6 whitespace-pre-line text-fg">
                    {text}
                </p>
            ) : field.readDefault !== undefined ? (
                // A site string (ADR 0040) not written there: the site shows
                // its default from the code.
                <p className="line-clamp-6 whitespace-pre-line text-subtle">
                    <span className="italic">{t('locale.compareDefault')}</span> {field.readDefault}
                </p>
            ) : (
                <p className="text-subtle italic">{t('locale.notTranslated')}</p>
            )}
        </div>
    );
}

// --- The table -------------------------------------------------------------

// TableLocales are the table's locale picker, which changes the locale
// whose values the rows show, and its "Missing in" filter
// (filter[_locales][none]=el).
export function TableLocales({ locales, filters }: { locales: ContentLocales; filters: ListFilter[] }) {
    const missing = filters.find((f) => f.path === '_locales' && f.op === 'none')?.values[0] ?? '';
    const others = locales.locales.filter((l) => !l.default);
    return (
        <>
            <Popover
                label={t('locale.tableLocale')}
                className="w-60 p-1"
                trigger={(props) => (
                    <button
                        type="button"
                        {...props}
                        className={triggerClass}
                        title={t('locale.tableLocaleHint', { locale: locales.label(locales.current) })}
                    >
                        <Languages className="size-3.5" aria-hidden />
                        <span className="max-w-32 truncate">{locales.label(locales.current)}</span>
                        <ChevronDown className="size-3.5 text-subtle" aria-hidden />
                    </button>
                )}
            >
                {(close) => (
                    <PickList
                        heading={t('locale.tableLocale')}
                        options={locales.locales.map((l) => ({ code: l.code, label: l.label }))}
                        chosen={locales.current}
                        onPick={(code) => {
                            close();
                            visitView((p) => p.set('locale', code === locales.defaultCode ? '' : code));
                        }}
                    />
                )}
            </Popover>
            <Popover
                label={t('locale.missingFilter')}
                className="w-60 p-1"
                trigger={(props) => (
                    <button
                        type="button"
                        {...props}
                        className={
                            missing
                                ? 'inline-flex h-7 max-w-72 items-center gap-1 rounded-md bg-hover px-2 text-[12px] font-medium text-fg ring-1 ring-line'
                                : triggerClass
                        }
                    >
                        <span className="truncate">
                            {missing
                                ? t('locale.missingIn', { locale: locales.label(missing) })
                                : t('locale.missingFilter')}
                        </span>
                        <ChevronDown className="size-3.5 shrink-0 text-subtle" aria-hidden />
                    </button>
                )}
            >
                {(close) => (
                    <PickList
                        heading={t('locale.missingFilter')}
                        options={[
                            { code: '', label: t('locale.missingAny') },
                            ...others.map((l) => ({ code: l.code, label: l.label })),
                        ]}
                        chosen={missing}
                        onPick={(code) => {
                            close();
                            visitView((p) => {
                                for (const k of Array.from(p.keys())) {
                                    if (k.startsWith('filter[_locales]')) {
                                        p.delete(k);
                                    }
                                }
                                if (code) {
                                    p.set('filter[_locales][none]', code);
                                }
                            });
                        }}
                    />
                )}
            </Popover>
        </>
    );
}

function PickList({
    heading,
    options,
    chosen,
    onPick,
}: {
    heading: string;
    options: { code: string; label: ReactNode }[];
    chosen: string;
    onPick: (code: string) => void;
}) {
    return (
        <div role="group" aria-label={heading}>
            <p className="px-2 pt-1 pb-1.5 text-[11px] font-medium text-subtle">{heading}</p>
            {options.map((o) => (
                <button
                    key={o.code || 'none'}
                    type="button"
                    aria-pressed={o.code === chosen}
                    lang={o.code || undefined}
                    onClick={() => onPick(o.code)}
                    className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none"
                >
                    <Check
                        className={`size-4 shrink-0 ${o.code === chosen ? 'text-accent' : 'invisible'}`}
                        aria-hidden
                    />
                    <span className="min-w-0 flex-1 truncate">{o.label}</span>
                </button>
            ))}
        </div>
    );
}
