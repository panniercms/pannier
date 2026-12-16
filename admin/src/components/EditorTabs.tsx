import { CircleAlert } from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';

import { groupFields, type FieldGroup } from '@/components/FieldCards';
import { cardClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import { useRovingFocus } from '@/lib/roving';
import type { CollectionMeta, FieldMeta } from '@/types';

// The editor's tabs (ADR 0041, docs/admin-layout.md#tabs-schematab). A
// tab is layout only: it holds sections (cards), and the fields without a
// tab are in the first one. The search engine fields have a tab of their
// own at the end. The right column is outside the tabs.

export interface EditorTab {
    // The tab's id in the address (#pricing): the developer's title as a
    // slug, so it stays the same in every admin language.
    id: string;
    title: string;
    // The cards of the tab's fields.
    groups: FieldGroup[];
    // The search engine fields, for the "Search engines" tab.
    seo?: FieldMeta[];
}

// tabSlug makes a title an id for the address: lower case, letters and
// digits, with hyphens between words.
export function tabSlug(title: string): string {
    return (
        title
            .trim()
            .toLowerCase()
            .replace(/[^\p{L}\p{N}]+/gu, '-')
            .replace(/^-+|-+$/g, '') || 'tab'
    );
}

// buildTabs puts the main column's fields into tabs: the first tab (fields
// without a tab, or with the first tab's own title), then each tab in the
// order its first field is declared, then "Search engines". Tabs without
// fields are left out. It returns no tabs for a collection that uses none.
export function buildTabs(collection: CollectionMeta, fields: FieldMeta[], seo: FieldMeta[]): EditorTab[] {
    if (!collection.tabs) {
        return [];
    }
    const first = collection.tabs.first.trim();
    const titles: string[] = [''];
    const byTab = new Map<string, FieldMeta[]>([['', []]]);
    for (const field of fields) {
        let tab = field.tab?.trim() ?? '';
        if (tab === first) {
            tab = '';
        }
        if (!byTab.has(tab)) {
            byTab.set(tab, []);
            titles.push(tab);
        }
        byTab.get(tab)?.push(field);
    }
    const used = new Set<string>();
    const unique = (id: string) => {
        let out = id;
        for (let n = 2; used.has(out); n++) {
            out = `${id}-${n}`;
        }
        used.add(out);
        return out;
    };
    const tabs: EditorTab[] = [];
    for (const title of titles) {
        const list = byTab.get(title) ?? [];
        if (list.length === 0) {
            continue;
        }
        tabs.push({
            id: unique(tabSlug(title || first || 'content')),
            title: title || first || t('editor.firstTab'),
            groups: groupFields(list),
        });
    }
    if (seo.length > 0) {
        tabs.push({ id: unique('search-engines'), title: t('seo.card'), groups: [], seo });
    }
    return tabs;
}

// The tab each open editor showed last, by collection and record, so a save
// (which starts a new editor at an address without the #tab) stays on it.
const lastTab = new Map<string, string>();

function fromHash(tabs: EditorTab[]): string | undefined {
    let hash = window.location.hash.slice(1);
    try {
        hash = decodeURIComponent(hash);
    } catch {
        // Not encoded; use it as it is.
    }
    return tabs.find((tab) => tab.id === hash)?.id;
}

// useEditorTab is the open tab, kept in the address (#pricing) so a reload,
// a shared link or Back keeps it. remember names the record.
export function useEditorTab(tabs: EditorTab[], remember: string): [string, (id: string) => void] {
    const [open, setOpen] = useState(() => {
        const remembered = lastTab.get(remember);
        return fromHash(tabs) ?? tabs.find((tab) => tab.id === remembered)?.id ?? tabs[0]?.id ?? '';
    });
    const ids = tabs.map((tab) => tab.id).join(' ');
    const shown = tabs.some((tab) => tab.id === open) ? open : (tabs[0]?.id ?? '');

    useEffect(() => {
        if (!shown) {
            return;
        }
        lastTab.set(remember, shown);
        if (fromHash(tabs) !== shown) {
            // Replace rather than push: arrow keys through the tabs should
            // not fill the history. Inertia's state is kept as it is.
            window.history.replaceState(window.history.state, '', `#${encodeURIComponent(shown)}`);
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [shown, remember]);

    // An address typed or followed with another #tab.
    useEffect(() => {
        const onHash = () => {
            const id = fromHash(tabs);
            if (id) {
                setOpen(id);
            }
        };
        window.addEventListener('hashchange', onHash);
        return () => window.removeEventListener('hashchange', onHash);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [ids]);

    return [shown, setOpen];
}

// EditorTabs draws the tab bar and the panels, following the WAI-ARIA tabs
// pattern: one Tab stop in the bar, the arrow keys, Home and End move
// between tabs and open them (activation follows focus), and Tab moves on
// into the open panel. Every panel stays mounted, hidden, so the form's
// state, unsaved marks and errors cover every field. The bar wraps on a
// narrow screen rather than scrolling sideways.
export function EditorTabs({
    tabs,
    open,
    onOpen,
    errors,
    changed,
    panel,
}: {
    tabs: EditorTab[];
    open: string;
    onOpen: (id: string) => void;
    // How many errors each tab's fields have.
    errors: (tab: EditorTab) => number;
    // Whether a field in the tab has an unsaved change.
    changed: (tab: EditorTab) => boolean;
    panel: (tab: EditorTab) => ReactNode;
}) {
    const roving = useRovingFocus<HTMLDivElement>({ activate: true });
    return (
        <div className="space-y-4">
            <div
                ref={roving.ref}
                role="tablist"
                aria-label={t('editor.tabs')}
                onKeyDown={roving.onKeyDown}
                onFocus={roving.onFocus}
                className="flex flex-wrap items-center gap-1"
            >
                {tabs.map((tab) => {
                    const selected = tab.id === open;
                    const count = errors(tab);
                    const dirty = changed(tab);
                    // The counts and the unsaved mark are the tab's
                    // description, read out after its name: "Pricing, tab,
                    // 2 errors, unsaved changes". The name stays what the
                    // tab shows (WCAG 2.5.3).
                    const state = [
                        count > 0 ? t('editor.tabErrors', { count }) : '',
                        dirty ? t('editor.tabChanged') : '',
                    ].filter(Boolean);
                    return (
                        <button
                            key={tab.id}
                            type="button"
                            role="tab"
                            id={`editor-tab-${tab.id}`}
                            aria-selected={selected}
                            aria-controls={`editor-panel-${tab.id}`}
                            aria-describedby={state.length > 0 ? `editor-tab-state-${tab.id}` : undefined}
                            onClick={() => onOpen(tab.id)}
                            className={`inline-flex min-h-8 items-center gap-1.5 rounded-md px-2.5 py-1.5 text-[13px] font-medium transition-colors ${
                                selected
                                    ? 'relative text-fg after:absolute after:inset-x-2.5 after:bottom-0 after:h-0.5 after:rounded-full after:bg-current'
                                    : 'text-muted hover:bg-hover hover:text-fg'
                            }`}
                        >
                            {dirty && <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-accent" />}
                            <span id={`editor-tab-title-${tab.id}`}>{tab.title}</span>
                            {state.length > 0 && (
                                <span id={`editor-tab-state-${tab.id}`} hidden>
                                    {state.join(', ')}
                                </span>
                            )}
                            {count > 0 && (
                                <span
                                    aria-hidden
                                    className="inline-flex h-5 items-center gap-0.5 rounded-full bg-danger-soft px-1.5 text-[12px] font-semibold text-danger tabular-nums"
                                >
                                    <CircleAlert className="size-3" aria-hidden />
                                    {count}
                                </span>
                            )}
                        </button>
                    );
                })}
            </div>
            {tabs.map((tab) => (
                <div
                    key={tab.id}
                    id={`editor-panel-${tab.id}`}
                    role="tabpanel"
                    aria-labelledby={`editor-tab-title-${tab.id}`}
                    hidden={tab.id !== open}
                    className="space-y-4"
                >
                    {panel(tab)}
                </div>
            ))}
        </div>
    );
}

// ErrorList names every field a refused save found a problem with, each as
// a button that opens the field's tab and puts the cursor in it.
export function ErrorList({
    items,
    onGo,
}: {
    items: { key: string; label: string; message: string }[];
    onGo: (key: string) => void;
}) {
    if (items.length === 0) {
        return null;
    }
    return (
        <section aria-labelledby="editor-errors-title" className={`${cardClass} px-4 py-3 ring-1 ring-danger sm:px-5`}>
            <h2 id="editor-errors-title" className="flex items-center gap-2 text-[14px] font-semibold text-danger">
                <CircleAlert className="size-4 shrink-0" aria-hidden />
                {t('document.fieldsNeedAttention', { count: items.length })}
            </h2>
            <ul className="mt-2 space-y-1 text-[13px]">
                {items.map((item) => (
                    <li key={item.key}>
                        <button
                            type="button"
                            onClick={() => onGo(item.key)}
                            className="min-h-6 text-start text-accent-text underline underline-offset-2 hover:no-underline"
                        >
                            {t('editor.errorItem', { label: item.label, message: item.message })}
                        </button>
                    </li>
                ))}
            </ul>
        </section>
    );
}
