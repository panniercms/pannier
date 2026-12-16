import { router } from '@inertiajs/react';

// After a client-side visit to another page, a keyboard or screen reader
// user would be left on <body> (or on the link they followed in the
// sidebar) with nothing said. Like a full page load, the new page should
// be announced and reading should start at its top: so focus moves to the
// page's heading, or to <main> when the heading is not on screen (the
// editor's title is a field, with a hidden heading), and a polite live
// region reads the page's title (WCAG 2.4.3, 4.1.3).
//
// A visit that stays on the same page (the same component and path: a
// filter, a sort, a page of a table, a save) keeps focus and scroll where
// they are. So does one that put focus somewhere in the new page itself,
// such as the editor putting it back on the field after creating a record,
// or a page that focuses its search box.

// The page last shown, as its component and path (without the query).
let shown = '';

function place(component: string, url: string): string {
    return `${component} ${url.split(/[?#]/)[0]}`;
}

let region: HTMLElement | null = null;

// announce reads a message through a polite live region that exists before
// it is filled, so screen readers notice the change. A function is read
// when the message is set, for a title that is still being updated.
export function announce(message: string | (() => string)) {
    if (!region) {
        region = document.createElement('div');
        region.className = 'sr-only';
        region.setAttribute('aria-live', 'polite');
        region.setAttribute('aria-atomic', 'true');
        document.body.append(region);
    }
    const live = region;
    live.textContent = '';
    // A moment later, so the same title twice is read twice.
    window.setTimeout(() => (live.textContent = typeof message === 'string' ? message : message()), 100);
}

function visible(el: HTMLElement): boolean {
    const box = el.getBoundingClientRect();
    return box.width > 1 && box.height > 1;
}

// focusPage moves focus to the top of the page, without scrolling it.
function focusPage() {
    const main = document.querySelector<HTMLElement>('#main, main');
    if (!main) {
        return;
    }
    const active = document.activeElement;
    // Something in the new page already took focus: leave it there.
    if (active && active !== document.body && main.contains(active)) {
        return;
    }
    // A dialog opened by the new page keeps focus too.
    if (document.querySelector('dialog[open]')) {
        return;
    }
    const heading = main.querySelector<HTMLElement>('h1');
    const target = heading && visible(heading) ? heading : main;
    if (!target.hasAttribute('tabindex')) {
        target.setAttribute('tabindex', '-1');
    }
    target.focus({ preventScroll: true });
}

// installNavigationFocus starts listening to Inertia's navigations.
export function installNavigationFocus() {
    router.on('navigate', (event) => {
        const { page, type } = event.detail;
        const next = place(page.component, page.url);
        const changed = shown !== '' && next !== shown;
        shown = next;
        if (type === 'initial' || !changed) {
            return;
        }
        // Two frames: React has drawn the new page, and a page that puts
        // focus back itself (the editor after a save) has done so. The
        // title is read a moment later, once <Head> has set it.
        requestAnimationFrame(() =>
            requestAnimationFrame(() => {
                focusPage();
                announce(() => document.title);
            }),
        );
    });
}
