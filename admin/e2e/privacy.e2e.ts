import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Privacy and the email log (ADR 0034 phase 2, ADR 0035 phase 2): the
// Submissions tool with Find a person, its export and erasure, and the Mail
// tool's Log tab. Each test sends its own submission, from an address of its
// own, so it never erases what another test reads.

async function submit(page: Page, email: string, name: string) {
    const res = await page.request.post('/api/v1/forms/contact/submissions', {
        data: { name, email, topic: 'question', message: `Hello from ${name}.`, privacy: true },
    });
    expect(res.status()).toBe(201);
}

test('the Submissions tool lists the forms with their counts', async ({ page }) => {
    await page.goto('/admin/submissions');
    await expect(page.getByRole('heading', { level: 1, name: 'Submissions' })).toBeVisible();
    const forms = page.getByRole('table');
    await expect(forms.getByRole('rowheader', { name: 'Contact us' })).toBeVisible();
    await expectAccessible(page, 'the Submissions tool');
});

test('Find a person finds, exports and erases one person’s submissions', async ({ page }) => {
    const email = `erase-${Date.now()}@example.com`;
    await submit(page, email, 'Erin Erase');
    await page.goto('/admin/submissions');
    await settle(page);

    await page.getByRole('textbox', { name: 'Email address' }).fill(email.toUpperCase());
    await page.getByRole('button', { name: 'Find' }).click();
    const results = page.getByRole('heading', { name: `Found for ${email}` });
    await expect(results).toBeFocused();
    const exact = page.getByRole('group', { name: /With this address in an email field \(1\)/ });
    await expect(exact.getByRole('checkbox', { name: /Contact us, sent/ })).toBeChecked();
    await expectAccessible(page, 'Find a person with results');

    // The export downloads JSON with the submission.
    const download = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export 1 as JSON' }).click();
    expect((await download).suggestedFilename()).toMatch(/^person-export-\d{4}-\d{2}-\d{2}\.json$/);

    // Erasing asks why first.
    await page.getByRole('button', { name: 'Erase…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Erase this person’s data?' });
    await dialog.getByRole('button', { name: 'Erase', exact: true }).click();
    const note = dialog.getByRole('textbox', { name: /Why/ });
    await expect(note).toHaveAttribute('aria-invalid', 'true');
    await expectAccessible(page, 'the erasure dialog with an error');
    await note.fill('Request by email, e2e test');
    await dialog.getByRole('button', { name: 'Erase', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: /Erased 1 submission/ })).toBeVisible();

    // Nothing is left to find.
    await page.getByRole('button', { name: 'Find' }).click();
    await expect(page.getByText('No submission has this address in an email field.')).toBeVisible();
});

// The reference app's seeder sends its sample submissions' notifications.
test('the Log tab lists emails, filters them and opens one', async ({ page }) => {
    await page.goto('/admin/mail/log');
    await settle(page);
    const tabs = page.getByRole('navigation', { name: 'Mail' });
    await expect(tabs.getByRole('link', { name: 'Log' })).toHaveAttribute('aria-current', 'page');
    const table = page.getByRole('table');
    await expect(table.getByRole('cell', { name: 'Contact us: Grace Hopper' })).toBeVisible();
    await expectAccessible(page, 'the email log');

    // A filter by recipient, kept in the URL.
    await page.getByRole('textbox', { name: 'Recipient' }).fill('team@example.com');
    await page.getByRole('button', { name: 'Apply' }).click();
    await page.waitForURL(/recipient=team%40example\.com/);
    await table.locator('tbody th button').first().click();
    const pane = page.getByRole('dialog', { name: 'Email' });
    await expect(pane.getByText('team@example.com')).toBeVisible();
    await expect(pane.getByText('pannier.SubmissionNotification')).toBeVisible();
    await expectAccessible(page, 'an email of the log');
    await page.keyboard.press('Escape');
    await expect(pane).toBeHidden();
});
