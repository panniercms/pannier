import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, signInWithForm, test } from './fixtures';

// Filling a translation from another language (ADR 0029, note of
// 2026-12-10): the prompt on an empty translation, the dialog's choice
// between filling only empty fields and replacing them all, callouts (a
// localized blocks field of the reference app) keeping their _keys, and a
// field the role may only read left alone. Each test makes an article of
// its own, so no other test has it open.

const unique = () => Math.random().toString(36).slice(2, 7);

// newArticle creates an English article with a title and one callout, and
// returns its address.
async function newArticle(page: Page, title: string): Promise<string> {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: 'Add Callouts', exact: true }).click();
    await page.getByRole('button', { name: /^Add to / }).click();
    await page.getByRole('menuitem', { name: /^Callout/ }).click();
    await page
        .getByRole('textbox', { name: /^Heading/ })
        .first()
        .fill('Before you start');
    await page.getByRole('textbox', { name: /^Text/ }).first().fill('Read the first article.');
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    return new URL(page.url()).pathname;
}

// calloutKeys reads the _keys of the callouts on view, from the boxes the
// list draws for its items (data-field="callouts.<key>").
async function calloutKeys(page: Page): Promise<string[]> {
    return page.evaluate(() =>
        Array.from(document.querySelectorAll('[data-field^="callouts."]'))
            .map((el) => el.getAttribute('data-field') ?? '')
            .filter((path) => path.split('.').length === 2)
            .map((path) => path.split('.')[1] ?? ''),
    );
}

// The toasts, not their copy for screen readers.
const toasts = (page: Page) => page.getByRole('region', { name: 'Notifications' });
const title = (page: Page) => page.getByRole('textbox', { name: /^Title/ }).first();
const save = async (page: Page) => {
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();
};

test('an empty translation is filled from English, keeping the callouts’ keys', async ({ page }) => {
    const name = `Fill ${unique()}`;
    const url = await newArticle(page, name);
    const english = await calloutKeys(page);
    expect(english).toHaveLength(1);

    await page.goto(`${url}?locale=fr`);
    await settle(page);
    await expect(title(page)).toHaveValue('');
    const prompt = page.getByText('This translation is empty. Fill it from English?');
    await expect(prompt).toBeVisible();
    await expectAccessible(page, 'the editor offering to fill an empty translation');

    // By keyboard: the prompt's button takes Enter.
    const fill = page.getByRole('button', { name: 'Fill from English', exact: true });
    await fill.focus();
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText(/^Filled \d+ fields from English\. Review them, then save\.$/)).toBeVisible();
    await expect(title(page)).toHaveValue(name);
    // The cursor goes to the first field filled.
    await expect(title(page)).toBeFocused();
    await expect(page.getByText(/^\d+ unsaved changes?$/)).toBeVisible();
    await expect(prompt).toHaveCount(0);
    expect(await calloutKeys(page)).toEqual(english);

    // Nothing was saved until now.
    await save(page);
    await page.reload();
    await settle(page);
    await expect(title(page)).toHaveValue(name);
    expect(await calloutKeys(page)).toEqual(english);
    await expect(page.getByText('This translation is empty. Fill it from English?')).toHaveCount(0);
});

test('filling asks before replacing what the translation has', async ({ page }) => {
    const name = `Replace ${unique()}`;
    const url = await newArticle(page, name);
    await page.goto(`${url}?locale=fr`);
    await settle(page);
    await title(page).fill('Mon propre titre');

    // From the language menu: the dialog, with English chosen.
    await page.getByRole('button', { name: /^Français/ }).click();
    await page.getByRole('button', { name: 'Fill from another language…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Fill Français from another language' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('radio', { name: /^English/ })).toBeChecked();
    await expect(dialog.getByText('1 field already has a value in Français:')).toBeVisible();
    const onlyEmpty = dialog.getByRole('radio', { name: 'Fill only the empty fields' });
    await expect(onlyEmpty).toBeChecked();
    await expectAccessible(page, 'the fill dialog with fields to replace');

    // Only empty fields: the title stays.
    await dialog.getByRole('button', { name: 'Fill fields' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(title(page)).toHaveValue('Mon propre titre');
    expect(await calloutKeys(page)).toHaveLength(1);

    // Again, replacing them all, by keyboard: arrows move within the
    // radio group, Enter submits.
    await page.getByRole('button', { name: /^Français/ }).click();
    await page.getByRole('button', { name: 'Fill from another language…' }).click();
    const again = page.getByRole('dialog', { name: 'Fill Français from another language' });
    await again.getByRole('radio', { name: 'Fill only the empty fields' }).focus();
    await page.keyboard.press('ArrowDown');
    await expect(again.getByRole('radio', { name: 'Replace them with the English values' })).toBeChecked();
    await expect(again.getByText('1 field will be filled from English.')).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(again).toHaveCount(0);
    await expect(title(page)).toHaveValue(name);

    // Escape closes the dialog without filling.
    await title(page).fill('Encore le mien');
    await page.getByRole('button', { name: /^Français/ }).click();
    await page.getByRole('button', { name: 'Fill from another language…' }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(title(page)).toHaveValue('Encore le mien');
});

test('a field the role may only read is left alone', async ({ page, browser, baseURL }) => {
    const name = `Read-only ${unique()}`;
    const url = await newArticle(page, name);

    // The Linguist role may read the title but not change it.
    const setTitle = async (state: 'Read-only' | 'Editable') => {
        await page.goto('/admin/roles/linguist');
        await settle(page);
        await page.locator('button[aria-controls="fields-articles"]').click();
        await page
            .locator('#fields-articles')
            .getByRole('radiogroup', { name: 'Title', exact: true })
            .getByRole('radio', { name: state })
            .check();
        await page.getByRole('button', { name: /^Save/ }).click();
        await expect(toasts(page).getByText('Saved. The change applies at once.')).toBeVisible();
    };
    await setTitle('Read-only');

    try {
        const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
        const lena = await context.newPage();
        await signInWithForm(lena, 'lena@example.com');
        await lena.goto(`${url}?locale=fr`);
        await settle(lena);

        await expect(title(lena)).toHaveAttribute('readonly', '');
        await lena.getByRole('button', { name: 'Fill from English', exact: true }).click();
        await expect(toasts(lena).getByText(/^Filled \d+ fields? from English\./)).toBeVisible();
        // The title is not filled; the callouts are, and the save is
        // accepted.
        await expect(title(lena)).toHaveValue('');
        expect(await calloutKeys(lena)).toHaveLength(1);
        await expectAccessible(lena, 'a filled translation with a read-only title');
        await save(lena);
        await context.close();
    } finally {
        await setTitle('Editable');
    }
});
