import { usePage } from '@inertiajs/react';
import { CircleCheck, EyeOff, ImageOff, Info, Monitor, Smartphone, TriangleAlert, WandSparkles } from 'lucide-react';
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';

import { AIButton } from '@/components/AI';
import { FieldCard, fieldWidthClass, type FieldGroup } from '@/components/FieldCards';
import { useToast } from '@/components/Toasts';
import { SkeletonCircle, SkeletonText } from '@/components/ui';
import { modelLabel } from '@/lib/ai';
import { useDelayedFlag } from '@/lib/delayed';
import { formatNumber, t } from '@/lib/i18n';
import { useContentLocales } from '@/lib/locales';
import { KnownMedia, xsrfToken } from '@/lib/media';
import { keepDecorative } from '@/lib/decorative';
import { useRovingFocus } from '@/lib/roving';
import {
    breadcrumb,
    canvasMeasure,
    descriptionFont,
    descriptionLimit,
    fit,
    titleFont,
    titleLimit,
    type Fit,
} from '@/lib/snippet';
import type { CollectionMeta, FieldMeta, SEOCheck, SEOFallback, SEOPreview, SharedProps, Value } from '@/types';

// The "Search engines" card (ADR 0033): at the end of the main column, the
// search-result and shared-link previews, the checks, then the search
// engine fields, each empty one showing what it falls back to with "Use
// suggestion". What the card shows comes from the server, which runs the
// resolver that gives records their _seo on the unsaved form, so the
// editor sees what the site gets. The editor asks for it once
// (useSEOPreview) for the card, the details rail's "Search: n suggestions"
// line and the preview column's search views (note of 2026-12-10).

// The fields always open in the card, so their fallback shows under them.
const mainFields = ['seo_title', 'seo_description', 'seo_image'];

export function SearchEnginesCard({
    collection,
    fields,
    values,
    shows,
    render,
    onOpen,
    side,
    onChange,
    editable,
    onReveal,
    preview,
    failed,
    onVisible,
    isNew = false,
    ai,
}: {
    // Suggest with AI (ADR 0053, phase 2): a search title and description
    // from the record's title, main text and address. Absent without AI.
    ai?: { onSuggest: () => void; busy: boolean; model: string; disabled?: boolean };
    collection: CollectionMeta;
    // A record not saved yet: the search result and its checks wait for
    // the first save, rather than warning about a page with nothing in it.
    isNew?: boolean;
    fields: FieldMeta[];
    values: Record<string, Value>;
    // The server's answer (useSEOPreview), asked for while onVisible says
    // the card is on screen or something else shows it.
    preview: SEOPreview | null;
    failed: boolean;
    onVisible: (visible: boolean) => void;
    shows: (field: FieldMeta) => boolean;
    render: (field: FieldMeta) => ReactNode;
    onOpen?: (field: FieldMeta) => void;
    // One field per row, for the side-by-side compare.
    side?: boolean;
    // Sets a field's value, for "Use suggestion".
    onChange?: (name: string, value: Value) => void;
    // Whether the editor may change the field now.
    editable?: (field: FieldMeta) => boolean;
    // Opens a field, in its tab, and puts the cursor in it.
    onReveal?: (name: string) => void;
}) {
    const group: FieldGroup = { title: t('seo.card'), fields };
    const previewed = collection.seo?.preview ?? false;
    const box = useRef<HTMLDivElement>(null);
    const visible = useOnScreen(box);
    useEffect(() => onVisible(visible), [visible, onVisible]);
    // A card in a tab that closes is no longer on screen.
    useEffect(() => () => onVisible(false), [onVisible]);
    const toast = useToast();
    const content = useContentLanguage();
    const shownHere = (f: FieldMeta) => shows(f) || (previewed && mainFields.includes(f.name));
    const aiNoteId = useId();
    const aiBar = ai && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 pt-3 sm:px-5">
            <AIButton
                label={t('ai.seo.suggest')}
                ariaLabel={t('ai.seo.suggestLabel')}
                busyLabel={t('ai.seo.busy')}
                busy={ai.busy}
                disabled={ai.disabled}
                onClick={ai.onSuggest}
                describedById={aiNoteId}
            />
            <p id={aiNoteId} className="min-w-0 flex-1 basis-60 text-[12px] text-muted">
                {t('ai.seo.note', { model: modelLabel(ai.model) })}
            </p>
        </div>
    );

    // useSuggestion copies a fallback into its field, as an unsaved change
    // that can be undone from the toast, and puts the cursor there.
    function applySuggestion(field: FieldMeta, value: string) {
        const before = values[field.name] ?? null;
        onChange?.(field.name, value);
        toast(t('seo.suggestionUsed', { field: field.label }), 'success', {
            label: t('common.undo'),
            undo: true,
            onSelect: () => onChange?.(field.name, before),
        });
        onReveal?.(field.name);
    }

    const renderHere = (field: FieldMeta) => {
        const fallback = preview?.fallbacks?.[field.name];
        if (!fallback || hasValue(values[field.name])) {
            return render(field);
        }
        const canUse = fallback.suggest && !!onChange && (editable?.(field) ?? true);
        return (
            <div key={field.name} className={side ? 'min-w-0' : fieldWidthClass(field)}>
                {render(field)}
                <FallbackNote
                    field={field}
                    fallback={fallback}
                    media={preview?.media ?? {}}
                    content={field.kind === 'media' ? undefined : content}
                    onUse={canUse ? () => applySuggestion(field, fallback.value) : undefined}
                />
            </div>
        );
    };

    return (
        <KnownMedia.Provider value={preview?.media ?? {}}>
            {/* The card is watched as a whole: the previews and checks keep
                up while its fields lower down are edited. */}
            <div ref={box}>
                <FieldCard
                    id="seo-card"
                    group={group}
                    shows={shownHere}
                    render={renderHere}
                    onOpen={onOpen}
                    side={side}
                    lead={
                        previewed && isNew ? (
                            <p className="px-4 pt-3 pb-1 text-[13px] text-muted sm:px-5">{t('seo.afterSave')}</p>
                        ) : previewed ? (
                            <div>
                                {aiBar}
                                <Previews preview={preview} failed={failed} />
                                {preview && (
                                    <Checks
                                        checks={preview.checks ?? []}
                                        labelOf={(name) => collection.fields.find((f) => f.name === name)?.label}
                                        onGo={onReveal}
                                    />
                                )}
                            </div>
                        ) : (
                            aiBar || undefined
                        )
                    }
                />
            </div>
        </KnownMedia.Provider>
    );
}

function hasValue(v: Value | undefined): boolean {
    return v !== null && v !== undefined && v !== '' && !(Array.isArray(v) && v.length === 0);
}

// useSEOPreview asks the server half a second after the last change, while
// enabled (the card is on screen, the details rail or the preview column
// shows them), for the record's preview, fallbacks and checks with the
// unsaved values. One answer serves them all.
export function useSEOPreview(
    collection: string,
    recordId: string | null,
    values: Record<string, Value>,
    enabled: boolean,
): { preview: SEOPreview | null; failed: boolean } {
    const { pannier } = usePage<SharedProps>().props;
    const [preview, setPreview] = useState<SEOPreview | null>(null);
    const [failed, setFailed] = useState(false);
    // The locale the editor writes: the address's ?locale=, else the
    // default, which the server picks.
    const locale = new URLSearchParams(window.location.search).get('locale') ?? '';
    // A decorative rich text image's alt "" would arrive as null.
    const body = JSON.stringify({ id: recordId ?? '', locale, values: keepDecorative(values) });
    useEffect(() => {
        if (!enabled) {
            return;
        }
        const controller = new AbortController();
        const timer = window.setTimeout(() => {
            fetch(`${pannier.path}/collections/${collection}/seo`, {
                method: 'POST',
                body,
                signal: controller.signal,
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-XSRF-TOKEN': xsrfToken(),
                },
            })
                .then(async (response) => {
                    if (!response.ok) {
                        throw new Error(String(response.status));
                    }
                    setPreview((await response.json()) as SEOPreview);
                    setFailed(false);
                })
                .catch(() => {
                    if (!controller.signal.aborted) {
                        setFailed(true);
                    }
                });
        }, 500);
        return () => {
            window.clearTimeout(timer);
            controller.abort();
        };
    }, [body, enabled, collection, pannier.path]);
    return { preview, failed };
}

// useContentLanguage is the language of the content the previews show
// (ADR 0036): the locale on view, else the site's content language.
function useContentLanguage(): { lang: string; dir: 'ltr' | 'rtl' } {
    const { pannier } = usePage<SharedProps>().props;
    const locales = useContentLocales();
    const lang = locales.on ? locales.current : (pannier.content?.code ?? '');
    const dir =
        locales.locales.find((l) => l.code === lang)?.dir ??
        (lang === pannier.content?.code ? pannier.content.dir : 'ltr');
    return { lang, dir };
}

export type SEOView = 'search' | 'social';
type View = SEOView;
type Device = 'desktop' | 'mobile';

// Previews switches between the search result and the shared link.
function Previews({ preview, failed }: { preview: SEOPreview | null; failed: boolean }) {
    const [view, setView] = useState<View>('search');
    const [device, setDevice] = useState<Device>('desktop');
    const roving = useRovingFocus<HTMLDivElement>({ activate: true });
    const views: { id: View; label: string }[] = [
        { id: 'search', label: t('seo.preview') },
        { id: 'social', label: t('seo.shared') },
    ];
    return (
        <div className="space-y-3 px-4 pt-3 pb-1 sm:px-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div
                    ref={roving.ref}
                    role="tablist"
                    aria-label={t('seo.previews')}
                    onKeyDown={roving.onKeyDown}
                    onFocus={roving.onFocus}
                    className="flex items-center gap-1"
                >
                    {views.map((v) => {
                        const selected = v.id === view;
                        return (
                            <button
                                key={v.id}
                                type="button"
                                role="tab"
                                id={`seo-tab-${v.id}`}
                                aria-selected={selected}
                                aria-controls={`seo-panel-${v.id}`}
                                onClick={() => setView(v.id)}
                                className={`inline-flex min-h-7 items-center rounded-md px-2 py-1 text-[13px] font-medium transition-colors ${
                                    selected
                                        ? 'relative text-fg after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:rounded-full after:bg-current'
                                        : 'text-muted hover:bg-hover hover:text-fg'
                                }`}
                            >
                                {v.label}
                            </button>
                        );
                    })}
                </div>
                {view === 'search' && <DeviceChoice device={device} onSelect={setDevice} />}
            </div>
            <div id="seo-panel-search" role="tabpanel" aria-labelledby="seo-tab-search" hidden={view !== 'search'}>
                <SearchPreview preview={preview} failed={failed} device={device} />
            </div>
            <div id="seo-panel-social" role="tabpanel" aria-labelledby="seo-tab-social" hidden={view !== 'social'}>
                <SharedLinkPreview preview={preview} failed={failed} />
            </div>
        </div>
    );
}

// SEOPreviewPanel is one of the two previews on its own, for the live
// preview column (ADR 0032): the same components and the same answer as
// the card, the search result with its width choice.
export function SEOPreviewPanel({
    view,
    preview,
    failed,
}: {
    view: SEOView;
    preview: SEOPreview | null;
    failed: boolean;
}) {
    const [device, setDevice] = useState<Device>('desktop');
    return view === 'search' ? (
        <div className="space-y-3">
            <div className="flex justify-end">
                <DeviceChoice device={device} onSelect={setDevice} />
            </div>
            <SearchPreview preview={preview} failed={failed} device={device} />
        </div>
    ) : (
        <SharedLinkPreview preview={preview} failed={failed} />
    );
}

function DeviceChoice({ device, onSelect }: { device: Device; onSelect: (device: Device) => void }) {
    return (
        <div
            role="group"
            aria-label={t('seo.width')}
            className="inline-flex rounded-md bg-raised p-0.5 ring-1 ring-line"
        >
            <DeviceButton device="desktop" current={device} onSelect={onSelect} />
            <DeviceButton device="mobile" current={device} onSelect={onSelect} />
        </div>
    );
}

// SearchPreview lays a record out as a search result: the site's name, its
// address as a trail, the title link and two lines of description, at a
// desktop or a phone's width, with how much of the title and description
// fit. It is drawn in Pannier's own type, not as any search engine's page.
export function SearchPreview({
    preview,
    failed,
    device,
}: {
    preview: SEOPreview | null;
    failed: boolean;
    device: Device;
}) {
    const content = useContentLanguage();
    const measureTitle = useMemo(() => canvasMeasure(titleFont), []);
    const measureDescription = useMemo(() => canvasMeasure(descriptionFont), []);
    const seo = preview?.seo;
    const title = fit(seo?.title ?? '', titleLimit, measureTitle);
    const description = fit(seo?.description ?? '', descriptionLimit, measureDescription);
    // A site that is not indexed (outside production, or Site.Index)
    // hides every page; say that rather than that this page is hidden.
    const siteHidden = preview?.indexed === false;
    const hidden = !siteHidden && (seo?.robots.includes('noindex') ?? false);
    // The first preview is on its way: a skeleton of the result shows after
    // a moment. Until then it takes its room unseen, so nothing moves.
    const waiting = !seo && !failed;
    const skeleton = useDelayedFlag(waiting);

    return (
        <div className="space-y-3">
            {/* Not a live region: it redraws as the title and description
                are typed, and reading the whole result each time would talk
                over the typing. It is read when the reader gets to it. */}
            <div
                aria-busy={waiting || skeleton || undefined}
                className={`rounded-lg bg-raised p-4 ring-1 ring-line ${device === 'mobile' ? 'max-w-[22.5rem]' : ''}`}
            >
                {!seo || !preview || skeleton ? (
                    failed ? (
                        <p className="text-[13px] text-muted">{t('seo.failed')}</p>
                    ) : (
                        <>
                            <p className="sr-only">{t('seo.loading')}</p>
                            <ResultSkeleton shown={skeleton} />
                        </>
                    )
                ) : (
                    <>
                        <div className="flex min-w-0 items-center gap-2.5">
                            <span
                                aria-hidden
                                className="grid size-7 shrink-0 place-items-center rounded-full bg-surface text-[12px] font-semibold text-muted ring-1 ring-line"
                            >
                                {initial(seo.og.site_name ?? hostOf(preview.url))}
                            </span>
                            <div className="min-w-0 leading-tight">
                                <p className="truncate text-[13px] text-fg">
                                    {seo.og.site_name || hostOf(preview.url) || t('seo.noSiteName')}
                                </p>
                                <p className="truncate text-[12px] text-muted">
                                    {preview.url ? breadcrumb(preview.url) : t('seo.noAddress')}
                                </p>
                            </div>
                        </div>
                        <p
                            lang={content.lang}
                            dir={content.dir}
                            className="mt-2 text-[18px] leading-snug break-words text-accent-text"
                        >
                            <Cut fit={title} />
                        </p>
                        {seo.description ? (
                            <p
                                lang={content.lang}
                                dir={content.dir}
                                className="mt-1 text-[13px] leading-normal break-words text-muted"
                            >
                                <Cut fit={description} />
                            </p>
                        ) : (
                            <p className="mt-1 text-[13px] text-subtle italic">{t('seo.noDescription')}</p>
                        )}
                        {(hidden || siteHidden) && (
                            <p className="mt-2.5 flex items-center gap-1.5 text-[12px] text-warning">
                                <EyeOff className="size-3.5" aria-hidden />
                                {siteHidden ? t('seo.notIndexed') : t('seo.hidden')}
                            </p>
                        )}
                    </>
                )}
            </div>
            {(!seo || skeleton) && !failed && (
                <SkeletonText className={`text-[12px] ${skeleton ? '' : 'invisible'}`} width="16rem" />
            )}
            {seo && !skeleton && (
                // Label and count in two columns, so in a narrow card a count
                // that wraps stays beside its label instead of under it.
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1 text-[12px] text-muted">
                    <Counter label={t('seo.titleLength')} fit={title} limit={titleLimit} />
                    <Counter label={t('seo.descriptionLength')} fit={description} limit={descriptionLimit} />
                </dl>
            )}
        </div>
    );
}

// SharedLinkPreview lays a record out as a link shared on a social network
// or in a chat: the share image at 1.91:1, cropped round its focal point
// by the server's share variant, the host, the title and the description
// a shared link uses. It is a generic card, not any network's.
function SharedLinkPreview({ preview, failed }: { preview: SEOPreview | null; failed: boolean }) {
    const content = useContentLanguage();
    const seo = preview?.seo;
    if (!seo || !preview) {
        return failed ? (
            <p className="rounded-lg bg-raised p-4 text-[13px] text-muted ring-1 ring-line">{t('seo.failed')}</p>
        ) : (
            <div aria-busy className="max-w-[32rem] overflow-hidden rounded-lg bg-raised ring-1 ring-line">
                <p className="sr-only">{t('seo.loading')}</p>
                <div className="aspect-[1.91/1] w-full bg-hover" aria-hidden />
                <div className="space-y-1 p-3" aria-hidden>
                    <SkeletonText className="text-[12px]" width="6rem" />
                    <SkeletonText className="text-[15px]" width="70%" />
                </div>
            </div>
        );
    }
    const image = seo.image;
    const title = seo.og.title || seo.title;
    const description = seo.og.description ?? '';
    return (
        <div className="max-w-[32rem] overflow-hidden rounded-lg bg-raised ring-1 ring-line">
            {image ? (
                <img
                    src={image.url}
                    alt={image.alt}
                    width={image.width}
                    height={image.height}
                    className="aspect-[1.91/1] w-full bg-hover object-cover"
                />
            ) : (
                <div className="grid aspect-[1.91/1] w-full place-items-center bg-hover text-subtle">
                    <span className="flex items-center gap-1.5 text-[12px]">
                        <ImageOff className="size-4" aria-hidden />
                        {t('seo.noShareImage')}
                    </span>
                </div>
            )}
            <div className="space-y-0.5 border-t border-line p-3">
                <p className="truncate text-[12px] text-muted uppercase">
                    {hostOf(preview.url) || seo.og.site_name || t('seo.noSiteName')}
                </p>
                <p
                    lang={content.lang}
                    dir={content.dir}
                    className="line-clamp-2 text-[15px] leading-snug font-semibold break-words text-fg"
                >
                    {title}
                </p>
                {description && (
                    <p
                        lang={content.lang}
                        dir={content.dir}
                        className="line-clamp-2 text-[13px] leading-normal break-words text-muted"
                    >
                        {description}
                    </p>
                )}
            </div>
        </div>
    );
}

// Checks lists what the server suggests for the page (ADR 0033), each
// with what to do and, for a field, a button that opens it. None blocks a
// save or a publish, and there is no score.
function Checks({
    checks,
    labelOf,
    onGo,
}: {
    checks: SEOCheck[];
    labelOf: (name: string) => string | undefined;
    onGo?: (name: string) => void;
}) {
    return (
        // The details rail's "Search: n suggestions" brings the cursor here.
        <section
            id="seo-checks"
            tabIndex={-1}
            aria-labelledby="seo-checks-title"
            className="scroll-mt-4 space-y-2 px-4 pt-3 pb-1 outline-none sm:px-5"
        >
            <h3 id="seo-checks-title" className="text-[13px] font-medium text-muted">
                {t('seo.checks', { count: checks.length, n: formatNumber(checks.length) })}
            </h3>
            {checks.length === 0 ? (
                <p className="flex items-center gap-1.5 text-[13px] text-muted">
                    <CircleCheck className="size-4 shrink-0 text-success" aria-hidden />
                    {t('seo.checksNone')}
                </p>
            ) : (
                <ul className="space-y-1.5">
                    {checks.map((check, i) => {
                        const label = check.field ? labelOf(check.field) : undefined;
                        const warning = check.level === 'warning';
                        const Icon = warning ? TriangleAlert : Info;
                        return (
                            <li
                                key={`${check.name}-${i}`}
                                className="flex items-start gap-2 text-[13px] leading-normal"
                            >
                                <Icon
                                    className={`mt-0.5 size-4 shrink-0 ${warning ? 'text-warning' : 'text-muted'}`}
                                    aria-label={warning ? t('seo.checkWarning') : t('seo.checkInfo')}
                                    role="img"
                                />
                                <p className="min-w-0 flex-1 text-fg">
                                    {check.message}
                                    {label && onGo && (
                                        <>
                                            {' '}
                                            <button
                                                type="button"
                                                onClick={() => onGo(check.field)}
                                                className="rounded font-medium text-accent-text underline-offset-2 hover:underline"
                                            >
                                                {t('seo.goToField', { field: label })}
                                            </button>
                                        </>
                                    )}
                                </p>
                            </li>
                        );
                    })}
                </ul>
            )}
        </section>
    );
}

// FallbackNote says under an empty field what the page uses instead, and
// offers to copy it into the field.
function FallbackNote({
    field,
    fallback,
    media,
    content,
    onUse,
}: {
    field: FieldMeta;
    fallback: SEOFallback;
    media: Record<string, { filename: string }>;
    content?: { lang: string; dir: 'ltr' | 'rtl' };
    onUse?: () => void;
}) {
    const from =
        fallback.from === 'generator'
            ? t('seo.fromSite')
            : fallback.from === 'site'
              ? t('seo.fromSiteImage')
              : t('seo.fromField', { field: fallback.field ?? '' });
    const shown = field.kind === 'media' ? (media[fallback.value]?.filename ?? '') : fallback.value;
    return (
        <div className="mt-1.5 flex flex-wrap items-baseline gap-x-2 gap-y-1 text-[12px] leading-normal">
            <p className="min-w-0 text-subtle">
                {from}
                {shown && (
                    <>
                        {': '}
                        <span lang={content?.lang} dir={content?.dir} className="break-words text-muted">
                            {shown}
                        </span>
                    </>
                )}
            </p>
            {onUse && (
                <button
                    type="button"
                    onClick={onUse}
                    aria-label={t('seo.useSuggestionFor', { field: field.label })}
                    className="inline-flex items-center gap-1 rounded font-medium text-accent-text underline-offset-2 hover:underline"
                >
                    <WandSparkles className="size-3.5" aria-hidden />
                    {t('seo.useSuggestion')}
                </button>
            )}
        </div>
    );
}

// ResultSkeleton has the shape of the result below: the site's mark, its
// name and address, the title and two lines of description. Before it is
// shown it keeps the room, unseen.
function ResultSkeleton({ shown }: { shown: boolean }) {
    return (
        <div className={shown ? '' : 'invisible'}>
            <div className="flex min-w-0 items-center gap-2.5">
                <SkeletonCircle size={28} />
                <div className="min-w-0 flex-1 leading-tight">
                    <SkeletonText className="text-[13px]" width="8rem" />
                    <SkeletonText className="text-[12px]" width="14rem" />
                </div>
            </div>
            <SkeletonText className="mt-2 text-[18px] leading-snug" width="75%" />
            <SkeletonText className="mt-1 text-[13px] leading-normal" lines={2} last="55%" />
        </div>
    );
}

// Cut shows the part of a text that fits, and the rest faded, the way it
// would be cut.
function Cut({ fit }: { fit: Fit }) {
    return (
        <>
            {fit.shown}
            {fit.rest && (
                <span className="opacity-40" title={t('seo.cut')}>
                    {fit.rest}
                </span>
            )}
        </>
    );
}

// Counter says how long a text is, in characters and in pixels against
// about how many fit. It is guidance: a longer text is shown cut, never
// refused.
function Counter({ label, fit, limit }: { label: string; fit: Fit; limit: number }) {
    const over = fit.rest !== '';
    return (
        <div className="contents">
            <dt>{label}</dt>
            <dd className={over ? 'text-warning' : ''}>
                {t('seo.length', {
                    count: fit.chars,
                    chars: formatNumber(fit.chars),
                    pixels: formatNumber(Math.round(fit.width)),
                    limit: formatNumber(limit),
                })}
            </dd>
        </div>
    );
}

function DeviceButton({
    device,
    current,
    onSelect,
}: {
    device: Device;
    current: Device;
    onSelect: (device: Device) => void;
}) {
    const Icon = device === 'desktop' ? Monitor : Smartphone;
    const label = device === 'desktop' ? t('seo.desktop') : t('seo.mobile');
    const on = device === current;
    return (
        <button
            type="button"
            aria-pressed={on}
            onClick={() => onSelect(device)}
            className={`inline-flex items-center gap-1.5 rounded px-2.5 py-1 text-[12px] transition-colors ${
                on ? 'bg-surface font-medium text-fg shadow-xs ring-1 ring-line-field' : 'text-muted hover:text-fg'
            }`}
        >
            <Icon className="size-3.5" aria-hidden />
            {label}
        </button>
    );
}

// useOnScreen reports whether the element is in view, so the preview asks
// the server only while someone can see it.
function useOnScreen(ref: React.RefObject<HTMLElement | null>): boolean {
    const [visible, setVisible] = useState(false);
    useEffect(() => {
        const el = ref.current;
        if (!el || typeof IntersectionObserver === 'undefined') {
            setVisible(true);
            return;
        }
        const observer = new IntersectionObserver((entries) => setVisible(entries.some((e) => e.isIntersecting)));
        observer.observe(el);
        return () => observer.disconnect();
    }, [ref]);
    return visible;
}

function hostOf(url: string | null): string {
    if (!url) {
        return '';
    }
    try {
        return new URL(url).host;
    } catch {
        return '';
    }
}

// initial is the first letter of the site's name, for its mark.
function initial(name: string): string {
    return Array.from(name.trim())[0]?.toUpperCase() ?? '';
}
