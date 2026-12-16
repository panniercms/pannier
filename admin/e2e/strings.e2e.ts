import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// The string translation screen (ADR 0046): the site strings (ADR 0040)
// as a table, edited in place and saved as one save. The sample content
// gives every string in French, German and Spanish, and none in
// English.

test.describe.configure({ mode: 'serial' });

const cell = (page: import('@playwright/test').Page, label: string, language: string) =>
    page.getByRole('textbox', { name: `${label} in ${language}`, exact: true });

test('the strings open as a table, which search and filters narrow', async ({ page }) => {
    // The strings' own page opens the screen, in French, the first
    // language after English.
    await page.goto('/admin/collections/strings');
    await expect(page).toHaveURL(/\/admin\/strings$/);
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Site strings', level: 1 })).toBeVisible();
    await expect(page.getByRole('combobox', { name: 'Language', exact: true })).toHaveValue('fr');
    const table = page.getByRole('table', { name: 'Site strings in Français' });
    await expect(table.getByRole('columnheader', { name: 'English', exact: true })).toBeVisible();
    await expect(cell(page, 'Questions', 'Français')).toHaveValue('Questions');

    // Search matches a label, and a translation.
    const search = page.getByRole('searchbox', { name: 'Search strings' });
    await search.fill('byline');
    await expect(table.getByRole('rowheader')).toHaveCount(1);
    await expect(table.getByRole('rowheader')).toContainText('Byline');
    await search.fill('sur {pages}');
    await expect(table.getByRole('rowheader')).toContainText(['Page number']);
    await search.fill('');

    // Every string is translated: "Not translated" shows none.
    const filters = page.getByRole('group', { name: 'Show' });
    await filters.getByRole('button', { name: /^Not translated/ }).click();
    await expect(page.getByText('No strings match')).toBeVisible();
    await filters.getByRole('button', { name: /^Translated/ }).click();
    await expect(table.getByRole('rowheader')).toHaveCount(15);

    // In English nothing is written, and each reads its default.
    await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption('en');
    await expect(page).toHaveURL(/locale=en/);
    await expect(cell(page, 'Questions', 'English')).toHaveValue('');
    await expect(cell(page, 'Questions', 'English')).toHaveAttribute('placeholder', 'Questions');
});

test('two cells, one save', async ({ page }) => {
    await page.goto('/admin/strings?locale=fr');
    await settle(page);
    await cell(page, 'Questions', 'Français').fill('Questions fréquentes');
    // A misspelt placeholder warns, without blocking the save.
    await cell(page, 'Byline', 'Français').fill('De {autor}');
    await expect(page.getByText('The placeholder {author} is missing.')).toBeVisible();
    await expect(cell(page, 'Byline', 'Français')).toHaveAccessibleDescription(/\{author\} is missing/);
    await expect(page.getByText('2 unsaved changes in Français')).toBeVisible();

    // ⌘S (Ctrl+S elsewhere) saves both as one version.
    await page.keyboard.press('ControlOrMeta+s');
    await expect(toasts(page).getByText('2 strings saved.')).toBeVisible();
    const history = page.getByRole('region', { name: 'Recent saves' });
    await expect(history.getByRole('listitem').first()).toContainText('2 strings in Français');

    await page.reload();
    await settle(page);
    await expect(cell(page, 'Questions', 'Français')).toHaveValue('Questions fréquentes');
    await expect(cell(page, 'Byline', 'Français')).toHaveValue('De {autor}');
});

test('a changed source is marked, and can be kept', async ({ page }) => {
    // English is written: the French Questions now stand on an old source.
    await page.goto('/admin/strings?locale=en');
    await settle(page);
    await page.getByRole('button', { name: 'Copy the default into Questions', exact: true }).click();
    await expect(cell(page, 'Questions', 'English')).toHaveValue('Questions');
    await cell(page, 'Questions', 'English').fill('Frequently asked');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(toasts(page).getByText('1 string saved.')).toBeVisible();

    await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption('fr');
    await expect(page).toHaveURL(/locale=fr/);
    await page
        .getByRole('group', { name: 'Show' })
        .getByRole('button', { name: /^Source changed/ })
        .click();
    const table = page.getByRole('table');
    await expect(table.getByRole('rowheader')).toHaveCount(1);
    await expect(table.getByRole('rowheader')).toContainText('Source changed');
    await expect(table.getByRole('cell', { name: 'Frequently asked' })).toBeVisible();

    await page.getByRole('button', { name: 'Mark Questions as still correct', exact: true }).click();
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(toasts(page).getByText('1 string marked as still correct.')).toBeVisible();
    await expect(page.getByText('No strings match')).toBeVisible();
});

test('an import is previewed, then saved as one save', async ({ page }) => {
    await page.goto('/admin/strings?locale=fr');
    await settle(page);
    const file = {
        newer: 'Plus récents',
        older: 'Articles plus anciens',
        page_of: 'Page {page}',
        nope: 'Rien',
    };
    await page.locator('input[type="file"]').setInputFiles({
        name: 'strings-fr.json',
        mimeType: 'application/json',
        buffer: Buffer.from(JSON.stringify(file)),
    });
    const dialog = page.getByRole('dialog', { name: 'Import strings in Français' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText('Importing changes 2 strings, as one save.')).toBeVisible();
    await expect(dialog.getByText('The placeholder {pages} is missing.')).toBeVisible();
    await expect(dialog.getByText('1 name is not a string here, ignored')).toBeVisible();
    await expect(dialog.getByText('nope', { exact: true })).toBeVisible();
    await expectAccessible(page, 'the import preview');

    await dialog.getByRole('button', { name: 'Import 2 strings' }).click();
    await expect(toasts(page).getByText('2 strings imported.')).toBeVisible();
    await expect(cell(page, 'Newer', 'Français')).toHaveValue('Plus récents');
    await expect(cell(page, 'Page number', 'Français')).toHaveValue('Page {page}');
});

test('the screen with unsaved changes and warnings is accessible', async ({ page }) => {
    await page.goto('/admin/strings?locale=fr');
    await settle(page);
    await cell(page, 'Older', 'Français').fill('Plus anciens {count}');
    await expect(page.getByText('{count} is not in the source.')).toBeVisible();
    await expectAccessible(page, 'the string translation screen with an edited cell');
});
