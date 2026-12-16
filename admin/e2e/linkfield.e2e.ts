import type { Locator, Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// The link input (ADR 0040). Each test makes a page of its own with a hero
// block, whose button link is a link field inside items, so the tests do
// not change what other tests read.

async function newPageWithHero(page: Page, title: string): Promise<Locator> {
    await page.goto('/admin/collections/pages/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page
        .getByRole('button', { name: /^Add to / })
        .first()
        .click();
    await page.getByRole('option', { name: /^Hero/ }).click();
    await page
        .getByRole('textbox', { name: /^Heading/ })
        .first()
        .fill('Welcome');
    return page.getByRole('group', { name: /^Button link/ }).first();
}

// A new page is created as a draft; the editor then opens it.
async function save(page: Page) {
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
}

test('a link to a page: the picker, an anchor, the title as the label placeholder', async ({ page }) => {
    const link = await newPageWithHero(page, 'Link to an article');
    await expect(link.getByRole('radio', { name: 'Content' })).toBeChecked();
    // More than one collection: the collection first.
    await link
        .getByRole('combobox', { name: /Collection of the Button link link/ })
        .selectOption({ label: 'Articles' });
    await link.getByRole('button', { name: /^Button link/ }).click();
    await page.getByRole('combobox', { name: /Search/ }).fill('Analytical');
    await page.getByRole('option', { name: /Notes on the Analytical Engine/ }).click();
    await expect(link.getByRole('textbox', { name: 'Label' })).toHaveAttribute(
        'placeholder',
        'Notes on the Analytical Engine',
    );
    await link.getByRole('textbox', { name: 'Anchor on the page' }).fill('#history');
    await link.getByRole('checkbox', { name: 'Open in a new tab' }).check();
    await save(page);
    await settle(page);

    await page.reload();
    await settle(page);
    const saved = page.getByRole('group', { name: /^Button link/ }).first();
    await expect(saved.getByRole('button', { name: /Notes on the Analytical Engine/ })).toBeVisible();
    await expect(saved.getByRole('textbox', { name: 'Anchor on the page' })).toHaveValue('history');
    await expect(saved.getByRole('checkbox', { name: 'Open in a new tab' })).toBeChecked();
    await expect(saved.getByRole('textbox', { name: 'Label' })).toHaveAttribute(
        'placeholder',
        'Notes on the Analytical Engine',
    );
});

test('a link to a page that is not published says so', async ({ page }) => {
    const link = await newPageWithHero(page, 'Link to a draft');
    await link
        .getByRole('combobox', { name: /Collection of the Button link link/ })
        .selectOption({ label: 'Articles' });
    await link.getByRole('button', { name: /^Button link/ }).click();
    await page.getByRole('combobox', { name: /Search/ }).fill('moth');
    await page.getByRole('option', { name: /What we learned from a moth/ }).click();
    await save(page);
    await settle(page);
    await page.reload();
    await settle(page);
    await expect(
        page
            .getByRole('group', { name: /^Button link/ })
            .first()
            .getByText('Not published: hidden from visitors.'),
    ).toBeVisible();
});

test('a link to an address is checked as it is typed', async ({ page }) => {
    const link = await newPageWithHero(page, 'Link to an address');
    await link.getByRole('radiogroup').getByText('Address', { exact: true }).click();
    const address = link.getByRole('textbox', { name: 'Address of Button link' });
    await address.fill('javascript:alert(1)');
    await expect(link.getByText('Use an address that starts with https:, http:, mailto:, tel:, / or #.')).toBeVisible();
    await address.fill('/articles');
    await expect(link.getByText('Use an address that starts with')).toHaveCount(0);
    await expect(link.getByRole('textbox', { name: 'Label' })).toHaveAttribute('placeholder', '/articles');
    await link.getByRole('textbox', { name: 'Label' }).fill('All articles');
    await save(page);
    await settle(page);
    await page.reload();
    await settle(page);
    const saved = page.getByRole('group', { name: /^Button link/ }).first();
    await expect(saved.getByRole('radio', { name: 'Address' })).toBeChecked();
    await expect(saved.getByRole('textbox', { name: 'Address of Button link' })).toHaveValue('/articles');
    await expect(saved.getByRole('textbox', { name: 'Label' })).toHaveValue('All articles');
});

test('a link to a file uses the media library', async ({ page }) => {
    const link = await newPageWithHero(page, 'Link to a file');
    await link.getByRole('radiogroup').getByText('File', { exact: true }).click();
    await link.getByRole('button', { name: 'Choose…' }).click();
    const dialog = page.getByRole('dialog');
    await dialog
        .getByRole('button', { name: /harbour\.png/ })
        .or(dialog.getByRole('option', { name: /harbour\.png/ }))
        .first()
        .click();
    await expect(link.getByText('harbour.png')).toBeVisible();
    await save(page);
    await settle(page);
    await page.reload();
    await settle(page);
    const saved = page.getByRole('group', { name: /^Button link/ }).first();
    await expect(saved.getByRole('radio', { name: 'File' })).toBeChecked();
    await expect(saved.getByText('harbour.png')).toBeVisible();
});

test('the link input works with the keyboard', async ({ page }) => {
    const link = await newPageWithHero(page, 'Link by keyboard');
    const pageKind = link.getByRole('radio', { name: 'Content' });
    await pageKind.focus();
    // Arrow keys move between the kinds, as in any radio group.
    await page.keyboard.press('ArrowRight');
    await expect(link.getByRole('radio', { name: 'Address' })).toBeChecked();
    await expect(link.getByRole('radio', { name: 'Address' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(link.getByRole('textbox', { name: 'Address of Button link' })).toBeFocused();
    await page.keyboard.type('https://example.org/');
    await page.keyboard.press('Tab');
    await expect(link.getByRole('textbox', { name: 'Label' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(link.getByRole('checkbox', { name: 'Open in a new tab' })).toBeFocused();
    await page.keyboard.press('Space');
    await expect(link.getByRole('checkbox', { name: 'Open in a new tab' })).toBeChecked();

    // Back to Page: the picker opens with Enter and picks with the keyboard.
    await link.getByRole('radio', { name: 'Address' }).focus();
    await page.keyboard.press('ArrowLeft');
    await expect(pageKind).toBeChecked();
    await link.getByRole('button', { name: /^Button link/ }).focus();
    await page.keyboard.press('Enter');
    await page.keyboard.type('Analytical');
    // The search answers after a pause; Enter picks its one result.
    await expect(page.getByRole('listbox').getByRole('option')).toHaveCount(1);
    await expect(page.getByRole('option', { name: /Analytical Engine/ })).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(link.getByRole('button', { name: /Analytical Engine/ })).toBeVisible();
    await expectAccessible(page, 'a page with a link to a page');
});

test('a rich text link to a page: picked by search, written as its path', async ({ page }) => {
    // A new article, so other tests' records stay as they are.
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`Linked ${Math.random().toString(36).slice(2, 7)}`);
    const body = page.locator('.ProseMirror').first();
    await body.click();
    await page.keyboard.type('Read about us');
    await page.keyboard.down('Shift');
    for (let i = 0; i < 'about us'.length; i++) {
        await page.keyboard.press('ArrowLeft');
    }
    await page.keyboard.up('Shift');
    await page.getByRole('button', { name: 'Link', exact: true }).first().click();

    // What a link field offers: Content, Address, File; Content first.
    const picker = page.getByRole('group', { name: 'Link to' });
    await expect(picker.getByRole('radio', { name: 'Content' })).toBeChecked();
    await expect(picker.getByRole('radio', { name: 'Address' })).toBeVisible();
    await picker.getByRole('combobox', { name: /Collection of the Link to link/ }).selectOption({ label: 'Pages' });
    await picker.getByRole('button', { name: /^Link to|^Choose page/ }).click();
    await page.getByRole('combobox', { name: /Search/ }).fill('About');
    await page
        .getByRole('option', { name: /^About/ })
        .first()
        .click();
    await expectAccessible(page, 'the rich text link picker');
    await page.getByRole('button', { name: 'Add link' }).click();

    await expect(body.locator('a', { hasText: 'about us' })).toHaveAttribute('href', /^\/pages\/about/);
    // Still on the new article: Enter or a pick did not send the form.
    await expect(page).toHaveURL(/\/articles\/new/);
});
