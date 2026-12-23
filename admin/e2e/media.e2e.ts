import { expect, settle, shot, test } from './fixtures';

// The media library's details dialog and list view: focus, keys, the
// address, unsaved changes and the narrowest width.

// A 1×1 PNG.
const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
    'base64',
);

test('a file opens in a dialog that keeps focus and gives it back', async ({ page }) => {
    await page.goto('/admin/media');
    const tile = page.locator('[data-media-id]').filter({ hasText: 'harbour.png' }).first();
    await tile.focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'harbour.png' });
    await expect(dialog).toBeVisible();
    await expect(page).toHaveURL(/\/admin\/media\/[0-9a-f-]{36}/);
    await settle(page);
    await expect(dialog.locator(':focus')).toHaveCount(1);
    // Tab stays inside the dialog.
    for (let i = 0; i < 25; i++) {
        await page.keyboard.press('Tab');
        await expect(dialog.locator(':focus')).toHaveCount(1);
    }
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(page).toHaveURL(/\/admin\/media$/);
    await expect(tile).toBeFocused();
});

test('a file’s address opens its dialog directly', async ({ page }) => {
    await page.goto('/admin/media');
    const href = await page.locator('[data-media-id]').filter({ hasText: 'harbour.png' }).first().getAttribute('href');
    await page.goto(href!);
    await expect(page.getByRole('dialog', { name: 'harbour.png' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'harbour.png' })).toBeVisible();
    await page.getByRole('button', { name: 'Close the details' }).click();
    await expect(page.getByRole('dialog')).toBeHidden();
});

test('unsaved changes ask before the dialog closes', async ({ page }) => {
    await page.goto('/admin/media');
    await page.locator('[data-media-id]').filter({ hasText: 'harbour.png' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'harbour.png' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Alt text').fill('A harbour, not saved');
    await dialog.getByRole('heading', { name: 'harbour.png' }).focus();
    await page.keyboard.press('Escape');
    const leave = page.getByRole('dialog', { name: 'Leave without saving?' });
    await expect(leave).toBeVisible();
    // Escape in the question closes only the question.
    await page.keyboard.press('Escape');
    await expect(leave).toBeHidden();
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Alt text')).toHaveValue('A harbour, not saved');
    await page.getByRole('button', { name: 'Close the details' }).click();
    await leave.getByRole('button', { name: 'Discard changes' }).click();
    await expect(dialog).toBeHidden();
    await expect(page).toHaveURL(/\/admin\/media$/);
});

// The search box waits a moment after the last key. A file opened and
// changed in that moment keeps its changes when the search fires behind
// the dialog: the list is reloaded, the file stays open, nothing asks.
// The page's clock is held so the search fires only once the alt text is
// changed, whatever the machine's speed.
test('a search typed just before a file opens does not ask to leave it', async ({ page }) => {
    await page.goto('/admin/media');
    await settle(page);
    await page.clock.install();
    await page.clock.pauseAt(Date.now() + 1000);
    await page.getByRole('searchbox', { name: 'Search files' }).fill('harbour');
    await page.locator('[data-media-id]').filter({ hasText: 'harbour.png' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'harbour.png' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Alt text').fill('A harbour, not saved');
    await page.clock.runFor(1000);
    await page.clock.resume();
    await expect(page).toHaveURL(/\/admin\/media\/[0-9a-f-]{36}\?.*search=harbour/);
    const leave = page.getByRole('dialog', { name: 'Leave without saving?' });
    await expect(leave).toHaveCount(0);
    await expect(dialog.getByLabel('Alt text')).toHaveValue('A harbour, not saved');
    // Closing the file still asks.
    await page.getByRole('button', { name: 'Close the details' }).click();
    await leave.getByRole('button', { name: 'Discard changes' }).click();
    await expect(dialog).toBeHidden();
});

test('the arrow keys move between files', async ({ page }) => {
    // Two uploads of its own, searched for: tests beside this one upload too,
    // and would come before the first file on the page.
    const name = `arrows-${Date.now()}`;
    await page.goto('/admin/media');
    for (const file of [`${name}-a.png`, `${name}-b.png`]) {
        await page
            .locator('input[type="file"]')
            .first()
            .setInputFiles({ name: file, mimeType: 'image/png', buffer: png });
        await expect(page.getByRole('dialog', { name: file })).toBeVisible();
        await page.keyboard.press('Escape');
        await expect(page.getByRole('dialog')).toBeHidden();
    }
    await page.goto(`/admin/media?search=${name}`);
    await expect(page.locator('[data-media-id]')).toHaveCount(2);
    const tile = page.locator('[data-media-id]').first();
    await tile.click();
    const first = page.getByRole('dialog');
    await expect(first).toBeVisible();
    const firstURL = page.url();
    // Names repeat (other tests upload harbour.png too): the address tells
    // the files apart.
    await first.getByRole('heading', { level: 2 }).first().focus();
    await page.keyboard.press('ArrowRight');
    await expect(page).not.toHaveURL(firstURL);
    await expect(page.getByRole('dialog')).toBeVisible();
    await expect(page.getByRole('dialog').locator(':focus')).toHaveCount(1);
    await page.keyboard.press('ArrowLeft');
    await expect(page).toHaveURL(firstURL);
    await expect(page.getByRole('button', { name: 'Previous file' })).toBeDisabled();
    await page.getByRole('button', { name: 'Next file' }).click();
    await expect(page).not.toHaveURL(firstURL);
});

test('the dialog fills the screen at 320 pixels', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto('/admin/media');
    await page.locator('[data-media-id]').filter({ hasText: 'harbour.png' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'harbour.png' });
    await expect(dialog).toBeVisible();
    // Measured once the opening animation (a slight scale) has finished.
    await dialog.evaluate((d) => Promise.all(d.getAnimations().map((a) => a.finished)));
    // The whole layout viewport, less any scroll bar the page under it has.
    const box = await dialog.boundingBox();
    const viewport = await page.evaluate(() => ({
        width: document.documentElement.clientWidth,
        height: window.innerHeight,
    }));
    expect(box?.x).toBe(0);
    expect(box?.y).toBe(0);
    expect(Math.round(box?.width ?? 0)).toBeGreaterThanOrEqual(viewport.width);
    expect(Math.round(box?.height ?? 0)).toBe(viewport.height);
    // Nothing scrolls sideways (WCAG 1.4.10).
    const wide = await dialog.evaluate((d) => d.scrollWidth > d.clientWidth);
    expect(wide).toBe(false);
    await expect(page.getByLabel('Alt text')).toBeVisible();
});

test('the list view is remembered, sorts and opens files from the keyboard', async ({ page }) => {
    await page.goto('/admin/media');
    const list = page.getByRole('button', { name: 'Show as a list' });
    await list.click();
    await expect(list).toHaveAttribute('aria-pressed', 'true');
    const table = page.getByRole('table', { name: 'Media library' });
    await expect(table).toBeVisible();
    for (const name of ['Name', 'Type', 'Size', 'Dimensions', 'Alt text', 'Uploaded', 'By', 'Used in']) {
        await expect(table.getByRole('columnheader', { name })).toBeVisible();
    }
    await page.reload();
    await expect(page.getByRole('table', { name: 'Media library' })).toBeVisible();

    await page.getByRole('button', { name: 'Name', exact: true }).click();
    await expect(page).toHaveURL(/sort=filename/);
    await expect(page.getByRole('columnheader', { name: 'Name' })).toHaveAttribute('aria-sort', 'ascending');

    const link = page.getByRole('table').getByRole('link', { name: 'harbour.png' }).first();
    await link.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('dialog', { name: 'harbour.png' })).toBeVisible();
    await expect(page).toHaveURL(/sort=filename/);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toBeHidden();
    await expect(link).toBeFocused();
    await expect(page).toHaveURL(/sort=filename/);
});

test('alt text and captions are written per language', async ({ page }) => {
    // A file of its own: other tests change harbour.png's alt text.
    await page.goto('/admin/media');
    const name = `languages-${Date.now()}.png`;
    await page.locator('input[type="file"]').first().setInputFiles({ name, mimeType: 'image/png', buffer: png });
    const dialog = page.getByRole('dialog', { name });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Alt text').fill('A harbour at dawn');
    await dialog.getByLabel('Caption').fill('The harbour');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('region', { name: 'Notifications' }).getByText('File details saved.')).toBeVisible();
    // The file name is the same in every language.
    await expect(dialog.getByText('Same in every language')).toBeVisible();

    // Another language: its own texts are empty, with what the site shows
    // instead under them.
    const switcher = () => dialog.getByTitle(/^Content language:/);
    await switcher().click();
    await page.getByRole('link', { name: 'Deutsch' }).click();
    await expect(page).toHaveURL(/locale=de/);
    await expect(dialog.getByLabel('Alt text')).toHaveValue('');
    await expect(dialog.getByText('A harbour at dawn')).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Copy from English' })).toHaveCount(2);
    await settle(page);
    await shot(page, 'media-dialog-de-light');

    // Unsaved text in this language asks before another opens.
    await dialog.getByLabel('Alt text').fill('Ein Hafen im Morgengrauen');
    await switcher().click();
    await page.getByRole('link', { name: 'Français' }).click();
    const leave = page.getByRole('dialog', { name: 'Leave without saving?' });
    await expect(leave).toBeVisible();
    await leave.getByRole('button', { name: 'Cancel' }).click();
    await expect(page).toHaveURL(/locale=de/);
    await expect(dialog.getByLabel('Alt text')).toHaveValue('Ein Hafen im Morgengrauen');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
    await page.reload();
    await expect(dialog.getByLabel('Alt text')).toHaveValue('Ein Hafen im Morgengrauen');
    // The caption was not translated, so it still falls back.
    await expect(dialog.getByLabel('Caption')).toHaveValue('');

    // French has nothing of its own: the switcher says so, and a fallback
    // is copied in only when asked.
    await switcher().click();
    await expect(page.getByRole('link', { name: /Français/ })).toContainText('Missing');
    await expect(page.getByRole('link', { name: /Deutsch/ })).not.toContainText('Missing');
    await shot(
        page,
        'media-dialog-switcher',
        page.getByRole('list').filter({ has: page.getByRole('link', { name: /Français/ }) }),
    );
    await page.getByRole('link', { name: /Français/ }).click();
    await expect(page).toHaveURL(/locale=fr/);
    await expect(dialog.getByLabel('Alt text')).toHaveValue('');
    await dialog.getByRole('button', { name: 'Copy from English' }).first().click();
    await expect(dialog.getByLabel('Alt text')).toHaveValue('A harbour at dawn');

    await page.emulateMedia({ colorScheme: 'dark' });
    await settle(page);
    await shot(page, 'media-dialog-fr-dark');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.emulateMedia({ colorScheme: 'light' });
    await settle(page);
    await shot(page, 'media-dialog-fr-phone');
    await dialog.getByLabel('Caption').scrollIntoViewIfNeeded();
    await shot(page, 'media-dialog-fr-phone-caption');
});
