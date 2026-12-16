import { router, usePage } from '@inertiajs/react';
import {
    AppWindow,
    ArrowLeft,
    Ellipsis,
    ExternalLink,
    Maximize2,
    Minimize2,
    Monitor,
    MousePointerClick,
    RotateCw,
    Scaling,
    Search,
    Share2,
    Smartphone,
    Tablet,
    X,
} from 'lucide-react';
import {
    useCallback,
    useEffect,
    useMemo,
    useRef,
    useLayoutEffect,
    useState,
    type ReactNode,
    type RefObject,
} from 'react';

import { keepDecorative } from '@/lib/decorative';
import { formatList, formatNumber, t, type MessageKey } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import { readBreakpoint, saveBreakpoint } from '@/lib/previewPrefs';
import type { PreviewBreakpoint, PreviewConfig, SEOPreview, SharedProps, Value } from '@/types';

import { SEOPreviewPanel, type SEOView } from './SearchPreview';
import { Button, IconButton, Menu, buttonClass, type MenuItem } from './ui';

// What the column shows (ADR 0033, note of 2026-12-10): the site's page,
// or the Search engines card's search result or shared link, for a
// collection with search previews.
export type PreviewView = 'page' | SEOView;

// The preview column (ADR 0032): the site, framed beside the form, showing
// the record with the editor's unsaved changes. It opens a preview token for
// the record, frames the URL the collection's template gives, and sends
// the form's values (about 300 ms after the last change) to the admin's own
// route, which keeps them for the token. Then it tells the site: the
// overlaid record for a site in client mode ("update"), or "changed" for a
// site that renders on the server and reloads. Messages go only to the
// preview's origin, and only those from the frame at that origin are read.

interface Link {
    token: string;
    // A path when the site is the admin's own origin, and origin is empty.
    url: string;
    origin: string;
    expires: string;
}

// frameOrigin is where the preview lives: the template's origin, or the
// admin's own for a site the application renders.
function frameOrigin(link: Link): string {
    return link.origin || window.location.origin;
}

// trusted says whether the admin may frame and listen to that origin.
function trusted(link: Link, origins: string[]): boolean {
    return link.origin === '' || origins.includes(link.origin);
}

// What the site's helper says in its "ready" message.
interface Ready {
    mode: 'client' | 'server';
    expand: string[];
    fields: string[];
    locale: string;
    // How many marked elements the page had when it loaded, or null from a
    // helper older than click-to-edit (1.1.0), which ignores edit mode.
    marks: number | null;
}

interface Message {
    pannier?: string;
    v?: number;
    type?: string;
    [key: string]: unknown;
}

const fit = 'fit';

// The breakpoint the preview starts on (ADR 0032, note of 2026-12-15): the
// site's desktop layout, scaled to fit, so the editor sees the page as
// most visitors do; the widest breakpoint when none is named desktop.
function defaultBreakpoint(config: PreviewConfig): string {
    const desktop = config.breakpoints.find((b) => b.name === 'desktop');
    const widest = [...config.breakpoints].sort((a, b) => b.width - a.width)[0];
    return (desktop ?? widest)?.name ?? fit;
}

// The breakpoint the preview starts on over the form, on a narrow screen
// (ADR 0032, note of 2026-12-15): the widest that is shown at full size,
// such as the phone layout on a phone, else the narrowest.
function fittingBreakpoint(config: PreviewConfig, room: number): string {
    const byWidth = [...config.breakpoints].sort((a, b) => b.width - a.width);
    return (byWidth.find((b) => b.width <= room) ?? byWidth[byWidth.length - 1])?.name ?? fit;
}

// Below this width the toolbar keeps its main tools and puts the others
// (the search views, fit, reload, new tab) in a More menu.
const compactToolbar = 600;

const icons = { mobile: Smartphone, tablet: Tablet, desktop: Monitor } as const;

// The widest the page gets outside Preview (Page's "wide").
const widestPage = 1200;

// useEditorRoom measures the width the editor's page has for its content:
// the element's width less the page's gutters (Page's px-4 sm:px-6
// lg:px-8), at most the page's widest (or cap).
export function useEditorRoom(ref: RefObject<HTMLElement | null>, cap = widestPage): number {
    const [room, setRoom] = useState(0);
    useLayoutEffect(() => {
        const el = ref.current;
        if (!el) {
            return;
        }
        const measure = () => {
            const width = el.clientWidth;
            const gutters = window.innerWidth >= 1024 ? 64 : window.innerWidth >= 640 ? 48 : 32;
            setRoom(Math.min(cap, Math.max(0, width - gutters)));
        };
        measure();
        const observer = new ResizeObserver(measure);
        observer.observe(el);
        return () => observer.disconnect();
    }, [ref, cap]);
    return room;
}

// breakpointName returns a breakpoint's label: the admin's word for the
// usual three, the application's name for any other.
function breakpointName(b: PreviewBreakpoint): string {
    if (b.name === 'mobile' || b.name === 'tablet' || b.name === 'desktop') {
        return t(`preview.bp.${b.name}` as MessageKey);
    }
    return b.name;
}

// How long the frame has to say "ready" before the column shows what to
// check instead of a blank page.
const readyTimeout = 5000;
// A token works for an hour; the column takes a new one five minutes before.
const renewBefore = 5 * 60 * 1000;

export interface PreviewColumnProps {
    collection: string;
    recordId: string;
    locale: string;
    values: Record<string, Value>;
    // The form has changes the record has not saved.
    dirty: boolean;
    config: PreviewConfig;
    fieldLabel: (name: string) => string;
    // Over the edit pane (a narrow editor) rather than beside it: hidden
    // while the editor is back at the form (the page stays loaded), what
    // takes them back to it, and what closes Preview from there.
    over: boolean;
    hidden: boolean;
    onShowForm: () => void;
    onClose: () => void;
    // Focus (beside only): the preview fills the editor area, with the
    // record's title and status at the start of the toolbar.
    focus: boolean;
    onFocusToggle: () => void;
    focusTitle?: ReactNode;
    // How big the page shows (1 for 100%), for the handle's value.
    onScale?: (scale: number) => void;
    // Escape pressed in the page (helper 1.2.0), which the admin's own
    // key handlers cannot hear while the frame has the keys.
    onEscape?: () => void;
    // Click-to-edit (ADR 0032, phase 2): what the outlines say for each
    // field path, the path of the field the cursor is in (highlighted in
    // the preview), and what opens a field the editor clicked.
    labels: Record<string, string>;
    highlight: string;
    onFocusField: (path: string) => void;
    // The document's review stage (ADR 0031), shown in the toolbar.
    stageBadge?: ReactNode;
    // The search previews, beside the page, from the editor's one answer
    // (useSEOPreview), when the collection has them.
    seo?: { view: PreviewView; onView: (view: PreviewView) => void; preview: SEOPreview | null; failed: boolean };
    // The edit pane's selected block, outlined in the preview whether or
    // not Click to edit is on; with it on, the field the cursor is in wins.
    selected?: string;
}

// A field path from the site: field names and item keys, with dots.
const pathPattern = /^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$/;

// A click on another record's field opens that record, with the preview
// and the field; the hand-off survives the page change in sessionStorage.
const handoffKey = 'pannier.preview.handoff';

interface Handoff {
    collection: string;
    id: string;
    path: string;
}

// takePreviewHandoff returns the field to open in this record when the
// preview of another sent the editor here ("" for none), or null when it
// did not.
export function takePreviewHandoff(collection: string, id: string): string | null {
    try {
        const raw = sessionStorage.getItem(handoffKey);
        if (!raw) {
            return null;
        }
        const h = JSON.parse(raw) as Handoff;
        if (h.collection !== collection || h.id !== id) {
            return null;
        }
        sessionStorage.removeItem(handoffKey);
        return typeof h.path === 'string' ? h.path : '';
    } catch {
        return null;
    }
}

export function PreviewColumn({
    collection,
    recordId,
    locale,
    values,
    dirty,
    config,
    fieldLabel,
    over,
    hidden,
    onShowForm,
    onClose,
    focus,
    onFocusToggle,
    focusTitle,
    onScale,
    onEscape,
    labels,
    highlight,
    onFocusField,
    stageBadge,
    seo,
    selected = '',
}: PreviewColumnProps) {
    const view = seo?.view ?? 'page';
    const onPage = view === 'page';
    const { pannier, auth } = usePage<SharedProps>().props;
    const user = auth.user?.id ?? '';
    const frame = useRef<HTMLIFrameElement>(null);
    const stage = useRef<HTMLDivElement>(null);
    const [link, setLink] = useState<Link | null>(null);
    const [failed, setFailed] = useState('');
    const [expired, setExpired] = useState(false);
    const [ready, setReady] = useState<Ready | null>(null);
    const [late, setLate] = useState(false);
    const [path, setPath] = useState('');
    const [skipped, setSkipped] = useState<string[]>([]);
    const [reloads, setReloads] = useState(0);
    const [opens, setOpens] = useState(0);
    // Over the form (a narrow screen), the preview starts on the layout that
    // fits it, whatever was chosen on a wider screen.
    const [breakpoint, setBreakpoint] = useState(() =>
        over ? fittingBreakpoint(config, window.innerWidth) : (readBreakpoint(user) ?? defaultBreakpoint(config)),
    );
    const back = useRef<HTMLButtonElement>(null);
    // Over the form, the cursor goes to the panel when it shows, and Escape
    // goes back to the form, unless a dialog or menu took the key.
    const showFormRef = useRef(onShowForm);
    showFormRef.current = onShowForm;
    useEffect(() => {
        if (!over || hidden) {
            return;
        }
        back.current?.focus();
        function onKey(e: globalThis.KeyboardEvent) {
            if (e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog[open]')) {
                showFormRef.current();
            }
        }
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [over, hidden]);
    const [stageSize, setStageSize] = useState({ width: 0, height: 0 });
    // Edit mode: the page outlines its marked fields under the pointer and
    // the keyboard, and a click opens the field instead of a link.
    const [editMode, setEditMode] = useState(false);
    // A field of another record that the editor clicked.
    const [elsewhere, setElsewhere] = useState<Handoff | null>(null);

    const headers = useMemo(
        () => ({ Accept: 'application/json', 'Content-Type': 'application/json', 'X-XSRF-TOKEN': xsrfToken() }),
        [],
    );

    // Open a token for the record, and a new one before it runs out.
    useEffect(() => {
        const controller = new AbortController();
        setFailed('');
        setExpired(false);
        fetch(`${pannier.path}/collections/${encodeURIComponent(collection)}/${encodeURIComponent(recordId)}/preview`, {
            method: 'POST',
            headers,
            body: JSON.stringify({ locale }),
            signal: controller.signal,
        })
            .then(async (res) => {
                const body = (await res.json().catch(() => ({}))) as Link & { message?: string };
                if (!res.ok) {
                    throw new Error(body.message || String(res.status));
                }
                setReady(null);
                setLate(false);
                setLink(body);
            })
            .catch((e: Error) => {
                if (!controller.signal.aborted) {
                    setFailed(e.message);
                }
            });
        return () => controller.abort();
    }, [pannier.path, collection, recordId, locale, headers, opens]);

    useEffect(() => {
        if (!link) {
            return;
        }
        const left = new Date(link.expires).getTime() - Date.now() - renewBefore;
        const timer = window.setTimeout(() => setOpens((n) => n + 1), Math.max(left, 10_000));
        return () => window.clearTimeout(timer);
    }, [link]);

    // A frame that never says "ready" gets the checklist.
    useEffect(() => {
        if (!link || ready) {
            return;
        }
        const timer = window.setTimeout(() => setLate(true), readyTimeout);
        return () => window.clearTimeout(timer);
    }, [link, ready, reloads]);

    const post = useCallback(
        (type: string, data: Record<string, unknown> = {}) => {
            if (link && frame.current?.contentWindow) {
                frame.current.contentWindow.postMessage({ pannier: 'preview', v: 1, type, ...data }, frameOrigin(link));
            }
        },
        [link],
    );

    // Send the form's values, then tell the site.
    const send = useCallback(
        (signal?: AbortSignal) => {
            if (!link) {
                return;
            }
            fetch(`${pannier.path}/preview`, {
                method: 'PUT',
                headers,
                signal,
                body: JSON.stringify({
                    token: link.token,
                    values: keepDecorative(values),
                    record: ready?.mode === 'client',
                    expand: ready?.expand ?? [],
                    fields: ready?.fields ?? [],
                    locale: ready?.locale || locale,
                }),
            })
                .then(async (res) => {
                    if (res.status === 403) {
                        setExpired(true);
                        post('expired', { message: t('preview.expiredNotice') });
                        return;
                    }
                    if (!res.ok) {
                        throw new Error(String(res.status));
                    }
                    const body = (await res.json()) as { skipped: string[]; record?: unknown };
                    setSkipped(body.skipped ?? []);
                    if (ready?.mode === 'client') {
                        post('update', { record: body.record });
                    } else if (ready) {
                        post('changed');
                    }
                })
                .catch(() => {
                    // The next change tries again.
                });
        },
        [link, pannier.path, headers, values, ready, locale, post],
    );

    const body = JSON.stringify(values);
    // The values the server keeps for this token, as sent last. A page that
    // reloads reads them itself, so a "ready" alone sends nothing again.
    const sent = useRef<string | null>(null);
    useEffect(() => {
        sent.current = null;
    }, [link]);
    useEffect(() => {
        if (!ready || body === sent.current) {
            return;
        }
        if (sent.current === null && !dirty) {
            // The frame already shows the saved record.
            sent.current = body;
            return;
        }
        const controller = new AbortController();
        const timer = window.setTimeout(() => {
            sent.current = body;
            send(controller.signal);
        }, 300);
        return () => {
            window.clearTimeout(timer);
            controller.abort();
        };
        // eslint-disable-next-line react-hooks/exhaustive-deps -- body stands for values
    }, [body, ready]);

    // The latest onFocusField, so the message listener needs no new
    // subscription when the form re-renders.
    const focusRef = useRef(onFocusField);
    focusRef.current = onFocusField;
    const escapeRef = useRef(onEscape);
    escapeRef.current = onEscape;

    // Edit mode and the outlines' labels, sent again when either changes
    // and to every page the frame loads.
    const labelsBody = JSON.stringify(labels);
    useEffect(() => {
        if (!ready) {
            return;
        }
        post('edit-mode', {
            on: editMode,
            labels: JSON.parse(labelsBody) as Record<string, string>,
            other: t('preview.mark.other'),
            hint: t('preview.mark.hint'),
        });
    }, [ready, editMode, labelsBody, post]);

    // Highlight back: while Click to edit is on, the field the cursor is
    // in is outlined in the preview, scrolled into view when it changes
    // (not on a reload). Turning Click to edit off clears the outline, so
    // the preview shows the page as it is.
    const highlighted = useRef('');
    useEffect(() => {
        if (!ready) {
            return;
        }
        const path = editMode ? highlight || selected : selected;
        post('highlight', { path, scroll: path !== '' && path !== highlighted.current });
        highlighted.current = path;
    }, [ready, editMode, highlight, selected, post]);

    // Messages from the frame, and only from it.
    useEffect(() => {
        if (!link) {
            return;
        }
        function onMessage(e: MessageEvent) {
            const m = e.data as Message;
            if (
                !link ||
                e.source !== frame.current?.contentWindow ||
                e.origin !== frameOrigin(link) ||
                !trusted(link, config.origins) ||
                !m ||
                m.pannier !== 'preview' ||
                m.v !== 1
            ) {
                return;
            }
            if (m.type === 'ready') {
                setReady({
                    mode: m.mode === 'client' ? 'client' : 'server',
                    expand: Array.isArray(m.expand) ? (m.expand as string[]) : [],
                    fields: Array.isArray(m.fields) ? (m.fields as string[]) : [],
                    locale: typeof m.locale === 'string' ? m.locale : '',
                    marks: typeof m.marks === 'number' ? m.marks : null,
                });
                setLate(false);
                post('init', { collection, id: recordId, versions: [1] });
            } else if (m.type === 'navigated' && typeof m.path === 'string') {
                setPath(m.path);
            } else if (
                m.type === 'focus' &&
                typeof m.collection === 'string' &&
                typeof m.id === 'string' &&
                typeof m.path === 'string' &&
                pathPattern.test(m.path)
            ) {
                if (m.collection === collection && m.id === recordId) {
                    setElsewhere(null);
                    focusRef.current(m.path);
                } else {
                    setElsewhere({ collection: m.collection, id: m.id, path: m.path });
                }
            } else if (m.type === 'edit-mode' && m.on === false) {
                setEditMode(false);
            } else if (m.type === 'escape') {
                escapeRef.current?.();
            }
        }
        window.addEventListener('message', onMessage);
        return () => window.removeEventListener('message', onMessage);
    }, [link, config.origins, post, collection, recordId]);

    // The frame's size: a breakpoint wider than the column is scaled down.
    useEffect(() => {
        const el = stage.current;
        if (!el) {
            return;
        }
        const observer = new ResizeObserver(([entry]) => {
            if (entry) {
                setStageSize({ width: entry.contentRect.width, height: entry.contentRect.height });
            }
        });
        observer.observe(el);
        return () => observer.disconnect();
    }, []);
    // A breakpoint the site no longer has falls back to the default.
    const chosen =
        breakpoint === fit
            ? undefined
            : (config.breakpoints.find((b) => b.name === breakpoint) ??
              config.breakpoints.find((b) => b.name === defaultBreakpoint(config)));
    const scale = chosen && stageSize.width > 0 ? Math.min(1, stageSize.width / chosen.width) : 1;
    const frameStyle = chosen
        ? {
              width: chosen.width,
              height: stageSize.height / scale,
              transform: scale < 1 ? `scale(${scale})` : undefined,
              transformOrigin: 'top left',
              // A breakpoint narrower than the column sits in its middle.
              marginInline: scale < 1 ? undefined : 'auto',
          }
        : { width: '100%', height: '100%' };
    const scaleRef = useRef(onScale);
    scaleRef.current = onScale;
    useEffect(() => {
        scaleRef.current?.(scale);
    }, [scale]);
    const percent = formatNumber(scale, { style: 'percent', maximumFractionDigits: 0 });
    // Desktop, tablet, mobile: the widest first, then "Fit the column".
    const breakpoints = [...config.breakpoints].sort((a, b) => b.width - a.width);

    // A choice made over the form lasts while it is open; a wider screen
    // keeps its own.
    const choose = (name: string) => {
        setBreakpoint(name);
        if (!over) {
            saveBreakpoint(user, name);
        }
    };
    const compact = stageSize.width > 0 && stageSize.width < compactToolbar;
    const reload = () => {
        setReady(null);
        setLate(false);
        setReloads((n) => n + 1);
    };
    // The tools a narrow toolbar puts in its More menu.
    const views = [
        { id: 'page', icon: AppWindow, label: t('preview.showPage') },
        { id: 'search', icon: Search, label: t('preview.showSearch') },
        { id: 'social', icon: Share2, label: t('preview.showShared') },
    ] as const;
    const moreItems: MenuItem[] = [
        ...(seo
            ? views
                  .filter((v) => v.id !== view)
                  .map((v) => ({ label: v.label, icon: v.icon, onSelect: () => seo.onView(v.id) }))
            : []),
        ...(onPage && chosen ? [{ label: t('preview.fit'), icon: Scaling, onSelect: () => choose(fit) }] : []),
        ...(link ? [{ label: t('preview.reload'), icon: RotateCw, onSelect: reload }] : []),
        ...(link
            ? [
                  {
                      label: t('preview.newTab'),
                      icon: ExternalLink,
                      onSelect: () => window.open(link.url, '_blank', 'noopener,noreferrer'),
                  },
              ]
            : []),
    ];

    const shownPath = path || (link ? pathOf(link.url) : '');
    // Why edit mode would outline nothing: a helper from before
    // click-to-edit, or a page rendered on the server with no marks.
    const editModeProblem: MessageKey | null = !ready
        ? null
        : ready.marks === null
          ? 'preview.editModeOld'
          : ready.marks === 0 && ready.mode === 'server'
            ? 'preview.editModeNone'
            : null;

    return (
        <aside
            data-preview-column
            aria-label={t('preview.label')}
            hidden={over && hidden}
            className={
                over
                    ? // Over the form: the editor's whole height, the sidebar left in view.
                      'absolute inset-0 z-30 flex flex-col bg-surface md:rounded-xl'
                    : 'flex min-h-0 min-w-0 flex-1 flex-col rounded-xl bg-surface shadow-card'
            }
        >
            <div className="flex h-12 shrink-0 items-center gap-1 border-b border-line px-2">
                {focus && focusTitle && (
                    <div className="me-1 flex max-w-[40%] min-w-0 shrink items-center gap-2 border-e border-line ps-2 pe-2">
                        {focusTitle}
                    </div>
                )}
                {over && (
                    <button
                        ref={back}
                        type="button"
                        onClick={onShowForm}
                        className={`${buttonClass('ghost', 'sm')} me-1 shrink-0`}
                    >
                        <ArrowLeft className="size-4" aria-hidden />
                        <span className="hidden sm:inline">{t('preview.form')}</span>
                        <span className="sr-only sm:hidden">{t('preview.form')}</span>
                    </button>
                )}
                {seo && !compact && (
                    <div
                        role="group"
                        aria-label={t('preview.show')}
                        className="me-1 flex items-center gap-0.5 border-e border-line pe-1"
                    >
                        {views.map((v) => (
                            <IconButton
                                key={v.id}
                                icon={v.icon}
                                label={v.label}
                                aria-pressed={view === v.id}
                                active={view === v.id}
                                onClick={() => seo.onView(v.id)}
                            />
                        ))}
                    </div>
                )}
                <div
                    role="group"
                    aria-label={t('preview.breakpoints')}
                    hidden={!onPage}
                    className="flex items-center gap-0.5"
                >
                    {breakpoints.map((b) => (
                        <IconButton
                            key={b.name}
                            icon={icons[b.name as keyof typeof icons] ?? Monitor}
                            label={t('preview.bpWidth', { name: breakpointName(b), width: formatNumber(b.width) })}
                            aria-pressed={chosen?.name === b.name}
                            active={chosen?.name === b.name}
                            onClick={() => choose(b.name)}
                        />
                    ))}
                    {(!compact || !chosen) && (
                        <IconButton
                            icon={Scaling}
                            label={t('preview.fit')}
                            aria-pressed={!chosen}
                            active={!chosen}
                            onClick={() => choose(fit)}
                        />
                    )}
                </div>
                {onPage && (
                    <span
                        title={t('preview.scale', { percent })}
                        className="px-1 text-[12px] text-subtle tabular-nums"
                        data-preview-scale
                    >
                        <span aria-hidden>{percent}</span>
                        <span className="sr-only">{t('preview.scale', { percent })}</span>
                    </span>
                )}
                {stageBadge}
                <span
                    // An address reads left to right in every language.
                    dir="ltr"
                    className="min-w-0 flex-1 truncate px-1 text-center font-mono text-[12px] text-muted"
                    title={shownPath}
                >
                    {shownPath}
                </span>
                <IconButton
                    icon={MousePointerClick}
                    label={t('preview.editMode')}
                    aria-pressed={editMode}
                    active={editMode}
                    disabled={!ready || !onPage}
                    onClick={() => setEditMode((on) => !on)}
                />
                {compact ? (
                    moreItems.length > 0 && (
                        <Menu
                            label={t('preview.more')}
                            items={moreItems}
                            trigger={(props) => (
                                <button
                                    type="button"
                                    {...props}
                                    aria-label={t('preview.more')}
                                    title={t('preview.more')}
                                    className="inline-grid size-8 shrink-0 place-items-center rounded-md text-muted transition-colors hover:bg-hover hover:text-fg"
                                >
                                    <Ellipsis className="size-4" aria-hidden />
                                </button>
                            )}
                        />
                    )
                ) : (
                    <IconButton icon={RotateCw} label={t('preview.reload')} disabled={!link} onClick={reload} />
                )}
                {link && !compact && (
                    <a
                        href={link.url}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label={t('preview.newTab')}
                        title={t('preview.newTab')}
                        className="inline-grid size-8 shrink-0 place-items-center rounded-md text-muted transition-colors hover:bg-hover hover:text-fg"
                    >
                        <ExternalLink className="size-4" aria-hidden />
                    </a>
                )}
                {over ? (
                    <IconButton icon={X} label={t('preview.close')} onClick={onClose} />
                ) : (
                    <span className="ms-1 flex items-center border-s border-line ps-1">
                        <IconButton
                            data-preview-focus
                            icon={focus ? Minimize2 : Maximize2}
                            label={focus ? t('preview.focusLeave') : t('preview.focus')}
                            aria-pressed={focus}
                            aria-keyshortcuts="F"
                            active={focus}
                            onClick={onFocusToggle}
                        />
                    </span>
                )}
            </div>
            {editMode && ready && !elsewhere && (
                <p
                    role="status"
                    className={`shrink-0 border-b border-line px-3 py-2 text-[13px] text-fg ${
                        editModeProblem ? 'bg-warning-soft' : 'bg-accent-soft'
                    }`}
                >
                    {editModeProblem ? t(editModeProblem) : t('preview.editModeOn')}
                </p>
            )}
            {elsewhere && (
                <div
                    role="status"
                    className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-line bg-accent-soft px-3 py-2 text-[13px] text-fg"
                >
                    <span className="min-w-0 flex-1">{t('preview.elsewhere')}</span>
                    <span className="flex items-center gap-1">
                        <Button
                            tone="secondary"
                            size="sm"
                            onClick={() => {
                                try {
                                    sessionStorage.setItem(handoffKey, JSON.stringify(elsewhere));
                                } catch {
                                    // Without storage the record opens without the preview.
                                }
                                const query = locale ? `?locale=${encodeURIComponent(locale)}` : '';
                                router.visit(
                                    `${pannier.path}/collections/${encodeURIComponent(elsewhere.collection)}/${encodeURIComponent(elsewhere.id)}${query}`,
                                );
                            }}
                        >
                            {t('preview.elsewhereOpen')}
                        </Button>
                        <Button tone="ghost" size="sm" onClick={() => setElsewhere(null)}>
                            {t('preview.elsewhereDismiss')}
                        </Button>
                    </span>
                </div>
            )}
            {(skipped.length > 0 || expired) && (
                <p
                    role="status"
                    className="shrink-0 border-b border-line bg-warning-soft px-3 py-2 text-[13px] text-fg"
                >
                    {expired ? (
                        <>
                            {t('preview.expired')}{' '}
                            <button
                                type="button"
                                className="font-medium underline"
                                onClick={() => setOpens((n) => n + 1)}
                            >
                                {t('preview.reopen')}
                            </button>
                        </>
                    ) : (
                        t('preview.skipped', { fields: formatList(skipped.map(fieldLabel)) })
                    )}
                </p>
            )}
            <div ref={stage} className="relative min-h-0 flex-1 overflow-hidden rounded-b-xl bg-canvas">
                {seo && !onPage && (
                    <section
                        aria-label={view === 'search' ? t('preview.showSearch') : t('preview.showShared')}
                        className="scrollbar-thin absolute inset-0 overflow-y-auto p-4"
                    >
                        <SEOPreviewPanel view={view} preview={seo.preview} failed={seo.failed} />
                    </section>
                )}
                {/* The page stays loaded while a search preview shows. */}
                <div hidden={!onPage} className="contents">
                    {failed ? (
                        <p role="alert" className="p-4 text-[13px] text-danger">
                            {t('preview.failed', { message: failed })}
                        </p>
                    ) : !link ? (
                        <p role="status" className="p-4 text-[13px] text-muted">
                            {t('preview.loading')}
                        </p>
                    ) : (
                        <>
                            <div dir="ltr" className={chosen ? 'h-full overflow-hidden' : 'h-full'}>
                                <iframe
                                    key={`${link.token}:${reloads}`}
                                    ref={frame}
                                    src={link.url}
                                    title={t('preview.frameTitle')}
                                    sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
                                    referrerPolicy="no-referrer"
                                    style={frameStyle}
                                    className="block border-0 bg-white"
                                />
                            </div>
                            {late && !ready && (
                                <Checklist
                                    url={`${pannier.path}/preview/v1.js`}
                                    onReload={() => setReloads((n) => n + 1)}
                                />
                            )}
                        </>
                    )}
                </div>
            </div>
        </aside>
    );
}

// Checklist shows what to check when the site has not answered.
function Checklist({ url, onReload }: { url: string; onReload: () => void }) {
    const script = new URL(url, window.location.href).href;
    return (
        <div
            role="status"
            className="absolute inset-x-3 bottom-3 rounded-lg bg-surface p-3 text-[13px] text-fg shadow-pop"
        >
            <p className="font-medium">{t('preview.checklistTitle')}</p>
            <ul className="mt-1.5 list-disc space-y-1 ps-5 text-muted">
                <li>{t('preview.check.script', { url: script })}</li>
                <li>{t('preview.check.framing')}</li>
                <li>{t('preview.check.token')}</li>
            </ul>
            <div className="mt-2">
                <Button tone="secondary" size="sm" onClick={onReload}>
                    {t('preview.reload')}
                </Button>
            </div>
        </div>
    );
}

function pathOf(url: string): string {
    try {
        const u = new URL(url, window.location.href);
        const p = u.searchParams.get('path');
        return p ?? u.pathname;
    } catch {
        return '';
    }
}
