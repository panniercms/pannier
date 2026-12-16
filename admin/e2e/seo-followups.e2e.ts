import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Search engines follow-ups (ADR 0033, note of 2026-12-10): a rich text
// image marked decorative, the details rail's "Search: n suggestions" and
// the search previews in the live preview column. Each test makes its own
// article; the library's harbour.png has no alt text.

const unique = () => Math.random().toString(36).slice(2, 7);

// Wide enough for the details rail and the preview column beside the form.
test.use({ viewport: { width: 1600, height: 900 } });

async function newArticle(page: Page, title: string) {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
}

// addImage puts the library's harbour.png in the body, found by its name.
async function addImage(page: Page) {
    await page.getByRole('button', { name: 'Image', exact: true }).first().click();
    const picker = page.getByRole('dialog').filter({ has: page.getByRole('searchbox') });
    await expect(picker).toBeVisible();
    await picker.getByRole('searchbox').fill('harbour');
    await picker
        .getByRole('button', { name: /harbour\.png/ })
        .first()
        .click();
    await expect(picker).toBeHidden();
}

const contentTab = (page: Page) => page.getByRole('tab', { name: /^Content/ });
const searchTab = (page: Page) => page.getByRole('tab', { name: 'Search engines', exact: true });
const altCheck = (page: Page) => page.getByText('An image in Body has no alt text.', { exact: false });

test('a rich text image is marked decorative from the keyboard, and stays so once saved', async ({ page }) => {
    await newArticle(page, `Decorative ${unique()}`);
    await addImage(page);
    const alt = page.getByRole('textbox', { name: 'Alt text', exact: true });
    await expect(alt).toBeVisible();

    // Without alt text, the Search engines card suggests some.
    await searchTab(page).click();
    await expect(altCheck(page)).toBeVisible({ timeout: 10_000 });
    await contentTab(page).click();

    const box = page.getByRole('checkbox', { name: 'Decorative image' });
    await expect(box).not.toBeChecked();
    await expect(box).toHaveAccessibleDescription(/screen readers skip it/);
    await box.focus();
    await page.keyboard.press('Space');
    await expect(box).toBeChecked();
    // A decorative image needs no alt text: the box is all there is.
    await expect(alt).toHaveCount(0);
    await expect(box).toHaveAccessibleDescription(/Untick it to describe the image/);
    await expectAccessible(page, 'a rich text image marked decorative');

    // The check goes before the page is saved…
    await searchTab(page).click();
    await expect(page.getByRole('region', { name: /suggestions?$/ })).toBeVisible();
    await expect(altCheck(page)).toHaveCount(0);

    // …and after: the admin's request keeps it decorative.
    await page.getByRole('button', { name: /^(Save|Save draft)$/ }).click();
    await expect(page.getByRole('button', { name: /^(Save|Save draft)$/ })).toBeDisabled();
    await page.reload();
    await settle(page);
    await contentTab(page).click();
    await expect(page.getByRole('checkbox', { name: 'Decorative image' })).toBeChecked();
    await searchTab(page).click();
    await expect(page.getByRole('region', { name: /suggestions?$/ })).toBeVisible();
    await expect(altCheck(page)).toHaveCount(0);

    // Unticking it asks for alt text again.
    await contentTab(page).click();
    await page.getByRole('checkbox', { name: 'Decorative image' }).click();
    await expect(page.getByRole('textbox', { name: 'Alt text', exact: true })).toBeVisible();
});

test('the details rail counts the suggestions and opens them', async ({ page }) => {
    await newArticle(page, `Rail ${unique()}`);
    const rail = page.getByRole('complementary', { name: 'Document details' });
    if (!(await rail.isVisible())) {
        await page.getByRole('button', { name: /Show or hide details/ }).click();
    }
    await expect(rail).toBeVisible();
    const line = rail.getByRole('button', { name: /^\d+ suggestions?$/ });
    await expect(line).toBeVisible({ timeout: 10_000 });
    await expect(rail.getByText('Search', { exact: true })).toBeVisible();
    await expectAccessible(page, 'the details rail with the search suggestions');

    // An image without alt text is one more suggestion.
    const before = Number((await line.textContent())?.match(/\d+/)?.[0]);
    await addImage(page);
    await expect(line).toHaveText(new RegExp(`^${before + 1} suggestions?$`), { timeout: 10_000 });

    // From the keyboard, it opens the Search engines tab at the suggestions.
    await line.focus();
    await page.keyboard.press('Enter');
    await expect(searchTab(page)).toHaveAttribute('aria-selected', 'true');
    const checks = page.getByRole('region', { name: /suggestions?$/ });
    await expect(checks).toBeFocused();
    await expect(checks.getByRole('heading', { name: `${before + 1} suggestions` })).toBeVisible();
});

test('the preview column shows the search result and the shared link', async ({ page }) => {
    const title = `Column ${unique()}`;
    await newArticle(page, title);
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column).toBeVisible();
    const choice = column.getByRole('group', { name: 'Show in the column' });
    const option = (name: string) => choice.getByRole('button', { name, exact: true });
    await expect(option('The page')).toHaveAttribute('aria-pressed', 'true');

    // The search result, by keyboard, with its width choice; the page's
    // widths and Click to edit are for the page only.
    await option('Search result').focus();
    await page.keyboard.press('Enter');
    await expect(option('Search result')).toHaveAttribute('aria-pressed', 'true');
    const search = column.getByRole('region', { name: 'Search result' });
    await expect(search.getByText(new RegExp(`^${title} · `))).toBeVisible({ timeout: 10_000 });
    await expect(search.getByRole('group', { name: 'Preview width' })).toBeVisible();
    await expect(column.getByRole('button', { name: 'Fit the column' })).toBeHidden();
    await expect(column.getByRole('button', { name: 'Click to edit' })).toBeDisabled();
    await expect(page.locator('iframe[title="The page on the site, with your changes"]')).toBeHidden();
    await expectAccessible(page, 'the search result in the preview column');

    // It follows the form, as the page does.
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`${title} typed`);
    await expect(search.getByText(new RegExp(`^${title} typed · `))).toBeVisible({ timeout: 10_000 });

    await option('Shared link').click();
    const shared = column.getByRole('region', { name: 'Shared link' });
    await expect(shared.getByText(new RegExp(`^${title} typed`))).toBeVisible();
    await expectAccessible(page, 'the shared link in the preview column');

    // Back to the page, which stayed loaded.
    await option('The page').click();
    await expect(page.locator('iframe[title="The page on the site, with your changes"]')).toBeVisible();
    await expect(column.getByRole('button', { name: 'Fit the column' })).toBeVisible();
});
