import type { Browser, Page } from '@playwright/test';

import { expect, expectAccessible, settle, signInWithForm, test, toasts } from './fixtures';

// Own records (ADR 0043, phase 2): the roles matrix's None, Own and All
// cells, a Contributor who edits only the authors they own, and an
// administrator transferring someone's records. One file, in order: the
// transfer moves records the second test made.
test.describe.configure({ mode: 'serial' });

async function signInAs(browser: Browser, baseURL: string | undefined, email: string): Promise<Page> {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, email);
    return page;
}

async function newAuthor(page: Page, name: string): Promise<string> {
    await page.goto('/admin/collections/authors/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Name/ }).first().fill(name);
    await page.getByRole('button', { name: /^(Save|Create|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/authors\/[0-9a-f-]{36}/);
    return new URL(page.url()).pathname;
}

test('the matrix gives each action for none, own or all records', async ({ page }) => {
    await page.goto('/admin/roles/contributor');
    await settle(page);
    const read = page.getByRole('combobox', { name: 'Read Authors', exact: true });
    const edit = page.getByRole('combobox', { name: 'Edit Authors', exact: true });
    const remove = page.getByRole('combobox', { name: 'Delete Authors', exact: true });
    await expect(read).toHaveValue('all');
    await expect(edit).toHaveValue('own');
    await expect(remove).toHaveValue('own');
    // Create has no own form: it stays a checkbox.
    await expect(page.getByRole('checkbox', { name: 'Create Authors', exact: true })).toBeChecked();
    // A single collection's one record belongs to nobody: no choice there.
    await expect(page.getByRole('combobox', { name: 'Edit Site settings', exact: true })).toHaveCount(0);

    // By keyboard: a native select, in the tab order.
    await edit.focus();
    await expect(edit).toBeFocused();
    await edit.selectOption('all');
    await read.selectOption('own');
    const warning = page.getByText(
        'Edit reaches further than Read for Authors: this role would change records it cannot find.',
    );
    await expect(warning).toBeVisible();
    await expect(edit).toHaveAccessibleDescription(/Edit reaches further than Read for Authors/);
    await expectAccessible(page, 'the roles matrix with own and all cells and a warning');

    await read.selectOption('all');
    await edit.selectOption('own');
    await expect(warning).toHaveCount(0);
    await remove.selectOption('none');
    await expect(remove).toHaveValue('none');
    // Nothing is saved: the role stays as global-setup made it.
    await page.reload();
    await settle(page);
    await expect(page.getByRole('combobox', { name: 'Delete Authors', exact: true })).toHaveValue('own');
});

test('a contributor edits only the authors they own', async ({ browser, baseURL }) => {
    const suffix = Math.random().toString(36).slice(2, 7);
    const otto = await signInAs(browser, baseURL, 'otto@example.com');
    const ottos = await newAuthor(otto, `Otto's author ${suffix}`);
    await otto.context().close();

    const olga = await signInAs(browser, baseURL, 'olga@example.com');
    const mine = await newAuthor(olga, `Olga's author ${suffix}`);
    await olga.goto(mine);
    await settle(olga);
    await expect(olga.getByRole('textbox', { name: /^Name/ }).first()).toBeEditable();
    // Her own, and she may not give it away: the reason is there for
    // screen readers too.
    await expect(olga.getByText(/^Olga Owner The Contributor role may not change who owns authors/)).toBeVisible();

    // Otto's: read, not changed, and the page says whose it is.
    await olga.goto(ottos);
    await settle(olga);
    await expect(
        olga.getByText(
            'The Contributor role may update only authors they own; Otto Other owns this one. You can read it, not change it.',
        ),
    ).toBeVisible();
    await expect(olga.getByRole('textbox', { name: /^Name/ }).first()).toBeDisabled();
    await expectAccessible(olga, 'someone else’s record under an own grant');

    // Mine narrows the table to her own.
    await olga.goto('/admin/collections/authors');
    await settle(olga);
    const mineButton = olga.getByRole('button', { name: 'Mine', exact: true });
    await expect(mineButton).toHaveAttribute('aria-pressed', 'false');
    await mineButton.click();
    await olga.waitForURL(/filter%5B_owner%5D=me|filter\[_owner\]=me/);
    await settle(olga);
    await expect(olga.getByRole('button', { name: 'Mine', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(olga.getByText(`Olga's author ${suffix}`)).toBeVisible();
    await expect(olga.getByText(`Otto's author ${suffix}`)).toHaveCount(0);
    await expectAccessible(olga, 'the table narrowed to Mine');
    await olga.context().close();
});

test('an administrator transfers someone’s records', async ({ page }) => {
    await page.goto('/admin/users');
    await settle(page);
    await page
        .getByRole('link', { name: /Otto Other/ })
        .first()
        .click();
    await page.waitForURL(/\/admin\/users\/[0-9a-f-]{36}/);
    await settle(page);
    await page.getByRole('button', { name: 'More for Otto Other', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Transfer records…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Transfer the records of Otto Other?' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(/Otto Other owns \d+ records?:/)).toBeVisible();
    const transfer = dialog.getByRole('button', { name: 'Transfer', exact: true });
    // Nothing is chosen yet.
    await expect(transfer).toBeDisabled();
    await dialog.getByRole('combobox', { name: 'New owner' }).selectOption({ label: 'Tara Taker' });
    await expect(transfer).toBeEnabled();
    await expectAccessible(page, 'the Transfer records dialog');
    await transfer.click();
    await expect(toasts(page).getByText(/records? of Otto Other now belongs? to Tara Taker\./)).toBeVisible();
});
