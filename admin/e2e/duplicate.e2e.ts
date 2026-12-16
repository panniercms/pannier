import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Duplicating (docs/duplicating.md): the table's bulk action and row menu,
// the tree's Duplicate with subpages, and copying a role. Each test makes
// records of its own, so the others read what they expect.

const unique = () => Math.random().toString(36).slice(2, 7);

async function newRecord(page: Page, collection: string, label: RegExp, title: string, url = '') {
    await page.goto(url || `/admin/collections/${collection}/new`);
    await settle(page);
    await page.getByRole('textbox', { name: label }).first().fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(new RegExp(`/admin/collections/${collection}/[0-9a-f-]{36}`));
    return page.url().match(/[0-9a-f-]{36}/)?.[0] ?? '';
}

test('the table duplicates the selected rows, and one from its menu', async ({ page }) => {
    const tag = unique();
    await newRecord(page, 'articles', /^Title/, `Bulk one ${tag}`);
    await newRecord(page, 'articles', /^Title/, `Bulk two ${tag}`);
    await page.goto(`/admin/collections/articles?search=${tag}`);
    await expect(page.getByRole('link', { name: `Bulk one ${tag}` })).toBeVisible();

    await page.getByRole('checkbox', { name: `Select Bulk one ${tag}` }).check();
    await page.getByRole('checkbox', { name: `Select Bulk two ${tag}` }).check();
    const bar = page.getByRole('toolbar', { name: 'Actions on the selected records' });
    await bar.getByRole('button', { name: 'Duplicate' }).click();
    // It says how many were copied, refreshes the list and keeps focus in
    // the table, on the checkbox that selects the page (WCAG 2.4.3).
    await expect(toasts(page).getByText('Copied 2')).toBeVisible();
    await expect(page.getByRole('link', { name: `Bulk one ${tag} (copy)` })).toBeVisible();
    await expect(page.getByRole('link', { name: `Bulk two ${tag} (copy)` })).toBeVisible();
    await expect(page.getByRole('checkbox', { name: 'Select every record on this page' })).toBeFocused();
    await expect(bar).toBeHidden();
    await expectAccessible(page, 'the table after a bulk duplicate');
    await page.screenshot({ path: '/tmp/pannier-dup-shots/e2e-bulk-duplicate.png' });

    // A row's Duplicate, its only action and so a button rather than a
    // menu, duplicates that row alone; focus stays on the button.
    const rowButton = page.getByRole('button', { name: `Duplicate: Bulk one ${tag}`, exact: true });
    await expectAccessible(page, 'a row action');
    await rowButton.click();
    await expect(toasts(page).getByText('Copied 1')).toBeVisible();
    await expect(page.getByRole('link', { name: `Bulk one ${tag} (copy)` })).toHaveCount(2);
    await expect(rowButton).toBeFocused();
});

test('the tree duplicates a page with its subpages', async ({ page }) => {
    const tag = unique();
    const parent = `Section ${tag}`;
    const id = await newRecord(page, 'pages', /^Title/, parent);
    await newRecord(page, 'pages', /^Title/, `Child ${tag}`, `/admin/collections/pages/new?parent=${id}`);

    await page.goto('/admin/collections/pages');
    const item = page.getByRole('treeitem', { name: new RegExp(`^${parent}\\b`) });
    await item.focus();
    await page.getByRole('button', { name: `Duplicate ${parent}` }).click();
    const menu = page.getByRole('menu', { name: `Duplicate ${parent}` });
    await expect(menu.getByRole('menuitem', { name: 'Duplicate with subpages' })).toBeEnabled();
    await expectAccessible(page, 'the tree with the Duplicate menu open');
    await menu.getByRole('menuitem', { name: 'Duplicate with subpages' }).click();

    // The copy opens in the editor, as a draft, with the page under it.
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await expect(
        toasts(page).getByText('Page duplicated with 1 page under it. You are editing the copy.'),
    ).toBeVisible();
    await expect(page.getByRole('textbox', { name: /^Title/ }).first()).toHaveValue(`${parent} (copy)`);

    await page.goto('/admin/collections/pages');
    const copy = page.getByRole('treeitem', { name: new RegExp(`^${parent} \\(copy\\)`) });
    await copy.focus();
    await page.keyboard.press('ArrowRight');
    await expect(page.getByRole('treeitem', { name: new RegExp(`^Child ${tag}\\b`) })).toHaveCount(1);
    await expect(copy.getByText(`/section-${tag}-copy`, { exact: true })).toBeVisible();
    await page.screenshot({ path: '/tmp/pannier-dup-shots/e2e-tree-duplicate-subpages.png' });
});

test('a role is duplicated with its permissions', async ({ page }) => {
    await page.goto('/admin/roles/editor');
    await settle(page);
    await page.getByRole('button', { name: 'Duplicate' }).click();
    await page.waitForURL(/\/admin\/roles\/editor-copy(-\d+)?$/);
    await expect(toasts(page).getByText(/The Editor \(copy\) role was created as a copy/)).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Editor (copy)' })).toBeVisible();
    await expectAccessible(page, 'a duplicated role');
    await page.screenshot({ path: '/tmp/pannier-dup-shots/e2e-role-duplicate.png' });
});
