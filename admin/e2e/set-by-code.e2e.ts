import { expect, expectAccessible, settle, test } from './fixtures';
import { newRoom } from './reservations';

// A value the application works out (schema.SetByCode, ADR 0050): the
// reference app's reservations have nights, which a hook fills in from the
// dates. The editor shows it as a value, never an input. And owner
// controls show only where owners mean something (ADR 0043): reservations
// have no drafts and no role reaches them as their owner, so they have no
// Owner row and no Mine; articles keep both.

test('nights are worked out from the dates and shown as a value', async ({ page }) => {
    const room = await newRoom(page);
    await page.goto(`/admin/collections/reservations/new?prefill[room]=${room.id}`);
    await settle(page);
    const nights = page.getByRole('group', { name: 'Nights' });
    // Not an input: a dash until the application fills it in, and why.
    await expect(nights).toBeVisible();
    await expect(page.getByRole('spinbutton', { name: /^Nights/ })).toHaveCount(0);
    await expect(nights).toContainText('—');
    await expect(nights).toHaveAccessibleDescription(/Worked out by the application, not typed\./);

    await page.getByLabel(/^Check in/).fill('2027-03-10');
    await page.getByLabel(/^Check out/).fill('2027-03-13');
    await page.getByRole('spinbutton', { name: /^Guests/ }).fill('2');
    await page.getByRole('textbox', { name: /^Guest name/ }).fill('Ada Lovelace');
    await page.getByRole('textbox', { name: /^Guest email/ }).fill('ada@example.com');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    await expect(page.getByRole('group', { name: 'Nights' })).toContainText('3');
    await expectAccessible(page, 'a value the application works out');

    // Moving a date works it out again.
    await page.getByLabel(/^Check out/).fill('2027-03-14');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('group', { name: 'Nights' })).toContainText('4');
});

test('owner controls show only where owners mean something', async ({ page }) => {
    // Reservations: no Mine in the table, no Owner in the details.
    await page.goto('/admin/collections/reservations');
    await settle(page);
    await expect(page.getByRole('searchbox')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Mine', exact: true })).toHaveCount(0);
    const room = await newRoom(page);
    await page.goto(`/admin/collections/reservations/new?prefill[room]=${room.id}`);
    await settle(page);
    await page.getByLabel(/^Check in/).fill('2027-04-01');
    await page.getByLabel(/^Check out/).fill('2027-04-02');
    await page.getByRole('spinbutton', { name: /^Guests/ }).fill('1');
    await page.getByRole('textbox', { name: /^Guest name/ }).fill('Grace Hopper');
    await page.getByRole('textbox', { name: /^Guest email/ }).fill('grace@example.com');
    await page.getByRole('button', { name: /^(Save|Create)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/reservations\/[0-9a-f-]{36}/);
    await settle(page);
    await expect(page.getByText('Open in Activity')).toBeVisible();
    await expect(page.getByText('Owner', { exact: true })).toHaveCount(0);

    // Articles have drafts, which My drafts lists by owner: both stay.
    await page.goto('/admin/collections/articles');
    await settle(page);
    await expect(page.getByRole('button', { name: 'Mine', exact: true })).toBeVisible();
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`Owned ${Math.random().toString(36).slice(2, 7)}`);
    await page.getByRole('button', { name: /^(Save|Create|Create draft|Save draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    await expect(page.getByLabel('Owner', { exact: true })).toBeVisible();
    await expectAccessible(page, 'an article with its owner');
});
