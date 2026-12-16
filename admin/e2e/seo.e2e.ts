import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// The Search engines card, phase 4 (ADR 0033): the search-result and
// shared-link previews as tabs, the server's checks with a button to each
// field, and "Use suggestion" under an empty field. Nothing is saved, so
// the seeded article stays as it is for the other tests.

async function openSearchEngines(page: Page) {
    await page.goto('/admin/collections/articles');
    const href = await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().getAttribute('href');
    await page.goto(`${href}#search-engines`);
    await settle(page);
    const panel = page.getByRole('tabpanel', { name: 'Search engines' });
    await expect(panel).toBeVisible();
    // The first answer from the server.
    await expect(panel.getByRole('heading', { name: /suggestions?$/ })).toBeVisible();
    return panel;
}

test('the previews are tabs: arrows switch to the shared link', async ({ page }) => {
    const panel = await openSearchEngines(page);
    const previews = panel.getByRole('tablist', { name: 'Previews' });
    const tab = (name: string) => previews.getByRole('tab', { name, exact: true });
    await expect(tab('Search result')).toHaveAttribute('aria-selected', 'true');

    await tab('Search result').focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab('Shared link')).toBeFocused();
    await expect(tab('Shared link')).toHaveAttribute('aria-selected', 'true');
    const shared = panel.getByRole('tabpanel', { name: 'Shared link' });
    await expect(shared).toBeVisible();
    await expect(shared.getByText('Notes on the Analytical Engine', { exact: true })).toBeVisible();
    // The width switch is for the search result only.
    await expect(panel.getByRole('group', { name: 'Preview width' })).toBeHidden();
    await expectAccessible(page, 'the shared-link preview');

    await page.keyboard.press('ArrowLeft');
    await expect(tab('Search result')).toHaveAttribute('aria-selected', 'true');
    await expect(panel.getByRole('tabpanel', { name: 'Search result' })).toBeVisible();
});

test('"Use suggestion" fills an empty field from its fallback, and Undo empties it', async ({ page }) => {
    const panel = await openSearchEngines(page);
    const title = panel.getByRole('textbox', { name: 'Search title' });
    await expect(title).toHaveValue('');
    // The fallback is shown under the empty field.
    await expect(panel.getByText('From Title:')).toBeVisible();
    const use = panel.getByRole('button', { name: 'Use suggestion for Search title' });
    await use.focus();
    await page.keyboard.press('Enter');
    await expect(title).toHaveValue(/^Notes on the Analytical Engine/);
    // The cursor goes to the field, and the note goes once it has a value.
    await expect(title).toBeFocused();
    await expect(use).toHaveCount(0);
    const toast = toasts(page);
    await expect(toast.getByText('The suggestion is in Search title.', { exact: false })).toBeVisible();
    await expectAccessible(page, 'the Search engines card after Use suggestion');
    await toast.getByRole('button', { name: 'Undo' }).click();
    await expect(title).toHaveValue('');
});

test('a check says what to do and goes to its field', async ({ page }) => {
    const panel = await openSearchEngines(page);
    // A canonical URL elsewhere is a note, from the server.
    await panel.getByRole('button', { name: 'Add Canonical URL' }).click();
    const canonical = panel.getByRole('textbox', { name: 'Canonical URL' });
    await canonical.fill('https://elsewhere.example/notes');
    const checks = panel.getByRole('region', { name: /suggestions?$/ });
    const note = checks.getByText(
        'Search engines are asked to show https://elsewhere.example/notes instead of this page.',
    );
    await expect(note).toBeVisible();
    await expectAccessible(page, 'the Search engines card with a check');

    // Its button is reached with Tab and puts the cursor in the field.
    const go = checks.getByRole('button', { name: 'Go to Canonical URL' });
    await go.focus();
    await page.keyboard.press('Enter');
    await expect(canonical).toBeFocused();

    // Emptying the field again takes the check away.
    await canonical.fill('');
    await expect(note).toHaveCount(0);
});
