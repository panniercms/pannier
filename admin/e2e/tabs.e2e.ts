import { expect, settle, test } from './fixtures';

// The editor's tabs (ADR 0041): the WAI-ARIA tabs pattern, the open tab in
// the address, and a refused save that opens the tab with the error. The
// reference app's articles have Content, Media and Search engines tabs.

async function openArticle(page: import('@playwright/test').Page, hash = '') {
    await page.goto('/admin/collections/articles');
    const href = await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().getAttribute('href');
    await page.goto(`${href}${hash}`);
    await settle(page);
    return href ?? '';
}

test('the tab bar is one Tab stop; arrows, Home and End move and open tabs', async ({ page }) => {
    await openArticle(page);
    const bar = page.getByRole('tablist', { name: 'Sections of the form' });
    const tab = (name: string) => bar.getByRole('tab', { name, exact: true });
    await expect(tab('Content')).toHaveAttribute('aria-selected', 'true');
    const stops = await bar
        .getByRole('tab')
        .evaluateAll((tabs) => tabs.filter((t) => (t as HTMLElement).tabIndex >= 0).length);
    expect(stops, 'tabs in the Tab order').toBe(1);

    await tab('Content').focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab('Media')).toBeFocused();
    // Activation follows focus.
    await expect(tab('Media')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Media' })).toBeVisible();
    await expect(page.getByRole('tabpanel', { name: 'Content' })).toBeHidden();
    await page.keyboard.press('End');
    await expect(tab('Search engines')).toBeFocused();
    await expect(tab('Search engines')).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Home');
    await expect(tab('Content')).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(tab('Search engines')).toBeFocused();
    await expect(page).toHaveURL(/#search-engines$/);

    // Tab moves on into the open panel.
    await page.keyboard.press('Tab');
    const inPanel = await page.evaluate(
        () => document.activeElement?.closest('[role="tabpanel"]')?.getAttribute('aria-labelledby') ?? '',
    );
    expect(inPanel).toBe('editor-tab-title-search-engines');
});

test('the open tab is in the address and survives a reload', async ({ page }) => {
    await openArticle(page, '#media');
    const bar = page.getByRole('tablist', { name: 'Sections of the form' });
    await expect(bar.getByRole('tab', { name: 'Media', exact: true })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: 'Media' })).toBeVisible();
    await page.reload();
    await settle(page);
    await expect(bar.getByRole('tab', { name: 'Media', exact: true })).toHaveAttribute('aria-selected', 'true');
    await bar.getByRole('tab', { name: 'Search engines', exact: true }).click();
    await expect(page).toHaveURL(/#search-engines$/);
    // The sidebar fields stay outside the tabs, whatever tab is open.
    await expect(page.getByRole('button', { name: /^Author.*Ada Lovelace$/ })).toBeVisible();
});

test('a refused save opens the tab with the error and says so', async ({ page }) => {
    await openArticle(page, '#content');
    // Another article's slug: the server refuses it as not unique.
    const slug = page.getByRole('textbox', { name: /^Slug/ });
    await slug.fill('a-short-history-of-the-compiler');
    const bar = page.getByRole('tablist', { name: 'Sections of the form' });
    await bar.getByRole('tab', { name: 'Media', exact: true }).click();
    await expect(page.getByRole('tabpanel', { name: 'Content' })).toBeHidden();
    await page.getByRole('button', { name: 'Save', exact: true }).click();

    // The count and the unsaved mark are the tab's description.
    const content = bar.getByRole('tab', { name: 'Content', exact: true });
    await expect(content).toHaveAccessibleDescription('one error, unsaved changes');
    await expect(content).toHaveAttribute('aria-selected', 'true');
    await expect(slug).toBeFocused();
    // The toast says it; a screen reader also hears it from a hidden alert.
    await expect(
        page
            .getByRole('region', { name: 'Notifications' })
            .getByText('One field needs attention. The Content tab is open.'),
    ).toBeVisible();
    // The error list names the field; its link opens the tab and the field.
    await bar.getByRole('tab', { name: 'Media', exact: true }).click();
    const list = page.getByRole('region', { name: 'One field needs attention.' });
    await list.getByRole('button', { name: /^Slug: / }).click();
    await expect(content).toHaveAttribute('aria-selected', 'true');
    await expect(slug).toBeFocused();
});

test('without the rail beside the form, the sidebar fields sit in the first tab only', async ({ page }) => {
    // Below the xl breakpoint the details rail lies over the form, so the
    // sidebar fields (Date, Author, Tags) are in the form itself.
    await page.setViewportSize({ width: 1024, height: 800 });
    await openArticle(page, '#search-engines');
    const seo = page.getByRole('tabpanel', { name: 'Search engines' });
    await expect(seo).toBeVisible();
    const author = (where: import('@playwright/test').Locator) => where.getByRole('button', { name: /^Author\b/ });
    await expect(author(seo)).toHaveCount(0);
    await expect(author(page.locator('main')).locator('visible=true')).toHaveCount(0);
    await page.getByRole('tab', { name: 'Content', exact: true }).click();
    await expect(author(page.getByRole('tabpanel', { name: 'Content' }))).toBeVisible();
});
