import {
    useEffect,
    useRef,
    type FocusEvent as ReactFocusEvent,
    type KeyboardEvent as ReactKeyboardEvent,
    type RefObject,
} from 'react';

import { inlineArrow, isRtl } from '@/lib/direction';

// useRovingFocus makes a group of buttons one stop in the Tab order, as the
// WAI-ARIA patterns for a toolbar, a tab list and a radio group ask: Tab
// enters the group on its chosen item (the selected tab, the checked radio)
// or else the one used last, the arrow keys move between the items and
// wrap around, and Home and End jump to the first and the last. Disabled
// buttons are skipped. A radio group also takes the up and down arrows.
//
// With activate, moving to an item also chooses it (clicks it), as tabs
// and radios do; a toolbar only moves focus.
//
// Give the group (the element with the role) the returned ref, onKeyDown
// and onFocus. The tab stops are set in the DOM after every render, since
// buttons come and go and turn disabled.
export function useRovingFocus<T extends HTMLElement>({ activate = false }: { activate?: boolean } = {}): {
    ref: RefObject<T | null>;
    onKeyDown: (e: ReactKeyboardEvent) => void;
    onFocus: (e: ReactFocusEvent) => void;
} {
    const ref = useRef<T>(null);
    const current = useRef<HTMLElement | null>(null);

    // The group's own buttons, not those of a group inside it.
    const own = () =>
        Array.from(ref.current?.querySelectorAll<HTMLElement>('button') ?? []).filter(
            (el) => el.parentElement?.closest('[role=toolbar], [role=tablist], [role=radiogroup]') === ref.current,
        );
    const items = () => own().filter((el) => !(el as HTMLButtonElement).disabled);
    const chosen = (el: HTMLElement) =>
        el.getAttribute('aria-selected') === 'true' || el.getAttribute('aria-checked') === 'true';

    function settle(to?: HTMLElement | null) {
        const all = items();
        const stop =
            (to && all.includes(to) ? to : null) ??
            all.find(chosen) ??
            (current.current && all.includes(current.current) ? current.current : null) ??
            all[0];
        current.current = stop ?? null;
        for (const el of own()) {
            el.tabIndex = el === stop ? 0 : -1;
        }
    }

    // After every render of the group's owner.
    useEffect(() => settle());

    return {
        ref,
        onFocus(e) {
            if (e.target instanceof HTMLElement && e.target !== ref.current) {
                settle(e.target);
            }
        },
        onKeyDown(e) {
            const all = items();
            if (!(e.target instanceof HTMLElement) || !all.includes(e.target)) {
                return;
            }
            const vertical = ref.current?.getAttribute('role') === 'radiogroup';
            const at = all.indexOf(e.target);
            let next: number;
            // Right to left, the left arrow goes to the next item.
            switch (inlineArrow(e.key, isRtl(ref.current))) {
                case 'ArrowRight':
                    next = at + 1;
                    break;
                case 'ArrowLeft':
                    next = at - 1;
                    break;
                case 'ArrowDown':
                    if (!vertical) {
                        return;
                    }
                    next = at + 1;
                    break;
                case 'ArrowUp':
                    if (!vertical) {
                        return;
                    }
                    next = at - 1;
                    break;
                case 'Home':
                    next = 0;
                    break;
                case 'End':
                    next = all.length - 1;
                    break;
                default:
                    return;
            }
            e.preventDefault();
            const target = all[(next + all.length) % all.length];
            if (!target) {
                return;
            }
            settle(target);
            target.focus();
            if (activate) {
                target.click();
            }
        },
    };
}
