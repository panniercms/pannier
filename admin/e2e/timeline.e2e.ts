import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, signInAs, test, toasts } from './fixtures';
import { importedCalendar, newReservation, newRoom, timeline } from './reservations';

// The timeline view (ADR 0050, phase 3). The reference app's reservations
// (app/content/bookings.go) have one, by room, coloured by status, beside
// the table, which stays their default view. A bar opens its record, moves
// by dragging, with Alt and the arrow keys, or with the Move to… form, and
// a move NoOverlap refuses says why. Free days start a new reservation
// (ideas #41): chosen by a click, a drag or the keyboard, confirmed in a
// small prompt, opened in the ordinary New form. On a phone it is the
// day's agenda.

const bar = (page: Page, guest: string) => page.locator('[data-bar]').filter({ hasText: `${guest} · 2` });
// The grid cell a bar sits in, which has its columns.
const cell = (page: Page, guest: string) => page.locator('[data-bar-cell]').filter({ hasText: `${guest} · 2` });
// A free day of a lane, by its name: "Room x, Wednesday, July 9, free".
const day = (page: Page, room: string, name: string) =>
    page.getByRole('gridcell', { name: `${room}, ${name}, free`, exact: true });

// drag presses on one day of the (only) lane and lets go on another.
async function drag(page: Page, from: number, to: number) {
    const lane = (await page.locator('[data-lane-body]').first().boundingBox())!;
    const width = lane.width / 14;
    const y = lane.y + lane.height / 2;
    await page.mouse.move(lane.x + width * (from + 0.5), y);
    await page.mouse.down();
    await page.mouse.move(lane.x + width * (to + 0.5), y, { steps: 8 });
    await page.mouse.up();
}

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
    await expect(keys).toHaveText(
        /^Arrow keys go from day to day and bar to bar\. On a free day, Enter starts a reservation/,
    );
    await expect(keys).toHaveCSS('position', 'absolute');

    await timeline(page, room.id, '2031-03-03');
    await expect(page.getByRole('heading', { name: 'March 3 – 16, 2031' })).toBeVisible();
    // The lane: the room, and its note from the room's record.
    await expect(page.getByRole('rowheader', { name: `${room.name} Sleeps 2` })).toBeVisible();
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
    await expect(cell(page, 'Ada Lovelace')).toHaveCSS('grid-column-start', '2');
    await expect(cell(page, 'Ada Lovelace')).toHaveCSS('grid-column-end', '5');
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

    // The grid is one Tab stop; the arrows go from day to day, a bar
    // being one step, so the free day between the two is a stop.
    const grace = bar(page, 'Grace Hopper');
    const alan = bar(page, 'Alan Turing');
    await grace.focus();
    await page.keyboard.press('ArrowRight');
    await expect(day(page, room.name, 'Thursday, April 10')).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(alan).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('ArrowLeft');
    await expect(grace).toBeFocused();

    // Alt+→ moves Grace a day later, said aloud, and saved.
    await page.keyboard.press('Alt+ArrowRight');
    await expect(page.getByText(/^Moved RS-\d{4}-\d{4} to .*, Apr 9 – 11\.$/)).toBeAttached();
    await settle(page);
    await expect(cell(page, 'Grace Hopper')).toHaveCSS('grid-column-start', '3');
    await expect(grace).toBeFocused();

    // Alt+← moves Alan on to Grace's last night: NoOverlap refuses it with
    // its own message, its dates as the admin writes them, and the bar
    // goes back.
    await alan.focus();
    await page.keyboard.press('Alt+ArrowLeft');
    await expect(toasts(page).getByText(/is already taken from Apr 9, 2031 to Apr 11, 2031 by RS-/)).toBeVisible();
    await expect(cell(page, 'Alan Turing')).toHaveCSS('grid-column-start', '5');
    await expect(alan).toContainText(second);

    // Move to… (M) is the same move as a form.
    await page.keyboard.press('m');
    const dialog = page.getByRole('dialog', { name: `Move ${second}` });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel(/^Check in/)).toHaveValue('2031-04-11');
    await dialog.getByLabel(/^Check in/).fill('2031-04-10');
    await dialog.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(dialog.getByText(/is already taken from Apr 9, 2031 to Apr 11, 2031/)).toBeVisible();
    await expect(dialog.getByLabel(/^Check in/)).toHaveAttribute('aria-invalid', 'true');
    await expectAccessible(page, 'the Move to… form with an error');
    await dialog.getByLabel(/^Check in/).fill('2031-04-12');
    await dialog.getByLabel(/^Check out/).fill('2031-04-14');
    await dialog.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(dialog).toBeHidden();
    await settle(page);
    await expect(cell(page, 'Alan Turing')).toHaveCSS('grid-column-start', '6');
    await expect(alan).toBeFocused();
});

test('a bar moves by dragging', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Mary Somerville', '2031-05-06', '2031-05-08');
    await timeline(page, room.id, '2031-05-05');
    const mary = bar(page, 'Mary Somerville');
    await expect(cell(page, 'Mary Somerville')).toHaveCSS('grid-column-start', '2');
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
    await expect(cell(page, 'Mary Somerville')).toHaveCSS('grid-column-start', '4');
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
    const free = page.getByRole('region', { name: 'Free tonight' });
    await expect(free.getByText(room.name)).toBeVisible();

    // A free room starts a reservation for tonight.
    await free.getByRole('link', { name: `New reservation in ${room.name} from tonight` }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/new\?/);
    await settle(page);
    await expect(page.getByLabel(/^Check in/)).toHaveValue('2031-06-04');
    await expect(page.getByLabel(/^Check out/)).toHaveValue('2031-06-05');
    await expect(page.getByText('Filled in')).toHaveCount(3);
});

test('a click on a free day asks, and New opens the form filled in, with the way back', async ({ page }) => {
    const room = await newRoom(page);
    await timeline(page, room.id, '2031-07-07');

    // A click chooses the day and opens the prompt, with the focus on New.
    await day(page, room.name, 'Wednesday, July 9').click();
    const prompt = page.getByRole('dialog', { name: `New reservation in ${room.name}, July 9 – 10` });
    await expect(prompt).toBeVisible();
    await expect(prompt.getByRole('heading', { name: `${room.name} · Jul 9 – 10` })).toBeVisible();
    await expect(day(page, room.name, 'Wednesday, July 9')).toHaveAttribute('aria-selected', 'true');
    await expect(prompt.getByRole('link', { name: 'New reservation' })).toBeFocused();
    await expectAccessible(page, 'the timeline’s prompt');

    // Cancel drops the choice, and the focus goes back to the day.
    await prompt.getByRole('button', { name: 'Cancel' }).click();
    await expect(prompt).toBeHidden();
    await expect(day(page, room.name, 'Wednesday, July 9')).toBeFocused();
    await expect(day(page, room.name, 'Wednesday, July 9')).toHaveAttribute('aria-selected', 'false');

    await day(page, room.name, 'Wednesday, July 9').click();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/collections\/reservations\/new\?/);
    await settle(page);
    // The room and the dates are filled in and marked; the form starts at
    // the first required field still empty.
    await expect(page.getByLabel(/^Check in/)).toHaveValue('2031-07-09');
    await expect(page.getByLabel(/^Check out/)).toHaveValue('2031-07-10');
    await expect(page.locator('[data-field="room"]')).toContainText(room.name);
    await expect(page.getByText('Filled in')).toHaveCount(3);
    await expect(page.getByRole('spinbutton', { name: /^Guests/ })).toBeFocused();
    await expectAccessible(page, 'the New form filled in from the timeline');
    // Changing a field drops its mark.
    await page.getByLabel(/^Check out/).fill('2031-07-11');
    await expect(page.getByText('Filled in')).toHaveCount(2);
    // The way back keeps the timeline's two weeks.
    const back = page.getByRole('link', { name: 'Back to reservations' });
    await expect(back).toHaveAttribute('href', /view=timeline/);
    await expect(back).toHaveAttribute('href', /from=2031-07-07/);

    // Create takes the ordinary path to the new record's editor, whose way
    // back still returns to the same two weeks.
    await page.getByRole('spinbutton', { name: /^Guests/ }).fill('2');
    await page.getByRole('textbox', { name: /^Guest name/ }).fill('Ida Wells');
    await page.getByRole('textbox', { name: /^Guest email/ }).fill('guest@example.com');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    await page.getByRole('link', { name: 'Back to reservations' }).click();
    await page.waitForURL(/view=timeline.*from=2031-07-07|from=2031-07-07.*view=timeline/);
    await settle(page);
    await expect(page.getByRole('heading', { name: 'July 7 – 20, 2031' })).toBeVisible();
    await expect(cell(page, 'Ida Wells')).toHaveCSS('grid-column-start', '3');
});

test('a drag chooses days in one room and stops before a stay or blocked days', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Ada Lovelace', '2031-08-07', '2031-08-09');
    importedCalendar(room.id, 'Moorland Stays', [['2031-08-13', '2031-08-15']]);
    await timeline(page, room.id, '2031-08-04');
    await expect(page.locator('[data-blocked]')).toBeVisible();

    // From Tuesday toward Sunday: it stops before Ada's stay, and says so.
    await drag(page, 1, 6);
    let prompt = page.getByRole('dialog', { name: `New reservation in ${room.name}, August 5 – 7` });
    await expect(prompt).toBeVisible();
    // It names the stay by its title, here the reference.
    await expect(prompt).toContainText(/Stops before RS-\d{4}-\d{4}, which starts on Aug 7\./);
    await page.keyboard.press('Escape');
    await expect(prompt).toBeHidden();
    await expect(page.getByText('Choice cleared.')).toBeAttached();

    // From Sunday on: it stops before the days the calendar blocks.
    await drag(page, 6, 12);
    prompt = page.getByRole('dialog', { name: `New reservation in ${room.name}, August 10 – 13` });
    await expect(prompt).toBeVisible();
    await expect(prompt).toContainText('Stops before the days Moorland Stays blocks.');
    await expect(
        page.getByRole('gridcell', { name: `${room.name}, Wednesday, August 13, blocked: Moorland Stays` }),
    ).toBeAttached();
    // A click elsewhere drops the choice quietly.
    await page.getByRole('heading', { name: 'August 4 – 17, 2031' }).click();
    await expect(prompt).toBeHidden();
    await expect(page.locator('[data-choice]')).toHaveCount(0);
});

test('the keyboard walks the days, chooses with Shift, and Enter twice opens the form', async ({ page }) => {
    const room = await newRoom(page);
    await timeline(page, room.id, '2031-09-01');
    const monday = day(page, room.name, 'Monday, September 1');
    // With no bar, Tab enters the grid at its first day.
    await expect(monday).toHaveAttribute('tabindex', '0');
    await monday.focus();
    await expect(page.locator('#timeline-hint')).toHaveCSS('position', 'static');
    await page.keyboard.press('ArrowRight');
    const tuesday = day(page, room.name, 'Tuesday, September 2');
    await expect(tuesday).toBeFocused();

    // Shift+→ chooses more days, said once per key; Escape clears them.
    await page.keyboard.press('Shift+ArrowRight');
    await expect(page.getByText(`${room.name}, Sep 2 – 4, chosen`)).toBeAttached();
    await page.keyboard.press('Shift+ArrowRight');
    await expect(page.getByText(`${room.name}, Sep 2 – 5, chosen`)).toBeAttached();
    await expect(day(page, room.name, 'Thursday, September 4')).toBeFocused();
    await expect(day(page, room.name, 'Wednesday, September 3')).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Escape');
    await expect(page.getByText('Choice cleared.')).toBeAttached();
    await expect(day(page, room.name, 'Wednesday, September 3')).toHaveAttribute('aria-selected', 'false');

    // Home and End go to the lane's ends; Page Down to the next two weeks,
    // on the same day of the week; Page Up back.
    await page.keyboard.press('End');
    await expect(day(page, room.name, 'Sunday, September 14')).toBeFocused();
    await page.keyboard.press('PageDown');
    await expect(page.getByRole('heading', { name: 'September 15 – 28, 2031' })).toBeVisible();
    await expect(day(page, room.name, 'Sunday, September 28')).toBeFocused();
    await page.keyboard.press('PageUp');
    await expect(day(page, room.name, 'Sunday, September 14')).toBeFocused();
    await page.keyboard.press('Home');
    await expect(monday).toBeFocused();

    // Enter on a free day asks; Escape there returns to the day.
    await page.keyboard.press('Enter');
    let prompt = page.getByRole('dialog', { name: `New reservation in ${room.name}, September 1 – 2` });
    await expect(prompt).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(prompt).toBeHidden();
    await expect(monday).toBeFocused();

    // Shift+→ twice, Enter, Enter: the New form for the three nights.
    await page.keyboard.press('Shift+ArrowRight');
    await page.keyboard.press('Shift+ArrowRight');
    await page.keyboard.press('Enter');
    prompt = page.getByRole('dialog', { name: `New reservation in ${room.name}, September 1 – 4` });
    await expect(prompt.getByRole('link', { name: 'New reservation' })).toBeFocused();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/collections\/reservations\/new\?/);
    await settle(page);
    await expect(page.getByLabel(/^Check in/)).toHaveValue('2031-09-01');
    await expect(page.getByLabel(/^Check out/)).toHaveValue('2031-09-04');
});

test('a reader who may not create reads the free days but cannot choose them', async ({ browser, baseURL, page }) => {
    test.setTimeout(60_000);
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Lise Meitner', '2031-10-08', '2031-10-10');
    const rita = await signInAs(browser, baseURL, 'desmond@example.com');
    try {
        await timeline(rita.page, room.id, '2031-10-06');
        const keys = rita.page.locator('#timeline-hint');
        await expect(keys).toHaveText('Arrow keys go from day to day and bar to bar. Enter opens a reservation.');
        const monday = day(rita.page, room.name, 'Monday, October 6');
        await expect(monday).not.toHaveAttribute('aria-selected');
        await monday.click();
        await monday.press('Enter');
        await monday.press('Shift+ArrowRight');
        await expect(rita.page.getByRole('dialog')).toHaveCount(0);
        await expect(rita.page.locator('[data-choice]')).toHaveCount(0);
        // The bar still opens, and its card shows on focus.
        await rita.page.keyboard.press('ArrowRight');
        await rita.page.keyboard.press('ArrowRight');
        await expect(bar(rita.page, 'Lise Meitner')).toBeFocused();
        await expect(rita.page.locator('[data-bar-card]')).toContainText('Lise Meitner · 2');
        await expectAccessible(rita.page, 'the timeline for a reader');
        // On a phone, no New button on the free rooms.
        await rita.page.setViewportSize({ width: 390, height: 844 });
        await expect(rita.page.getByRole('region', { name: 'Free tonight' })).toBeVisible();
        await expect(rita.page.getByRole('link', { name: /^New reservation/ })).toHaveCount(0);
    } finally {
        await rita.context.close();
    }
});
