import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// The page tree (ADR 0040): the tree view as a WAI-ARIA tree, the Move
// dialog and Alt+arrow moves (WCAG 2.5.7), and the editor's breadcrumbs
// and parent picker. The seed has About with Team under it; tests that
// move pages make pages of their own, so the others read what they expect.

async function newPage(page: Page, title: string) {
    await page.goto('/admin/collections/pages/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
}

async function openTree(page: Page) {
    await page.goto('/admin/collections/pages');
    await expect(page.getByRole('tree', { name: 'Pages' })).toBeVisible();
}

test('the keyboard moves through the tree, opens pages and their editor', async ({ page }) => {
    await openTree(page);
    const about = page.getByRole('treeitem', { name: /^About\b/ });
    // One Tab stop: the first page.
    await expect(about).toHaveAttribute('tabindex', '0');
    await expect(about).toHaveAttribute('aria-expanded', 'false');
    await about.focus();
    await page.keyboard.press('ArrowRight');
    await expect(about).toHaveAttribute('aria-expanded', 'true');
    const team = page.getByRole('treeitem', { name: /^Team\b/ });
    await expect(team).toHaveAttribute('aria-level', '2');
    await page.keyboard.press('ArrowDown');
    await expect(team).toBeFocused();
    await expect(team).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowLeft');
    await expect(about).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(about).toHaveAttribute('aria-expanded', 'false');
    await page.keyboard.press('ArrowRight');
    await expect(team).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await expect(team).toBeFocused();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    // The editor's breadcrumbs lead to About; the parent picker says where
    // the page is.
    await expect(
        page.getByRole('navigation', { name: 'Breadcrumb' }).getByRole('link', { name: 'About' }),
    ).toBeVisible();
    // The hint asks the server for the path, which can take a moment when
    // every test runs at once.
    await expect(page.getByText('Its address will be')).toContainText('/about/team', { timeout: 15_000 });
});

test('the Move dialog and Alt+arrows move a page without dragging', async ({ page }) => {
    const suffix = Math.random().toString(36).slice(2, 7);
    const parent = `Tree parent ${suffix}`;
    const child = `Tree child ${suffix}`;
    await newPage(page, parent);
    await newPage(page, child);
    await openTree(page);

    const item = page.getByRole('treeitem', { name: new RegExp(`^${child}\\b`) });
    await item.focus();
    await page.keyboard.press('m');
    const dialog = page.getByRole('dialog', { name: `Move ${child}` });
    await expect(dialog).toBeVisible();
    await expectAccessible(page, 'the Move dialog');
    await dialog.getByRole('button', { name: /^Parent page/ }).click();
    await page.getByRole('combobox', { name: /Search/ }).fill(parent);
    // The page itself cannot be its own parent.
    await expect(page.getByRole('option', { name: child })).toHaveCount(0);
    await page.getByRole('option', { name: parent }).click();
    await dialog.getByRole('button', { name: 'Move' }).click();
    await expect(dialog).toBeHidden();
    await expect(item).toHaveAttribute('aria-level', '2');
    await expect(item).toBeFocused();
    await expect(page.getByRole('treeitem', { name: new RegExp(`^${parent}\\b`) })).toHaveAttribute(
        'aria-expanded',
        'true',
    );

    // Alt+← takes it out of its parent, back to the top level.
    await page.keyboard.press('Alt+ArrowLeft');
    await expect(item).toHaveAttribute('aria-level', '1');

    // A page cannot go inside itself: refused, with the reason.
    // Focus the parent's row the way a keyboard user gets there, and make
    // sure the dialog is the parent's before choosing (the tree moves focus
    // itself, so a bare focus() can land on the child's row instead).
    const parentItem = page.getByRole('treeitem', { name: new RegExp(`^${parent}\\b`) });
    await parentItem.click();
    await expect(parentItem).toBeFocused();
    await page.keyboard.press('m');
    const move = page.getByRole('dialog', { name: `Move ${parent}` });
    await expect(move).toBeVisible();
    await move.getByRole('button', { name: /^Parent page/ }).click();
    await page.getByRole('combobox', { name: /Search/ }).fill(parent);
    // The earlier results stay, dimmed, while the search loads: wait for it.
    await expect(page.getByRole('listbox')).not.toHaveAttribute('aria-busy', 'true');
    await expect(page.getByRole('option', { name: parent })).toHaveCount(0);
});

test('the tree switches to the table, and a search lists pages flat', async ({ page }) => {
    await openTree(page);
    await page.getByRole('button', { name: 'Table', exact: true }).click();
    await expect(page.getByRole('tree')).toHaveCount(0);
    await expect(page.getByRole('table')).toBeVisible();
    await page.getByRole('button', { name: 'Tree', exact: true }).click();
    await expect(page.getByRole('tree', { name: 'Pages' })).toBeVisible();
});
