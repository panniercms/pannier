import { X } from 'lucide-react';
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react';

import { inlineArrow, isRtl } from '@/lib/direction';
import { formatNumber, t } from '@/lib/i18n';

import { IconButton } from './ui';

// The editor in Preview (ADR 0032, note of 2026-12-15): the edit pane (a
// page's outline or one block's fields, or any other record's form) and
// the live preview, with a handle between them. The handle sizes the pane,
// by pointer or arrow keys; dragging it past the pane's least width or
// double-clicking it folds the pane to a strip.
//
// In Focus the preview takes the whole editor area and the pane is a
// drawer over the end of the preview, shown while it holds the fields a
// click in the preview opened. It is the same element in both, so the
// fields keep their state and no field exists twice.
//
// Details (the details rail: Details, History, Comments) is a column of
// its own at the far end, beside the preview, so the edit pane stays where
// it is. Where the three do not fit, it lies over the end of the preview.

export const paneMin = 320;
export const previewMin = 400;
const handleWidth = 16;
// The least room for the pane, the handle and the preview side by side.
// With less, the preview opens over the edit pane instead.
export const splitFrom = paneMin + handleWidth + previewMin;
// The pane's width before the user chooses one: a page's outline and block
// fields, or a whole form. They leave the preview most of the room, so the
// page shows at 60% or more of the desktop width on a 1440-wide screen.
export const paneDefault = { blocks: paneMin, form: 440 } as const;
// The details rail's column (w-76) and the gap before it.
const railWidth = 304;
const railGap = 12;

export type RailPlacement = 'column' | 'over';

const step = 20;
const bigStep = step * 4;

export interface DrawerProps {
    // What the drawer holds: the block (or record), and the field clicked.
    context: string;
    title: string;
    onClose: () => void;
}

export const drawerHeadingId = 'preview-drawer-heading';

export function EditorSplit({
    width,
    folded,
    onWidth,
    onFolded,
    percent,
    focus,
    drawer,
    pane,
    strip,
    preview,
    rail,
}: {
    // The pane's width as chosen, kept within what the room allows.
    width: number;
    folded: boolean;
    onWidth: (width: number) => void;
    onFolded: (folded: boolean) => void;
    // How big the preview shows the page (1 for 100%), for the handle's
    // value; null before the preview knows.
    percent: number | null;
    focus: boolean;
    // In Focus: the drawer, while it is open.
    drawer: DrawerProps | null;
    pane: ReactNode;
    strip: ReactNode;
    preview: ReactNode;
    // The details rail while it is open, drawn for where it goes: its own
    // column, or over the end of the preview.
    rail?: ((placement: RailPlacement) => ReactNode) | null;
}) {
    const box = useRef<HTMLDivElement>(null);
    const [room, setRoom] = useState(0);
    useLayoutEffect(() => {
        const el = box.current;
        if (!el) {
            return;
        }
        const measure = () => setRoom(el.clientWidth);
        measure();
        const observer = new ResizeObserver(measure);
        observer.observe(el);
        return () => observer.disconnect();
    }, []);
    const railBeside = !!rail && !focus && room >= splitFrom + railGap + railWidth;
    const max = Math.max(paneMin, room - handleWidth - previewMin - (railBeside ? railGap + railWidth : 0));
    const shown = Math.min(max, Math.max(paneMin, Math.round(width)));
    const [dragging, setDragging] = useState(false);

    const resize = (next: number) => {
        onWidth(Math.min(max, Math.max(paneMin, Math.round(next))));
    };
    const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
        if (e.button !== 0) {
            return;
        }
        e.preventDefault();
        const target = e.currentTarget;
        const startX = e.clientX;
        const start = folded ? 0 : shown;
        // Right to left, the pane is on the right and grows to the left.
        const sign = isRtl(target) ? -1 : 1;
        target.setPointerCapture(e.pointerId);
        target.focus({ preventScroll: true });
        setDragging(true);
        let moved = false;
        const move = (ev: globalThis.PointerEvent) => {
            const next = start + sign * (ev.clientX - startX);
            if (!moved && Math.abs(ev.clientX - startX) < 3) {
                return;
            }
            moved = true;
            // Past half the least width, the pane folds.
            if (next < paneMin / 2) {
                if (!folded) {
                    onFolded(true);
                }
                return;
            }
            onFolded(false);
            resize(next);
        };
        const up = () => {
            setDragging(false);
            target.removeEventListener('pointermove', move);
            target.removeEventListener('pointerup', up);
            target.removeEventListener('pointercancel', up);
        };
        target.addEventListener('pointermove', move);
        target.addEventListener('pointerup', up);
        target.addEventListener('pointercancel', up);
    };
    const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
        // The arrow toward the preview widens the pane.
        const key = inlineArrow(e.key, isRtl(e.currentTarget));
        const by = e.shiftKey ? bigStep : step;
        if (key === 'ArrowRight') {
            if (folded) {
                onFolded(false);
            } else {
                resize(shown + by);
            }
        } else if (key === 'ArrowLeft') {
            // The arrows stop at the least width; Home or Enter folds.
            if (!folded) {
                resize(shown - by);
            }
        } else if (e.key === 'Home') {
            onFolded(true);
        } else if (e.key === 'End') {
            onFolded(false);
            resize(max);
        } else if (e.key === 'Enter') {
            onFolded(!folded);
        } else {
            return;
        }
        e.preventDefault();
    };

    const value = folded ? 0 : shown;
    const percentText = formatNumber(percent ?? 1, { style: 'percent', maximumFractionDigits: 0 });
    return (
        <div ref={box} className="relative flex min-h-0 min-w-0 flex-1">
            <section
                key="pane"
                data-edit-pane
                aria-labelledby={focus && drawer ? drawerHeadingId : undefined}
                hidden={focus ? !drawer : folded}
                style={focus || folded ? undefined : { width: shown }}
                className={
                    focus
                        ? 'absolute end-2 top-14 bottom-2 z-20 flex w-[26rem] max-w-[calc(100%-1rem)] flex-col overflow-hidden rounded-xl bg-canvas shadow-pop ring-1 ring-line'
                        : 'flex min-h-0 shrink-0 flex-col'
                }
            >
                {focus && drawer && (
                    <div
                        key="head"
                        className="flex shrink-0 items-start gap-2 border-b border-line bg-surface px-4 py-2.5"
                    >
                        <h2 id={drawerHeadingId} className="min-w-0 flex-1">
                            {drawer.context && (
                                <span className="block truncate text-[12px] text-muted">{drawer.context}</span>
                            )}
                            <span className="block truncate text-[15px] font-semibold">{drawer.title}</span>
                        </h2>
                        <IconButton icon={X} label={t('preview.drawerBack')} onClick={drawer.onClose} />
                    </div>
                )}
                <div
                    key="body"
                    className={`scrollbar-thin min-h-0 flex-1 overflow-y-auto scroll-pt-14 scroll-pb-12 ${
                        focus ? 'p-3' : 'px-1 pb-4'
                    }`}
                >
                    {pane}
                </div>
            </section>
            {!focus && folded && (
                <div key="strip" className="flex shrink-0 flex-col">
                    {strip}
                </div>
            )}
            {!focus && (
                <div
                    key="handle"
                    role="separator"
                    aria-orientation="vertical"
                    aria-label={t('preview.resize')}
                    aria-valuenow={value}
                    aria-valuemin={0}
                    aria-valuemax={max}
                    aria-valuetext={
                        folded
                            ? t('layout.formFolded')
                            : t('preview.resizeValue', { width: formatNumber(shown), percent: percentText })
                    }
                    aria-keyshortcuts="ArrowLeft ArrowRight Home End Enter"
                    title={t('preview.resizeHint')}
                    tabIndex={0}
                    onPointerDown={onPointerDown}
                    onDoubleClick={() => onFolded(!folded)}
                    onKeyDown={onKey}
                    className="group/handle relative grid shrink-0 cursor-col-resize touch-none place-items-center rounded-full key-visible:outline-2 key-visible:outline-accent"
                    style={{ width: handleWidth }}
                >
                    <span
                        aria-hidden
                        className={`h-10 w-1 rounded-full transition-colors ${
                            dragging ? 'bg-accent' : 'bg-line-strong group-hover/handle:bg-fg/40'
                        } group-focus-visible/handle:bg-accent`}
                    />
                </div>
            )}
            <div
                key="preview"
                className={`relative flex min-h-0 min-w-0 flex-1 flex-col ${dragging ? 'pointer-events-none select-none' : ''}`}
            >
                {preview}
                {rail && !focus && !railBeside && rail('over')}
            </div>
            {rail && railBeside && (
                <div key="rail" className="ms-3 flex min-h-0 shrink-0">
                    {rail('column')}
                </div>
            )}
        </div>
    );
}

// useFocusReturn remembers where the cursor was before something opened
// (remember, called first), and puts it back once it closed (restore): on
// that element when it is still there and shown, or on the fallback. It
// does so a frame later, once the editor is drawn anew, and not when the
// cursor moved somewhere else in that frame (a click or Tab), which it
// would take away.
export function useFocusReturn() {
    const from = useRef<HTMLElement | null>(null);
    return useRef({
        remember() {
            const active = window.document.activeElement;
            from.current = active instanceof HTMLElement && active !== window.document.body ? active : null;
        },
        restore(fallback: () => HTMLElement | null | undefined) {
            const was = from.current;
            from.current = null;
            const leaving = window.document.activeElement;
            requestAnimationFrame(() => {
                const now = window.document.activeElement;
                if (
                    now !== leaving &&
                    now instanceof HTMLElement &&
                    now !== window.document.body &&
                    now.isConnected &&
                    !now.closest('[hidden]')
                ) {
                    return;
                }
                const target = was?.isConnected && !was.closest('[hidden]') ? was : fallback();
                target?.focus({ preventScroll: true });
            });
        },
    }).current;
}
