import { expect, expectAccessible, settle, test } from './fixtures';

// Activity pages the way the collection tables do (ADR 0031, note of
// 2026-12-10): the entries shown out of how many, a page size, and
// previous and next with "Page N of M", all in the address and from the
// keyboard. It pages by cursor, newer and older than an entry.

test('Activity pages back and forth with a page size, from the keyboard', async ({ page }) => {
    await page.goto('/admin/activity?limit=25');
    await settle(page);
    const pager = page.getByRole('navigation', { name: 'Pages' });
    await expect(pager.getByText(/^Page 1 of \d+$/)).toBeVisible();
    await expect(pager.getByText(/^1–25 of [\d,]+$/)).toBeVisible();
    await expect(pager.getByRole('button', { name: 'Previous page' })).toBeDisabled();
    await expect(pager.getByRole('button', { name: 'Back to the newest' })).toBeDisabled();
    const pages = Number((await pager.getByText(/^Page 1 of \d+$/).innerText()).match(/of (\d+)/)![1]);
    expect(pages).toBeGreaterThan(1);
    await expectAccessible(page, 'Activity with its pager');

    // Next, from the keyboard: the cursor is in the address.
    await pager.getByRole('button', { name: 'Next page' }).focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(/[?&]cursor=/);
    await expect(pager.getByText(/^Page 2 of \d+$/)).toBeVisible();
    // Other tests sign in while this one pages, and each sign-in is a newer
    // entry, so the range may move on by a few; it still shows 25 of them.
    const range = (await pager.getByText(/^[\d,]+–[\d,]+ of/).innerText()).match(/^([\d,]+)–([\d,]+)/)!;
    const [from, to] = [Number(range[1].replace(/,/g, '')), Number(range[2].replace(/,/g, ''))];
    expect(from).toBeGreaterThanOrEqual(26);
    expect(to - from).toBe(24);
    const second = await page.locator('main ol li').first().innerText();

    // The address opens the same page.
    await page.reload();
    await expect(pager.getByText(/^Page 2 of \d+$/)).toBeVisible();
    expect(await page.locator('main ol li').first().innerText()).toBe(second);

    // Previous goes back to page 1, by an "after" cursor.
    if (pages > 2) {
        await pager.getByRole('button', { name: 'Next page' }).click();
        await expect(pager.getByText(/^Page 3 of \d+$/)).toBeVisible();
        await pager.getByRole('button', { name: 'Previous page' }).click();
        await page.waitForURL(/[?&]after=/);
        await expect(pager.getByText(/^Page 2 of \d+$/)).toBeVisible();
        expect(await page.locator('main ol li').first().innerText()).toBe(second);
    }
    // Back to the newest. (Previous from page 2 may not reach the top while
    // other tests add newer entries, so the test goes there directly.)
    await pager.getByRole('button', { name: 'Back to the newest' }).click();
    await expect(pager.getByText(/^Page 1 of \d+$/)).toBeVisible();
    await expect(pager.getByRole('button', { name: 'Previous page' })).toBeDisabled();

    // The page size, which starts again from the newest and keeps filters.
    await page.goto('/admin/activity?group=content&limit=25');
    await settle(page);
    await pager.getByRole('combobox', { name: 'Per page' }).selectOption('100');
    await page.waitForURL((u) => u.searchParams.get('limit') === '100' && u.searchParams.get('group') === 'content');
    await expect(pager.getByText(/^Page 1 of \d+$/)).toBeVisible();
    await expectAccessible(page, 'Activity filtered, 100 a page');
});
