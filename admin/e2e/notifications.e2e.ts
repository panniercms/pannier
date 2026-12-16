import { account, bell, expect, settle, test } from './fixtures';

// The bell in the rail, the account menu's Notifications item, its panel
// and the live region (ADR 0042; the bell went into the account menu at the
// owner's request of 2026-12-11, and came back to the rail, as in the phone's
// header, after the UX review of 2026-12-15; the menu keeps its item).
// global-setup.ts deactivates and reactivates Nora, so the admin has two
// unread items. Nothing here marks an item read: the tests share one admin.

test('the rail’s bell says how many are unread, and the account menu still has Notifications', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    await expect(bell(page)).toHaveAccessibleName(/^Notifications, \d+ unread$/);
    // The bell carries the count, so the avatar in the rail has no dot.
    const avatar = account(page);
    await expect(avatar).toHaveAccessibleName('Account: E2E Admin');
    await expect(avatar.getByTestId('unread-dot')).toHaveCount(0);
    await avatar.click();
    // Notifications comes first in the menu, with its count.
    const item = page.getByRole('menuitem').first();
    await expect(item).toHaveAccessibleName(/^Notifications \d+ unread$/);
    await expect(item).toBeFocused();
    await page.keyboard.press('Escape');
    // The bell opens the same panel beside the rail.
    await bell(page).click();
    const panel = page.getByRole('dialog', { name: 'Notifications' });
    await expect(panel.getByRole('link', { name: /Nora/ }).first()).toBeVisible();
    const rail = await page.locator('aside').first().boundingBox();
    expect((await panel.boundingBox())!.x).toBeGreaterThanOrEqual(rail!.x + rail!.width);
    await page.keyboard.press('Escape');
    await expect(panel).toBeHidden();
});

test('the menu item opens the panel beside the rail, focus goes in, and Escape gives it back to the avatar', async ({
    page,
}) => {
    await page.goto('/admin/');
    await settle(page);
    const avatar = account(page);
    await avatar.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('menuitem', { name: /^Notifications/ })).toBeFocused();
    await page.keyboard.press('Enter');
    const panel = page.getByRole('dialog', { name: 'Notifications' });
    await expect(panel).toBeVisible();
    await expect(page.getByRole('menu')).toBeHidden();
    // Beside the rail, towards the page.
    const rail = await page.locator('aside').first().boundingBox();
    const box = await panel.boundingBox();
    expect(box!.x).toBeGreaterThanOrEqual(rail!.x + rail!.width);
    await expect(panel.getByRole('heading', { name: 'Notifications' })).toBeFocused();
    await expect(panel.getByRole('link', { name: /Nora/ }).first()).toBeVisible();
    // The newest item, whichever: other tests may add one (an accepted
    // invitation) while this one runs.
    const first = panel.getByRole('link').first();
    // Tab moves on in reading order: Mark all read, then the items.
    await page.keyboard.press('Tab');
    await expect(panel.getByRole('button', { name: 'Mark all read' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(first).toBeFocused();
    await expect(first).toHaveAccessibleName(/^Unread /);
    await page.keyboard.press('Escape');
    await expect(panel).toBeHidden();
    await expect(avatar).toBeFocused();
    // Opening the panel marked nothing read.
    await expect(bell(page)).toHaveAccessibleName(/^Notifications, \d+ unread$/);
});

test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('the drawer’s account opens the same panel, with the dot', async ({ page }) => {
        await page.goto('/admin/');
        await settle(page);
        await page.getByRole('button', { name: 'Open menu' }).click();
        const drawer = page.getByRole('dialog', { name: 'Main' });
        const avatar = drawer.getByRole('button', { name: /^Account: E2E Admin, \d+ unread/ });
        await expect(avatar.getByTestId('unread-dot')).toBeVisible();
        await avatar.click();
        await page.getByRole('menuitem', { name: /^Notifications \d+ unread$/ }).click();
        const panel = drawer.getByRole('dialog', { name: 'Notifications' });
        await expect(panel.getByRole('heading', { name: 'Notifications' })).toBeFocused();
        await expect(panel.getByRole('link', { name: /Nora/ }).first()).toBeVisible();
        await page.keyboard.press('Escape');
        await expect(panel).toBeHidden();
        await expect(drawer).toBeVisible();
        await expect(avatar).toBeFocused();
    });
});

test('the live region speaks when a poll finds more, and only then', async ({ page }) => {
    let unread = 2;
    await page.route('**/admin/notifications/summary', (route) =>
        route.fulfill({ json: { unread, latest: new Date().toISOString() } }),
    );
    await page.clock.install();
    await page.goto('/admin/');
    await settle(page);
    const live = page.getByTestId('shell-live');
    await expect(live).toHaveAttribute('aria-live', 'polite');
    const start = Number(((await bell(page).getAttribute('aria-label')) ?? '').match(/(\d+) unread/)?.[1] ?? 0);

    // The same count: nothing to say.
    unread = start;
    await page.clock.runFor(61_000);
    await expect(live).toHaveText('');

    // Two more: said once.
    unread = start + 2;
    await page.clock.runFor(61_000);
    await expect(live).toHaveText('2 new notifications');
    await expect(bell(page)).toHaveAccessibleName(`Notifications, ${start + 2} unread`);

    // A count that falls says nothing new.
    unread = start;
    await page.clock.runFor(61_000);
    await expect(bell(page)).toHaveAccessibleName(start > 0 ? `Notifications, ${start} unread` : 'Notifications');
    await expect(live).toHaveText('2 new notifications');
});

test('the Notifications page lists the items under Unread and All', async ({ page }) => {
    await page.goto('/admin/notifications?filter=all');
    await expect(page.getByRole('heading', { level: 1, name: 'Notifications' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'All', exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('link', { name: /deactivated Nora/ })).toBeVisible();
    await expect(page.getByRole('link', { name: /reactivated Nora/ })).toBeVisible();
});
