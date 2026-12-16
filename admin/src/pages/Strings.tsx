import { Head, Link, router, usePage } from '@inertiajs/react';
import { Check, Download, FileUp, Lock, RotateCcw, Search, SearchX, TriangleAlert, Upload } from 'lucide-react';
import { useId, useMemo, useRef, useState } from 'react';

import Studio from '@/components/Studio';
import { useToast } from '@/components/Toasts';
import { formatDate, timeAgo } from '@/lib/format';
import { formatList, formatNumber, t } from '@/lib/i18n';
import { useHotkey } from '@/lib/keys';
import { usePaths } from '@/lib/paths';
import { placeholderProblems } from '@/lib/placeholders';
import { xsrfToken } from '@/lib/media';
import type { SharedProps } from '@/types';

import {
    Badge,
    Button,
    buttonClass,
    cardClass,
    compactSelectClass,
    ConfirmDialog,
    Dialog,
    EmptyState,
    inputClass,
    Page,
    searchInputClass,
} from '@/components/ui';

// Strings is the string translation screen (ADR 0046): the site strings
// (ADR 0040) as a table, one row per string, with its source and its text
// in the language chosen, edited in place. One Save writes every changed
// cell as one save of the strings record, so it is one version in History
// and Activity. Files of one language go out and come in as JSON.

type Status = 'missing' | 'translated' | 'changed';
type Filter = 'all' | Status;

interface StringRow {
    name: string;
    label: string;
    help: string;
    section: string;
    long: boolean;
    maxLength: number;
    default: string;
    // The text a translation is made from: the default language's text,
    // or the default from Go (sourceIsDefault).
    source: string;
    sourceIsDefault: boolean;
    // What is written in the language shown, '' for nothing.
    text: string;
    status: Status;
    locked?: boolean;
    lockedReason?: string;
}

interface Progress {
    translated: number;
    changed: number;
    total: number;
}

interface LanguageRow extends Progress {
    code: string;
    label: string;
    default: boolean;
    dir: 'ltr' | 'rtl';
    canEdit: boolean;
    reason: string;
}

interface HistoryEntry {
    number: number;
    op: string;
    actor: string;
    createdAt: string;
    href: string;
    changes: { locale: string; label: string; count: number }[];
}

interface Named {
    name: string;
    label: string;
}

interface ImportPlan {
    changes: (Named & { section: string; from: string; to: string; missing: string[]; unknown: string[] })[];
    unchanged: Named[];
    empty: Named[];
    locked: Named[];
    tooLong: (Named & { length: number; max: number })[];
    unknown: string[];
    invalid: string[];
}

interface Props {
    collection: { name: string; label: string };
    id: string | null;
    version: number;
    locale: string;
    source: { code: string; label: string; dir: 'ltr' | 'rtl' };
    locales: LanguageRow[];
    progress: Progress;
    strings: StringRow[];
    can: { edit: boolean; reason: string };
    history: HistoryEntry[];
    limit: number;
}

// statusOf is a row's state with the editor's changes: a filter still
// uses the saved state, so a row does not vanish while it is typed in.
function statusOf(row: StringRow, value: string, confirmed: boolean): Status {
    if (value === '') {
        return 'missing';
    }
    if (value !== row.text || confirmed) {
        return 'translated';
    }
    return row.status;
}

export default function Strings(props: Props) {
    const { collection, locale, source, locales, strings, can, history, progress } = props;
    const { pannier, errors } = usePage<SharedProps>().props;
    const paths = usePaths();
    const toast = useToast();
    const [edits, setEdits] = useState<Record<string, string>>({});
    const [confirmed, setConfirmed] = useState<string[]>([]);
    const [search, setSearch] = useState('');
    const [filter, setFilter] = useState<Filter>('all');
    const [busy, setBusy] = useState(false);
    const [switchTo, setSwitchTo] = useState<string | null>(null);
    const [importing, setImporting] = useState<{
        file: string;
        name: string;
        plan: ImportPlan;
        version: number;
    } | null>(null);
    const fileInput = useRef<HTMLInputElement>(null);
    const ids = useId();

    const target = locales.find((l) => l.code === locale);
    // The default language, or a site without locales: the source is the
    // default from Go.
    const inSource = !target || target.default;
    const languageLabel = target?.label ?? '';
    const lang = locale || pannier.content.code;
    const dir = target?.dir ?? pannier.content.dir;
    const editable = can.edit;
    const changedNames = Object.keys(edits);
    const dirty = changedNames.length + confirmed.length;

    const valueOf = (row: StringRow) => edits[row.name] ?? row.text;
    function edit(row: StringRow, value: string) {
        setEdits((now) => {
            const next = { ...now };
            if (value === row.text) {
                delete next[row.name];
            } else {
                next[row.name] = value;
            }
            return next;
        });
    }
    function undo(row: StringRow) {
        edit(row, row.text);
        setConfirmed((now) => now.filter((n) => n !== row.name));
    }

    // The rows the search and filter leave, in their sections.
    const counts = useMemo(() => {
        const out: Record<Filter, number> = { all: strings.length, missing: 0, translated: 0, changed: 0 };
        for (const row of strings) {
            out[row.status]++;
        }
        return out;
    }, [strings]);
    const q = search.trim().toLocaleLowerCase();
    const shown = strings.filter(
        (row) =>
            (filter === 'all' || row.status === filter) &&
            (q === '' ||
                [row.name, row.label, row.source, valueOf(row)].some((s) => s.toLocaleLowerCase().includes(q))),
    );
    const anySection = strings.some((row) => row.section !== '');
    const sections: { title: string; rows: StringRow[] }[] = [];
    for (const row of shown) {
        const last = sections.find((s) => s.title === row.section);
        if (last) {
            last.rows.push(row);
        } else {
            sections.push({ title: row.section, rows: [row] });
        }
    }

    function save() {
        if (!editable || dirty === 0 || busy) {
            return;
        }
        router.put(
            paths.strings,
            { locale, _version: props.version, values: edits, confirm: confirmed },
            {
                preserveScroll: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: (page) => {
                    if (!(page.props as unknown as SharedProps).flash?.error) {
                        setEdits({});
                        setConfirmed([]);
                    }
                },
                onError: (errs) => {
                    const general = errs.file ?? Object.values(errs).find(Boolean);
                    if (general && !strings.some((row) => errs[row.name])) {
                        toast(general, 'error');
                    } else {
                        toast(t('strings.cellsNeedAttention', { count: Object.keys(errs).length }), 'error');
                    }
                },
            },
        );
    }
    useHotkey('s', () => save(), editable);

    function discard() {
        setEdits({});
        setConfirmed([]);
    }

    function openLanguage(code: string) {
        router.get(paths.strings, code ? { locale: code } : {});
    }
    function chooseLanguage(code: string) {
        if (dirty > 0) {
            setSwitchTo(code);
        } else {
            openLanguage(code);
        }
    }

    async function readImport(file: File) {
        if (file.size > props.limit) {
            toast(t('strings.importTooLarge'), 'error');
            return;
        }
        const text = await file.text();
        setBusy(true);
        try {
            const res = await fetch(`${paths.strings}/import/preview`, {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-XSRF-TOKEN': xsrfToken(),
                },
                body: JSON.stringify({ locale, file: text }),
            });
            const data = (await res.json().catch(() => ({}))) as {
                message?: string;
                plan?: ImportPlan;
                version?: number;
            };
            if (!res.ok || !data.plan) {
                toast(data.message || t('strings.importFailed'), 'error');
                return;
            }
            setImporting({ file: text, name: file.name, plan: data.plan, version: data.version ?? props.version });
        } catch {
            toast(t('strings.importFailed'), 'error');
        } finally {
            setBusy(false);
        }
    }

    function applyImport() {
        if (!importing) {
            return;
        }
        router.post(
            `${paths.strings}/import`,
            { locale, file: importing.file, _version: importing.version },
            {
                preserveScroll: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: () => setImporting(null),
                onError: (errs) => toast(Object.values(errs)[0] ?? t('strings.importFailed'), 'error'),
            },
        );
    }

    const exportHref = `${paths.strings}/export${locale ? `?locale=${encodeURIComponent(locale)}` : ''}`;
    const sourceHeading = inSource ? t('strings.sourceDefault') : source.label;
    const targetHeading = locales.length > 0 ? languageLabel : t('strings.text');

    const filters: { value: Filter; label: string }[] = [
        { value: 'all', label: t('strings.filter.all') },
        { value: 'missing', label: inSource ? t('strings.filter.notWritten') : t('strings.filter.missing') },
        { value: 'translated', label: inSource ? t('strings.filter.written') : t('strings.filter.translated') },
        { value: 'changed', label: t('strings.filter.changed') },
    ];

    const saveBar = editable ? (
        <div
            className={`flex min-h-14 flex-wrap items-center justify-end gap-x-3 gap-y-1.5 rounded-xl bg-surface px-3 py-2 transition-shadow sm:h-14 sm:flex-nowrap sm:px-4 sm:py-0 ${
                dirty > 0 ? 'shadow-pop ring-1 ring-accent' : 'shadow-card'
            }`}
        >
            <p
                id="strings-save-state"
                className="flex min-w-0 flex-1 basis-full items-center gap-2 text-[13px] text-muted sm:basis-auto"
                aria-live="polite"
            >
                {dirty > 0 ? (
                    <>
                        <span className="size-2 shrink-0 rounded-full bg-accent" aria-hidden />
                        <span className="font-medium text-fg">
                            {languageLabel
                                ? t('strings.unsavedIn', { count: dirty, language: languageLabel })
                                : t('strings.unsaved', { count: dirty })}
                        </span>
                    </>
                ) : (
                    <>
                        <span className="size-2 shrink-0 rounded-full bg-success" aria-hidden />
                        <span className="sm:truncate">
                            {history[0]
                                ? t('strings.savedBy', {
                                      version: history[0].number,
                                      actor: history[0].actor,
                                      ago: timeAgo(history[0].createdAt),
                                  })
                                : t('strings.nothingSaved')}
                        </span>
                    </>
                )}
            </p>
            {dirty > 0 && (
                <Button tone="secondary" onClick={discard} disabled={busy}>
                    {t('strings.discard')}
                </Button>
            )}
            <Button onClick={save} disabled={busy || dirty === 0} aria-describedby="strings-save-state">
                {t('strings.save')}
            </Button>
        </div>
    ) : undefined;

    return (
        <Page
            width="wide"
            title={collection.label}
            count={t(inSource ? 'strings.progress' : 'strings.progressTranslated', {
                done: formatNumber(progress.translated),
                total: formatNumber(progress.total),
            })}
            description={t('strings.intro')}
            footer={saveBar}
            actions={
                <>
                    <a href={exportHref} download className={buttonClass('secondary')}>
                        <Download className="size-4" aria-hidden />
                        {t('strings.export')}
                    </a>
                    {editable && (
                        <>
                            <Button
                                tone="secondary"
                                onClick={() => fileInput.current?.click()}
                                disabled={busy || dirty > 0}
                                title={dirty > 0 ? t('strings.importSaveFirst') : undefined}
                            >
                                <Upload className="size-4" aria-hidden />
                                {t('strings.import')}
                            </Button>
                            <input
                                ref={fileInput}
                                type="file"
                                accept="application/json,.json"
                                className="sr-only"
                                tabIndex={-1}
                                aria-hidden
                                onChange={(e) => {
                                    const f = e.target.files?.[0];
                                    e.target.value = '';
                                    if (f) {
                                        void readImport(f);
                                    }
                                }}
                            />
                        </>
                    )}
                </>
            }
        >
            <Head title={t('app.pageTitle', { title: collection.label, site: pannier.name })} />
            <div className="space-y-4">
                <section aria-label={t('strings.toolbar')} className={`${cardClass} space-y-2 px-3 py-2.5`}>
                    <div className="flex flex-wrap items-center gap-2">
                        {locales.length > 0 && (
                            <div className="flex items-center gap-2 text-[13px] text-muted">
                                <label htmlFor={`${ids}-language`}>{t('strings.language')}</label>
                                <select
                                    id={`${ids}-language`}
                                    value={locale}
                                    onChange={(e) => chooseLanguage(e.target.value)}
                                    className={compactSelectClass}
                                >
                                    {locales.map((l) => (
                                        <option key={l.code} value={l.code}>
                                            {t('strings.languageOption', {
                                                language: l.label,
                                                done: formatNumber(l.translated),
                                                total: formatNumber(l.total),
                                            })}
                                        </option>
                                    ))}
                                </select>
                            </div>
                        )}
                        <div className="relative min-w-48 flex-1">
                            <Search
                                className="pointer-events-none absolute top-1/2 start-2.5 size-4 -translate-y-1/2 text-subtle"
                                aria-hidden
                            />
                            <input
                                type="search"
                                aria-label={t('strings.search')}
                                placeholder={t('strings.searchPlaceholder')}
                                value={search}
                                onChange={(e) => setSearch(e.target.value)}
                                className={`${searchInputClass} h-8 pe-3 ps-8 text-[14px]`}
                            />
                        </div>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <div
                            role="group"
                            aria-label={t('strings.filterLabel')}
                            className="inline-flex flex-wrap rounded-md bg-raised p-0.5 ring-1 ring-line"
                        >
                            {filters.map((f) => (
                                <button
                                    key={f.value}
                                    type="button"
                                    aria-pressed={filter === f.value}
                                    onClick={() => setFilter(f.value)}
                                    className={`rounded px-3 py-1 text-[13px] transition-colors key-visible:outline-2 key-visible:outline-accent ${
                                        filter === f.value
                                            ? 'bg-surface font-medium text-fg shadow-xs ring-1 ring-line-field'
                                            : 'text-muted hover:text-fg'
                                    }`}
                                >
                                    {f.label}{' '}
                                    <span className="text-subtle tabular-nums">{formatNumber(counts[f.value])}</span>
                                </button>
                            ))}
                        </div>
                        {locales.length > 1 && (
                            <ul aria-label={t('strings.progressLabel')} className="flex flex-wrap gap-x-4 gap-y-1">
                                {locales.map((l) => (
                                    <li key={l.code} className="flex items-center gap-2 text-[12px] text-muted">
                                        <span className={l.code === locale ? 'font-medium text-fg' : ''}>
                                            {t('strings.languageProgress', {
                                                language: l.label,
                                                done: formatNumber(l.translated),
                                                total: formatNumber(l.total),
                                            })}
                                        </span>
                                        <span aria-hidden className="h-1 w-12 overflow-hidden rounded-full bg-hover">
                                            <span
                                                className="block h-full rounded-full bg-accent"
                                                style={{ width: `${l.total ? (100 * l.translated) / l.total : 0}%` }}
                                            />
                                        </span>
                                        {l.changed > 0 && (
                                            <span className="text-warning">
                                                {t('strings.changedCount', { count: l.changed })}
                                            </span>
                                        )}
                                    </li>
                                ))}
                            </ul>
                        )}
                    </div>
                </section>

                {!editable && (
                    <p
                        role="note"
                        className="flex items-center gap-2 rounded-xl bg-raised px-4 py-3 text-[13px] text-muted"
                    >
                        <Lock className="size-4 shrink-0" aria-hidden />
                        {can.reason || t('strings.readOnly')}
                    </p>
                )}

                <p className="sr-only" aria-live="polite">
                    {t('strings.showing', { shown: shown.length, total: strings.length })}
                </p>

                <section className={`${cardClass} overflow-x-auto`}>
                    {shown.length === 0 ? (
                        <EmptyState icon={SearchX} title={t('strings.noMatch')}>
                            {t('strings.noMatchHint')}
                        </EmptyState>
                    ) : (
                        <table className="w-full min-w-[44rem] table-fixed border-collapse text-[13px]">
                            <caption className="sr-only">
                                {languageLabel
                                    ? t('strings.caption', { language: languageLabel })
                                    : t('strings.captionPlain')}
                            </caption>
                            <colgroup>
                                <col className="w-[30%]" />
                                <col className="w-[32%]" />
                                <col className="w-[38%]" />
                            </colgroup>
                            <thead>
                                <tr className="border-b border-line text-start text-[12px] text-muted">
                                    <th scope="col" className="px-4 py-2.5 text-start font-medium">
                                        {t('strings.column.string')}
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 text-start font-medium">
                                        {sourceHeading}
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 text-start font-medium">
                                        {targetHeading}
                                    </th>
                                </tr>
                            </thead>
                            {sections.map((s) => (
                                <tbody key={s.title} className="divide-y divide-line/60">
                                    {anySection && (
                                        <tr className="bg-raised">
                                            <th
                                                scope="colgroup"
                                                colSpan={3}
                                                className="px-4 py-2 text-start text-[12px] font-semibold text-fg"
                                            >
                                                {s.title || t('strings.sectionGeneral')}
                                            </th>
                                        </tr>
                                    )}
                                    {s.rows.map((row) => (
                                        <StringLine
                                            key={row.name}
                                            id={`${ids}-${row.name}`}
                                            row={row}
                                            value={valueOf(row)}
                                            edited={row.name in edits}
                                            confirmed={confirmed.includes(row.name)}
                                            editable={editable && !row.locked}
                                            inSource={inSource}
                                            language={languageLabel || t('strings.text')}
                                            sourceLanguage={source.label}
                                            lang={lang}
                                            dir={dir}
                                            sourceLang={inSource ? lang : source.code}
                                            sourceDir={inSource ? dir : source.dir}
                                            error={errors[row.name]}
                                            onChange={(v) => edit(row, v)}
                                            onUndo={() => undo(row)}
                                            onConfirm={() => setConfirmed((now) => [...now, row.name])}
                                        />
                                    ))}
                                </tbody>
                            ))}
                        </table>
                    )}
                </section>

                {history.length > 0 && (
                    <section aria-labelledby="strings-history" className={cardClass}>
                        <h2 id="strings-history" className="px-4 pt-3 pb-1 text-[13px] font-medium">
                            {t('strings.history')}
                        </h2>
                        <ul className="divide-y divide-line/60">
                            {history.map((h) => (
                                <li
                                    key={h.number}
                                    className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 px-4 py-2.5"
                                >
                                    <Link
                                        href={h.href}
                                        className="font-medium text-accent-text tabular-nums underline-offset-2 hover:underline"
                                    >
                                        {t('strings.historyVersion', { number: h.number })}
                                    </Link>
                                    <span className="min-w-0 flex-1 text-fg">
                                        {h.changes.length === 0
                                            ? t('strings.historyNothing')
                                            : formatList(
                                                  h.changes.map((c) =>
                                                      c.label
                                                          ? t('strings.historyChanges', {
                                                                count: c.count,
                                                                language: c.label,
                                                            })
                                                          : t('strings.historyChangesPlain', { count: c.count }),
                                                  ),
                                              )}
                                    </span>
                                    <span className="text-[12px] text-muted" title={formatDate(h.createdAt)}>
                                        {t('strings.historyBy', { actor: h.actor, ago: timeAgo(h.createdAt) })}
                                    </span>
                                </li>
                            ))}
                        </ul>
                    </section>
                )}
            </div>

            <ConfirmDialog
                open={switchTo !== null}
                onClose={() => setSwitchTo(null)}
                onConfirm={() => {
                    const code = switchTo ?? '';
                    setSwitchTo(null);
                    discard();
                    openLanguage(code);
                }}
                title={t('strings.switchTitle')}
                confirm={t('strings.switchConfirm')}
            >
                {t('strings.switchBody', { count: dirty })}
            </ConfirmDialog>

            <Dialog
                open={importing !== null}
                onClose={() => setImporting(null)}
                labelledBy="strings-import-title"
                className="max-w-2xl"
            >
                {importing && (
                    <ImportPreview
                        file={importing.name}
                        plan={importing.plan}
                        language={languageLabel}
                        busy={busy}
                        onCancel={() => setImporting(null)}
                        onConfirm={applyImport}
                    />
                )}
            </Dialog>
        </Page>
    );
}

Strings.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// StringLine is one string's row: what it is, its source, and its text in
// the language shown, an input when it may be edited.
function StringLine({
    id,
    row,
    value,
    edited,
    confirmed,
    editable,
    inSource,
    language,
    sourceLanguage,
    lang,
    dir,
    sourceLang,
    sourceDir,
    error,
    onChange,
    onUndo,
    onConfirm,
}: {
    id: string;
    row: StringRow;
    value: string;
    edited: boolean;
    confirmed: boolean;
    editable: boolean;
    inSource: boolean;
    language: string;
    sourceLanguage: string;
    lang: string;
    dir: 'ltr' | 'rtl';
    sourceLang: string;
    sourceDir: 'ltr' | 'rtl';
    error?: string;
    onChange: (value: string) => void;
    onUndo: () => void;
    onConfirm: () => void;
}) {
    const status = statusOf(row, value, confirmed);
    const problems = placeholderProblems(row.source, value);
    const warn = problems.missing.length + problems.unknown.length > 0;
    const helpId = `${id}-help`;
    const warnId = `${id}-warn`;
    const errorId = `${id}-error`;
    const describedBy = [row.help && helpId, warn && warnId, error && errorId].filter(Boolean).join(' ') || undefined;
    // What the cell copies in and what emptying it reads as.
    const fromDefault = row.sourceIsDefault;
    const braces = (names: string[]) => formatList(names.map((n) => `{${n}}`));
    const inputProps = {
        id: `${id}-input`,
        value,
        lang,
        dir,
        placeholder: row.source,
        'aria-label': t('strings.cellLabel', { label: row.label, language }),
        'aria-describedby': describedBy,
        'aria-invalid': error ? true : undefined,
        onChange: (e: { target: { value: string } }) => onChange(e.target.value),
        className: `${inputClass} ${edited ? 'ring-accent' : ''}`,
    };
    return (
        <tr className="align-top">
            <th scope="row" className="px-4 py-3 text-start font-normal">
                <span className="flex flex-wrap items-center gap-1.5">
                    <span className="font-medium text-fg">{row.label}</span>
                    {status === 'missing' && (
                        <Badge>{inSource ? t('strings.status.default') : t('strings.status.missing')}</Badge>
                    )}
                    {status === 'changed' && <Badge tone="warning">{t('strings.status.changed')}</Badge>}
                    {row.locked && (
                        <span title={row.lockedReason} className="inline-flex items-center text-subtle">
                            <Lock className="size-3.5" aria-hidden />
                            <span className="sr-only">{row.lockedReason}</span>
                        </span>
                    )}
                </span>
                <code className="mt-0.5 block truncate font-mono text-[11px] text-subtle" title={row.name}>
                    {row.name}
                </code>
                {row.help && (
                    <span id={helpId} className="mt-1 block text-[12px] text-muted">
                        {row.help}
                    </span>
                )}
            </th>
            <td className="px-4 py-3">
                <p lang={sourceLang} dir={sourceDir} className="break-words whitespace-pre-wrap text-fg">
                    {row.source}
                </p>
                {fromDefault && !inSource && (
                    <p className="mt-1 text-[11px] text-subtle">
                        {t('strings.sourceIsDefault', { language: sourceLanguage })}
                    </p>
                )}
            </td>
            <td className={`relative px-4 py-3 ${edited ? 'bg-accent-soft/40' : ''}`}>
                {edited && (
                    <span
                        aria-hidden
                        className="pointer-events-none absolute top-3 bottom-3 start-1.5 w-0.5 rounded-full bg-accent"
                    />
                )}
                {editable ? (
                    row.long ? (
                        <textarea {...inputProps} rows={3} className={`${inputProps.className} resize-y`} />
                    ) : (
                        <input {...inputProps} type="text" maxLength={row.maxLength || undefined} />
                    )
                ) : value ? (
                    <p lang={lang} dir={dir} className="break-words whitespace-pre-wrap text-fg">
                        {value}
                    </p>
                ) : (
                    <p className="text-muted italic">{t('strings.empty')}</p>
                )}
                {edited && <span className="sr-only">{t('strings.edited')}</span>}
                {warn && (
                    <p id={warnId} className="mt-1.5 flex items-start gap-1.5 text-[12px] text-warning">
                        <TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden />
                        <span>
                            {[
                                problems.missing.length > 0 &&
                                    t('strings.placeholderMissing', {
                                        count: problems.missing.length,
                                        names: braces(problems.missing),
                                    }),
                                problems.unknown.length > 0 &&
                                    t('strings.placeholderUnknown', {
                                        count: problems.unknown.length,
                                        names: braces(problems.unknown),
                                    }),
                            ]
                                .filter(Boolean)
                                .join(' ')}
                        </span>
                    </p>
                )}
                {error && (
                    <p id={errorId} className="mt-1.5 text-[12px] text-danger">
                        {error}
                    </p>
                )}
                {editable && (
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-1 gap-y-0.5">
                        {value === '' ? (
                            <Button
                                tone="ghost"
                                size="sm"
                                onClick={() => onChange(row.source)}
                                aria-label={
                                    fromDefault
                                        ? t('strings.copyDefaultFor', { label: row.label })
                                        : t('strings.copySourceFor', { label: row.label, language: sourceLanguage })
                                }
                            >
                                {fromDefault
                                    ? t('strings.copyDefault')
                                    : t('strings.copySource', { language: sourceLanguage })}
                            </Button>
                        ) : (
                            <Button
                                tone="ghost"
                                size="sm"
                                onClick={() => onChange('')}
                                aria-label={
                                    fromDefault
                                        ? t('strings.useDefaultFor', { label: row.label })
                                        : t('strings.useSourceFor', { label: row.label, language: sourceLanguage })
                                }
                            >
                                {fromDefault
                                    ? t('strings.useDefault')
                                    : t('strings.useSource', { language: sourceLanguage })}
                            </Button>
                        )}
                        {row.status === 'changed' && !edited && !confirmed && (
                            <Button
                                tone="ghost"
                                size="sm"
                                onClick={onConfirm}
                                aria-label={t('strings.stillCorrectFor', { label: row.label })}
                            >
                                <Check className="size-3.5" aria-hidden />
                                {t('strings.stillCorrect')}
                            </Button>
                        )}
                        {confirmed && <span className="px-1 text-[12px] text-muted">{t('strings.markedCorrect')}</span>}
                        {(edited || confirmed) && (
                            <Button
                                tone="ghost"
                                size="sm"
                                onClick={onUndo}
                                aria-label={t('strings.undoFor', { label: row.label })}
                            >
                                <RotateCcw className="size-3.5" aria-hidden />
                                {t('strings.undo')}
                            </Button>
                        )}
                    </div>
                )}
            </td>
        </tr>
    );
}

// ImportPreview says what an import would do before anything is saved:
// the strings it changes, with any placeholder warning, and what it
// leaves alone and why.
function ImportPreview({
    file,
    plan,
    language,
    busy,
    onCancel,
    onConfirm,
}: {
    file: string;
    plan: ImportPlan;
    language: string;
    busy: boolean;
    onCancel: () => void;
    onConfirm: () => void;
}) {
    const n = plan.changes.length;
    const warnings = plan.changes.filter((c) => c.missing.length + c.unknown.length > 0).length;
    const braces = (names: string[]) => formatList(names.map((x) => `{${x}}`));
    const skipped: { key: string; title: string; items: string[] }[] = [
        {
            key: 'tooLong',
            title: t('strings.importTooLong', { count: plan.tooLong.length }),
            items: plan.tooLong.map((x) =>
                t('strings.importTooLongItem', { label: x.label, length: x.length, max: x.max }),
            ),
        },
        {
            key: 'unknown',
            title: t('strings.importUnknown', { count: plan.unknown.length }),
            items: plan.unknown,
        },
        {
            key: 'invalid',
            title: t('strings.importInvalid', { count: plan.invalid.length }),
            items: plan.invalid,
        },
        {
            key: 'locked',
            title: t('strings.importLocked', { count: plan.locked.length }),
            items: plan.locked.map((x) => x.label),
        },
        {
            key: 'empty',
            title: t('strings.importEmpty', { count: plan.empty.length }),
            items: plan.empty.map((x) => x.label),
        },
        {
            key: 'unchanged',
            title: t('strings.importUnchanged', { count: plan.unchanged.length }),
            items: plan.unchanged.map((x) => x.label),
        },
    ].filter((s) => s.items.length > 0);
    return (
        <>
            <div className="border-b border-line px-5 py-3">
                <h2 id="strings-import-title" className="flex items-center gap-2 text-[15px] font-semibold">
                    <FileUp className="size-4 text-muted" aria-hidden />
                    {language ? t('strings.importTitleIn', { language }) : t('strings.importTitle')}
                </h2>
                <p className="mt-0.5 truncate text-[12px] text-muted" title={file}>
                    {file}
                </p>
            </div>
            <div className="max-h-[65vh] space-y-4 overflow-y-auto px-5 py-4 text-[13px]">
                <p>
                    {n === 0 ? t('strings.importNoChanges') : t('strings.importSummary', { count: n })}
                    {warnings > 0 && ` ${t('strings.importWarnings', { count: warnings })}`}
                </p>
                {n > 0 && (
                    <section aria-labelledby="strings-import-changes">
                        <h3 id="strings-import-changes" className="mb-1.5 text-[12px] font-semibold text-muted">
                            {t('strings.importChanges', { count: n })}
                        </h3>
                        <ul className="divide-y divide-line/60 rounded-lg ring-1 ring-line">
                            {plan.changes.map((c) => (
                                <li key={c.name} className="space-y-1 px-3 py-2">
                                    <p className="font-medium">
                                        {c.label}{' '}
                                        <code className="font-mono text-[11px] font-normal text-subtle">{c.name}</code>
                                    </p>
                                    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-[12px]">
                                        <dt className="text-muted">{t('strings.importFrom')}</dt>
                                        <dd className="break-words whitespace-pre-wrap text-muted">
                                            {c.from || <span className="italic">{t('strings.empty')}</span>}
                                        </dd>
                                        <dt className="text-muted">{t('strings.importTo')}</dt>
                                        <dd className="break-words whitespace-pre-wrap text-fg">{c.to}</dd>
                                    </dl>
                                    {c.missing.length + c.unknown.length > 0 && (
                                        <p className="flex items-start gap-1.5 text-[12px] text-warning">
                                            <TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden />
                                            <span>
                                                {[
                                                    c.missing.length > 0 &&
                                                        t('strings.placeholderMissing', {
                                                            count: c.missing.length,
                                                            names: braces(c.missing),
                                                        }),
                                                    c.unknown.length > 0 &&
                                                        t('strings.placeholderUnknown', {
                                                            count: c.unknown.length,
                                                            names: braces(c.unknown),
                                                        }),
                                                ]
                                                    .filter(Boolean)
                                                    .join(' ')}
                                            </span>
                                        </p>
                                    )}
                                </li>
                            ))}
                        </ul>
                    </section>
                )}
                {skipped.map((s) => (
                    <details key={s.key} open={s.key !== 'unchanged' && s.key !== 'empty'}>
                        <summary className="cursor-pointer text-[12px] font-semibold text-muted">{s.title}</summary>
                        <ul className="mt-1 list-disc space-y-0.5 ps-5 text-[12px]">
                            {s.items.map((item) => (
                                <li key={item} className="break-words">
                                    {item}
                                </li>
                            ))}
                        </ul>
                    </details>
                ))}
            </div>
            <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                <Button tone="secondary" onClick={onCancel}>
                    {t('common.cancel')}
                </Button>
                <Button onClick={onConfirm} disabled={busy || n === 0} autoFocus={n > 0}>
                    {t('strings.importConfirm', { count: n })}
                </Button>
            </div>
        </>
    );
}
