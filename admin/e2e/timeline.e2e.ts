import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';
import { newReservation, newRoom, timeline } from './reservations';

// The timeline view (ADR 0050, phase 3). The reference app's reservations
// (app/content/bookings.go) have one, by room, coloured by status, beside
// the table, which stays their default view. A bar opens its record, moves
// by dragging, with Alt and the arrow keys, or with the Move to… form, and
// a move NoOverlap refuses says why. On a phone it is the day's agenda.

const bar = (page: Page, guest: string) => page.locator('[data-bar]').filter({ hasText: `${guest} · 2` });

test('the switch, the grid, bars in their tones, and opening one', async ({ page }) => {
    const room = await newRoom(page);
    const reference = await newReservation(page, room.id, 'Ada Lovelace', '2031-03-04', '2031-03-07');

    // The table is the default; the switch sits where a tree's does and
    // puts the view in the address.
    await page.goto('/admin/collections/reservations');
    const views = page.getByRole('group', { name: 'View' });
    await expect(views.getByRole('button', { name: 'Table' })).toHaveAttribute('aria-pressed', 'true');
    await views.getByRole('button', { name: 'Timeline' }).click();
    await page.waitForURL(/view=timeline/);
    await expect(views.getByRole('button', { name: 'Timeline' })).toHaveAttribute('aria-pressed', 'true');
    // The keys are for screen readers only (sr-only) until a bar has focus.
    const keys = page.locator('#timeline-hint');
    await expect(keys).toHaveText(/Arrow keys go from bar to bar/);
    await expect(keys).toHaveCSS('position', 'absolute');

    await timeline(page, room.id, '2031-03-03');
    await expect(page.getByRole('heading', { name: 'March 3 – 16, 2031' })).toBeVisible();
    // The lane: the room, and its note from the room's record.
    await expect(page.getByRole('group', { name: `${room.name} Sleeps 2` })).toBeVisible();
    const ada = bar(page, 'Ada Lovelace');
    await expect(ada).toContainText(reference);
    await ada.focus();
    await expect(keys).toHaveCSS('position', 'static');
    // Held, in the held tone; the legend says so.
    await expect(ada).toHaveClass(/bg-warning-soft/);
    await expect(ada).toHaveAccessibleName(new RegExp(`Ada Lovelace · 2.*${reference}.*${room.name}.*Mar 4 – 7.*Held`));
    await expect(page.getByRole('list', { name: 'Status' }).getByText('Held')).toBeVisible();
    await expect(page.getByText('1 reservation in these two weeks')).toBeVisible();
    // It covers the nights, from the 4th up to the 7th: columns 2 to 4.
    await expect(ada).toHaveCSS('grid-column-start', '2');
    await expect(ada).toHaveCSS('grid-column-end', '5');
    await expectAccessible(page, 'a timeline');

    // Opening a bar opens the record in the usual editor.
    await ada.click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(reference);
    await expect(page.getByLabel(/^Check in/)).toHaveValue('2031-03-04');
});

test('a bar moves with Alt and the arrow keys, and a refused move says why', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Grace Hopper', '2031-04-08', '2031-04-10');
    const second = await newReservation(page, room.id, 'Alan Turing', '2031-04-11', '2031-04-13');
    await timeline(page, room.id, '2031-04-07');

    // The bars are one Tab stop; the arrows go from one to the next.
    const grace = bar(page, 'Grace Hopper');
    const alan = bar(page, 'Alan Turing');
    await grace.focus();
    await page.keyboard.press('ArrowRight');
    await expect(alan).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(grace).toBeFocused();

    // Alt+→ moves Grace a day later, said aloud, and saved.
    await page.keyboard.press('Alt+ArrowRight');
    await expect(page.getByText(/^Moved RS-\d{4}-\d{4} to .*, Apr 9 – 11\.$/)).toBeAttached();
    await settle(page);
    await expect(grace).toHaveCSS('grid-column-start', '3');
    await expect(grace).toBeFocused();

    // Alt+← moves Alan on to Grace's last night: NoOverlap refuses it with
    // its own message, and the bar goes back.
    await alan.focus();
    await page.keyboard.press('Alt+ArrowLeft');
    await expect(toasts(page).getByText(/is already taken from 2031-04-09 to 2031-04-11 by RS-/)).toBeVisible();
    await expect(alan).toHaveCSS('grid-column-start', '5');
    await expect(alan).toContainText(second);

    // Move to… (M) is the same move as a form.
    await page.keyboard.press('m');
    const dialog = page.getByRole('dialog', { name: `Move ${second}` });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel(/^Check in/)).toHaveValue('2031-04-11');
    await dialog.getByLabel(/^Check in/).fill('2031-04-10');
    await dialog.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(dialog.getByText(/is already taken from 2031-04-09 to 2031-04-11/)).toBeVisible();
    await expect(dialog.getByLabel(/^Check in/)).toHaveAttribute('aria-invalid', 'true');
    await expectAccessible(page, 'the Move to… form with an error');
    await dialog.getByLabel(/^Check in/).fill('2031-04-12');
    await dialog.getByLabel(/^Check out/).fill('2031-04-14');
    await dialog.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(dialog).toBeHidden();
    await settle(page);
    await expect(alan).toHaveCSS('grid-column-start', '6');
    await expect(alan).toBeFocused();
});

test('a bar moves by dragging', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Mary Somerville', '2031-05-06', '2031-05-08');
    await timeline(page, room.id, '2031-05-05');
    const mary = bar(page, 'Mary Somerville');
    await expect(mary).toHaveCSS('grid-column-start', '2');
    const box = (await mary.boundingBox())!;
    const lane = (await page.locator('[data-lane-body]').first().boundingBox())!;
    const day = lane.width / 14;
    await page.mouse.move(box.x + 10, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 10 + day, box.y + box.height / 2, { steps: 5 });
    await page.mouse.move(box.x + 10 + day * 2, box.y + box.height / 2, { steps: 5 });
    await page.mouse.up();
    await expect(page.getByText(/^Moved RS-\d{4}-\d{4} to .*, May 8 – 10\.$/)).toBeAttached();
    await settle(page);
    await expect(mary).toHaveCSS('grid-column-start', '4');
    // A drag does not open the record.
    expect(page.url()).toContain('view=timeline');
});

test('on a phone the timeline is the day’s agenda', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Emmy Noether', '2031-06-02', '2031-06-04');
    await page.setViewportSize({ width: 390, height: 844 });
    await timeline(page, room.id, '2031-06-02');
    await expect(page.getByRole('heading', { name: 'Monday, June 2' })).toBeVisible();
    const arriving = page.getByRole('region', { name: 'Arriving' });
    await expect(arriving.getByRole('link', { name: /Emmy Noether · 2/ })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Free tonight' }).getByText('None')).toBeVisible();
    await expect(page.locator('[data-bar]').first()).toBeHidden();
    await expectAccessible(page, 'the timeline’s agenda on a phone');

    // The next day: staying, then leaving.
    await page.getByRole('button', { name: 'Next day' }).click();
    await expect(
        page.getByRole('region', { name: 'Staying' }).getByRole('link', { name: /Emmy Noether/ }),
    ).toBeVisible();
    await page.getByRole('button', { name: 'Next day' }).click();
    await expect(
        page.getByRole('region', { name: 'Leaving' }).getByRole('link', { name: /Emmy Noether/ }),
    ).toBeVisible();
    await expect(page.getByRole('region', { name: 'Free tonight' }).getByText(room.name)).toBeVisible();
});
