import type { Locator, Page } from '@playwright/test';

import { expect, settle, test } from './fixtures';

// The strong focus ring is for moving with the keyboard (lib/inputMode.ts):
// Tab or an arrow key turns it on, a click turns it off. Clicked, a text
// field shows a darker border; a button the admin focuses itself after
// typing shows no ring.

const nav = (page: Page) => page.evaluate(() => document.documentElement.dataset.nav ?? '');
const outline = (el: Locator) => el.evaluate((e) => getComputedStyle(e).outlineStyle);
// The width of the ring a field draws as a box-shadow, in pixels: on the
// field, or on the box around it (a slug's prefix, rich text).
const ring = (el: Locator) =>
    el.evaluate((e) => {
        let widest = 0;
        for (let n: Element | null = e, up = 0; n && up < 3; n = n.parentElement, up++) {
            const shadow = getComputedStyle(n).boxShadow;
            for (const m of shadow.matchAll(/0px 0px 0px (\d+(?:\.\d+)?)px/g)) {
                widest = Math.max(widest, Number(m[1]));
            }
        }
        return widest;
    });

test('a click draws a quiet border; Tab draws the strong ring', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    const href = await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().getAttribute('href');
    await page.goto(href ?? '');
    await settle(page);

    // Clicked: a 1 px border, no outline.
    const slug = page.getByRole('textbox', { name: /^Slug/ });
    await slug.click();
    expect(await nav(page)).toBe('pointer');
    await expect(slug).toBeFocused();
    expect(await ring(slug)).toBe(1);

    // Arrow keys inside a text field move the caret, not the mode.
    await page.keyboard.press('ArrowLeft');
    expect(await nav(page)).toBe('pointer');

    // Tab: the keyboard; the next field has the 2 px ring.
    await page.keyboard.press('Shift+Tab');
    expect(await nav(page)).toBe('keys');
    await slug.focus();
    expect(await ring(slug)).toBe(2);

    // A button focused from a script after typing: a ring only in
    // keyboard mode.
    const save = page.getByRole('button', { name: 'Save', exact: true });
    await page.mouse.click(5, 5);
    expect(await nav(page)).toBe('pointer');
    await slug.click();
    await page.keyboard.type('x');
    await save.focus();
    expect(await outline(save)).toBe('none');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Shift+Tab');
    await expect(save).toBeFocused();
    expect(await outline(save)).not.toBe('none');
});
