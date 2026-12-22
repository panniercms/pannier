import { Head, Link, router, usePage } from '@inertiajs/react';
import { ArrowLeft, ChevronRight, Download, Inbox, Mail, RotateCw, Trash2, X } from 'lucide-react';
import { useEffect, useId, useRef, useState, type FormEvent } from 'react';

import { FormTabs } from '@/components/FormTabs';
import Studio from '@/components/Studio';
import { FilesWarning, SubmissionFiles, type SubmissionFile } from '@/components/SubmissionFiles';
import { formatDate } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

import {
    Badge,
    Button,
    buttonClass,
    cardClass,
    ConfirmDialog,
    Dialog,
    EmptyState,
    IconButton,
    inputClass,
    Menu,
    Page,
    PageHeader,
    pageTitleClass,
    SkeletonText,
} from '@/components/ui';

type Status = 'new' | 'read' | 'done' | 'spam';

interface Column {
    name: string;
    label: string;
    type: string;
    options?: { value: string; label: string }[];
    multiple?: boolean;
    removed?: boolean;
    sensitive?: boolean;
}

interface Row {
    id: string;
    status: Status;
    locale: string;
    createdAt: string;
    values: Record<string, string>;
    // Sensitive answers the table does not show (ADR 0034, section 7).
    masked: string[];
    // File columns: how many files, and the name of one that is not
    // sensitive (ADR 0034, phase 4).
    files: Record<string, { count: number; name?: string }>;
}

interface Mail {
    id: string;
    kind: 'notify' | 'confirm';
    recipient: string;
    status: 'queued' | 'sent' | 'failed' | 'skipped';
    attempts: number;
    error: string | null;
    sent_at: string | null;
    updated_at: string;
}

interface Answer {
    name: string;
    label: string;
    type: string;
    value: string;
    sensitive?: boolean;
    consent?: { given: boolean; text?: string; at?: string };
    files?: SubmissionFile[];
}

interface Opened {
    id: string;
    status: Status;
    spamReason: string;
    locale: string;
    page: string;
    ip: string;
    userAgent: string;
    createdAt: string;
    deleteAfter: string | null;
    formVersion: number;
    answers: Answer[];
    removed: { name: string; value: string; files?: SubmissionFile[] }[];
    mails: Mail[];
}

interface Filters {
    status: string;
    since: string;
    until: string;
    field: string;
    value: string;
    search: string;
    sort: string;
}

interface Props {
    form: { id: string; title: string; slug: string; href: string };
    columns: Column[];
    rows: Row[];
    total: number;
    page: number;
    perPage: number;
    filters: Filters;
    counts: { total: number; new: number; spam: number } | undefined;
    statuses: Status[];
    can: { update: boolean; delete: boolean };
    locales: { code: string; label: string }[];
    opened: Opened | null;
    openedGone?: boolean;
}

// The table shows the first three fields; the pane shows them all.
const shownColumns = 3;

const statusTones: Record<Status, 'inverted' | 'neutral' | 'success' | 'danger'> = {
    new: 'inverted',
    read: 'neutral',
    done: 'success',
    spam: 'danger',
};

function statusLabel(s: string): string {
    switch (s) {
        case 'new':
            return t('submissions.status.new');
        case 'read':
            return t('submissions.status.read');
        case 'done':
            return t('submissions.status.done');
        case 'spam':
            return t('submissions.status.spam');
    }
    return s;
}

function mailLabel(s: Mail['status']): string {
    switch (s) {
        case 'sent':
            return t('submissions.mail.sent');
        case 'failed':
            return t('submissions.mail.failed');
        case 'skipped':
            return t('submissions.mail.skipped');
    }
    return t('submissions.mail.queued');
}

// Submissions is a form's submissions (ADR 0034, section 13): a table with
// filters kept in the URL, status changes and delete for the rows chosen,
// export of what the filters show, and a pane with one submission.
// Values are shown as text; links in them are never made clickable.
export default function Submissions(props: Props) {
    const { form, columns, rows, total, page, perPage, filters, counts, can, opened, openedGone } = props;
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/forms/${form.id}/submissions`;
    const [selected, setSelected] = useState<string[]>([]);
    const [confirm, setConfirm] = useState<'delete' | null>(null);
    const [loading, setLoading] = useState<string | null>(null);
    const heading = useRef<HTMLHeadingElement>(null);
    const shown = columns.slice(0, shownColumns);
    const choices = columns.filter((c) => c.type === 'select' && (c.options?.length ?? 0) > 0);
    const multipleLocales = props.locales.length > 1;
    const ids = useId();

    useEffect(() => setSelected((s) => s.filter((id) => rows.some((r) => r.id === id))), [rows]);

    const query = (change: Partial<Filters> & { page?: number; open?: string }) => {
        const q = new URLSearchParams();
        const next = { ...filters, ...change };
        for (const key of ['status', 'since', 'until', 'field', 'value', 'search'] as const) {
            if (next[key]) {
                q.set(key, next[key]);
            }
        }
        if (next.sort === 'oldest') {
            q.set('sort', 'oldest');
        }
        const p = change.page ?? (Object.keys(change).some((k) => k !== 'open') ? 1 : page);
        if (p > 1) {
            q.set('page', String(p));
        }
        if (change.open) {
            q.set('open', change.open);
        }
        const s = q.toString();
        return s ? `${base}?${s}` : base;
    };

    function applyFilters(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const data = new FormData(e.currentTarget);
        const value = (k: string) => {
            const v = data.get(k);
            return typeof v === 'string' ? v : '';
        };
        router.get(
            query({
                status: value('status'),
                since: value('since'),
                until: value('until'),
                field: value('field'),
                value: value('field') ? value('value') : '',
                search: value('search'),
                sort: value('sort'),
            }),
            {},
            { preserveState: true },
        );
    }

    function open(id: string) {
        setLoading(id);
        router.get(
            query({ open: id }),
            {},
            {
                preserveState: true,
                preserveScroll: true,
                only: ['opened', 'openedGone', 'rows', 'counts'],
                onFinish: () => setLoading(null),
            },
        );
    }

    function close() {
        setLoading(null);
        router.get(query({}), {}, { preserveState: true, preserveScroll: true, only: ['opened', 'openedGone'] });
    }

    function setStatus(status: Status, which: string[]) {
        router.patch(base, { ids: which, status }, { preserveScroll: true, onSuccess: () => setSelected([]) });
    }

    function destroy(which: string[]) {
        router.delete(base, {
            data: { ids: which },
            preserveScroll: true,
            onSuccess: () => setSelected([]),
            onFinish: () => setConfirm(null),
        });
    }

    const exportHref = (format: 'csv' | 'json', sensitive = false) => {
        const q = new URL(query({}), window.location.origin).searchParams;
        q.delete('page');
        q.set('format', format);
        if (sensitive) {
            q.set('sensitive', '1');
        }
        return `${base}/export?${q.toString()}`;
    };
    const hasSensitive = columns.some((c) => c.sensitive);

    const pages = Math.max(1, Math.ceil(total / perPage));
    const allChosen = rows.length > 0 && selected.length === rows.length;
    const pane = opened ?? null;
    const paneOpen = loading !== null || pane !== null || openedGone === true;
    const deleting = pane && selected.length === 0 ? [pane.id] : selected;

    return (
        <Page
            width="wide"
            header={
                <PageHeader
                    back={
                        <Link
                            href={`${pannier.path}/collections/forms`}
                            className="-ms-1.5 grid size-7 shrink-0 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                            aria-label={t('submissions.backToForms')}
                            title={t('submissions.backToForms')}
                        >
                            <ArrowLeft className="size-4" aria-hidden />
                        </Link>
                    }
                    title={
                        <h1 ref={heading} tabIndex={-1} className={`${pageTitleClass} outline-none`}>
                            {form.title}
                        </h1>
                    }
                    count={
                        counts
                            ? t('submissions.countLine', {
                                  count: counts.total,
                                  n: formatNumber(counts.total),
                                  new: formatNumber(counts.new),
                              })
                            : undefined
                    }
                    description={<FormTabs formId={form.id} current="submissions" newCount={counts?.new} />}
                    actions={
                        <Menu
                            label={t('submissions.export')}
                            items={[
                                {
                                    label: t('submissions.exportCsv'),
                                    icon: Download,
                                    onSelect: () => window.location.assign(exportHref('csv')),
                                },
                                {
                                    label: t('submissions.exportJson'),
                                    icon: Download,
                                    onSelect: () => window.location.assign(exportHref('json')),
                                },
                                ...(hasSensitive
                                    ? [
                                          {
                                              label: t('submissions.exportCsvSensitive'),
                                              icon: Download,
                                              onSelect: () => window.location.assign(exportHref('csv', true)),
                                          },
                                          {
                                              label: t('submissions.exportJsonSensitive'),
                                              icon: Download,
                                              onSelect: () => window.location.assign(exportHref('json', true)),
                                          },
                                      ]
                                    : []),
                            ]}
                            trigger={(p) => (
                                <button {...p} type="button" className={buttonClass('secondary')}>
                                    <Download className="size-4" aria-hidden />
                                    {t('submissions.export')}
                                </button>
                            )}
                        />
                    }
                />
            }
        >
            <Head
                title={t('app.pageTitle', {
                    title: t('submissions.pageTitle', { form: form.title }),
                    site: pannier.name,
                })}
            />

            <form
                onSubmit={applyFilters}
                aria-label={t('submissions.filters')}
                className={`${cardClass} mb-4 grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4`}
            >
                <label className="block text-[12px] font-medium text-muted">
                    {t('submissions.filterStatus')}
                    <select name="status" defaultValue={filters.status} className={`${inputClass} mt-1`}>
                        <option value="">{t('submissions.notSpam')}</option>
                        {props.statuses.map((s) => (
                            <option key={s} value={s}>
                                {statusLabel(s)}
                            </option>
                        ))}
                        <option value="all">{t('submissions.allStatuses')}</option>
                    </select>
                </label>
                <label className="block text-[12px] font-medium text-muted">
                    {t('submissions.filterSince')}
                    <input type="date" name="since" defaultValue={filters.since} className={`${inputClass} mt-1`} />
                </label>
                <label className="block text-[12px] font-medium text-muted">
                    {t('submissions.filterUntil')}
                    <input type="date" name="until" defaultValue={filters.until} className={`${inputClass} mt-1`} />
                </label>
                <label className="block text-[12px] font-medium text-muted">
                    {t('submissions.filterSearch')}
                    <input type="search" name="search" defaultValue={filters.search} className={`${inputClass} mt-1`} />
                </label>
                {choices.length > 0 && <ChoiceFilter choices={choices} field={filters.field} value={filters.value} />}
                <label className="block text-[12px] font-medium text-muted">
                    {t('submissions.sort')}
                    <select name="sort" defaultValue={filters.sort} className={`${inputClass} mt-1`}>
                        <option value="newest">{t('submissions.sortNewest')}</option>
                        <option value="oldest">{t('submissions.sortOldest')}</option>
                    </select>
                </label>
                <div className="flex items-end gap-2">
                    <Button type="submit">{t('submissions.apply')}</Button>
                    <Link href={base} className={buttonClass('ghost')}>
                        {t('submissions.clear')}
                    </Link>
                </div>
            </form>

            <section aria-labelledby={`${ids}-table`} className={`${cardClass} flex flex-col`}>
                <h2 id={`${ids}-table`} className="sr-only">
                    {t('submissions.tableTitle')}
                </h2>
                {selected.length > 0 && (can.update || can.delete) && (
                    <div
                        role="toolbar"
                        aria-label={t('submissions.bulk')}
                        className="flex flex-wrap items-center gap-2 border-b border-line p-2"
                    >
                        <span className="px-1 text-[13px] text-muted" aria-live="polite">
                            {t('submissions.chosen', { count: selected.length, n: formatNumber(selected.length) })}
                        </span>
                        {can.update && (
                            <>
                                <Button tone="secondary" size="sm" onClick={() => setStatus('read', selected)}>
                                    {t('submissions.markRead')}
                                </Button>
                                <Button tone="secondary" size="sm" onClick={() => setStatus('done', selected)}>
                                    {t('submissions.markDone')}
                                </Button>
                                {filters.status === 'spam' ? (
                                    <Button tone="secondary" size="sm" onClick={() => setStatus('new', selected)}>
                                        {t('submissions.notSpamAction')}
                                    </Button>
                                ) : (
                                    <Button tone="secondary" size="sm" onClick={() => setStatus('spam', selected)}>
                                        {t('submissions.markSpam')}
                                    </Button>
                                )}
                            </>
                        )}
                        {can.delete && (
                            <Button tone="danger" size="sm" onClick={() => setConfirm('delete')}>
                                <Trash2 className="size-3.5" aria-hidden />
                                {t('submissions.delete')}
                            </Button>
                        )}
                    </div>
                )}
                {rows.length === 0 ? (
                    <EmptyState icon={Inbox} title={t('submissions.empty')}>
                        {t('submissions.emptyHint')}
                    </EmptyState>
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-[12px] text-muted [&>th]:text-start">
                                    {(can.update || can.delete) && (
                                        <th scope="col" className="w-10 px-3 py-2">
                                            <input
                                                type="checkbox"
                                                className="size-4 accent-[var(--accent)]"
                                                aria-label={t('submissions.chooseAll')}
                                                checked={allChosen}
                                                onChange={(e) =>
                                                    setSelected(e.target.checked ? rows.map((r) => r.id) : [])
                                                }
                                            />
                                        </th>
                                    )}
                                    <th scope="col" className="px-3 py-2 font-medium whitespace-nowrap">
                                        {t('submissions.colDate')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium">
                                        {t('submissions.colStatus')}
                                    </th>
                                    {shown.map((c) => (
                                        <th key={c.name} scope="col" className="px-3 py-2 font-medium">
                                            {c.label}
                                            {c.sensitive && (
                                                <span className="ms-1.5 font-normal">
                                                    <Badge tone="neutral">{t('submissions.sensitive')}</Badge>
                                                </span>
                                            )}
                                        </th>
                                    ))}
                                    {multipleLocales && (
                                        <th scope="col" className="px-3 py-2 font-medium">
                                            {t('submissions.colLocale')}
                                        </th>
                                    )}
                                    <td className="w-8" />
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {rows.map((row) => (
                                    // The whole row opens the submission: the date's button
                                    // covers it, and the checkbox sits above.
                                    <tr
                                        key={row.id}
                                        className={`relative cursor-pointer hover:bg-hover/50 ${row.status === 'new' ? 'font-medium' : ''}`}
                                    >
                                        {(can.update || can.delete) && (
                                            <td className="relative z-10 px-3 py-2">
                                                <input
                                                    type="checkbox"
                                                    className="size-4 accent-[var(--accent)]"
                                                    aria-label={t('submissions.choose', {
                                                        date: formatDate(row.createdAt),
                                                    })}
                                                    checked={selected.includes(row.id)}
                                                    onChange={(e) =>
                                                        setSelected((s) =>
                                                            e.target.checked
                                                                ? [...s, row.id]
                                                                : s.filter((id) => id !== row.id),
                                                        )
                                                    }
                                                />
                                            </td>
                                        )}
                                        <th scope="row" className="px-3 py-2 text-start font-normal whitespace-nowrap">
                                            <button
                                                type="button"
                                                onClick={() => open(row.id)}
                                                className="rounded text-accent-text underline-offset-2 after:absolute after:inset-0 hover:underline"
                                            >
                                                {formatDate(row.createdAt)}
                                            </button>
                                        </th>
                                        <td className="px-3 py-2">
                                            <Badge tone={statusTones[row.status]}>{statusLabel(row.status)}</Badge>
                                        </td>
                                        {shown.map((c) =>
                                            c.type === 'file' ? (
                                                <td key={c.name} className="max-w-[16rem] truncate px-3 py-2">
                                                    {fileCell(row.files[c.name])}
                                                </td>
                                            ) : c.sensitive ? (
                                                <td key={c.name} className="px-3 py-2 text-muted">
                                                    {row.masked.includes(c.name) && (
                                                        <>
                                                            <span aria-hidden>••••••</span>
                                                            <span className="sr-only">{t('submissions.masked')}</span>
                                                        </>
                                                    )}
                                                </td>
                                            ) : (
                                                <td
                                                    key={c.name}
                                                    className="max-w-[16rem] truncate px-3 py-2"
                                                    title={row.values[c.name] ?? ''}
                                                >
                                                    {row.values[c.name] ?? ''}
                                                </td>
                                            ),
                                        )}
                                        {multipleLocales && <td className="px-3 py-2 uppercase">{row.locale}</td>}
                                        <td className="pe-3 text-subtle">
                                            <ChevronRight className="size-4" aria-hidden />
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
                {pages > 1 && (
                    <nav
                        aria-label={t('submissions.pages')}
                        className="flex items-center justify-between gap-2 border-t border-line p-2 text-[13px]"
                    >
                        {page > 1 ? (
                            <Link
                                href={query({ page: page - 1 })}
                                className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                            >
                                {t('submissions.newer')}
                            </Link>
                        ) : (
                            <span />
                        )}
                        <span className="text-muted">{t('submissions.pageOf', { page, pages })}</span>
                        {page < pages ? (
                            <Link
                                href={query({ page: page + 1 })}
                                className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                            >
                                {t('submissions.older')}
                            </Link>
                        ) : (
                            <span />
                        )}
                    </nav>
                )}
            </section>

            <Dialog open={paneOpen} onClose={close} title={t('submissions.paneTitle')} className="max-w-2xl">
                <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <h2 className="text-[15px] font-semibold">{t('submissions.paneTitle')}</h2>
                    <IconButton icon={X} label={t('common.close')} onClick={close} />
                </div>
                {openedGone ? (
                    <p className="p-5 text-[13px] text-muted">{t('submissions.gone')}</p>
                ) : pane === null || (loading !== null && pane.id !== loading) ? (
                    <div className="space-y-4 p-5" aria-busy="true">
                        <span className="sr-only">{t('submissions.loading')}</span>
                        {Array.from({ length: 4 }, (_, i) => (
                            <div key={i}>
                                <SkeletonText className="text-[12px]" width="30%" />
                                <SkeletonText className="text-[14px]" lines={2} />
                            </div>
                        ))}
                    </div>
                ) : (
                    <SubmissionPane
                        opened={pane}
                        can={can}
                        onStatus={(s) => setStatus(s, [pane.id])}
                        onDelete={() => {
                            setSelected([]);
                            setConfirm('delete');
                        }}
                    />
                )}
            </Dialog>

            <ConfirmDialog
                open={confirm === 'delete'}
                onClose={() => setConfirm(null)}
                onConfirm={() => destroy(deleting)}
                title={t('submissions.deleteTitle', { count: deleting.length })}
                confirm={t('submissions.delete')}
            >
                {t('submissions.deleteBody', { count: deleting.length })}
            </ConfirmDialog>
        </Page>
    );
}

// fileCell is a file column's cell: the file's name, or how many files.
function fileCell(cell: { count: number; name?: string } | undefined): string {
    if (!cell) {
        return '';
    }
    return cell.name ?? t('submissions.fileCount', { count: cell.count, n: formatNumber(cell.count) });
}

function ChoiceFilter({ choices, field, value }: { choices: Column[]; field: string; value: string }) {
    const [chosen, setChosen] = useState(field);
    const column = choices.find((c) => c.name === chosen);
    return (
        <>
            <label className="block text-[12px] font-medium text-muted">
                {t('submissions.filterField')}
                <select
                    name="field"
                    value={chosen}
                    onChange={(e) => setChosen(e.target.value)}
                    className={`${inputClass} mt-1`}
                >
                    <option value="">{t('submissions.anyField')}</option>
                    {choices.map((c) => (
                        <option key={c.name} value={c.name}>
                            {c.label}
                        </option>
                    ))}
                </select>
            </label>
            <label className="block text-[12px] font-medium text-muted">
                {t('submissions.filterValue')}
                <select name="value" defaultValue={value} disabled={!column} className={`${inputClass} mt-1`}>
                    <option value="">{t('submissions.anyValue')}</option>
                    {column?.options?.map((o) => (
                        <option key={o.value} value={o.value}>
                            {o.label || o.value}
                        </option>
                    ))}
                </select>
            </label>
        </>
    );
}

function SubmissionPane({
    opened,
    can,
    onStatus,
    onDelete,
}: {
    opened: Opened;
    can: { update: boolean; delete: boolean };
    onStatus: (s: Status) => void;
    onDelete: () => void;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const [sending, setSending] = useState<string | null>(null);
    const hasFiles =
        opened.answers.some((a) => (a.files?.length ?? 0) > 0) ||
        opened.removed.some((r) => (r.files?.length ?? 0) > 0);
    function resend(id: string) {
        setSending(id);
        router.post(`${pannier.path}/submissions/mail/${id}/resend`, undefined, {
            preserveScroll: true,
            preserveState: true,
            onFinish: () => setSending(null),
        });
    }
    return (
        <div className="max-h-[70vh] overflow-y-auto">
            <div className="flex flex-wrap items-center gap-2 px-5 pt-4">
                <Badge tone={statusTones[opened.status]}>{statusLabel(opened.status)}</Badge>
                {opened.spamReason && (
                    <span className="text-[12px] text-muted">
                        {t('submissions.spamReason', { reason: opened.spamReason })}
                    </span>
                )}
                <span className="flex-1" />
                {can.update && opened.status !== 'done' && (
                    <Button tone="secondary" size="sm" onClick={() => onStatus('done')}>
                        {t('submissions.markDone')}
                    </Button>
                )}
                {can.update &&
                    (opened.status === 'spam' ? (
                        <Button tone="secondary" size="sm" onClick={() => onStatus('new')}>
                            {t('submissions.notSpamAction')}
                        </Button>
                    ) : (
                        <Button tone="secondary" size="sm" onClick={() => onStatus('spam')}>
                            {t('submissions.markSpam')}
                        </Button>
                    ))}
                {can.delete && (
                    <Button tone="danger" size="sm" onClick={onDelete}>
                        <Trash2 className="size-3.5" aria-hidden />
                        {t('submissions.delete')}
                    </Button>
                )}
            </div>
            {hasFiles && (
                <div className="px-5 pt-4">
                    <FilesWarning />
                </div>
            )}
            <dl className="space-y-3 px-5 py-4">
                {opened.answers.map((a) => (
                    <div key={a.name}>
                        <dt className="flex items-center gap-1.5 text-[12px] font-medium text-muted">
                            {a.label}
                            {a.sensitive && <Badge tone="neutral">{t('submissions.sensitive')}</Badge>}
                        </dt>
                        <dd className="text-[14px] break-words whitespace-pre-wrap">
                            {a.files && a.files.length > 0 ? (
                                <div className="mt-1 whitespace-normal">
                                    <SubmissionFiles files={a.files} />
                                </div>
                            ) : a.value === '' ? (
                                <span className="text-subtle">{t('submissions.noAnswer')}</span>
                            ) : (
                                a.value
                            )}
                            {a.consent?.given && a.consent.text && (
                                <span className="mt-1 block text-[12px] text-muted">
                                    {t('submissions.consentRecord', {
                                        text: a.consent.text,
                                        at: formatDate(a.consent.at ?? ''),
                                    })}
                                </span>
                            )}
                        </dd>
                    </div>
                ))}
            </dl>
            {opened.removed.length > 0 && (
                <section aria-labelledby="submission-removed" className="border-t border-line px-5 py-4">
                    <h3 id="submission-removed" className="mb-2 text-[13px] font-semibold">
                        {t('submissions.removed')}
                    </h3>
                    <dl className="space-y-2">
                        {opened.removed.map((r) => (
                            <div key={r.name}>
                                <dt className="font-mono text-[12px] text-muted">{r.name}</dt>
                                <dd className="text-[14px] break-words whitespace-pre-wrap">
                                    {r.files && r.files.length > 0 ? (
                                        <div className="mt-1 whitespace-normal">
                                            <SubmissionFiles files={r.files} />
                                        </div>
                                    ) : (
                                        r.value
                                    )}
                                </dd>
                            </div>
                        ))}
                    </dl>
                </section>
            )}
            <section aria-labelledby="submission-details" className="border-t border-line px-5 py-4">
                <h3 id="submission-details" className="mb-2 text-[13px] font-semibold">
                    {t('submissions.details')}
                </h3>
                <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[13px] sm:grid-cols-[auto_1fr]">
                    <dt className="text-muted">{t('submissions.sentAt')}</dt>
                    <dd>{formatDate(opened.createdAt)}</dd>
                    <dt className="text-muted">{t('submissions.version')}</dt>
                    <dd>{t('submissions.versionN', { version: opened.formVersion })}</dd>
                    {opened.locale && (
                        <>
                            <dt className="text-muted">{t('submissions.locale')}</dt>
                            <dd className="uppercase">{opened.locale}</dd>
                        </>
                    )}
                    {opened.page && (
                        <>
                            <dt className="text-muted">{t('submissions.page')}</dt>
                            <dd className="break-all">{opened.page}</dd>
                        </>
                    )}
                    {opened.ip && (
                        <>
                            <dt className="text-muted">{t('submissions.ip')}</dt>
                            <dd className="font-mono">{opened.ip}</dd>
                        </>
                    )}
                    {opened.userAgent && (
                        <>
                            <dt className="text-muted">{t('submissions.userAgent')}</dt>
                            <dd className="break-all">{opened.userAgent}</dd>
                        </>
                    )}
                    <dt className="text-muted">{t('submissions.deletes')}</dt>
                    <dd>{opened.deleteAfter ? formatDate(opened.deleteAfter) : t('submissions.kept')}</dd>
                </dl>
            </section>
            <section aria-labelledby="submission-mails" className="border-t border-line px-5 py-4">
                <h3 id="submission-mails" className="mb-2 text-[13px] font-semibold">
                    {t('submissions.mails')}
                </h3>
                {opened.mails.length === 0 ? (
                    <p className="text-[13px] text-muted">{t('submissions.noMails')}</p>
                ) : (
                    <ul className="space-y-2">
                        {opened.mails.map((m) => (
                            <li key={m.id} className="flex flex-wrap items-center gap-2 text-[13px]">
                                <Mail className="size-4 text-muted" aria-hidden />
                                <span className="min-w-0 flex-1 break-all">
                                    {m.kind === 'confirm'
                                        ? t('submissions.mail.confirmTo', { recipient: m.recipient })
                                        : m.recipient}
                                </span>
                                <Badge
                                    tone={
                                        m.status === 'sent' ? 'success' : m.status === 'failed' ? 'danger' : 'neutral'
                                    }
                                >
                                    {mailLabel(m.status)}
                                </Badge>
                                {m.status !== 'sent' && can.update && (
                                    <Button
                                        tone="secondary"
                                        size="sm"
                                        disabled={sending === m.id}
                                        onClick={() => resend(m.id)}
                                    >
                                        <RotateCw className="size-3.5" aria-hidden />
                                        {t('submissions.sendAgain')}
                                    </Button>
                                )}
                                {m.status === 'skipped' ? (
                                    <span className="w-full text-[12px] text-muted">
                                        {t('submissions.mail.skippedWhy')}
                                    </span>
                                ) : (
                                    m.error && <span className="w-full text-[12px] text-danger">{m.error}</span>
                                )}
                            </li>
                        ))}
                    </ul>
                )}
            </section>
        </div>
    );
}

Submissions.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;
