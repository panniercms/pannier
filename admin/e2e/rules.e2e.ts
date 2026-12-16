import { expect, expectAccessible, settle, test } from './fixtures';

// Conditional fields (ADR 0041, phase 2). The reference app's site settings
// show the announcement's text and link only while "Show an announcement"
// is on; the text is then required. A hero block's button link is required
// once the button has a label.

// The settings tests change the same record, so they run one after another.
test.describe.configure({ mode: 'serial' });

async function openSettings(page: import('@playwright/test').Page) {
    await page.goto('/admin/collections/settings');
    await settle(page);
}

const save = (page: import('@playwright/test').Page) => page.getByRole('button', { name: 'Save', exact: true }).click();

test('a field appears and disappears with its rule, and screen readers hear it once', async ({ page }) => {
    await openSettings(page);
    const on = page.getByRole('switch', { name: 'Show an announcement' });
    const text = page.getByRole('textbox', { name: /^Announcement/ });
    // The link is a link field (ADR 0040): a group named by its label.
    const link = page.getByRole('group', { name: /^Link/ });
    await expect(on).toHaveAttribute('aria-checked', 'false');
    await expect(text).toHaveCount(0);
    await expect(link).toHaveCount(0);

    await on.click();
    await expect(text).toBeVisible();
    await expect(link).toBeVisible();
    // Shown, the text is required.
    await expect(text).toHaveAttribute('aria-required', 'true');
    await expect(page.locator('[aria-live="polite"]').filter({ hasText: 'are now shown.' })).toHaveText(
        'Announcement and Link are now shown.',
    );
    await expectAccessible(page, 'the site settings with the announcement shown');

    await on.click();
    await expect(text).toHaveCount(0);
});

test('a required field that is shown must be filled; hidden, its value is cleared on save', async ({ page }) => {
    await openSettings(page);
    const on = page.getByRole('switch', { name: 'Show an announcement' });
    const text = page.getByRole('textbox', { name: /^Announcement/ });
    await on.click();
    await save(page);
    await expect(page.getByText('The announcement field is required.')).toBeVisible();

    await text.fill('We are moving house on Friday.');
    const link = page.getByRole('group', { name: /^Link/ });
    await link.getByRole('radiogroup').getByText('Address', { exact: true }).click();
    await link.getByRole('textbox', { name: 'Address of Link' }).fill('https://example.com/moving');
    await save(page);
    await settle(page);
    await expect(text).toHaveValue('We are moving house on Friday.');

    // Switching it off hides the fields; the save clears them.
    await on.click();
    await expect(text).toHaveCount(0);
    await save(page);
    await settle(page);
    await page.reload();
    await settle(page);
    await on.click();
    await expect(text).toHaveValue('');
    const cleared = page.getByRole('group', { name: /^Link/ });
    await cleared.getByRole('radiogroup').getByText('Address', { exact: true }).click();
    await expect(cleared.getByRole('textbox', { name: 'Address of Link' })).toHaveValue('');
});

test('a sub-field becomes required in a block when its rule holds', async ({ page }) => {
    await page.goto('/admin/collections/pages');
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await settle(page);
    const label = page.getByRole('textbox', { name: /^Button label/ }).first();
    // The button's link is a link field (ADR 0040); its address is
    // required while the button has a label.
    const group = page.getByRole('group', { name: /^Button link/ }).first();
    await group.getByRole('radiogroup').getByText('Address', { exact: true }).click();
    const link = group.getByRole('textbox', { name: 'Address of Button link' });
    await expect(link).not.toHaveAttribute('aria-required', 'true');
    await label.fill('Read the articles');
    await expect(link).toHaveAttribute('aria-required', 'true');
    // Pages have drafts: a save skips Required, publishing checks it.
    await page.getByRole('button', { name: 'Save and publish', exact: true }).click();
    await expect(page.getByText('The button link field is required.')).toBeVisible();
    await label.fill('');
    await expect(link).not.toHaveAttribute('aria-required', 'true');
});
