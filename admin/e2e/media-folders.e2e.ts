import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Folders in the media library (ADR 0044): creating, renaming, moving and
// deleting folders, moving a file, browsing by the tree (with the keyboard)
// and the breadcrumb, and searching inside a folder and across the library.
// Every name is the test's own, since the tests share one library.

// A 1×1 PNG.
const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
    'base64',
);

const tree = (page: Page) => page.getByRole('tree', { name: 'Folders' });
const breadcrumb = (page: Page) => page.getByRole('navigation', { name: 'Folder path' });

async function newFolder(page: Page, name: string) {
    await page.getByRole('button', { name: 'New folder' }).click();
    const dialog = page.getByRole('dialog', { name: /^New folder in / });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Name')).toBeFocused();
    await dialog.getByLabel('Name').fill(name);
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText(`Folder ${name} created.`)).toBeVisible();
    // A new folder opens.
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(name);
}

async function folderActions(page: Page, name: string, action: string) {
    await page.getByRole('button', { name: `Actions for the folder ${name}` }).click();
    await page.getByRole('menuitem', { name: action }).click();
}

test('folders are created, renamed, moved and deleted', async ({ page }) => {
    const id = Date.now();
    const parent = `Campaigns ${id}`;
    const child = `Spring ${id}`;
    await page.goto('/admin/media');
    await expect(tree(page)).toBeVisible();

    await newFolder(page, parent);
    await expect(page).toHaveURL(/\/admin\/media\?folder=[0-9a-f-]{36}$/);
    await expect(page.getByText('This folder is empty')).toBeVisible();
    await expectAccessible(page, 'an empty folder');

    // A folder inside it, then, back in the parent, a name that is taken.
    await newFolder(page, child);
    await breadcrumb(page).getByRole('link', { name: parent }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(parent);
    await page.getByRole('button', { name: 'New folder' }).click();
    let dialog = page.getByRole('dialog', { name: /^New folder in / });
    await dialog.getByLabel('Name').fill(child.toUpperCase());
    await page.keyboard.press('Enter');
    await expect(dialog.getByText('There is already a folder called', { exact: false })).toBeVisible();
    await expect(dialog.getByLabel('Name')).toHaveAttribute('aria-invalid', 'true');
    await expect(dialog.getByLabel('Name')).toBeFocused();
    await expectAccessible(page, 'the new folder dialog with an error');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await tree(page).getByRole('treeitem', { name: child }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(child);

    // Rename.
    await folderActions(page, child, 'Rename');
    dialog = page.getByRole('dialog', { name: `Rename ${child}` });
    await dialog.getByLabel('Name').fill(`${child} renamed`);
    await dialog.getByRole('button', { name: 'Rename folder' }).click();
    await expect(toasts(page).getByText(`Folder renamed to ${child} renamed.`)).toBeVisible();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(`${child} renamed`);

    // Move to the top level, then back inside.
    await folderActions(page, `${child} renamed`, 'Move to…');
    dialog = page.getByRole('dialog', { name: `Move ${child} renamed` });
    await expect(dialog.getByLabel('Move to')).toBeVisible();
    // The folder cannot go inside itself.
    await expect(dialog.getByRole('option', { name: `${parent} / ${child} renamed` })).toHaveCount(0);
    await dialog.getByLabel('Move to').selectOption({ label: 'Library (top level)' });
    await dialog.getByRole('button', { name: 'Move folder' }).click();
    await expect(toasts(page).getByText(`Folder ${child} renamed moved.`)).toBeVisible();
    await expect(breadcrumb(page).getByRole('link')).toHaveText(['Library']);

    await folderActions(page, `${child} renamed`, 'Move to…');
    dialog = page.getByRole('dialog', { name: `Move ${child} renamed` });
    await dialog.getByLabel('Move to').selectOption({ label: parent });
    await dialog.getByRole('button', { name: 'Move folder' }).click();
    await expect(breadcrumb(page).getByRole('link')).toHaveText(['Library', parent]);

    // The parent holds a folder: deleting it offers to move it up.
    await breadcrumb(page).getByRole('link', { name: parent }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(parent);
    await folderActions(page, parent, 'Delete…');
    dialog = page.getByRole('dialog', { name: `Delete ${parent}?` });
    await expect(dialog.getByText(`${parent} has 1 folder.`, { exact: false })).toBeVisible();
    await expectAccessible(page, 'deleting a folder that is not empty');
    await dialog.getByRole('button', { name: 'Move contents to the parent folder and delete' }).click();
    await expect(toasts(page).getByText(`Folder ${parent} deleted.`)).toBeVisible();
    await expect(page).toHaveURL(/\/admin\/media$/);
    await expect(tree(page).getByRole('treeitem', { name: parent, exact: true })).toHaveCount(0);
    const moved = tree(page).getByRole('treeitem', { name: `${child} renamed` });
    await expect(moved).toHaveAttribute('aria-level', '2');

    // An empty folder goes with a plain question.
    await moved.click();
    await folderActions(page, `${child} renamed`, 'Delete…');
    dialog = page.getByRole('dialog', { name: `Delete ${child} renamed?` });
    await expect(dialog.getByText('The folder is empty.')).toBeVisible();
    await dialog.getByRole('button', { name: 'Delete folder' }).click();
    await expect(tree(page).getByRole('treeitem', { name: `${child} renamed` })).toHaveCount(0);
});

test('a file moves to a folder, and searches cover the folders inside', async ({ page }) => {
    const id = Date.now();
    const outer = `Outer ${id}`;
    const inner = `Inner ${id}`;
    const file = `folder-file-${id}.png`;
    await page.goto('/admin/media');
    await newFolder(page, outer);
    await newFolder(page, inner);

    // Upload at the top level, then move the file into Inner from its
    // details.
    await breadcrumb(page).getByRole('link', { name: 'Library' }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText('Library');
    await page.locator('input[type="file"]').first().setInputFiles({ name: file, mimeType: 'image/png', buffer: png });
    const details = page.getByRole('dialog', { name: file });
    await expect(details).toBeVisible();
    await expect(details.getByText('Library', { exact: true })).toBeVisible();
    await details.getByRole('button', { name: 'Move to…' }).click();
    const move = page.getByRole('dialog', { name: `Move ${file}` });
    await expectAccessible(page, 'moving a file');
    await move.getByLabel('Move to').selectOption({ label: `${outer} / ${inner}` });
    await move.getByRole('button', { name: 'Move file' }).click();
    await expect(toasts(page).getByText(`File moved to ${inner}.`)).toBeVisible();
    await expect(details.getByText(`${outer} / ${inner}`)).toBeVisible();
    await details.getByRole('button', { name: 'Close the details' }).click();
    await expect(details).toBeHidden();
    await expect(page).toHaveURL(/\/admin\/media$/);

    // The top level lists every file, so it is still there, saying where
    // it is; a search there covers the whole library too.
    const listed = page.locator('[data-media-id]').filter({ hasText: file });
    await expect(listed).toHaveCount(1);
    await expect(listed).toContainText(`${outer} / ${inner}`);
    await page.getByRole('searchbox', { name: 'Search files' }).fill(file);
    await expect(listed).toHaveCount(1);
    await page.getByRole('searchbox', { name: 'Search files' }).fill('');

    // Outer holds no file of its own, but a search there finds the one in
    // Inner, with its folder.
    await tree(page).getByRole('treeitem', { name: outer }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(outer);
    await expect(page.locator('[data-media-id]')).toHaveCount(0);
    await page.getByRole('searchbox', { name: 'Search files' }).fill(`folder-file-${id}`);
    const found = page.locator('[data-media-id]').filter({ hasText: file });
    await expect(found).toHaveCount(1);
    await expect(found).toContainText(`${outer} / ${inner}`);

    // A search for a file elsewhere finds nothing here, and everything with
    // the switch.
    await page.getByRole('searchbox', { name: 'Search files' }).fill('harbour');
    await expect(page.getByText('No file matches')).toBeVisible();
    await page.getByRole('checkbox', { name: 'Search the whole library' }).check();
    await expect(page).toHaveURL(/all=1/);
    await expect(page.locator('[data-media-id]').filter({ hasText: 'harbour.png' }).first()).toBeVisible();
    await expectAccessible(page, 'a search across the library');

    // The list view says where each file is.
    await page.getByRole('button', { name: 'Show as a list' }).click();
    await expect(page.getByRole('columnheader', { name: 'Folder' })).toBeVisible();
    await page.getByRole('button', { name: 'Show as a grid' }).click();
});

test('the folder tree works with the keyboard', async ({ page }) => {
    const id = Date.now();
    const top = `Keys ${id}`;
    await page.goto('/admin/media');
    await newFolder(page, top);
    await newFolder(page, `A ${id}`);
    await breadcrumb(page).getByRole('link', { name: 'Library' }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText('Library');
    await settle(page);

    // One Tab stop: the folder on view.
    const library = tree(page).getByRole('treeitem', { name: 'Library' });
    await expect(library).toHaveAttribute('aria-selected', 'true');
    await expect(library).toHaveAttribute('tabindex', '0');
    await library.focus();

    // Type the first letter to reach the folder, open it with the right
    // arrow, go into it, and show its files with Enter.
    await page.keyboard.press('K');
    const keys = tree(page).getByRole('treeitem', { name: top });
    await expect(keys).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(keys).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press('ArrowRight');
    const child = tree(page).getByRole('treeitem', { name: `A ${id}` });
    await expect(child).toBeFocused();
    await expect(child).toHaveAttribute('aria-level', '3');
    await page.keyboard.press('Enter');
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(`A ${id}`);
    await expect(page).toHaveURL(/\?folder=[0-9a-f-]{36}/);
    await expect(child).toHaveAttribute('aria-selected', 'true');
    await expect(child).toBeFocused();

    // Left goes to the parent, then closes it; Home goes to the top.
    await page.keyboard.press('ArrowLeft');
    await expect(keys).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(keys).toHaveAttribute('aria-expanded', 'false');
    await page.keyboard.press('Home');
    await expect(library).toBeFocused();
    await page.keyboard.press(' ');
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText('Library');
    await expectAccessible(page, 'the folder tree');
});

test('under 1024 px the folders open in a drawer', async ({ page }) => {
    const id = Date.now();
    const name = `Narrow ${id}`;
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto('/admin/media');
    await expect(tree(page)).toBeHidden();
    await newFolder(page, name);
    await breadcrumb(page).getByRole('link', { name: 'Library' }).click();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText('Library');

    await page.getByRole('button', { name: 'Folders', exact: true }).click();
    const drawer = page.getByRole('dialog', { name: 'Folders' });
    await expect(drawer).toBeVisible();
    await expectAccessible(page, 'the folders drawer at 320 px');
    // No sideways scrolling (WCAG 1.4.10).
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    await drawer.getByRole('treeitem', { name }).click();
    await expect(drawer).toBeHidden();
    await expect(breadcrumb(page).locator('[aria-current="page"]')).toHaveText(name);
});
