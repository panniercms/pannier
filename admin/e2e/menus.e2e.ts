import type { Page } from '@playwright/test';

import { expect, settle, test } from './fixtures';

// Menus (ADR 0040, phase 3): records of the menus collection, whose entries
// are links, two levels deep. The seeded main menu holds the About page,
// with an article and the source code under it, and a draft article.

async function openMainMenu(page: Page) {
    await page.goto('/admin/collections/menus');
    await page.getByRole('link', { name: 'Main menu' }).first().click();
    await settle(page);
}

test('the main menu shows each entry by its label or page title, and marks unpublished pages', async ({ page }) => {
    await openMainMenu(page);
    const entries = page.getByRole('list', { name: 'Entries' }).first();
    // An entry without a label is shown by its page's title.
    await expect(entries.getByRole('button', { name: /^1\s*About/ })).toBeVisible();
    const draft = entries.getByRole('button', { name: /^2\s*What we learned from a moth/ });
    await expect(draft).toBeVisible();
    await expect(draft.getByText('Not published')).toBeVisible();

    // The entries under About, one level down (a short list opens its
    // cards).
    await expect(entries.getByRole('button', { name: /^1\s*About/ })).toHaveAttribute('aria-expanded', 'true');
    const submenu = page.getByRole('list', { name: 'Submenu' }).first();
    await expect(submenu.getByRole('button', { name: /^1\s*Notes on the Analytical Engine/ })).toBeVisible();
    await expect(submenu.getByRole('button', { name: /^2\s*Source code/ })).toBeVisible();
});

test('a new menu: entries with links, one level down, reordered with Alt+arrows', async ({ page }) => {
    await page.goto('/admin/collections/menus/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Title/ }).fill('Footer');
    // The menu's own Add item comes after those of the entries' submenus.
    const add = () => page.getByRole('button', { name: 'Add item' }).last();

    // A link to an address, with a label.
    await add().click();
    let link = page.getByRole('group', { name: /^Link/ }).last();
    await link.getByRole('radiogroup').getByText('Address', { exact: true }).click();
    await link.getByRole('textbox', { name: /^Address of Link/ }).fill('/privacy');
    await link.getByRole('textbox', { name: 'Label' }).fill('Privacy');

    // A link to a page, with no label: the page's title shows.
    await add().click();
    link = page.getByRole('group', { name: /^Link/ }).last();
    await link.getByRole('combobox', { name: /Collection of the Link link/ }).selectOption({ label: 'Pages' });
    await link.getByRole('button', { name: /^Link/ }).click();
    await page.getByRole('combobox', { name: /Search/ }).fill('About');
    await page.getByRole('option', { name: /About/ }).first().click();
    await expect(link.getByRole('textbox', { name: 'Label' })).toHaveAttribute('placeholder', 'About');

    // Alt+↑ moves the About entry above Privacy, and keeps it focused.
    const list = page.getByRole('list', { name: 'Entries' }).first();
    await list.getByRole('button', { name: /^2\s*About/ }).focus();
    await page.keyboard.press('Alt+ArrowUp');
    await expect(list.getByRole('button', { name: /^1\s*About/ })).toBeFocused();
    await expect(list.getByRole('button', { name: /^2\s*Privacy/ })).toBeVisible();

    // An entry under About: its submenu's Add item is the first one now.
    await page.getByRole('button', { name: 'Add item' }).first().click();
    const submenu = page.getByRole('list', { name: 'Submenu' }).first();
    link = submenu.getByRole('group', { name: /^Link/ }).first();
    await link.getByRole('radiogroup').getByText('Address', { exact: true }).click();
    await link.getByRole('textbox', { name: /^Address of Link/ }).fill('https://example.org/');
    await link.getByRole('textbox', { name: 'Label' }).fill('Our friends');
    await link.getByRole('checkbox', { name: 'Open in a new tab' }).check();

    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/menus\/[0-9a-f-]{36}/);
    await page.reload();
    await settle(page);
    // The key comes from the title.
    await expect(page.getByRole('textbox', { name: /^Key/ })).toHaveValue('footer');
    const saved = page.getByRole('list', { name: 'Entries' }).first();
    await expect(saved.getByRole('button', { name: /^1\s*About/ })).toBeVisible();
    await expect(saved.getByRole('button', { name: /^2\s*Privacy/ })).toBeVisible();
    await expect(
        page
            .getByRole('list', { name: 'Submenu' })
            .first()
            .getByRole('button', { name: /^1\s*Our friends/ }),
    ).toBeVisible();
});
