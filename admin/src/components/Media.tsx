import { ChevronRight, File, FileText, Film, Folder, Loader2, Music, Search, Upload } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState, type DragEvent, type ReactNode } from 'react';

import { useDelayedFlag } from '@/lib/delayed';
import { t } from '@/lib/i18n';
import {
    acceptAttribute,
    accepts,
    fetchFolders,
    folderByPath,
    folderPathLabel,
    formatBytes,
    isImage,
    searchLibrary,
    thumbnailURL,
    typeLabel,
    uploadFile,
    type LibraryScope,
    type UploadTarget,
} from '@/lib/media';
import { usePaths } from '@/lib/paths';
import type { MediaFolder, MediaFolders, MediaItem } from '@/types';

import { FolderTree, TOP, childrenOf, folderPath } from './MediaFolders';

import { useToast } from './Toasts';
import { Button, Dialog, Skeleton, SkeletonText, buttonClass } from './ui';

// MediaThumb shows an image, by its thumbnail variant when it has one and
// cropped around its focal point, and any other file as an icon. Until the
// image has arrived, its box shimmers as a skeleton; then a checkerboard
// stays under it, for the transparent parts.
export function MediaThumb({ item, className = '' }: { item: MediaItem; className?: string }) {
    const src = isImage(item) ? thumbnailURL(item) : null;
    if (src) {
        return <Thumbnail key={src} src={src} focal={item.focal_point} className={className} />;
    }
    const Icon =
        item.mime_type === 'application/pdf'
            ? FileText
            : item.mime_type.startsWith('video/')
              ? Film
              : item.mime_type.startsWith('audio/')
                ? Music
                : File;
    return (
        <span className={`grid place-items-center bg-hover text-subtle ${className}`}>
            <Icon className="size-1/3 max-h-8 max-w-8" aria-hidden />
        </span>
    );
}

function Thumbnail({ src, focal, className }: { src: string; focal: MediaItem['focal_point']; className: string }) {
    const [loaded, setLoaded] = useState(false);
    // An image the browser already has may be complete before React
    // listens for its load.
    const ref = useCallback((img: HTMLImageElement | null) => {
        if (img?.complete) {
            setLoaded(true);
        }
    }, []);
    return (
        <img
            ref={ref}
            src={src}
            alt=""
            loading="lazy"
            draggable={false}
            onLoad={() => setLoaded(true)}
            onError={() => setLoaded(true)}
            style={focal ? { objectPosition: `${focal.x * 100}% ${focal.y * 100}%` } : undefined}
            className={`object-cover ${
                loaded
                    ? 'bg-[repeating-conic-gradient(var(--line)_0%_25%,transparent_0%_50%)] bg-[length:16px_16px]'
                    : 'skeleton'
            } ${className}`}
        />
    );
}

// useUploader sends files to the library one at a time, into the folder
// to names (by ID, or by path for a field's upload folder; the top level
// when neither), reports failures as toasts, and hands each new item to
// onUploaded.
export function useUploader(onUploaded: (item: MediaItem) => void, to: UploadTarget = {}) {
    const { folder, folderPath } = to;
    const paths = usePaths();
    const toast = useToast();
    const [pending, setPending] = useState(0);
    const done = useRef(onUploaded);
    done.current = onUploaded;

    const upload = useCallback(
        async (files: FileList | File[]) => {
            const list = Array.from(files);
            setPending((n) => n + list.length);
            for (const file of list) {
                try {
                    done.current(await uploadFile(paths.root, file, undefined, { folder, folderPath }));
                } catch (e) {
                    toast(e instanceof Error ? e.message : t('media.couldNotUpload', { name: file.name }), 'error');
                } finally {
                    setPending((n) => n - 1);
                }
            }
        },
        [paths.root, toast, folder, folderPath],
    );
    return { upload, pending };
}

// DropZone takes files dropped anywhere on its children.
export function DropZone({
    onFiles,
    disabled,
    children,
    className = '',
}: {
    onFiles: (files: FileList) => void;
    disabled?: boolean;
    children: ReactNode;
    className?: string;
}) {
    const [over, setOver] = useState(false);
    const depth = useRef(0);
    const hasFiles = (e: DragEvent) => e.dataTransfer.types.includes('Files');

    return (
        <div
            className={`relative ${className}`}
            onDragEnter={(e) => {
                if (disabled || !hasFiles(e)) {
                    return;
                }
                e.preventDefault();
                depth.current++;
                setOver(true);
            }}
            onDragOver={(e) => {
                if (!disabled && hasFiles(e)) {
                    e.preventDefault();
                }
            }}
            onDragLeave={() => {
                depth.current = Math.max(0, depth.current - 1);
                if (depth.current === 0) {
                    setOver(false);
                }
            }}
            onDrop={(e) => {
                if (disabled || !hasFiles(e)) {
                    return;
                }
                e.preventDefault();
                depth.current = 0;
                setOver(false);
                onFiles(e.dataTransfer.files);
            }}
        >
            {children}
            {over && (
                <div className="pointer-events-none absolute inset-2 z-30 grid place-items-center rounded-xl border-2 border-dashed border-accent bg-accent/10 text-[13px] font-medium text-accent">
                    <span className="flex items-center gap-2 rounded-md bg-surface px-3 py-2 shadow-pop">
                        <Upload className="size-4" aria-hidden />
                        {t('media.dropToUpload')}
                    </span>
                </div>
            )}
        </div>
    );
}

// UploadButton opens the file chooser.
export function UploadButton({
    onFiles,
    accept,
    multiple = true,
    pending,
    disabled,
    label = t('media.upload'),
    tone = 'secondary',
}: {
    onFiles: (files: FileList) => void;
    accept: string;
    multiple?: boolean;
    pending: number;
    disabled?: boolean;
    label?: string;
    tone?: 'primary' | 'secondary';
}) {
    const input = useRef<HTMLInputElement>(null);
    return (
        <>
            <input
                ref={input}
                type="file"
                hidden
                multiple={multiple}
                accept={accept}
                onChange={(e) => {
                    if (e.target.files && e.target.files.length > 0) {
                        onFiles(e.target.files);
                    }
                    e.target.value = '';
                }}
            />
            <Button tone={tone} size="sm" disabled={disabled} onClick={() => input.current?.click()}>
                {pending > 0 ? (
                    <Loader2 className="size-4 animate-spin" aria-hidden />
                ) : (
                    <Upload className="size-4" aria-hidden />
                )}
                {pending > 0 ? t('media.uploading', { count: pending }) : label}
            </Button>
        </>
    );
}

// MediaPickerDialog chooses one item of the library for a media field. It
// opens in the field's upload folder (ADR 0044), or at the top level, with
// the folder tree beside the files on wide screens, a breadcrumb, and the
// folders inside the one on view above its files. A search covers the
// folder and the folders inside it, or the whole library at the top level
// or with "Search the whole library", as the library page does. It can
// upload a new file, into the field's upload folder or else the folder on
// view, and greys out files the field does not take.
export function MediaPickerDialog({
    open,
    onClose,
    onPick,
    label,
    accept,
    typeFilter,
    libraryTypes,
    canUpload,
    uploadFolder,
    selected,
}: {
    open: boolean;
    onClose: () => void;
    onPick: (item: MediaItem) => void;
    label: string;
    accept: string[] | null;
    typeFilter: string;
    libraryTypes: string[];
    canUpload: boolean;
    // The path of the field's upload folder, such as "Covers".
    uploadFolder?: string;
    selected: string;
}) {
    const paths = usePaths();
    const [query, setQuery] = useState('');
    const [items, setItems] = useState<MediaItem[]>([]);
    const [total, setTotal] = useState(0);
    const [loading, setLoading] = useState(false);
    // The library's folders, null until they have arrived; the folder on
    // view (TOP for the top level); and whether a search inside it covers
    // the whole library.
    const [folders, setFolders] = useState<MediaFolders | null>(null);
    const [current, setCurrent] = useState(TOP);
    const [wide, setWide] = useState(false);
    // The first page is on its way: skeleton tiles after a moment. A new
    // search keeps the tiles on view, dimmed, until its own arrive.
    const skeleton = useDelayedFlag(loading && items.length === 0);
    const stale = useDelayedFlag(loading && items.length > 0);
    const searchBox = useRef<HTMLInputElement>(null);
    const uid = useId();

    // <dialog> focuses its first button when it opens; the search box is
    // where typing should go.
    useEffect(() => {
        if (open) {
            const frame = requestAnimationFrame(() => searchBox.current?.focus());
            return () => cancelAnimationFrame(frame);
        }
    }, [open]);

    // Each time it opens: the folders, then the field's upload folder, or
    // the top level while that folder has not been made yet.
    useEffect(() => {
        if (!open) {
            setFolders(null);
            setItems([]);
            setTotal(0);
            return;
        }
        const controller = new AbortController();
        fetchFolders(paths.root, controller.signal)
            .then((list) => {
                const loaded = list ?? { list: [], rootFiles: 0, maxDepth: 8 };
                setFolders(loaded);
                setCurrent(uploadFolder ? (folderByPath(loaded.list, uploadFolder)?.id ?? TOP) : TOP);
                setQuery('');
                setWide(false);
            })
            .catch(() => {});
        return () => controller.abort();
    }, [open, paths.root, uploadFolder]);

    const searching = query.trim() !== '';
    // The top level is the whole library, in every folder (ADR 0044, note
    // of 2026-12-15); a folder narrows it.
    const scope: LibraryScope = { folder: current, all: wide && searching && current !== TOP };
    const scopeKey = `${scope.folder}|${scope.all ? 1 : 0}`;

    useEffect(() => {
        if (!open || folders === null) {
            return;
        }
        const controller = new AbortController();
        setLoading(true);
        const [folder, all] = scopeKey.split('|');
        const timer = window.setTimeout(() => {
            searchLibrary(paths.root, query.trim(), typeFilter, 0, controller.signal, {
                folder: folder ?? '',
                all: all === '1',
            })
                .then((page) => {
                    setItems(page.data);
                    setTotal(page.total);
                    setLoading(false);
                })
                .catch(() => {});
        }, 150);
        return () => {
            controller.abort();
            window.clearTimeout(timer);
        };
    }, [open, folders, query, typeFilter, paths.root, scopeKey]);

    async function more() {
        setLoading(true);
        const page = await searchLibrary(paths.root, query.trim(), typeFilter, items.length, undefined, scope);
        setItems((list) => [...list, ...page.data]);
        setLoading(false);
    }

    function openFolder(id: string) {
        setCurrent(id);
        setWide(false);
    }

    const { upload, pending } = useUploader(
        (item) => {
            if (accepts(accept, item.mime_type)) {
                onPick(item);
                return;
            }
            // A file the field does not take stays on view, in the folder
            // it went to, which may have been made by this upload.
            void fetchFolders(paths.root).then((list) => list && setFolders(list));
            const to = item.folder?.id ?? TOP;
            if (to === current) {
                setItems((list) => [item, ...list]);
            } else {
                setCurrent(to);
            }
        },
        uploadFolder ? { folderPath: uploadFolder } : { folder: current || undefined },
    );

    const list = folders?.list ?? [];
    const hasFolders = list.length > 0;
    const here = list.find((f) => f.id === current);
    const inside = searching ? [] : childrenOf(list, current);
    const target = uploadFolder ? folderByPath(list, uploadFolder) : here;
    const title = t('media.choose', { label: label.toLowerCase() });
    const hrefFor = (id: string) => (id ? `${paths.media}?folder=${encodeURIComponent(id)}` : paths.media);

    return (
        <Dialog open={open} onClose={onClose} title={title} className="max-w-4xl">
            <DropZone onFiles={(f) => void upload(Array.from(f).slice(0, 1))} disabled={!canUpload}>
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-line px-4 py-3">
                    <h2 className="flex-1 text-[15px] font-semibold">{title}</h2>
                    {canUpload && (
                        <UploadButton
                            onFiles={(f) => void upload(Array.from(f).slice(0, 1))}
                            accept={acceptAttribute(accept, libraryTypes)}
                            multiple={false}
                            pending={pending}
                            label={t('media.uploadNew')}
                        />
                    )}
                    {canUpload && (uploadFolder || hasFolders) && (
                        <p className="w-full text-[12px] text-muted">
                            {uploadFolder && !target
                                ? t('media.picker.uploadsToNew', { folder: folderPathLabel(uploadFolder) })
                                : t('media.picker.uploadsTo', {
                                      folder: target ? folderPath(target.path) : t('media.folders.top'),
                                  })}
                        </p>
                    )}
                </div>
                <div className="flex min-h-0">
                    {hasFolders && (
                        <nav
                            aria-labelledby={`${uid}-folders`}
                            className="scrollbar-thin hidden max-h-[66vh] w-52 shrink-0 overflow-y-auto border-e border-line py-2 md:block"
                        >
                            <h3
                                id={`${uid}-folders`}
                                className="px-4 pt-1 pb-1.5 text-[12px] font-semibold tracking-wide text-subtle uppercase"
                            >
                                {t('media.folders.label')}
                            </h3>
                            {folders && (
                                <FolderTree folders={folders} current={current} onOpen={openFolder} hrefFor={hrefFor} />
                            )}
                        </nav>
                    )}
                    <div className="flex min-w-0 flex-1 flex-col">
                        {hasFolders && (
                            <PickerCrumbs
                                list={list}
                                current={current}
                                onOpen={(id) => {
                                    openFolder(id);
                                    searchBox.current?.focus();
                                }}
                            />
                        )}
                        <div className="flex flex-wrap items-center gap-x-3 border-b border-line px-4 focus-within:shadow-[inset_0_-2px_0_var(--accent)]">
                            <Search className="size-4 shrink-0 text-subtle" aria-hidden />
                            <input
                                ref={searchBox}
                                type="search"
                                aria-label={
                                    here && !wide
                                        ? t('media.picker.searchFolder', { folder: here.name })
                                        : t('media.searchLibrary')
                                }
                                placeholder={t('media.searchPlaceholder')}
                                value={query}
                                onChange={(e) => setQuery(e.target.value)}
                                className="h-10 min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-subtle"
                            />
                            {stale && <Loader2 className="size-4 shrink-0 animate-spin text-subtle" aria-hidden />}
                            {here && searching && (
                                <label className="flex items-center gap-2 py-2 text-[13px] text-muted">
                                    <input
                                        type="checkbox"
                                        checked={wide}
                                        onChange={(e) => setWide(e.target.checked)}
                                        className="size-4 accent-[var(--accent)]"
                                    />
                                    {t('media.folders.searchAll')}
                                </label>
                            )}
                        </div>
                        <p className="sr-only" aria-live="polite">
                            {skeleton || stale ? t('media.loading') : ''}
                        </p>
                        <div
                            aria-busy={loading || folders === null || undefined}
                            className="scrollbar-thin max-h-[60vh] min-h-64 overflow-y-auto p-3"
                        >
                            {inside.length > 0 && (
                                <ul aria-label={t('media.picker.foldersHere')} className="mb-3 flex flex-wrap gap-2">
                                    {inside.map((f) => (
                                        <li key={f.id}>
                                            <button
                                                type="button"
                                                onClick={() => openFolder(f.id)}
                                                className="flex h-8 max-w-56 items-center gap-1.5 rounded-md px-2.5 text-[13px] ring-1 ring-line hover:bg-hover hover:ring-line-strong key-visible:ring-2 key-visible:ring-accent focus-visible:outline-none"
                                            >
                                                <Folder className="size-4 shrink-0 text-subtle" aria-hidden />
                                                <span className="truncate">{f.name}</span>
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                            )}
                            {items.length === 0 && (loading || skeleton || folders === null) ? (
                                <TileSkeletons count={10} shown={skeleton} />
                            ) : items.length === 0 ? (
                                <p className="py-16 text-center text-[13px] text-muted">
                                    {searching
                                        ? t('media.pickerNoMatch')
                                        : here
                                          ? canUpload
                                              ? t('media.picker.folderEmptyUpload')
                                              : t('media.picker.folderEmpty')
                                          : canUpload
                                            ? t('media.pickerEmptyUpload')
                                            : t('media.pickerEmpty')}
                                </p>
                            ) : (
                                <ul
                                    aria-label={here ? here.name : t('media.folders.top')}
                                    className={`grid grid-cols-3 gap-2 transition-opacity sm:grid-cols-4 md:grid-cols-4 lg:grid-cols-5 ${stale ? 'opacity-55' : ''}`}
                                >
                                    {items.map((item) => {
                                        const fits = accepts(accept, item.mime_type);
                                        // The top level, or a search below the
                                        // folder on view, says where each file is.
                                        const where =
                                            (searching || current === TOP) &&
                                            hasFolders &&
                                            (item.folder?.id ?? TOP) !== current
                                                ? folderPath(item.folder?.path)
                                                : '';
                                        return (
                                            <li key={item.id}>
                                                <button
                                                    type="button"
                                                    disabled={!fits}
                                                    onClick={() => onPick(item)}
                                                    title={
                                                        fits
                                                            ? item.filename
                                                            : t('media.wrongType', {
                                                                  label,
                                                                  type: typeLabel(item.mime_type),
                                                              })
                                                    }
                                                    aria-pressed={item.id === selected}
                                                    className={`group block w-full overflow-hidden rounded-lg text-start ring-1 transition-shadow disabled:cursor-not-allowed disabled:opacity-40 ${
                                                        item.id === selected
                                                            ? 'ring-2 ring-accent'
                                                            : 'ring-line hover:ring-line-strong key-visible:ring-2 key-visible:ring-accent'
                                                    }`}
                                                >
                                                    <MediaThumb item={item} className="aspect-square w-full" />
                                                    <span className="block truncate px-2 pt-1.5 pb-1.5 text-[12px]">
                                                        {item.filename}
                                                    </span>
                                                    {where && (
                                                        <span className="-mt-1 block truncate px-2 pb-1.5 text-[11px] text-muted">
                                                            <span className="sr-only">
                                                                {t('media.picker.inFolder', { folder: where })}
                                                            </span>
                                                            <span aria-hidden="true">{where}</span>
                                                        </span>
                                                    )}
                                                </button>
                                            </li>
                                        );
                                    })}
                                </ul>
                            )}
                            {items.length < total && (
                                <div className="pt-3 text-center">
                                    <button
                                        type="button"
                                        onClick={() => void more()}
                                        className={buttonClass('ghost', 'sm')}
                                        disabled={loading}
                                    >
                                        {t('media.showMore', { count: total - items.length })}
                                    </button>
                                </div>
                            )}
                        </div>
                    </div>
                </div>
            </DropZone>
        </Dialog>
    );
}

// PickerCrumbs is the picker's breadcrumb: the top level, then each folder
// down to the one on view, which is the last and not a button.
function PickerCrumbs({
    list,
    current,
    onOpen,
}: {
    list: MediaFolder[];
    current: string;
    onOpen: (id: string) => void;
}) {
    const crumbs: { id: string; name: string }[] = [];
    const byId = new Map(list.map((f) => [f.id, f]));
    for (let at = byId.get(current); at && crumbs.length < 16; at = at.parent ? byId.get(at.parent) : undefined) {
        crumbs.unshift({ id: at.id, name: at.name });
    }
    crumbs.unshift({ id: TOP, name: t('media.folders.top') });
    return (
        <nav aria-label={t('media.folders.breadcrumb')} className="border-b border-line px-4 py-2">
            <ol className="flex min-w-0 flex-wrap items-center gap-1 text-[13px]">
                {crumbs.map((c, i) => (
                    <li key={c.id || 'top'} className="flex min-w-0 items-center gap-1">
                        {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-subtle" aria-hidden />}
                        {i === crumbs.length - 1 ? (
                            <span aria-current="location" className="truncate px-1 font-medium">
                                {c.name}
                            </span>
                        ) : (
                            <button
                                type="button"
                                onClick={() => onOpen(c.id)}
                                className="truncate rounded px-1 text-muted hover:text-fg hover:underline key-visible:ring-2 key-visible:ring-accent focus-visible:outline-none"
                            >
                                {c.name}
                            </button>
                        )}
                    </li>
                ))}
            </ol>
        </nav>
    );
}

// TileSkeletons has the shape of the picker's tiles: a square and a name
// under it. Before it is shown it keeps the room, unseen.
function TileSkeletons({ count, shown }: { count: number; shown: boolean }) {
    return (
        <ul
            aria-hidden="true"
            className={`grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 ${shown ? '' : 'invisible'}`}
        >
            {Array.from({ length: count }, (_, i) => (
                <li key={i} className="overflow-hidden rounded-lg ring-1 ring-line">
                    <Skeleton radius="none" className="aspect-square w-full" />
                    <SkeletonText className="px-2 py-1.5 text-[12px]" width={i % 2 ? '60%' : '80%'} />
                </li>
            ))}
        </ul>
    );
}

export function mediaSummary(item: MediaItem): string {
    const parts = [typeLabel(item.mime_type), formatBytes(item.size)];
    if (item.width && item.height) {
        parts.push(`${item.width}×${item.height}`);
    }
    return parts.join(' · ');
}
