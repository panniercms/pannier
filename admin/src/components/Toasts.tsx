import { usePage } from '@inertiajs/react';
import { CircleAlert, CircleCheck, X } from 'lucide-react';
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';

import { t } from '@/lib/i18n';
import { isMac, isTyping, modKey } from '@/lib/keys';

import { Kbd } from './ui';

type ToastTone = 'success' | 'error';

// ToastAction is a button in the toast, such as Undo. An action with undo
// set also runs on ⌘Z (Ctrl+Z elsewhere) while the toast is shown.
export interface ToastAction {
    label: string;
    onSelect: () => void;
    undo?: boolean;
}

interface Toast {
    id: number;
    tone: ToastTone;
    message: string;
    action?: ToastAction;
}

type ShowToast = (message: string, tone?: ToastTone, action?: ToastAction) => void;

const ToastContext = createContext<ShowToast>(() => {});

// useToast returns a function that shows a short message in the corner,
// with an optional action such as Undo.
export function useToast() {
    return useContext(ToastContext);
}

// How a toast's action is reached without a mouse (docs/accessibility.md):
//
//   - ⌘Z (Ctrl+Z) runs the newest Undo while focus is not in a text field,
//     a rich text editor, a select, a menu or a dialog, whose own undo it
//     leaves alone. The toast shows the keys, and the message read out
//     says them.
//   - F6 moves focus to the newest toast, in a region named Notifications;
//     F6 again, or Escape, which also dismisses it, returns focus to where
//     it was.
//   - A toast with an action has no time limit: it stays until it is used
//     or dismissed, or until another page is opened (WCAG 2.2.1). The
//     others go after 4 seconds (errors after 9), except while the pointer
//     is over them or focus is in them (1.4.13).
export function ToastProvider({ children }: { children: ReactNode }) {
    const [toasts, setToasts] = useState<Toast[]>([]);
    const latest = useRef(toasts);
    latest.current = toasts;
    const next = useRef(1);
    const timers = useRef(new Map<number, number>());
    const region = useRef<HTMLElement>(null);
    // Where focus was before F6 brought it into the toasts.
    const returnTo = useRef<HTMLElement | null>(null);
    // What screen readers hear: two live regions that are always on the
    // page, since one added together with its message is often not read
    // (WCAG 4.1.3). Errors interrupt; the rest waits its turn.
    const [said, setSaid] = useState<{ polite: string; alert: string }>({ polite: '', alert: '' });

    const dismiss = useCallback((id: number) => {
        window.clearTimeout(timers.current.get(id));
        timers.current.delete(id);
        setToasts((all) => all.filter((item) => item.id !== id));
    }, []);

    const schedule = useCallback(
        (item: Toast) => {
            window.clearTimeout(timers.current.get(item.id));
            if (item.action) {
                return;
            }
            timers.current.set(
                item.id,
                window.setTimeout(() => dismiss(item.id), item.tone === 'error' ? 9000 : 4000),
            );
        },
        [dismiss],
    );
    const hold = useCallback((id: number) => window.clearTimeout(timers.current.get(id)), []);

    // goBack returns focus to where it was before F6, or to the page.
    const goBack = useCallback(() => {
        const to = returnTo.current;
        returnTo.current = null;
        (to?.isConnected ? to : window.document.getElementById('main'))?.focus();
    }, []);

    // close removes a toast; with focus in it, focus goes back first, so
    // it is not left on the page's body.
    const close = useCallback(
        (id: number) => {
            const el = window.document.getElementById(`toast-${id}`);
            if (el?.contains(window.document.activeElement)) {
                goBack();
            }
            dismiss(id);
        },
        [dismiss, goBack],
    );

    const run = useCallback(
        (item: Toast) => {
            close(item.id);
            item.action?.onSelect();
        },
        [close],
    );

    const show = useCallback(
        (message: string, tone: ToastTone = 'success', action?: ToastAction) => {
            const item = { id: next.current++, tone, message, action };
            setToasts((all) => [...all.filter((other) => other.message !== message), item].slice(-4));
            schedule(item);
            const key = tone === 'error' ? 'alert' : 'polite';
            const spoken = action?.undo
                ? t('toast.undoHint', { message, keys: isMac ? '⌘Z' : 'Ctrl+Z' })
                : action
                  ? t('toast.actionHint', { message, action: action.label })
                  : message;
            // Emptied first, so the same message twice is read twice.
            setSaid((now) => ({ ...now, [key]: '' }));
            window.setTimeout(() => setSaid((now) => ({ ...now, [key]: spoken })), 50);
        },
        [schedule],
    );

    // A toast's action belongs to the page it was shown on.
    const path = usePage().url.split('?')[0];
    useEffect(() => {
        setToasts((all) => all.filter((item) => !item.action));
    }, [path]);

    useEffect(() => {
        function onKey(e: KeyboardEvent) {
            if (e.defaultPrevented || window.document.querySelector('dialog[open]')) {
                return;
            }
            const all = latest.current;
            const inside = region.current?.contains(window.document.activeElement) ?? false;
            if (e.key === 'F6' && !e.metaKey && !e.ctrlKey && !e.altKey && (inside || all.length > 0)) {
                e.preventDefault();
                if (inside) {
                    goBack();
                    return;
                }
                const newest = all[all.length - 1];
                returnTo.current =
                    window.document.activeElement instanceof HTMLElement ? window.document.activeElement : null;
                window.document.querySelector<HTMLElement>(`#toast-${newest?.id} button`)?.focus();
                return;
            }
            if (e.key === 'Escape' && inside) {
                const el = (window.document.activeElement as HTMLElement).closest<HTMLElement>('[data-toast]');
                const item = all.find((it) => `toast-${it.id}` === el?.id);
                if (item) {
                    e.preventDefault();
                    close(item.id);
                }
                return;
            }
            const mod = isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
            if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'z' && !isTyping(e.target)) {
                const undo = [...all].reverse().find((it) => it.action?.undo);
                if (undo) {
                    e.preventDefault();
                    run(undo);
                }
            }
        }
        // In the capture phase, so the rail's and other window handlers of
        // Escape see that a toast took it.
        window.addEventListener('keydown', onKey, true);
        return () => window.removeEventListener('keydown', onKey, true);
    }, [close, goBack, run]);

    useEffect(() => {
        const all = timers.current;
        return () => all.forEach((timer) => window.clearTimeout(timer));
    }, []);

    const value = useMemo(() => show, [show]);

    return (
        <ToastContext.Provider value={value}>
            {children}
            <div className="sr-only" role="status">
                {said.polite}
            </div>
            <div className="sr-only" role="alert">
                {said.alert}
            </div>
            {/* A named region, so F6 and a screen reader's landmarks list
                find it; only while it has toasts, so the list stays short. */}
            <section
                ref={region}
                aria-label={toasts.length > 0 ? t('toast.region') : undefined}
                className="pointer-events-none fixed inset-x-0 bottom-14 z-50 flex flex-col items-center gap-2 p-4 sm:items-end"
            >
                {toasts.map((item) => (
                    <div
                        key={item.id}
                        id={`toast-${item.id}`}
                        data-toast=""
                        onMouseEnter={() => hold(item.id)}
                        onMouseLeave={() => schedule(item)}
                        onFocus={() => hold(item.id)}
                        onBlur={(e) => !e.currentTarget.contains(e.relatedTarget) && schedule(item)}
                        className="animate-toast pointer-events-auto flex w-full max-w-sm items-start gap-2.5 rounded-lg border border-line bg-surface p-3 text-[13px] shadow-pop"
                    >
                        {item.tone === 'error' ? (
                            <CircleAlert className="mt-px size-4 shrink-0 text-danger" aria-hidden />
                        ) : (
                            <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
                        )}
                        <p className="flex-1">{item.message}</p>
                        {item.action && (
                            <button
                                type="button"
                                onClick={() => run(item)}
                                aria-keyshortcuts={item.action.undo ? (isMac ? 'Meta+Z' : 'Control+Z') : undefined}
                                className="-my-1 inline-flex items-center gap-1.5 rounded px-1.5 py-1 font-medium text-accent-text hover:bg-hover"
                            >
                                {item.action.label}
                                {item.action.undo && (
                                    <span className="hidden gap-0.5 sm:inline-flex" aria-hidden>
                                        <Kbd>{modKey}</Kbd>
                                        {/* i18n-ignore: a key name */}
                                        <Kbd>Z</Kbd>
                                    </span>
                                )}
                            </button>
                        )}
                        <button
                            type="button"
                            onClick={() => close(item.id)}
                            aria-label={t('common.dismiss')}
                            className="-m-1 grid size-6 shrink-0 place-items-center rounded text-subtle hover:text-fg"
                        >
                            <X className="size-3.5" aria-hidden />
                        </button>
                    </div>
                ))}
            </section>
        </ToastContext.Provider>
    );
}
