import './app.css';
import { createInertiaApp, router } from '@inertiajs/react';

import { pageExpiredEvent } from '@/lib/expired';
import { installInputMode } from '@/lib/inputMode';
import { installNavigationFocus } from '@/lib/navigation';
import { boot } from '@/lib/language';
import { cspNonce } from '@/lib/nonce';

const pages = import.meta.glob('./pages/*.tsx', { eager: true });

// The interface language's catalogue is loaded before the first render, so
// the admin never draws in English first (lib/language.ts).
void boot(
    document.documentElement,
    document.querySelector<HTMLLinkElement>('link[data-pannier-catalogue]')?.href ?? null,
    () =>
        createInertiaApp({
            resolve: (name) => {
                const page = pages[`./pages/${name}.tsx`];
                if (!page) {
                    throw new Error(`The admin has no page named ${name}.`);
                }
                return page as never;
            },
            progress: { color: '#2563eb' },
            // The progress bar's <style> element needs the page's nonce.
            nonce: cspNonce,
        }),
);

// Each visit to another page moves focus to its heading and announces it
// (lib/navigation.ts).
installNavigationFocus();

// The strong focus ring shows while someone moves with the keyboard
// (lib/inputMode.ts).
installInputMode();

// An expired form (the CSRF token no longer matches, a 403 that Laravel Go
// marks with X-CSRF-Error) should not open the raw error response. Signed-in
// pages show a message and keep what was typed (the response has already
// refreshed the token, so trying again works); other pages, such as the
// login page, reload.
router.on('httpException', (event) => {
    if (event.detail.response.headers['x-csrf-error'] !== 'token-mismatch') {
        return;
    }
    event.preventDefault();
    const handled = !window.dispatchEvent(new CustomEvent(pageExpiredEvent, { cancelable: true }));
    if (!handled) {
        window.location.reload();
    }
});
