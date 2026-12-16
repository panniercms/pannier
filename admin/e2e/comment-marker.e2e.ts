import type { Locator, Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// The comment button of a field (ADR 0031, phase 3a) sits at the end of its
// label row. A field whose label row ends in an action of its own (Expand
// all on a group or blocks field, a yes/no field's switch) has the button
// beside that action, never over it: at any width, in both themes.

type Box = { x: number; y: number; width: number; height: number };

function overlap(a: Box, b: Box): boolean {
    return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
}

// besideAction hovers a field and checks its comment button is visible and
// overlaps none of the field's other controls in its label row.
async function besideAction(field: Locator, label: string, action: Locator) {
    await field.hover({ position: { x: 8, y: 8 } });
    const marker = field.getByRole('button', { name: `Comment on ${label}` });
    await expect(marker).toHaveCount(1);
    await expect(marker).toHaveCSS('opacity', '1');
    const m = (await marker.boundingBox())!;
    const a = (await action.boundingBox())!;
    expect(overlap(m, a), `the comment button of ${label} is over its action`).toBe(false);
    // Beside it, on the same row, after it.
    expect(m.x).toBeGreaterThanOrEqual(a.x + a.width);
    expect(m.y).toBeLessThan(a.y + a.height);
    expect(m.y + m.height).toBeGreaterThan(a.y);
}

async function aboutPage(page: Page) {
    await page.goto('/admin/collections/pages');
    await settle(page);
    await page
        .getByRole('link', { name: /^About/ })
        .first()
        .click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await settle(page);
}

for (const width of [1280, 900, 390]) {
    for (const scheme of ['light', 'dark'] as const) {
        test(`the comment button sits beside a label row's own action (${width} px, ${scheme})`, async ({ page }) => {
            await page.setViewportSize({ width, height: 900 });
            await page.emulateMedia({ colorScheme: scheme });

            // Blocks and group fields: Expand all.
            await aboutPage(page);
            for (const [name, label] of [
                ['sections', 'Sections'],
                ['faq', 'FAQ'],
            ]) {
                const field = page.locator(`[data-field="${name}"]`);
                await field.scrollIntoViewIfNeeded();
                await besideAction(field, label, field.getByRole('button', { name: /^(Expand|Collapse) all$/ }));
            }
            await expectAccessible(
                page,
                `a page's blocks and group fields with the comment button (${width}, ${scheme})`,
            );

            // A yes/no field is laid out like the others (label, switch,
            // help), so its comment button is in the label row's corner,
            // clear of the switch below it.
            await page.goto('/admin/collections/settings');
            await settle(page);
            const toggle = page.locator('[data-field="announcement_on"]');
            await toggle.scrollIntoViewIfNeeded();
            await toggle.hover();
            const marker = await toggle
                .getByRole('button', { name: /^Comment on/ })
                .first()
                .boundingBox();
            const sw = await toggle.getByRole('switch').boundingBox();
            expect(marker && sw && overlap(marker, sw), 'the comment button of the switch is over it').toBe(false);
        });
    }
}

test('every field with a comment button has it clear of its other controls', async ({ page }) => {
    // Any kind of field, in the reference app's pages and articles.
    await aboutPage(page);
    const fields = page.locator('[data-field]');
    const n = await fields.count();
    for (let i = 0; i < n; i++) {
        const field = fields.nth(i);
        if (!(await field.isVisible())) {
            continue;
        }
        const name = await field.getAttribute('data-field');
        await field.scrollIntoViewIfNeeded();
        await field.hover({ position: { x: 8, y: 8 } });
        const marker = field.getByRole('button', { name: /^Comment on / }).first();
        if ((await marker.count()) === 0 || !(await marker.isVisible())) {
            continue;
        }
        const m = (await marker.boundingBox())!;
        // Every other control in the field's top 40 px: none is under it.
        const controls = field.locator('button, a[href], input, select, textarea, [role="switch"]');
        for (let j = 0; j < (await controls.count()); j++) {
            const c = controls.nth(j);
            if (((await c.getAttribute('aria-label')) ?? '').startsWith('Comment on ') || !(await c.isVisible())) {
                continue;
            }
            const b = await c.boundingBox();
            if (b && b.y < m.y + 40) {
                expect(overlap(m, b), `the comment button of ${name} is over one of its controls`).toBe(false);
            }
        }
    }
});
