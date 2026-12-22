import { Head, Link, usePage } from '@inertiajs/react';
import { ChevronRight, Download, Inbox, Search, Trash2 } from 'lucide-react';
import { useId, useRef, useState, type FormEvent } from 'react';

import Studio from '@/components/Studio';
import { FilesWarning, SubmissionFiles, type SubmissionFile } from '@/components/SubmissionFiles';
import { formatDate } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import type { SharedProps } from '@/types';

import {
    Badge,
    Button,
    cardClass,
    describedBy,
    Dialog,
    EmptyState,
    Field,
    inputClass,
    Page,
    PageHeader,
    pageTitleClass,
} from '@/components/ui';

interface FormRow {
    id: string;
    title: string;
    slug: string;
    new: number;
    total: number;
    spam: number;
    href: string;
}

interface Match {
    id: string;
    form: string;
    formTitle: string;
    status: 'new' | 'read' | 'done' | 'spam';
    locale: string;
    createdAt: string;
    href: string;
    canErase: boolean;
    files: SubmissionFile[];
}

interface Found {
    email: string;
    exact: Match[];
    text: Match[];
    more: boolean;
    mailLog: number;
}

interface Props {
    forms: FormRow[];
    can: { erase: boolean; mailLog: boolean };
}

function statusLabel(s: Match['status']): string {
    switch (s) {
        case 'new':
            return t('submissions.status.new');
        case 'read':
            return t('submissions.status.read');
        case 'done':
            return t('submissions.status.done');
    }
    return t('submissions.status.spam');
}

// post sends a JSON request and reads its JSON answer, or the first error.
async function post<T>(url: string, body: unknown): Promise<{ ok: true; data: T } | { ok: false; message: string }> {
    try {
        const res = await fetch(url, {
            method: 'POST',
            headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
            body: JSON.stringify(body),
        });
        if (!res.ok) {
            const problem = (await res.json().catch(() => ({}))) as {
                message?: string;
                errors?: Record<string, string[]>;
            };
            const first = problem.errors ? Object.values(problem.errors)[0]?.[0] : undefined;
            return { ok: false, message: first || problem.message || t('privacy.failed') };
        }
        return { ok: true, data: (await res.json()) as T };
    } catch {
        return { ok: false, message: t('privacy.failed') };
    }
}

// SubmissionsTool is the Submissions tool (ADR 0034, section 13): every
// form whose submissions the reader may read, with its counts, and Find a
// person, with export and erase (section 7). The address typed is sent in
// a request body, never in the address bar.
export default function SubmissionsTool({ forms, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/submissions/person`;
    const ids = useId();
    const [email, setEmail] = useState('');
    const [problem, setProblem] = useState('');
    const [busy, setBusy] = useState(false);
    const [found, setFound] = useState<Found | null>(null);
    const [chosen, setChosen] = useState<string[]>([]);
    const [erasing, setErasing] = useState(false);
    const [note, setNote] = useState('');
    const [noteError, setNoteError] = useState('');
    const [done, setDone] = useState('');
    const results = useRef<HTMLHeadingElement>(null);

    async function find(e: FormEvent) {
        e.preventDefault();
        setBusy(true);
        setProblem('');
        setDone('');
        const res = await post<Found>(base, { email });
        setBusy(false);
        if (!res.ok) {
            setFound(null);
            setProblem(res.message);
            return;
        }
        setFound(res.data);
        setChosen(res.data.exact.map((m) => m.id));
        requestAnimationFrame(() => results.current?.focus());
    }

    async function exportChosen() {
        if (!found) {
            return;
        }
        setProblem('');
        try {
            const res = await fetch(`${base}/export`, {
                method: 'POST',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-XSRF-TOKEN': xsrfToken(),
                },
                body: JSON.stringify({ email: found.email, ids: chosen }),
            });
            if (!res.ok) {
                const body = (await res.json().catch(() => ({}))) as { message?: string };
                setProblem(body.message || t('privacy.failed'));
                return;
            }
            const blob = await res.blob();
            const name =
                /filename="?([^";]+)"?/.exec(res.headers.get('Content-Disposition') ?? '')?.[1] ?? 'person-export.json';
            const href = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = href;
            a.download = name;
            document.body.append(a);
            a.click();
            a.remove();
            URL.revokeObjectURL(href);
            setDone(t('privacy.exported', { count: chosen.length }));
        } catch {
            setProblem(t('privacy.failed'));
        }
    }

    async function erase(e: FormEvent) {
        e.preventDefault();
        if (!found) {
            return;
        }
        setBusy(true);
        setNoteError('');
        const res = await post<{ submissions: number; other: number }>(`${base}/erase`, {
            email: found.email,
            ids: chosen,
            note,
        });
        setBusy(false);
        if (!res.ok) {
            setNoteError(res.message);
            return;
        }
        setErasing(false);
        setNote('');
        setFound(null);
        setChosen([]);
        setDone(
            t('privacy.erased', {
                count: res.data.submissions,
                n: formatNumber(res.data.submissions),
                log: formatNumber(res.data.other),
            }),
        );
    }

    const toggle = (id: string, on: boolean) => setChosen((c) => (on ? [...c, id] : c.filter((x) => x !== id)));
    const chosenMatches = found ? [...found.exact, ...found.text].filter((m) => chosen.includes(m.id)) : [];
    const blocked = chosenMatches.filter((m) => !m.canErase);
    const chosenHaveFiles = chosenMatches.some((m) => m.files.length > 0);
    const nothing = chosen.length === 0 && (found?.mailLog ?? 0) === 0;

    return (
        <Page
            width="wide"
            header={
                <PageHeader
                    title={<h1 className={pageTitleClass}>{t('privacy.title')}</h1>}
                    description={<p className="text-[13px] text-muted">{t('privacy.intro')}</p>}
                />
            }
        >
            <Head title={t('app.pageTitle', { title: t('privacy.title'), site: pannier.name })} />

            <section aria-labelledby={`${ids}-forms`} className={`${cardClass} mb-6`}>
                <h2 id={`${ids}-forms`} className="border-b border-line px-4 py-3 text-[14px] font-semibold">
                    {t('privacy.forms')}
                </h2>
                {forms.length === 0 ? (
                    <EmptyState icon={Inbox} title={t('privacy.noForms')}>
                        {t('privacy.noFormsHint')}
                    </EmptyState>
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-[12px] text-muted">
                                    <th scope="col" className="px-4 py-2 text-start font-medium">
                                        {t('privacy.colForm')}
                                    </th>
                                    <th scope="col" className="px-4 py-2 text-end font-medium">
                                        {t('privacy.colNew')}
                                    </th>
                                    <th scope="col" className="px-4 py-2 text-end font-medium">
                                        {t('privacy.colTotal')}
                                    </th>
                                    <th scope="col" className="px-4 py-2 text-end font-medium">
                                        {t('privacy.colSpam')}
                                    </th>
                                    <td className="w-8" />
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {forms.map((f) => (
                                    // The whole row opens the form's submissions, as a
                                    // collection's rows open their records.
                                    <tr key={f.id} className="relative hover:bg-hover/50">
                                        <th scope="row" className="px-4 py-2 text-start font-medium">
                                            <Link
                                                href={f.href}
                                                className="rounded underline-offset-2 after:absolute after:inset-0 hover:underline"
                                            >
                                                {f.title}
                                            </Link>
                                        </th>
                                        <td className="px-4 py-2 text-end tabular-nums">
                                            {f.new > 0 ? <Badge tone="inverted">{formatNumber(f.new)}</Badge> : '0'}
                                        </td>
                                        <td className="px-4 py-2 text-end tabular-nums">{formatNumber(f.total)}</td>
                                        <td className="px-4 py-2 text-end text-muted tabular-nums">
                                            {formatNumber(f.spam)}
                                        </td>
                                        <td className="pe-3 text-subtle">
                                            <ChevronRight className="size-4" aria-hidden />
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </section>

            <section aria-labelledby={`${ids}-person`} className={`${cardClass} space-y-4 p-4`}>
                <div className="space-y-1">
                    <h2 id={`${ids}-person`} className="text-[14px] font-semibold">
                        {t('privacy.findTitle')}
                    </h2>
                    <p className="text-[13px] text-muted">{t('privacy.findIntro')}</p>
                </div>
                <form
                    onSubmit={find}
                    noValidate
                    className="grid gap-3 sm:grid-cols-[minmax(0,28rem)_auto] sm:items-start"
                >
                    <Field id={`${ids}-email`} label={t('privacy.email')} error={problem}>
                        <input
                            id={`${ids}-email`}
                            type="email"
                            autoComplete="off"
                            spellCheck={false}
                            className={inputClass}
                            value={email}
                            aria-invalid={problem ? true : undefined}
                            aria-describedby={describedBy(`${ids}-email`, undefined, problem)}
                            onChange={(e) => setEmail(e.target.value)}
                        />
                    </Field>
                    <Button
                        type="submit"
                        className="h-[34px] justify-self-start sm:mt-[25px]"
                        disabled={busy || email.trim() === ''}
                    >
                        <Search className="size-4" aria-hidden /> {t('privacy.find')}
                    </Button>
                </form>

                <div aria-live="polite" className="space-y-4">
                    {done && (
                        <p role="status" className="rounded-lg bg-success-soft px-3 py-2 text-[13px]">
                            {done}
                        </p>
                    )}
                    {found && (
                        <div className="space-y-4">
                            <h3 ref={results} tabIndex={-1} className="text-[13px] font-semibold outline-none">
                                {t('privacy.results', { email: found.email })}
                            </h3>
                            {[...found.exact, ...found.text].some((m) => m.files.length > 0) && <FilesWarning />}
                            <MatchList
                                title={t('privacy.exact', { count: found.exact.length })}
                                empty={t('privacy.exactNone')}
                                matches={found.exact}
                                chosen={chosen}
                                onToggle={toggle}
                            />
                            {found.text.length > 0 && (
                                <MatchList
                                    title={t('privacy.text', { count: found.text.length })}
                                    hint={t('privacy.textHint')}
                                    matches={found.text}
                                    chosen={chosen}
                                    onToggle={toggle}
                                />
                            )}
                            {found.more && <p className="text-[13px] text-muted">{t('privacy.more')}</p>}
                            {can.mailLog && (
                                <p className="text-[13px] text-muted">
                                    {t('privacy.mailLog', { count: found.mailLog, n: formatNumber(found.mailLog) })}
                                </p>
                            )}
                            <div className="flex flex-wrap gap-2">
                                <Button tone="secondary" onClick={exportChosen} disabled={chosen.length === 0}>
                                    <Download className="size-4" aria-hidden />
                                    {t('privacy.export', { count: chosen.length, n: formatNumber(chosen.length) })}
                                </Button>
                                {can.erase && (
                                    <Button
                                        tone="danger"
                                        onClick={() => setErasing(true)}
                                        disabled={nothing || blocked.length > 0}
                                    >
                                        <Trash2 className="size-4" aria-hidden />
                                        {t('privacy.erase')}
                                    </Button>
                                )}
                            </div>
                            {blocked.length > 0 && (
                                <p className="text-[13px] text-muted">
                                    {t('privacy.blocked', { form: blocked[0].formTitle })}
                                </p>
                            )}
                        </div>
                    )}
                </div>
            </section>

            <Dialog open={erasing} onClose={() => setErasing(false)} title={t('privacy.eraseTitle')}>
                <form onSubmit={erase} noValidate>
                    <div className="space-y-3 p-5">
                        <h2 className="text-[15px] font-semibold">{t('privacy.eraseTitle')}</h2>
                        <p className="text-[13px] text-muted">
                            {t('privacy.eraseBody', {
                                count: chosen.length,
                                n: formatNumber(chosen.length),
                                log: formatNumber(found?.mailLog ?? 0),
                            })}
                        </p>
                        {chosenHaveFiles && <p className="text-[13px] text-muted">{t('privacy.eraseFiles')}</p>}
                        <p className="text-[13px] text-muted">{t('privacy.eraseCannot')}</p>
                        <Field
                            id={`${ids}-note`}
                            label={t('privacy.note')}
                            help={t('privacy.noteHelp')}
                            error={noteError}
                            required
                        >
                            <textarea
                                id={`${ids}-note`}
                                rows={2}
                                maxLength={500}
                                className={inputClass}
                                value={note}
                                required
                                aria-invalid={noteError ? true : undefined}
                                aria-describedby={describedBy(`${ids}-note`, t('privacy.noteHelp'), noteError)}
                                onChange={(e) => setNote(e.target.value)}
                            />
                        </Field>
                    </div>
                    <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                        <Button tone="secondary" onClick={() => setErasing(false)}>
                            {t('common.cancel')}
                        </Button>
                        <Button type="submit" tone="danger" disabled={busy}>
                            {t('privacy.eraseConfirm')}
                        </Button>
                    </div>
                </form>
            </Dialog>
        </Page>
    );
}

function MatchList({
    title,
    hint,
    empty,
    matches,
    chosen,
    onToggle,
}: {
    title: string;
    hint?: string;
    empty?: string;
    matches: Match[];
    chosen: string[];
    onToggle: (id: string, on: boolean) => void;
}) {
    return (
        <fieldset className="space-y-2">
            <legend className="text-[13px] font-medium">{title}</legend>
            {hint && <p className="text-[13px] text-muted">{hint}</p>}
            {matches.length === 0 ? (
                <p className="text-[13px] text-muted">{empty}</p>
            ) : (
                <ul className="divide-y divide-line rounded-lg border border-line">
                    {matches.map((m) => (
                        <li key={m.id} className="flex flex-wrap items-center gap-3 px-3 py-2 text-[13px]">
                            <input
                                id={`match-${m.id}`}
                                type="checkbox"
                                className="size-4 accent-[var(--accent)]"
                                checked={chosen.includes(m.id)}
                                onChange={(e) => onToggle(m.id, e.target.checked)}
                            />
                            <label htmlFor={`match-${m.id}`} className="min-w-0 flex-1">
                                {t('privacy.match', { form: m.formTitle, date: formatDate(m.createdAt) })}
                            </label>
                            <Badge tone={m.status === 'spam' ? 'danger' : 'neutral'}>{statusLabel(m.status)}</Badge>
                            <Link href={m.href} className="text-accent-text hover:underline">
                                {t('privacy.open')}
                            </Link>
                            {m.files.length > 0 && (
                                <div className="w-full ps-7">
                                    <SubmissionFiles files={m.files} />
                                </div>
                            )}
                        </li>
                    ))}
                </ul>
            )}
        </fieldset>
    );
}

SubmissionsTool.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;
