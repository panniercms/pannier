import type { FrameLocator, Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Click-to-edit (ADR 0032, phase 2): in the preview column's edit mode, the
// reference app's marked elements (data-pannier) are outlined with their
// field's label, and a click or Enter on one opens the field in the form.
// Focusing a field in the form highlights it in the preview.

const unique = () => Math.random().toString(36).slice(2, 7);

// Wide enough for the preview beside the form; over the form, on a tablet,
// is preview-layout.e2e.ts.
test.use({ viewport: { width: 1600, height: 900 } });
const frameTitle = 'iframe[title="The page on the site, with your changes"]';

async function openPreview(page: Page): Promise<FrameLocator> {
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    const site = page.frameLocator(frameTitle);
    // The helper has answered when the edit mode button is enabled.
    await expect(page.getByRole('button', { name: 'Click to edit' })).toBeEnabled({ timeout: 15_000 });
    return site;
}

test('clicking a field in the preview opens it in the form', async ({ page }) => {
    const tag = unique();
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    const title = page.getByRole('textbox', { name: /^Title/ }).first();
    await title.fill(`Click ${tag}`);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);

    const site = await openPreview(page);
    const heading = site.getByRole('heading', { name: `Click ${tag}`, level: 1 });
    await expect(heading).toBeVisible();

    // Outside edit mode the page is the site's: no outline, nothing
    // focusable added, and a click leaves the form alone.
    await expect(heading).not.toHaveAttribute('tabindex', /.*/);
    await heading.click();
    await expect(title).not.toBeFocused();

    const toggle = page.getByRole('button', { name: 'Click to edit' });
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');
    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column.getByRole('status').filter({ hasText: 'Click an outlined part of the page' })).toBeVisible();

    // Hovering outlines the element with its field's label.
    await heading.hover();
    const label = site.locator('pannier-preview-overlay span');
    await expect(label).toHaveText('Title');
    await expect(site.locator('pannier-preview-overlay .box')).toBeVisible();

    // A click opens the field.
    await heading.click();
    await expect(title).toBeFocused();
    await expectAccessible(page, 'the document page with the preview in edit mode');

    // Keyboard: in edit mode the marked elements take focus, and Enter
    // opens the field.
    await page.getByRole('button', { name: 'Reload the preview' }).focus();
    await expect(heading).toHaveAttribute('tabindex', '0');
    await heading.focus();
    await expect(label).toHaveText('Title');
    await page.keyboard.press('Enter');
    await expect(title).toBeFocused();

    // Highlight back: the field the cursor is in is outlined in the page.
    await expect(site.locator('pannier-preview-overlay .glow')).toBeVisible();

    // Esc in the page leaves edit mode, and the page is the site's again.
    await heading.focus();
    await page.keyboard.press('Escape');
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');
    await expect(heading).not.toHaveAttribute('tabindex', /.*/);
    // With edit mode off nothing stays outlined, even with the cursor
    // still in the title.
    await title.focus();
    await expect(site.locator('pannier-preview-overlay .glow')).toBeHidden();
});

test('a click on an item in the preview unfolds its card', async ({ page }) => {
    await page.goto('/admin/collections/pages');
    await settle(page);
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await settle(page);

    // Fold the second question's card, so the click has to unfold it.
    const faq = page.getByRole('list', { name: 'FAQ' });
    const second = faq.getByRole('button', { name: /^2\s.*How often/ });
    if ((await second.getAttribute('aria-expanded')) === 'true') {
        await second.click();
    }
    await expect(second).toHaveAttribute('aria-expanded', 'false');

    const site = await openPreview(page);
    await page.getByRole('button', { name: 'Click to edit' }).click();
    // The question is a <summary>: in edit mode a click opens the field
    // instead of the details.
    const question = site.getByText('How often is it published?');
    await question.hover();
    await expect(site.locator('pannier-preview-overlay span')).toHaveText('Question, in Item 2');
    await question.click();
    await expect(second).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByRole('textbox', { name: /^Question/ }).nth(1)).toBeFocused();
    await expect(site.locator('details').nth(1)).not.toHaveAttribute('open', /.*/);

    // A section of the page: the hero's heading.
    await site.getByRole('heading', { name: 'A small kitchen for content', level: 1 }).click();
    await expect(page.getByRole('textbox', { name: /^Heading/ }).first()).toBeFocused();
    await expect(page.getByRole('textbox', { name: /^Heading/ }).first()).toHaveValue('A small kitchen for content');
});
