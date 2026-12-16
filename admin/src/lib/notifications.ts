import { useEffect, useSyncExternalStore } from 'react';

import { t } from './i18n';
import { xsrfToken } from './media';

// Notifications (ADR 0042): the bell's unread count, kept for the whole
// tab. Every Inertia visit carries the count as a shared prop
// (pannier.notifications.unread); between visits the shell asks the server
// for a small JSON summary every minute while the tab is visible, at once
// when it becomes visible again, and never while it is hidden. Not
// Inertia's usePoll, which would rebuild the whole page each minute.
//
// A poll that finds more unread items than the tab last knew of says so in
// the shell's polite live region. A visit, a count that falls, the first
// load and opening the panel say nothing.

export const pollEvery = 60_000;

export interface NotificationItem {
    id: string;
    kind: string;
    // The sentence, in the reader's language, written by the server.
    text: string;
    // Where the item leads, built by the server from its kind and subject.
    href: string;
    count: number;
    tone: 'danger' | 'neutral';
    actor: { name: string; kind: string };
    createdAt: string;
    updatedAt: string;
    readAt: string | null;
}

export interface Recent {
    items: NotificationItem[];
    unread: number;
    more: boolean;
}

let unread = 0;
// The count the tab last knew of without announcing a change: a poll that
// finds more than this announces the difference.
let known: number | null = null;
const listeners = new Set<() => void>();
const announcers = new Set<(text: string) => void>();

function emit() {
    listeners.forEach((l) => l());
}

function subscribe(listener: () => void) {
    listeners.add(listener);
    return () => listeners.delete(listener);
}

// setUnread records a count. From a poll, a count higher than the last one
// known is announced; from anywhere else (a visit, marking read), it is
// only shown.
export function setUnread(next: number, fromPoll = false) {
    if (fromPoll && known !== null && next > known) {
        announce(t('notifications.announce', { count: next - known }));
    }
    known = next;
    if (next !== unread) {
        unread = next;
        emit();
    }
}

// useUnread is the unread count, for the account's dot and the bell.
export function useUnread(): number {
    return useSyncExternalStore(
        subscribe,
        () => unread,
        () => 0,
    );
}

// announce says text in the shell's polite live region.
export function announce(text: string) {
    announcers.forEach((a) => a(text));
}

// onAnnounce calls say with each sentence for the live region.
export function onAnnounce(say: (text: string) => void): () => void {
    announcers.add(say);
    return () => announcers.delete(say);
}

function json(init: RequestInit = {}): RequestInit {
    return {
        credentials: 'same-origin',
        ...init,
        headers: {
            Accept: 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            ...(init.method === 'POST' ? { 'X-XSRF-TOKEN': xsrfToken() } : {}),
        },
    };
}

async function answer<T>(res: Response): Promise<T> {
    if (!res.ok) {
        throw new Error(`HTTP ${res.status}`);
    }
    return (await res.json()) as T;
}

// fetchSummary asks for the unread count.
export async function fetchSummary(root: string): Promise<{ unread: number; latest: string | null }> {
    return answer(await fetch(`${root}/notifications/summary`, json()));
}

// fetchRecent asks for the panel's newest items.
export async function fetchRecent(root: string): Promise<Recent> {
    const recent = await answer<Recent>(await fetch(`${root}/notifications/recent`, json()));
    setUnread(recent.unread);
    return recent;
}

// markRead marks one item read. keepalive lets it finish when the item's
// link opens in this tab.
export async function markRead(root: string, id: string): Promise<void> {
    const res = await answer<{ unread: number }>(
        await fetch(`${root}/notifications/${encodeURIComponent(id)}/read`, json({ method: 'POST', keepalive: true })),
    );
    setUnread(res.unread);
}

// markAllRead marks every item the reader may see read.
export async function markAllRead(root: string): Promise<void> {
    await answer(await fetch(`${root}/notifications/read-all`, json({ method: 'POST' })));
    setUnread(0);
}

// useNotificationPolling keeps the count fresh: from the shared prop on
// each visit, and from the summary every minute while the tab is visible.
export function useNotificationPolling(root: string, fromPage: number | undefined) {
    useEffect(() => {
        if (fromPage !== undefined) {
            setUnread(fromPage);
        }
    }, [fromPage]);

    const signedIn = fromPage !== undefined;
    useEffect(() => {
        if (!signedIn) {
            return;
        }
        let timer: number | undefined;
        let stopped = false;
        const poll = async () => {
            try {
                const summary = await fetchSummary(root);
                if (!stopped) {
                    setUnread(summary.unread, true);
                }
            } catch {
                // A failed poll tries again on the next one. A signed-out
                // session gets a 401 here; its next visit signs in again.
            }
        };
        const schedule = () => {
            window.clearInterval(timer);
            timer = document.visibilityState === 'visible' ? window.setInterval(poll, pollEvery) : undefined;
        };
        const visibility = () => {
            if (document.visibilityState === 'visible') {
                void poll();
            }
            schedule();
        };
        schedule();
        document.addEventListener('visibilitychange', visibility);
        return () => {
            stopped = true;
            window.clearInterval(timer);
            document.removeEventListener('visibilitychange', visibility);
        };
    }, [root, signedIn]);
}
