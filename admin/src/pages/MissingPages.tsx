import { Head, Link, router, usePage } from '@inertiajs/react';
import { ArrowLeft, EllipsisVertical, EyeOff, Eye, FileQuestion, Plus, Search, SearchX, Trash2 } from 'lucide-react';
import { useEffect, useId, useState, type FormEvent } from 'react';

import Studio from '@/components/Studio';
import {
    Badge,
    Button,
    buttonClass,
    cardClass,
    compactSelectClass,
    ConfirmDialog,
    EmptyState,
    IconButton,
    Menu,
    Page,
    PageHeader,
    pageTitleClass,
    searchInputClass,
} from '@/components/ui';
import { formatDate } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

// MissingPages is the redirects' log of missing pages (ADR 0033, note of
// 2026-12-20, section 2), beside the redirects as Calendar sync is beside
// its collection: the addresses of the site that answered 404, how often,
// and where from, with Create redirect (the redirects' editor with the
// address and language filled in), Ignore and Remove. A path is shown as
// text, decoded unless that would hide what it is or change what a
// redirect's From means (the server decides), and carried as shown.

interface Row {
    id: string;
    // As stored (percent-encoded).
    path: string;
    // As shown, and as Create redirect carries it.
    shown: string;
    locale: string;
    hits: number;
    firstSeen: string;
    lastSeen: string;
    referrerHost: string;
    referrerPath: string;
    ignored: boolean;
    rule: { id: string; status: number } | null;
}

interface Props {
    collection: { name: string; label: string; singular: string };
    rows: Row[];
    total: number;
    page: number;
    perPage: number;
    filters: { q: string; sort: 'hits' | 'recent'; show: '' | 'ignored' };
    locales: { code: string; label: string }[];
    logging: 'on' | 'notIndexed';
    can: { create: boolean; delete: boolean };
}

export default function MissingPages(props: Props) {
    const { collection, rows, total, page, perPage, filters, locales, logging, can } = props;
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/collections/${collection.name}`;
    const here = `${base}/missing`;
    const ids = useId();
    const [selected, setSelected] = useState<string[]>([]);
    const [removing, setRemoving] = useState<string[] | null>(null);
    const [busy, setBusy] = useState(false);
    const ignoredView = filters.show === 'ignored';
    const languages = locales.length > 1;
    const languageLabel = (code: string) => locales.find((l) => l.code === code)?.label ?? code;

    // A new page, search or filter starts with nothing chosen.
    useEffect(() => setSelected((s) => s.filter((id) => rows.some((r) => r.id === id))), [rows]);

    const query = (change: Partial<Props['filters']> & { page?: number }) => {
        const next = { ...filters, ...change };
        const q = new URLSearchParams();
        if (next.q) {
            q.set('q', next.q);
        }
        if (next.sort === 'recent') {
            q.set('sort', 'recent');
        }
        if (next.show === 'ignored') {
            q.set('show', 'ignored');
        }
        const p = change.page ?? 1;
        if (p > 1) {
            q.set('page', String(p));
        }
        const s = q.toString();
        return s ? `${here}?${s}` : here;
    };
    const visit = (change: Partial<Props['filters']> & { page?: number }) =>
        router.get(query(change), {}, { preserveState: true, preserveScroll: true });

    function search(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const value = new FormData(e.currentTarget).get('q');
        visit({ q: typeof value === 'string' ? value.trim() : '' });
    }

    function ignore(which: string[], ignored: boolean) {
        setBusy(true);
        router.post(
            `${here}/ignore`,
            { ids: which, ignored },
            { preserveScroll: true, onSuccess: () => setSelected([]), onFinish: () => setBusy(false) },
        );
    }

    function remove(which: string[]) {
        setBusy(true);
        router.delete(here, {
            data: { ids: which },
            preserveScroll: true,
            onSuccess: () => setSelected([]),
            onFinish: () => {
                setBusy(false);
                setRemoving(null);
            },
        });
    }

    // The editor starts with the address as shown, which saves as the
    // path is stored (the server keeps it encoded where that matters).
    const createHref = (row: Row) => {
        const q = new URLSearchParams();
        q.set('prefill[from]', row.shown);
        if (row.locale) {
            q.set('prefill[locale]', row.locale);
        }
        return `${base}/new?${q.toString()}`;
    };

    const pages = Math.max(1, Math.ceil(total / perPage));
    const allChosen = rows.length > 0 && selected.length === rows.length;
    const searched = filters.q !== '';

    return (
        <Page
            width="wide"
            header={
                <PageHeader
                    back={
                        <Link
                            href={base}
                            className="-ms-1.5 grid size-7 shrink-0 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                            aria-label={t('missingPages.back', { label: collection.label })}
                            title={t('missingPages.back', { label: collection.label })}
                        >
                            <ArrowLeft className="size-4" aria-hidden />
                        </Link>
                    }
                    title={<h1 className={pageTitleClass}>{t('missingPages.title')}</h1>}
                    count={t('missingPages.count', { count: total, n: formatNumber(total) })}
                    description={t('missingPages.intro')}
                />
            }
        >
            <Head title={t('app.pageTitle', { title: t('missingPages.title'), site: pannier.name })} />

            {logging === 'notIndexed' && (
                <p role="status" className="mb-4 rounded-lg bg-warning-soft px-3 py-2 text-[13px]">
                    {t('missingPages.notIndexed')}
                </p>
            )}

            <section aria-labelledby={`${ids}-table`} className={`${cardClass} flex flex-col`}>
                <h2 id={`${ids}-table`} className="sr-only">
                    {ignoredView ? t('missingPages.ignoredTitle') : t('missingPages.tableTitle')}
                </h2>
                <div className="flex flex-wrap items-center gap-2 border-b border-line p-2">
                    <form role="search" onSubmit={search} className="relative min-w-0 flex-1 basis-56">
                        <Search
                            className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-subtle"
                            aria-hidden
                        />
                        <input
                            key={filters.q}
                            type="search"
                            name="q"
                            defaultValue={filters.q}
                            aria-label={t('missingPages.search')}
                            placeholder={t('missingPages.search')}
                            className={`${searchInputClass} w-full ps-8`}
                        />
                    </form>
                    <label className="flex items-center gap-1.5 text-[12px] text-muted">
                        {t('missingPages.sortLabel')}
                        <select
                            value={filters.sort}
                            onChange={(e) => visit({ sort: e.target.value === 'recent' ? 'recent' : 'hits' })}
                            className={compactSelectClass}
                        >
                            <option value="hits">{t('missingPages.sortHits')}</option>
                            <option value="recent">{t('missingPages.sortRecent')}</option>
                        </select>
                    </label>
                    <label className="flex items-center gap-1.5 text-[12px] text-muted">
                        {t('missingPages.showLabel')}
                        <select
                            value={filters.show}
                            onChange={(e) => visit({ show: e.target.value === 'ignored' ? 'ignored' : '' })}
                            className={compactSelectClass}
                        >
                            <option value="">{t('missingPages.showMissing')}</option>
                            <option value="ignored">{t('missingPages.showIgnored')}</option>
                        </select>
                    </label>
                </div>

                {selected.length > 0 && can.delete && (
                    <div
                        role="toolbar"
                        aria-label={t('missingPages.bulk')}
                        className="flex flex-wrap items-center gap-2 border-b border-line p-2"
                    >
                        <span className="px-1 text-[13px] text-muted" aria-live="polite">
                            {t('missingPages.chosen', { count: selected.length, n: formatNumber(selected.length) })}
                        </span>
                        <Button
                            tone="secondary"
                            size="sm"
                            disabled={busy}
                            onClick={() => ignore(selected, !ignoredView)}
                        >
                            {ignoredView ? (
                                <Eye className="size-3.5" aria-hidden />
                            ) : (
                                <EyeOff className="size-3.5" aria-hidden />
                            )}
                            {ignoredView ? t('missingPages.unignore') : t('missingPages.ignore')}
                        </Button>
                        <Button tone="danger" size="sm" disabled={busy} onClick={() => setRemoving(selected)}>
                            <Trash2 className="size-3.5" aria-hidden />
                            {t('missingPages.remove')}
                        </Button>
                        <Button tone="ghost" size="sm" onClick={() => setSelected([])}>
                            {t('missingPages.clearChosen')}
                        </Button>
                    </div>
                )}

                {rows.length === 0 ? (
                    searched ? (
                        <EmptyState icon={SearchX} title={t('missingPages.noMatchTitle')}>
                            <p>{t('missingPages.noMatchBody')}</p>
                            <Link href={query({ q: '' })} className={`${buttonClass('secondary')} mt-4`}>
                                {t('missingPages.clearSearch')}
                            </Link>
                        </EmptyState>
                    ) : ignoredView ? (
                        <EmptyState icon={EyeOff} title={t('missingPages.noIgnoredTitle')}>
                            {t('missingPages.noIgnoredBody')}
                        </EmptyState>
                    ) : (
                        <EmptyState icon={FileQuestion} title={t('missingPages.emptyTitle')}>
                            <p className="mx-auto max-w-prose">{t('missingPages.emptyBody')}</p>
                        </EmptyState>
                    )
                ) : (
                    // relative: the hidden header text stays inside the box that
                    // scrolls, not past the page's edge at phone width.
                    <div className="relative overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-[12px] text-muted [&>th]:text-start">
                                    {can.delete && (
                                        <th scope="col" className="w-10 px-3 py-2">
                                            <input
                                                type="checkbox"
                                                className="size-4 accent-[var(--accent)]"
                                                aria-label={t('missingPages.chooseAll')}
                                                checked={allChosen}
                                                onChange={(e) =>
                                                    setSelected(e.target.checked ? rows.map((r) => r.id) : [])
                                                }
                                            />
                                        </th>
                                    )}
                                    <th scope="col" className="min-w-56 px-3 py-2 font-medium">
                                        {t('missingPages.colPath')}
                                    </th>
                                    {languages && (
                                        <th scope="col" className="px-3 py-2 font-medium">
                                            {t('missingPages.colLanguage')}
                                        </th>
                                    )}
                                    <th scope="col" className="px-3 py-2 text-end font-medium whitespace-nowrap">
                                        {t('missingPages.colHits')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium whitespace-nowrap">
                                        {t('missingPages.colFirstSeen')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium whitespace-nowrap">
                                        {t('missingPages.colLastSeen')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium">
                                        {t('missingPages.colFrom')}
                                    </th>
                                    <th scope="col" className="px-3 py-2">
                                        <span className="sr-only">{t('missingPages.colActions')}</span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {rows.map((row) => (
                                    <tr key={row.id} className="hover:bg-hover/50">
                                        {can.delete && (
                                            <td className="px-3 py-2">
                                                <input
                                                    type="checkbox"
                                                    className="size-4 accent-[var(--accent)]"
                                                    aria-label={t('missingPages.choose', { path: row.shown })}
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
                                        <th
                                            scope="row"
                                            id={`${ids}-${row.id}`}
                                            className="max-w-[28rem] min-w-56 px-3 py-2 text-start font-normal"
                                        >
                                            <span
                                                dir="ltr"
                                                title={row.shown}
                                                className="line-clamp-2 font-mono text-[12px] break-all"
                                            >
                                                {row.shown}
                                            </span>
                                            {row.rule && (
                                                <Link
                                                    href={`${base}/${row.rule.id}`}
                                                    className="mt-1 inline-flex rounded underline-offset-2 hover:underline"
                                                    aria-label={
                                                        row.rule.status === 410
                                                            ? t('missingPages.goneRule', { path: row.shown })
                                                            : t('missingPages.redirectedRule', { path: row.shown })
                                                    }
                                                >
                                                    <Badge tone="success">
                                                        {row.rule.status === 410
                                                            ? t('missingPages.gone')
                                                            : t('missingPages.redirected')}
                                                    </Badge>
                                                </Link>
                                            )}
                                        </th>
                                        {languages && (
                                            <td className="px-3 py-2 whitespace-nowrap">
                                                {row.locale ? languageLabel(row.locale) : '–'}
                                            </td>
                                        )}
                                        <td className="px-3 py-2 text-end tabular-nums">{formatNumber(row.hits)}</td>
                                        <td className="px-3 py-2 whitespace-nowrap text-muted">
                                            {formatDate(row.firstSeen)}
                                        </td>
                                        <td className="px-3 py-2 whitespace-nowrap">{formatDate(row.lastSeen)}</td>
                                        <td className="max-w-[16rem] min-w-40 px-3 py-2">
                                            <From row={row} />
                                        </td>
                                        <td className="px-2 py-1.5">
                                            <div className="flex items-center justify-end gap-1">
                                                {can.create && !row.rule && (
                                                    <Link
                                                        href={createHref(row)}
                                                        className={`${buttonClass('secondary', 'sm')} whitespace-nowrap`}
                                                        // Named by what it shows, described by the
                                                        // row's address (WCAG 2.5.3).
                                                        aria-describedby={`${ids}-${row.id}`}
                                                    >
                                                        <Plus className="size-3.5" aria-hidden />
                                                        {t('missingPages.create')}
                                                    </Link>
                                                )}
                                                {can.delete && (
                                                    <Menu
                                                        label={t('missingPages.actionsFor', { path: row.shown })}
                                                        fixed
                                                        items={[
                                                            row.ignored
                                                                ? {
                                                                      label: t('missingPages.unignore'),
                                                                      icon: Eye,
                                                                      disabled: busy,
                                                                      onSelect: () => ignore([row.id], false),
                                                                  }
                                                                : {
                                                                      label: t('missingPages.ignore'),
                                                                      icon: EyeOff,
                                                                      disabled: busy,
                                                                      onSelect: () => ignore([row.id], true),
                                                                  },
                                                            {
                                                                label: t('missingPages.remove'),
                                                                icon: Trash2,
                                                                danger: true,
                                                                disabled: busy,
                                                                onSelect: () => setRemoving([row.id]),
                                                            },
                                                        ]}
                                                        trigger={(p) => (
                                                            <IconButton
                                                                {...p}
                                                                icon={EllipsisVertical}
                                                                label={t('missingPages.actionsFor', {
                                                                    path: row.shown,
                                                                })}
                                                                className="size-7"
                                                            />
                                                        )}
                                                    />
                                                )}
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
                {pages > 1 && (
                    <nav
                        aria-label={t('missingPages.pages')}
                        className="flex items-center justify-between gap-2 border-t border-line p-2 text-[13px]"
                    >
                        {page > 1 ? (
                            <Link
                                href={query({ page: page - 1 })}
                                className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                            >
                                {t('missingPages.previous')}
                            </Link>
                        ) : (
                            <span />
                        )}
                        <span className="text-muted">{t('missingPages.pageOf', { page, pages })}</span>
                        {page < pages ? (
                            <Link
                                href={query({ page: page + 1 })}
                                className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                            >
                                {t('missingPages.next')}
                            </Link>
                        ) : (
                            <span />
                        )}
                    </nav>
                )}
            </section>
            <p className="mt-3 text-[12px] text-muted">{t('missingPages.privacy')}</p>

            <ConfirmDialog
                open={removing !== null}
                onClose={() => setRemoving(null)}
                onConfirm={() => removing && remove(removing)}
                title={t('missingPages.removeTitle', { count: removing?.length ?? 0 })}
                confirm={t('missingPages.remove')}
                busy={busy}
            >
                {t('missingPages.removeBody', { count: removing?.length ?? 0 })}
            </ConfirmDialog>
        </Page>
    );
}

// From says where the visitors came from: another site's host, a page of
// this site (a broken link to fix), or nothing known.
function From({ row }: { row: Row }) {
    if (row.referrerPath) {
        const text = t('missingPages.fromPage', { path: row.referrerPath });
        return (
            <span className="line-clamp-2 break-words" title={text}>
                {text}
            </span>
        );
    }
    if (row.referrerHost) {
        return (
            <span dir="ltr" className="block truncate" title={row.referrerHost}>
                {row.referrerHost}
            </span>
        );
    }
    return <span className="text-subtle">{t('missingPages.fromUnknown')}</span>;
}

MissingPages.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;
