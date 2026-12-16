import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Live preview (ADR 0032): the document page's preview column frames the
// reference app's own site, which Pannier renders, and shows what the editor
// types before it is saved. Each test makes its own article.

const unique = () => Math.random().toString(36).slice(2, 7);

// Wide enough for the preview beside the form; over the form, on a tablet,
// is preview-layout.e2e.ts, and the handle and Focus preview-pane.e2e.ts.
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
}

test('the preview column shows unsaved changes as they are typed', async ({ page }) => {
    const tag = unique();
    await newArticle(page, `Preview ${tag}`);

    const toggle = page.getByRole('button', { name: 'Preview', exact: true });
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');

    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column).toBeVisible();
    const site = page.frameLocator('iframe[title="The page on the site, with your changes"]');
    // The draft, which visitors cannot see, through the preview token.
    await expect(site.getByRole('heading', { name: `Preview ${tag}`, level: 1 })).toBeVisible({ timeout: 15_000 });
    // The framed page has no edit bar: the column has its own tools.
    await expect(site.locator('pannier-edit-bar')).toHaveCount(0);
    await expectAccessible(page, 'the document page with the preview column');

    // Typing changes the page without saving.
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`Typed ${tag}`);
    await expect(site.getByRole('heading', { name: `Typed ${tag}`, level: 1 })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByRole('button', { name: /^(Save|Save draft)$/ })).toBeEnabled();

    // The widths: Desktop by default, scaled down to fit and saying by how
    // much; the choice is a pressed button, kept for next time.
    const desktop = column.getByRole('button', { name: /^Desktop, 1,440 pixels wide$/ });
    await expect(desktop).toHaveAttribute('aria-pressed', 'true');
    await expect(column.getByText(/^\d+%$/)).toBeVisible();
    const fit = column.getByRole('button', { name: 'Fit the column' });
    await fit.focus();
    await page.keyboard.press('Enter');
    await expect(fit).toHaveAttribute('aria-pressed', 'true');
    await expect(column.getByText(/^Shown at 100% of its real size$/)).toBeAttached();
    await page.reload();
    await settle(page);
    await expect(column.getByRole('button', { name: 'Fit the column' })).toHaveAttribute('aria-pressed', 'true');
    await column.getByRole('button', { name: /^Desktop, / }).click();

    // The edit pane is resized with the keyboard.
    const handle = page.getByRole('separator', { name: 'Resize the preview' });
    const before = Number(await handle.getAttribute('aria-valuenow'));
    await handle.focus();
    await page.keyboard.press('ArrowRight');
    await expect(handle).toHaveAttribute('aria-valuenow', String(before + 20));

    // The header's Preview button closes it, as it opened it.
    await toggle.click();
    await expect(column).toBeHidden();
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');
});

test('the edit bar on the site opens the record in the admin', async ({ page }) => {
    const tag = unique();
    await newArticle(page, `Bar ${tag}`);
    const id = page.url().match(/[0-9a-f-]{36}/)?.[0] ?? '';
    // A draft: the bar's "View draft" shows it, through a preview token.
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    const newTab = page.waitForEvent('popup');
    await page.getByRole('link', { name: 'Open the preview in a new tab' }).click();
    const tab = await newTab;
    await tab.waitForLoadState('networkidle');
    await expect(tab.getByRole('heading', { name: `Bar ${tag}`, level: 1 })).toBeVisible();
    const bar = tab.getByRole('navigation', { name: 'Editing tools' });
    await expect(bar).toBeVisible();
    await expect(bar.getByText('Viewing the draft')).toBeVisible();
    await expectAccessible(tab, 'a site page with the edit bar');
    // Keyboard: the bar's links are reachable, and Edit leads to the record.
    await bar.getByRole('link', { name: 'Edit' }).focus();
    await tab.keyboard.press('Enter');
    await tab.waitForURL(new RegExp(`/admin/collections/articles/${id}`));
    // Back on the site, leaving the draft view shows the published page,
    // which a draft does not have.
    await tab.goBack();
    await tab.getByRole('navigation', { name: 'Editing tools' }).getByRole('link', { name: 'View published' }).click();
    await expect(tab.getByRole('heading', { name: `Bar ${tag}`, level: 1 })).toHaveCount(0);
    await tab.close();
});
