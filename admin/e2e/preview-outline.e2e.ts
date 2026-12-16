import type { FrameLocator, Page } from '@playwright/test';

import { expect, settle, setPreviewChoices, test, toasts } from './fixtures';

// A page in Preview (ADR 0032, phase 3 and the note of 2026-12-15): for a
// page, whose sections are its main content (schema.PageLayout), Preview
// shows the edit pane beside the live preview: the outline of the blocks,
// or one block's fields after choosing it. axe on it, light, dark and
// 320 px wide, is in axe.e2e.ts; the handle, Focus and the drawer are in
// preview-pane.e2e.ts.

test.use({ viewport: { width: 1440, height: 900 } });

const unique = () => Math.random().toString(36).slice(2, 7);
const frameTitle = 'iframe[title="The page on the site, with your changes"]';

async function newPage(page: Page, title: string) {
    await page.goto('/admin/collections/pages/new');
    await settle(page);
    // Pages open in Preview until the person chooses otherwise.
    await setPreviewChoices(page, {});
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await settle(page);
}

function outline(page: Page) {
    return page.getByRole('region', { name: 'Outline' });
}

// blocks returns the outline's list of blocks.
function blocks(page: Page) {
    return outline(page).getByRole('list', { name: 'Sections' });
}

// addHero adds a hero from the chooser a trigger opens, and types its
// heading: the new block's fields show, with the cursor in its first field.
async function addHero(page: Page, heading: string) {
    await page.getByRole('dialog', { name: 'Blocks for sections' }).getByRole('option', { name: /^Hero/ }).click();
    const field = page.getByRole('textbox', { name: /^Heading/ });
    await expect(field).toBeFocused();
    await field.fill(heading);
}

async function backToOutline(page: Page) {
    await page.getByRole('button', { name: 'Back to the outline' }).click();
    await expect(outline(page)).toBeVisible();
}

// order is the text of the preview's page, for checking which heading
// comes first.
async function order(site: FrameLocator, ...texts: string[]): Promise<number[]> {
    const body = await site.locator('body').innerText();
    return texts.map((t) => body.indexOf(t));
}

test('a page in Preview: the outline, a block’s fields and the preview', async ({ page }) => {
    const tag = unique();
    await newPage(page, `Layout ${tag}`);

    // A page opens in Preview: the outline beside the preview. There is no
    // second layout to choose.
    const toggle = page.getByRole('button', { name: 'Preview', exact: true });
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('button', { name: 'Page layout', exact: true })).toHaveCount(0);
    await expect(outline(page)).toBeVisible();
    const site = page.frameLocator(frameTitle);
    await expect(page.getByRole('button', { name: 'Click to edit' })).toBeEnabled({ timeout: 15_000 });
    // Desktop by default, scaled to fit, saying how much.
    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column.getByRole('button', { name: /^Desktop, / })).toHaveAttribute('aria-pressed', 'true');
    await expect(column.getByText(/^Shown at \d+% of its real size$/)).toBeAttached();

    // Three heroes, added from the outline's "Add to sections": each shows its
    // fields, and "Outline" goes back.
    for (const word of ['First', 'Second', 'Third']) {
        await outline(page)
            .getByRole('button', { name: /^Add to / })
            .click();
        await addHero(page, `${word} ${tag}`);
        await expect(page.getByRole('heading', { level: 2, name: /^Hero \d$/ })).toBeVisible();
        await backToOutline(page);
    }
    await expect(blocks(page).getByRole('listitem')).toHaveCount(3);
    // New, unsaved blocks are marked in the outline.
    await expect(blocks(page).getByText('New', { exact: true })).toHaveCount(3);

    // One save, from the same save bar.
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.locator('#document-save-state')).toContainText('Saved');
    await expect(blocks(page).getByText('New', { exact: true })).toHaveCount(0);
    await expect(site.getByRole('heading', { name: `Third ${tag}` })).toBeVisible({ timeout: 15_000 });

    // The choice is remembered.
    await page.reload();
    await settle(page);
    await expect(page.getByRole('button', { name: 'Preview', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(outline(page)).toBeVisible();

    // Choosing a block shows its fields, puts the cursor on their heading,
    // and outlines the block in the preview.
    const second = blocks(page).getByRole('button', { name: new RegExp(`^2 Hero Second ${tag}`) });
    await second.click();
    const heading = page.getByRole('heading', { name: 'Hero 2', level: 2 });
    await expect(heading).toBeFocused();
    await expect(page.getByRole('textbox', { name: /^Heading/ })).toHaveValue(`Second ${tag}`);
    await expect(site.getByRole('heading', { name: `Second ${tag}` })).toBeVisible({ timeout: 15_000 });
    await expect(site.locator('pannier-preview-overlay .glow')).toBeVisible();
    // The selection outlives a save.
    await page.getByRole('textbox', { name: /^Heading/ }).fill(`Second ${tag}!`);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.locator('#document-save-state')).toContainText('Saved');
    await expect(heading).toBeVisible();
    await page.getByRole('textbox', { name: /^Heading/ }).fill(`Second ${tag}`);
    // "Back to the outline" returns the cursor to the block, which is the
    // current one.
    await page.getByRole('button', { name: 'Back to the outline' }).click();
    await expect(second).toBeFocused();
    await expect(second).toHaveAttribute('aria-current', 'true');

    // Alt+↓ moves the first block down, says so, keeps the cursor on it,
    // and the preview follows.
    const first = blocks(page).getByRole('button', { name: new RegExp(`^1 Hero First ${tag}`) });
    await first.focus();
    await page.keyboard.press('Alt+ArrowDown');
    await expect(outline(page).getByText('Hero moved to position 2 of 3.')).toBeAttached();
    const moved = blocks(page).getByRole('button', { name: new RegExp(`^2 Hero First ${tag}`) });
    await expect(moved).toBeFocused();
    await expect
        .poll(
            async () => {
                const [a, b] = await order(site, `Second ${tag}`, `First ${tag}`);
                return a >= 0 && b > a;
            },
            { timeout: 15_000 },
        )
        .toBe(true);

    // Adding a block between the first two.
    await outline(page).getByRole('button', { name: `Add a block before Hero 2` }).click();
    await addHero(page, `Inserted ${tag}`);
    await expect(page.getByRole('heading', { name: 'Hero 2', level: 2 })).toBeVisible();
    await backToOutline(page);
    await expect(blocks(page).getByRole('button', { name: new RegExp(`^2 Hero Inserted ${tag}`) })).toBeVisible();
    await expect(blocks(page).getByRole('listitem')).toHaveCount(4);
    await expect
        .poll(
            async () => {
                const [a, b, c] = await order(site, `Second ${tag}`, `Inserted ${tag}`, `First ${tag}`);
                return a >= 0 && b > a && c > b;
            },
            { timeout: 15_000 },
        )
        .toBe(true);

    // Clicking a block in the preview, with Click to edit, shows its
    // fields with the cursor in the field clicked.
    await page.getByRole('button', { name: 'Click to edit' }).click();
    await site.getByRole('heading', { name: `Third ${tag}` }).click();
    await expect(page.getByRole('heading', { name: 'Hero 4', level: 2 })).toBeVisible();
    const third = page.getByRole('textbox', { name: /^Heading/ });
    await expect(third).toBeFocused();
    await expect(third).toHaveValue(`Third ${tag}`);

    // A block with an error says how many in the outline, and a refused
    // publish shows its fields with the cursor in it. (A draft may be
    // saved incomplete.)
    await third.fill('');
    await backToOutline(page);
    await page.getByRole('button', { name: 'Save and publish' }).click();
    await expect(toasts(page).getByText(/needs? attention/)).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Hero 4', level: 2 })).toBeVisible();
    await expect(page.getByRole('textbox', { name: /^Heading/ })).toBeFocused();
    await backToOutline(page);
    await expect(blocks(page).getByRole('button', { name: /^4 Hero/ })).toContainText('1 problem');
    await page.getByRole('button', { name: 'Discard' }).click();

    // Closing Preview: the normal blocks input, and that is remembered.
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    await expect(outline(page)).toHaveCount(0);
    await expect(page.getByRole('group', { name: 'Sections' })).toBeVisible();
    await page.reload();
    await settle(page);
    await expect(page.getByRole('button', { name: 'Preview', exact: true })).toHaveAttribute('aria-pressed', 'false');
    await expect(outline(page)).toHaveCount(0);
});
