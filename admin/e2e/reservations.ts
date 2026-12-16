import type { Page } from '@playwright/test';

import { settle } from './fixtures';

// Rooms and reservations of the reference app (app/content/bookings.go),
// made through the admin, for the timeline's tests (ADR 0050, phase 3).

// newRoom makes a room of its own, so its lane holds only this test's
// reservations, and returns its ID and name.
export async function newRoom(page: Page) {
    const name = `Room ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/rooms/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Name/ }).fill(name);
    await page.getByRole('spinbutton', { name: /^Sleeps/ }).fill('2');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/rooms\/[0-9a-f-]{36}/);
    return { id: new URL(page.url()).pathname.split('/').pop() ?? '', name };
}

// newReservation makes a held reservation in the room and returns its
// reference.
export async function newReservation(page: Page, room: string, guest: string, checkIn: string, checkOut: string) {
    await page.goto(`/admin/collections/reservations/new?prefill[room]=${room}`);
    await settle(page);
    await page.getByLabel(/^Check in/).fill(checkIn);
    await page.getByLabel(/^Check out/).fill(checkOut);
    await page.getByRole('spinbutton', { name: /^Guests/ }).fill('2');
    await page.getByRole('textbox', { name: /^Guest name/ }).fill(guest);
    await page.getByRole('textbox', { name: /^Guest email/ }).fill('guest@example.com');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    return (await page.getByRole('heading', { level: 1 }).textContent())?.trim() ?? '';
}

// timeline opens the room's lane from the first day.
export async function timeline(page: Page, room: string, from: string) {
    await page.goto(`/admin/collections/reservations?view=timeline&from=${from}&filter[room]=${room}`);
    await settle(page);
}
