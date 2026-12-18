import type { Page } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';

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

// importedCalendar stands for a calendar the room imports from a booking
// site (ADR 0050, calendar sync), with its last good copy: the server
// fetches calendars only from the internet, so the test writes the rows a
// fetch would on the server's database (global-setup.ts). Its address is
// not sealed with the site's key, so Fetch now fails with "the address
// could not be read", keeping the copy.
export function importedCalendar(room: string, name: string, ranges: [start: string, end: string][]): string {
    const cmd = JSON.parse(process.env.PANNIER_E2E_COMMAND ?? '{}') as { env: Record<string, string> };
    const file = (cmd.env.DATABASE_URL ?? '').replace(/^sqlite:/, '');
    const db = new DatabaseSync(file);
    // The server has the file open too: under a full run's load a write
    // finds it locked for a moment, so wait for it rather than fail.
    db.exec('PRAGMA busy_timeout = 15000');
    const id = randomUUID();
    const now = new Date().toISOString().replace('T', ' ').replace('Z', '');
    try {
        db.prepare(
            `insert into pannier_calendar_imports (id, collection, lane, name, url, url_masked, created_at, updated_at, fetched_at, copied_at, events)
             values (?, 'reservations', ?, ?, 'unsealed', 'https://stays.example/…', ?, ?, ?, ?, ?)`,
        ).run(id, room, name, now, now, now, now, ranges.length);
        const block = db.prepare(
            `insert into pannier_calendar_blocks (source_id, source, collection, lane, start_at, end_at)
             values (?, ?, 'reservations', ?, ?, ?)`,
        );
        for (const [start, end] of ranges) {
            block.run(id, name, room, start, end);
        }
    } finally {
        db.close();
    }
    return id;
}
