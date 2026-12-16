import type { Browser, Page } from '@playwright/test';

import { admin, expect, expectAccessible, settle, signInWithForm, test, toasts } from './fixtures';

// Rules of an application and "View as" (ADR 0043, phases 3 and 4). Cora
// Columnist (global-setup.ts) reads articles and changes her own; the
// reference app's own rules (app/content/rules.go) make an article's date
// read-only for columnists. An administrator sees her access with its
// reasons, opens the admin as she sees it, read-only, and stops.
//
// Each test signs in afresh: "View as" belongs to a session, and the
// tests' shared administrator session must never view as anyone.

const appRule = "This site's own rules let you read Date but not change it.";

async function signInAs(browser: Browser, baseURL: string | undefined, email: string): Promise<Page> {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, email);
    return page;
}

async function newArticle(page: Page, title: string): Promise<string> {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    return new URL(page.url()).pathname;
}

// dateField is the article's date, in the sidebar.
function dateField(page: Page) {
    return page.getByLabel(/^Date/).first();
}

test("an application's rule makes a field read-only, with its reason", async ({ browser, baseURL }) => {
    const cora = await signInAs(browser, baseURL, 'cora@example.com');
    await newArticle(cora, `Column ${Math.random().toString(36).slice(2, 7)}`);
    const field = dateField(cora);
    await expect(field).toHaveAttribute('aria-readonly', 'true');
    // The reason is the field's description, not only a tooltip.
    await expect(field).toHaveAccessibleDescription(new RegExp(appRule.replace(/[.']/g, '.')));
    await expectAccessible(cora, 'a field read-only by the application’s rule');
    await cora.context().close();
});

test('view as a user, read-only, and stop', async ({ browser, baseURL }) => {
    // Cora's own article, and what she sees on it herself.
    const cora = await signInAs(browser, baseURL, 'cora@example.com');
    const article = await newArticle(cora, `Viewed ${Math.random().toString(36).slice(2, 7)}`);
    await cora.context().close();

    const page = await signInAs(browser, baseURL, admin.email);
    await page.goto('/admin/roles');
    await settle(page);
    // By keyboard: View as… opens the dialog, which picks a person.
    await page.getByRole('button', { name: 'View as…' }).focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'View the admin as someone' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Person').selectOption({ label: 'Cora Columnist (Columnist)' });
    await expectAccessible(page, 'the View as dialog');
    await dialog.getByRole('button', { name: 'Show their access' }).click();
    await page.waitForURL(/\/admin\/view-as\/[0-9a-f-]{36}$/);
    await settle(page);

    // Her access, with the reasons she sees where something is locked.
    await expect(page.getByRole('heading', { level: 1, name: 'Access of Cora Columnist' })).toBeVisible();
    const articles = page.getByTestId('access-articles');
    await expect(articles.getByText('The Columnist role may update only articles they own.')).toBeVisible();
    await expect(articles.getByText(appRule)).toBeVisible();
    await expect(
        page.getByTestId('access-authors').getByText('The Columnist role may not read authors.'),
    ).toBeVisible();
    await expectAccessible(page, 'a user’s access, explained');

    await page.getByRole('button', { name: 'Open as Cora Columnist' }).click();
    await page.waitForURL(/\/admin\/$/);
    const banner = page.getByRole('region', { name: 'Viewing as someone else' });
    await expect(banner).toContainText('Viewing as Cora Columnist (Columnist).');
    // Her rail: Content, and none of the administrator's tools.
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav.getByRole('link', { name: 'Content', exact: true })).toBeVisible();
    await expect(nav.getByRole('link', { name: 'Settings', exact: true })).toHaveCount(0);
    await expectAccessible(page, 'the admin viewed as a user, with the banner');

    // Her article, as she sees it: the date read-only, with the
    // application's reason.
    await page.goto(article);
    await settle(page);
    const field = dateField(page);
    await expect(field).toHaveAttribute('aria-readonly', 'true');
    await expect(page.getByText(appRule)).toBeVisible();
    await expect(banner).toBeVisible();

    // A read-only mode (ADR 0043, note of 2026-12-15): the form is read,
    // and nothing that would change it is offered.
    await expect(page.getByRole('textbox', { name: /^Title/ }).first()).toBeDisabled();
    await expect(page.getByRole('button', { name: /^(Save|Save draft)$/ })).toHaveCount(0);
    await page.getByRole('button', { name: 'More actions' }).click();
    await expect(page.getByRole('menuitem', { name: /^Delete/ })).toHaveCount(0);
    await expect(page.getByRole('menuitem', { name: /^Duplicate/ })).toHaveCount(0);
    await page.keyboard.press('Escape');
    // A write sent anyway is still refused, and says why.
    const refused = await page.evaluate(async (path) => {
        const xsrf = decodeURIComponent(document.cookie.match(/XSRF-TOKEN=([^;]+)/)?.[1] ?? '');
        const res = await fetch(path, {
            method: 'PATCH',
            headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-XSRF-TOKEN': xsrf },
            body: JSON.stringify({ title: 'Changed while viewing' }),
        });
        return { status: res.status, body: await res.text() };
    }, article);
    expect(refused.status).toBe(403);
    expect(refused.body).toContain('nothing can be changed');

    // A page she may not open keeps the banner, its way out, and the way
    // back to the last page.
    await page.goto('/admin/users');
    await expect(banner).toBeVisible();
    await expect(page.getByRole('heading', { level: 1, name: 'Not allowed' })).toBeVisible();
    await page.getByRole('link', { name: 'Back to the last page' }).click();
    await page.waitForURL((u) => u.pathname === article);

    // Stop, by keyboard: back to her access, as the administrator.
    await banner.getByRole('button', { name: 'Stop viewing as Cora Columnist' }).focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/view-as\/[0-9a-f-]{36}$/);
    await expect(toasts(page).getByText('You stopped viewing the admin as Cora Columnist.')).toBeVisible();
    await expect(page.getByRole('region', { name: 'Viewing as someone else' })).toHaveCount(0);
    await page.goto(article);
    await settle(page);
    await expect(page.getByRole('textbox', { name: /^Title/ }).first()).not.toHaveValue('Changed while viewing');
    await page.context().close();
});
