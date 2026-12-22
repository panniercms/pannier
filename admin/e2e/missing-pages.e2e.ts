import { expect, expectAccessible, settle, test } from './fixtures';
import { missingPages } from './missing';

// The redirects' log of missing pages (ADR 0033, note of 2026-12-20,
// section 2): reached from the redirects' table, paths shown safely,
// Create redirect with the address and language filled in, and Ignore and
// Remove, single and in bulk, from the keyboard. global-setup.ts seeds the
// rows. The tests change them in turn, so they run one after the other.
test.describe.configure({ mode: 'serial' });

test('the redirects lead to their missing pages, shown safely', async ({ page }) => {
    await page.goto('/admin/collections/redirects');
    const button = page.getByRole('link', { name: /^Missing pages \d+ addresses asked for in the last 7 days$/ });
    await expect(button).toBeVisible();
    await expectAccessible(page, 'the redirects with their Missing pages button');
    await button.click();
    await expect(page.getByRole('heading', { level: 1, name: 'Missing pages' })).toBeVisible();
    await settle(page);

    const table = page.getByRole('table');
    // The most asked for first, with where visitors came from.
    await expect(table.getByRole('row').nth(1)).toContainText(missingPages.upload);
    await expect(table.getByRole('row').nth(1)).toContainText('www.google.com');
    await expect(table.getByRole('row', { name: new RegExp(missingPages.room) })).toContainText('Your page /our-rooms');
    // Decoded where that is plain text; a right-to-left override stays
    // percent-encoded, so the path reads as what it is.
    await expect(table.getByRole('rowheader', { name: '/café-menu' })).toBeVisible();
    await expect(table.getByRole('rowheader', { name: missingPages.hostile })).toBeVisible();
    expect(await page.locator('main').innerText()).not.toContain('\u202e');
    // The long path wraps in its cell; the page does not scroll sideways.
    await expect(table.getByRole('rowheader', { name: missingPages.long })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    // At 320 px too: the table scrolls in its box, the page does not.
    await page.setViewportSize({ width: 320, height: 640 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await page.setViewportSize({ width: 1280, height: 800 });
    // The language of each address, by name; the ignored row is not here.
    await expect(table.getByRole('row', { name: /\/es\/casas\/la-villa/ })).toContainText('Español');
    await expect(table.getByRole('rowheader', { name: missingPages.ignored })).toHaveCount(0);
    await expectAccessible(page, 'missing pages');
});

test('Create redirect opens the redirect editor with the address and language', async ({ page }) => {
    await page.goto('/admin/collections/redirects/missing');
    await settle(page);
    // Named by what it shows, described by the row's address.
    const create = page.getByRole('row', { name: /café-menu/ }).getByRole('link', { name: 'Create redirect' });
    await expect(create).toHaveAccessibleDescription('/café-menu');
    await create.focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/collections\/redirects\/new\?/);
    // As the page shows it; saved, it is stored as the path is.
    await expect(page.locator('#field-from')).toHaveValue('/café-menu');
    await expect(page.locator('#field-locale')).toHaveValue('fr');
    // Nothing is saved: the editor saves as for any redirect.
});

test('Ignore, Stop ignoring and Remove, single and in bulk', async ({ page }) => {
    await page.goto('/admin/collections/redirects/missing');
    await settle(page);
    const table = page.getByRole('table');

    // Choose a row from the keyboard: the bulk actions appear.
    const choose = page.getByRole('checkbox', { name: `Choose ${missingPages.spanish}` });
    await choose.focus();
    await page.keyboard.press('Space');
    const bulk = page.getByRole('toolbar', { name: 'Actions on the chosen addresses' });
    await expect(bulk).toContainText('1 chosen');
    await bulk.getByRole('button', { name: 'Ignore' }).click();
    await expect(table.getByRole('rowheader', { name: missingPages.spanish })).toHaveCount(0);
    await expect(bulk).toBeHidden();

    // The ignored ones are a choice away, and come back from a row's menu.
    await page.getByLabel('Show').selectOption('ignored');
    await expect(table.getByRole('rowheader', { name: missingPages.spanish })).toBeVisible();
    await page.getByRole('button', { name: `More actions for ${missingPages.spanish}` }).click();
    await page.getByRole('menuitem', { name: 'Stop ignoring' }).click();
    await expect(table.getByRole('rowheader', { name: missingPages.spanish })).toHaveCount(0);

    // Remove asks first, and says the address comes back if asked for again.
    await page.getByRole('button', { name: `More actions for ${missingPages.ignored}` }).click();
    await page.getByRole('menuitem', { name: 'Remove' }).click();
    const dialog = page.getByRole('dialog', { name: 'Remove 1 address?' });
    await expect(dialog).toContainText('listed again if it is asked for again');
    await expectAccessible(page, 'removing a missing page');
    await dialog.getByRole('button', { name: 'Remove' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText('Nothing ignored')).toBeVisible();

    // A search for an address that is not there says so, with a way back.
    await page.getByLabel('Show').selectOption('');
    await expect(table.getByRole('rowheader', { name: missingPages.spanish })).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search addresses' }).fill('nothing-like-this');
    await page.keyboard.press('Enter');
    await expect(page.getByText('No matching addresses')).toBeVisible();
    await page.getByRole('link', { name: 'Clear the search' }).click();
    await expect(table.getByRole('rowheader', { name: missingPages.spanish })).toBeVisible();
});
