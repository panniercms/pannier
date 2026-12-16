import { useRef, type KeyboardEvent, type PointerEvent } from 'react';

import { t } from '@/lib/i18n';
import { cropPosition } from '@/lib/media';
import type { CropPreset, FocalPoint } from '@/types';

// FocalPointEditor shows an image with a ring on its focal point (ADR 0026).
// Clicking or dragging on the image moves the point; with the image focused
// the arrow keys move it by 1%, or 10% with Shift. A null value is the
// centre.
export function FocalPointEditor({
    src,
    alt,
    value,
    disabled,
    describedBy,
    onChange,
    imageClassName = 'max-h-72',
}: {
    src: string;
    alt: string;
    value: FocalPoint | null;
    disabled: boolean;
    describedBy?: string;
    onChange: (value: FocalPoint) => void;
    // How tall the image may be; the library's dialog shows it larger.
    imageClassName?: string;
}) {
    const image = useRef<HTMLImageElement>(null);
    const dragging = useRef(false);
    const x = value?.x ?? 0.5;
    const y = value?.y ?? 0.5;

    function moveTo(e: PointerEvent) {
        const box = image.current?.getBoundingClientRect();
        if (!box || box.width === 0 || box.height === 0) {
            return;
        }
        onChange({
            x: round(clamp((e.clientX - box.left) / box.width)),
            y: round(clamp((e.clientY - box.top) / box.height)),
        });
    }

    function onKeyDown(e: KeyboardEvent) {
        const step = e.shiftKey ? 0.1 : 0.01;
        const moves: Record<string, [number, number]> = {
            ArrowLeft: [-step, 0],
            ArrowRight: [step, 0],
            ArrowUp: [0, -step],
            ArrowDown: [0, step],
        };
        const move = moves[e.key];
        if (!move) {
            return;
        }
        e.preventDefault();
        onChange({ x: round(clamp(x + move[0])), y: round(clamp(y + move[1])) });
    }

    const where = t('media.focalAt', { x: Math.round(x * 100), y: Math.round(y * 100) });

    return (
        <div
            role="group"
            tabIndex={disabled ? undefined : 0}
            aria-label={t('media.focalPoint')}
            aria-describedby={describedBy}
            onKeyDown={disabled ? undefined : onKeyDown}
            className="relative mx-auto w-fit rounded-md outline-none key-visible:ring-2 key-visible:ring-accent key-visible:ring-offset-2 key-visible:ring-offset-raised"
        >
            <img
                ref={image}
                src={src}
                alt={alt}
                draggable={false}
                onPointerDown={
                    disabled
                        ? undefined
                        : (e) => {
                              e.currentTarget.setPointerCapture(e.pointerId);
                              dragging.current = true;
                              moveTo(e);
                          }
                }
                onPointerMove={disabled ? undefined : (e) => dragging.current && moveTo(e)}
                onPointerUp={() => (dragging.current = false)}
                onPointerCancel={() => (dragging.current = false)}
                className={`block ${imageClassName} max-w-full touch-none rounded-md object-contain shadow-xs select-none ${
                    disabled ? '' : 'cursor-crosshair'
                }`}
            />
            {(value || !disabled) && (
                <span
                    aria-hidden
                    // direction-ok: the point is a place on the image, which is not mirrored; it is centred on it.
                    className="pointer-events-none absolute size-7 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-black shadow-[0_0_0_2px_rgb(255_255_255/0.85),inset_0_0_0_2px_rgb(255_255_255/0.85)]"
                    // direction-ok: x is measured from the image's left edge, as the server stores it.
                    style={{ left: `${x * 100}%`, top: `${y * 100}%` }}
                />
            )}
            <span className="sr-only" aria-live="polite">
                {where}
            </span>
        </div>
    );
}

// CropPreviews shows how each cropping preset cuts the image around the
// focal point, as the server will.
export function CropPreviews({
    src,
    width,
    height,
    focal,
    crops,
}: {
    src: string;
    width: number;
    height: number;
    focal: FocalPoint | null;
    crops: CropPreset[];
}) {
    if (crops.length === 0) {
        return null;
    }
    return (
        <section aria-label={t('media.cropPreviews')} className="mt-3">
            <ul className="flex flex-wrap items-end justify-center gap-3">
                {crops.map((crop) => {
                    const label = t('media.cropLabel', { name: crop.name, width: crop.width, height: crop.height });
                    return (
                        <li key={crop.name} className="flex flex-col items-center gap-1">
                            <span
                                className="block h-14 overflow-hidden rounded ring-1 ring-line"
                                style={{ aspectRatio: `${crop.width} / ${crop.height}` }}
                            >
                                <img
                                    src={src}
                                    alt=""
                                    loading="lazy"
                                    draggable={false}
                                    className="size-full object-cover"
                                    style={{
                                        objectPosition: cropPosition(width, height, focal, crop.width, crop.height),
                                    }}
                                />
                            </span>
                            <span className="max-w-28 truncate text-[11px] text-subtle" title={label}>
                                {label}
                            </span>
                        </li>
                    );
                })}
            </ul>
        </section>
    );
}

function clamp(n: number): number {
    return Math.min(1, Math.max(0, n));
}

// round keeps four places, as the server does.
function round(n: number): number {
    return Math.round(n * 10000) / 10000;
}
