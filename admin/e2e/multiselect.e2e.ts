import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Multi-selects (ADR 0041, phase 3). The reference app's articles have an
// Audience of four options (checkboxes), which shows "Before you start"
// while it holds beginners; its authors an Expertise of ten options, at
// most five (a combobox with chips). axe.e2e.ts checks both in the dark
// theme and 320 px wide.

async function openArticle(page: Page) {
    await page.goto('/admin/collections/articles');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await settle(page);
}

async function openAuthor(page: Page, name: string) {
    await page.goto('/admin/collections/authors');
    await page.getByRole('link', { name, exact: true }).first().click();
    await settle(page);
}

test('few options are checkboxes, in a group named by the field, and can control a rule', async ({ page }) => {
    await openArticle(page);
    const group = page.getByRole('group', { name: /^Audience/ });
    await expect(group).toBeVisible();
    const boxes = group.getByRole('checkbox');
    await expect(boxes).toHaveCount(4);
    // In the options' order, with the saved ones ticked.
    await expect(boxes.nth(0)).toHaveAccessibleName('Beginners');
    await expect(group.getByRole('checkbox', { name: 'Developers' })).toBeChecked();
    await expect(group.getByRole('checkbox', { name: 'Editors' })).toBeChecked();
    await expect(group.getByRole('checkbox', { name: 'Beginners' })).not.toBeChecked();

    // The rule's field appears while beginners is ticked. Keyboard only:
    // Space ticks the focused box.
    const note = page.getByRole('textbox', { name: /^Before you start/ });
    await expect(note).toHaveCount(0);
    await group.getByRole('checkbox', { name: 'Beginners' }).focus();
    await page.keyboard.press('Space');
    await expect(group.getByRole('checkbox', { name: 'Beginners' })).toBeChecked();
    await expect(note).toBeVisible();
    await page.keyboard.press('Space');
    await expect(note).toHaveCount(0);
});

test('many options are a combobox: arrows, Enter, Escape, Backspace and chips', async ({ page }) => {
    await openAuthor(page, 'Ada Lovelace');
    const box = page.getByRole('combobox', { name: /^Expertise/ });
    const chosen = page.getByRole('list', { name: 'Chosen Expertise' });
    // The saved ones, in the options' order.
    await expect(chosen.getByRole('listitem')).toHaveText(['Databases', 'Writing']);
    await expect(box).toHaveAttribute('aria-expanded', 'false');
    await expect(box).toHaveAccessibleDescription(/Choose up to 5\./);

    // ↓ opens the list on the first option.
    await box.focus();
    await page.keyboard.press('ArrowDown');
    await expect(box).toHaveAttribute('aria-expanded', 'true');
    const list = page.getByRole('listbox', { name: /^Expertise/ });
    await expect(list).toHaveAttribute('aria-multiselectable', 'true');
    await expect(list.getByRole('option')).toHaveCount(10);
    const active = async () => page.locator(`#${await box.getAttribute('aria-activedescendant')}`);
    await expect(await active()).toHaveText('Go');
    await expect(list.getByRole('option', { name: 'Databases' })).toHaveAttribute('aria-selected', 'true');

    // Enter chooses the active option and keeps the list open.
    await page.keyboard.press('Enter');
    await expect(list.getByRole('option', { name: 'Go' })).toHaveAttribute('aria-selected', 'true');
    await expect(box).toHaveAttribute('aria-expanded', 'true');
    await expect(chosen.getByRole('listitem')).toHaveText(['Go', 'Databases', 'Writing']);

    // Typing filters; Enter chooses the match.
    await page.keyboard.type('secu');
    await expect(list.getByRole('option')).toHaveText(['Security']);
    await page.keyboard.press('Enter');
    await expect(chosen.getByRole('listitem')).toHaveText(['Go', 'Databases', 'Security', 'Writing']);

    // Escape closes the list, then clears what was typed.
    await page.keyboard.press('Escape');
    await expect(box).toHaveAttribute('aria-expanded', 'false');
    await expect(box).toHaveValue('secu');
    await page.keyboard.press('Escape');
    await expect(box).toHaveValue('');

    // At most five: once five are chosen, the others are unavailable.
    await page.keyboard.press('ArrowDown');
    await page.keyboard.type('video');
    await page.keyboard.press('Enter');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await expect(chosen.getByRole('listitem')).toHaveCount(5);
    await page.keyboard.press('ArrowDown');
    await expect(list.getByRole('option', { name: 'design' })).toHaveAttribute('aria-disabled', 'true');
    await page.keyboard.type('design');
    await page.keyboard.press('Enter');
    await expect(chosen.getByRole('listitem')).toHaveCount(5);
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');

    // Backspace in the empty input takes out the last chip.
    await page.keyboard.press('Backspace');
    await expect(chosen.getByRole('listitem')).toHaveText(['Go', 'Databases', 'Security', 'Writing']);

    // A chip's button takes it out, and focus moves to the next chip's.
    await chosen.getByRole('button', { name: 'Remove databases' }).click();
    await expect(chosen.getByRole('listitem')).toHaveText(['Go', 'Security', 'Writing']);
    await expect(chosen.getByRole('button', { name: 'Remove security' })).toBeFocused();
    await expectAccessible(page, 'an author with the expertise combobox');

    // Saved, the values come back in the options' order.
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await settle(page);
    await page.reload();
    await settle(page);
    await expect(chosen.getByRole('listitem')).toHaveText(['Go', 'Security', 'Writing']);
});

test('the table shows chips and filters by any of the options', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    await page.getByRole('button', { name: 'Add filter' }).click();
    await page.getByRole('button', { name: 'Audience', exact: true }).click();
    await expect(page.getByRole('radio', { name: 'has any of' })).toHaveAttribute('aria-checked', 'true');
    await page.getByRole('checkbox', { name: 'Beginners' }).check();
    await page.getByRole('button', { name: 'Apply' }).click();
    await settle(page);
    await expect(page).toHaveURL(/filter%5Baudience%5D%5Bany%5D=beginners|filter\[audience\]\[any\]=beginners/);
    await expect(page.getByRole('button', { name: 'Audience has any of beginners' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'A short history of the compiler' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Notes on the Analytical Engine' })).toHaveCount(0);
});
