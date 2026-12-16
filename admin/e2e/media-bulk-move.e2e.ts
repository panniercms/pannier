import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Moving many files at once in the media library (ADR 0044, phase 2):
// selecting in the list and the grid, "Move to…" for the selection (the
// keyboard's way), dragging files and folders onto the tree and the
// breadcrumb, and a search typed while another folder opens. Every name is
// the test's own, since the tests share one library.

// A 1×1 PNG.
const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
    'base64',
);

const tree = (page: Page) => page.getByRole('tree', { name: 'Folders' });
const breadcrumb = (page: Page) => page.getByRole('navigation', { name: 'Folder path' });
const here = (page: Page) => breadcrumb(page).locator('[aria-current="page"]');
const toolbar = (page: Page) => page.getByRole('toolbar', { name: 'Actions on the selected files' });

async function newFolder(page: Page, name: string) {
    await page.getByRole('button', { name: 'New folder' }).click();
    const dialog = page.getByRole('dialog', { name: /^New folder in / });
    await dialog.getByLabel('Name').fill(name);
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText(`Folder ${name} created.`)).toBeVisible();
    await expect(here(page)).toHaveText(name);
}

async function openFolder(page: Page, name: string) {
    await tree(page).getByRole('treeitem', { name }).locator('a').click();
    await expect(here(page)).toHaveText(name);
}

// upload puts files into the folder on view, one at a time, and closes the
// details each opens.
async function upload(page: Page, names: string[]) {
    for (const name of names) {
        await page.locator('input[type="file"]').first().setInputFiles({ name, mimeType: 'image/png', buffer: png });
        const details = page.getByRole('dialog', { name });
        await expect(details).toBeVisible();
        await details.getByRole('button', { name: 'Close the details' }).click();
        await expect(details).toBeHidden();
    }
}

test('files are selected and moved together with Move to…', async ({ page }) => {
    const id = Date.now();
    const from = `Bulk from ${id}`;
    const to = `Bulk to ${id}`;
    const files = ['a', 'b', 'c'].map((x) => `bulk-${x}-${id}.png`);
    await page.goto('/admin/media');
    await newFolder(page, to);
    await breadcrumb(page).getByRole('link', { name: 'Library' }).click();
    await expect(here(page)).toHaveText('Library');
    await newFolder(page, from);
    await upload(page, files);
    await page.getByRole('button', { name: 'Show as a list' }).click();
    await expect(page.locator('[data-media-id]')).toHaveCount(3);
    await settle(page);

    // A click selects one file, Shift and a click the ones between.
    const box = (name: string) => page.getByRole('checkbox', { name: `Select ${name}` });
    const rows = page.getByRole('row');
    const first = await rows.nth(1).getByRole('checkbox').getAttribute('aria-label');
    const last = await rows.nth(3).getByRole('checkbox').getAttribute('aria-label');
    await page.getByRole('checkbox', { name: first ?? '' }).click();
    await expect(toolbar(page)).toContainText('1 file selected');
    await page.getByRole('checkbox', { name: last ?? '' }).click({ modifiers: ['Shift'] });
    await expect(toolbar(page)).toContainText('3 files selected');
    for (const f of files) {
        await expect(box(f)).toBeChecked();
    }
    await expect(page.getByRole('checkbox', { name: 'Select every file on this page' })).toBeChecked();
    await expectAccessible(page, 'files selected in the list');

    // One less; the box for the page is half checked. Escape clears and
    // focus goes to that box.
    await box(files[1]!).click();
    await expect(toolbar(page)).toContainText('2 files selected');
    await toolbar(page).getByRole('button', { name: 'Select all 3 on this page' }).click();
    await expect(toolbar(page)).toContainText('3 files selected');
    await toolbar(page).getByRole('button', { name: 'Move to…' }).focus();
    await page.keyboard.press('Escape');
    await expect(toolbar(page)).toBeHidden();
    await expect(page.getByRole('checkbox', { name: 'Select every file on this page' })).toBeFocused();

    // With the keyboard only: Space selects the page, Tab reaches the
    // selection's actions, Enter opens the dialog.
    await page.keyboard.press('Space');
    await expect(toolbar(page)).toContainText('3 files selected');
    await toolbar(page).getByRole('button', { name: 'Move to…' }).focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'Move 3 files' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Move to')).toBeFocused();
    await expectAccessible(page, 'moving many files');
    await dialog.getByLabel('Move to').selectOption({ label: to });
    await dialog.getByRole('button', { name: 'Move 3 files' }).press('Enter');
    await expect(toasts(page).getByText(`3 files moved to ${to}.`)).toBeVisible();
    await expect(dialog).toBeHidden();
    await expect(page.locator('[data-media-id]')).toHaveCount(0);
    await expect(toolbar(page)).toBeHidden();
    await expect(tree(page).getByRole('treeitem', { name: to })).toContainText('3 files');

    // The move is one line on the Activity page.
    await page.goto('/admin/activity?group=media');
    await expect(page.getByText(`moved 3 files to ${to}`)).toHaveCount(1);
});

test('files and folders are dragged onto the tree and the breadcrumb', async ({ page }) => {
    const id = Date.now();
    const src = `Drag src ${id}`;
    const dst = `Drag dst ${id}`;
    const files = ['x', 'y'].map((x) => `drag-${x}-${id}.png`);
    await page.goto('/admin/media');
    await page.getByRole('button', { name: 'Show as a grid' }).click();
    await newFolder(page, dst);
    await breadcrumb(page).getByRole('link', { name: 'Library' }).click();
    await expect(here(page)).toHaveText('Library');
    await newFolder(page, src);
    await upload(page, files);
    await settle(page);

    // Select both in the grid, then drag one of them: both go.
    for (const f of files) {
        await page.getByRole('checkbox', { name: `Select ${f}` }).check();
    }
    await expect(toolbar(page)).toContainText('2 files selected');
    await expectAccessible(page, 'files selected in the grid');
    const tile = page.locator('[data-media-id]').filter({ hasText: files[0] });
    await tile.dragTo(tree(page).getByRole('treeitem', { name: dst }));
    await expect(toasts(page).getByText(`2 files moved to ${dst}.`)).toBeVisible();
    await expect(page.locator('[data-media-id]')).toHaveCount(0);
    await expect(toolbar(page)).toBeHidden();

    // In the folder, a file dragged alone onto the breadcrumb's top level.
    await openFolder(page, dst);
    await expect(page.locator('[data-media-id]')).toHaveCount(2);
    await page
        .locator('[data-media-id]')
        .filter({ hasText: files[1] })
        .dragTo(breadcrumb(page).getByRole('link', { name: 'Library' }));
    await expect(toasts(page).getByText("1 file moved to the library's top level.")).toBeVisible();
    await expect(page.locator('[data-media-id]')).toHaveCount(1);

    // A folder dragged onto another goes inside it; not into itself.
    const srcRow = tree(page).getByRole('treeitem', { name: src });
    await srcRow.locator('> div').dragTo(tree(page).getByRole('treeitem', { name: dst }).locator('> div'));
    await expect(toasts(page).getByText(`Folder ${src} moved.`)).toBeVisible();
    await expect(tree(page).getByRole('treeitem', { name: src })).toHaveAttribute('aria-level', '3');
});

test('a search typed while another folder opens searches that folder', async ({ page }) => {
    const id = Date.now();
    const one = `Race one ${id}`;
    const two = `Race two ${id}`;
    await page.goto('/admin/media');
    await newFolder(page, two);
    await breadcrumb(page).getByRole('link', { name: 'Library' }).click();
    await expect(here(page)).toHaveText('Library');
    await newFolder(page, one);
    await settle(page);

    const href = await tree(page).getByRole('treeitem', { name: two }).locator('a').getAttribute('href');
    const twoId = new URL(href ?? '', page.url()).searchParams.get('folder');
    // Slow the folder's answer, so the search is typed before it arrives.
    await page.route(/\/admin\/media\?folder=/, async (route) => {
        await new Promise((r) => setTimeout(r, 400));
        await route.continue();
    });
    await tree(page).getByRole('treeitem', { name: two }).locator('a').click();
    await page.getByRole('searchbox', { name: 'Search files' }).fill('nothing-here');
    await expect(page).toHaveURL(new RegExp(`folder=${twoId}.*search=nothing-here`));
    await expect(here(page)).toHaveText(two);
    await page.waitForTimeout(800);
    await expect(page).toHaveURL(new RegExp(`folder=${twoId}`));
    await expect(here(page)).toHaveText(two);
});
