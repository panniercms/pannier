import { Head, Link, router, usePage } from '@inertiajs/react';
import {
    ArrowLeft,
    CalendarPlus,
    Check,
    Copy,
    Link2,
    Plus,
    RefreshCw,
    RotateCw,
    Rss,
    Search,
    Trash2,
} from 'lucide-react';
import { useRef, useState, type FormEvent } from 'react';

import Studio from '@/components/Studio';
import { useToast } from '@/components/Toasts';
import {
    Badge,
    Button,
    cardClass,
    CardHeader,
    ConfirmDialog,
    describedBy,
    Dialog,
    EmptyState,
    Field,
    inputClass,
    Page,
    PageHeader,
    pageTitleClass,
    searchInputClass,
} from '@/components/ui';
import { display, formatDate } from '@/lib/format';
import { formatNumber, t, type MessageKey } from '@/lib/i18n';
import type { Permission, SharedProps, TimelineLane } from '@/types';

// CalendarSync is a timeline collection's calendar sync (ADR 0050;
// docs/calendar-sync.md), opened from the timeline's toolbar: the iCal
// feeds of the collection and of each lane, whose private addresses
// calendar apps and booking sites subscribe to, and the calendars each
// lane imports, whose dates are blocked. A feed's address is shown once,
// when it is made or rotated, as an API token is. A seed's calendar may
// come without an address (ADR 0055): it is never fetched until someone
// gives it one.

interface FeedRow {
    id: string;
    lane: string;
    readsAs: string;
    roleLabel: string;
    hint: string;
    createdAt: string;
    rotatedAt: string | null;
    lastReadAt: string | null;
}

interface ImportRow {
    id: string;
    lane: string;
    name: string;
    urlMasked: string;
    hasAddress: boolean;
    fetchedAt: string | null;
    copiedAt: string | null;
    error: string | null;
    errorDetail: string | null;
    events: number;
    recurring: number;
    skipped: number;
    unknownZone: number;
}

interface Props {
    collection: { name: string; label: string; singular: string; laneLabel: string; laneField: string };
    // lanes are the first lanes, or those the search finds, and every lane
    // with a feed or calendar; lanesCut says the first ones were not all.
    lanes: TimelineLane[];
    lanesCut: boolean;
    search: string;
    feedsOn: boolean;
    importsOn: boolean;
    feeds: FeedRow[];
    roles: { name: string; label: string }[];
    defaultRole: string;
    imports: ImportRow[];
    can: { update: Permission };
}

// The page's flash, which history does not keep: a feed's new address,
// shown once.
interface Flash {
    calendarAddress?: { feed: string; url: string };
}

// The reasons a fetch fails, as the server codes them.
const fetchErrors: Record<string, MessageKey> = {
    scheme: 'calendars.error.scheme',
    blocked_address: 'calendars.error.blocked_address',
    redirect: 'calendars.error.redirect',
    status: 'calendars.error.status',
    too_large: 'calendars.error.too_large',
    timeout: 'calendars.error.timeout',
    network: 'calendars.error.network',
    not_calendar: 'calendars.error.not_calendar',
    too_many: 'calendars.error.too_many',
    url_unreadable: 'calendars.error.url_unreadable',
    malformed: 'calendars.error.malformed',
    not_saved: 'calendars.error.not_saved',
};

export default function CalendarSync(props: Props) {
    const { collection, lanes, feeds, imports, can } = props;
    const page = usePage<SharedProps>();
    const { pannier } = page.props;
    const address = (page.flash as Flash | undefined)?.calendarAddress;
    const base = `${pannier.path}/collections/${collection.name}/calendar-sync`;
    const editing = can.update.allowed;
    const laneTitle = (id: string) => display(lanes.find((l) => l.id === id)?.title ?? null) || t('common.untitled');
    const [making, setMaking] = useState<string | null>(null);
    const [rotating, setRotating] = useState<FeedRow | null>(null);
    const [revoking, setRevoking] = useState<FeedRow | null>(null);
    const [adding, setAdding] = useState(false);
    const [removing, setRemoving] = useState<ImportRow | null>(null);
    const [addressing, setAddressing] = useState<ImportRow | null>(null);
    const [busy, setBusy] = useState(false);
    // Every request clears busy when it ends, whatever else it does then.
    const options = (onFinish?: () => void) => ({
        preserveScroll: true,
        onStart: () => setBusy(true),
        onFinish: () => {
            setBusy(false);
            onFinish?.();
        },
    });

    // The whole collection first, then each lane in the timeline's order.
    const feedLanes = [{ id: '', title: t('calendars.wholeCollection', { label: collection.label }) }, ...lanes];
    const byLane = new Map<string, ImportRow[]>();
    for (const im of imports) {
        byLane.set(im.lane, [...(byLane.get(im.lane) ?? []), im]);
    }

    return (
        <Page
            header={
                <PageHeader
                    back={
                        <Link
                            href={`${pannier.path}/collections/${collection.name}?view=timeline`}
                            className="-ms-1.5 grid size-7 shrink-0 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                            aria-label={t('calendars.back', { label: collection.label })}
                            title={t('calendars.back', { label: collection.label })}
                        >
                            <ArrowLeft className="size-4" aria-hidden />
                        </Link>
                    }
                    title={<h1 className={pageTitleClass}>{t('calendars.title')}</h1>}
                    description={t('calendars.intro', {
                        label: collection.label,
                        lane: collection.laneLabel.toLowerCase(),
                    })}
                />
            }
        >
            <Head
                title={t('app.pageTitle', {
                    title: t('calendars.pageTitle', { label: collection.label }),
                    site: pannier.name,
                })}
            />
            <div className="space-y-4">
                {address && <AddressOnce key={address.url} url={address.url} />}

                {(props.lanesCut || props.search !== '') && (
                    <LaneSearch
                        key={props.search}
                        base={base}
                        search={props.search}
                        lane={collection.laneLabel.toLowerCase()}
                    />
                )}

                {props.feedsOn && (
                    <section aria-labelledby="calendar-feeds" className={cardClass}>
                        <CardHeader>
                            <Rss className="size-4 text-subtle" aria-hidden />
                            <h2 id="calendar-feeds" className="text-[13px] font-medium">
                                {t('calendars.feeds')}
                            </h2>
                        </CardHeader>
                        <p className="px-4 pb-3 text-[13px] text-muted">{t('calendars.feedsIntro')}</p>
                        <ul className="divide-y divide-line/60 border-t border-line/60">
                            {feedLanes.map((lane) => {
                                const feed = feeds.find((f) => f.lane === lane.id);
                                const name = lane.id === '' ? display(lane.title) : laneTitle(lane.id);
                                return (
                                    <li
                                        key={lane.id || '-'}
                                        className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3"
                                    >
                                        <div className="min-w-0 flex-1 space-y-0.5">
                                            <p className="flex flex-wrap items-center gap-2">
                                                <span className="font-medium">{name}</span>
                                                {feed ? (
                                                    <Badge tone="success">{t('calendars.feedOn')}</Badge>
                                                ) : (
                                                    <Badge>{t('calendars.feedOff')}</Badge>
                                                )}
                                            </p>
                                            {feed && (
                                                <p className="text-[12px] text-muted">
                                                    {t('calendars.feedLine', {
                                                        role: feed.roleLabel,
                                                        hint: feed.hint,
                                                        date: formatDate(feed.rotatedAt ?? feed.createdAt),
                                                        read: feed.lastReadAt
                                                            ? formatDate(feed.lastReadAt)
                                                            : t('calendars.neverRead'),
                                                    })}
                                                </p>
                                            )}
                                        </div>
                                        {editing && (
                                            <div className="flex flex-wrap gap-2">
                                                {feed ? (
                                                    <>
                                                        <Button
                                                            size="sm"
                                                            tone="secondary"
                                                            onClick={() => setRotating(feed)}
                                                            aria-label={t('calendars.rotateFor', { name })}
                                                        >
                                                            <RotateCw className="size-4" aria-hidden />
                                                            {t('calendars.rotate')}
                                                        </Button>
                                                        <Button
                                                            size="sm"
                                                            tone="ghost"
                                                            onClick={() => setRevoking(feed)}
                                                            aria-label={t('calendars.revokeFor', { name })}
                                                        >
                                                            <Trash2 className="size-4" aria-hidden />
                                                            {t('calendars.revoke')}
                                                        </Button>
                                                    </>
                                                ) : (
                                                    <Button
                                                        size="sm"
                                                        tone="secondary"
                                                        onClick={() => setMaking(lane.id)}
                                                        aria-label={t('calendars.makeFor', { name })}
                                                    >
                                                        <Plus className="size-4" aria-hidden />
                                                        {t('calendars.make')}
                                                    </Button>
                                                )}
                                            </div>
                                        )}
                                    </li>
                                );
                            })}
                        </ul>
                    </section>
                )}

                {props.importsOn && (
                    <section aria-labelledby="calendar-imports" className={cardClass}>
                        <CardHeader>
                            <CalendarPlus className="size-4 text-subtle" aria-hidden />
                            <h2 id="calendar-imports" className="flex-1 text-[13px] font-medium">
                                {t('calendars.imports')}
                            </h2>
                            {editing && lanes.length > 0 && (
                                <Button size="sm" onClick={() => setAdding(true)}>
                                    <Plus className="size-4" aria-hidden />
                                    {t('calendars.add')}
                                </Button>
                            )}
                        </CardHeader>
                        <p className="px-4 pb-3 text-[13px] text-muted">
                            {t('calendars.importsIntro', { lane: collection.laneLabel.toLowerCase() })}
                        </p>
                        {imports.length === 0 ? (
                            <div className="border-t border-line/60">
                                <EmptyState icon={CalendarPlus} title={t('calendars.noImports')}>
                                    {t('calendars.noImportsHint')}
                                </EmptyState>
                            </div>
                        ) : (
                            <ul className="divide-y divide-line/60 border-t border-line/60">
                                {lanes
                                    .filter((l) => byLane.has(l.id))
                                    .map((lane) => (
                                        <li key={lane.id} className="px-4 py-3">
                                            <h3 className="text-[12px] font-semibold text-muted">
                                                {laneTitle(lane.id)}
                                            </h3>
                                            <ul className="mt-1 space-y-3">
                                                {(byLane.get(lane.id) ?? []).map((im) => (
                                                    <ImportItem
                                                        key={im.id}
                                                        im={im}
                                                        editing={editing}
                                                        busy={busy}
                                                        onFetch={() =>
                                                            router.post(`${base}/imports/${im.id}/fetch`, {}, options())
                                                        }
                                                        onRemove={() => setRemoving(im)}
                                                        onAddress={() => setAddressing(im)}
                                                    />
                                                ))}
                                            </ul>
                                        </li>
                                    ))}
                            </ul>
                        )}
                    </section>
                )}
            </div>

            <MakeFeedDialog
                lane={making}
                name={making === null ? '' : making === '' ? display(feedLanes[0]!.title) : laneTitle(making)}
                roles={props.roles}
                defaultRole={props.defaultRole}
                busy={busy}
                onClose={() => setMaking(null)}
                onMake={(readsAs) =>
                    router.post(
                        `${base}/feeds`,
                        { lane: making ?? '', reads_as: readsAs },
                        { ...options(), onSuccess: () => setMaking(null) },
                    )
                }
            />
            <ConfirmDialog
                open={rotating !== null}
                onClose={() => setRotating(null)}
                title={t('calendars.rotateTitle')}
                confirm={t('calendars.rotate')}
                tone="primary"
                busy={busy}
                onConfirm={() =>
                    rotating &&
                    router.post(
                        `${base}/feeds/${rotating.id}/rotate`,
                        {},
                        options(() => setRotating(null)),
                    )
                }
            >
                {t('calendars.rotateBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={revoking !== null}
                onClose={() => setRevoking(null)}
                title={t('calendars.revokeTitle')}
                confirm={t('calendars.revoke')}
                busy={busy}
                onConfirm={() =>
                    revoking &&
                    router.delete(
                        `${base}/feeds/${revoking.id}`,
                        options(() => setRevoking(null)),
                    )
                }
            >
                {t('calendars.revokeBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={removing !== null}
                onClose={() => setRemoving(null)}
                title={t('calendars.removeTitle', { name: removing?.name ?? '' })}
                confirm={t('calendars.remove')}
                busy={busy}
                onConfirm={() =>
                    removing &&
                    router.delete(
                        `${base}/imports/${removing.id}`,
                        options(() => setRemoving(null)),
                    )
                }
            >
                {t('calendars.removeBody')}
            </ConfirmDialog>
            <AddImportDialog
                open={adding}
                lanes={lanes}
                laneField={collection.laneField}
                busy={busy}
                onClose={() => setAdding(false)}
                onAdd={(values) =>
                    router.post(`${base}/imports`, values, { ...options(), onSuccess: () => setAdding(false) })
                }
            />
            <EditImportDialog
                im={addressing}
                busy={busy}
                onClose={() => setAddressing(null)}
                onSave={(values) =>
                    addressing &&
                    router.patch(`${base}/imports/${addressing.id}`, values, {
                        ...options(),
                        onSuccess: () => setAddressing(null),
                    })
                }
            />
        </Page>
    );
}

CalendarSync.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// LaneSearch finds a lane by name when the page does not list them all:
// it lists the first ones and every one with a feed or calendar, so those
// stay within reach, and a search lists the lanes it finds instead.
function LaneSearch({ base, search, lane }: { base: string; search: string; lane: string }) {
    const [value, setValue] = useState(search);
    const submit = (e: FormEvent) => {
        e.preventDefault();
        const q = value.trim();
        router.get(base, q ? { q } : {}, { preserveScroll: true });
    };
    return (
        <form role="search" onSubmit={submit} className={`${cardClass} space-y-2 px-4 py-3`}>
            <p id="calendar-lane-search-hint" className="text-[13px] text-muted">
                {t('calendars.lanesCut', { lane })}
            </p>
            <div className="flex flex-wrap items-center gap-2">
                <div className="relative min-w-48 flex-1">
                    <Search
                        className="pointer-events-none absolute top-1/2 start-2.5 size-4 -translate-y-1/2 text-subtle"
                        aria-hidden
                    />
                    <input
                        type="search"
                        aria-label={t('calendars.findLane')}
                        aria-describedby="calendar-lane-search-hint"
                        placeholder={t('calendars.findLane')}
                        value={value}
                        onChange={(e) => setValue(e.target.value)}
                        className={`${searchInputClass} h-8 pe-3 ps-8 text-[14px]`}
                    />
                </div>
                <Button size="sm" tone="secondary" type="submit">
                    {t('calendars.search')}
                </Button>
            </div>
        </form>
    );
}

// ImportItem is an imported calendar: its name and masked address, its
// last good copy and, when the last fetch failed, why. One without an
// address says so, and offers to give it one instead of a fetch.
function ImportItem({
    im,
    editing,
    busy,
    onFetch,
    onRemove,
    onAddress,
}: {
    im: ImportRow;
    editing: boolean;
    busy: boolean;
    onFetch: () => void;
    onRemove: () => void;
    onAddress: () => void;
}) {
    const reason = im.error
        ? t(fetchErrors[im.error] ?? 'calendars.error.network', { detail: im.errorDetail ?? '' })
        : '';
    return (
        <li className="flex flex-wrap items-start gap-x-4 gap-y-2">
            <div className="min-w-48 flex-1 space-y-0.5">
                <p className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{im.name}</span>
                    {!im.hasAddress ? (
                        <Badge tone="warning">{t('calendars.noAddress')}</Badge>
                    ) : im.error ? (
                        <Badge tone="danger">{t('calendars.failing')}</Badge>
                    ) : im.copiedAt ? (
                        <Badge tone="success">{t('calendars.upToDate')}</Badge>
                    ) : null}
                </p>
                {im.hasAddress ? (
                    <p className="truncate font-mono text-[12px] text-muted" title={im.urlMasked}>
                        {im.urlMasked}
                    </p>
                ) : (
                    <p className="text-[12px] text-muted">{t('calendars.noAddressLine')}</p>
                )}
                {(im.hasAddress || im.copiedAt) && (
                    <p className="text-[12px] text-muted">
                        {im.copiedAt
                            ? t('calendars.copyLine', { date: formatDate(im.copiedAt), count: formatNumber(im.events) })
                            : t('calendars.noCopy')}
                    </p>
                )}
                {im.recurring > 0 && (
                    <p className="text-[12px] text-muted">
                        {t('calendars.recurring', { count: formatNumber(im.recurring) })}
                    </p>
                )}
                {im.skipped > 0 && (
                    <p className="text-[12px] text-muted">
                        {t('calendars.skipped', { count: formatNumber(im.skipped) })}
                    </p>
                )}
                {im.unknownZone > 0 && (
                    <p className="text-[12px] text-muted">
                        {t('calendars.unknownZone', { count: formatNumber(im.unknownZone) })}
                    </p>
                )}
                {im.error && im.fetchedAt && (
                    <p role="status" className="text-[12px] text-danger">
                        {t('calendars.failedLine', { date: formatDate(im.fetchedAt), reason })}
                    </p>
                )}
            </div>
            {editing && (
                <div className="flex flex-wrap gap-2">
                    {im.hasAddress ? (
                        <Button
                            size="sm"
                            tone="secondary"
                            disabled={busy}
                            onClick={onFetch}
                            aria-label={t('calendars.fetchFor', { name: im.name })}
                        >
                            <RefreshCw className="size-4" aria-hidden />
                            {t('calendars.fetch')}
                        </Button>
                    ) : (
                        <Button
                            size="sm"
                            tone="secondary"
                            onClick={onAddress}
                            aria-label={t('calendars.giveAddressFor', { name: im.name })}
                        >
                            <Link2 className="size-4" aria-hidden />
                            {t('calendars.giveAddress')}
                        </Button>
                    )}
                    <Button
                        size="sm"
                        tone="ghost"
                        onClick={onRemove}
                        aria-label={t('calendars.removeFor', { name: im.name })}
                    >
                        <Trash2 className="size-4" aria-hidden />
                        {t('calendars.remove')}
                    </Button>
                </div>
            )}
        </li>
    );
}

// AddressOnce shows a feed's new address, once, to copy.
function AddressOnce({ url }: { url: string }) {
    const toast = useToast();
    const [copied, setCopied] = useState(false);
    const [failed, setFailed] = useState(false);
    const code = useRef<HTMLElement>(null);
    // When the browser will not copy (no permission, or no clipboard at
    // all), the address is selected to copy by hand, and the person told.
    function selectAddress() {
        const el = code.current;
        if (!el) {
            return;
        }
        el.focus();
        const range = document.createRange();
        range.selectNodeContents(el);
        const selection = window.getSelection();
        selection?.removeAllRanges();
        selection?.addRange(range);
    }
    function copy() {
        const failure = () => {
            setFailed(true);
            selectAddress();
            toast(t('calendars.copyFailed'), 'error');
        };
        try {
            if (!navigator.clipboard?.writeText) {
                failure();
                return;
            }
            navigator.clipboard.writeText(url).then(() => {
                setCopied(true);
                setFailed(false);
                toast(t('calendars.addressCopied'));
            }, failure);
        } catch {
            failure();
        }
    }
    return (
        <section
            aria-labelledby="calendar-address"
            className="space-y-2 rounded-xl bg-success-soft p-4 ring-1 ring-line"
        >
            <h2 id="calendar-address" className="text-[13px] font-semibold">
                {t('calendars.addressTitle')}
            </h2>
            <p className="text-[13px]">{t('calendars.addressOnce')}</p>
            <div className="flex flex-wrap gap-2">
                <code
                    ref={code}
                    data-testid="calendar-address"
                    tabIndex={0}
                    className="min-w-0 flex-1 overflow-x-auto rounded-md bg-surface px-2.5 py-1.5 font-mono text-[12px] whitespace-nowrap ring-1 ring-line"
                >
                    {url}
                </code>
                <Button tone="secondary" onClick={copy}>
                    {copied ? <Check className="size-4" aria-hidden /> : <Copy className="size-4" aria-hidden />}
                    {copied ? t('common.copied') : t('common.copy')}
                </Button>
            </div>
            {failed && (
                <p role="alert" className="text-[12px] text-danger">
                    {t('calendars.copyFailedHint')}
                </p>
            )}
            <p className="text-[12px] text-muted">{t('calendars.addressUsage')}</p>
        </section>
    );
}

// MakeFeedDialog makes a feed's address, reading as the role chosen.
function MakeFeedDialog({
    lane,
    name,
    roles,
    defaultRole,
    busy,
    onClose,
    onMake,
}: {
    lane: string | null;
    name: string;
    roles: { name: string; label: string }[];
    defaultRole: string;
    busy: boolean;
    onClose: () => void;
    onMake: (readsAs: string) => void;
}) {
    const { errors } = usePage<SharedProps>().props;
    const [role, setRole] = useState(defaultRole);
    // Set when the dialog opens, and kept through a refusal, which sends
    // the page's props again.
    const [openedFor, setOpenedFor] = useState<string | null>(null);
    if (lane !== openedFor) {
        setOpenedFor(lane);
        if (lane !== null) {
            setRole(defaultRole || roles[0]?.name || '');
        }
    }
    const error = errors?.reads_as;
    const laneError = errors?.lane;
    function submit(e: FormEvent) {
        e.preventDefault();
        onMake(role);
    }
    const title = t('calendars.makeTitle', { name });
    return (
        <Dialog open={lane !== null} onClose={onClose} title={title}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    {laneError && (
                        <p role="alert" className="text-[13px] text-danger">
                            {laneError}
                        </p>
                    )}
                    <Field
                        id="calendar-feed-role"
                        label={t('calendars.readsAs')}
                        help={t('calendars.readsAsHelp')}
                        error={error}
                    >
                        <select
                            id="calendar-feed-role"
                            className={inputClass}
                            value={role}
                            onChange={(e) => setRole(e.target.value)}
                            aria-invalid={error ? true : undefined}
                            aria-describedby={describedBy('calendar-feed-role', 'help', error)}
                        >
                            {roles.map((r) => (
                                <option key={r.name} value={r.name}>
                                    {r.label}
                                </option>
                            ))}
                        </select>
                    </Field>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy || role === ''}>
                        {t('calendars.make')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// AddImportDialog adds a calendar to a lane: its name and address.
function AddImportDialog({
    open,
    lanes,
    laneField,
    busy,
    onClose,
    onAdd,
}: {
    open: boolean;
    lanes: TimelineLane[];
    laneField: string;
    busy: boolean;
    onClose: () => void;
    onAdd: (values: { lane: string; name: string; url: string }) => void;
}) {
    const { errors } = usePage<SharedProps>().props;
    const [lane, setLane] = useState('');
    const [name, setName] = useState('');
    const [url, setUrl] = useState('');
    // Emptied when the dialog opens, and kept through a refusal, which
    // sends the page's props (and a new list of lanes) again.
    const [wasOpen, setWasOpen] = useState(false);
    if (open !== wasOpen) {
        setWasOpen(open);
        if (open) {
            setLane(lanes[0]?.id ?? '');
            setName('');
            setUrl('');
        }
    }
    const err = (k: string) => errors?.[k];
    const described = (k: string, help = false) =>
        describedBy(`calendar-import-${k}`, help ? 'help' : undefined, err(k));
    function submit(e: FormEvent) {
        e.preventDefault();
        onAdd({ lane, name, url });
    }
    return (
        <Dialog open={open} onClose={onClose} title={t('calendars.addTitle')}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{t('calendars.addTitle')}</h2>
                    <Field id="calendar-import-lane" label={laneField} error={err('lane')}>
                        <select
                            id="calendar-import-lane"
                            className={inputClass}
                            value={lane}
                            onChange={(e) => setLane(e.target.value)}
                            aria-invalid={err('lane') ? true : undefined}
                            aria-describedby={described('lane')}
                        >
                            {lanes.map((l) => (
                                <option key={l.id} value={l.id}>
                                    {display(l.title) || t('common.untitled')}
                                </option>
                            ))}
                        </select>
                    </Field>
                    <Field
                        id="calendar-import-name"
                        label={t('calendars.name')}
                        help={t('calendars.nameHelp')}
                        error={err('name')}
                    >
                        <input
                            id="calendar-import-name"
                            className={inputClass}
                            value={name}
                            maxLength={80}
                            onChange={(e) => setName(e.target.value)}
                            aria-invalid={err('name') ? true : undefined}
                            aria-describedby={described('name', true)}
                        />
                    </Field>
                    <Field
                        id="calendar-import-url"
                        label={t('calendars.url')}
                        help={t('calendars.urlHelp')}
                        error={err('url')}
                    >
                        <input
                            id="calendar-import-url"
                            type="url"
                            inputMode="url"
                            className={`${inputClass} font-mono`}
                            value={url}
                            onChange={(e) => setUrl(e.target.value)}
                            aria-invalid={err('url') ? true : undefined}
                            aria-describedby={described('url', true)}
                        />
                    </Field>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy}>
                        {t('calendars.addSave')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// EditImportDialog is an imported calendar's edit dialog: its name and its
// address, as when it was added. It opens from Give its address, for a
// seed's calendar made without one.
function EditImportDialog({
    im,
    busy,
    onClose,
    onSave,
}: {
    im: ImportRow | null;
    busy: boolean;
    onClose: () => void;
    onSave: (values: { name: string; url: string }) => void;
}) {
    const { errors } = usePage<SharedProps>().props;
    const [name, setName] = useState('');
    const [url, setUrl] = useState('');
    // Filled when the dialog opens, and kept through a refusal, which sends
    // the page's props again.
    const [openedFor, setOpenedFor] = useState<string | null>(null);
    const id = im?.id ?? null;
    if (id !== openedFor) {
        setOpenedFor(id);
        if (im) {
            setName(im.name);
            setUrl('');
        }
    }
    const err = (k: string) => errors?.[k];
    const described = (k: string) => describedBy(`calendar-edit-${k}`, 'help', err(k));
    function submit(e: FormEvent) {
        e.preventDefault();
        onSave({ name, url });
    }
    const title = t('calendars.editTitle', { name: im?.name ?? '' });
    return (
        <Dialog open={im !== null} onClose={onClose} title={title}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <Field
                        id="calendar-edit-name"
                        label={t('calendars.name')}
                        help={t('calendars.nameHelp')}
                        error={err('name')}
                    >
                        <input
                            id="calendar-edit-name"
                            className={inputClass}
                            value={name}
                            maxLength={80}
                            onChange={(e) => setName(e.target.value)}
                            aria-invalid={err('name') ? true : undefined}
                            aria-describedby={described('name')}
                        />
                    </Field>
                    <Field
                        id="calendar-edit-url"
                        label={t('calendars.url')}
                        help={t('calendars.urlHelp')}
                        error={err('url')}
                    >
                        <input
                            id="calendar-edit-url"
                            type="url"
                            inputMode="url"
                            className={`${inputClass} font-mono`}
                            value={url}
                            onChange={(e) => setUrl(e.target.value)}
                            aria-invalid={err('url') ? true : undefined}
                            aria-describedby={described('url')}
                        />
                    </Field>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy}>
                        {t('calendars.editSave')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}
