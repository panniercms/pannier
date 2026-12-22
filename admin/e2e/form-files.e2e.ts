import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Files visitors send with forms (ADR 0034, phase 4). The reference app's
// seeder makes a Job application form, whose CV is a file field, and a
// Careers page that shows it. Each test sends its own application, from an
// address of its own.

// A small PDF: the server judges a file by its bytes, and takes this one
// as a PDF.
const pdf = Buffer.from('%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n');

async function apply(page: Page, name: string, email: string, file: string) {
    const res = await page.request.post('/api/v1/forms/jobs/submissions', {
        multipart: {
            name,
            email,
            role: 'writer',
            privacy: '1',
            cv: { name: file, mimeType: 'application/pdf', buffer: pdf },
        },
    });
    expect(res.status()).toBe(201);
}

test('a submission’s files are listed with a warning and download as attachments', async ({ page }) => {
    const email = `cv-${Date.now()}@example.com`;
    await apply(page, 'Katherine Johnson', email, 'Katherine Johnson CV.pdf');

    await page.goto('/admin/submissions');
    await page.getByRole('table').getByRole('rowheader', { name: 'Job application' }).getByRole('link').click();
    await page.waitForURL(/\/admin\/forms\/[0-9a-f-]{36}\/submissions/);
    await settle(page);
    const table = page.getByRole('table');
    const row = table.getByRole('row').filter({ hasText: 'Katherine Johnson' });
    await row.locator('th button').click();

    const pane = page.getByRole('dialog', { name: 'Submission' });
    await expect(pane.getByRole('note')).toHaveText(/These files come from people outside your organisation/);
    await expect(pane.getByText('Katherine Johnson CV.pdf')).toBeVisible();
    await expect(pane.getByText(/^PDF, \d+ B$/)).toBeVisible();
    // Nothing of the file is shown: no image, no frame, no object.
    await expect(pane.locator('img, iframe, object, embed')).toHaveCount(0);
    await expectAccessible(page, 'a submission with a file');

    // The link downloads the file under its name.
    const link = pane.getByRole('link', { name: 'Download Katherine Johnson CV.pdf' });
    await expect(link).toHaveAttribute('download', '');
    const download = page.waitForEvent('download');
    await link.click();
    expect((await download).suggestedFilename()).toBe('Katherine Johnson CV.pdf');
});

test('Find a person lists the files with their downloads, and erasing says they go too', async ({ page }) => {
    const email = `find-cv-${Date.now()}@example.com`;
    await apply(page, 'Mary Jackson', email, 'cv.pdf');

    await page.goto('/admin/submissions');
    await settle(page);
    await page.getByRole('textbox', { name: 'Email address' }).fill(email);
    await page.getByRole('button', { name: 'Find' }).click();
    await expect(page.getByRole('heading', { name: `Found for ${email}` })).toBeFocused();
    await expect(page.getByRole('note')).toHaveText(/These files come from people outside your organisation/);
    await expect(page.getByRole('link', { name: 'Download cv.pdf' })).toBeVisible();
    await expectAccessible(page, 'Find a person with files');

    await page.getByRole('button', { name: 'Erase…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Erase this person’s data?' });
    await expect(dialog.getByText(/The files sent with them are deleted too/)).toBeVisible();
    await dialog.getByRole('textbox', { name: /Why/ }).fill('Request by email, e2e test');
    await dialog.getByRole('button', { name: 'Erase', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: /Erased 1 submission/ })).toBeVisible();
});

test('the Careers page takes a CV and checks its size before sending', async ({ page }) => {
    await page.goto('/pages/careers');
    const cv = page.getByLabel(/^CV/);
    await expect(cv).toHaveAttribute('type', 'file');
    await expect(page.getByText('Your CV as a document. PDF, DOCX, ODT, at most 5 MB.')).toBeVisible();

    // Over 5 MB: the files script says so, and the form is not sent.
    await cv.setInputFiles({ name: 'big.pdf', mimeType: 'application/pdf', buffer: Buffer.alloc(5 * 1024 * 1024 + 1) });
    await expect(cv).toHaveAttribute('aria-invalid', 'true');
    await page.getByRole('button', { name: 'Apply' }).click();
    await expect(page.getByRole('status')).toHaveText('Choose a file of at most 5 MB.');
    await expect(cv).toBeFocused();
    expect(page.url()).toMatch(/\/pages\/careers$/);

    // A file that fits clears the message.
    await cv.setInputFiles({ name: 'cv.pdf', mimeType: 'application/pdf', buffer: pdf });
    await expect(cv).not.toHaveAttribute('aria-invalid', 'true');
    await expect(page.getByRole('status')).toHaveText('');
});
