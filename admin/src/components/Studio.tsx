import { Link, usePage } from '@inertiajs/react';
import { Menu as MenuIcon, Search } from 'lucide-react';
import { useEffect, useRef, useState, type ReactNode } from 'react';

import { savedMuted } from '@/lib/flash';
import { display } from '@/lib/format';
import { t } from '@/lib/i18n';
import { useHotkey, usePlainKey } from '@/lib/keys';
import { ListFoldContext } from '@/lib/listColumn';
import { onAnnounce, useNotificationPolling } from '@/lib/notifications';
import { usePaths } from '@/lib/paths';
import { rememberPage } from '@/lib/lastPage';
import { forgetDocument, rememberDocument } from '@/lib/recent';
import { useTheme } from '@/lib/theme';
import type { CollectionMeta, DocumentProps, SharedProps } from '@/types';

import CommandPalette from './CommandPalette';
import { DrawerNav, ListColumn, Logo, Rail, useAreas, useListColumn } from './Sidebar';
import { pageExpiredEvent } from '@/lib/expired';
import { ToastProvider, useToast } from './Toasts';
import { NotificationBell } from './Notifications';
import ViewingAsBanner from './ViewingAs';
import { IconButton } from './ui';

// Studio is the persistent layout of every signed-in page: the navigation
// rail at the inline start, the current area's list column beside it when
// the area has several pages, both on the shell colour, and the page in one
// rounded panel, set apart by colour rather than a line (ADR 0022, note of
// 2026-12-11). Each page centres its content in that panel (Page in
// ui.tsx). It stays mounted while you move between pages.
//
// The command palette (⌘K, or /) is how you find anything: records in
// every collection, places, new documents and a few commands. On narrow
// screens the navigation is a drawer, opened from a slim header.
export default function Studio({ children }: { children: ReactNode }) {
    return (
        <ToastProvider>
            <Shell>{children}</Shell>
        </ToastProvider>
    );
}

// Tailwind's md breakpoint, from which the rail sits beside the page.
const wideQuery = '(min-width: 48rem)';

function Shell({ children }: { children: ReactNode }) {
    const page = usePage<SharedProps & { collection?: CollectionMeta; document?: DocumentProps }>();
    const { flash, pannier, auth } = page.props;
    const toast = useToast();
    const [theme, setTheme] = useTheme();
    const { areas, current, record } = useAreas();
    // A record's page hides the list column unless asked; other pages show
    // it. Each choice is remembered.
    const [listChoice, setListChoice] = useListColumn(record);
    // A page holding the column folded (lib/listColumn.ts), such as the
    // editor in Preview on a laptop.
    const [held, setHeld] = useState(false);
    const listShown = listChoice && !held;
    const setListShown = (shown: boolean) => {
        setHeld(false);
        setListChoice(shown);
    };
    const hasList = (current?.items.length ?? 0) > 0;
    const [drawer, setDrawer] = useState(false);
    const [palette, setPalette] = useState(false);

    useHotkey('k', () => setPalette((open) => !open));
    usePlainKey('/', () => setPalette(true));
    useHotkey('\\', () => {
        if (window.matchMedia(wideQuery).matches) {
            if (hasList) {
                setListShown(!listShown);
            }
        } else {
            setDrawer((open) => !open);
        }
    });

    // Show the message a handler flashed after a save or a refusal.
    const shown = useRef<unknown>(null);
    useEffect(() => {
        if (shown.current === flash) {
            return;
        }
        shown.current = flash;
        if (flash.status && !savedMuted()) {
            toast(flash.status);
        }
        if (flash.error) {
            toast(flash.error, 'error');
        }
    }, [flash, toast]);

    // A form sent after its token expired: nothing was saved, and the
    // response refreshed the token, so the same action works again.
    useEffect(() => {
        const expired = (event: Event) => {
            event.preventDefault();
            toast(t('error.pageExpired'), 'error');
        };
        window.addEventListener(pageExpiredEvent, expired);
        return () => window.removeEventListener(pageExpiredEvent, expired);
    }, [toast]);

    // Moving to another page closes the drawer, and so does a window that
    // grows wide enough for the rail.
    useEffect(() => setDrawer(false), [page.url]);
    // The last page that opened, for an error page's way back.
    useEffect(() => rememberPage(page.url), [page.url]);
    useEffect(() => {
        const media = window.matchMedia(wideQuery);
        const close = () => media.matches && setDrawer(false);
        media.addEventListener('change', close);
        return () => media.removeEventListener('change', close);
    }, []);

    useRememberDocument(page.component, auth.user?.id, page.props.collection, page.props.document);
    useNotificationPolling(pannier.path, pannier.notifications?.unread);

    const nav = {
        areas,
        onSearch: () => {
            setDrawer(false);
            setPalette(true);
        },
        theme,
        onTheme: setTheme,
    };

    return (
        <div className="flex h-dvh bg-shell">
            <a
                href="#main"
                className="sr-only z-50 rounded bg-surface px-3 py-2 focus:not-sr-only focus:absolute focus:top-2 focus:start-2"
            >
                {t('shell.skipToContent')}
            </a>
            <Rail {...nav} className="hidden md:flex" />
            {current && hasList && (
                <ListColumn
                    area={current}
                    compact={!listShown}
                    onToggle={() => setListShown(!listShown)}
                    className="hidden md:flex"
                />
            )}
            <Drawer open={drawer} onClose={() => setDrawer(false)}>
                <DrawerNav {...nav} onClose={() => setDrawer(false)} />
            </Drawer>
            <div className="flex min-w-0 flex-1 flex-col md:py-2 md:pe-2">
                <PageHeader drawerOpen={drawer} onMenu={() => setDrawer(true)} onSearch={() => setPalette(true)} />
                <ViewingAsBanner />
                <main
                    id="main"
                    className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-canvas md:rounded-xl"
                >
                    <ListFoldContext.Provider value={setHeld}>{children}</ListFoldContext.Provider>
                </main>
            </div>
            <LiveRegion />
            <CommandPalette
                open={palette}
                onClose={() => setPalette(false)}
                path={pannier.path}
                theme={theme}
                onTheme={setTheme}
                list={hasList ? { shown: listShown, onChange: setListShown } : undefined}
            />
        </div>
    );
}

// PageHeader is the slim bar of narrow screens: the menu that opens the
// navigation as a drawer, the site, and search. It is translucent over
// the shell, as the drawer is.
function PageHeader({
    drawerOpen,
    onMenu,
    onSearch,
}: {
    drawerOpen: boolean;
    onMenu: () => void;
    onSearch: () => void;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    return (
        <header className="flex h-12 shrink-0 items-center gap-1 border-b border-line bg-raised/80 px-2 backdrop-blur-xl md:hidden">
            <IconButton
                icon={MenuIcon}
                label={t('shell.openMenu')}
                aria-expanded={drawerOpen}
                aria-haspopup="dialog"
                onClick={onMenu}
            />
            <Link
                href={paths.home}
                className="flex min-w-0 items-center gap-2 rounded-md px-1 py-1 font-semibold tracking-tight"
            >
                <Logo />
                <span className="truncate">{pannier.name}</span>
            </Link>
            <div className="flex-1" />
            <IconButton icon={Search} label={t('shell.search')} onClick={onSearch} />
            <NotificationBell align="end" />
        </header>
    );
}

// LiveRegion is the shell's one polite live region (WCAG 4.1.3): it says
// "2 new notifications" when a poll finds more, and "All marked as read."
// Never assertive: none of this is worth interrupting a sentence.
function LiveRegion() {
    const [text, setText] = useState('');
    useEffect(() => {
        let timer: number | undefined;
        const off = onAnnounce((next) => {
            // Emptied first, so the same sentence twice is said twice.
            setText('');
            window.clearTimeout(timer);
            timer = window.setTimeout(() => setText(next), 100);
        });
        return () => {
            off();
            window.clearTimeout(timer);
        };
    }, []);
    return (
        <div role="status" aria-live="polite" aria-atomic="true" className="sr-only" data-testid="shell-live">
            {text}
        </div>
    );
}

// Drawer holds the navigation on narrow screens: a modal <dialog> at the
// inline start, which keeps focus inside, closes on Escape by itself, and here also
// on a click beside it.
function Drawer({ open, onClose, children }: { open: boolean; onClose: () => void; children: ReactNode }) {
    const ref = useRef<HTMLDialogElement>(null);
    useEffect(() => {
        const d = ref.current;
        if (!d) {
            return;
        }
        if (open && !d.open) {
            d.showModal();
        } else if (!open && d.open) {
            d.close();
        }
    }, [open]);
    return (
        <dialog
            ref={ref}
            aria-label={t('shell.mainNav')}
            onClose={onClose}
            onClick={(e) => e.target === ref.current && onClose()}
            className="animate-drawer m-0 h-dvh max-h-dvh w-72 max-w-[85vw] border-0 bg-shell/90 p-0 text-fg shadow-pop backdrop-blur-xl"
        >
            {open && children}
        </dialog>
    );
}

// useRememberDocument adds the open document to this browser's recent list
// (lib/recent.ts), for the command palette and home, and takes a deleted
// one off it.
function useRememberDocument(
    component: string,
    user: string | undefined,
    collection: CollectionMeta | undefined,
    document: DocumentProps | undefined,
) {
    const record = document?.record?.id ? document.record : null;
    const id = record?.id;
    const current = component === 'Document' && document?.viewing === 0 && !document.deleted;
    const title = record && collection ? display(record[collection.titleField]) : '';
    useEffect(() => {
        if (!user || !collection || !id || component !== 'Document') {
            return;
        }
        if (document?.deleted) {
            forgetDocument(user, collection.name, id);
        } else if (current) {
            rememberDocument(user, { collection: collection.name, id, title });
        }
        // The document's identity and title are what count.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [component, user, collection?.name, id, title, current, document?.deleted]);
}
