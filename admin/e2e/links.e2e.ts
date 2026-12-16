import type { Browser, Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Invites and password reset (ADR 0038): the pages a person opens from a
// link, checked with axe and walked with the keyboard. Mail is not set up
// in these tests, so Users shows each link once to copy, as it does on a
// site without mail.

// guest opens a page in a new browser context that is not signed in.
async function guest(browser: Browser, baseURL: string | undefined): Promise<Page> {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    return context.newPage();
}

// shownLink reads the link Users shows once, to copy.
async function shownLink(page: Page): Promise<string> {
    await expect(page.getByText('Copy the link now. It is shown only once.')).toBeVisible();
    const link = (await page.locator('code').first().textContent()) ?? '';
    expect(link).toMatch(/\/admin\/(invite|reset)\/[A-Za-z0-9_-]{43}$/);
    return link;
}

test('an invite is accepted and a reset link sets a new password, by keyboard', async ({ page, browser, baseURL }) => {
    test.setTimeout(60_000);
    const email = `grace-${Date.now()}@example.com`;

    // An administrator invites Grace. Without mail, the link is shown once.
    await page.goto('/admin/users/new');
    await page.getByLabel('Email').fill(email);
    await page.getByRole('button', { name: 'Create the link' }).click();
    const invite = await shownLink(page);
    await expectAccessible(page, 'a pending invite with its link');

    // Grace opens it: the secret leaves the address at once.
    const grace = await guest(browser, baseURL);
    await grace.goto(invite);
    await expect(grace).toHaveURL(/\/admin\/invite$/);
    await expect(grace.getByRole('heading', { level: 1 })).toBeVisible();
    await expectAccessible(grace, 'accepting an invite');

    // The name field has focus; Tab reaches the password, Show password and
    // the button, in that order, and Enter submits.
    const name = grace.getByLabel('Your name');
    await expect(name).toBeFocused();
    await grace.keyboard.type('Grace Hopper');
    await grace.keyboard.press('Tab');
    await expect(grace.getByLabel('Password', { exact: true })).toBeFocused();
    await grace.keyboard.type('grace-long-enough-password');
    await grace.keyboard.press('Tab');
    const show = grace.getByRole('button', { name: 'Show password' });
    await expect(show).toBeFocused();
    await grace.keyboard.press('Enter');
    await expect(show).toHaveAttribute('aria-pressed', 'true');
    await expect(grace.getByLabel('Password', { exact: true })).toHaveAttribute('type', 'text');
    await grace.keyboard.press('Tab');
    await expect(grace.getByRole('button', { name: 'Create your account' })).toBeFocused();
    await grace.keyboard.press('Enter');
    await expect(grace).toHaveURL(/\/admin\/$/);
    await expect(grace.getByText(/^Welcome to /).first()).toBeVisible();

    // Used once: the same link now shows the one page for dead links.
    const again = await guest(browser, baseURL);
    await again.goto(invite);
    await expect(again.getByRole('heading', { name: 'This link no longer works' })).toBeVisible();
    await expectAccessible(again, 'a link that no longer works');

    // The administrator gets Grace a reset link from her menu.
    await page.goto('/admin/users');
    await page
        .getByRole('link', { name: /Grace Hopper/ })
        .first()
        .click();
    await page.getByRole('button', { name: 'More for Grace Hopper' }).click();
    await page.getByRole('menuitem', { name: 'Get a reset link' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Get a reset link' }).click();
    const reset = await shownLink(page);

    const forgetful = await guest(browser, baseURL);
    await forgetful.goto(reset);
    await expect(forgetful).toHaveURL(/\/admin\/reset$/);
    await expect(forgetful.getByText(email)).toBeVisible();
    await expectAccessible(forgetful, 'choosing a new password');
    const password = forgetful.getByLabel('New password');
    await expect(password).toBeFocused();
    await forgetful.keyboard.type('a-brand-new-password');
    await forgetful.keyboard.press('Tab');
    await expect(forgetful.getByRole('button', { name: 'Show password' })).toBeFocused();
    await forgetful.keyboard.press('Tab');
    await expect(forgetful.getByRole('button', { name: 'Save and sign in' })).toBeFocused();
    await forgetful.keyboard.press('Enter');
    await expect(forgetful).toHaveURL(/\/admin\/$/);

    // Grace's first browser was signed out by the new password.
    await grace.goto('/admin/');
    await expect(grace).toHaveURL(/\/admin\/login$/);
});

test('without mail, the sign-in page says to ask an administrator', async ({ browser, baseURL }) => {
    const page = await guest(browser, baseURL);
    await page.goto('/admin/login');
    await settle(page);
    await expect(page.getByText('Forgot your password? Ask an administrator for a reset link.')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Forgot password?' })).toHaveCount(0);
    // And "Forgot password?" itself leads back to it.
    await page.goto('/admin/forgot-password');
    await expect(page).toHaveURL(/\/admin\/login$/);
});
