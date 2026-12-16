import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, shot, test, toasts } from './fixtures';
import { record, save } from './versions';

// Comparing two languages side by side (ADR 0029, note of 2026-12-10), on
// an article of the reference app: a localized title, rich text body and
// blocks (callouts), and shared fields (the date, the author). Each test
// makes an article of its own, so no other test has it open.

const unique = () => Math.random().toString(36).slice(2, 7);

// newArticle creates an English article with a title, a body and one
// callout, and returns its address.
async function newArticle(page: Page, title: string): Promise<string> {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.locator('[contenteditable="true"]').first().click();
    await page.keyboard.type('The first paragraph.');
    await page.getByRole('button', { name: 'Add Callouts', exact: true }).click();
    await page.getByRole('button', { name: /^Add to / }).click();
    await page.getByRole('menuitem', { name: /^Callout/ }).click();
    await page
        .getByRole('textbox', { name: /^Heading/ })
        .first()
        .fill('Before you start');
    await page.getByRole('textbox', { name: /^Text/ }).first().fill('Read the first article.');
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    return new URL(page.url()).pathname;
}

// compareWith turns compare on from the language menu.
async function compareWith(page: Page, language: string) {
    await page.getByRole('button', { name: /^Français/ }).click();
    await page.getByRole('button', { name: language, exact: true }).click();
}

const heads = (page: Page) => page.getByRole('group', { name: 'Languages side by side' });
const title = (page: Page) => page.getByRole('textbox', { name: /^Title/ }).first();

// The French translation of a new article, filled from English and saved,
// with its own title.
async function frenchArticle(page: Page): Promise<{ url: string; name: string }> {
    const name = `Compare ${unique()}`;
    const url = await newArticle(page, name);
    await page.goto(`${url}?locale=fr`);
    await settle(page);
    await page.getByRole('button', { name: 'Fill from English', exact: true }).click();
    await title(page).fill('Comparaison');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();
    return { url, name };
}

test.use({ viewport: { width: 1440, height: 900 } });

test('an article compares side by side, field by field', async ({ page }) => {
    const { name } = await frenchArticle(page);
    await compareWith(page, 'English');

    await expect(heads(page)).toBeVisible();
    await expect(heads(page)).toContainText('Français · editing');
    await expect(heads(page)).toContainText('English · read-only');
    // The details rail closed to make room.
    await expect(page.getByRole('button', { name: 'Details', exact: true })).toHaveAttribute('aria-pressed', 'false');

    // The title in the header, and the rich text body, beside their inputs.
    await expect(page.getByRole('group', { name: 'Title, English' })).toContainText(name);
    const body = page.getByRole('group', { name: 'Body, English' });
    await expect(body).toContainText('The first paragraph.');
    await expect(body.locator('[lang="en"]')).toHaveCount(1);
    // The callout, matched by its key, beside its card.
    await expect(page.getByRole('group', { name: 'Callout, English' })).toContainText('Before you start');
    // Shared fields once, across both columns, with their mark.
    await expect(page.getByRole('group', { name: 'Date, English' })).toHaveCount(0);
    await expect(page.getByText('Same in every language').first()).toBeVisible();
    // Stacked compare is gone.
    await expect(page.getByText('Comparing with English')).toHaveCount(0);

    // Each value is beside its input: the same top.
    const left = await title(page).boundingBox();
    const right = await page.getByRole('group', { name: 'Title, English' }).boundingBox();
    expect(Math.abs((left?.y ?? 0) - (right?.y ?? 100))).toBeLessThan(8);
    expect(right?.x ?? 0).toBeGreaterThan((left?.x ?? 0) + 400);

    await expectAccessible(page, 'the editor comparing side by side');
    await page.emulateMedia({ colorScheme: 'dark' });
    await expectAccessible(page, 'the editor comparing side by side, dark');
    await page.emulateMedia({ colorScheme: 'light' });
});

test('the right column is read-only and holds only its Copy buttons', async ({ page }) => {
    await frenchArticle(page);
    await compareWith(page, 'English');
    await expect(heads(page)).toBeVisible();

    // Nothing in the right column takes focus but Copy.
    const focusable = await page.evaluate(() =>
        Array.from(document.querySelectorAll('[role="group"][aria-label$=", English"]')).flatMap((g) =>
            Array.from(
                g.querySelectorAll<HTMLElement>(
                    'a[href], button, input, select, textarea, [tabindex], [contenteditable]',
                ),
            ).map((el) => el.getAttribute('aria-label') ?? el.tagName),
        ),
    );
    expect(focusable.every((l) => l.startsWith('Copy from English into '))).toBe(true);

    // Tab goes down the form, row by row: from the title (translated
    // apart from English) to its Copy button, then on to the left column.
    await title(page).focus();
    await page.keyboard.press('Tab');
    await expect(page.getByRole('button', { name: 'Copy from English into Title' })).toBeFocused();
    await page.keyboard.press('Tab');
    const next = await page.evaluate(() => document.activeElement?.closest('[role="group"][aria-label$=", English"]'));
    expect(next).toBeNull();
});

test('Copy from the right column copies one field, and can be undone', async ({ page }) => {
    const { name } = await frenchArticle(page);
    await compareWith(page, 'English');

    // By keyboard.
    const copy = page.getByRole('button', { name: 'Copy from English into Title' });
    await copy.focus();
    await page.keyboard.press('Enter');
    await expect(title(page)).toHaveValue(name);
    // The cursor goes to the field it filled, and the values match now.
    await expect(title(page)).toBeFocused();
    await expect(copy).toHaveCount(0);
    await expect(toasts(page).getByText('Copied Title from English.')).toBeVisible();
    await expect(page.getByText(/1 unsaved change/)).toBeVisible();

    await toasts(page).getByRole('button', { name: /^Undo/ }).click();
    await expect(title(page)).toHaveValue('Comparaison');
});

test('opening Details compares stacked; closing it goes back', async ({ page }) => {
    await frenchArticle(page);
    await compareWith(page, 'English');
    await expect(heads(page)).toBeVisible();

    await page.getByRole('button', { name: 'Details', exact: true }).click();
    await expect(heads(page)).toHaveCount(0);
    await expect(page.getByText('Comparing with English')).toBeVisible();

    await page.getByRole('button', { name: 'Details', exact: true }).click();
    await expect(heads(page)).toBeVisible();

    // Stop from the column heads.
    await heads(page).getByRole('button', { name: 'Stop comparing' }).click();
    await expect(heads(page)).toHaveCount(0);
    await expect(page.getByText('Comparing with English')).toHaveCount(0);
});

test('a narrow editor compares stacked', async ({ page }) => {
    await frenchArticle(page);
    await page.setViewportSize({ width: 900, height: 900 });
    await compareWith(page, 'English');

    await expect(heads(page)).toHaveCount(0);
    await expect(page.getByText('Comparing with English')).toBeVisible();
    await expect(page.getByRole('group', { name: 'Title, English' })).toHaveCount(0);
    await expectAccessible(page, 'the editor comparing stacked');

    await page.setViewportSize({ width: 320, height: 640 });
    await expectAccessible(page, 'the editor comparing stacked at 320 px');

    // Wide again: side by side.
    await page.setViewportSize({ width: 1440, height: 900 });
    await expect(heads(page)).toBeVisible();
});

test('items line up row by row, with the hatch for one only English has', async ({ page }) => {
    test.setTimeout(60_000);
    const { url } = await frenchArticle(page);
    // A second callout, in English only.
    await page.goto(url);
    await settle(page);
    const { record: english } = await record(page);
    const first = (english.callouts as { _key: string }[])[0];
    await save(page, {
        callouts: [first, { _key: 'onlyenen', _type: 'callout', heading: 'Extra', text: 'Only in English.' }],
    });
    await page.goto(`${url}?locale=fr`);
    await settle(page);
    await compareWith(page, 'English');
    await expect(heads(page)).toBeVisible();

    // The heads' rule is only as tall as their text.
    const rule = await heads(page).evaluate((el) => {
        const cell = el.children[1] as HTMLElement;
        return parseFloat(getComputedStyle(cell, '::before').height);
    });
    expect(rule).toBeLessThanOrEqual(20);

    // The callout both languages have: one row, the two boxes level.
    const left = page.locator(`[data-field="callouts.${first?._key}"]`);
    const right = page.getByRole('group', { name: 'Callout, English' }).first();
    const [l, r] = [await left.boundingBox(), await right.boundingBox()];
    expect(Math.abs((l?.y ?? 0) - (r?.y ?? 100))).toBeLessThan(2);

    // Opened, its fields line up too.
    const toggle = left.locator('button[aria-expanded]').first();
    if ((await toggle.getAttribute('aria-expanded')) === 'false') {
        await toggle.click();
    }
    const heading = await page.locator(`[data-field="callouts.${first?._key}.heading"]`).boundingBox();
    const twin = await right.locator('[data-twin="heading"]').boundingBox();
    expect(Math.abs((heading?.y ?? 0) - (twin?.y ?? 100))).toBeLessThan(4);
    const text = await page.locator(`[data-field="callouts.${first?._key}.text"]`).boundingBox();
    const textTwin = await right.locator('[data-twin="text"]').boundingBox();
    expect(Math.abs((text?.y ?? 0) - (textTwin?.y ?? 100))).toBeLessThan(4);

    // The callout only English has: the hatch where French lacks it.
    await expect(page.getByText('Not in Français yet')).toBeVisible();
    const hatch = await page.getByText('Not in Français yet').boundingBox();
    const only = await page.getByRole('group', { name: 'Callout, English' }).last().boundingBox();
    expect(Math.abs((hatch?.y ?? 0) - (only?.y ?? 100))).toBeLessThan(12);
    await expectAccessible(page, 'items compared row by row');
    await left.scrollIntoViewIfNeeded();
    await shot(page, 'L-items-1440-light');
    await page.emulateMedia({ colorScheme: 'dark' });
    await expectAccessible(page, 'items compared row by row, dark');
    await shot(page, 'L-items-1440-dark');
});
