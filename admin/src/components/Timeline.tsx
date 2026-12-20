import { Link, router } from '@inertiajs/react';
import { Ban, CalendarRange, ChevronLeft, ChevronRight, Plus, RefreshCw } from 'lucide-react';
import {
    useEffect,
    useLayoutEffect,
    useMemo,
    useRef,
    useState,
    type FormEvent,
    type KeyboardEvent,
    type PointerEvent as ReactPointerEvent,
} from 'react';
import { createPortal } from 'react-dom';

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
import { holders, reach, stopAt, stopsOf, type GridItem, type GridStop } from '@/components/timelineGrid';
import { isRtl } from '@/lib/direction';
import { display, formatDate } from '@/lib/format';
import { formatList, formatLocale, formatNumber, t } from '@/lib/i18n';
import { dayOf, dayStart, localDay, visitView } from '@/lib/listView';
import { announce } from '@/lib/navigation';
import { currentListQuery, usePaths } from '@/lib/paths';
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
// It is a grid of days (role="grid"): each free day and each bar is one
// stop for the arrow keys. A bar opens its record in the usual editor, and
// moves to another day or lane by dragging, with Alt and the arrow keys
// (said aloud, as the dashboard's moves are), or with the Move to… form
// (M, or the context menu). Each move is an ordinary update, so a rule
// such as NoOverlap refuses it with its usual message. Free days start a
// new record (ideas #41): a click, a drag or Shift and the arrow keys
// choose days in one lane, and a small prompt opens the collection's own
// New form with the lane and the days filled in. Pointing at a bar, or
// focusing it, shows its card. Below 640 px it is the day's agenda.

const DAY = 86_400_000;
// The height of one row of bars in a lane.
const ROW = 44;
// How long the pointer rests on a bar before its card opens.
const CARD_DELAY = 400;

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

// daysOf says which days a choice covers, from its first day to the day
// after its last, as a bar's dates read: "15 – 19 Dec".
function daysOf(first: string, after: string, month: 'short' | 'long' = 'short'): string {
    try {
        return dayFormat({ day: 'numeric', month }).formatRange(utcDate(first), utcDate(after));
    } catch {
        return `${first} – ${after}`;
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

// Choice is the free days chosen for a new record: in one lane, from the
// day it started on (anchor) to end, either way, and what it stopped
// before, if anything. The prompt is open once the choice is made.
interface Choice {
    lane: string;
    anchor: number;
    end: number;
    stop: GridItem | null;
    dragging: boolean;
    open: boolean;
}

// ChoiceDrag is a drag across free days, in pixels.
interface ChoiceDrag {
    lane: number;
    anchor: number;
    x: number;
    start: number;
    end: number;
    column: number;
    rtl: boolean;
    moved: boolean;
}

// A stop's key, which stays the same across renders and ranges: a bar by
// its record, a day by its lane and its column.
const barKey = (id: string) => `bar:${id}`;
const dayKey = (lane: string, day: number) => `day:${lane}:${day}`;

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
    const canCreate = data.canCreate === true;

    // Moves not yet saved, or saved and waiting for the page to reload.
    const [moves, setMoves] = useState<Record<string, Move>>({});
    const [choice, setChoice] = useState<Choice | null>(null);
    useEffect(() => {
        setMoves({});
        setChoice(null);
    }, [data]);
    const [busy, setBusy] = useState(false);
    const [active, setActive] = useState('');
    const [moving, setMoving] = useState<TimelineBar | null>(null);
    const [drag, setDrag] = useState<Drag | null>(null);
    const dragRef = useRef<Drag | null>(null);
    const suppressClick = useRef('');
    const choiceDrag = useRef<ChoiceDrag | null>(null);
    const suppressDayClick = useRef(false);
    // Page Up and Page Down keep the focus on the grid in the next range.
    const refocus = useRef(false);
    // The bar whose card shows, and whether by focus (with its keys).
    const [card, setCard] = useState<{ id: string; keys: boolean } | null>(null);
    const cardTimer = useRef(0);
    useEffect(() => () => window.clearTimeout(cardTimer.current), []);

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
    const placedById = new Map(layout.flat().map((p) => [p.bar.id, p]));

    // The grid: each lane's stops for the keyboard, and what holds each of
    // its days (a stay that holds the lane, or blocked dates). The "No
    // lane" row has its bars only.
    const items: GridItem[][] = layout.map((lane) =>
        lane.map((p) => ({
            id: p.bar.id,
            from: p.from,
            to: p.to,
            track: p.track,
            record: !p.block,
            holds: p.block ? true : p.bar.blocks,
        })),
    );
    const stops = items.map((lane, li) => stopsOf(lane, data.days, lanes[li]!.id !== ''));
    const held = items.map((lane) => holders(lane, data.days));
    const keyOf = (li: number, s: GridStop) => (s.kind === 'bar' ? barKey(s.item.id) : dayKey(lanes[li]!.id, s.day));
    const positions = new Map<string, { li: number; stop: GridStop }>();
    stops.forEach((row, li) => row.forEach((stop) => positions.set(keyOf(li, stop), { li, stop })));
    // Tab enters the grid at the stop last focused, else at the first bar,
    // else at the first day.
    const firstBar = placed.flat()[0];
    const fallback = firstBar ? barKey(firstBar.bar.id) : (positions.keys().next().value ?? '');
    const current = positions.has(active) ? active : fallback;

    // canChoose says whether a day can start or join a choice: the person
    // may create, the lane is a real one, and nothing holds the day.
    const canChoose = (li: number, day: number) => canCreate && lanes[li]?.id !== '' && !held[li]?.[day];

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

    // newHref opens the collection's New form with the lane and the days
    // filled in, and the timeline's view and range kept for the way back.
    // A date-time range runs from midnight to midnight in the browser's
    // time zone, as the timeline places bars.
    function newHref(lane: string, first: string, after: string): string {
        const params = new URLSearchParams(currentListQuery());
        params.delete('offset');
        params.set('view', 'timeline');
        params.set('from', data.from);
        params.set(`prefill[${meta.lanes}]`, lane);
        params.set(`prefill[${meta.start}]`, meta.dateTime ? dayStart(first) : first);
        params.set(`prefill[${meta.end}]`, meta.dateTime ? dayStart(after) : after);
        return `${paths.collection(collection.name, false)}/new?${params.toString()}`;
    }

    // detailsOf is what a bar says besides its text, for screen readers:
    // its lane, its dates, its status and its card.
    function detailsOf(bar: TimelineBar): string {
        const lane = lanes.find((l) => l.id === (bar.lane || ''));
        const tone =
            toneField && typeof bar.tone === 'string' && bar.tone !== '' ? optionLabel(toneField, bar.tone) : '';
        const fields = (bar.card ?? []).map((c) => `${c.label} ${c.instant ? formatDate(c.instant) : c.value}`);
        return formatList(
            [laneTitle(lane), datesOf(bar, meta.dateTime), tone, ...fields].filter((s) => s !== ''),
            'unit',
        );
    }

    // focusKey moves the focus to a stop: at once when it is on the page,
    // so a second key pressed straight after starts from it, else once the
    // page has drawn it.
    function focusKey(key: string) {
        setActive(key);
        const find = () => document.querySelector<HTMLElement>(`[data-stop="${CSS.escape(key)}"]`);
        const now = find();
        if (now) {
            now.focus();
            return;
        }
        requestAnimationFrame(() => find()?.focus());
    }
    function focusBar(id: string) {
        focusKey(barKey(id));
    }
    // After Page Up or Page Down, the same stop in the new range, or the
    // first one.
    useEffect(() => {
        if (refocus.current) {
            refocus.current = false;
            focusKey(current);
        }
        // Only when another range arrives.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [data.from]);

    // The days of a choice, its lane and what it says.
    const choiceLane = choice ? lanes.findIndex((l) => l.id === choice.lane) : -1;
    const choiceFirst = choice ? Math.min(choice.anchor, choice.end) : 0;
    const choiceLast = choice ? Math.max(choice.anchor, choice.end) : 0;
    const choiceDays = (month: 'short' | 'long' = 'short') =>
        daysOf(addDays(data.from, choiceFirst), addDays(data.from, choiceLast + 1), month);

    // stopText says why a choice stopped: before or after a record that
    // holds the lane, or the days an imported calendar blocks.
    function stopText(c: Choice): string {
        const p = c.stop ? placedById.get(c.stop.id) : undefined;
        if (!c.stop || !p) {
            return '';
        }
        const ahead = c.stop.from > c.anchor;
        if (p.block) {
            return t(ahead ? 'timeline.stopsBeforeBlocked' : 'timeline.stopsAfterBlocked', { source: p.block.source });
        }
        const s = span(p.bar, meta.dateTime);
        const day = dayFormat({ day: 'numeric', month: 'short' }).format(utcDate(ahead ? s.first : s.after));
        const title = display(p.bar.title) || p.bar.text || t('common.untitled');
        return t(ahead ? 'timeline.stopsBefore' : 'timeline.stopsAfter', { title, day });
    }

    function chosenText(c: Choice): string {
        const li = lanes.findIndex((l) => l.id === c.lane);
        const first = Math.min(c.anchor, c.end);
        const after = Math.max(c.anchor, c.end) + 1;
        return t('timeline.chosen', {
            lane: laneTitle(lanes[li]),
            dates: daysOf(addDays(data.from, first), addDays(data.from, after)),
        });
    }

    // clearChoice drops the chosen days, aloud when asked, and returns the
    // focus to the day it was on.
    function clearChoice(said: boolean, refocusDay = true) {
        setChoice(null);
        if (said) {
            announce(t('timeline.choiceCleared'));
        }
        if (refocusDay) {
            focusKey(current);
        }
    }

    // single chooses one day and opens the prompt.
    function single(li: number, day: number) {
        setActive(dayKey(lanes[li]!.id, day));
        setChoice({ lane: lanes[li]!.id, anchor: day, end: day, stop: null, dragging: false, open: true });
    }

    // extend grows or shrinks the choice by a day with Shift and an arrow
    // key, from the day with focus; it stops as a drag does, and says so.
    function extend(li: number, day: number, by: number) {
        const lane = lanes[li]!.id;
        const base: Choice =
            choice && choice.lane === lane
                ? { ...choice, open: false }
                : { lane, anchor: day, end: day, stop: null, dragging: false, open: false };
        const target = base.end + by;
        if (target < 0 || target >= data.days) {
            return;
        }
        const r = reach(held[li]!, base.anchor, target);
        const next = { ...base, end: r.end, stop: r.stop };
        setChoice(next);
        if (r.end === base.end && choice) {
            announce(stopText(next));
            return;
        }
        announce([chosenText(next), stopText(next)].filter((s) => s !== '').join(' '));
        const key = dayKey(lane, r.end);
        if (positions.has(key)) {
            focusKey(key);
        }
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

    // onStopKey is the grid's keyboard, on a free day or a bar.
    function onStopKey(e: KeyboardEvent<HTMLElement>, li: number, stop: GridStop) {
        const rtl = isRtl(e.currentTarget);
        const back = e.key === (rtl ? 'ArrowRight' : 'ArrowLeft');
        const forward = e.key === (rtl ? 'ArrowLeft' : 'ArrowRight');
        const up = e.key === 'ArrowUp';
        const down = e.key === 'ArrowDown';
        if (e.key === 'Escape') {
            if (dragRef.current) {
                dragRef.current = null;
                setDrag(null);
            } else if (choice) {
                e.preventDefault();
                clearChoice(true);
            } else {
                setCard(null);
            }
            return;
        }
        const p = stop.kind === 'bar' ? placedById.get(stop.item.id) : undefined;
        if (e.altKey && !e.ctrlKey && !e.metaKey) {
            if (!p || !data.canMove || !(back || forward || up || down)) {
                return;
            }
            e.preventDefault();
            shift(p.bar, back ? -1 : forward ? 1 : 0, up ? -1 : down ? 1 : 0);
            return;
        }
        if (e.ctrlKey || e.metaKey || e.altKey) {
            return;
        }
        if (p && (e.key === 'm' || e.key === 'M') && data.canMove) {
            e.preventDefault();
            setMoving(p.bar);
            return;
        }
        if (stop.kind === 'day' && e.shiftKey && (back || forward)) {
            e.preventDefault();
            if (canChoose(li, stop.day) || (choice && choice.lane === lanes[li]!.id)) {
                extend(li, stop.day, back ? -1 : 1);
            }
            return;
        }
        if (stop.kind === 'day' && e.key === 'Enter') {
            e.preventDefault();
            if (choice && choice.lane === lanes[li]!.id) {
                setChoice({ ...choice, open: true });
            } else if (canChoose(li, stop.day)) {
                single(li, stop.day);
            }
            return;
        }
        if (e.key === 'PageUp' || e.key === 'PageDown') {
            e.preventDefault();
            refocus.current = true;
            go(addDays(data.from, e.key === 'PageUp' ? -data.days : data.days));
            return;
        }
        const row = stops[li] ?? [];
        const i = row.findIndex((s) => keyOf(li, s) === keyOf(li, stop));
        const column = stop.kind === 'day' ? stop.day : stop.item.from;
        let next: GridStop | undefined;
        let nextLane = li;
        if (back) {
            next = row[i - 1];
        } else if (forward) {
            next = row[i + 1];
        } else if (up || down) {
            // Overlapping bars in one lane first, a track at a time; then
            // the same day in the lane above or below.
            if (stop.kind === 'bar') {
                const track = stop.item.track + (up ? -1 : 1);
                next = row.find(
                    (s) =>
                        s.kind === 'bar' &&
                        s.item.track === track &&
                        s.item.from < stop.item.to &&
                        stop.item.from < s.item.to,
                );
            }
            for (let l = li + (up ? -1 : 1); !next && l >= 0 && l < stops.length; l += up ? -1 : 1) {
                const there = stops[l] ?? [];
                if (there.length > 0) {
                    next = up && there.some((s) => s.kind === 'bar') ? deepest(there, column) : stopAt(there, column);
                    nextLane = l;
                }
            }
        } else if (e.key === 'Home') {
            next = row[0];
        } else if (e.key === 'End') {
            next = row[row.length - 1];
        } else {
            return;
        }
        e.preventDefault();
        if (next) {
            if (choice) {
                setChoice(null);
            }
            focusKey(keyOf(nextLane, next));
        }
    }

    function onPointerDown(e: ReactPointerEvent<HTMLElement>, p: Placed) {
        window.clearTimeout(cardTimer.current);
        setCard(null);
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

    // A drag across free days chooses them, in the lane it started in
    // whatever row the pointer wanders into, and stops before a day held.
    function onDayPointerDown(e: ReactPointerEvent<HTMLElement>, li: number, day: number) {
        if (!canChoose(li, day) || e.button !== 0 || e.pointerType === 'touch') {
            return;
        }
        const body = e.currentTarget.closest<HTMLElement>('[data-lane-body]');
        if (!body) {
            return;
        }
        const box = body.getBoundingClientRect();
        choiceDrag.current = {
            lane: li,
            anchor: day,
            x: e.clientX,
            start: box.left,
            end: box.right,
            column: box.width / data.days,
            rtl: isRtl(body),
            moved: false,
        };
        setActive(dayKey(lanes[li]!.id, day));
        e.currentTarget.setPointerCapture(e.pointerId);
    }

    function onDayPointerMove(e: ReactPointerEvent<HTMLElement>) {
        const d = choiceDrag.current;
        if (!d || (!d.moved && Math.abs(e.clientX - d.x) < 5)) {
            return;
        }
        d.moved = true;
        const offset = d.rtl ? d.end - e.clientX : e.clientX - d.start;
        const column = Math.max(0, Math.min(data.days - 1, Math.floor(offset / d.column)));
        const r = reach(held[d.lane]!, d.anchor, column);
        setChoice({ lane: lanes[d.lane]!.id, anchor: d.anchor, end: r.end, stop: r.stop, dragging: true, open: false });
    }

    function onDayPointerUp() {
        const d = choiceDrag.current;
        choiceDrag.current = null;
        if (!d) {
            return;
        }
        suppressDayClick.current = true;
        if (d.moved) {
            setChoice((c) => (c ? { ...c, dragging: false, open: true } : c));
        } else {
            single(d.lane, d.anchor);
        }
    }

    // hint says what the keys do, for what the person may do.
    const hint = t(
        data.canMove
            ? canCreate
                ? 'timeline.keysMoveCreate'
                : 'timeline.keysMove'
            : canCreate
              ? 'timeline.keysCreate'
              : 'timeline.keysRead',
        { singular: singular.toLowerCase() },
    );
    const label = t('timeline.label', { label: collection.label, range });
    const cardBar = card ? bars.find((b) => b.id === card.id) : undefined;
    const choiceOpen = choice?.open && choiceLane >= 0;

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
                <EmptyState icon={CalendarRange} title={t('timeline.noLanes', { lane: meta.laneLabel.toLowerCase() })}>
                    {data.canCreateLane && data.laneCollection && (
                        <Link
                            href={`${paths.collection(data.laneCollection, false)}/new`}
                            className={`mt-2 ${buttonClass('secondary', 'sm')}`}
                        >
                            <Plus className="size-3.5" aria-hidden />
                            {t('collection.new', { singular: meta.laneLabel.toLowerCase() })}
                        </Link>
                    )}
                </EmptyState>
            ) : (
                <>
                    <div className="scrollbar-thin hidden min-h-0 overflow-auto sm:block">
                        <div
                            role="grid"
                            aria-label={label}
                            aria-describedby="timeline-hint"
                            aria-multiselectable={canCreate ? true : undefined}
                            className="grid min-w-[56rem]"
                            style={{
                                gridTemplateColumns: `minmax(9rem, 12rem) repeat(${data.days}, minmax(3.25rem, 1fr))`,
                            }}
                        >
                            <div role="row" className="contents">
                                <div
                                    role="columnheader"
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
                                            role="columnheader"
                                            aria-label={dayFormat({ weekday: 'long', day: 'numeric' }).format(d)}
                                            className={`sticky top-0 z-10 flex flex-col items-center border-b border-line py-1.5 text-[11px] leading-tight ${weekend ? 'bg-canvas' : 'bg-surface'}`}
                                        >
                                            <span
                                                aria-hidden
                                                className={isToday ? 'font-semibold text-fg' : 'text-muted'}
                                            >
                                                {dayFormat({ weekday: 'short' }).format(d)}
                                            </span>
                                            <span
                                                aria-hidden
                                                className={`mt-0.5 grid size-6 place-items-center rounded-full text-[12px] tabular-nums ${
                                                    isToday ? 'bg-accent font-semibold text-accent-fg' : 'text-fg'
                                                }`}
                                            >
                                                {dayFormat({ day: 'numeric' }).format(d)}
                                            </span>
                                        </div>
                                    );
                                })}
                            </div>
                            {lanes.map((lane, li) => {
                                const rows = Math.max(1, ...layout[li]!.map((p) => p.track + 1));
                                const id = `timeline-lane-${li}`;
                                const name = laneTitle(lane);
                                const chosen = (day: number) =>
                                    choice !== null && choiceLane === li && day >= choiceFirst && day <= choiceLast;
                                return (
                                    <div key={lane.id || '-'} role="row" className="contents">
                                        <div
                                            id={id}
                                            role="rowheader"
                                            className="sticky start-0 z-10 flex flex-col justify-center border-e border-b border-line bg-surface px-3 py-1.5"
                                        >
                                            <span className="truncate text-[13px] font-medium">{name}</span>
                                            {lane.note && (
                                                <span className="truncate text-[12px] text-muted">{lane.note}</span>
                                            )}
                                        </div>
                                        <div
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
                                                const shading = `${weekend ? 'bg-canvas' : ''} ${i > 0 ? 'border-s border-line/60' : ''}`;
                                                const today_ = day === today && (
                                                    <span
                                                        aria-hidden
                                                        className="absolute inset-y-0 start-1/2 w-px bg-accent"
                                                    />
                                                );
                                                const key = dayKey(lane.id, i);
                                                if (!positions.has(key)) {
                                                    // A day under a bar: the bar is its stop.
                                                    return (
                                                        <div
                                                            key={day}
                                                            aria-hidden
                                                            className={`relative ${shading}`}
                                                            style={{ gridColumn: i + 1, gridRow: '1 / -1' }}
                                                        >
                                                            {today_}
                                                        </div>
                                                    );
                                                }
                                                const holder = held[li]![i];
                                                const source = holder ? placedById.get(holder.id)?.block?.source : '';
                                                const dayName = dayFormat({
                                                    weekday: 'long',
                                                    day: 'numeric',
                                                    month: 'long',
                                                }).format(d);
                                                const choosable = canChoose(li, i);
                                                return (
                                                    <div
                                                        key={day}
                                                        role="gridcell"
                                                        data-stop={key}
                                                        tabIndex={current === key ? 0 : -1}
                                                        aria-label={
                                                            holder
                                                                ? t('timeline.blockedDay', {
                                                                      lane: name,
                                                                      day: dayName,
                                                                      source: source ?? '',
                                                                  })
                                                                : t('timeline.freeDay', { lane: name, day: dayName })
                                                        }
                                                        aria-selected={canCreate ? chosen(i) : undefined}
                                                        aria-keyshortcuts={
                                                            choosable
                                                                ? 'Enter Shift+ArrowLeft Shift+ArrowRight'
                                                                : undefined
                                                        }
                                                        onFocus={() => setActive(key)}
                                                        onKeyDown={(e) => onStopKey(e, li, { kind: 'day', day: i })}
                                                        onPointerDown={(e) => onDayPointerDown(e, li, i)}
                                                        onPointerMove={onDayPointerMove}
                                                        onPointerUp={onDayPointerUp}
                                                        onPointerCancel={() => {
                                                            choiceDrag.current = null;
                                                        }}
                                                        onClick={() => {
                                                            if (suppressDayClick.current) {
                                                                suppressDayClick.current = false;
                                                                return;
                                                            }
                                                            if (choosable) {
                                                                single(li, i);
                                                            }
                                                        }}
                                                        className={`group/day relative scroll-ms-48 key-visible:z-[3] key-visible:rounded-md key-visible:outline-offset-[-3px] ${shading} ${
                                                            choosable
                                                                ? 'cursor-pointer pointer-fine:hover:bg-hover'
                                                                : ''
                                                        }`}
                                                        style={{ gridColumn: i + 1, gridRow: '1 / -1' }}
                                                    >
                                                        {today_}
                                                        {choosable && (
                                                            <Plus
                                                                aria-hidden
                                                                className="pointer-events-none absolute inset-0 m-auto hidden size-4 text-muted pointer-fine:group-hover/day:block"
                                                            />
                                                        )}
                                                    </div>
                                                );
                                            })}
                                            {layout[li]!.filter((p) => p.block).map((p) => (
                                                <BlockedBar key={p.bar.id} p={p} />
                                            ))}
                                            {choice && choiceLane === li && (
                                                <div
                                                    aria-hidden
                                                    data-choice
                                                    className={`pointer-events-none relative z-[2] m-0.5 flex min-w-0 items-center overflow-hidden rounded-md bg-accent-soft px-2 text-[12px] font-medium text-accent-text ring-2 ring-accent ring-inset ${
                                                        choice.dragging
                                                            ? 'bg-[repeating-linear-gradient(135deg,color-mix(in_oklab,var(--color-fg)_7%,transparent)_0_6px,transparent_6px_12px)]'
                                                            : ''
                                                    }`}
                                                    style={{
                                                        gridColumn: `${choiceFirst + 1} / ${choiceLast + 2}`,
                                                        gridRow: '1 / -1',
                                                    }}
                                                >
                                                    {choiceLast > choiceFirst && (
                                                        <span className="truncate">{choiceDays()}</span>
                                                    )}
                                                </div>
                                            )}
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
                                                const key = barKey(p.bar.id);
                                                const stop: GridStop = {
                                                    kind: 'bar',
                                                    item: items[li]!.find((it) => it.id === p.bar.id)!,
                                                };
                                                return (
                                                    <div
                                                        key={p.bar.id}
                                                        role="gridcell"
                                                        data-bar-cell={p.bar.id}
                                                        aria-colspan={p.to - p.from}
                                                        className={`relative m-0.5 flex min-w-0 ${dragging ? 'z-30' : 'z-[1]'}`}
                                                        style={{
                                                            gridColumn: `${p.from + 1} / ${p.to + 1}`,
                                                            gridRow: p.track + 1,
                                                            transform: dragging
                                                                ? `translate(${dx}px, ${dy}px)`
                                                                : undefined,
                                                        }}
                                                    >
                                                        <Link
                                                            href={paths.document(collection.name, p.bar.id)}
                                                            data-bar={p.bar.id}
                                                            data-stop={key}
                                                            tabIndex={current === key ? 0 : -1}
                                                            aria-keyshortcuts={
                                                                data.canMove
                                                                    ? 'Alt+ArrowLeft Alt+ArrowRight Alt+ArrowUp Alt+ArrowDown M'
                                                                    : undefined
                                                            }
                                                            onFocus={() => {
                                                                setActive(key);
                                                                window.clearTimeout(cardTimer.current);
                                                                setCard({ id: p.bar.id, keys: true });
                                                            }}
                                                            onBlur={() => setCard(null)}
                                                            onPointerEnter={(e) => {
                                                                if (e.pointerType === 'touch' || dragRef.current) {
                                                                    return;
                                                                }
                                                                window.clearTimeout(cardTimer.current);
                                                                cardTimer.current = window.setTimeout(
                                                                    () =>
                                                                        setCard((c) =>
                                                                            c?.keys ? c : { id: p.bar.id, keys: false },
                                                                        ),
                                                                    CARD_DELAY,
                                                                );
                                                            }}
                                                            onPointerLeave={() => {
                                                                window.clearTimeout(cardTimer.current);
                                                                setCard((c) => (c && !c.keys ? null : c));
                                                            }}
                                                            onKeyDown={(e) => onStopKey(e, li, stop)}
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
                                                            className={`flex min-w-0 flex-1 scroll-ms-48 flex-col justify-center overflow-hidden rounded-md px-2 text-[12px] leading-tight ring-1 ring-inset select-none ${barTones[tone]} ${
                                                                p.before
                                                                    ? 'rounded-s-none border-s-2 border-dashed border-current'
                                                                    : ''
                                                            } ${p.after ? 'rounded-e-none border-e-2 border-dashed border-current' : ''} ${
                                                                dragging
                                                                    ? 'cursor-grabbing shadow-pop'
                                                                    : data.canMove
                                                                      ? 'cursor-grab'
                                                                      : ''
                                                            } ${moves[p.bar.id] && !dragging ? 'animate-pulse' : ''}`}
                                                        >
                                                            <span className="truncate font-medium">
                                                                {p.bar.text ||
                                                                    display(p.bar.title) ||
                                                                    t('common.untitled')}
                                                            </span>
                                                            {titleBesides(p.bar) && (
                                                                <span className="truncate font-mono text-[11px]">
                                                                    {titleBesides(p.bar)}
                                                                </span>
                                                            )}
                                                            <span className="sr-only">{detailsOf(p.bar)}</span>
                                                        </Link>
                                                    </div>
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
                        newHref={canCreate ? newHref : undefined}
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
                    shown only while the grid has focus, never on a touch
                    screen; under the lanes, so showing them moves nothing. */}
                <p
                    id="timeline-hint"
                    className="sr-only ms-auto pointer-fine:group-has-[[aria-describedby=timeline-hint]:focus-within]/timeline:not-sr-only"
                >
                    {hint}
                </p>
            </div>
            {cardBar && (
                <BarCard
                    bar={cardBar}
                    keys={card?.keys === true}
                    canMove={data.canMove}
                    lane={laneTitle(lanes.find((l) => l.id === (cardBar.lane || '')))}
                    dates={datesOf(cardBar, meta.dateTime)}
                    toneField={toneField}
                    fields={collection.fields}
                />
            )}
            {choiceOpen && choice && (
                <ChoicePrompt
                    title={t('timeline.choiceTitle', { lane: laneTitle(lanes[choiceLane]), dates: choiceDays() })}
                    label={t('timeline.choiceLabel', {
                        singular: singular.toLowerCase(),
                        lane: laneTitle(lanes[choiceLane]),
                        dates: choiceDays('long'),
                    })}
                    note={stopText(choice)}
                    warning={
                        data.truncated || data.blocksTruncated || data.blocksFailed
                            ? t('timeline.choiceMaybe', { label: collection.label.toLowerCase() })
                            : ''
                    }
                    action={t('collection.new', { singular: singular.toLowerCase() })}
                    href={newHref(choice.lane, addDays(data.from, choiceFirst), addDays(data.from, choiceLast + 1))}
                    onCancel={(said) => clearChoice(said, said)}
                />
            )}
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

// deepest is the stop at column c of a lane entered from below: its last
// track's bar there, so ↑ visits a lane's tracks from the bottom up.
function deepest(stops: GridStop[], c: number): GridStop | undefined {
    const over = stops.filter((s) => s.kind === 'bar' && s.item.from <= c && c < s.item.to);
    if (over.length > 0) {
        return over.reduce((a, b) => (a.kind === 'bar' && b.kind === 'bar' && b.item.track > a.item.track ? b : a));
    }
    return stopAt(stops, c);
}

// anchored places a floating panel at the element found by selector: under
// it, or above it near the bottom of the window, kept inside the window,
// and again when the page scrolls or resizes.
function useAnchored(selector: string, deps: unknown[]) {
    const ref = useRef<HTMLDivElement>(null);
    const [place, setPlace] = useState<{ top: number; left: number; above: boolean } | null>(null);
    useLayoutEffect(() => {
        function measure() {
            const target = document.querySelector<HTMLElement>(selector);
            const panel = ref.current;
            if (!target || !panel) {
                return;
            }
            const box = target.getBoundingClientRect();
            const width = panel.offsetWidth;
            const height = panel.offsetHeight;
            const rtl = isRtl(target);
            const above = box.bottom + 8 + height > window.innerHeight - 8 && box.top - 8 - height > 8;
            const left = Math.max(8, Math.min(window.innerWidth - width - 8, rtl ? box.right - width : box.left));
            setPlace({ top: above ? box.top - 8 - height : box.bottom + 8, left, above });
        }
        measure();
        window.addEventListener('scroll', measure, true);
        window.addEventListener('resize', measure);
        return () => {
            window.removeEventListener('scroll', measure, true);
            window.removeEventListener('resize', measure);
        };
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, deps);
    return { ref, place };
}

// ChoicePrompt confirms the days chosen for a new record: which lane and
// days, how to choose more, why the choice stopped, and a warning when the
// timeline may not show everything. It has no fields and saves nothing:
// its button opens the collection's own New form. It is anchored to the
// chosen days; Escape, Cancel or a click elsewhere drops the choice.
function ChoicePrompt({
    title,
    label,
    note,
    warning,
    action,
    href,
    onCancel,
}: {
    title: string;
    label: string;
    note: string;
    warning: string;
    action: string;
    href: string;
    // onCancel drops the choice: aloud, with the focus back on the day,
    // from Escape or Cancel; quietly from a click elsewhere.
    onCancel: (said: boolean) => void;
}) {
    const { ref, place } = useAnchored('[data-choice]', [title, note, warning]);
    const primary = useRef<HTMLAnchorElement>(null);
    useEffect(() => {
        primary.current?.focus();
    }, []);
    useEffect(() => {
        function outside(e: PointerEvent) {
            if (ref.current && !ref.current.contains(e.target as Node)) {
                onCancel(false);
            }
        }
        document.addEventListener('pointerdown', outside, true);
        return () => document.removeEventListener('pointerdown', outside, true);
    }, [ref, onCancel]);
    function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
        if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            onCancel(true);
            return;
        }
        // Tab stays between the two buttons.
        if (e.key === 'Tab') {
            const buttons = Array.from(ref.current?.querySelectorAll<HTMLElement>('a[href], button') ?? []);
            const at = buttons.indexOf(document.activeElement as HTMLElement);
            const next = buttons[(at + (e.shiftKey ? -1 : 1) + buttons.length) % buttons.length];
            if (next) {
                e.preventDefault();
                next.focus();
            }
        }
    }
    return createPortal(
        <div
            ref={ref}
            role="dialog"
            aria-label={label}
            aria-describedby="timeline-choice-hint"
            onKeyDown={onKeyDown}
            className="animate-pop fixed z-50 w-80 max-w-[calc(100vw-1rem)] rounded-lg border border-line bg-surface text-fg shadow-pop"
            style={place ? { top: place.top, left: place.left } : { top: -9999, left: -9999 }}
        >
            <div className="space-y-1 p-3.5">
                <h2 className="text-[14px] font-semibold">{title}</h2>
                <p id="timeline-choice-hint" className="text-[12.5px] text-muted">
                    {t('timeline.choiceHint')}
                </p>
                {note && (
                    <p className="flex items-start gap-1.5 pt-1 text-[12.5px]">
                        <Ban className="mt-0.5 size-3.5 shrink-0 text-muted" aria-hidden />
                        <span>{note}</span>
                    </p>
                )}
                {warning && <p className="mt-1 rounded-md bg-warning-soft px-2 py-1.5 text-[12px]">{warning}</p>}
            </div>
            <div className="flex justify-end gap-2 rounded-b-lg border-t border-line bg-raised px-3.5 py-2.5">
                <Button size="sm" tone="secondary" onClick={() => onCancel(true)}>
                    {t('common.cancel')}
                </Button>
                <Link ref={primary} href={href} className={buttonClass('primary', 'sm')}>
                    <Plus className="size-3.5" aria-hidden />
                    {action}
                </Link>
            </div>
        </div>,
        document.body,
    );
}

// BarCard is a bar's card, under it after the pointer rests on it or as
// soon as it has focus: its title and status, its lane and dates, and the
// collection's columns the bar does not show. It pictures what the bar's
// hidden description already says, so screen readers skip it, and it never
// takes focus or the pointer.
function BarCard({
    bar,
    keys,
    canMove,
    lane,
    dates,
    toneField,
    fields,
}: {
    bar: TimelineBar;
    keys: boolean;
    canMove: boolean;
    lane: string;
    dates: string;
    toneField: CollectionMeta['fields'][number] | undefined;
    fields: CollectionMeta['fields'];
}) {
    const { ref, place } = useAnchored(`[data-bar="${CSS.escape(bar.id)}"]`, [bar.id]);
    const tone = typeof bar.tone === 'string' && bar.tone !== '' ? bar.tone : '';
    const besides = titleBesides(bar);
    return createPortal(
        <div
            ref={ref}
            aria-hidden
            data-bar-card={bar.id}
            className="animate-pop pointer-events-none fixed z-40 w-72 max-w-[calc(100vw-1rem)] rounded-lg border border-line bg-surface p-3 text-fg shadow-pop"
            style={place ? { top: place.top, left: place.left } : { top: -9999, left: -9999 }}
        >
            <div className="flex items-start justify-between gap-2">
                <p className="min-w-0 truncate text-[14px] font-semibold">
                    {bar.text || display(bar.title) || t('common.untitled')}
                </p>
                {tone && toneField && <Badge tone={optionTone(toneField, tone)}>{optionLabel(toneField, tone)}</Badge>}
            </div>
            <p className="mt-0.5 truncate text-[12px] text-muted">
                {besides && <span className="font-mono text-[11px]">{besides} · </span>}
                {lane}
            </p>
            <dl className="mt-2.5 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 border-t border-line pt-2.5 text-[12.5px]">
                <dt className="text-muted">{t('timeline.cardDates')}</dt>
                <dd className="text-end tabular-nums">{dates}</dd>
                {(bar.card ?? []).map((c) => {
                    const field = fields.find((f) => f.name === c.field);
                    return [
                        <dt key={`${c.field}-t`} className="truncate text-muted">
                            {c.label}
                        </dt>,
                        <dd key={`${c.field}-d`} className="min-w-0 truncate text-end tabular-nums">
                            {c.option !== undefined && field ? (
                                <Badge tone={optionTone(field, c.option)}>{c.value}</Badge>
                            ) : c.instant ? (
                                formatDate(c.instant)
                            ) : (
                                c.value
                            )}
                        </dd>,
                    ];
                })}
            </dl>
            <p className="mt-2.5 border-t border-line pt-2 text-[11.5px] text-muted">
                {keys
                    ? t(canMove ? 'timeline.cardKeys' : 'timeline.cardKeysRead')
                    : t(canMove ? 'timeline.cardPointer' : 'timeline.cardPointerRead')}
            </p>
        </div>,
        document.body,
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
    newHref,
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
    // newHref opens the New form for a lane from a day; absent for someone
    // who may not create.
    newHref?: (lane: string, first: string, after: string) => string;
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
                            <li key={lane.id} className="flex items-center justify-between gap-3 px-3 py-2.5">
                                <span className="min-w-0">
                                    <span className="block truncate text-[13px] font-medium">{laneTitle(lane)}</span>
                                    {lane.note && (
                                        <span className="block truncate text-[12px] text-muted">{lane.note}</span>
                                    )}
                                </span>
                                {/* A new record in the lane from tonight, for one
                                    night: the form's dates change the rest. */}
                                {newHref && (
                                    <Link
                                        href={newHref(lane.id, day, addDays(day, 1))}
                                        aria-label={t('timeline.newFromAgenda', {
                                            singular: collection.singular.toLowerCase(),
                                            lane: laneTitle(lane),
                                        })}
                                        className={`shrink-0 ${buttonClass('secondary', 'sm')}`}
                                    >
                                        <Plus className="size-3.5" aria-hidden />
                                        {t('collection.new', { singular: collection.singular.toLowerCase() })}
                                    </Link>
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

// BlockedBar is a range an imported calendar blocks: "Blocked: Airbnb". It
// is not a record, so it opens nothing and takes no focus; its days are
// the grid's cells, which say they are blocked and by what. The page's
// Calendar sync link manages it.
function BlockedBar({ p }: { p: Placed }) {
    const block = p.block!;
    return (
        <div
            aria-hidden
            data-blocked={block.sourceId}
            className={`relative z-[1] m-0.5 flex min-w-0 items-center overflow-hidden rounded-md px-1.5 text-[12px] leading-tight ring-1 ring-inset ${blockedClass} ${
                p.before ? 'rounded-s-none' : ''
            } ${p.after ? 'rounded-e-none' : ''}`}
            style={{ gridColumn: `${p.from + 1} / ${p.to + 1}`, gridRow: p.track + 1 }}
        >
            <span className="flex min-w-0 items-center gap-1 rounded bg-surface px-1 py-0.5 font-medium text-fg">
                <Ban className="size-3 shrink-0 text-muted" aria-hidden />
                <span className="truncate">{t('timeline.blocked', { source: block.source })}</span>
            </span>
        </div>
    );
}
