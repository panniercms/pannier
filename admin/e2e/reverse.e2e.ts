import type { Page } from '@playwright/test';

import { expect, settle, test } from './fixtures';

// Reverse fields (ADR 0041, phase 4). The reference app's authors have
// "Articles" (the articles whose author they are) and its tags "Articles"
// (the articles tagged with them): a read-only card on the editor with the
// first records, their total, "Show all" and "New article with this …".
// axe.e2e.ts checks the card in the dark theme and 320 px wide.

async function openAuthor(page: Page, name: string) {
    await page.goto('/admin/collections/authors');
    await page.getByRole('link', { name, exact: true }).first().click();
    await page.waitForURL(/\/authors\/[0-9a-f-]{36}/);
    await settle(page);
}

test("an author's articles are a card with the first records, their total and the full list", async ({ page }) => {
    await openAuthor(page, 'Grace Hopper');
    const card = page.getByRole('region', { name: /^Articles/ });
    await expect(card).toBeVisible();
    // The total, said in words to screen readers.
    await expect(card.getByRole('heading', { name: /^Articles\s*2 records$/ })).toBeVisible();
    // Working copies count for an editor who may preview them: the draft
    // shows with its status.
    const moth = card.getByRole('link', { name: /What we learned from a moth/ });
    await expect(moth).toContainText('Draft');
    await expect(card.getByRole('link', { name: /A short history of the compiler/ })).toContainText('Published');
    // Nothing in it is an input.
    await expect(card.getByRole('textbox')).toHaveCount(0);

    // "Show all" opens the articles' table with the filter applied.
    await card.getByRole('link', { name: 'Show all 2' }).click();
    await page.waitForURL(/\/collections\/articles\?/);
    expect(decodeURIComponent(page.url())).toMatch(/filter\[author\]=[0-9a-f-]{36}&sort=-date/);
    await expect(page.getByRole('button', { name: /Author is Grace Hopper/ })).toBeVisible();
    await expect(page.getByRole('row')).toHaveCount(3); // The header and two articles.

    // A record opens in its own editor.
    await page.goBack();
    await page
        .getByRole('region', { name: /^Articles/ })
        .getByRole('link', { name: /What we learned/ })
        .click();
    await page.waitForURL(/\/articles\/[0-9a-f-]{36}/);
    await expect(page.getByRole('textbox', { name: 'Title' })).toHaveValue('What we learned from a moth');
});

test('"New article with this author" opens a new article with the author filled in', async ({ page }) => {
    await openAuthor(page, 'Grace Hopper');
    const card = page.getByRole('region', { name: /^Articles/ });
    // Keyboard only: the link is in the Tab order and Enter follows it.
    const create = card.getByRole('link', { name: 'New article with this author' });
    await create.focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/articles\/new\?prefill\[author\]=/);
    await settle(page);
    await expect(page.getByRole('button', { name: /^Author\b.*Grace Hopper$/ })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open the related author' })).toBeVisible();
});

test("a tag's articles follow the localized tags field", async ({ page }) => {
    await page.goto('/admin/collections/tags');
    await page.getByRole('link', { name: 'History', exact: true }).first().click();
    await page.waitForURL(/\/tags\/[0-9a-f-]{36}/);
    const card = page.getByRole('region', { name: /^Articles/ });
    await expect(card.getByRole('link', { name: /Notes on the Analytical Engine/ })).toBeVisible();
    await expect(card.getByRole('link', { name: 'New article with this tag' })).toBeVisible();
});
