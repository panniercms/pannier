import type { Page } from '@playwright/test';

import { expect, settle, toasts } from './fixtures';

// changedArticle makes an article of its own, publishes it, then changes
// two of its fields, the title and the body, and saves: the draft differs
// from the live version in exactly those two. It returns the editor's
// address and the live title.
export async function changedArticle(page: Page): Promise<{ url: string; title: string }> {
    const title = `Live ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    const titleBox = page.getByRole('textbox', { name: /^Title/ }).first();
    await titleBox.fill(title);
    await page.locator('[contenteditable="true"]').first().click();
    await page.keyboard.type('The published paragraph.');
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    await page
        .getByRole('button', { name: /^Publish/ })
        .first()
        .click();
    await expect(toasts(page).getByText(/Article (was )?published/)).toBeVisible();
    const url = new URL(page.url()).pathname;

    await page.reload();
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`${title}, revised`);
    await page.locator('[contenteditable="true"]').first().click();
    await page.keyboard.press('ControlOrMeta+End');
    await page.keyboard.type(' A sentence the site does not show yet.');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();
    return { url, title };
}
