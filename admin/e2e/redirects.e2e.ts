import { expect, expectAccessible, settle, test } from './fixtures';

// Redirects in the admin (ADR 0033, phase 3): the publish dialog that says
// a page moves and adds a redirect, and the redirect editor's page picker
// and language.
// Nothing is published or saved, so the shared sample content stays as it
// is for the other tests.

test('publishing at a new address says the page moves', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await expect(page.getByRole('toolbar').first()).toBeVisible();
    await settle(page);

    await page.locator('#field-slug').fill('the-analytical-engine');
    await page.getByRole('button', { name: /^Save and publish/ }).click();

    const dialog = page.getByRole('dialog', { name: 'This page moves' });
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText(
        'In English, publishing moves this page from /articles/notes-on-the-analytical-engine to /articles/the-analytical-engine.',
    );
    const box = dialog.getByRole('checkbox', { name: 'Add a redirect from the old address' });
    await expect(box).toBeChecked();
    // Focus is in the dialog.
    await expect(dialog.locator(':focus')).toHaveCount(1);
    await expectAccessible(page, 'the publish dialog of a page that moves');

    // Escape closes it, and nothing is published.
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(page.locator('#field-slug')).toHaveValue('the-analytical-engine');
});

test('a redirect picks its page from the collections with addresses', async ({ page }) => {
    await page.goto('/admin/collections/redirects/new');
    await expect(page.locator('main')).toBeVisible();
    await settle(page);

    const collection = page.getByLabel('Collection of the To page');
    await expect(collection).toHaveValue('articles');
    await page.locator('#field-to_record').click();
    const search = page.getByRole('combobox', { name: /Search/ });
    await expect(search).toBeFocused();
    // Other tests add articles, so the picker's first page may not hold
    // it: find it as an editor would.
    await search.fill('Analytical');
    await expect(page.getByRole('option', { name: 'Notes on the Analytical Engine' })).toBeVisible();
    // Earlier matches stay dimmed while a search is on its way; look once
    // it has settled.
    await expect(page.getByRole('listbox').last()).not.toHaveAttribute('aria-busy', 'true');
    await expect(page.locator('ul[role="listbox"].opacity-55')).toHaveCount(0);
    await expectAccessible(page, 'the redirect editor with its page picker open');
    await page.getByRole('option', { name: 'Notes on the Analytical Engine' }).click();
    await expect(page.locator('#field-to_record')).toContainText('Notes on the Analytical Engine');

    // The source is shown, not edited.
    await expect(page.getByRole('radio', { name: 'manual' })).toBeDisabled();

    // The Language is every language, or one of the site's, by name.
    const language = page.getByRole('combobox', { name: 'Language' });
    await expect(language).toHaveValue('');
    await expect(language.locator('option')).toHaveText([
        'Every language',
        'English',
        'Français',
        'Deutsch',
        'Español',
    ]);
    await language.selectOption({ label: 'Français' });
    await expect(language).toHaveValue('fr');
    await expectAccessible(page, 'the redirect editor with a language chosen');
});
