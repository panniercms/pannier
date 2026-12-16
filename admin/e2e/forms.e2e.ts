import type { Page } from '@playwright/test';

import { expect, settle, test, toasts } from './fixtures';

// Forms and submissions (ADR 0034). The reference app's seeder makes a
// contact form, a Contact page that shows it, and two submissions.

async function openContactForm(page: Page) {
    await page.goto('/admin/collections/forms');
    await page.getByText('Contact us').first().click();
    await page.waitForURL(/\/admin\/collections\/forms\/[0-9a-f-]{36}/);
    await settle(page);
}

test('a form is edited with the block editor, beside its submissions', async ({ page }) => {
    await openContactForm(page);
    const tabs = page.getByRole('navigation', { name: 'Form and submissions' });
    await expect(tabs.getByRole('link', { name: 'Form' })).toHaveAttribute('aria-current', 'page');
    // Each question is a block, shown with its type and name.
    await expect(page.getByRole('button', { name: /^1\s*Text\s*· name/ })).toBeVisible();
    await expect(page.getByRole('button', { name: /^5\s*Consent\s*· privacy/ })).toBeVisible();
    // The block menu offers the field types.
    await page.getByRole('button', { name: /^Add to / }).click();
    await expect(page.getByRole('menuitem', { name: /Paragraph/ })).toBeVisible();
    await page.keyboard.press('Escape');

    await tabs.getByRole('link', { name: /Submissions/ }).click();
    await page.waitForURL(/\/admin\/forms\/[0-9a-f-]{36}\/submissions/);
    await expect(page.getByRole('heading', { level: 1, name: 'Contact us' })).toBeVisible();
});

test('the submissions table filters, opens a submission and changes its status', async ({ page }) => {
    await openContactForm(page);
    await page
        .getByRole('navigation', { name: 'Form and submissions' })
        .getByRole('link', { name: /Submissions/ })
        .click();
    await settle(page);
    const table = page.getByRole('table');
    await expect(table.getByRole('cell', { name: 'Grace Hopper' })).toBeVisible();
    await expect(table.getByRole('cell', { name: 'Alan Turing' })).toBeVisible();

    // Text in any answer, kept in the URL.
    await page.getByRole('searchbox', { name: 'Text in any answer' }).fill('moth');
    await page.getByRole('button', { name: 'Apply' }).click();
    await page.waitForURL(/search=moth/);
    await expect(table.getByRole('cell', { name: 'Alan Turing' })).toHaveCount(0);
    await expect(table.getByRole('cell', { name: 'Grace Hopper' })).toBeVisible();

    // The pane shows each answer under its label, and the consent record.
    await table.locator('tbody th button').first().click();
    const pane = page.getByRole('dialog', { name: 'Submission' });
    await expect(pane.getByText('The article on the moth was a delight.')).toBeVisible();
    await expect(pane.getByText(/Agreed to “We keep your message/)).toBeVisible();
    await pane.getByRole('button', { name: 'Mark as done' }).click();
    await expect(toasts(page).getByText(/Marked 1 submission as done/)).toBeVisible();
});

test('the Roles editor lists every form and each form under Submissions', async ({ page }) => {
    await page.goto('/admin/roles');
    await page
        .getByRole('link', { name: /Editor/ })
        .first()
        .click();
    await settle(page);
    await expect(page.getByRole('rowheader', { name: 'All forms' })).toBeVisible();
    await expect(page.getByRole('rowheader', { name: 'Contact us' })).toBeVisible();
    await expect(page.getByRole('checkbox', { name: /Publish.*All forms/ })).toBeDisabled();
});

test.describe('the public form', () => {
    test.use({ storageState: { cookies: [], origins: [] } });

    test('works without JavaScript: errors tied to fields, focus on the first, then the confirmation', async ({
        browser,
        baseURL,
    }) => {
        const context = await browser.newContext({ baseURL, javaScriptEnabled: false });
        const page = await context.newPage();
        await page.goto('/pages/contact');
        await page.getByRole('button', { name: 'Send message' }).click();
        await page.waitForLoadState('load');
        await expect(page.getByRole('heading', { name: 'There is a problem' })).toBeVisible();
        const name = page.getByRole('textbox', { name: /Your name/ });
        await expect(name).toBeFocused();
        await expect(name).toHaveAttribute('aria-invalid', 'true');
        await expect(name).toHaveAccessibleDescription('This field is required.');

        await name.fill('Ada Lovelace');
        await page.getByRole('textbox', { name: /Email/ }).fill('ada@example.com');
        await page.getByRole('radio', { name: 'A question' }).check();
        await page.getByRole('textbox', { name: /Message/ }).fill('Hello from a browser test.');
        await page.getByRole('checkbox', { name: /I agree/ }).check();
        await page.getByRole('button', { name: 'Send message' }).click();
        await expect(page.getByText('Thank you. We read every message')).toBeVisible();
        await context.close();
    });
});
