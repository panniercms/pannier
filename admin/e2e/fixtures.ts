import AxeBuilder from '@axe-core/playwright';
import { test as base, expect, type Browser, type BrowserContext, type Page } from '@playwright/test';

import { admin } from './account';

export { admin };

// The WCAG 2.2 AA rules, as in docs/accessibility.md.
const tags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

// Known violations, each with the reason it is allowed and the selector of
// the nodes it is allowed on. Remove an entry once it is fixed; a stale one
// does no harm but hides nothing either. Keep this list short.
const allowed: { rule: string; selector: RegExp; why: string }[] = [];

// watchPolicy records every Content-Security-Policy violation in the
// context's pages and frames into found: the securitypolicyviolation events,
// and the console's reports of them.
async function watchPolicy(context: BrowserContext, found: string[]) {
    await context.exposeBinding('__pannierPolicyViolation', ({ frame }, what: string) => {
        found.push(`${what} (on ${frame.url()})`);
    });
    await context.addInitScript(() => {
        document.addEventListener('securitypolicyviolation', (e) => {
            const report = (window as unknown as { __pannierPolicyViolation?: (what: string) => void })
                .__pannierPolicyViolation;
            report?.(
                `${e.effectiveDirective} blocked ${e.blockedURI || 'inline'} at ${e.sourceFile}:${e.lineNumber}` +
                    (e.sample ? ` "${e.sample}"` : ''),
            );
        });
    });
    context.on('console', (message) => {
        if (/Content Security Policy/i.test(message.text())) {
            found.push(`console: ${message.text()}`);
        }
    });
}

export const test = base.extend<{ contentSecurityPolicy: string[] }>({
    // The address global-setup.ts started Pannier on.
    baseURL: async ({ baseURL }, use) => {
        const url = process.env.PANNIER_E2E_URL ?? baseURL;
        if (!url) {
            throw new Error('PANNIER_E2E_URL is not set: run the tests with `npm run test:e2e`.');
        }
        await use(url);
    },
    // Every test fails on a Content-Security-Policy violation, in its own
    // context or in one it opens (docs/security/csp.md), so the whole suite
    // checks that the admin's policy allows what the admin does.
    contentSecurityPolicy: [
        async ({ context, browser }, use) => {
            const found: string[] = [];
            await watchPolicy(context, found);
            const newContext = browser.newContext.bind(browser);
            browser.newContext = async (...args) => {
                const opened = await newContext(...args);
                await watchPolicy(opened, found);
                return opened;
            };
            try {
                await use(found);
            } finally {
                browser.newContext = newContext;
            }
            expect(found, 'Content-Security-Policy violations').toEqual([]);
        },
        { auto: true },
    ],
});

export { expect };

// settle waits until the page has rendered and its fonts are in, so axe
// measures what the user sees.
export async function settle(page: Page) {
    await page.waitForLoadState('networkidle');
    await page.evaluate(() => document.fonts.ready);
    // Skeletons and transitions finish.
    await page.waitForTimeout(150);
}

// expectAccessible runs axe on the page and fails with a readable list of
// the violations that are not allowed.
export async function expectAccessible(page: Page, what: string) {
    await settle(page);
    const result = await new AxeBuilder({ page }).withTags(tags).analyze();
    const found = result.violations.flatMap((v) =>
        v.nodes
            .filter((n) => !allowed.some((a) => a.rule === v.id && a.selector.test(n.target.join(' '))))
            .map(
                (n) =>
                    `${v.id} (${v.impact}): ${n.target.join(' ')}\n    ${n.failureSummary?.replace(/\n/g, '\n    ')}`,
            ),
    );
    expect(found, `axe violations on ${what}`).toEqual([]);
}

// toasts is the visible region of toasts. A toast's sentence is also in a
// screen-reader live region for a moment (Toasts.tsx), so a bare getByText
// on it can match twice; look for toasts here instead.
export function toasts(page: Page) {
    return page.getByRole('region', { name: 'Notifications' });
}

// account is the account's button: the avatar in the rail, or in the drawer
// on a narrow screen (open it first). In the drawer its name says how many
// notifications are unread; in the rail the bell above it does.
export function account(page: Page) {
    return page.getByRole('button', { name: /^Account: / });
}

// bell is the notifications bell: in the rail, or in the slim header on a
// narrow screen. Its name says how many notifications are unread.
export function bell(page: Page) {
    return page.getByRole('button', { name: /^Notifications(, \d+ unread)?$/ });
}

// confirmIfAsked passes "Confirm it's you", which creating or rotating a
// token asks for unless the admin proved who they are in the last 5
// minutes (ADR 0038, note of 2026-12-11). Whether it asks depends on when
// global-setup signed in, which on a slow run is long before, so it waits
// for either the question or what comes after it (by default the new
// token's secret).
export async function confirmIfAsked(page: Page, after = page.getByTestId('token-secret')) {
    const ask = page.getByRole('dialog', { name: 'Confirm it’s you' });
    await expect(ask.or(after)).toBeVisible();
    if (await ask.isVisible()) {
        await ask.getByLabel('Current password').fill(admin.password);
        await ask.getByRole('button', { name: 'Confirm', exact: true }).click();
        await expect(ask).toBeHidden();
    }
}

// openNotifications opens the notifications panel the way a person does:
// the account menu's Notifications item, from the rail, or from the drawer
// on a narrow screen. It returns the panel.
export async function openNotifications(page: Page) {
    if ((page.viewportSize()?.width ?? 0) < 768) {
        await page.getByRole('button', { name: 'Open menu' }).click();
    }
    await account(page).click();
    await page.getByRole('menuitem', { name: /^Notifications/ }).click();
    return page.getByRole('dialog', { name: 'Notifications' });
}

// signInAs signs in as another person (global-setup.ts) in a context of
// their own, so the shared admin's session is left alone. Close the
// context when done.
export async function signInAs(browser: Browser, baseURL: string | undefined, email: string) {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, email);
    return { context, page };
}

// signInWithForm signs in on the sign-in page and waits for the admin.
// Every test signs in from the same address, and the per-address limit
// counts successful sign-ins too (20 a minute), so a busy run can be told
// to wait: it waits longer each time (a refused try counts too), then
// opens the page again and retries. Callers that sign in several people
// give their test more time. to is where a successful sign-in lands: the
// admin, or the page that sets up a required second factor.
export async function signInWithForm(page: Page, email: string, to: string | RegExp = /\/admin\/$/) {
    const throttled = page.getByText(/Too many failed sign-in attempts\. Try again in (\d+) seconds?\./);
    for (let attempt = 0; attempt < 5; attempt++) {
        await page.goto('/admin/login');
        await page.getByLabel('Email').fill(email);
        await page.getByLabel('Password', { exact: true }).fill(admin.password);
        await page.getByRole('button', { name: 'Sign in', exact: true }).click();
        const outcome = await Promise.race([
            page.waitForURL(to).then(() => 'in' as const),
            throttled.waitFor().then(() => 'wait' as const),
        ]);
        if (outcome === 'in') {
            // As for the shared admin (global-setup.ts), pages open with the
            // form. Someone sent to set up a second factor has no editor yet.
            await setPreviewChoices(page, { open: { pages: false } }).catch(() => undefined);
            return;
        }
        const seconds = Number((await throttled.textContent())?.match(/in (\d+) second/)?.[1] ?? 3);
        const wait = (seconds + 2) * 1000 * (attempt + 1);
        // Another test's failed sign-ins can throttle this one; the wait
        // must not count against the test's own time.
        test.info().setTimeout(test.info().timeout + wait);
        await page.waitForTimeout(wait);
    }
    throw new Error('still refused after five sign-in attempts');
}

// shot saves a screenshot under PANNIER_E2E_SHOTS when it is set, for a
// person reviewing a change; nothing otherwise.
export async function shot(page: Page, name: string, locator?: ReturnType<Page['locator']>) {
    const dir = process.env.PANNIER_E2E_SHOTS;
    if (!dir) {
        return;
    }
    const path = `${dir}/${name}.png`;
    await (locator ? locator.screenshot({ path }) : page.screenshot({ path }));
}

// setPreviewChoices replaces the signed-in person's Preview choices in this
// browser (lib/previewPrefs.ts): which collections open in Preview, the
// edit pane's widths and folds. global-setup.ts closes Preview for pages;
// a test about Preview's defaults passes {}. Call it on an admin page, then
// open the page to test.
export async function setPreviewChoices(
    page: Page,
    prefs: { open?: Record<string, boolean>; pane?: Record<string, number>; folded?: Record<string, boolean> },
) {
    // The person's id, from a fresh page: the one loaded first may be the
    // sign-in page, which Inertia left without a full load.
    await page.evaluate(async (p) => {
        const html = await (await fetch('/admin/')).text();
        const doc = new DOMParser().parseFromString(html, 'text/html');
        const data = doc.querySelector('script[data-page="app"]')?.textContent ?? '{}';
        const id = (JSON.parse(data) as { props?: { auth?: { user?: { id?: string } } } }).props?.auth?.user?.id;
        if (!id) {
            throw new Error('setPreviewChoices: not signed in');
        }
        localStorage.setItem(`pannier.preview.${id}`, JSON.stringify({ open: {}, pane: {}, folded: {}, ...p }));
    }, prefs);
}
