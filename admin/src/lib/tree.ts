import { createContext, useContext, useEffect, useState } from 'react';

import { localeQuery } from '@/lib/locales';
import { xsrfToken } from '@/lib/media';
import type { Value } from '@/types';

// A page tree (ADR 0040, docs/trees.md). The editor of a tree page tells
// its parent picker which pages cannot be the parent (the page itself and
// those under it) and the titles of the pages it knows, and the picker
// shows the path the page will have.
export interface TreeField {
    collection: string;
    parentField: string;
    slugField: string;
    // The page and its descendants.
    exclude: string[];
    // Titles of pages the editor knows, such as a new page's parent.
    titles: Record<string, Value>;
    // Where to ask for a path (paths.treePath).
    pathURL: string;
}

export const TreeFieldContext = createContext<TreeField | null>(null);

export function useTreeField(): TreeField | null {
    return useContext(TreeFieldContext);
}

// useTreePath asks the server, after a pause in typing, for the path a page
// with this parent and slug would have: a string, null when it would have
// none, or undefined while it is not known yet.
export function useTreePath(url: string, parent: string, slug: string): string | null | undefined | false {
    // undefined while asking, null when the page has no address, false when
    // the server could not say (an error, even after one more try): the
    // hint then says nothing rather than something untrue.
    const [path, setPath] = useState<string | null | undefined | false>(undefined);
    useEffect(() => {
        const controller = new AbortController();
        setPath(undefined);
        const ask = (tries: number) =>
            fetch(`${url}${localeQuery().replace(/^&/, '?')}`, {
                method: 'POST',
                body: JSON.stringify({ parent, slug }),
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-XSRF-TOKEN': xsrfToken(),
                },
                signal: controller.signal,
            })
                .then((r) => {
                    if (r.ok) {
                        return r.json().then((data: { path: string | null }) => setPath(data.path));
                    }
                    throw new Error(String(r.status));
                })
                .catch(() => {
                    if (controller.signal.aborted) {
                        return;
                    }
                    if (tries > 0) {
                        window.setTimeout(() => void ask(tries - 1), 500);
                    } else {
                        setPath(false);
                    }
                });
        const timer = window.setTimeout(() => void ask(1), 250);
        return () => {
            controller.abort();
            window.clearTimeout(timer);
        };
    }, [url, parent, slug]);
    return path;
}
