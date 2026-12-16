import { useEffect, useRef } from 'react';

export const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

export const modKey = isMac ? '⌘' : 'Ctrl';

// modShortcut is ⌘ (Ctrl elsewhere) plus keys, as aria-keyshortcuts writes it.
export function modShortcut(keys: string): string {
    return `${isMac ? 'Meta' : 'Control'}+${keys}`;
}

// useHotkey runs handler when the key is pressed with ⌘ (Ctrl elsewhere).
// With shift, it needs Shift as well; without, Shift must be up, so ⌘S and
// ⌘⇧S can mean different things.
export function useHotkey(key: string, handler: (e: KeyboardEvent) => void, enabled = true, shift = false) {
    const ref = useRef(handler);
    ref.current = handler;
    useEffect(() => {
        if (!enabled) {
            return;
        }
        function onKey(e: KeyboardEvent) {
            if ((isMac ? e.metaKey : e.ctrlKey) && e.shiftKey === shift && e.key.toLowerCase() === key) {
                e.preventDefault();
                ref.current(e);
            }
        }
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [key, enabled, shift]);
}

// Inputs whose keys are not text: a shortcut pressed on one is not typing.
const notText = new Set(['checkbox', 'radio', 'button', 'submit', 'reset', 'range', 'color', 'file', 'image']);

// isTyping says whether keys pressed on target are the user's: in a text
// input, a text area, a rich text editor, a select or a menu. Shortcuts
// that mean something there too (a plain letter, ⌘Z) leave them alone.
export function isTyping(target: EventTarget | null): boolean {
    if (!(target instanceof Element)) {
        return false;
    }
    if (target instanceof HTMLInputElement) {
        return !notText.has(target.type);
    }
    return !!target.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"], [role=menu]');
}

// usePlainKey runs handler when the key is pressed on its own, with no
// modifier, while the user is not typing: keys pressed in an input, a
// text area, a rich text editor or a select, in a menu or with a dialog
// open are theirs.
export function usePlainKey(key: string, handler: (e: KeyboardEvent) => void, enabled = true) {
    const ref = useRef(handler);
    ref.current = handler;
    useEffect(() => {
        if (!enabled) {
            return;
        }
        function onKey(e: KeyboardEvent) {
            if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey || e.key.toLowerCase() !== key) {
                return;
            }
            if (isTyping(e.target) || document.querySelector('dialog[open]')) {
                return;
            }
            e.preventDefault();
            ref.current(e);
        }
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [key, enabled]);
}
