import { Link, router } from '@inertiajs/react';
import { Ban, CalendarRange, ChevronLeft, ChevronRight, RefreshCw } from 'lucide-react';
import {
    useEffect,
    useMemo,
    useRef,
    useState,
    type FormEvent,
    type KeyboardEvent,
    type PointerEvent as ReactPointerEvent,
} from 'react';

import { postAction } from '@/components/Actions';
import { fromLocalInput, toLocalInput } from '@/components/FieldInput';
import { optionLabel } from '@/components/MultiSelectInput';
import { useToast } from '@/components/Toasts';
import {
    Badge,
    Button,
    buttonClass,
    Dialog,
    EmptyState,
    Field,
    IconButton,
    inputClass,
    optionTone,
    type BadgeTone,
} from '@/components/ui';
import { agendaFree } from '@/components/agendaFree';
import { isRtl } from '@/lib/direction';
import { display } from '@/lib/format';
import { formatList, formatLocale, formatNumber, t } from '@/lib/i18n';
import { dayOf, localDay, visitView } from '@/lib/listView';
import { announce } from '@/lib/navigation';
import { usePaths } from '@/lib/paths';
import type {
    CollectionMeta,
    ListProps,
    TimelineBar,
    TimelineBlock,
    TimelineLane,
    TimelineMeta,
    TimelineProps,
} from '@/types';

// Timeline is a collection's timeline view (ADR 0050, section 4;
// docs/applications.md#views): its lanes down the side, two weeks across,
// and a bar per record from its start to its end, coloured by its status.
// It reads the records through the table's own list query, with the
// page's search and filters, so it shows exactly what the table would for
// those days.
//
// A bar opens its record in the usual editor. It moves to another day or
// lane by dragging, with Alt and the arrow keys (said aloud, as the
// dashboard's moves are), or with the Move to… form (M, or the context
// menu). Each move is an ordinary update, so a rule such as NoOverlap
// refuses it with its usual message. Below 640 px it is the day's agenda.

const DAY = 86_400_000;
// The height of one row of bars in a lane.
const ROW = 44;

// A day as "YYYY-MM-DD" is read in UTC, so adding days never meets a
// change of clocks.
function parseDay(day: string): number {
    const [y, m, d] = day.slice(0, 10).split('-').map(Number);
    return Date.UTC(y ?? 1970, (m ?? 1) - 1, d ?? 1);
}
function dayString(ms: number): string {
    return new Date(ms).toISOString().slice(0, 10);
}
function addDays(day: string, n: number): string {
    return dayString(parseDay(day) + n * DAY);
}
function daysBetween(a: string, b: string): number {
    return Math.round((parseDay(b) - parseDay(a)) / DAY);
}
function utcDate(day: string): Date {
    return new Date(parseDay(day));
}
function dayFormat(options: Intl.DateTimeFormatOptions) {
    return new Intl.DateTimeFormat(formatLocale(), { ...options, timeZone: 'UTC' });
}

// span is the days a bar covers, the last one excluded: with dates, from
// its start to its end (a stay's nights); with date-times, from the day it
// starts to the day after it ends, in the browser's time zone.
function span(bar: Pick<TimelineBar, 'start' | 'end'>, dateTime: boolean): { first: string; after: string } {
    const first = dateTime ? dayOf(bar.start) : bar.start.slice(0, 10);
    let after = dateTime ? addDays(dayOf(bar.end, true), 1) : bar.end.slice(0, 10);
    if (daysBetween(first, after) < 1) {
        after = addDays(first, 1);
    }
    return { first, after };
}

// shiftValue moves a start or end by days.
function shiftValue(value: string, days: number, dateTime: boolean): string {
    if (!dateTime) {
        return addDays(value, days);
    }
    return new Date(Date.parse(value) + days * DAY).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// datesOf says when a record runs, as "18 – 20 May" or with times.
function datesOf(bar: Pick<TimelineBar, 'start' | 'end'>, dateTime: boolean): string {
    try {
        if (dateTime) {
            const f = new Intl.DateTimeFormat(formatLocale(), { dateStyle: 'medium', timeStyle: 'short' });
            return f.formatRange(new Date(bar.start), new Date(bar.end));
        }
        return dayFormat({ day: 'numeric', month: 'short' }).formatRange(utcDate(bar.start), utcDate(bar.end));
    } catch {
        return `${bar.start} – ${bar.end}`;
    }
}

// The colours of a bar, by its badge tone: a badge's, a little stronger
// at the edge so a bar reads against the weekend's shading.
const barTones: Record<BadgeTone, string> = {
    neutral: 'bg-hover text-muted ring-line-strong',
    inverted: 'bg-accent text-accent-fg ring-accent',
    accent: 'bg-accent-soft text-accent-text ring-line-strong',
    success: 'bg-success-soft text-success ring-success/40',
    warning: 'bg-warning-soft text-warning ring-warning/40',
    danger: 'bg-danger-soft text-danger ring-danger/40',
};

interface Placed {
    bar: TimelineBar;
    // The imported calendar's range it stands for, when it is one: not a
    // record, so not a link and not focusable.
    block?: TimelineBlock;
    // The columns it covers, the last excluded, within the range.
    from: number;
    to: number;
    // Whether it starts before the range or ends after it.
    before: boolean;
    after: boolean;
    // Its row within the lane, when bars in one lane overlap.
    track: number;
    lane: number;
}

interface Move {
    start: string;
    end: string;
    lane: string;
}

interface Drag {
    id: string;
    x: number;
    y: number;
    // Pixels a day takes, and whether the page is right to left.
    column: number;
    rtl: boolean;
    lane: number;
    track: number;
    // Where each lane starts, from the top of the window.
    tops: number[];
    moved: boolean;
    days: number;
    to: number;
}

export default function Timeline({ collection, list }: { collection: CollectionMeta; list: ListProps }) {
    const meta = collection.timeline as TimelineMeta;
    const data = list.timeline as TimelineProps;
    const paths = usePaths();
    const toast = useToast();
    const today = localDay(new Date());
    const last = addDays(data.from, data.days - 1);
    const days = useMemo(
        () => Array.from({ length: data.days }, (_, i) => addDays(data.from, i)),
        [data.from, data.days],
    );
    const toneField = collection.fields.find((f) => f.name === meta.toneBy);
    const laneField = collection.fields.find((f) => f.name === meta.lanes);
    const singular = collection.singular;

    // Moves not yet saved, or saved and waiting for the page to reload.
    const [moves, setMoves] = useState<Record<string, Move>>({});
    useEffect(() => setMoves({}), [data]);
    const [busy, setBusy] = useState(false);
    const [active, setActive] = useState('');
    const [moving, setMoving] = useState<TimelineBar | null>(null);
    const [drag, setDrag] = useState<Drag | null>(null);
    const dragRef = useRef<Drag | null>(null);
    const suppressClick = useRef('');

    const bars = data.bars.map((b) => (moves[b.id] ? { ...b, ...moves[b.id] } : b));
    const lanes: TimelineLane[] = [...data.lanes];
    if (bars.some((b) => !b.lane)) {
        lanes.push({ id: '', title: t('timeline.noLane', { lane: meta.laneLabel.toLowerCase() }) });
    }
    const laneTitle = (lane: TimelineLane | undefined) => display(lane?.title ?? null) || t('common.untitled');

    // Each lane's bars, in rows so that overlapping bars do not cover each
    // other (a cancelled stay and the one that took its nights).
    const blocks = data.blocks ?? [];
    const layout: Placed[][] = lanes.map((lane, li) => {
        const out: Placed[] = [];
        const ends: number[] = [];
        const inLane = [
            ...bars.filter((b) => (b.lane || '') === lane.id).map((bar) => ({ bar, block: undefined })),
            ...blocks.filter((b) => b.lane === lane.id).map((block, i) => ({ bar: blockBar(block, i), block })),
        ]
            .map(({ bar, block }) => {
                const s = span(bar, meta.dateTime);
                return { bar, block, start: daysBetween(data.from, s.first), end: daysBetween(data.from, s.after) };
            })
            .filter((b) => b.end > 0 && b.start < data.days)
            .sort((a, b) => a.start - b.start || a.end - b.end);
        for (const b of inLane) {
            const from = Math.max(0, b.start);
            let track = ends.findIndex((end) => end <= from);
            if (track < 0) {
                track = ends.length;
                ends.push(0);
            }
            ends[track] = Math.min(data.days, b.end);
            out.push({
                bar: b.bar,
                block: b.block,
                from,
                to: Math.min(data.days, b.end),
                before: b.start < 0,
                after: b.end > data.days,
                track,
                lane: li,
            });
        }
        return out;
    });
    // The records, for the keyboard: a blocked range is not one.
    const placed = layout.map((lane) => lane.filter((p) => !p.block));
    const order = placed.flat();
    const current = order.find((p) => p.bar.id === active) ?? order[0];

    const range = (() => {
        try {
            return dayFormat({ day: 'numeric', month: 'long', year: 'numeric' }).formatRange(
                utcDate(data.from),
                utcDate(last),
            );
        } catch {
            return `${data.from} – ${last}`;
        }
    })();

    function go(from: string) {
        visitView((p) => p.set('from', from));
    }
    // The Monday of a day's week, as the server starts a range.
    const mondayOf = (day: string) => addDays(day, -((utcDate(day).getUTCDay() + 6) % 7));

    // detailsOf is what a bar says besides its text, for screen readers:
    // its lane, its dates and its status.
    function detailsOf(bar: TimelineBar): string {
        const lane = lanes.find((l) => l.id === (bar.lane || ''));
        const tone =
            toneField && typeof bar.tone === 'string' && bar.tone !== '' ? optionLabel(toneField, bar.tone) : '';
        return formatList(
            [laneTitle(lane), datesOf(bar, meta.dateTime), tone].filter((s) => s !== ''),
            'unit',
        );
    }

    function focusBar(id: string) {
        setActive(id);
        requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-bar="${CSS.escape(id)}"]`)?.focus());
    }

    // save moves bar and says what happened: aloud when it moved, in a
    // toast with the rule's message when it was refused. It answers the
    // form's errors, if any, for the Move to… dialog.
    async function save(bar: TimelineBar, next: Move): Promise<Record<string, string> | null> {
        if (busy) {
            return null;
        }
        setBusy(true);
        setMoves((m) => ({ ...m, [bar.id]: next }));
        const answer = await postAction(paths.timelineMove(collection.name, bar.id), { ...next });
        setBusy(false);
        if (!answer.ok) {
            setMoves((m) => {
                const rest = { ...m };
                delete rest[bar.id];
                return rest;
            });
            toast(answer.message, 'error');
            return answer.errors ?? null;
        }
        const lane = lanes.find((l) => l.id === next.lane);
        announce(
            t('timeline.moved', {
                title: display(bar.title) || t('common.untitled'),
                lane: laneTitle(lane),
                dates: datesOf(next, meta.dateTime),
            }),
        );
        router.reload({ only: ['list'] });
        return null;
    }

    // shift moves bar by days and lanes, from the keyboard or a drag.
    function shift(bar: TimelineBar, byDays: number, byLanes: number) {
        const at = lanes.findIndex((l) => l.id === (bar.lane || ''));
        const lane = lanes[at + byLanes];
        if (!lane || lane.id === '' || (byDays === 0 && byLanes === 0)) {
            return;
        }
        void save(bar, {
            start: shiftValue(bar.start, byDays, meta.dateTime),
            end: shiftValue(bar.end, byDays, meta.dateTime),
            lane: lane.id,
        });
        focusBar(bar.id);
    }

    function onBarKey(e: KeyboardEvent<HTMLElement>, p: Placed) {
        const rtl = isRtl(e.currentTarget);
        const back = e.key === (rtl ? 'ArrowRight' : 'ArrowLeft');
        const forward = e.key === (rtl ? 'ArrowLeft' : 'ArrowRight');
        const up = e.key === 'ArrowUp';
        const down = e.key === 'ArrowDown';
        if (e.key === 'Escape' && dragRef.current) {
            dragRef.current = null;
            setDrag(null);
            return;
        }
        if (e.altKey && !e.ctrlKey && !e.metaKey) {
            if (!data.canMove || !(back || forward || up || down)) {
                return;
            }
            e.preventDefault();
            shift(p.bar, back ? -1 : forward ? 1 : 0, up ? -1 : down ? 1 : 0);
            return;
        }
        if (e.ctrlKey || e.metaKey || e.altKey) {
            return;
        }
        if ((e.key === 'm' || e.key === 'M') && data.canMove) {
            e.preventDefault();
            setMoving(p.bar);
            return;
        }
        let next: Placed | undefined;
        const same = placed[p.lane] ?? [];
        const i = same.indexOf(p);
        if (back) {
            next = same[i - 1];
        } else if (forward) {
            next = same[i + 1];
        } else if (up || down) {
            for (let l = p.lane + (up ? -1 : 1); l >= 0 && l < placed.length; l += up ? -1 : 1) {
                const there = placed[l] ?? [];
                if (there.length > 0) {
                    next = there.reduce((a, b) => (Math.abs(b.from - p.from) < Math.abs(a.from - p.from) ? b : a));
                    break;
                }
            }
        } else if (e.key === 'Home') {
            next = order[0];
        } else if (e.key === 'End') {
            next = order[order.length - 1];
        } else {
            return;
        }
        e.preventDefault();
        if (next) {
            focusBar(next.bar.id);
        }
    }

    function onPointerDown(e: ReactPointerEvent<HTMLElement>, p: Placed) {
        if (!data.canMove || busy || e.button !== 0 || e.pointerType === 'touch') {
            return;
        }
        const body = e.currentTarget.closest<HTMLElement>('[data-lane-body]');
        if (!body) {
            return;
        }
        const tops = Array.from(document.querySelectorAll<HTMLElement>('[data-lane-body]')).map(
            (el) => el.getBoundingClientRect().top,
        );
        dragRef.current = {
            id: p.bar.id,
            x: e.clientX,
            y: e.clientY,
            column: body.getBoundingClientRect().width / data.days,
            rtl: isRtl(body),
            lane: p.lane,
            track: p.track,
            tops,
            moved: false,
            days: 0,
            to: p.lane,
        };
        e.currentTarget.setPointerCapture(e.pointerId);
    }

    function onPointerMove(e: ReactPointerEvent<HTMLElement>) {
        const d = dragRef.current;
        if (!d) {
            return;
        }
        const dx = e.clientX - d.x;
        if (!d.moved && Math.hypot(dx, e.clientY - d.y) < 5) {
            return;
        }
        let to = d.lane;
        for (let i = d.tops.length - 1; i >= 0; i--) {
            if (e.clientY >= (d.tops[i] ?? 0)) {
                to = i;
                break;
            }
        }
        if (lanes[to]?.id === '') {
            to = d.lane;
        }
        const next = { ...d, moved: true, days: Math.round((d.rtl ? -dx : dx) / d.column), to };
        dragRef.current = next;
        setDrag(next);
    }

    function onPointerUp(e: ReactPointerEvent<HTMLElement>, p: Placed) {
        const d = dragRef.current;
        dragRef.current = null;
        setDrag(null);
        if (!d?.moved) {
            return;
        }
        e.preventDefault();
        suppressClick.current = p.bar.id;
        shift(p.bar, d.days, d.to - d.lane);
    }

    const canMoveHint = data.canMove ? t('timeline.hint') : t('timeline.hintRead');

    return (
        <div className="group/timeline flex min-h-0 flex-col">
            <div className="hidden flex-wrap items-center gap-2 border-b border-line px-3 py-2 sm:flex">
                <Button size="sm" tone="secondary" onClick={() => go(mondayOf(today))}>
                    {t('timeline.today')}
                </Button>
                <div className="flex items-center">
                    <IconButton
                        icon={ChevronLeft}
                        label={t('timeline.previous')}
                        onClick={() => go(addDays(data.from, -data.days))}
                    />
                    <IconButton
                        icon={ChevronRight}
                        label={t('timeline.next')}
                        onClick={() => go(addDays(data.from, data.days))}
                    />
                </div>
                <h2 className="text-[14px] font-semibold tabular-nums" aria-live="polite">
                    {range}
                </h2>
                {data.calendarSync && (
                    <Link href={data.calendarSync} className={`ms-auto ${buttonClass('ghost', 'sm')}`}>
                        <RefreshCw className="size-4" aria-hidden />
                        {t('timeline.calendarSync')}
                    </Link>
                )}
            </div>
            {data.truncated && (
                <p role="status" className="border-b border-line bg-warning-soft px-3 py-2 text-[12px]">
                    {t('timeline.truncated', { count: formatNumber(data.bars.length) })}
                </p>
            )}
            {data.blocksTruncated && (
                <p role="status" className="border-b border-line bg-warning-soft px-3 py-2 text-[12px]">
                    {t('timeline.blocksTruncated', {
                        count: formatNumber(blocks.length),
                        lane: meta.laneLabel.toLowerCase(),
                    })}
                </p>
            )}
            {data.blocksFailed && (
                <p role="status" className="border-b border-line bg-warning-soft px-3 py-2 text-[12px]">
                    {t('timeline.blocksFailed')}
                </p>
            )}
            {lanes.length === 0 ? (
                <EmptyState
                    icon={CalendarRange}
                    title={t('timeline.noLanes', { lane: meta.laneLabel.toLowerCase() })}
                />
            ) : (
                <>
                    {/* With no bar to focus, the box itself takes focus, so the
                        keyboard can scroll its lanes (WCAG 2.1.1). */}
                    <div
                        className="scrollbar-thin hidden min-h-0 overflow-auto sm:block"
                        tabIndex={order.length === 0 ? 0 : undefined}
                        role={order.length === 0 ? 'region' : undefined}
                        aria-label={
                            order.length === 0 ? t('timeline.label', { label: collection.label, range }) : undefined
                        }
                    >
                        <div
                            role="group"
                            aria-label={t('timeline.label', { label: collection.label, range })}
                            aria-describedby="timeline-hint"
                            className="grid min-w-[56rem]"
                            style={{
                                gridTemplateColumns: `minmax(9rem, 12rem) repeat(${data.days}, minmax(3.25rem, 1fr))`,
                            }}
                        >
                            <div
                                aria-hidden
                                className="sticky start-0 top-0 z-20 border-e border-b border-line bg-surface px-3 py-2 text-[12px] font-medium text-muted"
                            >
                                {meta.laneLabel}
                            </div>
                            {days.map((day) => {
                                const d = utcDate(day);
                                const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
                                const isToday = day === today;
                                return (
                                    <div
                                        key={day}
                                        aria-hidden
                                        className={`sticky top-0 z-10 flex flex-col items-center border-b border-line py-1.5 text-[11px] leading-tight ${weekend ? 'bg-canvas' : 'bg-surface'}`}
                                    >
                                        <span className={isToday ? 'font-semibold text-fg' : 'text-muted'}>
                                            {dayFormat({ weekday: 'short' }).format(d)}
                                        </span>
                                        <span
                                            className={`mt-0.5 grid size-6 place-items-center rounded-full text-[12px] tabular-nums ${
                                                isToday ? 'bg-accent font-semibold text-accent-fg' : 'text-fg'
                                            }`}
                                        >
                                            {dayFormat({ day: 'numeric' }).format(d)}
                                        </span>
                                    </div>
                                );
                            })}
                            {lanes.map((lane, li) => {
                                const rows = Math.max(1, ...layout[li]!.map((p) => p.track + 1));
                                const id = `timeline-lane-${li}`;
                                return (
                                    <div key={lane.id || '-'} className="contents">
                                        <div
                                            id={id}
                                            className="sticky start-0 z-10 flex flex-col justify-center border-e border-b border-line bg-surface px-3 py-1.5"
                                        >
                                            <span className="truncate text-[13px] font-medium">{laneTitle(lane)}</span>
                                            {lane.note && (
                                                <span className="truncate text-[12px] text-muted">{lane.note}</span>
                                            )}
                                        </div>
                                        <div
                                            role="group"
                                            aria-labelledby={id}
                                            data-lane-body
                                            className="relative grid border-b border-line"
                                            style={{
                                                gridColumn: `2 / span ${data.days}`,
                                                gridTemplateColumns: `repeat(${data.days}, minmax(0, 1fr))`,
                                                gridTemplateRows: `repeat(${rows}, ${ROW}px)`,
                                            }}
                                        >
                                            {days.map((day, i) => {
                                                const d = utcDate(day);
                                                const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
                                                return (
                                                    <div
                                                        key={day}
                                                        aria-hidden
                                                        className={`relative ${weekend ? 'bg-canvas' : ''} ${i > 0 ? 'border-s border-line/60' : ''}`}
                                                        style={{ gridColumn: i + 1, gridRow: '1 / -1' }}
                                                    >
                                                        {day === today && (
                                                            <span className="absolute inset-y-0 start-1/2 w-px bg-accent" />
                                                        )}
                                                    </div>
                                                );
                                            })}
                                            {layout[li]!.filter((p) => p.block).map((p) => (
                                                <BlockedBar key={p.bar.id} p={p} dateTime={meta.dateTime} />
                                            ))}
                                            {placed[li]!.map((p) => {
                                                const tone =
                                                    typeof p.bar.tone === 'string' && p.bar.tone !== ''
                                                        ? optionTone(toneField, p.bar.tone)
                                                        : 'neutral';
                                                const dragging = drag?.id === p.bar.id && drag.moved ? drag : null;
                                                const dx = dragging
                                                    ? dragging.days * dragging.column * (dragging.rtl ? -1 : 1)
                                                    : 0;
                                                const dy = dragging
                                                    ? (dragging.tops[dragging.to] ?? 0) -
                                                      (dragging.tops[dragging.lane] ?? 0) -
                                                      dragging.track * ROW
                                                    : 0;
                                                const focusable = current?.bar.id === p.bar.id;
                                                return (
                                                    <Link
                                                        key={p.bar.id}
                                                        href={paths.document(collection.name, p.bar.id)}
                                                        data-bar={p.bar.id}
                                                        tabIndex={focusable ? 0 : -1}
                                                        aria-keyshortcuts={
                                                            data.canMove
                                                                ? 'Alt+ArrowLeft Alt+ArrowRight Alt+ArrowUp Alt+ArrowDown M'
                                                                : undefined
                                                        }
                                                        onFocus={() => setActive(p.bar.id)}
                                                        onKeyDown={(e) => onBarKey(e, p)}
                                                        onPointerDown={(e) => onPointerDown(e, p)}
                                                        onPointerMove={onPointerMove}
                                                        onPointerUp={(e) => onPointerUp(e, p)}
                                                        onPointerCancel={() => {
                                                            dragRef.current = null;
                                                            setDrag(null);
                                                        }}
                                                        onClick={(e) => {
                                                            if (suppressClick.current === p.bar.id) {
                                                                suppressClick.current = '';
                                                                e.preventDefault();
                                                            }
                                                        }}
                                                        onContextMenu={(e) => {
                                                            if (data.canMove) {
                                                                e.preventDefault();
                                                                setMoving(p.bar);
                                                            }
                                                        }}
                                                        draggable={false}
                                                        className={`relative z-[1] m-0.5 flex min-w-0 flex-col justify-center overflow-hidden rounded-md px-2 text-[12px] leading-tight ring-1 ring-inset select-none ${barTones[tone]} ${
                                                            p.before
                                                                ? 'rounded-s-none border-s-2 border-dashed border-current'
                                                                : ''
                                                        } ${p.after ? 'rounded-e-none border-e-2 border-dashed border-current' : ''} ${
                                                            dragging
                                                                ? 'z-30 cursor-grabbing shadow-pop'
                                                                : data.canMove
                                                                  ? 'cursor-grab'
                                                                  : ''
                                                        } ${moves[p.bar.id] && !dragging ? 'animate-pulse' : ''}`}
                                                        style={{
                                                            gridColumn: `${p.from + 1} / ${p.to + 1}`,
                                                            gridRow: p.track + 1,
                                                            transform: dragging
                                                                ? `translate(${dx}px, ${dy}px)`
                                                                : undefined,
                                                        }}
                                                    >
                                                        <span className="truncate font-medium">
                                                            {p.bar.text || display(p.bar.title) || t('common.untitled')}
                                                        </span>
                                                        {titleBesides(p.bar) && (
                                                            <span className="truncate font-mono text-[11px]">
                                                                {titleBesides(p.bar)}
                                                            </span>
                                                        )}
                                                        <span className="sr-only">{detailsOf(p.bar)}</span>
                                                    </Link>
                                                );
                                            })}
                                        </div>
                                    </div>
                                );
                            })}
                        </div>
                    </div>
                    <Agenda
                        collection={collection}
                        meta={meta}
                        data={data}
                        bars={bars}
                        lanes={lanes}
                        blocks={blocks}
                        today={today}
                        laneTitle={laneTitle}
                        onGo={go}
                        mondayOf={mondayOf}
                    />
                </>
            )}
            {/* The two weeks' count and the legend go with the bars: a phone
                shows the day instead, with its own sum. */}
            <div
                className={`flex-wrap items-center gap-x-4 gap-y-2 border-t border-line px-3 py-2 text-[12px] text-muted ${lanes.length === 0 ? 'flex' : 'hidden sm:flex'}`}
            >
                <p className="tabular-nums">
                    {t('timeline.count', {
                        count: data.total,
                        number: formatNumber(data.total),
                        singular: singular.toLowerCase(),
                        label: collection.label.toLowerCase(),
                    })}
                </p>
                {toneField && (toneField.options ?? []).length > 0 && (
                    <ul aria-label={toneField.label} className="flex flex-wrap items-center gap-1.5">
                        {(toneField.options ?? []).map((o) => (
                            <li key={o}>
                                <Badge tone={optionTone(toneField, o)}>{optionLabel(toneField, o)}</Badge>
                            </li>
                        ))}
                    </ul>
                )}
                {blocks.length > 0 && (
                    <p className="flex items-center gap-1.5">
                        <span
                            aria-hidden
                            className={`inline-block h-3 w-5 rounded-sm ring-1 ring-inset ${blockedClass}`}
                        />
                        {t('timeline.blockedLegend')}
                    </p>
                )}
                {/* The keys, read with the timeline by screen readers and
                    shown only while a bar has focus, never on a touch screen;
                    under the lanes, so showing them moves nothing. */}
                <p
                    id="timeline-hint"
                    className="sr-only ms-auto pointer-fine:group-has-[[aria-describedby=timeline-hint]:focus-within]/timeline:not-sr-only"
                >
                    {canMoveHint}
                </p>
            </div>
            <MoveDialog
                bar={moving}
                meta={meta}
                collection={collection}
                lanes={lanes.filter((l) => l.id !== '')}
                laneTitle={laneTitle}
                laneLabel={laneField?.label ?? meta.laneLabel}
                onClose={() => {
                    const id = moving?.id;
                    setMoving(null);
                    if (id) {
                        focusBar(id);
                    }
                }}
                onMove={async (next) => {
                    if (!moving) {
                        return null;
                    }
                    const errors = await save(moving, next);
                    if (!errors) {
                        const id = moving.id;
                        setMoving(null);
                        focusBar(id);
                    }
                    return errors;
                }}
            />
        </div>
    );
}

// Agenda is the timeline on a phone: one day, with who arrives, leaves and
// stays, and the lanes free that night. A record that leaves its lane free
// (a cancelled stay) is left out.
function Agenda({
    collection,
    meta,
    data,
    bars,
    lanes,
    blocks,
    today,
    laneTitle,
    onGo,
    mondayOf,
}: {
    collection: CollectionMeta;
    meta: TimelineMeta;
    data: TimelineProps;
    bars: TimelineBar[];
    lanes: TimelineLane[];
    blocks: TimelineBlock[];
    today: string;
    laneTitle: (lane: TimelineLane | undefined) => string;
    onGo: (from: string) => void;
    mondayOf: (day: string) => string;
}) {
    const paths = usePaths();
    const inRange = (day: string) => daysBetween(data.from, day) >= 0 && daysBetween(data.from, day) < data.days;
    const [day, setDay] = useState(() => (inRange(today) ? today : data.from));
    useEffect(() => {
        if (!inRange(day)) {
            setDay(inRange(today) ? today : data.from);
        }
        // Only when another range arrives.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [data.from]);

    function show(next: string) {
        setDay(next);
        if (!inRange(next)) {
            onGo(mondayOf(next));
        }
    }

    const occupying = bars.filter((b) => b.blocks);
    const spans = occupying.map((bar) => ({ bar, ...span(bar, meta.dateTime) }));
    const leavingDay = (bar: TimelineBar) => (meta.dateTime ? dayOf(bar.end, true) : bar.end.slice(0, 10));
    const arriving = spans.filter((s) => s.first === day);
    const leaving = occupying.filter((b) => leavingDay(b) === day);
    const staying = spans.filter((s) => s.first < day && day < s.after);
    const occupied = spans.filter((s) => s.first <= day && day < s.after);
    const taken = new Set(occupied.map((s) => s.bar.lane));
    const tonight = occupied.length;
    // A lane an imported calendar blocks tonight is not free.
    const blockedTonight = blocks.filter((b, i) => {
        const s = span(blockBar(b, i), meta.dateTime);
        return s.first <= day && day < s.after;
    });
    const blockedLanes = new Set(blockedTonight.map((b) => b.lane));
    const { free, unknown } = agendaFree(data, lanes, taken, blockedLanes);
    const freeUnknown = unknown !== null;
    const recordsCut = unknown === 'records';
    const laneOf = (bar: TimelineBar) => lanes.find((l) => l.id === (bar.lane || ''));

    const heading = dayFormat({ weekday: 'long', day: 'numeric', month: 'long' }).format(utcDate(day));
    const row = (bar: TimelineBar) => (
        <li key={bar.id}>
            <Link
                href={paths.document(collection.name, bar.id)}
                className="flex items-center justify-between gap-3 px-3 py-2.5 hover:bg-hover"
            >
                <span className="min-w-0">
                    <span className="block truncate text-[13px] font-medium">{laneTitle(laneOf(bar))}</span>
                    <span className="block truncate text-[12px] text-muted">
                        {bar.text || datesOf(bar, meta.dateTime)}
                    </span>
                </span>
                <span className="shrink-0 font-mono text-[11px] text-muted">
                    {bar.text ? titleBesides(bar) : display(bar.title)}
                </span>
            </Link>
        </li>
    );
    const section = (title: string, items: TimelineBar[]) => (
        <section aria-label={title} className="border-b border-line">
            <h3 className="bg-raised px-3 py-1.5 text-[12px] font-semibold text-muted">
                {t('timeline.sectionCount', { title, count: formatNumber(items.length) })}
            </h3>
            {items.length > 0 ? (
                <ul className="divide-y divide-line">{items.map(row)}</ul>
            ) : (
                <p className="px-3 py-2.5 text-[13px] text-muted">{t('timeline.none')}</p>
            )}
        </section>
    );

    return (
        <div className="min-h-0 overflow-y-auto sm:hidden">
            <div className="flex items-center gap-1 border-b border-line px-2 py-1.5">
                <Button size="sm" tone="secondary" disabled={day === today} onClick={() => show(today)}>
                    {t('timeline.today')}
                </Button>
                <h2 className="flex-1 text-center text-[14px] font-semibold" aria-live="polite">
                    {day === today ? t('timeline.todayIs', { day: heading }) : heading}
                </h2>
                <IconButton
                    icon={ChevronLeft}
                    label={t('timeline.previousDay')}
                    onClick={() => show(addDays(day, -1))}
                />
                <IconButton icon={ChevronRight} label={t('timeline.nextDay')} onClick={() => show(addDays(day, 1))} />
            </div>
            {section(
                t('timeline.arriving'),
                arriving.map((s) => s.bar),
            )}
            {section(t('timeline.leaving'), leaving)}
            {section(
                t('timeline.staying'),
                staying.map((s) => s.bar),
            )}
            {blockedTonight.length > 0 && (
                <section aria-label={t('timeline.blockedSection')} className="border-b border-line">
                    <h3 className="bg-raised px-3 py-1.5 text-[12px] font-semibold text-muted">
                        {t('timeline.sectionCount', {
                            title: t('timeline.blockedSection'),
                            count: formatNumber(blockedTonight.length),
                        })}
                    </h3>
                    <ul className="divide-y divide-line">
                        {blockedTonight.map((b, i) => (
                            <li key={`${b.sourceId}-${i}`} className="px-3 py-2.5">
                                <span className="block truncate text-[13px] font-medium">
                                    {laneTitle(lanes.find((l) => l.id === b.lane))}
                                </span>
                                <span className="block truncate text-[12px] text-muted">
                                    {t('timeline.blocked', { source: b.source })} · {datesOf(b, meta.dateTime)}
                                </span>
                            </li>
                        ))}
                    </ul>
                </section>
            )}
            <section aria-label={t('timeline.free')}>
                <h3 className="bg-raised px-3 py-1.5 text-[12px] font-semibold text-muted">
                    {freeUnknown
                        ? t('timeline.free')
                        : t('timeline.sectionCount', { title: t('timeline.free'), count: formatNumber(free.length) })}
                </h3>
                {freeUnknown ? (
                    <p className="px-3 py-2.5 text-[13px] text-muted">
                        {t(recordsCut ? 'timeline.freeUnknownRecords' : 'timeline.freeUnknown')}
                    </p>
                ) : free.length > 0 ? (
                    <ul className="divide-y divide-line">
                        {free.map((lane) => (
                            <li key={lane.id} className="px-3 py-2.5">
                                <span className="block truncate text-[13px] font-medium">{laneTitle(lane)}</span>
                                {lane.note && (
                                    <span className="block truncate text-[12px] text-muted">{lane.note}</span>
                                )}
                            </li>
                        ))}
                    </ul>
                ) : (
                    <p className="px-3 py-2.5 text-[13px] text-muted">{t('timeline.none')}</p>
                )}
            </section>
            {/* The day's sum, in place of the two weeks' count and the
                legend of bars a phone does not show. */}
            <p className="border-t border-line px-3 py-2 text-[12px] text-muted tabular-nums">
                {freeUnknown
                    ? t('timeline.tonightStaying', { staying: formatNumber(tonight) })
                    : t('timeline.tonight', { staying: formatNumber(tonight), free: formatNumber(free.length) })}
            </p>
            {data.calendarSync && (
                <div className="border-t border-line px-3 py-2">
                    <Link href={data.calendarSync} className={buttonClass('ghost', 'sm')}>
                        <RefreshCw className="size-4" aria-hidden />
                        {t('timeline.calendarSync')}
                    </Link>
                </div>
            )}
        </div>
    );
}

// MoveDialog is the Move to… form: a bar's start, end and lane, the same
// move as a drag or the arrow keys, for anyone who does not drag.
function MoveDialog({
    bar,
    meta,
    collection,
    lanes,
    laneTitle,
    laneLabel,
    onClose,
    onMove,
}: {
    bar: TimelineBar | null;
    meta: TimelineMeta;
    collection: CollectionMeta;
    lanes: TimelineLane[];
    laneTitle: (lane: TimelineLane | undefined) => string;
    laneLabel: string;
    onClose: () => void;
    onMove: (next: Move) => Promise<Record<string, string> | null>;
}) {
    const [start, setStart] = useState('');
    const [end, setEnd] = useState('');
    const [lane, setLane] = useState('');
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [busy, setBusy] = useState(false);
    useEffect(() => {
        if (bar) {
            setStart(meta.dateTime ? toLocalInput(bar.start) : bar.start);
            setEnd(meta.dateTime ? toLocalInput(bar.end) : bar.end);
            setLane(bar.lane);
            setErrors({});
        }
    }, [bar, meta.dateTime]);
    const label = (name: string) => collection.fields.find((f) => f.name === name)?.label ?? name;
    const value = (v: string) => {
        const instant = meta.dateTime ? fromLocalInput(v) : v;
        return typeof instant === 'string' ? instant : '';
    };

    async function submit(e: FormEvent) {
        e.preventDefault();
        setBusy(true);
        const answer = await onMove({ start: value(start), end: value(end), lane });
        setBusy(false);
        if (answer) {
            const shown: Record<string, string> = { ...answer };
            const known = [meta.start, meta.end, meta.lanes];
            const other = Object.entries(answer).find(([k]) => !known.includes(k));
            if (other) {
                shown[meta.start] = shown[meta.start] ?? other[1];
            }
            setErrors(shown);
        }
    }
    const type = meta.dateTime ? 'datetime-local' : 'date';
    const title = bar ? t('timeline.moveTitle', { title: display(bar.title) || t('common.untitled') }) : '';
    return (
        <Dialog open={bar !== null} onClose={onClose} title={title}>
            <form onSubmit={(e) => void submit(e)} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <Field id="timeline-move-lane" label={laneLabel} error={errors[meta.lanes]}>
                        <select
                            id="timeline-move-lane"
                            className={inputClass}
                            value={lane}
                            onChange={(e) => setLane(e.target.value)}
                            aria-invalid={errors[meta.lanes] ? true : undefined}
                            aria-describedby={errors[meta.lanes] ? 'timeline-move-lane-error' : undefined}
                        >
                            {lanes.map((l) => (
                                <option key={l.id} value={l.id}>
                                    {laneTitle(l)}
                                </option>
                            ))}
                        </select>
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field id="timeline-move-start" label={label(meta.start)} error={errors[meta.start]}>
                            <input
                                id="timeline-move-start"
                                type={type}
                                className={`${inputClass} tabular-nums`}
                                value={start}
                                onChange={(e) => setStart(e.target.value)}
                                aria-invalid={errors[meta.start] ? true : undefined}
                                aria-describedby={errors[meta.start] ? 'timeline-move-start-error' : undefined}
                            />
                        </Field>
                        <Field id="timeline-move-end" label={label(meta.end)} error={errors[meta.end]}>
                            <input
                                id="timeline-move-end"
                                type={type}
                                className={`${inputClass} tabular-nums`}
                                value={end}
                                onChange={(e) => setEnd(e.target.value)}
                                aria-invalid={errors[meta.end] ? true : undefined}
                                aria-describedby={errors[meta.end] ? 'timeline-move-end-error' : undefined}
                            />
                        </Field>
                    </div>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy}>
                        {t('timeline.moveSave')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// titleBesides is the record's title under a bar's text (a reference under
// the guest's name), or '' when the text already says it (a booking that
// goes by its guest's name, ADR 0050).
function titleBesides(bar: TimelineBar): string {
    const title = display(bar.title);
    return bar.text && title && !bar.text.includes(title) ? title : '';
}

// blockedClass is a blocked range's look: diagonal stripes in the lines'
// colour on the canvas, set apart from every status's colour whatever the
// theme, with its words on a solid chip so they keep their contrast.
const blockedClass =
    'bg-canvas bg-[repeating-linear-gradient(135deg,var(--color-line-strong)_0_2px,transparent_2px_8px)] ring-line-strong';

// blockBar is a blocked range placed like a bar.
function blockBar(block: TimelineBlock, i: number): TimelineBar {
    return {
        id: `block-${block.sourceId}-${i}`,
        title: block.source,
        start: block.start,
        end: block.end,
        lane: block.lane,
        blocks: true,
    };
}

// BlockedBar is a range an imported calendar blocks: "Blocked: Airbnb",
// with its dates for screen readers. It is not a record, so it opens
// nothing and takes no focus; the page's Calendar sync link manages it.
function BlockedBar({ p, dateTime }: { p: Placed; dateTime: boolean }) {
    const block = p.block!;
    return (
        <div
            data-blocked={block.sourceId}
            className={`relative z-[1] m-0.5 flex min-w-0 items-center overflow-hidden rounded-md px-1.5 text-[12px] leading-tight ring-1 ring-inset ${blockedClass} ${
                p.before ? 'rounded-s-none' : ''
            } ${p.after ? 'rounded-e-none' : ''}`}
            style={{ gridColumn: `${p.from + 1} / ${p.to + 1}`, gridRow: p.track + 1 }}
        >
            <span className="flex min-w-0 items-center gap-1 rounded bg-surface px-1 py-0.5 font-medium text-fg">
                <Ban className="size-3 shrink-0 text-muted" aria-hidden />
                <span className="truncate">{t('timeline.blocked', { source: block.source })}</span>
                <span className="sr-only">{datesOf(block, dateTime)}</span>
            </span>
        </div>
    );
}
