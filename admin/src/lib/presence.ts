import { useEffect, useRef, useState, useSyncExternalStore } from 'react';

import type { ListPresence, PresencePerson } from '@/types';

import { xsrfToken } from './media';

// Presence (ADR 0028): an open editor posts a heartbeat every 15 seconds,
// at once when the tab comes back and when unsaved changes start or end,
// and learns who else has the document open and its newest version. A tab
// hidden for a minute stops; leaving the document or closing the tab says
// goodbye with navigator.sendBeacon. Rows expire on the server anyway, so a
// lost goodbye only keeps someone listed for 45 seconds.

const beatEvery = 15_000;
const hiddenFor = 60_000;
// Focus and visibility beats closer together than this are skipped.
const quiet = 2_000;

// session names this tab. Moving between documents keeps it, so the
// server replaces the tab's row rather than adding one.
const session =
    typeof crypto !== 'undefined' && 'randomUUID' in crypto
        ? crypto.randomUUID()
        : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;

interface Beat {
    people: PresencePerson[];
    latest: number;
    saved: number;
    list?: ListPresence;
}

// What an open editor's heartbeat last said about the collection's list,
// for useListPresence. It is cleared when the editor closes, and the list falls
// back to what its page said.
let live: { collection: string; people: ListPresence } | null = null;
const listeners = new Set<() => void>();

function setLive(next: typeof live) {
    live = next;
    listeners.forEach((l) => l());
}

function subscribe(listener: () => void) {
    listeners.add(listener);
    return () => listeners.delete(listener);
}

// useListPresence returns who has which of the collection's records open:
// from the open editor's latest heartbeat, or else from the list's page.
export function useListPresence(collection: string, fromPage: ListPresence | undefined): ListPresence {
    const current = useSyncExternalStore(
        subscribe,
        () => live,
        () => null,
    );
    return current && current.collection === collection ? current.people : (fromPage ?? {});
}

// A goodbye is sent a moment after the editor closes, so an editor that
// closes and opens again on the same document (loading a newer version)
// does not drop out.
let pendingLeave: number | undefined;

function leave(root: string) {
    const body = new URLSearchParams({ session });
    // sendBeacon carries the browser's Sec-Fetch-Site header, which is
    // what the CSRF check accepts from the admin's own pages.
    if (!navigator.sendBeacon?.(`${root}/presence/leave`, body)) {
        void fetch(`${root}/presence/leave`, {
            method: 'POST',
            body,
            keepalive: true,
            headers: { 'X-XSRF-TOKEN': xsrfToken() },
        }).catch(() => undefined);
    }
}

export interface PresenceOptions {
    root: string;
    collection: string;
    // The open record, or undefined for a new one, which has no presence.
    id: string | undefined;
    // The tab has unsaved changes.
    editing: boolean;
    // The version the editor is based on.
    base: number;
    // The newest version and the newest save the page knows of.
    latest: number;
    saved: number;
    // While true, news of a newer version waits, such as during a save.
    paused: boolean;
    // Called when the server knows a newer version than the page.
    onNewer: (saved: number) => void;
}

// usePresence sends the heartbeats of an open editor and returns the other
// people on the document: other users first, the user's other tabs last.
export function usePresence(options: PresenceOptions): PresencePerson[] {
    const { root, collection, id, editing } = options;
    const [people, setPeople] = useState<PresencePerson[]>([]);
    const latest = useRef(options);
    const beatNow = useRef<(() => void) | null>(null);
    useEffect(() => {
        latest.current = options;
    });

    useEffect(() => {
        if (!id) {
            return;
        }
        window.clearTimeout(pendingLeave);
        const url = `${root}/collections/${collection}/${id}/presence`;
        let stopped = false;
        let hiddenSince = document.hidden ? Date.now() : null;
        let gone = false;
        let last = 0;
        // The newest version already asked for, so a slow reload is not
        // asked for twice.
        let asked = 0;

        async function beat() {
            if (stopped) {
                return;
            }
            if (hiddenSince !== null && Date.now() - hiddenSince > hiddenFor) {
                if (!gone) {
                    gone = true;
                    leave(root);
                }
                return;
            }
            gone = false;
            last = Date.now();
            const sent = latest.current;
            try {
                const response = await fetch(url, {
                    method: 'POST',
                    headers: {
                        Accept: 'application/json',
                        'Content-Type': 'application/json',
                        'X-XSRF-TOKEN': xsrfToken(),
                    },
                    body: JSON.stringify({ session, editing: sent.editing, base: sent.base }),
                });
                if (!response.ok || stopped) {
                    return;
                }
                const data = (await response.json()) as Beat;
                setPeople(data.people);
                if (data.list) {
                    setLive({ collection, people: data.list });
                }
                const now = latest.current;
                if (!now.paused && data.latest !== asked && (data.latest > now.latest || data.saved > now.saved)) {
                    asked = data.latest;
                    now.onNewer(data.saved);
                }
            } catch {
                // Offline or signed out: the next beat tries again.
            }
        }
        function soon() {
            if (Date.now() - last > quiet) {
                void beat();
            }
        }
        function onVisibility() {
            if (document.hidden) {
                hiddenSince = Date.now();
            } else {
                hiddenSince = null;
                soon();
            }
        }
        function onHide() {
            leave(root);
        }

        beatNow.current = () => void beat();
        void beat();
        const timer = window.setInterval(() => void beat(), beatEvery);
        document.addEventListener('visibilitychange', onVisibility);
        window.addEventListener('focus', soon);
        window.addEventListener('pagehide', onHide);
        return () => {
            stopped = true;
            beatNow.current = null;
            window.clearInterval(timer);
            document.removeEventListener('visibilitychange', onVisibility);
            window.removeEventListener('focus', soon);
            window.removeEventListener('pagehide', onHide);
            pendingLeave = window.setTimeout(() => leave(root), 300);
            setLive(null);
            setPeople([]);
        };
    }, [root, collection, id]);

    // Others learn at once that unsaved changes started or ended, and the
    // editor learns at once whether someone else is editing too.
    const first = useRef(true);
    useEffect(() => {
        if (first.current) {
            first.current = false;
            return;
        }
        beatNow.current?.();
    }, [editing]);

    return people;
}
