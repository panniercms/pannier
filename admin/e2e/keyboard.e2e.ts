import { expect, settle, test } from './fixtures';

// The keyboard checks of docs/accessibility.md that a test can make: where
// focus goes after a navigation, the rich text toolbar's single Tab stop,
// and Escape closing dialogs. They run once, in the light project.

test('focus moves to the heading after a navigation from the rail and the list column', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    const rail = page.getByRole('navigation', { name: 'Main' });
    await rail.getByRole('link', { name: 'Activity', exact: true }).focus();
    await page.keyboard.press('Enter');
    const heading = page.locator('main h1');
    await expect(heading).toHaveText('Activity');
    await expect(heading).toBeFocused();
    await rail.getByRole('link', { name: 'Settings', exact: true }).focus();
    await page.keyboard.press('Enter');
    await expect(heading).toHaveText('Users');
    await expect(heading).toBeFocused();
    await page
        .getByRole('navigation', { name: 'Settings', exact: true })
        .getByRole('link', { name: 'Roles', exact: true })
        .focus();
    await page.keyboard.press('Enter');
    await expect(heading).toHaveText('Roles');
    await expect(heading).toBeFocused();
});

test('Settings is an area of the rail, its pages in the list column', async ({ page }) => {
    await page.goto('/admin/users');
    await settle(page);
    const rail = page.getByRole('navigation', { name: 'Main' });
    const settings = page.getByRole('navigation', { name: 'Settings', exact: true });
    for (const name of ['Users', 'Roles', 'Mail', 'System']) {
        await expect(settings.getByRole('link', { name, exact: true })).toBeVisible();
    }
    // Activity is everyone's, so it is an area of its own, outside Settings.
    await expect(settings.getByRole('link', { name: 'Activity', exact: true })).toHaveCount(0);
    await expect(rail.getByRole('link', { name: 'Activity', exact: true })).toBeVisible();

    // Enter on System opens it, focus goes to its heading, and the link is
    // the current page; the rail marks Settings as where you are.
    const system = settings.getByRole('link', { name: 'System', exact: true });
    await system.focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('main h1')).toHaveText('System');
    await expect(page.locator('main h1')).toBeFocused();
    await expect(system).toHaveAttribute('aria-current', 'page');
    await expect(rail.getByRole('link', { name: 'Settings', exact: true })).toHaveAttribute('aria-current', 'true');
});

test('the palette offers the settings pages', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    await page.keyboard.press('ControlOrMeta+k');
    const input = page.getByRole('combobox', { name: 'Search records, collections and commands' });
    await expect(input).toBeFocused();
    await input.fill('settings');
    for (const name of ['Users', 'Roles', 'System']) {
        await expect(page.getByRole('option', { name: new RegExp(name) }).first()).toBeVisible();
    }
    await input.fill('System');
    await page.keyboard.press('Enter');
    await expect(page.locator('main h1')).toHaveText('System');
});

test('focus moves to the heading after a navigation from the palette', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    await page.keyboard.press('ControlOrMeta+k');
    const input = page.getByRole('combobox', { name: 'Search records, collections and commands' });
    await expect(input).toBeFocused();
    await input.fill('Roles');
    await expect(page.getByRole('option', { name: /Roles/ }).first()).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(page.locator('main h1')).toHaveText('Roles');
    await expect(page.locator('main h1')).toBeFocused();
});

test('the rich text toolbar is one Tab stop, with the arrow keys inside', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    const toolbar = page.getByRole('toolbar').first();
    await expect(toolbar).toBeVisible();
    await settle(page);

    // Shift+Tab from the text lands on one button of the toolbar.
    await page.getByRole('textbox', { name: /body/i }).or(page.locator('[contenteditable="true"]')).first().focus();
    await page.keyboard.press('Shift+Tab');
    const first = await page.evaluate(() => document.activeElement?.closest('[role="toolbar"]') !== null);
    expect(first, 'Shift+Tab from the text reaches the toolbar').toBe(true);
    const stops = await toolbar
        .locator('button:not([disabled])')
        .evaluateAll((buttons) => buttons.filter((b) => (b as HTMLElement).tabIndex >= 0).length);
    expect(stops, 'buttons in the Tab order').toBe(1);

    // The right arrow moves to another button inside it.
    const before = await page.evaluate(() => document.activeElement?.getAttribute('aria-label'));
    await page.keyboard.press('ArrowRight');
    const after = await page.evaluate(() => ({
        label: document.activeElement?.getAttribute('aria-label'),
        inside: document.activeElement?.closest('[role="toolbar"]') !== null,
    }));
    expect(after.inside).toBe(true);
    expect(after.label).not.toBe(before);

    // Tab leaves the toolbar in one step.
    await page.keyboard.press('Tab');
    const left = await page.evaluate(() => document.activeElement?.closest('[role="toolbar"]') === null);
    expect(left, 'Tab leaves the toolbar').toBe(true);
});

test('Escape closes the palette and gives focus back', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    const link = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Activity', exact: true });
    await link.focus();
    await page.keyboard.press('ControlOrMeta+k');
    const input = page.getByRole('combobox', { name: 'Search records, collections and commands' });
    await expect(input).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(input).toBeHidden();
    await expect(link).toBeFocused();
});

test('Escape closes a dialog and gives focus back', async ({ page }) => {
    await page.goto('/admin/media');
    await page
        .getByRole('link', { name: /harbour\.png/ })
        .first()
        .click();
    await settle(page);
    const open = page.getByRole('button', { name: 'Delete file', exact: true });
    await open.focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'Delete harbour.png?' });
    await expect(dialog).toBeVisible();
    await expect(dialog.locator(':focus')).toHaveCount(1);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(open).toBeFocused();
});

// The fixes of the manual audit (docs/accessibility.md, "Manual audit,
// 2026-12-09"): where focus goes when the control that had it goes, what
// is read out, and names that hold what is shown.

test('choosing a menu item gives focus back to the menu button', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await settle(page);
    const more = page.getByRole('button', { name: 'More publishing actions' });
    await more.focus();
    // The down arrow opens a menu button's menu on its first item.
    await page.keyboard.press('ArrowDown');
    const menu = page.getByRole('menu');
    await expect(menu.getByRole('menuitem').first()).toBeFocused();
    await page.keyboard.press('End');
    await expect(menu.getByRole('menuitem').last()).toBeFocused();
    await page.keyboard.press('Home');
    await expect(menu.getByRole('menuitem', { name: 'Schedule…' })).toBeFocused();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'Schedule' });
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(more).toBeFocused();
});

test('a popover closes when Tab leaves it', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    const columns = page.getByRole('button', { name: 'Columns', exact: true });
    await columns.click();
    const panel = page.getByRole('dialog', { name: 'Columns' });
    await panel.getByRole('button', { name: 'Reset to the default columns' }).focus();
    await page.keyboard.press('Tab');
    await expect(panel).toBeHidden();
    await expect(columns).toHaveAttribute('aria-expanded', 'false');
});

test('moving a column keeps focus on it and says where it went', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    await page.getByRole('button', { name: 'Columns', exact: true }).click();
    const panel = page.getByRole('dialog', { name: 'Columns' });
    // The second column moves to the first place, where its "left" button
    // turns disabled: focus goes to its "right" button, not to the page.
    const second = panel.locator('li').nth(1);
    const label = (await second.locator('label').innerText()).trim();
    await panel.getByRole('button', { name: `Move ${label} left` }).focus();
    await page.keyboard.press('Enter');
    await expect(panel.getByRole('button', { name: `Move ${label} right` })).toBeFocused();
    await expect(
        page.locator('[aria-live="polite"]').filter({ hasText: `${label} column moved to position 1` }),
    ).toHaveCount(1);
});

test('a search says how many records match', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    const search = page.getByRole('searchbox', { name: 'Search articles' });
    await search.fill('Analytical');
    await expect(page.locator('[aria-live="polite"]').filter({ hasText: /^1 result$/ })).toHaveCount(1);
    await expect(search).toBeFocused();
});

test('clearing the selection puts focus on the select-all checkbox', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    await page
        .getByRole('checkbox', { name: /^Select / })
        .nth(1)
        .check();
    const clear = page.getByRole('button', { name: 'Clear selection' });
    await clear.focus();
    await page.keyboard.press('Enter');
    await expect(clear).toBeHidden();
    await expect(page.getByRole('checkbox', { name: 'Select every record on this page' })).toBeFocused();
});

test('relation pickers are named by their value and their visible text', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await settle(page);
    // A single relation reads its label and the chosen document.
    await expect(page.getByRole('button', { name: /^Author.*Ada Lovelace$/ })).toBeVisible();
    // A list of relations is added to with a button whose name is its text.
    await expect(page.getByRole('button', { name: 'Add tags', exact: true })).toBeVisible();
    // Removing a document keeps focus in the list and says so.
    const remove = page
        .getByRole('button', { name: /^Remove / })
        .filter({ hasText: '' })
        .last();
    const name = await remove.getAttribute('aria-label');
    await remove.focus();
    await page.keyboard.press('Enter');
    await expect(
        page.locator('[aria-live="polite"]').filter({ hasText: `Removed ${name?.replace(/^Remove /, '')}.` }),
    ).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'Add tags', exact: true })).toBeFocused();
});
