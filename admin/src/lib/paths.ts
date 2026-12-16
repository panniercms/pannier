import { usePage } from '@inertiajs/react';

import type { SharedProps } from '@/types';

// The query parameters of a list's view (internal/adminui/table.go), which
// links inside a collection carry along; filters are filter[...] too. The
// content locale goes along with them, so the editor, its previous and
// next and its way back show the same language as the table.
const listParams = ['search', 'sort', 'offset', 'limit', 'status', 'locale', 'view', 'from'];

export function isListParam(key: string): boolean {
    return listParams.includes(key) || key.startsWith('filter[');
}

// currentListQuery is the list's view in the page's URL, as "?…", or "".
export function currentListQuery(): string {
    if (typeof window === 'undefined') {
        return '';
    }
    const from = new URLSearchParams(window.location.search);
    const keep = new URLSearchParams();
    for (const [k, v] of from) {
        if (v && isListParam(k)) {
            keep.append(k, v);
        }
    }
    const s = keep.toString();
    return s ? `?${s}` : '';
}

// usePaths builds admin URLs. Links inside a collection keep the list's
// view (search, sort, page, filters), so the table and the document's
// previous, next and back follow it.
export function usePaths() {
    const { pannier } = usePage<SharedProps>().props;
    const root = pannier.path;
    const listQuery = currentListQuery;
    return {
        root,
        home: `${root}/`,
        // The site strings open the string translation screen (ADR 0046),
        // as a collection and as their one record.
        collection: (name: string, withQuery = true) =>
            name !== '' && name === pannier.strings
                ? `${root}/strings`
                : `${root}/collections/${name}${withQuery ? listQuery() : ''}`,
        document: (name: string, id: string) =>
            name !== '' && name === pannier.strings
                ? `${root}/strings`
                : `${root}/collections/${name}/${id}${listQuery()}`,
        strings: `${root}/strings`,
        // A document with the list moved to the page at offset, for the
        // previous and next buttons.
        documentAt: (name: string, id: string, offset: number) =>
            `${root}/collections/${name}/${id}${withParams(listQuery(), { offset: offset > 0 ? String(offset) : '' })}`,
        // Duplicating keeps the list as it is, as opening the copy does.
        // With subpages, a tree page and every page under it.
        duplicate: (name: string, id: string, subpages = false) =>
            `${root}/collections/${name}/${id}/duplicate${withParams(listQuery(), subpages ? { with: 'subpages' } : {})}`,
        create: (name: string) => `${root}/collections/${name}/new${listQuery()}`,
        // A record action (ADR 0050), answered with JSON.
        runAction: (name: string, id: string, action: string) =>
            `${root}/collections/${name}/${id}/actions/${encodeURIComponent(action)}`,
        // A bulk action on the table's selection, or on every record that
        // matches the view, which the query carries.
        bulk: (name: string) => `${root}/collections/${name}/bulk${listQuery()}`,
        version: (name: string, id: string, n: number) =>
            `${root}/collections/${name}/${id}/versions/${n}${listQuery()}`,
        restore: (name: string, id: string, n: number, publish = false) =>
            `${root}/collections/${name}/${id}/versions/${n}/restore${withParams(listQuery(), publish ? { publish: '1' } : {})}`,
        // publish, unpublish and schedule; the server sends you back.
        action: (name: string, id: string, action: 'publish' | 'unpublish' | 'schedule', params = {}) =>
            `${root}/collections/${name}/${id}/${action}${withParams('', params)}`,
        // A page tree (ADR 0040): the pages under a parent, moving a page,
        // the path a page would have, and a new page inside another.
        tree: (name: string, parent: string, offset = 0) =>
            `${root}/collections/${name}/tree${withParams('', { parent, offset: offset > 0 ? String(offset) : '' })}`,
        move: (name: string, id: string) => `${root}/collections/${name}/${id}/move`,
        // A timeline's bar moved to another day or lane (ADR 0050).
        timelineMove: (name: string, id: string) => `${root}/collections/${name}/${id}/timeline`,
        treePath: (name: string) => `${root}/collections/${name}/path`,
        createInside: (name: string, parent: string) => `${root}/collections/${name}/new${withParams('', { parent })}`,
        media: `${root}/media`,
        mediaFolders: `${root}/media/folders`,
        users: `${root}/users`,
        roles: `${root}/roles`,
        account: `${root}/account`,
        activity: `${root}/activity`,
        mail: `${root}/mail`,
        // AI in the editor (ADR 0053): its settings and the tasks.
        ai: `${root}/ai`,
        aiModels: `${root}/ai/models`,
        aiTranslate: `${root}/ai/translate`,
        aiAltText: `${root}/ai/alt-text`,
        aiText: `${root}/ai/text`,
        aiSEO: `${root}/ai/seo`,
        system: `${root}/system`,
        notifications: `${root}/notifications`,
        reviews: `${root}/reviews`,
        // The home dashboard's layout (ADR 0047): one's own, and the site's
        // default.
        dashboard: `${root}/dashboard`,
        dashboardDefault: `${root}/dashboard/default`,
    };
}

function withParams(query: string, params: Record<string, string>): string {
    const all = new URLSearchParams(query.replace(/^\?/, ''));
    for (const [k, v] of Object.entries(params)) {
        if (v === '') {
            all.delete(k);
        } else {
            all.set(k, v);
        }
    }
    const s = all.toString();
    return s ? `?${s}` : '';
}
