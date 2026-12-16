import { expect, expectAccessible, settle, signInAs, test } from './fixtures';
import { newReservation, newRoom } from './reservations';

// The Today widget (ADR 0050, phase 3): a collection's day on its timeline,
// on the dashboard. The reference app's reservations have a timeline, so
// the gallery offers it; the test places it, reads who arrives, leaves and
// stays today, opens a record from it, and runs axe on it, wide and on a
// phone. It signs in as a person of its own (global-setup.ts), and its
// rooms are its own, so other tests do not change what it reads.

function day(offset: number) {
    const d = new Date();
    d.setDate(d.getDate() + offset);
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

test('the day on the dashboard: arriving, leaving, staying, and a record opened', async ({ browser, baseURL }) => {
    test.setTimeout(90_000);
    const { context, page } = await signInAs(browser, baseURL, 'tia@example.com');
    const first = await newRoom(page);
    const second = await newRoom(page);
    const third = await newRoom(page);
    const arriving = await newReservation(page, first.id, 'Ada Lovelace', day(0), day(2));
    const leaving = await newReservation(page, second.id, 'Grace Hopper', day(-2), day(0));
    const leftThisMorning = await newReservation(page, first.id, 'Alan Turing', day(-3), day(0));
    const staying = await newReservation(page, third.id, 'Mary Somerville', day(-1), day(1));

    await page.goto('/admin/');
    await settle(page);
    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await page.getByRole('button', { name: 'Add widget' }).click();
    const gallery = page.getByRole('dialog', { name: 'Add a widget' });
    await expect(gallery.getByText(/Who arrives, leaves and stays today/)).toBeVisible();
    await gallery.getByRole('button', { name: 'Add Today' }).click();
    const settings = page.getByRole('dialog', { name: 'Add Today' });
    await expect(settings.getByRole('combobox', { name: /^Collection/ })).toHaveValue('reservations');
    await settings.getByRole('button', { name: 'Add', exact: true }).click();
    await page.getByRole('button', { name: 'Done' }).click();
    await page.waitForLoadState('networkidle');

    const card = page.getByRole('region', { name: 'Reservations today' });
    await expect(card).toBeVisible();
    // Each list is a region named by its title and count.
    const list = (name: RegExp) => card.getByRole('region', { name });
    await expect(
        list(/^Arriving \(\d+\)$/).getByRole('link', {
            name: new RegExp(`${first.name}.*Ada Lovelace · 2.*${arriving}`),
        }),
    ).toBeVisible();
    await expect(
        list(/^Leaving \(\d+\)$/).getByRole('link', {
            name: new RegExp(`${second.name}.*Grace Hopper · 2.*${leaving}`),
        }),
    ).toBeVisible();
    // Alan left the first room this morning, and Ada takes it tonight.
    await expect(list(/^Leaving \(\d+\)$/).getByRole('link', { name: new RegExp(leftThisMorning) })).toBeVisible();
    await expect(list(/^Staying \(\d+\)$/).getByText('Alan Turing · 2')).toHaveCount(0);
    await expect(
        list(/^Staying \(\d+\)$/).getByRole('link', {
            name: new RegExp(`${third.name}.*Mary Somerville · 2.*${staying}`),
        }),
    ).toBeVisible();
    await expect(list(/^Free tonight \(\d+\)$/)).toBeVisible();
    await expect(card.getByRole('link', { name: 'Open the timeline' })).toHaveAttribute(
        'href',
        /\/admin\/collections\/reservations\?view=timeline&from=\d{4}-\d{2}-\d{2}$/,
    );
    await expectAccessible(page, 'the Today widget');

    // On a phone the lists stack, and stay accessible.
    await page.setViewportSize({ width: 390, height: 844 });
    await expectAccessible(page, 'the Today widget on a phone');
    await page.setViewportSize({ width: 1280, height: 800 });

    // A row opens its record.
    await list(/^Arriving \(\d+\)$/)
        .getByRole('link', { name: new RegExp(arriving) })
        .click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(arriving);
    await context.close();
});
