import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';

import { Skeleton } from '@/components/ui';
import { formatList, formatLocale, formatNumber, t } from '@/lib/i18n';

// Small charts drawn as inline SVG, with no chart library. Colours are the
// theme tokens, so they follow light and dark. Every chart has a sentence
// for screen readers and a visually hidden table of its values; a keyboard
// user can move through the bars with the arrow keys.

export interface Series {
    key: string;
    label: string;
    // A CSS colour, normally a token such as var(--chart-1).
    color: string;
    // Draw the series with thin diagonal stripes, so it is told apart from a
    // solid one by its texture as well as its shade (WCAG 1.4.1).
    hatch?: boolean;
}

// swatch is the CSS background of a series in the legend and the tooltip.
function swatch(s: Series): string {
    return s.hatch ? `repeating-linear-gradient(135deg, ${s.color} 0 2.5px, var(--surface) 2.5px 3.5px)` : s.color;
}

// DayBars is a stacked bar chart with one bar per day: the first series at
// the bottom. days are YYYY-MM-DD (UTC); values[i][s] is series s on day i.
export function DayBars({
    days,
    series,
    values,
    summary,
    height = 168,
    loading = 0,
}: {
    days: string[];
    series: Series[];
    values: number[][];
    summary: string;
    height?: number;
    // While other days are on their way, the number of them: their bars
    // stand as skeletons, in the same room, until they arrive.
    loading?: number;
}) {
    const id = useId();
    // useId's characters are not all safe in url(#…).
    const patternId = (key: string) => `hatch-${id.replace(/[^\w-]/g, '')}-${key}`;
    const box = useRef<HTMLDivElement>(null);
    const width = useWidth(box);
    const [active, setActive] = useState<number | null>(null);
    const [focused, setFocused] = useState(false);
    // Escape hides the tooltip until the pointer or the arrow keys move
    // again (WCAG 1.4.13).
    const [hidden, setHidden] = useState(false);

    const totals = values.map((v) => v.reduce((a, b) => a + b, 0));
    const max = niceMax(Math.max(0, ...totals));
    const left = 32;
    const bottom = 22;
    const top = 8;
    const plotW = Math.max(0, width - left);
    const plotH = height - top - bottom;
    const band = days.length > 0 ? plotW / days.length : 0;
    const barW = Math.max(1.5, Math.min(22, band * 0.68));
    const y = (v: number) => top + plotH - (max === 0 ? 0 : (v / max) * plotH);
    const ticks = [0, max / 2, max];
    // About six date labels, whatever the period.
    const every = Math.max(1, Math.ceil(days.length / 6));
    const shown = loading > 0 || hidden ? null : (active ?? (focused ? days.length - 1 : null));

    // A tooltip shown by the pointer, without focus, also hides on Escape.
    useEffect(() => {
        if (shown === null) {
            return;
        }
        function onKey(e: globalThis.KeyboardEvent) {
            if (e.key === 'Escape') {
                setHidden(true);
            }
        }
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [shown]);

    function onKeyDown(e: KeyboardEvent) {
        const at = active ?? days.length - 1;
        if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
            e.preventDefault();
            setHidden(false);
            setActive(Math.min(days.length - 1, Math.max(0, at + (e.key === 'ArrowLeft' ? -1 : 1))));
        } else if (e.key === 'Home' || e.key === 'End') {
            e.preventDefault();
            setHidden(false);
            setActive(e.key === 'Home' ? 0 : days.length - 1);
        } else if (e.key === 'Escape') {
            setHidden(true);
        }
    }

    const tip = shown !== null ? tooltip(days[shown] ?? '', series, values[shown] ?? []) : '';

    return (
        <figure className="space-y-2">
            <div
                ref={box}
                tabIndex={0}
                role="group"
                aria-label={summary}
                aria-describedby={`${id}-help`}
                onKeyDown={onKeyDown}
                onFocus={() => setFocused(true)}
                onBlur={() => {
                    setFocused(false);
                    setActive(null);
                    setHidden(false);
                }}
                onMouseLeave={() => {
                    setActive(null);
                    setHidden(false);
                }}
                aria-busy={loading > 0 || undefined}
                className="relative rounded-md key-visible:outline-2 key-visible:outline-offset-4"
                style={{ height }}
            >
                {loading > 0 && <SkeletonBars count={loading} left={left} top={top} bottom={bottom} />}
                <p id={`${id}-help`} className="sr-only">
                    {t('chart.keysHelp')}
                </p>
                {width > 0 && loading === 0 && (
                    <svg
                        width={width}
                        height={height}
                        aria-hidden="true"
                        // Days run left to right in every language for now
                        // (ADR 0036, note of 2026-12-10); the text anchors
                        // and the overlays below assume it.
                        direction="ltr"
                        className="block overflow-visible"
                    >
                        <defs>
                            {series
                                .filter((s) => s.hatch)
                                .map((s) => (
                                    <pattern
                                        key={s.key}
                                        id={patternId(s.key)}
                                        width="3.5"
                                        height="3.5"
                                        patternUnits="userSpaceOnUse"
                                        patternTransform="rotate(45)"
                                    >
                                        <rect width="3.5" height="3.5" fill={s.color} />
                                        <rect width="1" height="3.5" fill="var(--surface)" />
                                    </pattern>
                                ))}
                        </defs>
                        {ticks.map((v) => (
                            <g key={v}>
                                <line
                                    x1={left}
                                    x2={width}
                                    y1={y(v)}
                                    y2={y(v)}
                                    stroke="var(--line)"
                                    strokeDasharray={v === 0 ? undefined : '3 3'}
                                />
                                <text
                                    x={left - 8}
                                    y={y(v)}
                                    dy="0.32em"
                                    textAnchor="end"
                                    className="fill-subtle text-[11px] tabular-nums"
                                >
                                    {formatNumber(v)}
                                </text>
                            </g>
                        ))}
                        {days.map((day, i) => {
                            const x = left + i * band;
                            let base = 0;
                            return (
                                <g
                                    key={day}
                                    onMouseEnter={() => {
                                        setActive(i);
                                        setHidden(false);
                                    }}
                                >
                                    {/* The whole column answers the pointer, not only the bar. */}
                                    <rect
                                        x={x}
                                        y={top}
                                        width={band}
                                        height={plotH}
                                        fill={shown === i ? 'var(--hover)' : 'transparent'}
                                    />
                                    {series.map((s, si) => {
                                        const v = values[i]?.[si] ?? 0;
                                        if (v === 0) {
                                            return null;
                                        }
                                        // A segment on top of another leaves a 1px gap, so
                                        // the two read as two even where shades are close.
                                        const y0 = y(base) - (base > 0 ? 1 : 0);
                                        base += v;
                                        const y1 = y(base);
                                        return (
                                            <rect
                                                key={s.key}
                                                x={x + (band - barW) / 2}
                                                y={y1}
                                                width={barW}
                                                height={Math.max(1, y0 - y1)}
                                                rx={Math.min(2, barW / 3)}
                                                fill={s.hatch ? `url(#${patternId(s.key)})` : s.color}
                                            />
                                        );
                                    })}
                                    {i % every === (days.length - 1) % every && (
                                        <text
                                            // The last label ends at the edge rather than past it.
                                            x={i === days.length - 1 ? width : x + band / 2}
                                            y={height - 6}
                                            textAnchor={i === days.length - 1 ? 'end' : 'middle'}
                                            className="fill-subtle text-[11px]"
                                        >
                                            {shortDay(day)}
                                        </text>
                                    )}
                                </g>
                            );
                        })}
                    </svg>
                )}
                {shown !== null && width > 0 && (
                    <div
                        // The pointer can rest on the tooltip: it is part of
                        // the chart, so leaving the bars for it keeps it.
                        // direction-ok: centred over its day; the days run left to right (the svg above).
                        className="absolute top-0 z-10 -translate-x-1/2 -translate-y-full rounded-md border border-line bg-surface px-2.5 py-1.5 text-[12px] whitespace-nowrap shadow-pop"
                        style={{
                            // direction-ok: the day's x in the svg, which runs left to right.
                            left: Math.min(Math.max(left + (shown + 0.5) * band, 70), width - 70),
                        }}
                    >
                        <p className="font-medium">{longDay(days[shown] ?? '')}</p>
                        {series.map((s, si) => (
                            <p key={s.key} className="flex items-center gap-1.5 text-muted">
                                <span className="size-2 rounded-sm" style={{ background: swatch(s) }} aria-hidden />
                                {t('chart.seriesValue', {
                                    label: s.label,
                                    value: formatNumber(values[shown]?.[si] ?? 0),
                                })}
                            </p>
                        ))}
                    </div>
                )}
                <p className="sr-only" aria-live="polite">
                    {tip}
                </p>
            </div>
            <figcaption className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] text-muted">
                {series.map((s) => (
                    <span key={s.key} className="flex items-center gap-1.5">
                        <span className="size-2.5 rounded-sm" style={{ background: swatch(s) }} aria-hidden />
                        {s.label}
                    </span>
                ))}
            </figcaption>
            {/* A table ignores sr-only's 1px width and would widen the page
                on a narrow screen, so it hides inside a block. */}
            <div className="sr-only">
                <table>
                    <caption>{summary}</caption>
                    <thead>
                        <tr>
                            <th scope="col">{t('chart.day')}</th>
                            {series.map((s) => (
                                <th key={s.key} scope="col">
                                    {s.label}
                                </th>
                            ))}
                        </tr>
                    </thead>
                    <tbody>
                        {days.map((day, i) => (
                            <tr key={day}>
                                <th scope="row">{longDay(day)}</th>
                                {series.map((s, si) => (
                                    <td key={s.key}>{formatNumber(values[i]?.[si] ?? 0)}</td>
                                ))}
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        </figure>
    );
}

// SkeletonBars stands in for the bars of a chart whose days are loading:
// one quiet bar a day, of made-up heights, on the chart's baseline.
function SkeletonBars({ count, left, top, bottom }: { count: number; left: number; top: number; bottom: number }) {
    return (
        <div
            aria-hidden="true"
            // direction-ok: drawn over the svg's plot, which runs left to right.
            className="absolute top-0 right-0 flex items-end border-b border-line"
            // direction-ok: the plot's left edge in the svg.
            style={{ left, paddingTop: top, bottom }}
        >
            {Array.from({ length: count }, (_, i) => (
                <span key={i} className="flex h-full min-w-0 flex-1 items-end justify-center">
                    <Skeleton
                        radius="sm"
                        className="w-[68%] max-w-[22px] min-w-[1.5px]"
                        height={`${22 + ((i * 37 + 11) % 61)}%`}
                    />
                </span>
            ))}
        </div>
    );
}

// Meter is a thin horizontal bar, such as a share of the most saves.
export function Meter({ value, max, color = 'var(--chart-1)' }: { value: number; max: number; color?: string }) {
    const share = max > 0 ? Math.max(0.02, value / max) : 0;
    return (
        <svg viewBox="0 0 100 4" preserveAspectRatio="none" className="block h-1 w-full" aria-hidden="true">
            <rect width="100" height="4" rx="2" fill="var(--hover)" />
            <rect width={share * 100} height="4" rx="2" fill={color} />
        </svg>
    );
}

function tooltip(day: string, series: Series[], values: number[]): string {
    const parts = series.map((s, i) => t('chart.seriesValue', { label: s.label, value: formatNumber(values[i] ?? 0) }));
    return t('chart.tooltip', { day: longDay(day), values: formatList(parts, 'unit') });
}

// niceMax rounds a maximum up to a round number, so the axis reads well;
// at least 2, so the middle line is a whole number.
function niceMax(n: number): number {
    if (n <= 2) {
        return 2;
    }
    const magnitude = 10 ** Math.floor(Math.log10(n));
    for (const step of [1, 2, 4, 6, 8, 10]) {
        const max = step * magnitude;
        if (max >= n && Number.isInteger(max / 2)) {
            return max;
        }
    }
    return Math.ceil(n / magnitude) * magnitude;
}

function asDate(day: string): Date {
    return new Date(`${day}T00:00:00Z`);
}

export function shortDay(day: string): string {
    return asDate(day).toLocaleDateString(formatLocale(), { month: 'short', day: 'numeric', timeZone: 'UTC' });
}

export function longDay(day: string): string {
    return asDate(day).toLocaleDateString(formatLocale(), {
        weekday: 'short',
        month: 'short',
        day: 'numeric',
        timeZone: 'UTC',
    });
}

// useWidth follows an element's width.
function useWidth(ref: React.RefObject<HTMLElement | null>): number {
    const [width, setWidth] = useState(0);
    useEffect(() => {
        const el = ref.current;
        if (!el) {
            return;
        }
        setWidth(el.clientWidth);
        const observer = new ResizeObserver(() => setWidth(el.clientWidth));
        observer.observe(el);
        return () => observer.disconnect();
    }, [ref]);
    return width;
}
