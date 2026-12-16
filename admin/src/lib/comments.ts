import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';

import { xsrfToken } from './media';

// Comments (ADR 0031, phase 3a): threads on a document, each about the
// whole document or one of its fields. The editor asks for them with JSON
// when it opens, and again when the details rail shows them; every write
// answers the thread as it is now, which replaces the one held here.
//
// A thread's path names its field as the form's data-field does
// (sections.b7Kq2mXa.heading): an item by its _key, so the anchor follows
// the item when it moves.

export interface CommentAuthor {
    kind: string;
    id?: string;
    name: string;
}

export interface Mention {
    id: string;
    name: string;
}

export interface CommentItem {
    id: string;
    thread_id: string;
    body: string;
    mentions: Mention[];
    author: CommentAuthor;
    created_at: string;
    edited_at: string | null;
}

export interface Thread {
    id: string;
    collection: string;
    record_id: string;
    path: string;
    quote: string;
    version: number;
    resolved_at: string | null;
    resolved_by: CommentAuthor | null;
    comments: CommentItem[];
}

export interface CommentInput {
    body: string;
    mentions: string[];
    thread_id?: string;
    path?: string;
    quote?: string;
}

// CommentError carries the server's message, in the editor's language, and
// its problems by field.
export class CommentError extends Error {
    constructor(
        message: string,
        readonly fields: Record<string, string[]> = {},
    ) {
        super(message);
    }
}

function init(method = 'GET', body?: unknown): RequestInit {
    return {
        method,
        credentials: 'same-origin',
        headers: {
            Accept: 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            ...(method === 'GET' ? {} : { 'X-XSRF-TOKEN': xsrfToken(), 'Content-Type': 'application/json' }),
        },
        body: body === undefined ? undefined : JSON.stringify(body),
    };
}

async function answer<T>(res: Response): Promise<T> {
    const data = (await res.json().catch(() => ({}))) as {
        message?: string;
        errors?: Record<string, string[]>;
    } & T;
    if (!res.ok) {
        throw new CommentError(data.message ?? `HTTP ${res.status}`, data.errors ?? {});
    }
    return data;
}

// commentsAPI is the editor's way to the comment routes of one document.
export function commentsAPI(root: string, collection: string, id: string) {
    const base = `${root}/collections/${encodeURIComponent(collection)}/${encodeURIComponent(id)}/comments`;
    const one = async (res: Response) => (await answer<{ thread: Thread }>(res)).thread;
    return {
        list: async () => (await answer<{ threads: Thread[] }>(await fetch(base, init()))).threads,
        create: async (input: CommentInput) => one(await fetch(base, init('POST', input))),
        edit: async (comment: string, input: CommentInput) =>
            one(await fetch(`${base}/${encodeURIComponent(comment)}`, init('PATCH', input))),
        remove: async (comment: string) => {
            await answer(await fetch(`${base}/${encodeURIComponent(comment)}`, init('DELETE')));
        },
        resolve: async (thread: string) =>
            one(await fetch(`${base}/${encodeURIComponent(thread)}/resolve`, init('POST'))),
        reopen: async (thread: string) =>
            one(await fetch(`${base}/${encodeURIComponent(thread)}/reopen`, init('POST'))),
        people: async (q: string) =>
            (
                await answer<{ people: Mention[] }>(
                    await fetch(
                        `${root}/collections/${encodeURIComponent(collection)}/${encodeURIComponent(id)}/mentions?${new URLSearchParams({ q })}`,
                        init(),
                    ),
                )
            ).people,
    };
}

export type CommentsAPI = ReturnType<typeof commentsAPI>;

// useThreads holds a document's threads: loaded when enabled, reloaded on
// asking, and kept up to date with the thread each write answers.
export function useThreads(api: CommentsAPI, enabled: boolean) {
    const [threads, setThreads] = useState<Thread[]>([]);
    const [state, setState] = useState<'idle' | 'loading' | 'ready' | 'failed'>('idle');
    const current = useRef(api);
    current.current = api;
    const reload = useCallback(async () => {
        setState((s) => (s === 'ready' ? s : 'loading'));
        try {
            setThreads(await current.current.list());
            setState('ready');
        } catch {
            setState('failed');
        }
    }, []);
    useEffect(() => {
        if (enabled) {
            void reload();
        }
    }, [enabled, reload]);
    const put = useCallback((thread: Thread) => {
        setThreads((all) => {
            const i = all.findIndex((t) => t.id === thread.id);
            if (i < 0) {
                return [...all, thread];
            }
            const next = [...all];
            next[i] = thread;
            return next;
        });
    }, []);
    const drop = useCallback((threadId: string, commentId: string) => {
        setThreads((all) =>
            threadId === commentId
                ? all.filter((t) => t.id !== threadId)
                : all.map((t) =>
                      t.id === threadId ? { ...t, comments: t.comments.filter((c) => c.id !== commentId) } : t,
                  ),
        );
    }, []);
    return { threads, state, reload, put, drop };
}

// markerPath is the field whose label shows a thread's count: the thread's
// own field, or for a thread about a whole item, the list it is in.
export function markerPath(path: string): string {
    const parts = path.split('.');
    return parts.length % 2 === 0 ? parts.slice(0, -1).join('.') : path;
}

// openCounts counts the open threads by the field whose label shows them.
export function openCounts(threads: Thread[]): Record<string, number> {
    const out: Record<string, number> = {};
    for (const t of threads) {
        if (t.path && !t.resolved_at) {
            const at = markerPath(t.path);
            out[at] = (out[at] ?? 0) + 1;
        }
    }
    return out;
}

// mentionsIn keeps the mentions whose @name is still in the text.
export function mentionsIn(body: string, mentions: Mention[]): string[] {
    const ids: string[] = [];
    for (const m of mentions) {
        if (body.includes(`@${m.name}`) && !ids.includes(m.id)) {
            ids.push(m.id);
        }
    }
    return ids;
}

// splitMentions cuts a comment's text into plain parts and mentions, for
// showing the mentions marked.
export function splitMentions(body: string, mentions: Mention[]): ({ text: string } | { mention: Mention })[] {
    const names = [...mentions].sort((a, b) => b.name.length - a.name.length);
    const out: ({ text: string } | { mention: Mention })[] = [];
    let rest = body;
    while (rest) {
        let at = -1;
        let found: Mention | undefined;
        for (const m of names) {
            const i = rest.indexOf(`@${m.name}`);
            if (i >= 0 && (at < 0 || i < at)) {
                at = i;
                found = m;
            }
        }
        if (!found) {
            out.push({ text: rest });
            break;
        }
        if (at > 0) {
            out.push({ text: rest.slice(0, at) });
        }
        out.push({ mention: found });
        rest = rest.slice(at + found.name.length + 1);
    }
    return out;
}

// CommentsContext lets each field show how many open threads are about it,
// open them, and start one.
export interface CommentsHere {
    counts: Record<string, number>;
    // Whether the editor may comment here.
    canComment: boolean;
    label: (path: string) => string;
    open: (path: string) => void;
    start: (path: string) => void;
}

export const CommentsContext = createContext<CommentsHere | null>(null);

export function useCommentsHere(): CommentsHere | null {
    return useContext(CommentsContext);
}
