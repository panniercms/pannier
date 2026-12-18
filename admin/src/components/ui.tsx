import {
    useEffect,
    useId,
    useLayoutEffect,
    useRef,
    useState,
    type ButtonHTMLAttributes,
    type CSSProperties,
    type ComponentType,
    type KeyboardEvent as ReactKeyboardEvent,
    type ReactNode,
} from 'react';

import { collectionIcon } from '@/lib/collectionIcon';
import { isRtl } from '@/lib/direction';
import { hue, initials } from '@/lib/format';
import { t } from '@/lib/i18n';
import type { FieldMeta } from '@/types';

// Building blocks shared by every page. Colours come from the tokens in
// app.css, so they follow the theme without dark: variants.

export type Tone = 'primary' | 'secondary' | 'ghost' | 'danger';

const tones: Record<Tone, string> = {
    primary: 'bg-accent text-accent-fg shadow-xs hover:bg-accent-hover disabled:opacity-50',
    secondary: 'bg-surface text-fg shadow-xs ring-1 ring-line-field hover:bg-hover disabled:opacity-50',
    ghost: 'text-muted hover:bg-hover hover:text-fg disabled:opacity-40',
    danger: 'bg-danger-solid text-white shadow-xs hover:opacity-90 disabled:opacity-50',
};

// Buttons are pills (ADR 0022, note of 2026-12-11), a little wider inside
// than a square button would be, so the label clears the round ends.
export function buttonClass(tone: Tone = 'primary', size: 'sm' | 'md' = 'md'): string {
    const sizes = size === 'sm' ? 'h-7 px-3 text-[13px]' : 'h-8 px-3.5 text-[13px]';
    return `inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full font-medium whitespace-nowrap transition-colors disabled:cursor-not-allowed ${sizes} ${tones[tone]}`;
}

export function Button({
    tone = 'primary',
    size = 'md',
    className = '',
    ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { tone?: Tone; size?: 'sm' | 'md' }) {
    return <button type="button" {...props} className={`${buttonClass(tone, size)} ${className}`} />;
}

type Icon = ComponentType<{ className?: string; 'aria-hidden'?: boolean }>;

// IconButton is a square button with an icon and an accessible label,
// shown as a tooltip.
export function IconButton({
    icon: IconComponent,
    label,
    className = '',
    active = false,
    ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { icon: Icon; label: string; active?: boolean }) {
    return (
        <button
            type="button"
            aria-label={label}
            title={label}
            {...props}
            className={`inline-grid size-8 shrink-0 place-items-center rounded-lg transition-colors disabled:cursor-not-allowed disabled:opacity-40 ${
                active ? 'bg-accent-soft text-accent-text' : 'text-muted hover:bg-hover hover:text-fg'
            } ${className}`}
        >
            <IconComponent className="size-4" aria-hidden />
        </button>
    );
}

export function Kbd({ children }: { children: ReactNode }) {
    return (
        <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded border border-line bg-raised px-1 font-sans text-[11px] font-medium text-subtle">
            {children}
        </kbd>
    );
}

export type BadgeTone = 'neutral' | 'inverted' | 'accent' | 'success' | 'warning' | 'danger';

const badgeTones: Record<BadgeTone, string> = {
    neutral: 'bg-hover text-muted',
    // The identity's neutral, inverted: a count that is news, not an error.
    inverted: 'bg-accent text-accent-fg',
    accent: 'bg-accent-soft text-accent-text',
    success: 'bg-success-soft text-success',
    warning: 'bg-warning-soft text-warning',
    danger: 'bg-danger-soft text-danger',
};

export function Badge({ tone = 'neutral', children }: { tone?: BadgeTone; children: ReactNode }) {
    return (
        <span
            className={`inline-flex h-5 items-center rounded px-1.5 text-[11px] font-medium whitespace-nowrap ${badgeTones[tone]}`}
        >
            {children}
        </span>
    );
}

// optionTone is the colour of a select field's option: the tone the
// collection gives it (schema.OptionTones), else statusTone's guess.
export function optionTone(field: Pick<FieldMeta, 'tones'> | undefined, value: string): BadgeTone {
    const tone = field?.tones?.[value];
    if (tone) {
        return tone === 'strong' ? 'inverted' : tone;
    }
    return statusTone(value);
}

// statusTone picks a badge colour for common status words.
export function statusTone(value: string): BadgeTone {
    const v = value.toLowerCase();
    if (['published', 'live', 'active', 'approved', 'done', 'public'].includes(v)) {
        return 'success';
    }
    if (['draft', 'pending', 'review', 'scheduled', 'in review'].includes(v)) {
        return 'warning';
    }
    if (['archived', 'rejected', 'deleted', 'private'].includes(v)) {
        return 'danger';
    }
    return 'neutral';
}

export function Avatar({ name, size = 'md', kind }: { name: string; size?: 'sm' | 'md'; kind?: string }) {
    const s = size === 'sm' ? 'size-5 text-[9px]' : 'size-7 text-[11px]';
    if (kind === 'system' || kind === 'token') {
        return (
            <span className={`grid shrink-0 place-items-center rounded-full bg-hover font-semibold text-muted ${s}`}>
                {kind === 'system' ? t('ui.avatarSystem') : t('ui.avatarToken')}
            </span>
        );
    }
    return (
        <span
            aria-hidden="true"
            className={`grid shrink-0 place-items-center rounded-full font-semibold text-white ${s}`}
            style={{ background: `oklch(var(--avatar-bg) ${hue(name)})` }}
        >
            {initials(name)}
        </span>
    );
}

// Tile is the coloured square that marks a collection. Its hue comes from
// the name; its lightness and chroma are tokens (--tile-bg, --tile-fg), kept
// quiet beside the monochrome studio and at 4.5:1 or more in both themes.
export function Tile({ name, label, size = 'md' }: { name: string; label: string; size?: 'sm' | 'md' | 'lg' }) {
    const s = size === 'sm' ? 'size-5 text-[10px]' : size === 'lg' ? 'size-9 text-sm' : 'size-6 text-[11px]';
    const h = hue(name);
    return (
        <span
            aria-hidden="true"
            className={`grid shrink-0 place-items-center rounded-md font-semibold ${s}`}
            style={{ background: `oklch(var(--tile-bg) ${h})`, color: `oklch(var(--tile-fg) ${h})` }}
        >
            {label.charAt(0).toUpperCase()}
        </span>
    );
}

// CollectionIcon is a collection's line icon (lib/collectionIcon.ts), where
// the admin moves between collections: the navigation, the editor's way
// back and Home's list. Records keep their Tile.
export function CollectionIcon({
    name,
    single = false,
    icon = '',
    className = 'size-3.5',
}: {
    name: string;
    single?: boolean;
    // The developer's choice (schema.Collection.Icon), '' for none.
    icon?: string;
    className?: string;
}) {
    const IconComponent = collectionIcon(name, single, icon);
    return <IconComponent className={`shrink-0 ${className}`} strokeWidth={1.75} aria-hidden />;
}

export const inputClass =
    'block w-full rounded-md border-0 bg-surface px-2.5 py-1.5 text-[14px] text-fg shadow-xs ring-1 ring-line-field placeholder:text-subtle focus:ring-1 focus:ring-subtle key-focus:ring-2 key-focus:ring-accent focus:outline-none disabled:bg-raised disabled:text-muted aria-invalid:ring-danger';

// compactSelectClass is a small select inside a dense row (a table's page
// size, a cell of the roles matrix, a value in the details rail): the same
// look as inputClass, at the height of a small button.
export const compactSelectClass =
    'h-7 rounded-md border-0 bg-surface pe-7 ps-2 text-[13px] text-fg shadow-xs ring-1 ring-line-field focus:ring-1 focus:ring-subtle key-focus:ring-2 key-focus:ring-accent focus:outline-none disabled:bg-raised disabled:text-muted';

// Field lays out a label, an input, help and an error.
// PrivateHint marks a field that the API leaves out of responses to
// visitors without a token.
export function PrivateHint() {
    return (
        <span className="ms-1 text-[11px] font-normal text-subtle" title={t('ui.privateHint')}>
            {t('ui.private')}
        </span>
    );
}

export function Field({
    id,
    label,
    help,
    error,
    required,
    isPrivate,
    hint,
    children,
}: {
    id: string;
    label: string;
    help?: string;
    error?: string;
    required?: boolean;
    isPrivate?: boolean;
    // A quiet mark after the label, such as "Same in every language".
    hint?: ReactNode;
    children: ReactNode;
}) {
    return (
        <div className="space-y-1.5">
            <label id={`${id}-label`} htmlFor={id} className="flex items-baseline gap-1 text-[13px] font-medium">
                {label}
                {required && (
                    <>
                        <span className="text-danger" aria-hidden="true">
                            *
                        </span>
                        <span className="sr-only">{t('ui.required')}</span>
                    </>
                )}
                {isPrivate && <PrivateHint />}
                {hint}
            </label>
            {/* The input comes right after its label, so inputs side by side
                line up whatever their help says; the error goes under the
                input, where the eye is, and the help after it. */}
            {children}
            {error && (
                <p id={`${id}-error`} className="text-[13px] text-danger">
                    {error}
                </p>
            )}
            {help && (
                <p id={`${id}-help`} className="text-[13px] text-muted">
                    {help}
                </p>
            )}
        </div>
    );
}

// NewPassword is a new-password input with a Show password switch (WCAG
// 3.3.7, ADR 0038): it takes paste and password managers, and showing what
// was typed replaces a second field to type it again.
export function NewPassword({
    id,
    value,
    onChange,
    invalid,
    describedBy: described,
    autoFocus,
}: {
    id: string;
    value: string;
    onChange: (value: string) => void;
    invalid?: boolean;
    describedBy?: string;
    autoFocus?: boolean;
}) {
    const [shown, setShown] = useState(false);
    return (
        <div className="flex gap-2">
            <input
                id={id}
                type={shown ? 'text' : 'password'}
                autoComplete="new-password"
                autoFocus={autoFocus}
                required
                className={inputClass}
                value={value}
                aria-invalid={invalid ? true : undefined}
                aria-describedby={described}
                onChange={(e) => onChange(e.target.value)}
            />
            <Button
                tone="secondary"
                className="h-[34px] shrink-0"
                aria-pressed={shown}
                aria-controls={id}
                onClick={() => setShown((s) => !s)}
            >
                {t('password.show')}
            </Button>
        </div>
    );
}

// Changed marks a field whose value differs from the saved one with a slim
// bar in the gutter beside it (ADR 0022). The bar is drawn outside the
// field's box, so marking a field never moves anything; className places it.
export function Changed({
    marked,
    className = '-start-3 sm:-start-4',
    children,
}: {
    marked: boolean;
    className?: string;
    children: ReactNode;
}) {
    return (
        <div className="relative">
            {marked && (
                <span
                    aria-hidden="true"
                    className={`pointer-events-none absolute top-0 bottom-0 w-0.5 rounded-full bg-accent ${className}`}
                />
            )}
            {children}
        </div>
    );
}

// focusFirstInvalid moves focus to the form's first field marked invalid,
// once the errors have drawn, so a screen reader reads its label and its
// error (aria-describedby) after a refused submit (WCAG 3.3.1).
export function focusFirstInvalid(form: HTMLFormElement | null) {
    requestAnimationFrame(() => form?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus());
}

export function describedBy(id: string, help?: string, error?: string): string | undefined {
    return [help && `${id}-help`, error && `${id}-error`].filter(Boolean).join(' ') || undefined;
}

// searchInputClass is a search field: a pill with a visible edge. Give it
// its height and inline padding (ps-8 beside a search icon).
export const searchInputClass =
    'block w-full rounded-full border-0 bg-surface text-fg shadow-xs ring-1 ring-line-field placeholder:text-subtle focus:ring-1 focus:ring-subtle key-focus:ring-2 key-focus:ring-accent focus:outline-none [&::-webkit-search-cancel-button]:hidden';

// --- Pages -----------------------------------------------------------------

// Every signed-in page sits in a centred column (docs/admin-layout.md#page-widths).
// Pages take one of two widths: wide for lists, tools and the dashboard,
// narrow (the reading width) for a page that is a single form, such as
// Account. The editor sizes itself: narrow, default with its details rail
// beside it, and full for its page layout (ADR 0032).
export type PageWidth = 'narrow' | 'default' | 'wide' | 'full';

export const pageWidths: Record<PageWidth, string> = {
    narrow: 'max-w-[42rem]',
    default: 'max-w-[64rem]',
    wide: 'max-w-[75rem]',
    full: 'max-w-[112rem]',
};

// readingColumn keeps a form at the reading width inside a wide page, at
// the column's start: the tabs of a tabbed page (Mail) stay where they are
// from tab to tab, while a form's lines stay short.
export const readingColumn = `${pageWidths.narrow} space-y-4`;

// The space between the page's column and the edge of its panel.
const pageGutter = 'px-4 sm:px-6 lg:px-8';

// Page lays out a signed-in page: its header and content in a centred
// column. The page scrolls as a whole; with fill it does not, and its
// content gets the height that is left, for a table or a list that
// scrolls inside its own card. A footer, such as the editor's save bar,
// stays at the bottom, lined up with the column.
export function Page({
    width = 'wide',
    title,
    count,
    description,
    actions,
    header,
    fill = false,
    tight = false,
    footer,
    children,
}: {
    width?: PageWidth;
    title?: ReactNode;
    count?: ReactNode;
    description?: ReactNode;
    actions?: ReactNode;
    // A header of the page's own, in place of the title row.
    header?: ReactNode;
    fill?: boolean;
    // Narrow gutters, for a page that gives its panel to one thing, such
    // as the editor's preview in Focus.
    tight?: boolean;
    footer?: ReactNode;
    children: ReactNode;
}) {
    // The scroller's scrollbar narrows its column, and the footer is outside
    // it, so the footer is narrowed by the same width to stay lined up with
    // the cards above it (an overlay scrollbar takes none).
    const scroller = useRef<HTMLDivElement>(null);
    const [gutter, setGutter] = useState(0);
    // The editor in Preview (full) keeps narrower gutters, so the page it
    // previews gets the room.
    const sides = width === 'full' ? 'px-4 lg:px-5' : pageGutter;
    useEffect(() => {
        const el = scroller.current;
        if (!footer || !el) return;
        const measure = () => setGutter(el.offsetWidth - el.clientWidth);
        measure();
        const observer = new ResizeObserver(measure);
        observer.observe(el);
        if (el.firstElementChild) observer.observe(el.firstElementChild);
        return () => observer.disconnect();
    }, [footer]);
    return (
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            <div
                ref={scroller}
                // Scrolling to a field keeps it clear of the toasts at the
                // bottom (WCAG 2.4.11), which sit above the footer if any.
                className={`flex min-h-0 flex-1 flex-col ${fill ? '' : `scrollbar-thin overflow-y-auto ${footer ? 'scroll-pb-12' : 'scroll-pb-28'}`} ${tight ? 'px-2 pt-2' : `${sides} pt-5 sm:pt-7`} ${
                    footer ? (tight ? 'pb-2' : 'pb-4') : fill ? 'pb-4 sm:pb-6' : 'pb-10'
                }`}
            >
                <div className={`mx-auto flex w-full ${pageWidths[width]} flex-col ${fill ? 'min-h-0 flex-1' : ''}`}>
                    {header ??
                        (title !== undefined && (
                            <PageHeader title={title} count={count} description={description} actions={actions} />
                        ))}
                    {children}
                </div>
            </div>
            {footer && (
                <div className={`shrink-0 ${tight ? 'px-2 pb-2' : `${sides} py-3 sm:py-4`}`}>
                    <div style={gutter ? { paddingRight: gutter } : undefined}>
                        <div className={`mx-auto w-full ${pageWidths[width]}`}>{footer}</div>
                    </div>
                </div>
            )}
        </div>
    );
}

// PageHeader is the title row of every page: an optional way back above
// it, the title with a count or a status beside it, a sentence under it,
// and the page's actions at the right. No bar and no line: space sets it
// apart.
export function PageHeader({
    title,
    count,
    description,
    actions,
    back,
}: {
    title: ReactNode;
    count?: ReactNode;
    description?: ReactNode;
    actions?: ReactNode;
    back?: ReactNode;
}) {
    return (
        <header className="mb-4 shrink-0 sm:mb-6">
            {back && <div className="mb-1 flex min-w-0 items-center">{back}</div>}
            {/* On a phone the actions take a row of their own under the
                title, so they never squeeze it or sit on top of it. */}
            <div className="flex flex-col gap-x-4 gap-y-3 sm:flex-row sm:flex-wrap sm:items-start">
                <div className="min-w-0 sm:flex-1">
                    <div className="flex min-h-8 flex-wrap items-center gap-x-2.5 gap-y-1">
                        {typeof title === 'string' ? <h1 className={pageTitleClass}>{title}</h1> : title}
                        {count !== undefined && <span className="text-[13px] text-subtle tabular-nums">{count}</span>}
                    </div>
                    {description && <div className="mt-1 text-[13px] text-muted">{description}</div>}
                </div>
                {actions && (
                    // Never wider than the page, so several actions wrap at 320 px.
                    <div className="flex min-h-8 max-w-full shrink-0 flex-wrap items-center gap-2">{actions}</div>
                )}
            </div>
        </header>
    );
}

// The type of every page's title, and of the editor's title field: large
// and tightly set (ADR 0022, note of 2026-12-11).
export const pageTitleClass = 'min-w-0 text-[24px] leading-tight font-semibold tracking-[-0.02em]';

// --- Cards -----------------------------------------------------------------

// A card is a white surface on the page's canvas, set apart by a faint
// ring and a soft shadow rather than a grey border.
export const cardClass = 'rounded-xl bg-surface shadow-card';

// CardHeader is the top row of a card that holds a list or an editor:
// its title and actions, without a line under it.
export function CardHeader({ children, className = '' }: { children: ReactNode; className?: string }) {
    return <div className={`flex min-h-12 shrink-0 items-center gap-2 px-3 pt-1 ${className}`}>{children}</div>;
}

export function EmptyState({
    icon: IconComponent,
    title,
    children,
}: {
    icon: Icon;
    title: string;
    children?: ReactNode;
}) {
    return (
        <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-16 text-center">
            <span className="grid size-10 place-items-center rounded-full bg-hover text-subtle">
                <IconComponent className="size-5" aria-hidden />
            </span>
            <div className="space-y-1">
                <p className="font-medium">{title}</p>
                {children && <div className="text-[13px] text-muted">{children}</div>}
            </div>
        </div>
    );
}

// --- Skeletons -------------------------------------------------------------

// A skeleton stands in for content that is still loading: grey shapes of
// the content's size, with a calm band sweeping across them (.skeleton in
// app.css; still under reduced motion). Shapes are hidden from screen
// readers; the region that waits gets aria-busy, and where it helps, one
// visually hidden sentence says what is loading. Show them through
// useDelayedFlag (lib/delayed.ts), so a fast answer shows none.

type Length = number | string;

const radii = { none: '0', sm: '4px', md: '6px', lg: '8px', xl: '12px', full: '9999px' } as const;

export type SkeletonRadius = keyof typeof radii | number;

const length = (v: Length | undefined) => (typeof v === 'number' ? `${v}px` : v);

// Skeleton is a block of a given size: a number is in pixels, a string any
// CSS length. Leave a size out to set it with className.
export function Skeleton({
    width,
    height,
    radius = 'md',
    className = '',
}: {
    width?: Length;
    height?: Length;
    radius?: SkeletonRadius;
    className?: string;
}) {
    return (
        <span
            aria-hidden="true"
            className={`skeleton block shrink-0 ${className}`}
            style={{
                width: length(width),
                height: length(height),
                borderRadius: typeof radius === 'number' ? radius : radii[radius],
            }}
        />
    );
}

// SkeletonCircle is a round skeleton, such as an avatar or a site's mark.
export function SkeletonCircle({ size = 28, className = '' }: { size?: Length; className?: string }) {
    return <Skeleton width={size} height={size} radius="full" className={className} />;
}

// SkeletonText stands in for lines of text in the type around it (set the
// font size and line height with className, as on the text it replaces):
// each line is one line box tall, so it takes the room the text will take,
// with a bar about as tall as the letters. The last of several is shorter.
export function SkeletonText({
    lines = 1,
    width = '100%',
    last = '60%',
    className = '',
}: {
    lines?: number;
    width?: Length;
    last?: Length;
    className?: string;
}) {
    return (
        <span aria-hidden="true" className={`block ${className}`}>
            {Array.from({ length: lines }, (_, i) => (
                <span key={i} className="flex h-[1lh] items-center">
                    <span
                        className="skeleton block h-[0.72em] max-w-full rounded-[4px]"
                        style={{ width: length(lines > 1 && i === lines - 1 ? last : width) }}
                    />
                </span>
            ))}
        </span>
    );
}

// --- Menu ------------------------------------------------------------------

export interface MenuItem {
    label: string;
    icon?: Icon;
    onSelect: () => void;
    danger?: boolean;
    disabled?: boolean;
    hint?: string;
    // A sentence shown under the label, such as what a block type is for.
    description?: string;
    // A short count at the end of the row, shown only; badgeLabel says it
    // for screen readers, after the label ("3 unread").
    badge?: string;
    badgeLabel?: string;
}

// Menu is a button that opens a list of actions. Arrow keys move between
// items; Escape and a click outside close it.
export function Menu({
    trigger,
    label,
    items,
    align = 'end',
    side = 'bottom',
    header,
    fixed = false,
}: {
    trigger: (props: {
        onClick: () => void;
        'aria-expanded': boolean;
        'aria-haspopup': 'menu';
        id: string;
    }) => ReactNode;
    label: string;
    items: (MenuItem | 'separator')[];
    align?: 'start' | 'end';
    // Which way it opens: down, or up from a bar at the bottom.
    side?: 'top' | 'bottom';
    header?: ReactNode;
    // Fixed to the window, so a box that scrolls (a table's) does not cut
    // it off: it opens down, or up when there is no room below, and closes
    // when anything scrolls.
    fixed?: boolean;
}) {
    const [open, setOpen] = useState(false);
    const id = useId();
    const box = useRef<HTMLDivElement>(null);
    const list = useRef<HTMLDivElement>(null);
    const [place, setPlace] = useState<CSSProperties | null>(null);

    useLayoutEffect(() => {
        if (!open || !fixed) {
            setPlace(null);
            return;
        }
        const trigger = document.getElementById(id)?.getBoundingClientRect();
        const height = list.current?.offsetHeight ?? 0;
        if (!trigger) {
            return;
        }
        const below = window.innerHeight - trigger.bottom;
        const top = below < height + 8 && trigger.top > height + 8 ? trigger.top - height - 4 : trigger.bottom + 4;
        // Lined up with the trigger's start or end edge: its left or right,
        // swapped right to left.
        const right = (align === 'end') !== isRtl(list.current);
        setPlace(
            right
                ? { position: 'fixed', top, right: window.innerWidth - trigger.right }
                : { position: 'fixed', top, left: trigger.left },
        );
        const close = (e: Event) => {
            if (!list.current?.contains(e.target as Node)) {
                setOpen(false);
            }
        };
        window.addEventListener('scroll', close, true);
        window.addEventListener('resize', close);
        return () => {
            window.removeEventListener('scroll', close, true);
            window.removeEventListener('resize', close);
        };
    }, [open, fixed, id, align]);

    useEffect(() => {
        if (!open) {
            return;
        }
        list.current?.querySelector<HTMLButtonElement>('[role=menuitem]:not(:disabled)')?.focus();
        function away(e: MouseEvent) {
            if (!box.current?.contains(e.target as Node)) {
                setOpen(false);
            }
        }
        document.addEventListener('mousedown', away);
        return () => document.removeEventListener('mousedown', away);
    }, [open]);

    function onKeyDown(e: ReactKeyboardEvent) {
        // On the closed button, the down and up arrows open the menu, as in
        // the ARIA menu button pattern (Enter and Space click it).
        if (!open) {
            if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && e.target === document.getElementById(id)) {
                e.preventDefault();
                setOpen(true);
            }
            return;
        }
        const buttons = Array.from(
            list.current?.querySelectorAll<HTMLButtonElement>('[role=menuitem]:not(:disabled)') ?? [],
        );
        const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
        if (e.key === 'Escape') {
            e.preventDefault();
            setOpen(false);
            document.getElementById(id)?.focus();
        } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            const next = e.key === 'ArrowDown' ? (at + 1) % buttons.length : (at - 1 + buttons.length) % buttons.length;
            buttons[next]?.focus();
        } else if (e.key === 'Home' || e.key === 'End') {
            e.preventDefault();
            (e.key === 'Home' ? buttons[0] : buttons[buttons.length - 1])?.focus();
        } else if (e.key === 'Tab') {
            setOpen(false);
        }
    }

    return (
        <div ref={box} className="relative" onKeyDown={onKeyDown}>
            {trigger({ onClick: () => setOpen((o) => !o), 'aria-expanded': open, 'aria-haspopup': 'menu', id })}
            {open && (
                <div
                    ref={list}
                    role="menu"
                    aria-label={label}
                    aria-labelledby={id}
                    style={fixed ? (place ?? { position: 'fixed', opacity: 0 }) : undefined}
                    className={`animate-pop z-40 min-w-52 rounded-lg border border-line bg-surface p-1 shadow-pop ${
                        fixed
                            ? ''
                            : `absolute ${side === 'top' ? 'bottom-full mb-1' : 'top-full mt-1'} ${align === 'end' ? 'end-0' : 'start-0'}`
                    }`}
                >
                    {header}
                    {items.map((item, i) =>
                        item === 'separator' ? (
                            <div key={`sep-${i}`} role="separator" className="my-1 h-px bg-line" />
                        ) : (
                            <button
                                key={item.label}
                                type="button"
                                role="menuitem"
                                disabled={item.disabled}
                                onClick={() => {
                                    setOpen(false);
                                    // Focus goes back to the menu's button before
                                    // the action runs: the item is about to go,
                                    // and a dialog the action opens returns focus
                                    // to whatever had it (WCAG 2.4.3).
                                    document.getElementById(id)?.focus();
                                    item.onSelect();
                                }}
                                className={`flex w-full items-center gap-2 rounded-md px-2 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none disabled:cursor-not-allowed disabled:opacity-40 ${
                                    item.description ? 'py-1.5' : 'h-8'
                                } ${item.danger ? 'text-danger' : 'text-fg'}`}
                            >
                                {item.icon && <item.icon className="size-4 opacity-70" aria-hidden />}
                                {item.description ? (
                                    <span className="min-w-0 flex-1">
                                        <span className="block font-medium">{item.label}</span>
                                        <span className="block text-[12px] text-muted">{item.description}</span>
                                    </span>
                                ) : (
                                    <span className="flex-1">{item.label}</span>
                                )}
                                {item.hint && <span className="text-[11px] text-subtle">{item.hint}</span>}
                                {item.badge && (
                                    <span aria-hidden="true" className="inline-flex">
                                        <Badge tone="inverted">{item.badge}</Badge>
                                    </span>
                                )}
                                {item.badgeLabel && <span className="sr-only">{item.badgeLabel}</span>}
                            </button>
                        ),
                    )}
                </div>
            )}
        </div>
    );
}

// --- Popover ---------------------------------------------------------------

// Popover is a button that opens a small panel of controls, such as a
// filter's editor. Escape and a click outside close it. The panel gets a
// close function, for a button inside that is done.
export function Popover({
    trigger,
    label,
    children,
    align = 'start',
    side = 'bottom',
    defaultOpen = false,
    open: shown,
    onOpenChange,
    returnFocus,
    className = '',
}: {
    trigger: (props: {
        onClick: () => void;
        'aria-expanded': boolean;
        'aria-haspopup': 'dialog';
        id: string;
    }) => ReactNode;
    label: string;
    children: (close: () => void) => ReactNode;
    // Which edge it lines up with: the trigger's start or end; beside the
    // trigger (side end), its top or its bottom.
    align?: 'start' | 'end';
    // Which way it opens: down, up from the bottom of the window, or beside
    // the trigger towards the page (the navigation rail's account, so the
    // panel never lies over the rail's links).
    side?: 'top' | 'bottom' | 'end';
    defaultOpen?: boolean;
    // Opened from elsewhere (a menu item): whether it is open, told when it
    // closes, and what gets focus back, in place of the trigger's button.
    open?: boolean;
    onOpenChange?: (open: boolean) => void;
    returnFocus?: () => HTMLElement | null;
    className?: string;
}) {
    const [own, setOwn] = useState(defaultOpen);
    const open = shown ?? own;
    const setOpen = (next: boolean) => {
        if (shown === undefined) {
            setOwn(next);
        }
        onOpenChange?.(next);
    };
    const id = useId();
    const box = useRef<HTMLDivElement>(null);

    useEffect(() => {
        if (!open) {
            return;
        }
        function away(e: MouseEvent) {
            if (!box.current?.contains(e.target as Node)) {
                setOpen(false);
            }
        }
        document.addEventListener('mousedown', away);
        return () => document.removeEventListener('mousedown', away);
    }, [open]);

    function close() {
        setOpen(false);
        (returnFocus?.() ?? document.getElementById(id))?.focus();
    }

    return (
        <div
            ref={box}
            className="relative"
            // Tabbing out of the panel closes it, so it never lies over the
            // control that has focus next (WCAG 2.4.11). A click outside is
            // handled above; focus that goes nowhere (null) is left alone.
            onBlur={(e) => {
                const next = e.relatedTarget as Node | null;
                if (open && next && !box.current?.contains(next)) {
                    setOpen(false);
                }
            }}
            onKeyDown={(e) => {
                if (e.key === 'Escape' && open) {
                    e.preventDefault();
                    e.stopPropagation();
                    close();
                }
            }}
        >
            {trigger({ onClick: () => setOpen(!open), 'aria-expanded': open, 'aria-haspopup': 'dialog', id })}
            {open && (
                <div
                    role="dialog"
                    aria-label={label}
                    className={`animate-pop absolute z-40 rounded-lg border border-line bg-surface shadow-pop ${
                        side === 'top' ? 'bottom-full mb-1' : side === 'end' ? 'start-full ms-2' : 'top-full mt-1'
                    } ${side === 'end' ? (align === 'end' ? 'bottom-0' : 'top-0') : align === 'end' ? 'end-0' : 'start-0'} ${className}`}
                >
                    {children(close)}
                </div>
            )}
        </div>
    );
}

// --- Dialog ----------------------------------------------------------------

// Dialog is a modal built on <dialog>, which traps focus and closes on
// Escape by itself. With onCancel, Escape and a click outside call it
// instead and leave the dialog open, for a dialog that asks before closing
// (unsaved changes). labelledBy names the dialog by its own heading.
export function Dialog({
    open,
    onClose,
    onCancel,
    title,
    labelledBy,
    children,
    className = '',
}: {
    open: boolean;
    onClose: () => void;
    onCancel?: () => void;
    title?: string;
    labelledBy?: string;
    children: ReactNode;
    className?: string;
}) {
    const ref = useRef<HTMLDialogElement>(null);
    useEffect(() => {
        const d = ref.current;
        if (!d) {
            return;
        }
        if (open && !d.open) {
            d.showModal();
        } else if (!open && d.open) {
            d.close();
        }
    }, [open]);
    return (
        <dialog
            ref={ref}
            aria-label={labelledBy ? undefined : title}
            aria-labelledby={labelledBy}
            // React passes a nested dialog's close and cancel up to this one;
            // only this dialog's own count.
            onClose={(e) => e.target === ref.current && onClose()}
            onCancel={
                onCancel
                    ? (e) => {
                          if (e.target === ref.current) {
                              e.preventDefault();
                              onCancel();
                          }
                      }
                    : undefined
            }
            onClick={(e) => e.target === ref.current && (onCancel ?? onClose)()}
            className={`animate-pop m-auto w-[calc(100%-2rem)] ${className.includes('max-w-') ? '' : 'max-w-md'} rounded-xl border border-line bg-surface p-0 text-fg shadow-pop ${className}`}
        >
            {open && children}
        </dialog>
    );
}

export function ConfirmDialog({
    open,
    onClose,
    onConfirm,
    title,
    children,
    confirm,
    dismiss,
    tone = 'danger',
    busy = false,
}: {
    open: boolean;
    onClose: () => void;
    onConfirm: () => void;
    title: string;
    children: ReactNode;
    confirm: string;
    // The button that closes the dialog, when "Cancel" would be read as
    // the action itself, as for cancelling a job.
    dismiss?: string;
    tone?: Tone;
    busy?: boolean;
}) {
    return (
        <Dialog open={open} onClose={onClose} title={title}>
            <div className="space-y-2 p-5">
                <h2 className="text-[15px] font-semibold">{title}</h2>
                <div className="text-[13px] text-muted">{children}</div>
            </div>
            <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                <Button tone="secondary" onClick={onClose}>
                    {dismiss ?? t('common.cancel')}
                </Button>
                <Button tone={tone} onClick={onConfirm} disabled={busy} autoFocus>
                    {confirm}
                </Button>
            </div>
        </Dialog>
    );
}
