import { expect, expectAccessible, settle, shot, test } from './fixtures';
import { importedCalendar, newReservation, newRoom, timeline } from './reservations';

// Calendar sync (ADR 0050, phase 4; docs/calendar-sync.md). The reference
// app's reservations (app/content/bookings.go) offer a feed per room and
// for all of them, and each room imports calendars, whose dates are
// blocked on the timeline. Calendar sync opens from the timeline's
// toolbar.

test('feeds: making, copying, rotating and revoking an address', async ({ page }) => {
    const room = await newRoom(page);
    await timeline(page, room.id, '2031-09-01');
    await page.getByRole('link', { name: 'Calendar sync' }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/calendar-sync$/);
    await settle(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Calendar sync' })).toBeVisible();
    const feeds = page.getByRole('region', { name: 'Feeds' });
    await expect(feeds.getByText('All Reservations')).toBeVisible();
    await expectAccessible(page, 'calendar sync');

    // Making an address asks which role the feed reads as.
    await feeds.getByRole('button', { name: `Make address for ${room.name}` }).click();
    const dialog = page.getByRole('dialog', { name: `Make an address for ${room.name}` });
    await expect(dialog.getByRole('combobox', { name: 'Reads as' })).toBeFocused();
    await expect(dialog.getByRole('combobox', { name: 'Reads as' })).toHaveAccessibleDescription(
        /only what this role may read/,
    );
    await expectAccessible(page, 'making a feed address');
    await shot(page, 'calendar-sync-make');
    await dialog.getByRole('button', { name: 'Make address' }).click();

    // The address is shown once, to copy.
    const address = page.getByTestId('calendar-address');
    await expect(address).toHaveText(/\/api\/v1\/calendars\/pannier_cal_1_[\w-]+\.ics$/);
    const first = (await address.textContent()) ?? '';
    await expect(feeds.getByText(/Reads as Viewer · address ending/)).toBeVisible();
    await expectAccessible(page, 'a feed address shown once');
    await shot(page, 'calendar-sync-address');

    // The address works: an iCal feed.
    const feed = await page.request.get(new URL(first).pathname);
    expect(feed.status()).toBe(200);
    expect(feed.headers()['content-type']).toBe('text/calendar; charset=utf-8');
    expect(await feed.text()).toContain('BEGIN:VCALENDAR');

    // When the browser will not copy, the page says so and selects the
    // address to copy by hand.
    await page.evaluate(() => {
        Object.defineProperty(navigator, 'clipboard', {
            configurable: true,
            value: { writeText: () => Promise.reject(new Error('denied')) },
        });
    });
    await page.getByRole('button', { name: 'Copy' }).click();
    await expect(page.getByRole('alert').filter({ hasText: 'The address is selected' })).toBeVisible();
    await expect(address).toBeFocused();
    expect(await page.evaluate(() => window.getSelection()?.toString())).toBe(first);

    // Going away and back through the browser's history does not bring
    // the address back: it was flashed, not kept in the page's props.
    await page.getByRole('link', { name: 'Back to Reservations' }).click();
    await page.waitForURL(/view=timeline/);
    await page.goBack();
    await page.waitForURL(/\/calendar-sync$/);
    await settle(page);
    await expect(feeds.getByText(/Reads as Viewer · address ending/)).toBeVisible();
    await expect(address).toHaveCount(0);

    // Rotating gives a new one; the old one stops.
    await feeds.getByRole('button', { name: `Rotate the address of ${room.name}` }).click();
    await page.getByRole('dialog', { name: 'Rotate this address?' }).getByRole('button', { name: 'Rotate' }).click();
    await expect(address).not.toHaveText(first);
    expect((await page.request.get(new URL(first).pathname)).status()).toBe(404);

    // Revoking, straight after, without a reload: the page is not left
    // busy by the rotation. It stops the address, and leaves none.
    await feeds.getByRole('button', { name: `Revoke the address of ${room.name}` }).click();
    const revoke = page.getByRole('dialog', { name: 'Revoke this address?' }).getByRole('button', { name: 'Revoke' });
    await expect(revoke).toBeEnabled();
    await revoke.click();
    await expect(feeds.getByRole('button', { name: `Make address for ${room.name}` })).toBeVisible();
});

test('imports: blocked dates on the timeline, a failed fetch and a refused address', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Ada Lovelace', '2031-10-07', '2031-10-09');
    importedCalendar(room.id, 'Moorland Stays', [
        ['2031-10-09', '2031-10-12'],
        ['2031-10-14', '2031-10-15'],
    ]);

    // The timeline shows the blocked dates as their own bars, beside the
    // stays, with the legend; they are not records, so they take no focus.
    await timeline(page, room.id, '2031-10-06');
    const blocked = page.locator('[data-blocked]');
    await expect(blocked).toHaveCount(2);
    await expect(blocked.first()).toHaveText('Blocked: Moorland Stays');
    // The bar is drawn for the eye; each blocked day is a cell that says so.
    for (const day of ['Thursday, October 9', 'Friday, October 10', 'Saturday, October 11']) {
        await expect(page.getByRole('gridcell', { name: `${room.name}, ${day}, blocked: Moorland Stays` })).toHaveCount(
            1,
        );
    }
    await expect(page.getByRole('gridcell', { name: `${room.name}, Sunday, October 12, free` })).toHaveCount(1);
    await expect(blocked.first()).toHaveCSS('grid-column-start', '4');
    await expect(blocked.first()).toHaveCSS('grid-column-end', '7');
    await expect(page.getByText('Blocked by an imported calendar')).toBeVisible();
    await expect(blocked.first().locator('a, [tabindex]')).toHaveCount(0);
    await expectAccessible(page, 'a timeline with blocked dates');
    await shot(page, 'timeline-blocked');

    // A move on to them is refused, naming the calendar.
    await page.locator('[data-bar]').filter({ hasText: 'Ada Lovelace' }).focus();
    await page.keyboard.press('Alt+ArrowRight');
    await expect(
        page.getByText(`${room.name} is blocked by Moorland Stays from Oct 9, 2031 to Oct 12, 2031.`),
    ).toBeVisible();

    // Calendar sync lists it with its last good copy; a failed fetch says
    // why and keeps it.
    await page.goto('/admin/collections/reservations/calendar-sync');
    await settle(page);
    const imports = page.getByRole('region', { name: 'Imported calendars' });
    // The room's own calendars, under its name: other tests import some too.
    const mine = imports.locator('li').filter({ has: page.getByRole('heading', { name: room.name }) });
    await expect(mine.getByText('Moorland Stays', { exact: true })).toBeVisible();
    await expect(mine.getByText(/Last good copy .* · blocked ranges: 2/)).toBeVisible();
    await mine.getByRole('button', { name: 'Fetch now: Moorland Stays' }).click();
    await expect(mine.getByText(/failed: the address could not be read\. The last good copy is kept\./)).toBeVisible();
    await expect(mine.getByText('Last fetch failed')).toBeVisible();
    await expect(mine.getByText(/blocked ranges: 2/)).toBeVisible();
    await expectAccessible(page, 'an imported calendar whose fetch failed');
    await shot(page, 'calendar-sync-imports');

    // Adding a calendar at a private address is refused, in the form.
    await imports.getByRole('button', { name: 'Add calendar' }).click();
    const dialog = page.getByRole('dialog', { name: 'Add a calendar to import' });
    await dialog.getByRole('combobox', { name: 'Room' }).selectOption({ label: room.name });
    await dialog.getByRole('textbox', { name: 'Name' }).fill('Local');
    await dialog.getByRole('textbox', { name: 'Address' }).fill('https://127.0.0.1/calendar.ics');
    await dialog.getByRole('button', { name: 'Add and fetch' }).click();
    const url = dialog.getByRole('textbox', { name: 'Address' });
    await expect(url).toHaveAttribute('aria-invalid', 'true');
    await expect(url).toHaveAccessibleDescription(/private or local/);
    // The refusal keeps what was entered, the room too.
    await expect(dialog.getByRole('combobox', { name: 'Room' })).toHaveValue(room.id);
    await expect(dialog.getByRole('textbox', { name: 'Name' })).toHaveValue('Local');
    await expect(url).toHaveValue('https://127.0.0.1/calendar.ics');
    await expectAccessible(page, 'adding a calendar with an error');
    await shot(page, 'calendar-sync-add-error');
    await page.keyboard.press('Escape');

    // Removed, its dates are free.
    await mine.getByRole('button', { name: 'Remove Moorland Stays' }).click();
    await page.getByRole('dialog', { name: 'Remove Moorland Stays?' }).getByRole('button', { name: 'Remove' }).click();
    await expect(mine).toHaveCount(0);
    await timeline(page, room.id, '2031-10-06');
    await expect(page.locator('[data-blocked]')).toHaveCount(0);
});

test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 800 } });

    test("the day's agenda counts a blocked room as blocked, not free", async ({ page }) => {
        const room = await newRoom(page);
        // Today and tomorrow in the browser's zone, as the agenda's day is
        // (toISOString would give UTC's, a day out near midnight).
        const day = new Date();
        const iso = (d: Date) =>
            `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
        const tomorrow = new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1);
        importedCalendar(room.id, 'Moorland Stays', [[iso(day), iso(tomorrow)]]);
        await page.goto(`/admin/collections/reservations?view=timeline&filter[room]=${room.id}`);
        await settle(page);
        const blockedSection = page.getByRole('region', { name: 'Blocked' });
        await expect(blockedSection.getByText(room.name)).toBeVisible();
        await expect(blockedSection.getByText(/Blocked: Moorland Stays/)).toBeVisible();
        await expect(page.getByRole('region', { name: 'Free tonight' }).getByText(room.name)).toHaveCount(0);
        await expectAccessible(page, 'the agenda with a blocked room');
        await shot(page, 'agenda-blocked');
        // Calendar sync on a phone: the cards stack, nothing scrolls sideways.
        await page.getByRole('link', { name: 'Calendar sync' }).click();
        await settle(page);
        const width = await page.evaluate(() => document.documentElement.scrollWidth);
        expect(width).toBeLessThanOrEqual(390);
        await expectAccessible(page, 'calendar sync on a phone');
        await shot(page, 'calendar-sync-phone');
    });
});

test.describe('in the dark theme', () => {
    test.use({ colorScheme: 'dark' });

    test('blocked dates and calendar sync keep their contrast', async ({ page }) => {
        const room = await newRoom(page);
        await newReservation(page, room.id, 'Grace Hopper', '2031-11-04', '2031-11-06');
        importedCalendar(room.id, 'Moorland Stays', [['2031-11-06', '2031-11-09']]);
        await timeline(page, room.id, '2031-11-03');
        await expect(page.locator('[data-blocked]')).toHaveText(/Blocked: Moorland Stays/);
        await expectAccessible(page, 'blocked dates, dark');
        await shot(page, 'timeline-blocked-dark');
        await page.getByRole('link', { name: 'Calendar sync' }).click();
        await settle(page);
        await page
            .getByRole('region', { name: 'Feeds' })
            .getByRole('button', { name: `Make address for ${room.name}` })
            .click();
        await page.getByRole('dialog').getByRole('button', { name: 'Make address' }).click();
        await expect(page.getByTestId('calendar-address')).toBeVisible();
        await expectAccessible(page, 'calendar sync, dark');
        await shot(page, 'calendar-sync-dark');
        await page.setViewportSize({ width: 390, height: 800 });
        await expectAccessible(page, 'calendar sync, dark, phone');
        await shot(page, 'calendar-sync-dark-phone');
    });
});
