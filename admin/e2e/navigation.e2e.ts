import type { Page } from '@playwright/test';

import { bell, expect, expectAccessible, settle, test } from './fixtures';

// The admin's navigation (ADR 0022, note of 2026-12-11; docs/admin-layout.md):
// an icon rail of areas, and the list column of an area with several pages.
// The reference app lists its writing under Content and Site settings,
// Redirects, Menus, Site strings and Forms under Site (schema.Collection's
// Group). axe on the rail, the column and the drawer, light, dark and 320 px
// wide, is in axe.e2e.ts.

const rail = (page: Page) => page.getByRole('navigation', { name: 'Main' });
const column = (page: Page, name: string) => page.getByRole('navigation', { name, exact: true });
// The list column's own button: Show list while it is narrowed to icons,
// Hide list while it is wide.
const narrowed = (page: Page) => column(page, 'Content').getByRole('button', { name: /^Show list/ });
const widened = (page: Page) => column(page, 'Content').getByRole('button', { name: /^Hide list/ });

test('the rail has Dashboard, each group, the tools and Settings at the end, named by their text', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    await expect(rail(page).getByRole('link')).toHaveText([
        'Dashboard',
        'Content',
        'Bookings',
        'Site',
        'Media',
        'Activity',
        'Releases',
        'Submissions',
        'Settings',
    ]);
    // Dashboard is a single page: the current one, with no list column.
    await expect(rail(page).getByRole('link', { name: 'Dashboard' })).toHaveAttribute('aria-current', 'page');
    await expect(column(page, 'Content')).toHaveCount(0);
    // Search is the rail's first item, named by its text; the bell and the
    // account at the bottom.
    const search = rail(page).getByRole('button', { name: 'Search or jump to…' });
    await expect(search).toBeVisible();
    await expect(search).toContainText('Search');
    await expect(rail(page).getByRole('listitem').first().getByRole('button')).toHaveAccessibleName(
        'Search or jump to…',
    );
    await expect(bell(page)).toBeVisible();
    await expect(page.getByRole('button', { name: /^Account: E2E Admin$/ })).toBeVisible();
});

test('an area opens its list column; a single page has none', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);

    // Content opens its first collection, with its pages in the column.
    await rail(page).getByRole('link', { name: 'Content' }).click();
    await page.waitForURL(/\/admin\/collections\/authors/);
    const content = column(page, 'Content');
    await expect(content.getByRole('link')).toHaveText([/Authors/, /Tags/, /Articles/, /Pages/, /Announcements/]);
    await expect(content.getByRole('link', { name: /^Authors/ })).toHaveAttribute('aria-current', 'page');
    await expect(rail(page).getByRole('link', { name: 'Content' })).toHaveAttribute('aria-current', 'true');

    // Another page of the area: the column stays, with it selected.
    await content.getByRole('link', { name: /^Articles/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles/);
    await expect(content.getByRole('link', { name: /^Articles/ })).toHaveAttribute('aria-current', 'page');

    // Site, a group of the developer's, in the order of Config.Collections.
    await rail(page).getByRole('link', { name: 'Site' }).click();
    const site = column(page, 'Site');
    await expect(site.getByRole('link')).toHaveText([/Site settings/, /Redirects/, /Menus/, /Site strings/, /Forms/]);
    await expect(column(page, 'Content')).toHaveCount(0);

    // Settings, at the end of the rail: it opens Users, and its column
    // starts with the site's own settings, the same document Site opens.
    await rail(page).getByRole('link', { name: 'Settings' }).click();
    await page.waitForURL(/\/admin\/users/);
    await expect(column(page, 'Settings').getByRole('link')).toHaveText([
        'Site settings',
        'Users',
        'Roles',
        'Workflows',
        'Webhooks',
        'Mail',
        'AI',
        'Jobs',
        'System',
    ]);
    await expect(column(page, 'Settings').getByRole('link', { name: 'Site settings' })).toHaveAttribute(
        'href',
        /\/admin\/collections\/settings$/,
    );

    // Media is one page: no column, and the rail marks it as the page.
    await rail(page).getByRole('link', { name: 'Media' }).click();
    await page.waitForURL(/\/admin\/media/);
    await expect(rail(page).getByRole('link', { name: 'Media' })).toHaveAttribute('aria-current', 'page');
    await expect(column(page, 'Settings')).toHaveCount(0);
});

test('a record’s page narrows the list to icons; Show list widens it, remembered', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    await expect(column(page, 'Content')).toBeVisible();
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);

    // Narrowed by default, to give the editor room: only the pages' icons,
    // each still a link named by its page.
    await expect(narrowed(page)).toBeVisible();
    await expect(column(page, 'Content').getByRole('link', { name: 'Articles' })).toHaveAttribute(
        'aria-current',
        'page',
    );
    await expect(rail(page).getByRole('link', { name: 'Content' })).toHaveAttribute('aria-current', 'true');
    await narrowed(page).click();
    await expect(widened(page)).toBeVisible();
    await expect(column(page, 'Content').getByRole('link', { name: /^Articles/ })).toHaveAttribute(
        'aria-current',
        'page',
    );

    // The browser remembers it for records.
    await page.reload();
    await settle(page);
    await expect(widened(page)).toBeVisible();

    // Hide list (and ⌘\) narrow it again, remembered too.
    await widened(page).click();
    await expect(narrowed(page)).toBeVisible();
    await page.reload();
    await settle(page);
    await expect(narrowed(page)).toBeVisible();
    await page.keyboard.press('ControlOrMeta+Backslash');
    await expect(widened(page)).toBeVisible();

    // The table's page keeps its own choice: shown.
    await page.goto('/admin/collections/articles');
    await settle(page);
    await expect(column(page, 'Content')).toBeVisible();
});

test('a single document is its collection’s page, so its list stays', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    await rail(page).getByRole('link', { name: 'Site' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(column(page, 'Site').getByRole('link', { name: /^Site settings/ })).toHaveAttribute(
        'aria-current',
        'page',
    );
});

test('the keyboard goes rail, list column, then the page', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    const order = await page.evaluate(() => {
        const rail = document.querySelector('nav[aria-label="Main"]')!;
        const list = [...document.querySelectorAll('nav')].find((n) => n.getAttribute('aria-labelledby'))!;
        const main = document.querySelector('main')!;
        const before = (a: Node, b: Node) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
        return before(rail, list) && before(list, main);
    });
    expect(order).toBe(true);

    // The skip link still goes straight to the page.
    await page.keyboard.press('Tab');
    const skip = page.getByRole('link', { name: 'Skip to content' });
    await expect(skip).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/#main$/);
});

test('the palette names the group of a collection', async ({ page }) => {
    await page.goto('/admin/');
    await settle(page);
    await page.keyboard.press('ControlOrMeta+k');
    const input = page.getByRole('combobox', { name: 'Search records, collections and commands' });
    await input.fill('menus');
    await expect(page.getByRole('option', { name: /Menus.*Site/ }).first()).toBeVisible();
});

test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('the menu opens a drawer of every area and its pages', async ({ page }) => {
        await page.goto('/admin/collections/articles');
        await settle(page);
        // No rail and no column beside the page.
        await expect(rail(page)).toBeHidden();
        await page.getByRole('button', { name: 'Open menu' }).click();
        const drawer = page.getByRole('dialog', { name: 'Main' });
        await expect(drawer).toBeVisible();
        const nav = drawer.getByRole('navigation', { name: 'Main' });
        await expect(nav.getByRole('link', { name: 'Dashboard' })).toBeVisible();
        await expect(
            nav.getByRole('list', { name: 'Content' }).getByRole('link', { name: /^Articles/ }),
        ).toHaveAttribute('aria-current', 'page');
        await expect(nav.getByRole('list', { name: 'Settings' }).getByRole('link', { name: 'System' })).toBeVisible();
        await expectAccessible(page, 'the navigation drawer');

        // A page closes it.
        await nav
            .getByRole('list', { name: 'Site' })
            .getByRole('link', { name: /^Menus/ })
            .click();
        await page.waitForURL(/\/admin\/collections\/menus/);
        await expect(drawer).toBeHidden();
    });
});

// A collection's own icon (schema.Collection.Icon, docs/admin-layout.md#icons)
// draws in its list column instead of the one its name suggests: the
// reference app gives Tags "tags" and Pages "file-text", where the guess
// would be "tag" and "file". lucide names each icon in a class.
test('a collection draws the icon its developer chose', async ({ page }) => {
    await page.goto('/admin/collections/authors');
    await settle(page);
    const content = column(page, 'Content');
    await expect(content.getByRole('link', { name: /^Tags/ }).locator('svg.lucide-tags')).toHaveCount(1);
    await expect(content.getByRole('link', { name: /^Tags/ }).locator('svg.lucide-tag')).toHaveCount(0);
    await expect(content.getByRole('link', { name: /^Pages/ }).locator('svg.lucide-file-text')).toHaveCount(1);
    await expect(content.getByRole('link', { name: /^Authors/ }).locator('svg.lucide-users-round')).toHaveCount(1);
});
