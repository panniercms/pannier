import { Link, usePage } from '@inertiajs/react';
import { Columns2, EyeOff, Globe, X } from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';

import { historyCauseKey, historyEventKey } from '@/lib/activity';
import { aiTaskNames, modelLabel } from '@/lib/ai';
import { liveEntry } from '@/lib/versions';
import { draftInfo, overdue, scheduleText, statusTitle } from '@/lib/drafts';
import { display, formatDate, timeAgo } from '@/lib/format';
import { formatList, formatLocale, formatNumber, t } from '@/lib/i18n';
import { historyActor } from '@/lib/jobs';
import { usePaths } from '@/lib/paths';
import { useRovingFocus } from '@/lib/roving';
import type {
    CollectionMeta,
    DocumentOwner,
    PannierRecord,
    HistoryEntry,
    PresencePerson,
    Schedule,
    SharedProps,
    UsedBy,
    FormSubmissions,
} from '@/types';

import { PeopleList } from './Presence';
import { PublishBadge } from './Publishing';
import { Trans } from './Trans';
import { Avatar, Badge, Button, IconButton, Tile, compactSelectClass } from './ui';

// The details rail is the editor's right column (ADR 0022): what the
// document is (its status, ID and versions), what points at it, and what
// changed lately, with the full history as a second view. On wide screens
// it sits beside the editor and is open unless closed; on narrower ones it
// slides over the editor, closed until asked for. Comments (ADR 0031,
// phase 3a) are a third view, with the number of open conversations on its
// tab.

export type RailView = 'details' | 'history' | 'comments';

const storageKey = 'pannier.rail';
// Tailwind's xl breakpoint, from which the rail sits beside the editor.
const wideQuery = '(min-width: 80rem)';

interface Saved {
    open?: boolean;
    view?: RailView;
}

function readSaved(): Saved {
    try {
        const saved = JSON.parse(localStorage.getItem(storageKey) ?? '{}') as Saved;
        return typeof saved === 'object' && saved !== null ? saved : {};
    } catch {
        return {};
    }
}

function save(change: Saved) {
    try {
        localStorage.setItem(storageKey, JSON.stringify({ ...readSaved(), ...change }));
    } catch {
        // Private windows and blocked storage forget the choice.
    }
}

function isWide(): boolean {
    return typeof window !== 'undefined' && window.matchMedia(wideQuery).matches;
}

function useWide(): boolean {
    const [wide, setWide] = useState(isWide);
    useEffect(() => {
        const media = window.matchMedia(wideQuery);
        const follow = () => setWide(media.matches);
        media.addEventListener('change', follow);
        return () => media.removeEventListener('change', follow);
    }, []);
    return wide;
}

// useRail returns whether the rail is open, which view it shows, and
// whether it sits beside the editor (wide) or over it. Each browser
// remembers the choice. An old version on view opens the history.
export function useRail(viewingVersion: boolean) {
    const wide = useWide();
    const [open, setOpenState] = useState(() => viewingVersion || (isWide() && readSaved().open !== false));
    const [view, setViewState] = useState<RailView>(() => {
        const saved = readSaved().view;
        return viewingVersion ? 'history' : saved === 'history' || saved === 'comments' ? saved : 'details';
    });
    // remember is false where the editor, not the user, closes it (the
    // side-by-side compare makes room), so their choice stays as it was.
    const setOpen = useCallback((next: boolean, remember = true) => {
        setOpenState(next);
        // Narrow screens always start closed, so only a wide screen's
        // choice is kept.
        if (remember && isWide()) {
            save({ open: next });
        }
    }, []);
    const setView = useCallback((next: RailView) => {
        setViewState(next);
        save({ view: next });
    }, []);
    const show = useCallback(
        (next: RailView) => {
            setView(next);
            setOpen(true);
        },
        [setOpen, setView],
    );

    // Over the editor, Escape closes it, unless a dialog or menu took the key.
    useEffect(() => {
        if (!open || wide) {
            return;
        }
        function onKey(e: KeyboardEvent) {
            if (e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog[open]')) {
                setOpenState(false);
            }
        }
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [open, wide]);

    return { open, setOpen, view, setView, show, wide };
}

export interface DetailsRailProps {
    collection: CollectionMeta;
    record: PannierRecord;
    history: HistoryEntry[];
    view: RailView;
    onView: (view: RailView) => void;
    onClose: () => void;
    // The version on view, 0 for the current one.
    viewing: number;
    deleted: boolean;
    // The latest save, which the editor shows, and the one the editor
    // started from: older when someone saved since.
    saved: number;
    base: number;
    stale: boolean;
    // The working copy is hidden from the user, who sees the published one.
    seesPublished: boolean;
    // "Compare with live" (ADR 0024, note of 2026-12-11), while the draft
    // differs from what the site shows and the user reads drafts.
    onCompareLive?: () => void;
    schedules: Schedule[];
    // Opens the schedule dialog, when the user may publish.
    onSchedule?: () => void;
    usedBy?: UsedBy;
    // "Search: n suggestions" (ADR 0033, note of 2026-12-10): the number of
    // the Search engines card's checks, null until they come, and what
    // opens the card at them.
    seo?: { count: number | null; failed: boolean; onOpen: () => void };
    // A form's submissions (ADR 0034).
    submissions?: FormSubmissions;
    // Who else has the document open (ADR 0028).
    people?: PresencePerson[];
    // The fields the collection puts in the sidebar, drawn by the editor
    // as part of its form, in RailSections; they go under the people.
    fields?: ReactNode;
    href: (n: number) => string;
    fieldLabel: (name: string) => string;
    // The Comments view and its count of open conversations, when the
    // user may read the document's comments.
    comments?: { open: number; view: ReactNode };
    // Who owns it (ADR 0043), and giving it to someone else.
    owner?: DocumentOwner | null;
    onOwner?: (id: string) => void;
    // The document's review (ADR 0031, phase 3b): its stage, approvals and
    // reviews, when its collection has a workflow.
    review?: ReactNode;
    // The releases that hold the document, and "Add to release…" (ADR
    // 0031, section 3), when the reader may read releases.
    releases?: ReactNode;
    // In Preview (EditorSplit): a column of its own beside the preview, or
    // over the end of the preview where there is no room for it. Without
    // it, the rail sits beside the form on wide screens and over the
    // editor on others.
    placement?: 'column' | 'over';
}

const railClass = {
    column: 'flex min-h-0 w-76 flex-col rounded-xl bg-surface shadow-card',
    over: 'absolute top-0 end-0 bottom-0 z-20 flex w-76 max-w-full flex-col rounded-xl bg-surface shadow-pop ring-1 ring-line',
    editor: 'fixed top-12 end-0 bottom-0 z-30 flex w-76 max-w-full flex-col bg-surface shadow-pop md:top-2 md:end-2 md:bottom-2 md:max-w-[calc(100%-1rem)] md:rounded-xl xl:sticky xl:top-4 xl:end-auto xl:bottom-auto xl:z-auto xl:max-h-[calc(100dvh-8.5rem)] xl:shrink-0 xl:shadow-card',
} as const;

export function DetailsRail(props: DetailsRailProps) {
    const { view, onView, onClose, history } = props;
    const views: { id: RailView; label: string }[] = [{ id: 'details', label: t('rail.details') }];
    if (history.length > 0) {
        views.push({ id: 'history', label: t('document.history') });
    }
    if (props.comments) {
        views.push({ id: 'comments', label: t('comments.tab') });
    }
    const shown = views.some((v) => v.id === view) ? view : 'details';
    const box = useRef<HTMLElement>(null);
    const placement = props.placement ?? 'editor';
    const wide = useWide();
    useOverEditor(box, onClose, placement === 'over' || (placement === 'editor' && !wide));
    // One Tab stop for the tabs; the arrow keys switch between them.
    const tabs = useRovingFocus<HTMLDivElement>({ activate: true });
    return (
        <aside ref={box} aria-label={t('rail.label')} className={railClass[placement]}>
            <div className="flex h-12 shrink-0 items-center gap-1 px-3 pt-1">
                <div
                    ref={tabs.ref}
                    role="tablist"
                    aria-label={t('rail.label')}
                    onKeyDown={tabs.onKeyDown}
                    onFocus={tabs.onFocus}
                    className="flex flex-1 items-center gap-0.5"
                >
                    {views.map((v) => (
                        <button
                            key={v.id}
                            type="button"
                            role="tab"
                            id={`rail-tab-${v.id}`}
                            aria-selected={shown === v.id}
                            aria-controls="rail-panel"
                            onClick={() => onView(v.id)}
                            aria-label={
                                v.id === 'comments' && props.comments && props.comments.open > 0
                                    ? t('comments.tabCount', { count: props.comments.open })
                                    : undefined
                            }
                            className={`inline-flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-[13px] font-medium transition-colors ${
                                shown === v.id
                                    ? 'relative text-fg after:absolute after:inset-x-2.5 after:bottom-0 after:h-0.5 after:rounded-full after:bg-current'
                                    : 'text-muted hover:text-fg'
                            }`}
                        >
                            {v.label}
                            {v.id === 'comments' && props.comments && props.comments.open > 0 && ' '}
                            {v.id === 'comments' && props.comments && props.comments.open > 0 && (
                                <span className="inline-grid h-4 min-w-4 place-items-center rounded bg-accent px-1 text-[10px] font-semibold text-accent-fg tabular-nums">
                                    {props.comments.open}
                                </span>
                            )}
                        </button>
                    ))}
                </div>
                <IconButton icon={X} label={t('rail.close')} onClick={onClose} />
            </div>
            <div
                id="rail-panel"
                role="tabpanel"
                aria-labelledby={`rail-tab-${shown}`}
                className="scrollbar-thin min-h-0 flex-1 overflow-y-auto"
            >
                {shown === 'history' ? (
                    <HistoryView {...props} />
                ) : shown === 'comments' ? (
                    props.comments?.view
                ) : (
                    <DetailsView {...props} />
                )}
            </div>
        </aside>
    );
}

// useOverEditor looks after focus while the rail lies over the editor, on
// screens too narrow to put it beside: it takes focus when it opens and
// gives it back when it closes, and it closes when focus moves to
// something it covers, so the focused element is never hidden behind it
// (WCAG 2.4.11).
function useOverEditor(box: RefObject<HTMLElement | null>, onClose: () => void, over: boolean) {
    const close = useRef(onClose);
    close.current = onClose;
    useEffect(() => {
        if (!over) {
            return;
        }
        const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
        if (!box.current?.contains(document.activeElement)) {
            box.current?.querySelector<HTMLElement>('[role=tab][aria-selected=true]')?.focus({ preventScroll: true });
        }
        function onFocusIn(e: FocusEvent) {
            const rail = box.current;
            const target = e.target;
            if (
                !rail ||
                !(target instanceof Element) ||
                rail.contains(target) ||
                target.closest('dialog, [role=menu]')
            ) {
                return;
            }
            const a = rail.getBoundingClientRect();
            const b = target.getBoundingClientRect();
            if (b.left < a.right && b.right > a.left && b.top < a.bottom && b.bottom > a.top) {
                close.current();
            }
        }
        // Escape closes it, unless a dialog or a menu took the key.
        function onKey(e: KeyboardEvent) {
            if (e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog[open], [role=menu]')) {
                close.current();
            }
        }
        document.addEventListener('focusin', onFocusIn);
        document.addEventListener('keydown', onKey);
        return () => {
            document.removeEventListener('focusin', onFocusIn);
            document.removeEventListener('keydown', onKey);
            // Closed from inside (Escape, the close button): back to where
            // it was opened from.
            const now = document.activeElement;
            if ((!now || now === document.body) && opener?.isConnected) {
                opener.focus({ preventScroll: true });
            }
        };
    }, [over, box]);
}

// RailSection is one part of the details view, under a small heading;
// a section of sidebar fields may have none.
export function RailSection({ title, action, children }: { title?: string; action?: ReactNode; children: ReactNode }) {
    return (
        <section aria-label={title || undefined} className="border-b border-line/60 px-4 py-3.5 last:border-b-0">
            {(title || action) && (
                <div className="mb-2 flex min-h-5 items-center justify-between gap-2">
                    <h3 className="text-[11px] font-medium tracking-wide text-subtle uppercase">{title}</h3>
                    {action}
                </div>
            )}
            {children}
        </section>
    );
}

const Section = RailSection;

// When renders a time as "3 min. ago", with the full date on hover.
function When({ at }: { at: string | null | undefined }) {
    if (!at) {
        return null;
    }
    return <span title={formatDate(at)}>{timeAgo(at)}</span>;
}

// The details view, section by section. Sections about the people working
// on the document go first, when there are any, then the sidebar fields,
// then Status.
function DetailsView(props: DetailsRailProps) {
    const { collection, deleted, viewing, stale, usedBy, history, people, fields } = props;
    const showStatus = viewing === 0 && !deleted && (collection.drafts || stale);
    return (
        <>
            {people && people.length > 0 && (
                <Section title={t('presence.peopleHere')}>
                    <PeopleList people={people} />
                </Section>
            )}
            {props.review && viewing === 0 && !deleted && <Section title={t('review.title')}>{props.review}</Section>}
            {props.releases && viewing === 0 && !deleted && (
                <Section title={t('releases.railTitle')}>{props.releases}</Section>
            )}
            {fields}
            {showStatus && <StatusSection {...props} />}
            <DocumentSection {...props} />
            {props.submissions && <SubmissionsSection submissions={props.submissions} />}
            {usedBy && <UsedBySection usedBy={usedBy} />}
            {history.length > 0 && <RecentSection {...props} />}
        </>
    );
}

function StatusSection({
    collection,
    record,
    base,
    stale,
    seesPublished,
    schedules,
    onSchedule,
    onCompareLive,
}: DetailsRailProps) {
    const info = draftInfo(record);
    return (
        <Section
            title={t('rail.status')}
            action={
                onSchedule && (
                    <Button size="sm" tone="ghost" onClick={onSchedule} className="-my-1 -me-1.5">
                        {schedules.length > 0 ? t('rail.changeSchedule') : t('rail.schedule')}
                    </Button>
                )
            }
        >
            <div className="space-y-1.5 text-[13px]">
                {collection.drafts && (
                    <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        {seesPublished ? (
                            <span title={statusTitle(info)} className="inline-flex">
                                <Badge tone="success">{t('document.published')}</Badge>
                            </span>
                        ) : (
                            <PublishBadge record={record} />
                        )}
                        <span className="text-muted">
                            {info._published_version ? (
                                <Trans
                                    k="rail.publishedVersion"
                                    params={{ version: info._published_version }}
                                    values={{ when: <When at={info._published_at} /> }}
                                />
                            ) : info._published_at ? (
                                <When at={info._published_at} />
                            ) : info._first_published_at ? (
                                t('rail.unpublished')
                            ) : (
                                t('rail.notPublished')
                            )}
                        </span>
                    </p>
                )}
                {onCompareLive && info._status === 'changed' && <CompareLiveButton onClick={onCompareLive} />}
                {/* The first publish, when the line above does not say it already. */}
                {collection.drafts && info._first_published_at && info._first_published_at !== info._published_at && (
                    <p className="text-muted">
                        <Trans k="rail.firstPublished" values={{ when: <When at={info._first_published_at} /> }} />
                    </p>
                )}
                {schedules.map((s) => (
                    <p
                        key={s.action}
                        className={s.error || overdue(s.at) ? 'text-danger' : 'text-muted'}
                        title={s.error ? t('drafts.scheduleFailed', { error: s.error }) : undefined}
                    >
                        {s.action === 'publish' && s.version
                            ? t('rail.publishesVersion', { version: s.version, date: formatDate(s.at) })
                            : scheduleText(s.action, s.at)}
                    </p>
                ))}
                {stale && <p className="font-medium text-warning">{t('document.basedOn', { base })}</p>}
            </div>
        </Section>
    );
}

// The ID is copied from the editor's More actions menu.
function DocumentSection({ collection, record, history, saved, owner, onOwner, seo }: DetailsRailProps) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    // History runs newest first, so the record's creation is last.
    const oldest = history[history.length - 1];
    const created = oldest?.op === 'create' ? oldest : undefined;
    const lastSave = history.find((v) => v.op === 'create' || v.op === 'update');
    return (
        <Section title={t('rail.document')}>
            {collection.single && <p className="mb-2 text-[13px] text-muted">{t('rail.single')}</p>}
            <dl className="grid grid-cols-[5.5rem_1fr] items-baseline gap-x-3 gap-y-1.5 text-[13px]">
                <dt className="text-muted">{t('rail.id')}</dt>
                <dd className="min-w-0 truncate font-mono text-[12px] select-all" title={record.id}>
                    {record.id}
                </dd>
                <dt className="text-muted">{t('rail.version')}</dt>
                {/* i18n-ignore: version number */}
                <dd className="tabular-nums">v{saved}</dd>
                <dt className="text-muted">{t('rail.created')}</dt>
                <dd className="min-w-0">
                    <When at={record._created_at} />
                    {created && <span className="text-muted"> · {historyActor(created)}</span>}
                </dd>
                <dt className="text-muted">{t('rail.lastSaved')}</dt>
                <dd className="min-w-0">
                    <When at={lastSave?.createdAt ?? record._updated_at} />
                    {lastSave && <span className="text-muted"> · {historyActor(lastSave)}</span>}
                </dd>
                {seo && (
                    <>
                        <dt className="text-muted">{t('rail.search')}</dt>
                        <dd className="min-w-0">
                            <button
                                type="button"
                                onClick={seo.onOpen}
                                className="inline-flex min-h-6 items-center rounded text-start text-accent-text underline-offset-2 hover:underline"
                            >
                                {seo.count !== null
                                    ? t('rail.searchSuggestions', { count: seo.count, n: formatNumber(seo.count) })
                                    : seo.failed
                                      ? t('rail.searchOpen')
                                      : t('rail.searchChecking')}
                            </button>
                        </dd>
                    </>
                )}
                {owner && (
                    <>
                        <dt className="text-muted">
                            {owner.change && onOwner ? (
                                <label htmlFor="rail-owner">{t('rail.owner')}</label>
                            ) : (
                                t('rail.owner')
                            )}
                        </dt>
                        <dd className="min-w-0">
                            {owner.change && onOwner ? (
                                <select
                                    id="rail-owner"
                                    value={owner.id}
                                    onChange={(e) => onOwner(e.target.value)}
                                    className={`${compactSelectClass} -my-1 w-full`}
                                >
                                    <option value="">{t('rail.ownerNobody')}</option>
                                    {owner.id !== '' && !owner.options?.some((o) => o.id === owner.id) && (
                                        <option value={owner.id}>{owner.name ?? owner.id}</option>
                                    )}
                                    {owner.options?.map((o) => (
                                        <option key={o.id} value={o.id}>
                                            {o.name}
                                        </option>
                                    ))}
                                </select>
                            ) : (
                                <span className="truncate" title={owner.reason}>
                                    {owner.name ?? t('rail.ownerNobody')}
                                    {/* Why it cannot be changed here, for screen readers too. */}
                                    {owner.reason && <span className="sr-only"> {owner.reason}</span>}
                                </span>
                            )}
                        </dd>
                    </>
                )}
            </dl>
            {pannier.tools.activity && (
                <Link
                    href={`${paths.activity}?${new URLSearchParams({ subject: collection.name, subject_id: record.id })}`}
                    className="mt-2 inline-block text-[13px] text-accent-text hover:underline"
                >
                    {t('rail.activity')}
                </Link>
            )}
        </Section>
    );
}

// SubmissionsSection is "42 submissions, 3 new" on a form, linking to them.
function SubmissionsSection({ submissions }: { submissions: FormSubmissions }) {
    const total = submissions.total ?? 0;
    const fresh = submissions.new ?? 0;
    return (
        <Section title={t('rail.submissions')}>
            <p className="text-[13px] text-muted">
                {total === 0 ? t('rail.noSubmissions') : t('rail.submissionsCount', { count: total, new: fresh })}
            </p>
            {submissions.canRead && (
                <Link
                    href={submissions.href}
                    className="mt-1.5 inline-block text-[13px] text-accent-text hover:underline"
                >
                    {t('rail.viewSubmissions')}
                </Link>
            )}
        </Section>
    );
}

function UsedBySection({ usedBy }: { usedBy: UsedBy }) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const more = usedBy.total - usedBy.records.length;
    return (
        <Section title={t('rail.usedBy')}>
            {usedBy.records.length === 0 ? (
                <p className="text-[13px] text-muted">{t('rail.nothingLinks')}</p>
            ) : (
                <ul className="-mx-2 space-y-0.5">
                    {usedBy.records.map((r) => {
                        const c = pannier.collections.find((c) => c.name === r.collection);
                        const label = c?.label ?? r.collection;
                        return (
                            <li key={`${r.collection}:${r.id}`}>
                                <Link
                                    href={paths.document(r.collection, r.id)}
                                    className="flex h-8 items-center gap-2 rounded-md px-2 text-[13px] transition-colors hover:bg-hover"
                                    title={c?.singular ?? label}
                                >
                                    <Tile name={r.collection} label={label} size="sm" />
                                    <span className="min-w-0 flex-1 truncate">
                                        {display(r.title) || t('common.untitled')}
                                    </span>
                                </Link>
                            </li>
                        );
                    })}
                </ul>
            )}
            {more > 0 && <p className="mt-1.5 text-[12px] text-muted">{t('rail.andMore', { count: more })}</p>}
        </Section>
    );
}

function RecentSection({ history, fieldLabel, onView }: DetailsRailProps) {
    return (
        <Section
            title={t('rail.recent')}
            action={
                history.length > 3 && (
                    <Button size="sm" tone="ghost" onClick={() => onView('history')} className="-my-1 -me-1.5">
                        {t('rail.seeAll')}
                    </Button>
                )
            }
        >
            <ol className="space-y-2.5">
                {history.slice(0, 3).map((v) => (
                    <li key={v.number} className="flex items-start gap-2.5 text-[13px]">
                        <Avatar name={v.actor} kind={v.actorKind} size="sm" />
                        <p className="min-w-0 flex-1">
                            <span className="font-medium">{historyActor(v)}</span>{' '}
                            <span className="text-muted">{entryText(v, fieldLabel)}</span>
                            <span className="block text-[12px] text-subtle">
                                {/* i18n-ignore: version number */}
                                <span className="tabular-nums">v{v.number}</span> · <When at={v.createdAt} />
                            </span>
                        </p>
                    </li>
                ))}
            </ol>
        </Section>
    );
}

function entryText(v: HistoryEntry, fieldLabel: (name: string) => string): string {
    // A version saved for a reason (ADR 0052) says that instead.
    const cause = historyCauseKey(v);
    if (cause) {
        return t(cause, {
            number: v.cause?.restoredFrom ?? 0,
            title: v.cause?.original || t('activity.untitled'),
            release: v.cause?.releaseTitle ?? '',
            model: modelLabel(v.cause?.ai?.model ?? ''),
            tasks: formatList(aiTaskNames(v.cause?.ai?.tasks ?? [])),
        });
    }
    if (v.op === 'update' && v.changed.length === 0) {
        // Every change was to fields the role hides (ADR 0043).
        return t('history.hiddenChanges');
    }
    return v.op === 'update'
        ? t('history.changed', { fields: formatList(v.changed.map(fieldLabel)) })
        : t(`history.op.${v.op}`);
}

// CompareLiveButton starts comparing the draft with the live version.
function CompareLiveButton({ onClick }: { onClick: () => void }) {
    return (
        <button
            type="button"
            onClick={onClick}
            className="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[13px] font-medium text-accent-text hover:bg-accent-soft"
        >
            <Columns2 className="size-3.5" aria-hidden />
            {t('compare.withLive')}
        </button>
    );
}

// HistoryView lists every version by day, each in a row of its own so no
// number seems to be missing: a save with who made it and what it changed, a
// publish as one line. The publish the site shows is marked Live, and the
// latest save Draft until it is published; without drafts it is Current. The
// one on view, or the latest save, is selected.
function HistoryView({
    collection,
    record,
    history,
    viewing,
    deleted,
    saved,
    href,
    fieldLabel,
    onCompareLive,
}: DetailsRailProps) {
    const published = collection.drafts ? (draftInfo(record)._published_version ?? null) : null;
    const live = published === null ? 0 : liveEntry(history, published);
    const groups: { day: string; entries: HistoryEntry[] }[] = [];
    for (const v of history) {
        const day = dayLabel(v.createdAt);
        const last = groups[groups.length - 1];
        if (last && last.day === day) {
            last.entries.push(v);
        } else {
            groups.push({ day, entries: [v] });
        }
    }
    const changesOnly = history.some((v) => v.changesOnly);
    return (
        <div className="p-2">
            {changesOnly && <p className="px-2 pt-2 pb-1 text-[12px] text-muted">{t('history.changesOnly')}</p>}
            <ol>
                {groups.map((g) => (
                    <li key={g.day}>
                        <p className="px-2 pt-2 pb-1 text-[11px] font-medium tracking-wide text-subtle uppercase">
                            {g.day}
                        </p>
                        <ol>
                            {g.entries.map((v) => {
                                const selected = viewing > 0 ? v.number === viewing : v.number === saved;
                                const event = v.op === 'publish' || v.op === 'unpublish';
                                const className = `flex gap-3 rounded-md px-2 transition-colors ${event ? 'py-1.5' : 'py-2'} ${
                                    selected ? 'bg-accent-soft' : v.changesOnly ? '' : 'hover:bg-hover'
                                }`;
                                const number = (
                                    <span
                                        className={`w-10 shrink-0 text-[15px] leading-5 font-semibold tracking-tight tabular-nums ${
                                            selected ? 'text-accent-text' : 'text-fg'
                                        }`}
                                    >
                                        {/* i18n-ignore: version number */}v{v.number}
                                    </span>
                                );
                                const liveBadge = v.number === live && !deleted && (
                                    <span title={t('history.liveTitle')} className="inline-flex">
                                        <Badge tone="success">{t('history.live')}</Badge>
                                    </span>
                                );
                                const EventIcon = v.op === 'publish' ? Globe : EyeOff;
                                const content = event ? (
                                    <>
                                        {number}
                                        <span className="flex min-w-0 flex-1 items-start gap-1.5 text-[12px] leading-5 text-muted">
                                            <span className="flex h-5 w-5 shrink-0 items-center justify-center">
                                                <EventIcon className="size-3.5" aria-hidden />
                                            </span>
                                            <span className="min-w-0 flex-1" title={formatDate(v.createdAt)}>
                                                {t(historyEventKey(v), {
                                                    actor: v.actor,
                                                    when: timeAgo(v.createdAt),
                                                    release: v.cause?.releaseTitle ?? '',
                                                })}
                                            </span>
                                            {liveBadge}
                                        </span>
                                    </>
                                ) : (
                                    <>
                                        {number}
                                        <span className="min-w-0 flex-1 text-[13px] leading-5">
                                            <span className="flex items-center gap-1.5">
                                                <Avatar name={v.actor} kind={v.actorKind} size="sm" />
                                                <span className="min-w-0 flex-1 truncate font-medium">
                                                    {historyActor(v)}
                                                </span>
                                                {v.number === saved && !deleted && !collection.drafts && (
                                                    <Badge tone="accent">{t('history.current')}</Badge>
                                                )}
                                                {v.number === saved &&
                                                    !deleted &&
                                                    collection.drafts &&
                                                    v.number !== published && (
                                                        <span title={t('drafts.title.draft')} className="inline-flex">
                                                            <Badge tone="warning">{t('drafts.status.draft')}</Badge>
                                                        </span>
                                                    )}
                                                {liveBadge}
                                            </span>
                                            <span className="mt-0.5 block truncate text-[12px] text-muted">
                                                {entryText(v, fieldLabel)}
                                            </span>
                                            <span
                                                className="mt-0.5 block text-[12px] text-subtle"
                                                title={formatDate(v.createdAt)}
                                            >
                                                {timeAgo(v.createdAt)}
                                            </span>
                                        </span>
                                    </>
                                );
                                return (
                                    <li key={v.number}>
                                        {/* A version that keeps changes only (ADR 0050) has no
                                        values to open: an entry, not a link. */}
                                        {v.changesOnly ? (
                                            <div className={className} aria-current={selected ? 'true' : undefined}>
                                                {content}
                                            </div>
                                        ) : (
                                            <Link
                                                href={href(v.number)}
                                                preserveScroll
                                                aria-current={selected ? 'true' : undefined}
                                                className={className}
                                            >
                                                {content}
                                            </Link>
                                        )}
                                        {/* Beside the link, not in it: a link holds no button. */}
                                        {v.number === live && !deleted && onCompareLive && (
                                            <div className="ps-15 pb-1">
                                                <CompareLiveButton onClick={onCompareLive} />
                                            </div>
                                        )}
                                    </li>
                                );
                            })}
                        </ol>
                    </li>
                ))}
            </ol>
        </div>
    );
}

function dayLabel(value: string): string {
    const d = new Date(value);
    const today = new Date();
    const yesterday = new Date();
    yesterday.setDate(today.getDate() - 1);
    if (d.toDateString() === today.toDateString()) {
        return t('history.today');
    }
    if (d.toDateString() === yesterday.toDateString()) {
        return t('history.yesterday');
    }
    return d.toLocaleDateString(formatLocale(), { day: 'numeric', month: 'long', year: 'numeric' });
}
