import type { Locator, Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// A field's upload folder and the picker's folders (ADR 0044, phase 3). The
// reference app's article cover has schema.UploadFolder("Covers"): a file
// uploaded from the field goes there, made on the first upload, and the
// picker opens there, browses the library by its tree (with the keyboard),
// its breadcrumb and its folder list, and searches the folder or the whole
// library. Every file name is the test's own, since the tests share one
// library.

// A 1×1 PNG.
const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
    'base64',
);

const picker = (page: Page) => page.getByRole('dialog', { name: 'Choose image' });
const crumbs = (dialog: Locator) => dialog.getByRole('navigation', { name: 'Folder path' });
const tile = (dialog: Locator, name: string) =>
    dialog.getByRole('button', { name: new RegExp(name.replace('.', '\\.')) });

async function coverField(page: Page) {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page.getByRole('tab', { name: 'Media', exact: true }).click();
    const field = page.getByRole('group', { name: /^Image/ });
    await expect(field).toBeVisible();
    return field;
}

test("a field's uploads go to its folder, and the picker opens there", async ({ page }) => {
    const id = Date.now();
    const top = `top-${id}.png`;
    const cover = `cover-${id}.png`;

    // A file at the top level, from the library page.
    await page.goto('/admin/media');
    await page.locator('input[type="file"]').first().setInputFiles({ name: top, mimeType: 'image/png', buffer: png });
    await expect(page.getByRole('dialog', { name: top })).toBeVisible();

    // A file uploaded from the cover field goes to Covers, made if missing.
    const field = await coverField(page);
    await field.locator('input[type="file"]').setInputFiles({ name: cover, mimeType: 'image/png', buffer: png });
    await expect(field.getByText(cover)).toBeVisible();

    // The picker opens in Covers and says where new files go.
    await field.getByRole('button', { name: 'Replace…' }).click();
    const dialog = picker(page);
    await expect(dialog).toBeVisible();
    await expect(crumbs(dialog).locator('[aria-current="location"]')).toHaveText('Covers');
    await expect(dialog.getByText('New files go to Covers.')).toBeVisible();
    await expect(tile(dialog, cover)).toBeVisible();
    await expect(tile(dialog, top)).toHaveCount(0);
    await expect(dialog.getByRole('searchbox')).toBeFocused();
    await expectAccessible(page, 'the media picker in a folder');

    // The tree, by keyboard: one Tab stop on the folder on view; Home goes
    // to the top level, Enter opens it.
    const tree = dialog.getByRole('tree', { name: 'Folders' });
    await tree.getByRole('treeitem', { name: /^Covers/ }).focus();
    await expect(tree.getByRole('treeitem', { name: /^Covers/ })).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Home');
    await expect(tree.getByRole('treeitem', { name: /^Library/ })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(crumbs(dialog).locator('[aria-current="location"]')).toHaveText('Library');
    // The top level is every file, in any folder, each saying where it is.
    await expect(tile(dialog, top)).toBeVisible();
    await expect(tile(dialog, cover)).toContainText('Covers');

    // A search there covers the whole library too.
    await dialog.getByRole('searchbox').fill(cover);
    await expect(tile(dialog, cover)).toBeVisible();
    await expect(tile(dialog, cover)).toContainText('Covers');
    await expect(tile(dialog, cover)).toHaveAccessibleName(/In Covers/);

    // Into Covers by its folder list; a search there finds only what is in
    // it, until it covers the whole library.
    await dialog.getByRole('searchbox').fill('');
    await dialog.getByRole('list', { name: 'Folders here' }).getByRole('button', { name: 'Covers' }).click();
    await expect(crumbs(dialog).locator('[aria-current="location"]')).toHaveText('Covers');
    await dialog.getByRole('searchbox').fill(top);
    await expect(dialog.getByText('No file matches.')).toBeVisible();
    await dialog.getByRole('checkbox', { name: 'Search the whole library' }).check();
    await expect(tile(dialog, top)).toBeVisible();
    await expectAccessible(page, 'the media picker searching the whole library');

    // The breadcrumb goes back up; choosing a file fills the field.
    await dialog.getByRole('searchbox').fill('');
    await crumbs(dialog).getByRole('button', { name: 'Library' }).click();
    await expect(crumbs(dialog).locator('[aria-current="location"]')).toHaveText('Library');
    await tile(dialog, top).click();
    await expect(dialog).toBeHidden();
    await expect(field.getByText(top)).toBeVisible();
});

test('the picker works at 320 px', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    const field = await coverField(page);
    const name = `narrow-${Date.now()}.png`;
    await field.locator('input[type="file"]').setInputFiles({ name, mimeType: 'image/png', buffer: png });
    await expect(field.getByText(name)).toBeVisible();
    await field.getByRole('button', { name: 'Replace…' }).click();
    const dialog = picker(page);
    await expect(dialog).toBeVisible();
    // The tree is for wide screens; the breadcrumb and the folder list stay.
    await expect(dialog.getByRole('tree')).toBeHidden();
    await expect(crumbs(dialog)).toBeVisible();
    await expectAccessible(page, 'the media picker at 320 px');
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow).toBeLessThanOrEqual(0);
});
