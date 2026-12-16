import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Where Preview goes (ADR 0032, notes of 2026-12-10 and 2026-12-15): beside
// the edit pane when the editor has room for a pane of 320 px, the handle
// and a preview of 400; on a laptop-width window, opening it folds the list
// column to make that room, and gives it back on closing. With less room,
// as on a tablet, the preview opens over the form, with "Back to the form"
// and the Preview button to go between the two.

const unique = () => Math.random().toString(36).slice(2, 7);
const frameTitle = 'iframe[title="The page on the site, with your changes"]';

async function newArticle(page: Page, title: string) {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
}

test.describe('on a laptop', () => {
    test.use({ viewport: { width: 1280, height: 800 } });

    test('Preview folds the list column while it is open, and gives it back', async ({ page }) => {
        const tag = unique();
        await newArticle(page, `Laptop ${tag}`);
        await page.getByRole('button', { name: /^Show list/ }).click();
        await expect(page.getByRole('button', { name: /^Hide list/ })).toBeVisible();

        const toggle = page.getByRole('button', { name: 'Preview', exact: true });
        await toggle.click();
        // Folded for Preview, which sits beside the form.
        await expect(page.getByRole('button', { name: /^Show list/ })).toBeVisible();
        await expect(page.getByRole('separator', { name: 'Resize the preview' })).toBeVisible();
        await expect(page.locator('form[inert]')).toHaveCount(0);
        const site = page.frameLocator(frameTitle);
        await expect(site.getByRole('heading', { name: `Laptop ${tag}`, level: 1 })).toBeVisible({
            timeout: 15_000,
        });
        await expectAccessible(page, 'Preview on a laptop');

        // Closing Preview shows the list column again, as the person had it.
        await toggle.click();
        await expect(page.getByRole('button', { name: /^Hide list/ })).toBeVisible();
    });
});

test.describe('on a tablet', () => {
    // About 650 px of editor beside the rail: too little for both panes.
    test.use({ viewport: { width: 800, height: 900 } });

    test('the preview opens over the form, and the form comes back', async ({ page }) => {
        const tag = unique();
        await newArticle(page, `Over ${tag}`);
        const toggle = page.getByRole('button', { name: 'Preview', exact: true });
        await toggle.click();

        const column = page.getByRole('complementary', { name: 'Live preview' });
        await expect(column).toBeVisible();
        const site = page.frameLocator(frameTitle);
        await expect(site.getByRole('heading', { name: `Over ${tag}`, level: 1 })).toBeVisible({ timeout: 15_000 });
        // Over the form: as wide as the editor, with no handle and no
        // Focus, and the cursor in the panel, on the way back.
        await expect(page.getByRole('separator', { name: 'Resize the preview' })).toHaveCount(0);
        await expect(column.getByRole('button', { name: 'Focus on the preview' })).toHaveCount(0);
        const back = column.getByRole('button', { name: 'Back to the form' });
        await expect(back).toBeFocused();
        // The form under it is out of reach.
        await expect(page.locator('form[inert]')).toHaveCount(1);
        await expectAccessible(page, 'the preview over the form');

        // Back to the form: the preview stays loaded, unseen, and the
        // Preview button shows it again.
        await back.press('Enter');
        await expect(column).toBeHidden();
        await expect(toggle).toBeFocused();
        await expect(page.locator('form[inert]')).toHaveCount(0);
        const title = page.getByRole('textbox', { name: /^Title/ }).first();
        await title.fill(`Typed ${tag}`);
        await toggle.click();
        await expect(column).toBeVisible();
        await expect(site.getByRole('heading', { name: `Typed ${tag}`, level: 1 })).toBeVisible({ timeout: 15_000 });

        // Escape goes back to the form too.
        await page.keyboard.press('Escape');
        await expect(column).toBeHidden();

        // Click-to-edit from over the form shows the form with the field.
        await toggle.click();
        const edit = column.getByRole('button', { name: 'Click to edit' });
        await expect(edit).toBeEnabled({ timeout: 15_000 });
        await edit.click();
        await site.getByRole('heading', { name: `Typed ${tag}`, level: 1 }).click();
        await expect(column).toBeHidden();
        await expect(title).toBeFocused();

        // Closing it from over the form gives the cursor back to Preview.
        await toggle.click();
        await column.getByRole('button', { name: 'Close the preview' }).click();
        await expect(column).toBeHidden();
        await expect(toggle).toHaveAttribute('aria-pressed', 'false');
        await expect(toggle).toBeFocused();
    });
});

test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('Preview is pressed only while it shows, starts at the phone size, and its toolbar fits', async ({ page }) => {
        const tag = unique();
        await newArticle(page, `Phone ${tag}`);
        const toggle = page.getByRole('button', { name: 'Preview', exact: true });
        await toggle.click();
        const column = page.getByRole('complementary', { name: 'Live preview' });
        await expect(column).toBeVisible();
        await expect(toggle).toHaveAttribute('aria-pressed', 'true');
        // The phone layout at its real size, not the desktop scaled down.
        await expect(column.getByRole('button', { name: /^Mobile/ })).toHaveAttribute('aria-pressed', 'true');
        await expect(column.locator('[data-preview-scale] [aria-hidden]')).toHaveText('100%');
        // Every tool is in reach: the others are in More.
        const bar = column.locator(':scope > div').first();
        expect(await bar.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
        await column.getByRole('button', { name: 'More preview tools' }).click();
        await expect(page.getByRole('menuitem', { name: 'Reload the preview' })).toBeVisible();
        await page.keyboard.press('Escape');
        await expectAccessible(page, 'the preview on a phone');

        // Back at the form, Preview no longer looks pressed.
        await column.getByRole('button', { name: 'Back to the form' }).click();
        await expect(column).toBeHidden();
        await expect(toggle).toHaveAttribute('aria-pressed', 'false');
    });
});
