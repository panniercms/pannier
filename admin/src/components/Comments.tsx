import { Check, CornerDownRight, MessageSquare, MessageSquarePlus, RotateCcw } from 'lucide-react';
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';

import {
    CommentError,
    mentionsIn,
    splitMentions,
    useCommentsHere,
    type CommentItem,
    type CommentsAPI,
    type Mention,
    type Thread,
} from '@/lib/comments';
import { useDelayedFlag } from '@/lib/delayed';
import { formatDate, timeAgo } from '@/lib/format';
import { t } from '@/lib/i18n';
import { isMac, modKey } from '@/lib/keys';

import { useToast } from './Toasts';
import { Avatar, Button, ConfirmDialog, EmptyState, SkeletonText, inputClass } from './ui';

// Comments in the editor (ADR 0031, phase 3a). The details rail has a
// Comments view: a box to start a conversation, about the whole document or
// one of its fields, and the conversations, open or resolved, each with its
// replies. A field with open conversations shows how many beside its label;
// the count opens them, and on hover a button starts one. ⌘⌥M (Ctrl+Alt+M)
// starts one about the field the cursor is in.
//
// A mention is "@" and a person's name. Typing "@" offers the people who may
// read the document (the arrow keys choose, Enter or Tab takes, Escape
// closes; the text area points at the choice with aria-activedescendant, and
// a status says how many there are); the ones still named in the text when it is sent are told.

// commentShortcut is the shortcut that comments on the focused field, for
// aria-keyshortcuts.
export const commentShortcut = isMac ? 'Meta+Alt+M' : 'Control+Alt+M';
export const commentShortcutLabel = isMac ? `${modKey}⌥M` : `${modKey}+Alt+M`;

// CommentMarker sits at the end of a field's label row. With open
// conversations about the field it is a count that opens them; otherwise,
// for someone who may comment, a button that shows on hover and starts one.
// The keyboard reaches the count with Tab and starts one with the shortcut,
// so the quiet button adds no Tab stop to every field.
//
// Where it goes: "corner", the top right of the field's box, for a field
// whose label row has nothing at its end; "row", in the flow of a label row
// that has an action of its own at its end (Expand all on a group or blocks
// field, a yes/no field's switch), so it sits beside the action, never over
// it; "title", beside the document's title, where it only counts.
export type MarkerPlace = 'corner' | 'row' | 'title';

export function CommentMarker({ path, place: at = 'corner' }: { path: string; place?: MarkerPlace }) {
    const here = useCommentsHere();
    if (!here) {
        return null;
    }
    const count = here.counts[path] ?? 0;
    const label = here.label(path);
    const place = at === 'corner' ? 'absolute top-0 end-0 z-[1]' : 'relative shrink-0';
    if (count > 0) {
        return (
            <button
                type="button"
                onClick={() => here.open(path)}
                aria-label={t('comments.fieldCount', { count, field: label })}
                title={t('comments.fieldCount', { count, field: label })}
                className={`${place} inline-flex h-6 items-center gap-1 rounded-md bg-accent-soft px-1.5 text-[12px] font-medium text-accent-text transition-colors hover:bg-hover`}
            >
                <MessageSquare className="size-3.5" aria-hidden />
                <span className="tabular-nums">{count}</span>
            </button>
        );
    }
    // The title starts a conversation from the rail or the shortcut: its
    // heading has no label row to put a button in.
    if (!here.canComment || at === 'title') {
        return null;
    }
    return (
        <button
            type="button"
            tabIndex={-1}
            onClick={() => here.start(path)}
            aria-label={t('comments.startOn', { field: label })}
            aria-keyshortcuts={commentShortcut}
            title={t('comments.startOnHint', { field: label, keys: commentShortcutLabel })}
            className={`${place} grid size-6 place-items-center rounded-md text-subtle opacity-0 transition-opacity group-focus-within/field:opacity-100 group-hover/field:opacity-100 hover:bg-hover hover:text-fg focus-visible:opacity-100`}
        >
            <MessageSquarePlus className="size-3.5" aria-hidden />
        </button>
    );
}

// --- Writing ----------------------------------------------------------------

// mentionQuery finds the "@name" being typed before the caret, if any.
function mentionQuery(text: string, caret: number): { at: number; query: string } | null {
    const before = text.slice(0, caret);
    const at = before.lastIndexOf('@');
    if (at < 0 || (at > 0 && !/\s/.test(before[at - 1] ?? ''))) {
        return null;
    }
    const query = before.slice(at + 1);
    if (query.length > 40 || /\n/.test(query) || /\s\s/.test(query)) {
        return null;
    }
    return { at, query };
}

interface MentionInputProps {
    id: string;
    label: string;
    value: string;
    onChange: (value: string) => void;
    mentions: Mention[];
    onMention: (m: Mention) => void;
    people: (q: string) => Promise<Mention[]>;
    onSubmit: () => void;
    error?: string;
    placeholder?: string;
    autoFocus?: boolean;
    disabled?: boolean;
}

// MentionInput is the text of a comment, with the mention picker.
export function MentionInput(props: MentionInputProps) {
    const { id, value, onChange, people, onMention, onSubmit, error } = props;
    const area = useRef<HTMLTextAreaElement>(null);
    const listId = useId();
    const [query, setQuery] = useState<{ at: number; query: string } | null>(null);
    const [options, setOptions] = useState<Mention[]>([]);
    const [active, setActive] = useState(0);
    const open = query !== null && options.length > 0;

    useEffect(() => {
        if (props.autoFocus) {
            area.current?.focus();
        }
        // Focus once, when it appears.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    useEffect(() => {
        if (query === null) {
            setOptions([]);
            return;
        }
        let stale = false;
        const timer = window.setTimeout(() => {
            people(query.query)
                .then((list) => {
                    if (!stale) {
                        setOptions(list);
                        setActive(0);
                    }
                })
                .catch(() => !stale && setOptions([]));
        }, 120);
        return () => {
            stale = true;
            window.clearTimeout(timer);
        };
    }, [query, people]);

    function follow(text: string) {
        const caret = area.current?.selectionStart ?? text.length;
        setQuery(mentionQuery(text, caret));
    }

    function take(m: Mention) {
        if (!query) {
            return;
        }
        const caret = query.at + 1 + query.query.length;
        const next = `${value.slice(0, query.at)}@${m.name} ${value.slice(caret)}`;
        onChange(next);
        onMention(m);
        setQuery(null);
        const at = query.at + m.name.length + 2;
        requestAnimationFrame(() => {
            area.current?.focus();
            area.current?.setSelectionRange(at, at);
        });
    }

    function onKeyDown(e: ReactKeyboardEvent<HTMLTextAreaElement>) {
        if (open) {
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                e.preventDefault();
                const step = e.key === 'ArrowDown' ? 1 : -1;
                setActive((i) => (i + step + options.length) % options.length);
                return;
            }
            if ((e.key === 'Enter' && !e.metaKey && !e.ctrlKey) || e.key === 'Tab') {
                const m = options[active];
                if (m) {
                    e.preventDefault();
                    take(m);
                }
                return;
            }
            if (e.key === 'Escape') {
                // The picker takes Escape, not the rail around it.
                e.preventDefault();
                e.stopPropagation();
                setQuery(null);
                return;
            }
        }
        if (e.key === 'Enter' && (isMac ? e.metaKey : e.ctrlKey)) {
            e.preventDefault();
            onSubmit();
        }
    }

    const describedBy = error ? `${id}-error` : `${id}-hint`;
    return (
        <div className="relative">
            <label htmlFor={id} className="sr-only">
                {props.label}
            </label>
            <textarea
                ref={area}
                id={id}
                rows={3}
                value={value}
                disabled={props.disabled}
                placeholder={props.placeholder}
                aria-autocomplete="list"
                aria-controls={listId}
                aria-activedescendant={open ? `${listId}-${active}` : undefined}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy}
                aria-keyshortcuts={isMac ? 'Meta+Enter' : 'Control+Enter'}
                onChange={(e) => {
                    onChange(e.target.value);
                    follow(e.target.value);
                }}
                onKeyDown={onKeyDown}
                onClick={() => follow(value)}
                onBlur={() => window.setTimeout(() => setQuery(null), 150)}
                className={`${inputClass} min-h-[4.5rem] resize-y text-[13px]`}
            />
            <ul
                id={listId}
                role="listbox"
                aria-label={t('comments.mentionPeople')}
                hidden={!open}
                className="absolute inset-x-0 top-full z-20 mt-1 max-h-56 overflow-y-auto rounded-lg bg-surface p-1 shadow-pop"
            >
                {options.map((m, i) => (
                    <li
                        key={m.id}
                        id={`${listId}-${i}`}
                        role="option"
                        aria-selected={i === active}
                        onMouseDown={(e) => {
                            e.preventDefault();
                            take(m);
                        }}
                        onMouseEnter={() => setActive(i)}
                        className={`flex h-8 cursor-pointer items-center gap-2 rounded-md px-2 text-[13px] ${
                            i === active ? 'bg-accent-soft text-accent-text' : ''
                        }`}
                    >
                        <Avatar name={m.name} size="sm" />
                        <span className="truncate">{m.name}</span>
                    </li>
                ))}
            </ul>
            {/* A textarea cannot be a combobox, so a status says the list is there. */}
            <span role="status" className="sr-only">
                {open ? t('comments.mentionCount', { count: options.length }) : ''}
            </span>
            {error ? (
                <p id={`${id}-error`} className="mt-1 text-[12px] text-danger">
                    {error}
                </p>
            ) : (
                <p id={`${id}-hint`} className="mt-1 text-[12px] text-subtle">
                    {t('comments.hint', { keys: `${modKey}${isMac ? '' : '+'}↵` })}
                </p>
            )}
        </div>
    );
}

// useDraft is the text of a comment being written and the people it
// mentions.
function useDraft(initial = '', initialMentions: Mention[] = []) {
    const [body, setBody] = useState(initial);
    const [mentions, setMentions] = useState<Mention[]>(initialMentions);
    return {
        body,
        setBody,
        mentions,
        mention: (m: Mention) => setMentions((all) => (all.some((x) => x.id === m.id) ? all : [...all, m])),
        ids: () => mentionsIn(body, mentions),
        clear: () => {
            setBody('');
            setMentions([]);
        },
    };
}

// --- The rail's view ----------------------------------------------------------

export interface CommentsViewProps {
    api: CommentsAPI;
    threads: Thread[];
    state: 'idle' | 'loading' | 'ready' | 'failed';
    onPut: (thread: Thread) => void;
    onDrop: (threadId: string, commentId: string) => void;
    onRetry: () => void;
    // The signed-in user's ID: their comments may be edited.
    me: string;
    canComment: boolean;
    // May delete anyone's comments (update on the collection).
    canModerate: boolean;
    // The fields a conversation may be about, in the form's order.
    fields: { path: string; label: string }[];
    label: (path: string) => string;
    // Whether the field at path is in the form now.
    exists: (path: string) => boolean;
    onGo: (path: string) => void;
    // A field to start a conversation about, from its label or the
    // shortcut; n changes on every request.
    draftOn: { path: string; n: number } | null;
    // A conversation to show, from a field's count or a notification.
    focus: { id: string; n: number } | null;
}

export function CommentsView(props: CommentsViewProps) {
    const { threads, state, canComment, focus } = props;
    const [filter, setFilter] = useState<'open' | 'resolved'>('open');
    const open = threads.filter((t) => !t.resolved_at);
    const resolved = threads.filter((t) => t.resolved_at);
    const shown = filter === 'open' ? open : resolved;
    const showSkeleton = useDelayedFlag(state === 'loading' || state === 'idle');

    // A conversation asked for: switch to its list and bring it into view.
    useEffect(() => {
        if (!focus) {
            return;
        }
        const thread = threads.find((t) => t.id === focus.id);
        if (!thread) {
            return;
        }
        setFilter(thread.resolved_at ? 'resolved' : 'open');
        requestAnimationFrame(() => {
            const el = document.getElementById(`thread-${focus.id}`);
            el?.scrollIntoView({ block: 'nearest' });
            el?.focus({ preventScroll: true });
        });
    }, [focus, threads]);

    return (
        <div className="space-y-3 p-3">
            {canComment && <NewThread {...props} />}
            <div
                role="group"
                aria-label={t('comments.filter')}
                className="flex rounded-md bg-raised p-0.5 ring-1 ring-line"
            >
                {(['open', 'resolved'] as const).map((f) => (
                    <button
                        key={f}
                        type="button"
                        aria-pressed={filter === f}
                        onClick={() => setFilter(f)}
                        className={`h-7 flex-1 rounded px-2 text-[12px] font-medium transition-colors ${
                            filter === f ? 'bg-surface text-fg shadow-xs' : 'text-muted hover:text-fg'
                        }`}
                    >
                        {f === 'open'
                            ? t('comments.filterOpen', { count: open.length })
                            : t('comments.filterResolved', { count: resolved.length })}
                    </button>
                ))}
            </div>
            <div aria-busy={state === 'loading' || state === 'idle'}>
                {state === 'failed' ? (
                    <div className="space-y-2 px-1 py-4 text-center text-[13px] text-muted">
                        <p>{t('comments.loadFailed')}</p>
                        <Button size="sm" tone="secondary" onClick={props.onRetry}>
                            {t('comments.retry')}
                        </Button>
                    </div>
                ) : state !== 'ready' ? (
                    showSkeleton ? (
                        <div className="space-y-4 px-1 py-2">
                            <span className="sr-only">{t('comments.loading')}</span>
                            <SkeletonText lines={3} />
                            <SkeletonText lines={2} />
                        </div>
                    ) : null
                ) : shown.length === 0 ? (
                    <EmptyState
                        icon={MessageSquare}
                        title={filter === 'open' ? t('comments.emptyOpen') : t('comments.emptyResolved')}
                    >
                        {filter === 'open' && canComment ? t('comments.emptyOpenHint') : null}
                    </EmptyState>
                ) : (
                    <ol className="space-y-3">
                        {shown.map((thread) => (
                            <li key={thread.id}>
                                <ThreadCard {...props} thread={thread} />
                            </li>
                        ))}
                    </ol>
                )}
            </div>
        </div>
    );
}

// NewThread starts a conversation, about the whole document or a field.
function NewThread({ api, onPut, fields, label, draftOn }: CommentsViewProps) {
    const toast = useToast();
    const draft = useDraft();
    const [path, setPath] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const id = useId();
    const textId = `${id}-text`;
    const people = useMemo(() => api.people, [api]);

    // Asked to comment on a field: choose it and put the cursor in the text.
    useEffect(() => {
        if (!draftOn) {
            return;
        }
        setPath(draftOn.path);
        requestAnimationFrame(() => document.getElementById(textId)?.focus());
    }, [draftOn, textId]);

    const options = [...fields];
    if (path && !options.some((f) => f.path === path)) {
        options.push({ path, label: label(path) });
    }

    async function send() {
        if (busy) {
            return;
        }
        if (!draft.body.trim()) {
            setError(t('comments.bodyRequired'));
            return;
        }
        setBusy(true);
        setError('');
        try {
            const thread = await api.create({ body: draft.body, mentions: draft.ids(), path });
            onPut(thread);
            draft.clear();
            setPath('');
            toast(t('comments.added'));
        } catch (e) {
            setError(e instanceof CommentError ? (Object.values(e.fields)[0]?.[0] ?? e.message) : t('comments.failed'));
        } finally {
            setBusy(false);
        }
    }

    return (
        <div
            role="group"
            aria-labelledby={`${id}-title`}
            className="space-y-2 rounded-lg bg-raised p-2.5 ring-1 ring-line"
        >
            <h3 id={`${id}-title`} className="text-[12px] font-medium text-muted">
                {t('comments.newTitle')}
            </h3>
            <div>
                <label htmlFor={`${id}-about`} className="sr-only">
                    {t('comments.about')}
                </label>
                <select
                    id={`${id}-about`}
                    value={path}
                    onChange={(e) => setPath(e.target.value)}
                    className={`${inputClass} h-8 py-0 text-[13px]`}
                >
                    <option value="">{t('comments.aboutDocument')}</option>
                    {options.map((f) => (
                        <option key={f.path} value={f.path}>
                            {t('comments.aboutField', { field: f.label })}
                        </option>
                    ))}
                </select>
            </div>
            <MentionInput
                id={textId}
                label={t('comments.newLabel')}
                placeholder={t('comments.newPlaceholder')}
                value={draft.body}
                onChange={draft.setBody}
                mentions={draft.mentions}
                onMention={draft.mention}
                people={people}
                onSubmit={() => void send()}
                error={error}
                disabled={busy}
            />
            <div className="flex justify-end">
                <Button size="sm" onClick={() => void send()} disabled={busy}>
                    {t('comments.send')}
                </Button>
            </div>
        </div>
    );
}

// ThreadCard is one conversation: what it is about, its comments, and what
// can be done with it.
function ThreadCard(props: CommentsViewProps & { thread: Thread }) {
    const { thread, api, onPut, canComment, label, exists, onGo } = props;
    const toast = useToast();
    const [replying, setReplying] = useState(false);
    const [busy, setBusy] = useState(false);
    const headingId = `thread-${thread.id}-title`;
    const about = thread.path
        ? exists(thread.path)
            ? t('comments.aboutField', { field: label(thread.path) })
            : t('comments.aboutGone')
        : t('comments.aboutDocument');
    const first = thread.comments[0];

    async function act(resolve: boolean) {
        setBusy(true);
        try {
            onPut(await (resolve ? api.resolve(thread.id) : api.reopen(thread.id)));
            toast(resolve ? t('comments.resolvedToast') : t('comments.reopenedToast'));
        } catch (e) {
            toast(e instanceof CommentError ? e.message : t('comments.failed'), 'error');
        } finally {
            setBusy(false);
        }
    }

    return (
        <article
            id={`thread-${thread.id}`}
            tabIndex={-1}
            aria-labelledby={headingId}
            className="rounded-lg bg-surface ring-1 ring-line focus:outline-none key-visible:ring-2 key-visible:ring-accent"
        >
            <header className="flex items-center gap-2 border-b border-line/60 px-3 py-2">
                <h3 id={headingId} className="min-w-0 flex-1 truncate text-[12px] font-medium text-muted">
                    {thread.path && exists(thread.path) ? (
                        <button
                            type="button"
                            onClick={() => onGo(thread.path)}
                            title={t('comments.goTo', { field: label(thread.path) })}
                            className="max-w-full truncate rounded text-accent-text hover:underline"
                        >
                            {about}
                        </button>
                    ) : (
                        about
                    )}
                </h3>
                <span
                    className="text-[11px] text-subtle tabular-nums"
                    title={t('comments.versionHint', { version: thread.version })}
                >
                    {/* i18n-ignore: version number */}v{thread.version}
                </span>
            </header>
            {thread.quote && (
                <blockquote className="mx-3 mt-2 border-s-2 border-line-strong ps-2 text-[12px] text-muted italic">
                    {thread.quote}
                </blockquote>
            )}
            <ol className="divide-y divide-line/60">
                {thread.comments.map((c) => (
                    <li key={c.id}>
                        <CommentBody {...props} comment={c} isFirst={c.id === first?.id} />
                    </li>
                ))}
            </ol>
            {thread.resolved_at && thread.resolved_by && (
                <p className="px-3 pb-2 text-[12px] text-muted">
                    <Check className="me-1 inline size-3.5 text-success" aria-hidden />
                    {t('comments.resolvedBy', { name: thread.resolved_by.name, ago: timeAgo(thread.resolved_at) })}
                </p>
            )}
            {canComment && (
                <div className="border-t border-line/60 px-3 py-2">
                    {replying ? (
                        <Reply
                            {...props}
                            onDone={() => setReplying(false)}
                            onSent={(next) => {
                                onPut(next);
                                setReplying(false);
                                toast(t('comments.replied'));
                            }}
                        />
                    ) : (
                        <div className="flex items-center gap-1">
                            <Button size="sm" tone="ghost" onClick={() => setReplying(true)} className="-ms-1.5">
                                <CornerDownRight className="size-3.5" aria-hidden />
                                {t('comments.reply')}
                            </Button>
                            <span className="flex-1" />
                            {thread.resolved_at ? (
                                <Button size="sm" tone="ghost" disabled={busy} onClick={() => void act(false)}>
                                    <RotateCcw className="size-3.5" aria-hidden />
                                    {t('comments.reopen')}
                                </Button>
                            ) : (
                                <Button size="sm" tone="secondary" disabled={busy} onClick={() => void act(true)}>
                                    <Check className="size-3.5" aria-hidden />
                                    {t('comments.resolve')}
                                </Button>
                            )}
                        </div>
                    )}
                </div>
            )}
        </article>
    );
}

function Reply({
    api,
    thread,
    onDone,
    onSent,
}: CommentsViewProps & { thread: Thread; onDone: () => void; onSent: (t: Thread) => void }) {
    const draft = useDraft();
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const id = `reply-${thread.id}`;
    async function send() {
        if (!draft.body.trim()) {
            setError(t('comments.bodyRequired'));
            return;
        }
        setBusy(true);
        setError('');
        try {
            onSent(await api.create({ body: draft.body, mentions: draft.ids(), thread_id: thread.id }));
        } catch (e) {
            setError(e instanceof CommentError ? (Object.values(e.fields)[0]?.[0] ?? e.message) : t('comments.failed'));
            setBusy(false);
        }
    }
    return (
        <div className="space-y-2">
            <MentionInput
                id={id}
                label={t('comments.replyLabel')}
                placeholder={t('comments.replyPlaceholder')}
                value={draft.body}
                onChange={draft.setBody}
                mentions={draft.mentions}
                onMention={draft.mention}
                people={api.people}
                onSubmit={() => void send()}
                error={error}
                disabled={busy}
                autoFocus
            />
            <div className="flex justify-end gap-1.5">
                <Button size="sm" tone="ghost" onClick={onDone}>
                    {t('common.cancel')}
                </Button>
                <Button size="sm" onClick={() => void send()} disabled={busy}>
                    {t('comments.reply')}
                </Button>
            </div>
        </div>
    );
}

// CommentBody is one comment: who, when, the text with its mentions marked,
// and editing and deleting it.
function CommentBody(props: CommentsViewProps & { thread: Thread; comment: CommentItem; isFirst: boolean }) {
    const { comment, thread, me, canModerate, api, onPut, onDrop, isFirst } = props;
    const toast = useToast();
    const mine = comment.author.kind === 'user' && comment.author.id === me;
    const othersReplied = isFirst && thread.comments.some((c) => !(c.author.kind === 'user' && c.author.id === me));
    const canDelete = canModerate || (mine && !othersReplied);
    const [editing, setEditing] = useState(false);
    const [confirm, setConfirm] = useState(false);
    const draft = useDraft(comment.body, comment.mentions);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    async function save() {
        if (!draft.body.trim()) {
            setError(t('comments.bodyRequired'));
            return;
        }
        setBusy(true);
        setError('');
        try {
            onPut(await api.edit(comment.id, { body: draft.body, mentions: draft.ids() }));
            setEditing(false);
            toast(t('comments.edited'));
        } catch (e) {
            setError(e instanceof CommentError ? (Object.values(e.fields)[0]?.[0] ?? e.message) : t('comments.failed'));
        } finally {
            setBusy(false);
        }
    }

    async function remove() {
        setBusy(true);
        try {
            await api.remove(comment.id);
            onDrop(thread.id, comment.id);
            setConfirm(false);
            toast(isFirst ? t('comments.threadDeleted') : t('comments.deleted'));
        } catch (e) {
            toast(e instanceof CommentError ? e.message : t('comments.failed'), 'error');
        } finally {
            setBusy(false);
        }
    }

    return (
        <div className="px-3 py-2.5">
            <div className="flex items-center gap-2">
                <Avatar name={comment.author.name} kind={comment.author.kind} size="sm" />
                <p className="min-w-0 flex-1 truncate text-[13px]">
                    <span className="font-medium">{comment.author.name}</span>{' '}
                    <span className="text-[12px] text-subtle" title={formatDate(comment.created_at)}>
                        {timeAgo(comment.created_at)}
                    </span>
                    {comment.edited_at && (
                        <span className="text-[12px] text-subtle" title={formatDate(comment.edited_at)}>
                            {' '}
                            {t('comments.editedMark')}
                        </span>
                    )}
                </p>
            </div>
            {editing ? (
                <div className="mt-2 space-y-2">
                    <MentionInput
                        id={`edit-${comment.id}`}
                        label={t('comments.editLabel')}
                        value={draft.body}
                        onChange={draft.setBody}
                        mentions={draft.mentions}
                        onMention={draft.mention}
                        people={api.people}
                        onSubmit={() => void save()}
                        error={error}
                        disabled={busy}
                        autoFocus
                    />
                    <div className="flex justify-end gap-1.5">
                        <Button size="sm" tone="ghost" onClick={() => setEditing(false)}>
                            {t('common.cancel')}
                        </Button>
                        <Button size="sm" onClick={() => void save()} disabled={busy}>
                            {t('comments.save')}
                        </Button>
                    </div>
                </div>
            ) : (
                <p className="mt-1.5 text-[13px] break-words whitespace-pre-wrap">
                    {splitMentions(comment.body, comment.mentions).map((part, i) =>
                        'mention' in part ? (
                            <span key={i} className="rounded bg-accent-soft px-0.5 font-medium text-accent-text">
                                {/* i18n-ignore: a person's name */}@{part.mention.name}
                            </span>
                        ) : (
                            <span key={i}>{part.text}</span>
                        ),
                    )}
                </p>
            )}
            {!editing && (mine || canDelete) && (
                <div className="mt-1 -ms-1.5 flex gap-0.5">
                    {mine && (
                        <Button
                            size="sm"
                            tone="ghost"
                            onClick={() => setEditing(true)}
                            aria-label={t('comments.editAria', { name: comment.author.name })}
                        >
                            {t('comments.edit')}
                        </Button>
                    )}
                    {canDelete && (
                        <Button
                            size="sm"
                            tone="ghost"
                            onClick={() => setConfirm(true)}
                            aria-label={t('comments.deleteAria', { name: comment.author.name })}
                        >
                            {t('comments.delete')}
                        </Button>
                    )}
                </div>
            )}
            <ConfirmDialog
                open={confirm}
                onClose={() => setConfirm(false)}
                onConfirm={() => void remove()}
                busy={busy}
                title={isFirst ? t('comments.deleteThreadTitle') : t('comments.deleteTitle')}
                confirm={t('comments.delete')}
            >
                {isFirst ? t('comments.deleteThreadBody', { count: thread.comments.length }) : t('comments.deleteBody')}
            </ConfirmDialog>
        </div>
    );
}
