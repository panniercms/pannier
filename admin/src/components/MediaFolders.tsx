import { router } from '@inertiajs/react';
import { ChevronDown, ChevronRight, Folder, FolderOpen, Library } from 'lucide-react';
import {
    useEffect,
    useId,
    useRef,
    useState,
    type CSSProperties,
    type DragEvent,
    type FormEvent,
    type KeyboardEvent,
    type ReactNode,
} from 'react';

import { Button, Dialog, Field, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { inlineArrow, isRtl } from '@/lib/direction';
import { formatList, formatNumber, t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { MediaFolder, MediaFolders } from '@/types';

// Folders in the media library (ADR 0044): the tree beside the files, the
// dialogs that create, rename, move and delete a folder, and the one that
// moves a file. Folders are virtual, so none of this changes a file's
// address.

// TOP is the library's top level, where files in no folder are.
export const TOP = '';

// folderPath writes a folder's names from the top level, or the library's
// name for the top level.
export function folderPath(path: string[] | undefined): string {
    return path && path.length > 0 ? path.join(' / ') : t('media.folders.top');
}

// libraryTotal is how many files the library holds, in every folder: what
// its top level lists.
export function libraryTotal(folders: MediaFolders): number {
    return folders.total ?? folders.list.reduce((n, f) => n + f.files, folders.rootFiles);
}

// childrenOf lists the folders directly inside parent (TOP for the top
// level), in the tree's order.
export function childrenOf(folders: MediaFolder[], parent: string): MediaFolder[] {
    return folders.filter((f) => (f.parent ?? TOP) === parent);
}

// subtreeOf returns the folder and every folder inside it.
export function subtreeOf(folders: MediaFolder[], id: string): Set<string> {
    const out = new Set([id]);
    for (let grew = true; grew;) {
        grew = false;
        for (const f of folders) {
            if (f.parent && out.has(f.parent) && !out.has(f.id)) {
                out.add(f.id);
                grew = true;
            }
        }
    }
    return out;
}

// ancestorsOf returns the folders above id, and the top level.
function ancestorsOf(folders: MediaFolder[], id: string): string[] {
    const out = [TOP];
    const byId = new Map(folders.map((f) => [f.id, f]));
    for (let at = byId.get(id)?.parent; at && !out.includes(at); at = byId.get(at)?.parent) {
        out.push(at);
    }
    return out;
}

// folderHeight is how many levels a folder and those inside it take: 1 for
// a folder with no folders inside.
export function folderHeight(folders: MediaFolder[], folder: MediaFolder): number {
    const subtree = subtreeOf(folders, folder.id);
    return Math.max(1, ...folders.filter((f) => subtree.has(f.id)).map((f) => f.path.length - folder.path.length + 1));
}

// --- Drag and drop (ADR 0044, phase 2) --------------------------------------
//
// Files and folders are dragged onto a folder in the tree or the breadcrumb
// with the platform's drag and drop. Every drag has a keyboard and
// single-pointer alternative (WCAG 2.5.7): "Move to…" on a selection of
// files, and on a folder in its menu.

// MediaDrag is what is being dragged in this window: files, with the
// folders they come from, or a folder.
export type MediaDrag = { kind: 'files'; ids: string[]; from: string[] } | { kind: 'folder'; folder: MediaFolder };

// The drag lives here rather than in the event: while a drag is over a
// target, the browser hides its data, and the target must know what it is.
let dragging: MediaDrag | null = null;

const dragType = 'application/x-pannier-media';

// startDrag begins dragging files or a folder. Only the library's own type
// goes with it, so dropping it on the search box or another app does
// nothing. Several files show how many as the drag image.
export function startDrag(e: DragEvent, drag: MediaDrag, label?: string) {
    dragging = drag;
    e.dataTransfer.clearData();
    e.dataTransfer.setData(dragType, drag.kind);
    e.dataTransfer.effectAllowed = 'move';
    if (label) {
        const ghost = document.createElement('div');
        ghost.textContent = label;
        ghost.className =
            'fixed -top-96 start-0 rounded-md bg-surface px-3 py-1.5 text-[13px] font-medium text-fg shadow-pop ring-1 ring-line';
        document.body.append(ghost);
        e.dataTransfer.setDragImage(ghost, 12, 12);
        window.setTimeout(() => ghost.remove());
    }
}

// endDrag forgets the drag, dropped or not.
export function endDrag() {
    dragging = null;
}

// FolderDrop is what a folder in the tree or the breadcrumb does with a
// drag: whether it takes it there, and taking it.
export interface FolderDrop {
    accepts: (drag: MediaDrag, target: string) => boolean;
    onDrop: (drag: MediaDrag, target: string) => void;
}

// useDropTarget makes an element a place to drop files and folders into
// the folder target (TOP for the top level). over is true while a drag
// it takes is over it.
export function useDropTarget(target: string, drop: FolderDrop | undefined) {
    const [over, setOver] = useState(false);
    const takes = (e: DragEvent) =>
        !!drop && !!dragging && e.dataTransfer.types.includes(dragType) && drop.accepts(dragging, target);
    const props = drop
        ? {
              onDragEnter: (e: DragEvent) => {
                  if (takes(e)) {
                      e.preventDefault();
                      setOver(true);
                  }
              },
              onDragOver: (e: DragEvent) => {
                  if (takes(e)) {
                      e.preventDefault();
                      e.dataTransfer.dropEffect = 'move';
                  }
              },
              onDragLeave: (e: DragEvent) => {
                  if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                      setOver(false);
                  }
              },
              onDrop: (e: DragEvent) => {
                  setOver(false);
                  if (!takes(e) || !dragging) {
                      return;
                  }
                  e.preventDefault();
                  const drag = dragging;
                  dragging = null;
                  drop.onDrop(drag, target);
              },
          }
        : {};
    return { over, props };
}

// dropClass marks a folder a drag would go into.
export const dropClass = 'bg-accent/10 text-fg ring-2 ring-accent ring-inset';

interface Row {
    id: string;
    folder?: MediaFolder;
    parent: string | null;
    level: number;
    posinset: number;
    setsize: number;
    children: number;
}

// FolderTree is the library's folders as the WAI-ARIA tree pattern: one Tab
// stop, the up and down arrows move, right and left open and close a
// folder or go to its first folder or its parent, Home and End go to the
// ends, a letter goes to the next folder that starts with it, and Enter or
// Space shows the folder's files. The folder on view is selected, and its
// parents start open.
export function FolderTree({
    folders,
    current,
    onOpen,
    hrefFor,
    drop,
}: {
    folders: MediaFolders;
    // The folder on view, TOP for the top level.
    current: string;
    onOpen: (id: string) => void;
    hrefFor: (id: string) => string;
    // Files and folders may be dropped on a folder, and folders dragged,
    // when the user may move them.
    drop?: FolderDrop;
}) {
    const uid = useId();
    const list = folders.list;
    const [expanded, setExpanded] = useState<Set<string>>(() => new Set(ancestorsOf(list, current)));
    const [focused, setFocused] = useState<string | null>(null);

    // Moving to a folder by its link or breadcrumb opens the folders above
    // it.
    useEffect(() => {
        setExpanded((e) => {
            const need = ancestorsOf(list, current).filter((id) => !e.has(id));
            return need.length ? new Set([...e, ...need]) : e;
        });
    }, [current, list]);

    const rows: Row[] = [];
    const topChildren = childrenOf(list, TOP);
    rows.push({ id: TOP, parent: null, level: 1, posinset: 1, setsize: 1, children: topChildren.length });
    const walk = (parent: string, level: number) => {
        const kids = childrenOf(list, parent);
        kids.forEach((folder, i) => {
            const children = childrenOf(list, folder.id).length;
            rows.push({ id: folder.id, folder, parent, level, posinset: i + 1, setsize: kids.length, children });
            if (expanded.has(folder.id)) {
                walk(folder.id, level + 1);
            }
        });
    };
    if (expanded.has(TOP)) {
        walk(TOP, 2);
    }

    const active = focused !== null && rows.some((r) => r.id === focused) ? focused : current;
    const tabStop = rows.some((r) => r.id === active) ? active : TOP;
    const rowId = (id: string) => `folder-${uid}-${id || 'top'}`;

    function focusRow(id: string | undefined) {
        if (id === undefined) {
            return;
        }
        setFocused(id);
        requestAnimationFrame(() => document.getElementById(rowId(id))?.focus());
    }

    function toggle(id: string, open: boolean) {
        setExpanded((e) => {
            const next = new Set(e);
            if (open) {
                next.add(id);
            } else {
                next.delete(id);
            }
            return next;
        });
    }

    const nameOf = (row: Row) => row.folder?.name ?? t('media.folders.top');

    // A folder dropped into another shows where it went: that one opens.
    const treeDrop: FolderDrop | undefined = drop && {
        accepts: drop.accepts,
        onDrop: (drag, target) => {
            drop.onDrop(drag, target);
            if (drag.kind === 'folder') {
                toggle(target, true);
            }
        },
    };

    function onKeyDown(e: KeyboardEvent<HTMLLIElement>, row: Row) {
        if (e.target !== e.currentTarget || e.altKey || e.ctrlKey || e.metaKey) {
            return;
        }
        const at = rows.findIndex((r) => r.id === row.id);
        const open = expanded.has(row.id);
        const handled = () => {
            e.preventDefault();
            e.stopPropagation();
        };
        // Right to left, the left arrow opens and goes in, the right one out.
        switch (inlineArrow(e.key, isRtl(e.currentTarget))) {
            case 'ArrowDown':
                handled();
                focusRow(rows[at + 1]?.id);
                return;
            case 'ArrowUp':
                handled();
                focusRow(rows[at - 1]?.id);
                return;
            case 'Home':
                handled();
                focusRow(rows[0]?.id);
                return;
            case 'End':
                handled();
                focusRow(rows[rows.length - 1]?.id);
                return;
            case 'ArrowRight':
                handled();
                if (row.children > 0) {
                    if (open) {
                        focusRow(rows[at + 1]?.id);
                    } else {
                        toggle(row.id, true);
                    }
                }
                return;
            case 'ArrowLeft':
                handled();
                if (row.children > 0 && open) {
                    toggle(row.id, false);
                } else if (row.parent !== null) {
                    focusRow(row.parent);
                }
                return;
            case 'Enter':
            case ' ':
                handled();
                onOpen(row.id);
                return;
        }
        // Type to go to the next folder whose name starts with the letter.
        if (e.key.length === 1 && /\S/.test(e.key)) {
            const letter = e.key.toLocaleLowerCase();
            const order = [...rows.slice(at + 1), ...rows.slice(0, at + 1)];
            const match = order.find((r) => nameOf(r).toLocaleLowerCase().startsWith(letter));
            if (match) {
                handled();
                focusRow(match.id);
            }
        }
    }

    return (
        <ul role="tree" aria-label={t('media.folders.tree')} className="py-1">
            {rows.map((row) => {
                const open = expanded.has(row.id);
                const selected = row.id === current;
                // The top level lists every file, so it counts them all.
                const files = row.folder ? row.folder.files : libraryTotal(folders);
                const Icon = row.folder ? (selected ? FolderOpen : Folder) : Library;
                return (
                    <li
                        key={row.id || 'top'}
                        id={rowId(row.id)}
                        role="treeitem"
                        aria-level={row.level}
                        aria-posinset={row.posinset}
                        aria-setsize={row.setsize}
                        aria-expanded={row.children > 0 ? open : undefined}
                        aria-selected={selected}
                        tabIndex={row.id === tabStop ? 0 : -1}
                        data-folder-id={row.id}
                        onFocus={(e) => {
                            if (e.target === e.currentTarget) {
                                setFocused(row.id);
                            }
                        }}
                        onKeyDown={(e) => onKeyDown(e, row)}
                        className="outline-none [&:focus-visible>div]:ring-2 [&:focus-visible>div]:ring-accent [&:focus-visible>div]:ring-inset"
                    >
                        <DropRow
                            target={row.id}
                            drop={treeDrop}
                            folder={drop ? row.folder : undefined}
                            className={`mx-1.5 flex h-8 items-center gap-1 rounded-md pe-2 text-[13px] ${
                                selected ? 'bg-hover font-medium text-fg' : 'text-muted hover:bg-hover hover:text-fg'
                            }`}
                            style={{ paddingInlineStart: `${(row.level - 1) * 14 + 2}px` }}
                        >
                            <button
                                type="button"
                                tabIndex={-1}
                                aria-hidden="true"
                                disabled={row.children === 0}
                                onClick={() => toggle(row.id, !open)}
                                className="grid size-6 shrink-0 place-items-center rounded text-subtle hover:text-fg disabled:invisible"
                            >
                                {open ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
                            </button>
                            <a
                                href={hrefFor(row.id)}
                                tabIndex={-1}
                                draggable={false}
                                onClick={(e) => {
                                    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) {
                                        return;
                                    }
                                    e.preventDefault();
                                    setFocused(row.id);
                                    onOpen(row.id);
                                }}
                                className="flex min-w-0 flex-1 items-center gap-1.5"
                            >
                                <Icon className="size-4 shrink-0 opacity-70" aria-hidden />
                                <span className="truncate">{nameOf(row)}</span>
                            </a>
                            {files > 0 && (
                                <span className="shrink-0 text-[11px] text-subtle tabular-nums">
                                    <span aria-hidden="true">{formatNumber(files)}</span>
                                    <span className="sr-only">{t('media.folders.fileCount', { count: files })}</span>
                                </span>
                            )}
                        </DropRow>
                    </li>
                );
            })}
        </ul>
    );
}

// DropRow is a folder's row in the tree: a place to drop files and
// folders, and, for a folder the user may move, something to drag.
function DropRow({
    target,
    drop,
    folder,
    className,
    style,
    children,
}: {
    target: string;
    drop: FolderDrop | undefined;
    folder: MediaFolder | undefined;
    className: string;
    style: CSSProperties;
    children: ReactNode;
}) {
    const { over, props } = useDropTarget(target, drop);
    return (
        <div
            {...props}
            draggable={folder ? true : undefined}
            onDragStart={folder ? (e) => startDrag(e, { kind: 'folder', folder }) : undefined}
            onDragEnd={folder ? endDrag : undefined}
            className={`${className} ${over ? dropClass : ''}`}
            style={style}
        >
            {children}
        </div>
    );
}

// FolderSelect chooses a folder by its path, or the top level. Folders in
// exclude cannot be chosen, nor, with height, those where a folder that
// many levels tall would nest too deep.
export function FolderSelect({
    id,
    folders,
    value,
    onChange,
    exclude,
    height = 0,
    describedBy: described,
    invalid,
    disabled,
}: {
    id: string;
    folders: MediaFolders;
    value: string;
    onChange: (id: string) => void;
    exclude?: Set<string>;
    height?: number;
    describedBy?: string;
    invalid?: boolean;
    disabled?: boolean;
}) {
    return (
        <select
            id={id}
            value={value}
            disabled={disabled}
            onChange={(e) => onChange(e.target.value)}
            aria-describedby={described}
            aria-invalid={invalid || undefined}
            className={inputClass}
        >
            <option value={TOP}>{t('media.folders.topOption')}</option>
            {folders.list
                .filter((f) => !exclude?.has(f.id))
                .map((f) => {
                    const tooDeep = height > 0 && f.path.length + height > folders.maxDepth;
                    return (
                        <option key={f.id} value={f.id} disabled={tooDeep}>
                            {tooDeep
                                ? t('media.folders.optionTooDeep', { path: folderPath(f.path) })
                                : folderPath(f.path)}
                        </option>
                    );
                })}
        </select>
    );
}

// useFolderRequest sends one change to a folder or a file and keeps its
// field errors for the dialog that asked.
function useFolderRequest() {
    const [busy, setBusy] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    function send(
        method: 'post' | 'patch' | 'delete',
        url: string,
        data: Record<string, string | null>,
        onDone: () => void,
        form?: HTMLFormElement | null,
    ) {
        const options = {
            preserveScroll: true,
            preserveState: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
            onSuccess: (page: { props: unknown }) => {
                if ((page.props as { flash?: { error?: string } }).flash?.error) {
                    return;
                }
                setErrors({});
                onDone();
            },
            onError: (errs: Record<string, string>) => {
                setErrors(errs);
                focusFirstInvalid(form ?? null);
            },
        };
        if (method === 'delete') {
            router.delete(url, options);
        } else {
            router[method](url, data, options);
        }
    }
    return { busy, errors, setErrors, send };
}

function DialogFooter({
    onClose,
    busy,
    confirm,
    tone,
}: {
    onClose: () => void;
    busy: boolean;
    confirm: string;
    tone?: 'danger';
}) {
    return (
        <div className="flex flex-wrap justify-end gap-2 border-t border-line bg-raised px-5 py-3">
            <Button tone="secondary" type="button" onClick={onClose} disabled={busy}>
                {t('common.cancel')}
            </Button>
            <Button type="submit" tone={tone} disabled={busy}>
                {confirm}
            </Button>
        </div>
    );
}

// FolderNameDialog creates a folder inside parent, or renames folder.
export function FolderNameDialog({
    folders,
    parent,
    folder,
    onClose,
}: {
    folders: MediaFolders;
    parent: string;
    folder?: MediaFolder;
    onClose: () => void;
}) {
    const paths = usePaths();
    const id = useId();
    const formRef = useRef<HTMLFormElement>(null);
    const [name, setName] = useState(folder?.name ?? '');
    const { busy, errors, send } = useFolderRequest();
    const where = folders.list.find((f) => f.id === parent);
    const title = folder
        ? t('media.folders.renameTitle', { name: folder.name })
        : t('media.folders.newTitle', { folder: folderPath(where?.path) });
    const error = errors.name ?? errors.parent;

    function submit(e: FormEvent) {
        e.preventDefault();
        if (busy) {
            return;
        }
        if (folder) {
            send('patch', `${paths.mediaFolders}/${folder.id}`, { name }, onClose, formRef.current);
        } else {
            send('post', paths.mediaFolders, { name, parent: parent || null }, onClose, formRef.current);
        }
    }

    return (
        <Dialog open onClose={onClose} title={title}>
            <form ref={formRef} onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <Field
                        id={`${id}-name`}
                        label={t('media.folders.name')}
                        help={t('media.folders.nameHelp')}
                        error={error}
                    >
                        <input
                            id={`${id}-name`}
                            type="text"
                            required
                            autoFocus
                            maxLength={100}
                            value={name}
                            onChange={(e) => setName(e.target.value)}
                            aria-describedby={describedBy(`${id}-name`, 'help', error)}
                            aria-invalid={error ? true : undefined}
                            className={inputClass}
                        />
                    </Field>
                </div>
                <DialogFooter
                    onClose={onClose}
                    busy={busy}
                    confirm={folder ? t('media.folders.renameConfirm') : t('media.folders.create')}
                />
            </form>
        </Dialog>
    );
}

// MoveFolderDialog puts a folder inside another, or at the top level.
export function MoveFolderDialog({
    folders,
    folder,
    onClose,
}: {
    folders: MediaFolders;
    folder: MediaFolder;
    onClose: () => void;
}) {
    const paths = usePaths();
    const id = useId();
    const formRef = useRef<HTMLFormElement>(null);
    const [parent, setParent] = useState(folder.parent ?? TOP);
    const { busy, errors, send } = useFolderRequest();
    const title = t('media.folders.moveTitle', { name: folder.name });
    const error = errors.parent ?? errors.name;
    const subtree = subtreeOf(folders.list, folder.id);
    // How many levels the folder and those inside it take.
    const height = folderHeight(folders.list, folder);

    function submit(e: FormEvent) {
        e.preventDefault();
        if (busy) {
            return;
        }
        if (parent === (folder.parent ?? TOP)) {
            onClose();
            return;
        }
        send('patch', `${paths.mediaFolders}/${folder.id}`, { parent: parent || null }, onClose, formRef.current);
    }

    return (
        <Dialog open onClose={onClose} title={title}>
            <form ref={formRef} onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <Field
                        id={`${id}-to`}
                        label={t('media.folders.destination')}
                        help={t('media.folders.moveHelp')}
                        error={error}
                    >
                        <FolderSelect
                            id={`${id}-to`}
                            folders={folders}
                            value={parent}
                            onChange={setParent}
                            exclude={subtree}
                            height={height}
                            describedBy={describedBy(`${id}-to`, 'help', error)}
                            invalid={!!error}
                        />
                    </Field>
                </div>
                <DialogFooter onClose={onClose} busy={busy} confirm={t('media.folders.moveConfirm')} />
            </form>
        </Dialog>
    );
}

// DeleteFolderDialog deletes an empty folder. A folder with files or
// folders inside says how many and offers to move them to its parent and
// delete it; files are never deleted with a folder.
export function DeleteFolderDialog({
    folders,
    folder,
    onClose,
}: {
    folders: MediaFolders;
    folder: MediaFolder;
    onClose: () => void;
}) {
    const paths = usePaths();
    const { busy, send } = useFolderRequest();
    const inside = childrenOf(folders.list, folder.id).length;
    const empty = folder.files === 0 && inside === 0;
    const parent = folders.list.find((f) => f.id === folder.parent);
    const title = t('media.folders.deleteTitle', { name: folder.name });
    const contents = formatList(
        [
            folder.files > 0 ? t('media.folders.files', { count: folder.files }) : '',
            inside > 0 ? t('media.folders.subfolders', { count: inside }) : '',
        ].filter(Boolean),
    );

    function submit(e: FormEvent) {
        e.preventDefault();
        if (!busy) {
            send('delete', `${paths.mediaFolders}/${folder.id}${empty ? '' : '?move=1'}`, {}, onClose);
        }
    }

    return (
        <Dialog open onClose={onClose} title={title}>
            <form onSubmit={submit}>
                <div className="space-y-2 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <div className="space-y-2 text-[13px] text-muted">
                        {empty ? (
                            <p>{t('media.folders.deleteEmptyBody')}</p>
                        ) : (
                            <>
                                <p>{t('media.folders.notEmpty', { name: folder.name, contents })}</p>
                                <p>{t('media.folders.moveUpBody', { parent: folderPath(parent?.path) })}</p>
                            </>
                        )}
                    </div>
                </div>
                <DialogFooter
                    onClose={onClose}
                    busy={busy}
                    tone="danger"
                    confirm={empty ? t('media.folders.deleteConfirm') : t('media.folders.moveUpDelete')}
                />
            </form>
        </Dialog>
    );
}

// MoveFileDialog moves one file to another folder. Its address does not
// change.
export function MoveFileDialog({
    folders,
    itemId,
    filename,
    folder,
    query,
    onClose,
}: {
    folders: MediaFolders;
    itemId: string;
    filename: string;
    // The folder it is in now, TOP for the top level.
    folder: string;
    // The library's query string, so the page stays where it was.
    query: string;
    onClose: () => void;
}) {
    const paths = usePaths();
    const id = useId();
    const formRef = useRef<HTMLFormElement>(null);
    const [to, setTo] = useState(folder);
    const { busy, errors, send } = useFolderRequest();
    const title = t('media.moveFileTitle', { filename });
    const error = errors.folder;

    function submit(e: FormEvent) {
        e.preventDefault();
        if (busy) {
            return;
        }
        if (to === folder) {
            onClose();
            return;
        }
        send('patch', `${paths.media}/${itemId}${query}`, { folder: to || null }, onClose, formRef.current);
    }

    return (
        <Dialog open onClose={onClose} title={title}>
            <form ref={formRef} onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <Field
                        id={`${id}-to`}
                        label={t('media.folders.destination')}
                        help={t('media.moveFileHelp')}
                        error={error}
                    >
                        <FolderSelect
                            id={`${id}-to`}
                            folders={folders}
                            value={to}
                            onChange={setTo}
                            describedBy={describedBy(`${id}-to`, 'help', error)}
                            invalid={!!error}
                        />
                    </Field>
                </div>
                <DialogFooter onClose={onClose} busy={busy} confirm={t('media.moveFileConfirm')} />
            </form>
        </Dialog>
    );
}

// MoveFilesDialog moves the selected files to another folder, or the top
// level, at once: one request, one transaction. It is also the keyboard's
// way to do what dragging files onto a folder does (WCAG 2.5.7).
export function MoveFilesDialog({
    folders,
    ids,
    folder,
    query,
    onClose,
    onMoved,
}: {
    folders: MediaFolders;
    ids: string[];
    // The folder on view, which the choice starts at, TOP for the top level.
    folder: string;
    // The library's query string, so the page stays where it was.
    query: string;
    onClose: () => void;
    onMoved: () => void;
}) {
    const paths = usePaths();
    const id = useId();
    const formRef = useRef<HTMLFormElement>(null);
    const [to, setTo] = useState(folder);
    const [busy, setBusy] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const title = t('media.moveFilesTitle', { count: ids.length });
    const error = errors.folder ?? errors.ids;

    function submit(e: FormEvent) {
        e.preventDefault();
        if (busy) {
            return;
        }
        router.post(
            `${paths.media}/move${query}`,
            { ids, folder: to || null },
            {
                preserveScroll: true,
                preserveState: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: (page) => {
                    if ((page.props as { flash?: { error?: string } }).flash?.error) {
                        return;
                    }
                    onMoved();
                },
                onError: (errs) => {
                    setErrors(errs);
                    focusFirstInvalid(formRef.current);
                },
            },
        );
    }

    return (
        <Dialog open onClose={onClose} title={title}>
            <form ref={formRef} onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <Field
                        id={`${id}-to`}
                        label={t('media.folders.destination')}
                        help={t('media.moveFilesHelp')}
                        error={error}
                    >
                        <FolderSelect
                            id={`${id}-to`}
                            folders={folders}
                            value={to}
                            onChange={setTo}
                            describedBy={describedBy(`${id}-to`, 'help', error)}
                            invalid={!!error}
                        />
                    </Field>
                </div>
                <DialogFooter
                    onClose={onClose}
                    busy={busy}
                    confirm={t('media.moveFilesConfirm', { count: ids.length })}
                />
            </form>
        </Dialog>
    );
}
