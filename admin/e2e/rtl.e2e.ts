import type { Page } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

import { expect, expectAccessible, settle, setPreviewChoices, test } from './fixtures';

// Right to left (ADR 0036, section 7, phase 4). No right-to-left catalogue
// exists yet, so these tests turn <html dir="ltr"> into "rtl" in every page
// the server sends: the layout, the mirrored icons and the arrow keys follow
// it, the text stays English. Each page must pass axe and must not scroll
// sideways.
//
// With PANNIER_SCREENSHOTS=<dir>, each page is also saved there as
// rtl-<name>.png, for a person to look at.

const shots = process.env.PANNIER_SCREENSHOTS;

async function forceRtl(page: Page) {
    await page.route(
        (url) => url.pathname.startsWith('/admin'),
        async (route) => {
            if (route.request().resourceType() !== 'document') {
                await route.fallback();
                return;
            }
            const response = await route.fetch();
            const body = (await response.text()).replace(/(<html\b[^>]*\bdir=")ltr"/, '$1rtl"');
            await route.fulfill({ response, body });
        },
    );
}

// expectNoSidewaysScroll fails when the page is wider than the window: in
// right to left, a box left at a physical left or right overflows.
async function expectNoSidewaysScroll(page: Page, what: string) {
    const extra = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(extra, `${what} scrolls sideways`).toBeLessThanOrEqual(0);
}

async function check(page: Page, name: string) {
    await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
    await expectAccessible(page, `${name}, right to left`);
    await expectNoSidewaysScroll(page, name);
    if (shots) {
        fs.mkdirSync(shots, { recursive: true });
        await page.screenshot({ path: path.join(shots, `rtl-${name}.png`), fullPage: true });
    }
}

test.use({ viewport: { width: 1440, height: 900 } });
test.beforeEach(async ({ page }) => forceRtl(page));

const screens: [name: string, path: string][] = [
    ['home', '/admin/'],
    ['articles', '/admin/collections/articles'],
    ['pages-tree', '/admin/collections/pages'],
    ['article-new', '/admin/collections/articles/new'],
    ['media', '/admin/media'],
    ['users', '/admin/users'],
    ['roles', '/admin/roles'],
    ['activity', '/admin/activity'],
    ['account', '/admin/account'],
    ['settings', '/admin/collections/settings'],
];

for (const [name, url] of screens) {
    test(`${name}, right to left`, async ({ page }) => {
        await page.goto(url);
        await expect(page.locator('main')).toBeVisible();
        await check(page, name);
    });
}

test('an article with the details rail, right to left', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    await page.locator('main tbody a').first().click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await expect(page.locator('main')).toBeVisible();
    await check(page, 'article');
});

test('on a phone, right to left, the menu opens from the right', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/admin/collections/articles');
    await expect(page.locator('main')).toBeVisible();
    await expectNoSidewaysScroll(page, 'the articles on a phone');
    await page.getByRole('button', { name: 'Open menu' }).click();
    const drawer = page.locator('dialog[open]');
    await expect(drawer).toBeVisible();
    await settle(page);
    const box = (await drawer.boundingBox())!;
    expect(box.x + box.width).toBeCloseTo(390, 0);
    await check(page, 'phone-menu');
});

// The arrow keys follow the direction: in the page tree, the left arrow
// opens a page and the right one closes it.
test('the page tree, right to left, opens with the left arrow', async ({ page }) => {
    await page.goto('/admin/collections/pages');
    const about = page.getByRole('treeitem', { name: /^About\b/ });
    await expect(about).toHaveAttribute('aria-expanded', 'false');
    await about.focus();
    await page.keyboard.press('ArrowLeft');
    await expect(about).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press('ArrowRight');
    await expect(about).toHaveAttribute('aria-expanded', 'false');
});

// Preview, right to left: the edit pane is at the right, the preview at
// the left, and the arrow toward the preview (left) widens the pane.
test('a page in Preview, right to left, the handle follows', async ({ page }) => {
    await page.goto('/admin/collections/pages');
    await setPreviewChoices(page, {});
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    const pane = page.locator('[data-edit-pane]');
    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column).toBeVisible();
    expect((await pane.boundingBox())!.x).toBeGreaterThan((await column.boundingBox())!.x);
    const handle = page.getByRole('separator', { name: 'Resize the preview' });
    const before = Number(await handle.getAttribute('aria-valuenow'));
    await handle.focus();
    await page.keyboard.press('ArrowLeft');
    await expect(handle).toHaveAttribute('aria-valuenow', String(before + 20));
    await page.keyboard.press('ArrowRight');
    await expect(handle).toHaveAttribute('aria-valuenow', String(before));
    await check(page, 'page-preview');
});

test.describe('signed out', () => {
    test.use({ storageState: { cookies: [], origins: [] } });

    test('sign-in, right to left', async ({ page }) => {
        await page.goto('/admin/login');
        await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toBeVisible();
        await check(page, 'sign-in');
    });
});
