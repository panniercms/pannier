import type { Page } from '@playwright/test';

import { expect, settle, setPreviewChoices, test } from './fixtures';

// Preview's two panes and Focus (ADR 0032, note of 2026-12-15): the handle
// between the edit pane and the preview, the block switcher, Focus with F
// and Escape, Click to edit opening the drawer, saving in Focus, and which
// records open in Preview. axe on these is in axe.e2e.ts.

test.use({ viewport: { width: 1440, height: 900 } });

const unique = () => Math.random().toString(36).slice(2, 7);
const frameTitle = 'iframe[title="The page on the site, with your changes"]';

async function newArticle(page: Page, title: string) {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
}

// openAbout opens the sample About page (a hero, a text and a featured
// block) in Preview, with the given choices.
async function openAbout(page: Page) {
    await page.goto('/admin/collections/pages');
    await setPreviewChoices(page, {});
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await expect(page.getByRole('region', { name: 'Outline' })).toBeVisible();
}

function handle(page: Page) {
    return page.getByRole('separator', { name: 'Resize the preview' });
}

async function value(page: Page): Promise<number> {
    return Number(await handle(page).getAttribute('aria-valuenow'));
}

test('the handle sizes the edit pane by keyboard and pointer, and keeps it', async ({ page }) => {
    await newArticle(page, `Handle ${unique()}`);
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    const sep = handle(page);
    await expect(sep).toBeVisible();
    // A form starts 440 px wide; the preview keeps at least 400.
    await expect(sep).toHaveAttribute('aria-valuenow', '440');
    await expect(sep).toHaveAttribute('aria-valuetext', /^Form 440 pixels, preview \d+%$/);
    const pane = page.locator('[data-edit-pane]');
    const column = page.getByRole('complementary', { name: 'Live preview' });

    // The arrow toward the preview widens the pane; Shift takes bigger steps.
    await sep.focus();
    await page.keyboard.press('ArrowRight');
    await expect(sep).toHaveAttribute('aria-valuenow', '460');
    await page.keyboard.press('Shift+ArrowLeft');
    await expect(sep).toHaveAttribute('aria-valuenow', '380');
    // End: as wide as it goes, with the preview at its least.
    await page.keyboard.press('End');
    const max = Number(await sep.getAttribute('aria-valuemax'));
    await expect(sep).toHaveAttribute('aria-valuenow', String(max));
    expect((await column.boundingBox())!.width).toBeGreaterThanOrEqual(399);
    // Home folds the pane to a strip; Enter unfolds it.
    await page.keyboard.press('Home');
    await expect(sep).toHaveAttribute('aria-valuenow', '0');
    await expect(pane).toBeHidden();
    await expect(page.getByRole('button', { name: 'Show the form' })).toBeVisible();
    await page.keyboard.press('Enter');
    await expect(pane).toBeVisible();
    // Double-click folds, and the strip's button unfolds.
    await sep.dblclick();
    await expect(pane).toBeHidden();
    await page.getByRole('button', { name: 'Show the form' }).click();
    await expect(pane).toBeVisible();

    // By pointer: dragged 100 px toward the preview.
    await sep.focus();
    await page.keyboard.press('Home');
    await page.keyboard.press('Enter');
    for (let i = 0; i < 30; i++) {
        await page.keyboard.press('Shift+ArrowLeft');
    }
    await expect(sep).toHaveAttribute('aria-valuenow', '320');
    const box = (await sep.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 + 50, box.y + box.height / 2, { steps: 5 });
    await page.mouse.move(box.x + box.width / 2 + 100, box.y + box.height / 2, { steps: 5 });
    await page.mouse.up();
    await expect.poll(() => value(page)).toBeGreaterThanOrEqual(415);
    expect(await value(page)).toBeLessThanOrEqual(425);
    const kept = await value(page);

    // The width is kept for the collection, after a reload.
    await page.reload();
    await settle(page);
    await expect(handle(page)).toHaveAttribute('aria-valuenow', String(kept));
});

test('the block switcher steps through a page’s blocks', async ({ page }) => {
    await openAbout(page);
    await page
        .getByRole('region', { name: 'Outline' })
        .getByRole('list', { name: 'Sections' })
        .getByRole('button', { name: /^1 Hero/ })
        .click();
    await expect(page.getByRole('heading', { name: 'Hero 1', level: 2 })).toBeFocused();
    await expect(page.getByText('1 of 3', { exact: true })).toBeVisible();
    // At the first block, "previous" says so and does nothing.
    const previous = page.getByRole('button', { name: /^(Previous block|No block before)/ });
    await expect(previous).toHaveAttribute('aria-disabled', 'true');
    const next = page.getByRole('button', { name: 'Next block: Text 2' });
    await next.click();
    await expect(page.getByRole('heading', { name: 'Text 2', level: 2 })).toBeVisible();
    await expect(page.getByText('2 of 3', { exact: true })).toBeVisible();
    // The cursor stays on the button, so it can be pressed again.
    const after = page.getByRole('button', { name: 'Next block: Featured articles 3' });
    await expect(after).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { name: 'Featured articles 3', level: 2 })).toBeVisible();
    await expect(page.getByRole('button', { name: /^No block after/ })).toBeFocused();
    await page.getByRole('button', { name: 'Previous block: Text 2' }).click();
    await expect(page.getByRole('heading', { name: 'Text 2', level: 2 })).toBeVisible();
});

test('F enters Focus and Escape leaves it, with the cursor back where it was', async ({ page }) => {
    const tag = unique();
    await newArticle(page, `Focus ${tag}`);
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column.getByRole('button', { name: 'Click to edit' })).toBeEnabled({ timeout: 15_000 });

    // F typed in a field is a letter, not Focus.
    const title = page.getByRole('textbox', { name: /^Title/ }).first();
    await title.press('End');
    await title.press('f');
    await expect(title).toHaveValue(`Focus ${tag}f`);
    await expect(column.getByRole('button', { name: 'Leave focus' })).toHaveCount(0);

    // Outside a field, F fills the editor with the preview: the header
    // folds into the toolbar, the save bar stays.
    const reload = column.getByRole('button', { name: 'Reload the preview' });
    await reload.focus();
    await page.keyboard.press('f');
    const leave = column.getByRole('button', { name: 'Leave focus' });
    await expect(leave).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('button', { name: 'Preview', exact: true })).toHaveCount(0);
    await expect(page.locator('[data-edit-pane]')).toBeHidden();
    await expect(page.getByRole('button', { name: /^(Save|Save draft)$/ })).toBeVisible();
    await expect(page.getByTestId('shell-live')).toHaveText('The preview fills the editor. Press Escape to go back.');
    // Escape leaves Focus, with the cursor back on the button it was on.
    await page.keyboard.press('Escape');
    await expect(column.getByRole('button', { name: 'Focus on the preview' })).toBeVisible();
    await expect(reload).toBeFocused();
    await expect(title).toBeVisible();

    // The button too; Escape puts the cursor back on it.
    await column.getByRole('button', { name: 'Focus on the preview' }).click();
    await expect(leave).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(column.getByRole('button', { name: 'Focus on the preview' })).toBeFocused();

    // The title is in the header, which Focus folds away: Click to edit on
    // it leaves Focus, with the cursor in the title.
    await column.getByRole('button', { name: 'Focus on the preview' }).click();
    await column.getByRole('button', { name: 'Click to edit' }).click();
    await page
        .frameLocator(frameTitle)
        .getByRole('heading', { name: `Focus ${tag}f`, level: 1 })
        .click({ timeout: 15_000 });
    await expect(column.getByRole('button', { name: 'Focus on the preview' })).toBeVisible();
    await expect(title).toBeFocused();
    await page.getByRole('button', { name: 'Discard' }).click();
});

test('Click to edit in Focus opens the drawer at the field; Escape closes it, then leaves Focus', async ({ page }) => {
    await openAbout(page);
    const column = page.getByRole('complementary', { name: 'Live preview' });
    const edit = column.getByRole('button', { name: 'Click to edit' });
    await expect(edit).toBeEnabled({ timeout: 15_000 });
    await column.getByRole('button', { name: 'Focus on the preview' }).click();
    await edit.click();
    const site = page.frameLocator(frameTitle);
    await site.getByRole('heading', { name: 'A small kitchen for content' }).click();

    // The drawer, over the end of the preview, holds the block's fields,
    // with the cursor in the one clicked.
    const drawer = page.getByRole('region', { name: /Hero 1.*Heading/ });
    await expect(drawer).toBeVisible();
    const heading = drawer.getByRole('textbox', { name: /^Heading/ });
    await expect(heading).toBeFocused();
    await expect(heading).toHaveValue('A small kitchen for content');

    // Escape closes it, and the cursor goes back to the page.
    await page.keyboard.press('Escape');
    await expect(drawer).toBeHidden();
    await expect.poll(() => page.evaluate(() => document.activeElement?.tagName)).toBe('IFRAME');
    await expect(column.getByRole('button', { name: 'Leave focus' })).toBeVisible();
    // A second Escape, pressed in the page, leaves Focus.
    await page.keyboard.press('Escape');
    await expect(column.getByRole('button', { name: 'Focus on the preview' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Outline' }).or(page.locator('[data-edit-pane]'))).toBeVisible();

    // The drawer's own button closes it too.
    await column.getByRole('button', { name: 'Focus on the preview' }).click();
    if ((await edit.getAttribute('aria-pressed')) !== 'true') {
        await edit.click();
    }
    await site.getByRole('heading', { name: 'A small kitchen for content' }).click();
    await expect(drawer).toBeVisible();
    await drawer.getByRole('button', { name: 'Back to the preview' }).click();
    await expect(drawer).toBeHidden();
});

test('⌘S in Focus saves, and Focus and the drawer stay', async ({ page }) => {
    const tag = unique();
    await page.goto('/admin/collections/pages/new');
    await settle(page);
    await setPreviewChoices(page, {});
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`Save ${tag}`);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await page
        .getByRole('region', { name: 'Outline' })
        .getByRole('button', { name: /^Add to / })
        .click();
    await page.getByRole('dialog', { name: 'Blocks for sections' }).getByRole('option', { name: /^Hero/ }).click();
    await page.getByRole('textbox', { name: /^Heading/ }).fill(`Before ${tag}`);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.locator('#document-save-state')).toContainText('Saved');

    const column = page.getByRole('complementary', { name: 'Live preview' });
    const edit = column.getByRole('button', { name: 'Click to edit' });
    await expect(edit).toBeEnabled({ timeout: 15_000 });
    await column.getByRole('button', { name: 'Focus on the preview' }).click();
    await edit.click();
    const site = page.frameLocator(frameTitle);
    await site.getByRole('heading', { name: `Before ${tag}` }).click();
    const drawer = page.getByRole('region', { name: /Hero 1.*Heading/ });
    const heading = drawer.getByRole('textbox', { name: /^Heading/ });
    await expect(heading).toBeFocused();
    await heading.fill(`After ${tag}`);
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.locator('#document-save-state')).toContainText('Saved');
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
    // Still in Focus, with the drawer open and the cursor in the field.
    await expect(column.getByRole('button', { name: 'Leave focus' })).toBeVisible();
    await expect(drawer.getByRole('textbox', { name: /^Heading/ })).toBeFocused();
    await expect(site.getByRole('heading', { name: `After ${tag}` })).toBeVisible({ timeout: 15_000 });
});

test('pages open in Preview until the person chooses; the old page layout choice carries over', async ({ page }) => {
    const tag = unique();
    await newArticle(page, `Default ${tag}`);
    await setPreviewChoices(page, {});
    const articleURL = page.url();
    await page.reload();
    // An article opens with its form.
    await expect(page.getByRole('button', { name: 'Preview', exact: true })).toHaveAttribute('aria-pressed', 'false');

    // A page opens in Preview, and closing it is remembered for pages.
    await page.goto('/admin/collections/pages');
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    const toggle = page.getByRole('button', { name: 'Preview', exact: true });
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');
    await page.reload();
    await expect(page.getByRole('button', { name: 'Preview', exact: true })).toHaveAttribute('aria-pressed', 'false');

    // Someone who used the page layout for a collection before finds it
    // open in Preview.
    await page.evaluate(() => {
        const data = document.querySelector('script[data-page="app"]')?.textContent ?? '{}';
        const id = (JSON.parse(data) as { props: { auth: { user: { id: string } } } }).props.auth.user.id;
        localStorage.removeItem(`pannier.preview.${id}`);
        localStorage.setItem(`pannier.pageLayout.${id}`, JSON.stringify(['articles']));
    });
    await page.goto(articleURL);
    await expect(page.getByRole('button', { name: 'Preview', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('separator', { name: 'Resize the preview' })).toBeVisible();
});

test('a page opens with the preview at 60% or more, and Details is a column of its own', async ({ page }) => {
    await openAbout(page);
    // The outline is narrow (320 px), its rows compact, and Add block in
    // view under them.
    await expect(handle(page)).toHaveAttribute('aria-valuenow', '320');
    const scale = await page.locator('[data-preview-scale] [aria-hidden]').textContent();
    expect(Number(scale?.replace(/\D/g, ''))).toBeGreaterThanOrEqual(60);
    const outline = page.getByRole('region', { name: 'Outline' });
    const row = outline.getByRole('listitem').first();
    expect((await row.boundingBox())!.height).toBeLessThanOrEqual(48);
    await expect(outline.getByRole('button', { name: /^Add to / })).toBeInViewport();

    // Details opens beside the preview; the outline stays where it was,
    // and the rail's top lines up with the preview's.
    await page.getByRole('button', { name: 'Details', exact: true }).click();
    const rail = page.getByRole('complementary', { name: 'Document details' });
    await expect(rail).toBeVisible();
    await expect(outline).toBeVisible();
    const column = page.getByRole('complementary', { name: 'Live preview' });
    const [railBox, columnBox] = [(await rail.boundingBox())!, (await column.boundingBox())!];
    expect(Math.abs(railBox.y - columnBox.y)).toBeLessThanOrEqual(1);
    expect(railBox.x).toBeGreaterThan(columnBox.x);
    await page.getByRole('button', { name: 'Details', exact: true }).click();
    await expect(rail).toHaveCount(0);
});
