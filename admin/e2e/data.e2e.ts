import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Data collections (ADR 0050, phase 1). The reference app's reservations
// are records that are not content: no publishing, a reference Pannier
// fills from a sequence, a rule against two stays in one room on the same
// nights, and a history that keeps who changed which fields, not their
// values.

// newRoom makes a room of its own and returns its ID, so each test books
// a room nobody else does.
async function newRoom(page: Page): Promise<{ id: string; name: string }> {
    const name = `Room ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/rooms/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Name/ }).fill(name);
    await page.getByRole('spinbutton', { name: /^Sleeps/ }).fill('2');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/rooms\/[0-9a-f-]{36}/);
    const id = new URL(page.url()).pathname.split('/').pop() ?? '';
    return { id, name };
}

async function fillStay(page: Page, roomID: string, checkIn: string, checkOut: string) {
    await page.goto(`/admin/collections/reservations/new?prefill[room]=${roomID}`);
    await settle(page);
    await page.getByLabel(/^Check in/).fill(checkIn);
    await page.getByLabel(/^Check out/).fill(checkOut);
    await page.getByRole('spinbutton', { name: /^Guests/ }).fill('2');
    await page.getByRole('textbox', { name: /^Guest name/ }).fill('Ada Lovelace');
    await page.getByRole('textbox', { name: /^Guest email/ }).fill('ada@example.com');
}

test('a reservation has no publishing, and Pannier fills its reference', async ({ page }) => {
    const room = await newRoom(page);
    await fillStay(page, room.id, '2026-05-12', '2026-05-15');

    // The reference, which Pannier fills, is the page's heading, not an
    // input: a new reservation has none yet.
    await expect(page.getByRole('textbox', { name: /^Reference/ })).toHaveCount(0);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(/New reservation/i);
    // A data collection publishes nothing.
    await expect(page.getByRole('button', { name: /Publish/ })).toHaveCount(0);
    await expectAccessible(page, 'a new reservation');

    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(/^RS-\d{4}-\d{4}$/);
    await expect(page.getByRole('button', { name: /Publish/ })).toHaveCount(0);
});

test("a reservation's history says which fields changed and cannot be opened or restored", async ({ page }) => {
    const room = await newRoom(page);
    await fillStay(page, room.id, '2026-06-01', '2026-06-04');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    await page.getByRole('textbox', { name: /^Guest name/ }).fill('Grace Hopper');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();

    await page.getByRole('tab', { name: 'History', exact: true }).click();
    const note =
        'This history keeps who changed which fields and when, not their values, so earlier versions cannot be opened, compared or restored.';
    await expect(page.getByText(note)).toBeVisible();
    // Each entry names what changed, and none is a link to open.
    await expect(page.getByText('Changed Guest name')).toBeVisible();
    await expect(page.getByRole('link', { name: /^v1\b/ })).toHaveCount(0);
    await expect(page.getByRole('link', { name: /^v2\b/ })).toHaveCount(0);
    await expectAccessible(page, "a reservation's history");

    // An old version's address leads back to the reservation.
    const url = new URL(page.url()).pathname;
    await page.goto(`${url}/versions/1`);
    await page.waitForURL((u) => u.pathname === url);
});

test('a second stay in a room on the same nights is a field error', async ({ page }) => {
    const room = await newRoom(page);
    await fillStay(page, room.id, '2026-07-10', '2026-07-14');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    const reference = (await page.getByRole('heading', { level: 1 }).textContent())?.trim() ?? '';

    await fillStay(page, room.id, '2026-07-12', '2026-07-16');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    const error = `${room.name} is already taken from Jul 10, 2026 to Jul 14, 2026 by ${reference}.`;
    await expect(page.getByText(error)).toBeVisible();
    // The error belongs to the arrival date, as screen readers hear it.
    await expect(page.getByLabel(/^Check in/)).toHaveAttribute('aria-invalid', 'true');
    await expectAccessible(page, 'a reservation refused by its rule');
});
