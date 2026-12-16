import { Node, NodeViewWrapper, ReactNodeViewRenderer, mergeAttributes, type ReactNodeViewProps } from '@tiptap/react';
import { Check, X } from 'lucide-react';
import { useId, useRef } from 'react';

import { t } from '@/lib/i18n';
import { thumbnailURL } from '@/lib/media';
import type { MediaItem } from '@/types';

import { inputClass } from './ui';

// The library item an image node shows. The server adds it on read as
// attrs.file and drops it on write; only attrs.media is stored.
type ImageFile = Pick<MediaItem, 'id' | 'url' | 'alt' | 'variants' | 'focal_point'> | null;

// The longest alt text or caption the server takes (richtext.MaxCaption).
const maxText = 500;

// ImageNode is rich text's image block (ADR 0026): a media library item by
// ID, with its own alt text and caption. A null alt uses the library's; ""
// marks the image as decorative (the "Decorative image" box). Requests send
// it with decorative: true as well (lib/decorative.ts), since their empty
// strings arrive as null.
export const ImageNode = Node.create({
    name: 'image',
    group: 'block',
    atom: true,
    draggable: true,
    selectable: true,

    addAttributes() {
        // Copying and pasting inside the editor goes through HTML, so every
        // attribute is kept in a data attribute.
        return {
            media: {
                default: null,
                parseHTML: (el) => el.getAttribute('data-media'),
                renderHTML: (a) => ({ 'data-media': a.media }),
            },
            alt: {
                default: null,
                parseHTML: (el) => el.getAttribute('data-alt'),
                renderHTML: (a) => (a.alt === null ? {} : { 'data-alt': a.alt }),
            },
            caption: {
                default: null,
                parseHTML: (el) => el.getAttribute('data-caption'),
                renderHTML: (a) => (a.caption === null ? {} : { 'data-caption': a.caption }),
            },
            file: {
                default: null,
                parseHTML: (el) => {
                    try {
                        return JSON.parse(el.getAttribute('data-file') ?? 'null') as ImageFile;
                    } catch {
                        return null;
                    }
                },
                renderHTML: (a) => (a.file ? { 'data-file': JSON.stringify(a.file) } : {}),
            },
        };
    },

    parseHTML() {
        return [{ tag: 'figure[data-media]' }];
    },

    renderHTML({ node, HTMLAttributes }) {
        const file = node.attrs.file as ImageFile;
        return [
            'figure',
            mergeAttributes(HTMLAttributes),
            ['img', { src: file?.url ?? '', alt: (node.attrs.alt as string | null) ?? file?.alt ?? '' }],
        ];
    },

    addNodeView() {
        return ReactNodeViewRenderer(ImageView);
    },
});

function ImageView({ node, editor, selected, updateAttributes, deleteNode }: ReactNodeViewProps) {
    const file = node.attrs.file as ImageFile;
    const alt = node.attrs.alt as string | null;
    const caption = node.attrs.caption as string | null;
    const editable = editor.isEditable;
    const src = file ? thumbnailURL(file) : null;
    const focal = file?.focal_point;
    const decorative = alt === '';
    // The alt text typed before the box was ticked, back when it is cleared.
    const typed = useRef<string | null>(null);
    const id = useId();

    return (
        <NodeViewWrapper
            as="figure"
            data-drag-handle
            className={`group/image relative rounded-md bg-raised p-2 ring-1 ${
                selected ? 'ring-2 ring-accent' : 'ring-line'
            }`}
        >
            {src ? (
                <img
                    src={src}
                    alt={alt ?? file?.alt ?? ''}
                    draggable={false}
                    className="mx-auto max-h-64 max-w-full rounded object-contain"
                    style={focal ? { objectPosition: `${focal.x * 100}% ${focal.y * 100}%` } : undefined}
                />
            ) : (
                <p className="grid h-24 place-items-center rounded bg-hover px-3 text-center text-[13px] text-muted">
                    {t('rte.imageMissing')}
                </p>
            )}
            {editable ? (
                <div className="mt-2 grid gap-1.5">
                    {!decorative && (
                        <input
                            type="text"
                            aria-label={t('rte.imageAlt')}
                            placeholder={
                                file?.alt ? t('rte.imageAltPlaceholder', { alt: file.alt }) : t('rte.imageAltEmpty')
                            }
                            maxLength={maxText}
                            value={alt ?? ''}
                            onChange={(e) => updateAttributes({ alt: e.target.value === '' ? null : e.target.value })}
                            className={`${inputClass} h-8 text-[13px]`}
                        />
                    )}
                    <div className="py-0.5">
                        <label className="-ms-1 inline-flex items-center gap-1 text-[13px] text-fg">
                            {/* A 16-pixel box with a 24-pixel target (WCAG 2.5.8):
                                the native box cannot be given room of its own
                                inside the editor, so it is drawn. */}
                            <span className="relative grid size-6 shrink-0 place-items-center">
                                <input
                                    type="checkbox"
                                    checked={decorative}
                                    aria-describedby={`${id}-decorative`}
                                    onChange={(e) => {
                                        if (e.target.checked) {
                                            typed.current = alt;
                                            updateAttributes({ alt: '' });
                                        } else {
                                            updateAttributes({ alt: typed.current || null });
                                        }
                                    }}
                                    className="peer absolute inset-0 size-6 cursor-pointer appearance-none rounded-md key-visible:outline-2 key-visible:outline-accent"
                                />
                                <span
                                    aria-hidden
                                    className="pointer-events-none size-4 rounded border border-line-field bg-surface transition-colors peer-checked:border-accent peer-checked:bg-accent"
                                />
                                <Check
                                    aria-hidden
                                    strokeWidth={3}
                                    className="pointer-events-none absolute size-3 text-accent-fg opacity-0 peer-checked:opacity-100"
                                />
                            </span>
                            {t('rte.imageDecorative')}
                        </label>
                        <p id={`${id}-decorative`} className="ms-6 text-[12px] leading-normal text-muted">
                            {decorative ? t('rte.imageDecorativeOn') : t('rte.imageDecorativeHelp')}
                        </p>
                    </div>
                    <input
                        type="text"
                        aria-label={t('rte.imageCaption')}
                        placeholder={t('rte.imageCaptionPlaceholder')}
                        maxLength={maxText}
                        value={caption ?? ''}
                        onChange={(e) => updateAttributes({ caption: e.target.value === '' ? null : e.target.value })}
                        className={`${inputClass} h-8 text-[13px]`}
                    />
                </div>
            ) : (
                caption && <figcaption className="mt-2 text-center text-[13px] text-muted">{caption}</figcaption>
            )}
            {editable && (
                <button
                    type="button"
                    aria-label={t('rte.imageRemove')}
                    title={t('rte.imageRemove')}
                    onClick={() => deleteNode()}
                    className="absolute top-3 end-3 grid size-7 place-items-center rounded-md bg-surface/90 text-muted opacity-0 shadow-xs group-focus-within/image:opacity-100 group-hover/image:opacity-100 hover:text-danger focus-visible:opacity-100"
                >
                    <X className="size-4" aria-hidden />
                </button>
            )}
        </NodeViewWrapper>
    );
}
