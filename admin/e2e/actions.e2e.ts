import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Record actions (ADR 0050, phase 2). The reference app declares two on
// its reservations (app/content/bookings.go): Confirm, the main button
// while a reservation is held and also for a selection, and Cancel
// reservation…, destructive, asked first with an optional reason. They are
// drawn with the admin's own patterns: the split button where Publish sits,
// its menu, the table's row menu and selection bar, and the dialog.

// newReservation makes a room of its own and a held reservation in it, and
// returns the reservation's address, reference and the room's name.
async function newReservation(page: Page, guest = 'Ada Lovelace') {
    const room = `Room ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/rooms/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Name/ }).fill(room);
    await page.getByRole('spinbutton', { name: /^Sleeps/ }).fill('2');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/rooms\/[0-9a-f-]{36}/);
    const roomID = new URL(page.url()).pathname.split('/').pop() ?? '';

    await page.goto(`/admin/collections/reservations/new?prefill[room]=${roomID}`);
    await settle(page);
    await page.getByLabel(/^Check in/).fill('2026-09-01');
    await page.getByLabel(/^Check out/).fill('2026-09-03');
    await page.getByRole('spinbutton', { name: /^Guests/ }).fill('2');
    await page.getByRole('textbox', { name: /^Guest name/ }).fill(guest);
    await page.getByRole('textbox', { name: /^Guest email/ }).fill('guest@example.com');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    const reference = (await page.getByRole('heading', { level: 1 }).textContent())?.trim() ?? '';
    return { url: new URL(page.url()).pathname, reference, room };
}

test('the main action takes the button where Publish sits, the rest are in its menu', async ({ page }) => {
    const r = await newReservation(page);

    const confirm = page.getByRole('button', { name: 'Confirm', exact: true });
    const more = page.getByRole('button', { name: 'Other actions' });
    await expect(confirm).toBeVisible();
    await expect(more).toBeVisible();
    // Save stays where it is, and gives the main button's place up.
    await expect(page.getByRole('button', { name: /^Save/ })).toBeVisible();

    // An unsaved change waits for a save.
    await page.getByRole('textbox', { name: /^Guest name/ }).fill('Ada King');
    await expect(confirm).toBeDisabled();
    await expect(confirm).toHaveAttribute('title', 'Save first');
    await page.getByRole('button', { name: 'Discard' }).click();
    await expect(confirm).toBeEnabled();

    // The menu, opened from the keyboard as every menu is: the destructive
    // action last, in the danger colour.
    await more.focus();
    await page.keyboard.press('ArrowDown');
    const menu = page.getByRole('menu', { name: 'Actions' });
    await expect(menu).toBeVisible();
    const cancel = menu.getByRole('menuitem', { name: 'Cancel reservation…' });
    await expect(cancel).toBeFocused();
    await expect(cancel).toHaveClass(/text-danger/);
    await expectAccessible(page, "a reservation's actions menu");
    await page.keyboard.press('Escape');
    await expect(more).toBeFocused();

    // Confirm runs at once and says so; the reservation is confirmed, so
    // Confirm no longer applies and the menu's button takes its place.
    await confirm.click();
    await expect(toasts(page).getByText('Reservation confirmed')).toBeVisible();
    await expect(page.getByRole('group', { name: 'Status' }).getByRole('radio', { name: 'Confirmed' })).toBeChecked();
    await expect(page.getByRole('button', { name: 'Confirm', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Actions', exact: true })).toBeVisible();
    expect(r.reference).toMatch(/^RS-/);
});

test('an action that asks first opens a dialog with its confirmation and form', async ({ page }) => {
    const r = await newReservation(page, 'Grace Hopper');
    await page.getByRole('button', { name: 'Other actions' }).click();
    await page.getByRole('menuitem', { name: 'Cancel reservation…' }).click();

    const dialog = page.getByRole('dialog', { name: 'Cancel reservation' });
    await expect(dialog).toBeVisible();
    // The confirmation names the record, its guest and its room.
    await expect(
        dialog.getByText(
            `Cancel ${r.reference} for Grace Hopper in ${r.room}? The room is free again for those nights.`,
        ),
    ).toBeVisible();
    const reason = dialog.getByRole('textbox', { name: /^Reason/ });
    await expect(reason).toBeVisible();
    await expectAccessible(page, "an action's dialog with its form");

    // Escape cancels; nothing ran.
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(page.getByRole('group', { name: 'Status' }).getByRole('radio', { name: 'Held' })).toBeChecked();

    // A refusal by the form's own rule shows under its field, in the
    // dialog, with focus on it.
    await page.getByRole('button', { name: 'Other actions' }).click();
    await page.getByRole('menuitem', { name: 'Cancel reservation…' }).click();
    await dialog.getByRole('button', { name: 'Cancel reservation', exact: true }).click();
    await expect(dialog.getByText('The reason field is required.')).toBeVisible();
    await expect(reason).toHaveAttribute('aria-invalid', 'true');
    await expect(reason).toBeFocused();
    await expectAccessible(page, "an action's dialog with an error");

    // With a reason that fits, it runs from the keyboard.
    await reason.fill('The guest phoned.');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button', { name: 'Cancel reservation', exact: true })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText('Reservation cancelled')).toBeVisible();
    await expect(page.getByRole('group', { name: 'Status' }).getByRole('radio', { name: 'Cancelled' })).toBeChecked();
    // Nothing applies to a cancelled reservation.
    await expect(page.getByRole('button', { name: 'Actions', exact: true })).toHaveCount(0);
});

test("the table's row menu holds the actions that apply to the row, and a refusal is said", async ({
    browser,
    page,
}) => {
    const r = await newReservation(page);
    await page.goto(`/admin/collections/reservations?search=${r.reference}`);
    await settle(page);
    const rowMenu = page.getByRole('button', { name: `Actions for ${r.reference}` });
    await rowMenu.click();
    const menu = page.getByRole('menu', { name: `Actions for ${r.reference}` });
    await expect(menu.getByRole('menuitem', { name: 'Confirm' })).toBeVisible();
    await expect(menu.getByRole('menuitem', { name: 'Cancel reservation…' })).toBeVisible();
    await expectAccessible(page, "a reservation's row menu");
    await page.keyboard.press('Escape');

    // Confirmed in another tab meanwhile: Confirm no longer applies, and
    // the refusal is said as the admin says refusals.
    const other = await browser.newPage();
    await other.goto(r.url);
    await settle(other);
    await other.getByRole('button', { name: 'Confirm', exact: true }).click();
    await expect(toasts(other).getByText('Reservation confirmed')).toBeVisible();
    await other.close();

    await rowMenu.click();
    await menu.getByRole('menuitem', { name: 'Confirm' }).click();
    await expect(toasts(page).getByText(`Confirm does not apply to ${r.reference} as it is now.`)).toBeVisible();
});

test('an action that takes a selection is in the selection bar', async ({ page }) => {
    const a = await newReservation(page, 'Alan Turing');
    const b = await newReservation(page, 'Alan Kay');
    await page.goto('/admin/collections/reservations?search=RS-');
    await settle(page);
    await page.getByRole('checkbox', { name: `Select ${a.reference}` }).check();
    await page.getByRole('checkbox', { name: `Select ${b.reference}` }).check();
    const bar = page.getByRole('toolbar', { name: 'Actions on the selected records' });
    const confirm = bar.getByRole('button', { name: 'Confirm', exact: true });
    await expect(confirm).toBeVisible();
    // Cancel asks first and is not for a selection.
    await expect(bar.getByRole('button', { name: /Cancel reservation/ })).toHaveCount(0);
    await expectAccessible(page, 'the selection bar with an action');
    await confirm.click();
    await expect(toasts(page).getByText('Confirm: 2 done')).toBeVisible();
    await expect(page.getByRole('row', { name: new RegExp(a.reference) })).toContainText('Confirmed');
});

test('roles give or take each action away, without code', async ({ page }) => {
    // A role of its own: a copy of Editor, which may run no action yet
    // (every collection does not cover actions).
    await page.goto('/admin/roles/editor');
    await settle(page);
    await page.getByRole('button', { name: 'Duplicate' }).click();
    await page.waitForURL(/\/admin\/roles\/editor-copy(-\d+)?$/);
    await settle(page);

    await expect(page.getByRole('columnheader', { name: 'Actions' })).toBeVisible();
    const every = page.getByRole('checkbox', { name: 'Run Every action', exact: true });
    const confirm = page.getByRole('checkbox', { name: 'Run Confirm (Reservations)', exact: true });
    const cancel = page.getByRole('checkbox', { name: 'Run Cancel reservation… (Reservations)', exact: true });
    await expect(every).not.toBeChecked();
    await confirm.check();
    await expect(cancel).not.toBeChecked();
    await expectAccessible(page, "a role's actions");
    await page.getByRole('button', { name: /^Save/ }).click();
    await expect(toasts(page).getByText('Saved. The change applies at once.')).toBeVisible();
    await page.reload();
    await settle(page);
    await expect(confirm).toBeChecked();
    await expect(cancel).not.toBeChecked();

    // Every action covers each one.
    await every.check();
    await expect(cancel).toBeChecked();
    await expect(cancel).toBeDisabled();
});
