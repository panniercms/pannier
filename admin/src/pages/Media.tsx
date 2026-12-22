import { Head, Link, router, useForm, usePage } from '@inertiajs/react';
import {
    ArrowDown,
    ArrowUp,
    ChevronLeft,
    ChevronRight,
    Copy,
    ExternalLink,
    FolderInput,
    FolderOpen,
    FolderPlus,
    Folders,
    Images,
    MoreHorizontal,
    Pencil,
    LayoutGrid,
    List,
    LockKeyhole,
    Search,
    Trash2,
    X,
} from 'lucide-react';
import {
    useEffect,
    useRef,
    useState,
    type DragEvent,
    type FormEvent,
    type KeyboardEvent as ReactKeyboardEvent,
    type MouseEvent,
} from 'react';

import { CropPreviews, FocalPointEditor } from '@/components/FocalPoint';
import { LocaleSwitcher, SharedMark } from '@/components/Locales';
import { DropZone, MediaThumb, UploadButton, mediaSummary, useUploader } from '@/components/Media';
import {
    DeleteFolderDialog,
    FolderNameDialog,
    FolderTree,
    MoveFileDialog,
    MoveFilesDialog,
    MoveFolderDialog,
    TOP,
    dropClass,
    endDrag,
    folderHeight,
    folderPath,
    libraryTotal,
    startDrag,
    subtreeOf,
    useDropTarget,
    type FolderDrop,
    type MediaDrag,
} from '@/components/MediaFolders';
import Studio from '@/components/Studio';
import { AIButton, AIMark, altTextNote, useAI, useAltFill, useAltText } from '@/components/AI';
import { useToast } from '@/components/Toasts';
import {
    Avatar,
    Badge,
    Button,
    ConfirmDialog,
    Dialog,
    EmptyState,
    Field,
    IconButton,
    Menu,
    Page,
    Tile,
    cardClass,
    compactSelectClass,
    describedBy,
    inputClass,
    searchInputClass,
} from '@/components/ui';
import { changeLabeler } from '@/lib/changes';
import { useDelayedFlag, useReloading } from '@/lib/delayed';
import { historyActor } from '@/lib/jobs';
import { inlineArrow, isRtl } from '@/lib/direction';
import { display, formatDate, opVerb, timeAgo } from '@/lib/format';
import { aiNote, isSuggested, noSuggestions } from '@/lib/ai';
import { formatList, formatNumber, t } from '@/lib/i18n';
import { isTyping, modKey, useHotkey } from '@/lib/keys';
import { formatBytes, leavesFile, thumbnailURL, typeFilters, typeLabel } from '@/lib/media';
import { announce } from '@/lib/navigation';
import { currentLocale, useContentLocales, type ContentLocales } from '@/lib/locales';
import { usePaths } from '@/lib/paths';
import { useRovingFocus } from '@/lib/roving';
import type {
    CropPreset,
    Decisions,
    DocumentLocale,
    FocalPoint,
    HistoryEntry,
    MediaFolder,
    MediaFolderRef,
    MediaFolders,
    MediaItem,
    MediaLimits,
    Page as Paged,
    SharedProps,
    UsedBy,
} from '@/types';

interface Uploader {
    kind: string;
    name: string;
}

interface Library {
    page: Paged<MediaItem>;
    search: string;
    type: string;
    // The order, as a key of store.MediaSorts with "-" for descending, or
    // empty for newest first.
    sort: string;
    // How many records use each file, by ID; a file no record uses is
    // missing.
    uses?: Record<string, number>;
    // Who uploaded each file, by ID, when the user may see it.
    uploaders?: Record<string, Uploader>;
    // The folder on view, or null at the top level (ADR 0044).
    folder?: (MediaFolderRef & { parent: string | null }) | null;
    // The files may come from more than one folder: a search or a filter
    // covers the folders inside, so each file says where it is.
    deep?: boolean;
    // A search inside a folder that covers the whole library.
    all?: boolean;
}

// MediaTexts are a file's alt text and caption in every content locale,
// null where a locale has none of its own (ADR 0055, section 6).
interface MediaTexts {
    alt: Record<string, string | null>;
    caption: Record<string, string | null>;
}

// MediaFallback is, for each text the locale on view lacks, the value the
// site shows instead and the locale it comes from.
type MediaFallback = Partial<Record<keyof MediaTexts, { locale: string; value: string }>>;

interface Selected {
    item: MediaItem;
    history: HistoryEntry[];
    usedBy?: UsedBy;
    // With more than one content locale.
    texts?: MediaTexts;
    fallback?: MediaFallback;
}

// textsDoc describes a file's languages as the editor's switcher shows a
// record's: a language other than the default with no alt text or caption
// of its own is missing.
function textsDoc(texts: MediaTexts, locales: ContentLocales): DocumentLocale {
    const doc: DocumentLocale = { current: locales.current, values: {}, locales: {} };
    const any = locales.locales.some((l) => texts.alt[l.code] || texts.caption[l.code]);
    for (const l of locales.locales) {
        const own = !!texts.alt[l.code] || !!texts.caption[l.code];
        doc.locales[l.code] = { missing: any && !l.default && !own, outdated: [], canEdit: true, reason: '' };
    }
    return doc;
}

interface Props {
    library: Library;
    folders: MediaFolders;
    selected: Selected | null;
    can: Decisions;
    limits: MediaLimits;
    // The image presets that crop, for the focal point previews.
    crops: CropPreset[];
}

type View = 'grid' | 'list';

// The library's view is remembered per browser.
const viewKey = 'pannier.media.view';

function savedView(): View {
    try {
        return window.localStorage.getItem(viewKey) === 'list' ? 'list' : 'grid';
    } catch {
        return 'grid';
    }
}

function saveView(view: View) {
    try {
        window.localStorage.setItem(viewKey, view);
    } catch {
        // A browser that keeps nothing shows the grid next time.
    }
}

interface ListState {
    folder?: string;
    search?: string;
    type?: string;
    sort?: string;
    offset?: number;
    all?: boolean;
}

// libraryQuery keeps the library's folder, search, filter, order and page
// on every link.
function libraryQuery({ folder = '', search = '', type = '', sort = '', offset = 0, all = false }: ListState): string {
    const q = new URLSearchParams();
    if (folder) {
        q.set('folder', folder);
    }
    if (search.trim()) {
        q.set('search', search.trim());
    }
    if (type) {
        q.set('type', type);
    }
    if (sort) {
        q.set('sort', sort);
    }
    if (offset > 0) {
        q.set('offset', String(offset));
    }
    if (all && folder && search.trim()) {
        q.set('all', '1');
    }
    // The content locale the alt text and captions are in (ADR 0055).
    const locale = currentLocale();
    if (locale) {
        q.set('locale', locale);
    }
    const s = q.toString();
    return s ? `?${s}` : '';
}

// sortOptions are the grid's orders; the list sorts by its column headers.
function sortOptions() {
    return [
        { value: '', label: t('media.sort.newest') },
        { value: '_created_at', label: t('media.sort.oldest') },
        { value: 'filename', label: t('media.sort.nameAZ') },
        { value: '-filename', label: t('media.sort.nameZA') },
        { value: '-size', label: t('media.sort.largest') },
        { value: 'size', label: t('media.sort.smallest') },
    ];
}

// Media is the media library: every uploaded file as a grid or a table.
// Opening a file shows its details, alt text, uses and history in a dialog,
// at an address of its own.
export default function Media({ library, folders, selected, can, limits, crops }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const toast = useToast();
    const { page } = library;
    const sort = library.sort ?? '';
    const folderId = library.folder?.id ?? TOP;
    const all = !!library.all;
    const state: ListState = { folder: folderId, search: library.search, type: library.type, sort, all };
    // Links keep the folder, search, filter, order and page, so closing a
    // file returns to where it was opened.
    const query = libraryQuery({ ...state, offset: page.offset });
    const activeId = selected?.item.id;
    const folderList = folders?.list ?? [];
    const currentFolder = folderList.find((f) => f.id === folderId);

    // "Search the whole library" shows its new state at once, before the
    // files arrive.
    const [wide, setWide] = useState(all);
    useEffect(() => setWide(all), [all]);

    // Folders: the drawer under 1024 px, and the dialog that is open.
    const [drawer, setDrawer] = useState(false);
    const [folderDialog, setFolderDialog] = useState<null | 'new' | 'rename' | 'move' | 'delete'>(null);

    // The folder asked for, until its files arrive. A search typed in the
    // meantime searches that folder, not the one still on view.
    const opening = useRef<string | null>(null);
    useEffect(() => {
        opening.current = null;
    }, [folderId]);
    const searchTimer = useRef<number | undefined>(undefined);

    function openFolder(id: string) {
        setDrawer(false);
        if (id === folderId && !selected && opening.current === null) {
            return;
        }
        // A search still waiting goes with the folder rather than after it.
        window.clearTimeout(searchTimer.current);
        opening.current = id;
        router.get(
            paths.media + libraryQuery({ ...state, search, folder: id, all: false }),
            {},
            { preserveState: true, only: ['library', 'folders', 'selected'] },
        );
    }
    const folderHref = (id: string) => paths.media + libraryQuery({ ...state, folder: id, all: false });

    const [view, setView] = useState<View>(savedView);
    function changeView(next: View) {
        setView(next);
        saveView(next);
    }

    // The search box updates the list as you type. It searches the folder
    // last asked for, and the filter and order as they are when it fires.
    const [search, setSearch] = useState(library.search);
    const latest = useRef(state);
    latest.current = state;
    const first = useRef(true);
    useEffect(() => {
        if (first.current) {
            first.current = false;
            return;
        }
        searchTimer.current = window.setTimeout(() => {
            const folder = opening.current;
            const now = latest.current;
            router.get(
                (folder === null ? window.location.pathname : paths.media) +
                    libraryQuery({ ...now, search, ...(folder === null ? {} : { folder, all: false }) }),
                {},
                { preserveState: true, preserveScroll: true, replace: true, only: ['library'] },
            );
        }, 250);
        return () => window.clearTimeout(searchTimer.current);
    }, [search]);

    function sortBy(next: string) {
        router.get(
            paths.media + libraryQuery({ ...state, search, sort: next }),
            {},
            { preserveState: true, preserveScroll: true, replace: true, only: ['library'] },
        );
    }

    // Uploads go into the folder on view.
    const { upload, pending } = useUploader(
        (item) => {
            toast(t('media.uploaded', { filename: item.filename }));
            router.visit(`${paths.media}/${item.id}${libraryQuery(state)}`, {
                preserveState: true,
                preserveScroll: true,
            });
        },
        { folder: folderId || undefined },
    );

    // A search, a filter or another page keeps the files on view, dimmed,
    // until the new ones arrive.
    const reloading = useReloading('library');
    const stale = useDelayedFlag(reloading);

    // After a search, a change of file type or of order, say how many files
    // match; focus stays where it is (WCAG 4.1.3).
    const listQuery = libraryQuery(state);
    const lastQuery = useRef(listQuery);
    useEffect(() => {
        if (lastQuery.current === listQuery) {
            return;
        }
        lastQuery.current = listQuery;
        announce(page.total === 0 ? t('media.noMatchTitle') : t('media.resultCount', { count: page.total }));
    }, [listQuery, page.total]);

    // Closing the dialog puts focus back on the file it showed, when that
    // file is on this page (the dialog may have been opened by its address).
    const lastActive = useRef(activeId);
    useEffect(() => {
        const was = lastActive.current;
        lastActive.current = activeId;
        if (was && !activeId) {
            document.querySelector<HTMLElement>(`[data-media-id="${CSS.escape(was)}"]`)?.focus();
        }
    }, [activeId]);

    const from = page.total === 0 ? 0 : page.offset + 1;
    const to = page.offset + page.data.length;
    const itemHref = (id: string) => `${paths.media}/${id}${query}`;

    // Selection (ADR 0044, phase 2): files on this page, for moving many at
    // once. Only someone who may move files selects them.
    const canMove = can.update.allowed;
    const pageIds = page.data.map((i) => i.id);
    const [selection, setSelection] = useState<Set<string>>(() => new Set());
    const anchor = useRef<string | null>(null);
    const [moving, setMoving] = useState(false);
    const bulkBar = useRovingFocus<HTMLDivElement>();
    const count = selection.size;
    // Files that leave the page (moved, another folder, another page) leave
    // the selection.
    const pageKey = pageIds.join(',');
    useEffect(() => {
        setSelection((sel) => {
            const next = new Set([...sel].filter((id) => pageIds.includes(id)));
            return next.size === sel.size ? sel : next;
        });
    }, [pageKey]);

    // choose changes the selection on the user's request and says how many
    // files are selected (WCAG 4.1.3).
    function choose(next: Set<string>) {
        setSelection(next);
        announce(next.size === 0 ? t('media.selection.none') : t('media.selection.count', { count: next.size }));
    }
    // toggle selects or unselects a file; with Shift, every file between it
    // and the one toggled last too.
    function toggle(id: string, range: boolean) {
        const on = !selection.has(id);
        let ids = [id];
        const from = anchor.current ? pageIds.indexOf(anchor.current) : -1;
        if (range && from >= 0) {
            const to = pageIds.indexOf(id);
            ids = pageIds.slice(Math.min(from, to), Math.max(from, to) + 1);
        }
        const next = new Set(selection);
        for (const x of ids) {
            if (on) {
                next.add(x);
            } else {
                next.delete(x);
            }
        }
        anchor.current = id;
        choose(next);
    }
    function selectPage() {
        choose(new Set(pageIds));
    }
    // When the selection bar goes, focus would fall to the page: it goes to
    // the first checkbox instead (WCAG 2.4.3).
    function focusLibrary() {
        requestAnimationFrame(() => {
            const active = document.activeElement;
            if (active && active !== document.body && !bulkBar.ref.current?.contains(active)) {
                return;
            }
            (
                document.querySelector<HTMLElement>('[data-select-all]') ??
                document.querySelector<HTMLElement>('[data-select]') ??
                document.querySelector<HTMLElement>('main h1')
            )?.focus();
        });
    }
    function clearSelection() {
        choose(new Set());
        focusLibrary();
    }

    // Dragging a file drags the selection when the file is in it, or the
    // file alone.
    function dragItem(e: DragEvent, id: string) {
        const ids = selection.has(id) ? pageIds.filter((x) => selection.has(x)) : [id];
        const from = [...new Set(page.data.filter((i) => ids.includes(i.id)).map((i) => i.folder?.id ?? TOP))];
        startDrag(
            e,
            { kind: 'files', ids, from },
            ids.length > 1 ? t('media.selection.dragCount', { count: ids.length }) : undefined,
        );
    }

    // A folder takes files that are not all in it already, and a folder that
    // is not its parent, itself or inside it, and fits under the depth limit.
    const drop: FolderDrop | undefined = canMove
        ? {
              accepts(drag: MediaDrag, target: string) {
                  if (drag.kind === 'files') {
                      return drag.from.some((f) => f !== target);
                  }
                  const f = drag.folder;
                  if ((f.parent ?? TOP) === target || subtreeOf(folderList, f.id).has(target)) {
                      return false;
                  }
                  const depth = target === TOP ? 0 : (folderList.find((x) => x.id === target)?.path.length ?? 0);
                  return depth + folderHeight(folderList, f) <= folders.maxDepth;
              },
              onDrop(drag: MediaDrag, target: string) {
                  const options = {
                      preserveScroll: true,
                      preserveState: true,
                      // A drop has no form: its refusal is a message.
                      onError: (errs: Record<string, string>) => {
                          const message = Object.values(errs)[0];
                          if (message) {
                              toast(message, 'error');
                          }
                      },
                  };
                  if (drag.kind === 'files') {
                      router.post(
                          `${paths.media}/move${query}`,
                          { ids: drag.ids, folder: target || null },
                          {
                              ...options,
                              onSuccess: () =>
                                  setSelection((sel) => new Set([...sel].filter((id) => !drag.ids.includes(id)))),
                          },
                      );
                  } else {
                      router.patch(`${paths.mediaFolders}/${drag.folder.id}`, { parent: target || null }, options);
                  }
              },
          }
        : undefined;

    return (
        <Page
            width="wide"
            fill
            title={t('nav.media')}
            count={
                // The library's total always; inside a folder, its own beside it.
                folders
                    ? library.folder && !library.search && !library.type
                        ? `${formatNumber(libraryTotal(folders))} · ${t('media.countInFolder', {
                              count: formatNumber(page.total),
                              folder: library.folder.name,
                          })}`
                        : formatNumber(library.search || library.type ? page.total : libraryTotal(folders))
                    : page.total
            }
            actions={
                can.create.allowed && (
                    <UploadButton
                        onFiles={(files) => void upload(files)}
                        accept={limits.types.join(',')}
                        pending={pending}
                        tone="primary"
                    />
                )
            }
        >
            <Head
                title={t('app.pageTitle', {
                    title: selected ? selected.item.filename : (library.folder?.name ?? t('nav.media')),
                    site: pannier.name,
                })}
            />
            <DropZone
                onFiles={(files) => void upload(files)}
                disabled={!can.create.allowed}
                className={`${cardClass} flex max-h-full min-h-0 min-w-0 flex-1`}
            >
                <nav
                    aria-label={t('media.folders.label')}
                    className="scrollbar-thin hidden w-60 shrink-0 flex-col overflow-y-auto border-e border-line py-2 lg:flex"
                >
                    <h2 className="px-4 pt-1 pb-1.5 text-[12px] font-semibold tracking-wide text-subtle uppercase">
                        {t('media.folders.label')}
                    </h2>
                    <FolderTree
                        folders={folders}
                        current={folderId}
                        onOpen={openFolder}
                        hrefFor={folderHref}
                        drop={drop}
                    />
                </nav>
                <section
                    aria-label={t('media.library')}
                    className="flex min-h-0 min-w-0 flex-1 flex-col"
                    onKeyDown={(e) => {
                        if (e.key === 'Escape' && count > 0 && !isTyping(e.target)) {
                            e.preventDefault();
                            clearSelection();
                        }
                    }}
                >
                    <FolderBar
                        folder={library.folder ?? null}
                        current={currentFolder}
                        list={folderList}
                        can={can}
                        hrefFor={folderHref}
                        onOpen={openFolder}
                        onDrawer={() => setDrawer(true)}
                        onAction={setFolderDialog}
                        drop={drop}
                    />
                    {/* Two rows: what to find (search, then how to order and show
                        it), and which files (the type, and how wide to look). */}
                    <div className="shrink-0 space-y-2 px-3 py-2.5">
                        <div className="flex items-center gap-2">
                            <div className="relative min-w-0 flex-1">
                                <Search
                                    className="pointer-events-none absolute top-1/2 start-2.5 size-4 -translate-y-1/2 text-subtle"
                                    aria-hidden
                                />
                                <input
                                    type="search"
                                    aria-label={t('media.searchFiles')}
                                    placeholder={t('media.searchPlaceholder')}
                                    value={search}
                                    onChange={(e) => setSearch(e.target.value)}
                                    className={`${searchInputClass} h-8 pe-3 ps-8 text-[14px]`}
                                />
                            </div>
                            {view === 'grid' && (
                                <select
                                    aria-label={t('media.sortLabel')}
                                    value={sortOptions().some((o) => o.value === sort) ? sort : ''}
                                    onChange={(e) => sortBy(e.target.value)}
                                    className={compactSelectClass}
                                >
                                    {sortOptions().map((o) => (
                                        <option key={o.value} value={o.value}>
                                            {o.label}
                                        </option>
                                    ))}
                                </select>
                            )}
                            <div
                                role="group"
                                aria-label={t('media.view')}
                                className="flex gap-0.5 rounded-md bg-hover p-0.5"
                            >
                                <IconButton
                                    icon={LayoutGrid}
                                    label={t('media.viewGrid')}
                                    aria-pressed={view === 'grid'}
                                    active={view === 'grid'}
                                    onClick={() => changeView('grid')}
                                    className="size-7"
                                />
                                <IconButton
                                    icon={List}
                                    label={t('media.viewList')}
                                    aria-pressed={view === 'list'}
                                    active={view === 'list'}
                                    onClick={() => changeView('list')}
                                    className="size-7"
                                />
                            </div>
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2">
                            <div
                                role="group"
                                aria-label={t('media.fileType')}
                                className="inline-flex flex-wrap rounded-md bg-raised p-0.5 ring-1 ring-line"
                            >
                                {typeFilters().map((f) => (
                                    <Link
                                        key={f.value}
                                        href={`${paths.media}${libraryQuery({ ...state, search, type: f.value })}`}
                                        preserveState
                                        preserveScroll
                                        only={['library', 'selected']}
                                        aria-current={library.type === f.value ? 'true' : undefined}
                                        className={`rounded px-3 py-1 text-[13px] transition-colors key-visible:outline-2 key-visible:outline-accent ${
                                            library.type === f.value
                                                ? 'bg-surface font-medium text-fg shadow-xs ring-1 ring-line-field'
                                                : 'text-muted hover:text-fg'
                                        }`}
                                    >
                                        {f.label}
                                    </Link>
                                ))}
                            </div>
                            {library.folder && search.trim() !== '' && (
                                <label className="flex items-center gap-2 text-[13px] text-muted">
                                    <input
                                        type="checkbox"
                                        checked={wide}
                                        onChange={(e) => {
                                            setWide(e.target.checked);
                                            router.get(
                                                paths.media + libraryQuery({ ...state, search, all: e.target.checked }),
                                                {},
                                                {
                                                    preserveState: true,
                                                    preserveScroll: true,
                                                    replace: true,
                                                    only: ['library'],
                                                },
                                            );
                                        }}
                                        className="size-4 accent-[var(--accent)]"
                                    />
                                    {t('media.folders.searchAll')}
                                </label>
                            )}
                        </div>
                    </div>

                    <p className="sr-only" aria-live="polite">
                        {stale ? t('media.loading') : ''}
                    </p>
                    <div
                        aria-busy={reloading || undefined}
                        className={`scrollbar-thin min-h-0 overflow-auto transition-opacity ${view === 'grid' ? 'px-3 pt-1 pb-3' : ''} ${stale ? 'opacity-55' : ''}`}
                    >
                        {page.data.length === 0 ? (
                            <EmptyState
                                icon={Images}
                                title={
                                    library.search || library.type
                                        ? t('media.noMatchTitle')
                                        : library.folder
                                          ? t('media.folders.emptyTitle')
                                          : t('media.noFilesTitle')
                                }
                            >
                                {library.search || library.type
                                    ? t('media.noMatchBody')
                                    : library.folder
                                      ? can.create.allowed
                                          ? t('media.folders.emptyUpload')
                                          : t('media.folders.empty')
                                      : can.create.allowed
                                        ? t('media.emptyUpload', { size: formatBytes(limits.maxSize) })
                                        : t('media.empty')}
                            </EmptyState>
                        ) : view === 'grid' ? (
                            <ul className="grid grid-cols-[repeat(auto-fill,minmax(9.5rem,1fr))] gap-3">
                                {page.data.map((item) => (
                                    <li key={item.id} className="group/tile relative">
                                        {canMove && (
                                            <span
                                                className={`absolute top-1.5 start-1.5 z-10 grid size-7 place-items-center rounded-md bg-surface/90 shadow-sm ring-1 ring-line transition-opacity ${
                                                    count > 0
                                                        ? ''
                                                        : 'opacity-0 group-hover/tile:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100'
                                                }`}
                                            >
                                                <SelectBox
                                                    label={t('media.selection.select', { filename: item.filename })}
                                                    checked={selection.has(item.id)}
                                                    onToggle={(range) => toggle(item.id, range)}
                                                />
                                            </span>
                                        )}
                                        <Link
                                            href={itemHref(item.id)}
                                            preserveState
                                            preserveScroll
                                            data-media-id={item.id}
                                            aria-current={item.id === activeId ? 'true' : undefined}
                                            draggable={canMove || undefined}
                                            onDragStart={canMove ? (e: DragEvent) => dragItem(e, item.id) : undefined}
                                            onDragEnd={canMove ? endDrag : undefined}
                                            className={`block overflow-hidden rounded-lg bg-surface ring-1 transition-shadow ${
                                                item.id === activeId || selection.has(item.id)
                                                    ? 'ring-2 ring-accent'
                                                    : 'ring-line hover:ring-line-strong'
                                            } ${selection.has(item.id) ? 'bg-[color-mix(in_srgb,var(--accent)_8%,var(--surface))]' : ''}`}
                                        >
                                            <MediaThumb item={item} className="aspect-[4/3] w-full" />
                                            <span className="block border-t border-line px-2.5 py-2">
                                                <span className="block truncate text-[13px] font-medium">
                                                    {item.filename}
                                                </span>
                                                <span className="block truncate text-[12px] text-subtle">
                                                    {typeLabel(item.mime_type)} · {formatBytes(item.size)}
                                                </span>
                                                {library.deep && (
                                                    <span className="flex min-w-0 items-center gap-1 text-[12px] text-subtle">
                                                        <FolderOpen className="size-3 shrink-0" aria-hidden />
                                                        <span className="truncate">
                                                            {folderPath(item.folder?.path)}
                                                        </span>
                                                    </span>
                                                )}
                                            </span>
                                        </Link>
                                    </li>
                                ))}
                            </ul>
                        ) : (
                            <MediaTable
                                items={page.data}
                                library={library}
                                sort={sort}
                                onSort={sortBy}
                                activeId={activeId}
                                itemHref={itemHref}
                                select={
                                    canMove
                                        ? {
                                              selection,
                                              toggle,
                                              all: (on: boolean) => (on ? selectPage() : clearSelection()),
                                              drag: dragItem,
                                          }
                                        : undefined
                                }
                            />
                        )}
                    </div>

                    {page.total > page.limit && (
                        <nav
                            aria-label={t('list.pages')}
                            className="flex h-11 shrink-0 items-center gap-2 border-t border-line px-3 text-[12px] text-muted"
                        >
                            <span className="flex-1 tabular-nums">
                                {t('list.range', { from, to, total: page.total })}
                            </span>
                            <PageLink
                                href={`${paths.media}${libraryQuery({ ...state, offset: Math.max(0, page.offset - page.limit) })}`}
                                disabled={page.offset === 0}
                                label={t('list.previousPage')}
                                icon={ChevronLeft}
                            />
                            <PageLink
                                href={`${paths.media}${libraryQuery({ ...state, offset: page.offset + page.limit })}`}
                                disabled={to >= page.total}
                                label={t('list.nextPage')}
                                icon={ChevronRight}
                            />
                        </nav>
                    )}
                </section>
            </DropZone>
            {count > 0 && (
                <div className="flex shrink-0 justify-center pt-3">
                    <div
                        ref={bulkBar.ref}
                        role="toolbar"
                        aria-label={t('media.selection.actions')}
                        onKeyDown={(e) => {
                            if (e.key === 'Escape') {
                                e.preventDefault();
                                clearSelection();
                                return;
                            }
                            bulkBar.onKeyDown(e);
                        }}
                        onFocus={bulkBar.onFocus}
                        className="animate-pop flex flex-wrap items-center justify-center gap-1 rounded-lg bg-surface p-1 ps-3 shadow-pop"
                    >
                        <span className="pe-2 text-[13px] font-medium whitespace-nowrap tabular-nums">
                            {t('media.selection.count', { count })}
                        </span>
                        {count < pageIds.length && (
                            <Button size="sm" tone="ghost" onClick={selectPage}>
                                {t('media.selection.selectPage', { count: pageIds.length })}
                            </Button>
                        )}
                        <Button size="sm" tone="ghost" onClick={() => setMoving(true)}>
                            <FolderInput className="size-4" aria-hidden />
                            {t('media.selection.move')}
                        </Button>
                        <IconButton icon={X} label={t('media.selection.clear')} onClick={clearSelection} />
                    </div>
                </div>
            )}
            {moving && (
                <MoveFilesDialog
                    folders={folders}
                    ids={pageIds.filter((id) => selection.has(id))}
                    folder={folderId}
                    query={query}
                    onClose={() => setMoving(false)}
                    onMoved={() => {
                        setMoving(false);
                        setSelection(new Set());
                        focusLibrary();
                    }}
                />
            )}

            <Dialog
                open={drawer}
                onClose={() => setDrawer(false)}
                title={t('media.folders.label')}
                className="max-w-sm"
            >
                <div className="flex items-center gap-2 border-b border-line px-4 py-3">
                    <h2 className="flex-1 text-[15px] font-semibold">{t('media.folders.label')}</h2>
                    <IconButton icon={X} label={t('media.folders.closeDrawer')} onClick={() => setDrawer(false)} />
                </div>
                <div className="scrollbar-thin max-h-[70dvh] overflow-y-auto py-1">
                    <FolderTree folders={folders} current={folderId} onOpen={openFolder} hrefFor={folderHref} />
                </div>
            </Dialog>
            {folderDialog === 'new' && (
                <FolderNameDialog folders={folders} parent={folderId} onClose={() => setFolderDialog(null)} />
            )}
            {folderDialog === 'rename' && currentFolder && (
                <FolderNameDialog
                    folders={folders}
                    parent={currentFolder.parent ?? TOP}
                    folder={currentFolder}
                    onClose={() => setFolderDialog(null)}
                />
            )}
            {folderDialog === 'move' && currentFolder && (
                <MoveFolderDialog folders={folders} folder={currentFolder} onClose={() => setFolderDialog(null)} />
            )}
            {folderDialog === 'delete' && currentFolder && (
                <DeleteFolderDialog folders={folders} folder={currentFolder} onClose={() => setFolderDialog(null)} />
            )}

            <MediaDialog
                selected={selected}
                items={page.data}
                folders={folders}
                can={can}
                crops={crops ?? []}
                uploader={activeId ? library.uploaders?.[activeId] : undefined}
                closeHref={`${paths.media}${query}`}
                itemHref={itemHref}
                query={query}
            />
        </Page>
    );
}

Media.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// FolderBar is the row above the files: where they are, as a breadcrumb,
// and what can be done to the folder. Under 1024 px it also opens the
// folder tree.
function FolderBar({
    folder,
    current,
    list,
    can,
    hrefFor,
    onOpen,
    onDrawer,
    onAction,
    drop,
}: {
    folder: (MediaFolderRef & { parent: string | null }) | null;
    current: MediaFolder | undefined;
    list: MediaFolder[];
    can: Decisions;
    hrefFor: (id: string) => string;
    onOpen: (id: string) => void;
    onDrawer: () => void;
    onAction: (action: 'new' | 'rename' | 'move' | 'delete') => void;
    // Files and folders may be dropped on a crumb.
    drop?: FolderDrop;
}) {
    // The crumbs: the top level, then each folder down to this one, found
    // through the parents in the tree's list.
    const crumbs: { id: string; name: string }[] = [];
    const byId = new Map(list.map((x) => [x.id, x]));
    for (let at = current; at && crumbs.length < 16; at = at.parent ? byId.get(at.parent) : undefined) {
        crumbs.unshift({ id: at.id, name: at.name });
    }
    if (folder && crumbs.length === 0) {
        crumbs.push({ id: folder.id, name: folder.name });
    }
    crumbs.unshift({ id: TOP, name: t('media.folders.top') });
    const go = (e: MouseEvent, id: string) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) {
            return;
        }
        e.preventDefault();
        onOpen(id);
    };
    return (
        <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-line px-3 py-1.5">
            <Button tone="ghost" size="sm" onClick={onDrawer} className="lg:hidden">
                <Folders className="size-4" aria-hidden />
                {t('media.folders.label')}
            </Button>
            <nav
                aria-label={t('media.folders.breadcrumb')}
                className="min-w-0 flex-1 max-lg:order-last max-lg:basis-full"
            >
                <ol className="flex min-w-0 flex-wrap items-center gap-1 text-[13px]">
                    {crumbs.map((c, i) => {
                        const last = i === crumbs.length - 1;
                        return (
                            <li key={c.id || 'top'} className="flex min-w-0 items-center gap-1">
                                {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-subtle" aria-hidden />}
                                <Crumb target={c.id} drop={drop}>
                                    {last ? (
                                        <span aria-current="page" className="truncate font-medium">
                                            {c.name}
                                        </span>
                                    ) : (
                                        <a
                                            href={hrefFor(c.id)}
                                            onClick={(e) => go(e, c.id)}
                                            draggable={false}
                                            className="truncate rounded text-muted hover:text-fg hover:underline"
                                        >
                                            {c.name}
                                        </a>
                                    )}
                                </Crumb>
                            </li>
                        );
                    })}
                </ol>
            </nav>
            {can.create.allowed && (
                <Button tone="ghost" size="sm" onClick={() => onAction('new')}>
                    <FolderPlus className="size-4" aria-hidden />
                    {t('media.folders.new')}
                </Button>
            )}
            {current && can.update.allowed && (
                <Menu
                    label={t('media.folders.actions', { name: current.name })}
                    items={[
                        { label: t('media.folders.rename'), icon: Pencil, onSelect: () => onAction('rename') },
                        { label: t('media.folders.move'), icon: FolderInput, onSelect: () => onAction('move') },
                        'separator',
                        {
                            label: t('media.folders.delete'),
                            icon: Trash2,
                            danger: true,
                            onSelect: () => onAction('delete'),
                        },
                    ]}
                    trigger={(props) => (
                        <IconButton
                            {...props}
                            icon={MoreHorizontal}
                            label={t('media.folders.actions', { name: current.name })}
                            className="size-7"
                        />
                    )}
                />
            )}
        </div>
    );
}

// Crumb is a folder in the breadcrumb, where files and folders can be
// dropped.
function Crumb({ target, drop, children }: { target: string; drop?: FolderDrop; children: React.ReactNode }) {
    const { over, props } = useDropTarget(target, drop);
    return (
        <span {...props} className={`flex min-w-0 rounded px-1 py-0.5 ${over ? dropClass : ''}`}>
            {children}
        </span>
    );
}

// SelectBox selects a file; Shift selects the files between it and the
// one chosen last too.
function SelectBox({
    label,
    checked,
    onToggle,
    all,
}: {
    label: string;
    checked: boolean;
    onToggle: (range: boolean) => void;
    all?: boolean;
}) {
    return (
        <input
            type="checkbox"
            aria-label={label}
            title={label}
            checked={checked}
            data-select={all ? undefined : ''}
            onChange={(e) => onToggle((e.nativeEvent as unknown as globalThis.MouseEvent).shiftKey === true)}
            className="size-4 align-middle accent-[var(--accent)]"
        />
    );
}

function PageLink({
    href,
    disabled,
    label,
    icon: Icon,
}: {
    href: string;
    disabled: boolean;
    label: string;
    icon: typeof ChevronLeft;
}) {
    if (disabled) {
        return (
            <span className="grid size-7 place-items-center rounded-md opacity-40" aria-hidden>
                <Icon className="size-4" />
            </span>
        );
    }
    return (
        <Link
            href={href}
            preserveState
            only={['library']}
            aria-label={label}
            title={label}
            className="grid size-7 place-items-center rounded-md hover:bg-hover hover:text-fg"
        >
            <Icon className="size-4" aria-hidden />
        </Link>
    );
}

// --- The list view ----------------------------------------------------------

// nextSort cycles a column through its first order, the other, and back to
// the default (newest first), as the collection tables do.
function nextSort(current: string, key: string, descFirst: boolean): string {
    const first = descFirst ? `-${key}` : key;
    const second = descFirst ? key : `-${key}`;
    if (current === first) {
        return second;
    }
    if (current === second) {
        return '';
    }
    return first;
}

function ariaSort(sort: string, key: string): 'ascending' | 'descending' | undefined {
    return sort === key ? 'ascending' : sort === `-${key}` ? 'descending' : undefined;
}

function SortHeader({
    label,
    sortKey,
    sort,
    onSort,
    descFirst = false,
    align = 'left',
}: {
    label: string;
    sortKey: string;
    sort: string;
    onSort: (sort: string) => void;
    descFirst?: boolean;
    align?: 'left' | 'right';
}) {
    const dir = sort === sortKey ? 'asc' : sort === `-${sortKey}` ? 'desc' : null;
    const Icon = dir === 'desc' ? ArrowDown : ArrowUp;
    return (
        <button
            type="button"
            onClick={() => onSort(nextSort(sort, sortKey, descFirst))}
            title={t('table.sortBy', { label })}
            className={`group/sort inline-flex max-w-full items-center gap-1 rounded hover:text-fg ${align === 'right' ? 'flex-row-reverse' : ''} ${dir ? 'text-fg' : ''}`}
        >
            <span className="truncate">{label}</span>
            <Icon className={`size-3 shrink-0 ${dir ? '' : 'opacity-0 group-hover/sort:opacity-40'}`} aria-hidden />
        </button>
    );
}

// MediaTable is the library as a table, like a collection's: a row per file
// with its name, type, size, dimensions, alt text, upload and uses.
function MediaTable({
    items,
    library,
    sort,
    onSort,
    activeId,
    itemHref,
    select,
}: {
    items: MediaItem[];
    library: Library;
    sort: string;
    onSort: (sort: string) => void;
    activeId: string | undefined;
    itemHref: (id: string) => string;
    // The selection, when the user may move files.
    select?: {
        selection: Set<string>;
        toggle: (id: string, range: boolean) => void;
        all: (on: boolean) => void;
        drag: (e: DragEvent, id: string) => void;
    };
}) {
    const th =
        'sticky top-0 z-10 h-9 border-b border-line bg-raised px-3 text-start text-[12px] font-medium whitespace-nowrap text-muted';
    const header = (label: string, key: string, opts: { descFirst?: boolean; right?: boolean } = {}) => (
        <th scope="col" aria-sort={ariaSort(sort, key)} className={`${th} ${opts.right ? 'text-end' : ''}`}>
            <SortHeader
                label={label}
                sortKey={key}
                sort={sort}
                onSort={onSort}
                descFirst={opts.descFirst}
                align={opts.right ? 'right' : 'left'}
            />
        </th>
    );

    // A click anywhere on a row opens its file, as the name's link does;
    // the link is what the keyboard reaches.
    function onRowClick(e: MouseEvent, href: string) {
        if ((e.target as Element).closest('a, button, input, label') || window.getSelection()?.toString()) {
            return;
        }
        router.visit(href, { preserveState: true, preserveScroll: true });
    }

    const allOnPage = items.length > 0 && !!select && items.every((i) => select.selection.has(i.id));
    const someOnPage = !!select && items.some((i) => select.selection.has(i.id));

    return (
        <table aria-label={t('media.library')} className="w-full border-separate border-spacing-0 text-[13px]">
            <thead>
                <tr>
                    {select && (
                        <th scope="col" className={`${th} w-10 min-w-10 pe-0 ps-4`}>
                            <input
                                type="checkbox"
                                className="size-4 align-middle accent-[var(--accent)]"
                                aria-label={t('media.selection.selectPageLabel')}
                                title={t('media.selection.selectPageLabel')}
                                data-select-all
                                checked={allOnPage}
                                ref={(el) => {
                                    if (el) {
                                        el.indeterminate = someOnPage && !allOnPage;
                                    }
                                }}
                                onChange={() => select.all(!allOnPage)}
                            />
                        </th>
                    )}
                    <th
                        scope="col"
                        aria-sort={ariaSort(sort, 'filename')}
                        className={`${th} min-w-56 ${select ? '' : 'ps-4'}`}
                    >
                        <SortHeader label={t('media.col.name')} sortKey="filename" sort={sort} onSort={onSort} />
                    </th>
                    {library.deep && (
                        <th scope="col" className={th}>
                            {t('media.folders.column')}
                        </th>
                    )}
                    {header(t('media.col.type'), 'mime_type')}
                    {header(t('media.col.size'), 'size', { descFirst: true, right: true })}
                    {header(t('media.col.dimensions'), 'pixels', { descFirst: true, right: true })}
                    <th scope="col" className={th}>
                        {t('media.altText')}
                    </th>
                    {header(t('media.col.uploaded'), '_created_at', { descFirst: true })}
                    <th scope="col" className={th}>
                        {t('table.by')}
                    </th>
                    <th scope="col" className={`${th} pe-4 text-end`} title={t('media.col.usedInHelp')}>
                        {t('media.col.usedIn')}
                    </th>
                </tr>
            </thead>
            <tbody>
                {items.map((item) => {
                    const href = itemHref(item.id);
                    const image = item.mime_type.startsWith('image/');
                    const uploader = library.uploaders?.[item.id];
                    const uses = library.uses?.[item.id] ?? 0;
                    const active = item.id === activeId;
                    const chosen = !!select?.selection.has(item.id);
                    const td = `h-12 border-b border-line px-3 align-middle whitespace-nowrap group-last:border-b-0 ${
                        active || chosen
                            ? 'bg-[color-mix(in_srgb,var(--accent)_8%,var(--surface))]'
                            : 'bg-surface group-hover:bg-raised'
                    }`;
                    return (
                        <tr
                            key={item.id}
                            onClick={(e) => onRowClick(e, href)}
                            aria-selected={select ? chosen : undefined}
                            draggable={select ? true : undefined}
                            onDragStart={select ? (e) => select.drag(e, item.id) : undefined}
                            onDragEnd={select ? endDrag : undefined}
                            className="group cursor-pointer"
                        >
                            {select && (
                                <td className={`${td} w-10 min-w-10 pe-0 ps-4`}>
                                    <SelectBox
                                        label={t('media.selection.select', { filename: item.filename })}
                                        checked={chosen}
                                        onToggle={(range) => select.toggle(item.id, range)}
                                    />
                                </td>
                            )}
                            <td className={`${td} max-w-[55vw] sm:max-w-[26rem] ${select ? '' : 'ps-4'}`}>
                                <span className="flex min-w-0 items-center gap-2.5">
                                    <MediaThumb item={item} className="size-8 shrink-0 rounded" />
                                    <Link
                                        href={href}
                                        preserveState
                                        preserveScroll
                                        data-media-id={item.id}
                                        draggable={select ? false : undefined}
                                        aria-current={active ? 'true' : undefined}
                                        className="min-w-0 truncate font-medium hover:underline key-visible:underline"
                                    >
                                        {item.filename}
                                    </Link>
                                </span>
                            </td>
                            {library.deep && (
                                <td className={`${td} max-w-48 text-muted`}>
                                    <span className="block truncate" title={folderPath(item.folder?.path)}>
                                        {folderPath(item.folder?.path)}
                                    </span>
                                </td>
                            )}
                            <td className={`${td} text-muted`}>{typeLabel(item.mime_type)}</td>
                            <td className={`${td} text-end text-muted tabular-nums`}>{formatBytes(item.size)}</td>
                            <td className={`${td} text-end text-muted tabular-nums`}>
                                {item.width && item.height ? (
                                    `${formatNumber(item.width)}×${formatNumber(item.height)}`
                                ) : (
                                    <span className="text-subtle">–</span>
                                )}
                            </td>
                            <td className={`${td} max-w-56`}>
                                {!image ? (
                                    <span className="text-subtle">–</span>
                                ) : item.alt ? (
                                    <span className="block truncate text-muted" title={item.alt}>
                                        {item.alt}
                                    </span>
                                ) : (
                                    <Badge tone="warning">{t('media.altMissing')}</Badge>
                                )}
                            </td>
                            <td className={`${td} text-muted`}>
                                <time dateTime={item._created_at} title={formatDate(item._created_at)}>
                                    {timeAgo(item._created_at)}
                                </time>
                            </td>
                            <td className={`${td} text-muted`}>
                                {uploader ? (
                                    <span className="inline-flex items-center gap-1.5">
                                        <Avatar name={uploader.name} kind={uploader.kind} size="sm" />
                                        <span className="max-w-32 truncate">{uploader.name}</span>
                                    </span>
                                ) : (
                                    <span className="text-subtle">–</span>
                                )}
                            </td>
                            <td className={`${td} pe-4 text-end tabular-nums ${uses ? '' : 'text-subtle'}`}>
                                {formatNumber(uses)}
                            </td>
                        </tr>
                    );
                })}
            </tbody>
        </table>
    );
}

// --- The details dialog -----------------------------------------------------

// MediaDialog shows the open file in a modal dialog over the library: a
// large preview with the fields beside it, previous and next with the
// buttons or the arrow keys, and a question before unsaved changes are
// lost. Its address is the file's, so a link opens it directly; at the
// narrowest widths it fills the screen.
function MediaDialog({
    selected,
    items,
    folders,
    can,
    crops,
    uploader,
    closeHref,
    itemHref,
    query,
}: {
    selected: Selected | null;
    items: MediaItem[];
    folders: MediaFolders;
    can: Decisions;
    crops: CropPreset[];
    uploader: Uploader | undefined;
    closeHref: string;
    itemHref: (id: string) => string;
    query: string;
}) {
    const paths = usePaths();
    const locales = useContentLocales();
    const item = selected?.item;
    const index = item ? items.findIndex((i) => i.id === item.id) : -1;
    const prev = index > 0 ? items[index - 1] : undefined;
    const next = index >= 0 && index < items.length - 1 ? items[index + 1] : undefined;

    const [dirty, setDirty] = useState(false);
    const [leaving, setLeaving] = useState<null | (() => void)>(null);
    const leaveAnyway = useRef(false);
    const [confirmDelete, setConfirmDelete] = useState(false);
    const [deleting, setDeleting] = useState(false);

    // A new file starts clean; its form reports changes as they happen.
    useEffect(() => setDirty(false), [item?.id]);

    // With unsaved changes, any visit that leaves the file asks first: the
    // previous or next file, closing, a link in the sidebar. The list
    // behind the dialog may still reload, as a search typed just before
    // the file opened does.
    useEffect(() => {
        if (!dirty) {
            return;
        }
        const off = router.on('before', (event) => {
            const visit = event.detail.visit;
            if (leaveAnyway.current || !leavesFile(visit, window.location)) {
                return;
            }
            event.preventDefault();
            setLeaving(() => () => {
                leaveAnyway.current = true;
                router.visit(visit.url.href, {
                    preserveState: visit.preserveState,
                    preserveScroll: visit.preserveScroll,
                    only: visit.only,
                    replace: visit.replace,
                    onFinish: () => (leaveAnyway.current = false),
                });
            });
        });
        const unload = (e: BeforeUnloadEvent) => e.preventDefault();
        window.addEventListener('beforeunload', unload);
        return () => {
            off();
            window.removeEventListener('beforeunload', unload);
        };
    }, [dirty]);

    const visit = (href: string, replace = false) =>
        router.visit(href, { preserveState: true, preserveScroll: true, replace });
    const close = () => visit(closeHref);
    const go = (to: MediaItem | undefined) => to && visit(itemHref(to.id), true);

    // Moving to another file says where you are, and keeps focus in the
    // dialog: on the button that moved, or on the heading.
    const heading = useRef<HTMLHeadingElement>(null);
    const lastId = useRef(item?.id);
    useEffect(() => {
        const was = lastId.current;
        lastId.current = item?.id;
        if (!item || !was || was === item.id) {
            return;
        }
        if (!heading.current?.closest('dialog')?.contains(document.activeElement)) {
            heading.current?.focus();
        }
        announce(
            index >= 0
                ? t('media.position', { filename: item.filename, position: index + 1, total: items.length })
                : item.filename,
        );
    }, [item?.id]);

    function onKeyDown(e: ReactKeyboardEvent) {
        const dialog = heading.current?.closest('dialog');
        // Keys pressed in a question over this dialog are the question's.
        if (!dialog || (e.target as Element).closest('dialog') !== dialog) {
            return;
        }
        if (e.key === 'Tab') {
            trapTab(e, dialog);
            return;
        }
        if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') {
            return;
        }
        // Keys the focused control uses itself: text, the focal point, a
        // player's seek bar.
        if (
            e.defaultPrevented ||
            e.altKey ||
            e.ctrlKey ||
            e.metaKey ||
            e.shiftKey ||
            isTyping(e.target) ||
            (e.target as Element).closest('video, audio, [role=slider], [role=radiogroup]')
        ) {
            return;
        }
        e.preventDefault();
        // Right to left, the previous file is to the right.
        go(inlineArrow(e.key, isRtl(dialog)) === 'ArrowLeft' ? prev : next);
    }

    return (
        <Dialog
            open={!!item}
            // A close the page made itself (the file is gone) needs no visit.
            onClose={() => undefined}
            onCancel={close}
            labelledBy="media-dialog-title"
            className="max-w-6xl flex-col overflow-hidden open:flex max-sm:m-0 max-sm:h-dvh max-sm:max-h-none max-sm:w-full max-sm:max-w-none max-sm:rounded-none max-sm:border-0 sm:h-[calc(100dvh-4rem)] sm:w-[calc(100%-4rem)]"
        >
            {item && selected && (
                <div className="flex min-h-0 flex-1 flex-col" onKeyDown={onKeyDown}>
                    <header className="flex h-14 shrink-0 items-center gap-1 border-b border-line px-3 sm:px-4">
                        <div className="min-w-0 flex-1">
                            <h2
                                ref={heading}
                                id="media-dialog-title"
                                tabIndex={-1}
                                className="truncate text-[15px] font-semibold outline-none"
                            >
                                {item.filename}
                            </h2>
                            {index >= 0 && items.length > 1 && (
                                <p className="text-[12px] text-subtle tabular-nums">
                                    {t('media.positionShort', { position: index + 1, total: items.length })}
                                </p>
                            )}
                        </div>
                        {locales.on && selected.texts && (
                            // Alt text and caption per language; the
                            // address changes, so unsaved text asks first.
                            <LocaleSwitcher locales={locales} doc={textsDoc(selected.texts, locales)} />
                        )}
                        {items.length > 1 && index >= 0 && (
                            <>
                                <IconButton
                                    icon={ChevronLeft}
                                    label={t('media.previousFile')}
                                    disabled={!prev}
                                    onClick={() => go(prev)}
                                />
                                <IconButton
                                    icon={ChevronRight}
                                    label={t('media.nextFile')}
                                    disabled={!next}
                                    onClick={() => go(next)}
                                />
                            </>
                        )}
                        {can.delete.allowed && (
                            <IconButton
                                icon={Trash2}
                                label={t('media.deleteFile')}
                                onClick={() => setConfirmDelete(true)}
                            />
                        )}
                        <IconButton icon={X} label={t('media.closeDetails')} onClick={close} />
                    </header>

                    <MediaDetails
                        key={`${item.id}:${item._version}:${locales.current}`}
                        item={item}
                        texts={selected.texts}
                        fallback={selected.fallback}
                        folders={folders}
                        query={query}
                        history={selected.history}
                        usedBy={selected.usedBy}
                        uploader={uploader}
                        can={can}
                        crops={crops}
                        onDirty={setDirty}
                    />

                    <ConfirmDialog
                        open={confirmDelete}
                        onClose={() => setConfirmDelete(false)}
                        title={t('media.deleteTitle', { filename: item.filename })}
                        confirm={t('media.deleteConfirm')}
                        busy={deleting}
                        onConfirm={() => {
                            setDeleting(true);
                            leaveAnyway.current = true;
                            router.delete(`${paths.media}/${item.id}${query}`, {
                                onFinish: () => {
                                    leaveAnyway.current = false;
                                    setDeleting(false);
                                    setConfirmDelete(false);
                                },
                            });
                        }}
                    >
                        <p>{t('media.deleteBody')}</p>
                    </ConfirmDialog>
                    <ConfirmDialog
                        open={leaving !== null}
                        onClose={() => setLeaving(null)}
                        title={t('document.leaveTitle')}
                        confirm={t('document.leaveConfirm')}
                        onConfirm={() => {
                            const leave = leaving;
                            setLeaving(null);
                            leave?.();
                        }}
                    >
                        <p>{t('media.leaveBody')}</p>
                    </ConfirmDialog>
                </div>
            )}
        </Dialog>
    );
}

function MediaDetails({
    item,
    texts,
    fallback,
    folders,
    query,
    history,
    usedBy,
    uploader,
    can,
    crops,
    onDirty,
}: {
    item: MediaItem;
    texts?: MediaTexts;
    fallback?: MediaFallback;
    folders: MediaFolders;
    query: string;
    history: HistoryEntry[];
    usedBy: UsedBy | undefined;
    uploader: Uploader | undefined;
    can: Decisions;
    crops: CropPreset[];
    onDirty: (dirty: boolean) => void;
}) {
    const paths = usePaths();
    const toast = useToast();
    const locales = useContentLocales();
    const mediaChange = changeLabeler('media', locales);
    const [moving, setMoving] = useState(false);
    const editable = can.update.allowed;
    const image = item.mime_type.startsWith('image/');
    // Only an image of known size the server can resize has a focal point.
    const focusable = image && !!item.url && !!item.width && !!item.height && item.variants !== null;
    // The alt text and caption are the language on view's own (ADR 0055,
    // section 6): one it lacks is empty here, with the text the site shows
    // instead under it, which is never saved as a translation. Saving
    // writes this language's; the server takes ?locale= for it.
    const inLocale = locales.on && texts !== undefined;
    const own = (key: keyof MediaTexts) => (inLocale ? texts[key][locales.current] : item[key]) ?? '';
    const localeQuery =
        inLocale && locales.current !== locales.defaultCode ? `?locale=${encodeURIComponent(locales.current)}` : '';
    // The focal point is saved with the alt text, caption and file name, as
    // one version.
    const form = useForm<{ alt: string; caption: string; filename: string; focal_point?: FocalPoint | null }>(
        'patch',
        `${paths.media}/${item.id}${localeQuery}`,
        focusable
            ? { alt: own('alt'), caption: own('caption'), filename: item.filename, focal_point: item.focal_point }
            : { alt: own('alt'), caption: own('caption'), filename: item.filename },
    );
    const fromLabel = (key: keyof MediaTexts) => {
        const from = fallback?.[key];
        return inLocale && from && form.data[key] === '' ? from : undefined;
    };

    useEffect(() => onDirty(form.isDirty), [form.isDirty]);

    // Alt text from AI (ADR 0053): filled in unsaved, marked until edited
    // or saved; the save says AI wrote it.
    const ai = useAI();
    const altText = useAltText();
    const { suggestions, setSuggestions, fill } = useAltFill(form.data.alt, (alt) => form.setData('alt', alt));
    const canWriteAlt = !!ai && editable && image && item.variants !== null;
    async function writeAlt() {
        const sent = form.data.alt;
        // In the language on view.
        const answer = await altText.write({ media: item.id, locale: locales.on ? locales.current : undefined });
        if (answer && fill(answer, sent)) {
            document.getElementById('media-alt')?.focus();
        }
    }

    function save(e?: FormEvent) {
        e?.preventDefault();
        if (!editable || form.processing || !form.isDirty) {
            return;
        }
        const note = aiNote(suggestions, { alt: form.data.alt }, ['alt']);
        form.transform((data) => (note ? { ...data, _ai: note } : data));
        form.submit({
            preserveScroll: true,
            preserveState: true,
            onSuccess: () => setSuggestions(noSuggestions),
        });
    }
    useHotkey('s', () => save());

    async function copyURL() {
        if (!item.url) {
            return;
        }
        try {
            await navigator.clipboard.writeText(item.url);
            toast(t('media.addressCopied'));
        } catch {
            toast(t('media.addressCopyFailed'), 'error');
        }
    }

    return (
        <div className="scrollbar-thin flex min-h-0 flex-1 flex-col overflow-y-auto lg:grid lg:grid-cols-[minmax(0,1fr)_24rem] lg:overflow-hidden">
            <div className="flex min-h-64 shrink-0 flex-col items-center justify-center gap-4 bg-raised p-4 sm:p-6 lg:min-h-0 lg:overflow-y-auto">
                {focusable && item.url && item.width && item.height ? (
                    <>
                        <FocalPointEditor
                            src={item.url}
                            alt={item.alt ?? ''}
                            value={form.data.focal_point ?? null}
                            disabled={!editable}
                            describedBy={editable ? 'media-focal-help' : undefined}
                            onChange={(point) => form.setData('focal_point', point)}
                            imageClassName="max-h-[50dvh] lg:max-h-[60dvh]"
                        />
                        {editable && (
                            <div className="flex w-full max-w-xl items-start gap-3">
                                <p id="media-focal-help" className="flex-1 text-[12px] text-muted">
                                    {t('media.focalHelp')}
                                </p>
                                <Button
                                    tone="ghost"
                                    size="sm"
                                    disabled={!form.data.focal_point}
                                    onClick={() => form.setData('focal_point', null)}
                                >
                                    {t('media.focalReset')}
                                </Button>
                            </div>
                        )}
                        {form.errors.focal_point && (
                            <p className="text-[12px] text-danger">{form.errors.focal_point}</p>
                        )}
                        <div className="w-full max-w-xl">
                            <CropPreviews
                                src={thumbnailURL(item) ?? item.url}
                                width={item.width}
                                height={item.height}
                                focal={form.data.focal_point ?? null}
                                crops={crops}
                            />
                        </div>
                    </>
                ) : image && item.url ? (
                    <img
                        src={item.url}
                        alt={item.alt ?? ''}
                        className="max-h-[50dvh] max-w-full rounded-md object-contain shadow-xs lg:max-h-[70dvh]"
                    />
                ) : item.mime_type.startsWith('video/') && item.url ? (
                    <video
                        src={item.url}
                        controls
                        preload="metadata"
                        className="max-h-[50dvh] w-full rounded-md lg:max-h-[70dvh]"
                    />
                ) : item.mime_type.startsWith('audio/') && item.url ? (
                    <audio src={item.url} controls preload="metadata" className="w-full max-w-xl" />
                ) : (
                    <MediaThumb item={item} className="size-32 rounded-lg" />
                )}
            </div>

            <div className="min-w-0 shrink-0 border-line lg:overflow-y-auto lg:border-s">
                <div className="flex flex-wrap gap-2 px-4 pt-4">
                    <Button tone="secondary" size="sm" onClick={() => void copyURL()} disabled={!item.url}>
                        <Copy className="size-4" aria-hidden />
                        {t('media.copyAddress')}
                    </Button>
                    {item.url && (
                        <a
                            href={item.url}
                            target="_blank"
                            rel="noreferrer"
                            className="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted hover:bg-hover hover:text-fg"
                        >
                            <ExternalLink className="size-4" aria-hidden />
                            {t('media.open')}
                        </a>
                    )}
                    {editable && (
                        <Button tone="ghost" size="sm" onClick={() => setMoving(true)}>
                            <FolderInput className="size-4" aria-hidden />
                            {t('media.moveFile')}
                        </Button>
                    )}
                </div>
                {moving && (
                    <MoveFileDialog
                        folders={folders}
                        itemId={item.id}
                        filename={item.filename}
                        folder={item.folder?.id ?? TOP}
                        query={query}
                        onClose={() => setMoving(false)}
                    />
                )}

                <form onSubmit={save} className="space-y-4 px-4 pt-4 pb-4">
                    {!editable && (
                        <p className="flex items-start gap-2 text-[13px] text-muted">
                            <LockKeyhole className="mt-0.5 size-4 shrink-0" aria-hidden />
                            {can.update.reason}
                        </p>
                    )}
                    {image && (
                        <Field
                            id="media-alt"
                            label={t('media.altText')}
                            help={
                                // Empty here is the fallback's text, not a
                                // decorative image.
                                inLocale && locales.current !== locales.defaultCode
                                    ? t('media.altHelpLocale')
                                    : t('media.altHelp')
                            }
                            error={form.errors.alt}
                            hint={isSuggested(suggestions, 'alt', form.data.alt) ? <AIMark /> : undefined}
                        >
                            <textarea
                                id="media-alt"
                                rows={2}
                                maxLength={500}
                                disabled={!editable}
                                readOnly={altText.busy}
                                value={form.data.alt}
                                onChange={(e) => form.setData('alt', e.target.value)}
                                aria-describedby={describedBy('media-alt', 'help', form.errors.alt)}
                                aria-invalid={form.errors.alt ? true : undefined}
                                className={`${inputClass} resize-y [field-sizing:content]`}
                            />
                            {fromLabel('alt') && (
                                <TextFallback
                                    from={locales.label(fromLabel('alt')!.locale)}
                                    value={fromLabel('alt')!.value}
                                    lang={fromLabel('alt')!.locale}
                                    disabled={!editable}
                                    onCopy={() => {
                                        form.setData('alt', fromLabel('alt')!.value);
                                        document.getElementById('media-alt')?.focus();
                                    }}
                                />
                            )}
                        </Field>
                    )}
                    {canWriteAlt && ai && (
                        <div className="space-y-1.5">
                            <AIButton
                                label={t('ai.altText.write')}
                                busyLabel={t('ai.altText.writing')}
                                busy={altText.busy}
                                disabled={form.processing}
                                onClick={() => void writeAlt()}
                                describedById="media-alt-ai-note"
                            />
                            <p id="media-alt-ai-note" className="text-[12px] text-muted">
                                {altTextNote(ai.model, ai.edge, false)}
                            </p>
                        </div>
                    )}
                    <Field
                        id="media-caption"
                        label={t('media.caption')}
                        help={t('media.captionHelp')}
                        error={form.errors.caption}
                    >
                        <textarea
                            id="media-caption"
                            rows={2}
                            maxLength={500}
                            disabled={!editable}
                            value={form.data.caption}
                            onChange={(e) => form.setData('caption', e.target.value)}
                            aria-describedby={describedBy('media-caption', 'help', form.errors.caption)}
                            aria-invalid={form.errors.caption ? true : undefined}
                            className={`${inputClass} resize-y [field-sizing:content]`}
                        />
                        {fromLabel('caption') && (
                            <TextFallback
                                from={locales.label(fromLabel('caption')!.locale)}
                                value={fromLabel('caption')!.value}
                                lang={fromLabel('caption')!.locale}
                                disabled={!editable}
                                onCopy={() => {
                                    form.setData('caption', fromLabel('caption')!.value);
                                    document.getElementById('media-caption')?.focus();
                                }}
                            />
                        )}
                    </Field>
                    <Field
                        id="media-filename"
                        label={t('media.fileName')}
                        help={t('media.fileNameHelp')}
                        error={form.errors.filename}
                        hint={inLocale ? <SharedMark /> : undefined}
                    >
                        <input
                            id="media-filename"
                            type="text"
                            disabled={!editable}
                            value={form.data.filename}
                            onChange={(e) => form.setData('filename', e.target.value)}
                            aria-describedby={describedBy('media-filename', 'help', form.errors.filename)}
                            aria-invalid={form.errors.filename ? true : undefined}
                            className={inputClass}
                        />
                    </Field>
                    {editable && (
                        <div className="flex items-center justify-end gap-3">
                            {form.isDirty && <span className="text-[12px] text-muted">{t('media.unsaved')}</span>}
                            {/* i18n-ignore: a key name */}
                            <span className="text-[12px] text-subtle">{modKey} S</span>
                            <Button type="submit" size="sm" disabled={!form.isDirty || form.processing}>
                                {t('common.save')}
                            </Button>
                        </div>
                    )}
                </form>

                <dl className="mx-4 grid grid-cols-[7rem_1fr] gap-x-3 gap-y-2 border-t border-line py-4 text-[13px]">
                    <dt className="text-muted">{t('media.detailType')}</dt>
                    <dd>{mediaSummary(item)}</dd>
                    <dt className="text-muted">{t('media.folders.column')}</dt>
                    <dd className="min-w-0 break-words">{folderPath(item.folder?.path)}</dd>
                    <dt className="text-muted">{t('media.detailUploaded')}</dt>
                    <dd>
                        {formatDate(item._created_at)}
                        {uploader && (
                            <span className="block text-[12px] text-muted">
                                {t('media.uploadedBy', { name: uploader.name })}
                            </span>
                        )}
                    </dd>
                    <dt className="text-muted">{t('media.detailChanged')}</dt>
                    <dd>{formatDate(item._updated_at)}</dd>
                    <dt className="text-muted">{t('media.detailId')}</dt>
                    <dd className="truncate font-mono text-[12px]" title={item.id}>
                        {item.id}
                    </dd>
                </dl>

                {usedBy && <UsedBySection usedBy={usedBy} />}

                <section aria-labelledby="media-history" className="mx-4 border-t border-line py-4">
                    <h3
                        id="media-history"
                        className="mb-2 text-[12px] font-semibold tracking-wide text-subtle uppercase"
                    >
                        {t('media.history')}
                    </h3>
                    <ol className="space-y-2.5">
                        {history.map((v) => (
                            <li key={v.number} className="flex items-start gap-2.5 text-[13px]">
                                <Avatar name={v.actor} size="sm" kind={v.actorKind} />
                                <p className="min-w-0 flex-1">
                                    <span className="font-medium">{historyActor(v)}</span>{' '}
                                    <span className="text-muted">
                                        {v.op === 'create'
                                            ? t('media.uploadedIt')
                                            : v.op === 'update' && v.changed.length > 0
                                              ? t('media.historyEdited', {
                                                    fields: formatList(v.changed.map(mediaChange)),
                                                })
                                              : opVerb(v.op)}
                                    </span>
                                    <span className="block text-[12px] text-subtle" title={formatDate(v.createdAt)}>
                                        {timeAgo(v.createdAt)}
                                    </span>
                                </p>
                            </li>
                        ))}
                    </ol>
                </section>
            </div>
        </div>
    );
}

// TextFallback goes under an alt text or caption the language on view
// lacks: the text the site shows instead, greyed, from the language it
// falls back to, and a button that copies it in to translate from, as the
// editor's FallbackHint does under a field.
function TextFallback({
    from,
    value,
    lang,
    disabled,
    onCopy,
}: {
    from: string;
    value: string;
    lang: string;
    disabled: boolean;
    onCopy: () => void;
}) {
    return (
        <div className="mt-1.5 flex items-start gap-2 text-[12px]">
            <p className="line-clamp-2 min-w-0 flex-1 text-subtle">
                <span className="font-medium">{t('locale.from', { locale: from })}</span>{' '}
                <span lang={lang} className="italic">
                    {value}
                </span>
            </p>
            {!disabled && (
                <button
                    type="button"
                    onClick={onCopy}
                    className="inline-flex h-6 shrink-0 items-center gap-1 rounded px-1.5 font-medium text-muted hover:bg-hover hover:text-fg"
                >
                    <Copy className="size-3" aria-hidden />
                    {t('locale.copyFrom', { locale: from })}
                </button>
            )}
        </div>
    );
}

// trapTab keeps Tab inside the dialog: from its last control to its
// first, and Shift+Tab back. A modal <dialog> alone lets focus leave for
// the browser's own controls.
function trapTab(e: ReactKeyboardEvent, dialog: HTMLDialogElement) {
    const focusable = Array.from(
        dialog.querySelectorAll<HTMLElement>(
            'a[href], button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), video[controls], audio[controls], [tabindex]:not([tabindex="-1"])',
        ),
    ).filter((el) => el.closest('dialog') === dialog && el.getClientRects().length > 0);
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (!first || !last) {
        return;
    }
    if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
    }
}

// UsedBySection lists the records that use the file, as the editor's
// details rail lists what points at a record.
function UsedBySection({ usedBy }: { usedBy: UsedBy }) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const more = usedBy.total - usedBy.records.length;
    return (
        <section aria-labelledby="media-used-by" className="mx-4 border-t border-line py-4">
            <h3 id="media-used-by" className="mb-2 text-[12px] font-semibold tracking-wide text-subtle uppercase">
                {t('media.usedBy')}
            </h3>
            {usedBy.records.length === 0 ? (
                <p className="text-[13px] text-muted">{t('media.notUsed')}</p>
            ) : (
                <ul className="-mx-2 space-y-0.5">
                    {usedBy.records.map((r) => {
                        const c = pannier.collections.find((c) => c.name === r.collection);
                        const label = c?.label ?? r.collection;
                        return (
                            <li key={`${r.collection}:${r.id}`}>
                                <Link
                                    href={paths.document(r.collection, r.id)}
                                    className="flex h-8 items-center gap-2 rounded-md px-2 text-[13px] transition-colors hover:bg-hover"
                                    title={c?.singular ?? label}
                                >
                                    <Tile name={r.collection} label={label} size="sm" />
                                    <span className="min-w-0 flex-1 truncate">
                                        {display(r.title) || t('common.untitled')}
                                    </span>
                                </Link>
                            </li>
                        );
                    })}
                </ul>
            )}
            {more > 0 && <p className="mt-1.5 text-[12px] text-muted">{t('rail.andMore', { count: more })}</p>}
        </section>
    );
}
