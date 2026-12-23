import type { Page } from '@playwright/test';

import { changedArticle } from './drafts';
import { expect, expectAccessible, settle, shot, test, toasts } from './fixtures';
import { calloutArticle, publish, save } from './versions';

// Comparing versions (ADR 0024, note of 2026-12-15): a read-only mode in
// the editor's place, the older version on the start side and the draft on
// the end side, every change marked where it is. Restoring saves at once,
// with Undo. changedArticle publishes an article (v1, live), then changes
// its title and body and saves (v3); a record saved once before it is
// published (calloutArticle, the FAQ page) has v2 live.

const bar = (page: Page) => page.getByRole('heading', { name: 'Comparing versions' });
const heads = (page: Page) => page.getByRole('group', { name: 'The versions compared' });
const counter = (page: Page) => page.getByText(/^Change \d+ of \d+$/);

async function compareWithLive(page: Page) {
    await page.getByRole('button', { name: 'Compare with live' }).first().click();
    await expect(bar(page)).toBeVisible();
    await expect(counter(page)).toBeVisible();
}

test.use({ viewport: { width: 1440, height: 900 } });

test('comparing is a read-only mode: heads, marks, J and K, Escape', async ({ page }) => {
    test.setTimeout(60_000);
    const { title } = await changedArticle(page);

    await compareWithLive(page);
    // The cursor is on the mode's heading.
    await expect(bar(page)).toBeFocused();
    // Old on the start side, the draft on the end side.
    await expect(heads(page)).toContainText(/v1\s*Live\s*Published by/);
    await expect(heads(page)).toContainText(/Draft.*Your working copy · saved as v3/);
    await expect(counter(page)).toHaveText('Change 1 of 2');

    // Nothing to edit, and the editor's actions are gone.
    await expect(page.getByRole('main').getByRole('textbox')).toHaveCount(0);
    await expect(page.locator('main [contenteditable="true"]')).toHaveCount(0);
    for (const name of [/^Preview/, /^Details/, /^More actions/, /^Publish/, /^Save/]) {
        await expect(page.getByRole('main').getByRole('button', { name })).toHaveCount(0);
    }

    // The title's change, word by word: the added words on the end side.
    const titleRow = page.getByRole('group', { name: 'Title, Changed' });
    await expect(titleRow).toContainText(title);
    await expect(titleRow.locator('ins')).toHaveText(/,\s*revised/);
    await expect(titleRow.locator('del')).toHaveCount(0);
    // The body's new sentence.
    const bodyRow = page.getByRole('group', { name: 'Body, Changed' });
    await expect(bodyRow.locator('ins')).toContainText('A sentence the site does not show yet.');
    // Unchanged fields fold, saying what they hide.
    await expect(page.getByRole('button', { name: /^Show \d+ unchanged fields?/ }).first()).toBeVisible();

    // J and K move between the changes, with the counter.
    await page.keyboard.press('j');
    await expect(titleRow).toBeFocused();
    await expect(counter(page)).toHaveText('Change 1 of 2');
    await page.keyboard.press('j');
    await expect(bodyRow).toBeFocused();
    await expect(counter(page)).toHaveText('Change 2 of 2');
    await page.keyboard.press('k');
    await expect(titleRow).toBeFocused();
    // The buttons do the same.
    await page.getByRole('button', { name: 'Next change (J)' }).click();
    await expect(bodyRow).toBeFocused();

    // Escape leaves the mode, and the cursor goes back to what opened it.
    await page.keyboard.press('Escape');
    await expect(bar(page)).toHaveCount(0);
    await expect(page.getByRole('textbox', { name: /^Title/ }).first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Compare with live' }).first()).toBeFocused();
});

test('entering with unsaved changes asks to save first', async ({ page }) => {
    test.setTimeout(60_000);
    await changedArticle(page);
    const titleBox = page.getByRole('textbox', { name: /^Title/ }).first();
    await titleBox.fill('Not saved yet');

    await page.getByRole('button', { name: 'Compare with live' }).first().click();
    const ask = page.getByRole('dialog', { name: 'Save your changes before comparing?' });
    await expect(ask).toBeVisible();
    await ask.getByRole('button', { name: 'Cancel' }).click();
    await expect(bar(page)).toHaveCount(0);
    await expect(titleBox).toHaveValue('Not saved yet');

    await page.getByRole('button', { name: 'Compare with live' }).first().click();
    await ask.getByRole('button', { name: 'Save and compare' }).click();
    await expect(bar(page)).toBeVisible();
    await expect(heads(page)).toContainText('saved as v4');
    await expect(page.getByRole('group', { name: 'Title, Changed' })).toContainText('Not saved yet');
});

test('the list of changes jumps to one', async ({ page }) => {
    test.setTimeout(60_000);
    await changedArticle(page);
    await compareWithLive(page);
    await page.getByRole('button', { name: 'Changes', exact: true }).click();
    const list = page.getByRole('dialog', { name: 'Changes' });
    await expect(list).toContainText('2 changes');
    await list.getByRole('button', { name: /Body/ }).click();
    await expect(list).toHaveCount(0);
    await expect(page.getByRole('group', { name: 'Body, Changed' })).toBeFocused();
    await expect(counter(page)).toHaveText('Change 2 of 2');
});

test('restoring a field saves it at once; Undo saves again', async ({ page }) => {
    test.setTimeout(60_000);
    const { title } = await changedArticle(page);
    await compareWithLive(page);

    await page.getByRole('button', { name: 'Restore v1’s value of Title' }).click();
    await expect(toasts(page).getByText('Restored Title from v1. Saved as v4.')).toBeVisible();
    // The row stays, grey, with Undo; the counter drops.
    const restored = page.locator('[data-restored]');
    await expect(restored).toContainText('Restored · saved as v4');
    await expect(restored).toContainText(title);
    await expect(heads(page)).toContainText('saved as v4');
    await expect(counter(page)).toHaveText(/of 1$/);

    await toasts(page).getByRole('button', { name: /^Undo/ }).click();
    await expect(toasts(page).getByText('Undone. Saved as v5.')).toBeVisible();
    await expect(page.getByRole('group', { name: 'Title, Changed' })).toBeVisible();
    await expect(counter(page)).toHaveText(/of 2$/);
});

test('blocks: removed, moved and added ones are marked and restored', async ({ page }) => {
    test.setTimeout(90_000);
    await calloutArticle(page);
    await compareWithLive(page);
    // Title, the removed Tip, the moved Note, Warning's text, the added Extra.
    await expect(counter(page)).toHaveText('Change 1 of 5');

    const tip = page.getByRole('group', { name: 'Callout · Tip, Removed' });
    await expect(tip).toContainText('Removed in the draft');
    await expect(tip).toContainText('was at 1');
    await expect(tip).toContainText('Not in the draft');
    // Only the block that was moved is marked, not the one it shifted.
    await expect(page.getByRole('group', { name: 'Callout · Note, Moved up' })).toContainText('was at 3');
    await expect(page.locator('[data-change]').filter({ hasText: 'Moved down' })).toHaveCount(0);
    await expect(page.getByRole('group', { name: 'Callout · Warning, Text, Changed' })).toBeVisible();
    await expect(page.getByRole('group', { name: 'Callout · Extra, Added' })).toContainText('Not in v2');
    await expectAccessible(page, 'comparing blocks');

    // Put a removed block back where it was, then undo.
    await page.getByRole('button', { name: 'Put back Callout · Tip, as in v2' }).click();
    await expect(toasts(page).getByText(/^Put Callout · Tip back, as in v2\. Saved as v\d+\.$/)).toBeVisible();
    await expect(counter(page)).toHaveText(/of 4$/);
    await toasts(page).getByRole('button', { name: /^Undo/ }).click();
    await expect(counter(page)).toHaveText(/of 5$/);

    // Move a moved block back.
    await page.getByRole('button', { name: 'Move back Callout · Note to 3, as in v2' }).click();
    await expect(counter(page)).toHaveText(/of 4$/);
    await expect(page.getByRole('group', { name: 'Callout · Note, Moved up' })).toHaveCount(0);
});

test('items of a group: an added one is removed, with Undo', async ({ page }) => {
    test.setTimeout(90_000);
    const name = `FAQ ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/pages/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(name);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await settle(page);
    const answer = (text: string) => ({
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'text', text }] }],
    });
    const q1 = { _key: 'q1aaaaaa', question: 'Is it free?', answer: answer('Yes.') };
    const q2 = { _key: 'q2bbbbbb', question: 'Where are you?', answer: answer('By the harbour.') };
    await save(page, { faq: [q1, q2] });
    await publish(page);
    await save(page, {
        faq: [
            q1,
            { ...q2, answer: answer('By the old harbour.') },
            { _key: 'q3cccccc', question: 'When?', answer: answer('Daily.') },
        ],
    });
    await page.getByRole('button', { name: 'More publishing actions' }).click();
    await page.getByRole('menuitem', { name: 'Compare with live' }).click();
    await expect(bar(page)).toBeVisible();

    // The answer's change inside its item, and the item added.
    const changed = page.getByRole('group', { name: 'Where are you?, Answer, Changed' });
    await expect(changed.locator('ins')).toContainText('old');
    await expect(page.getByRole('group', { name: 'When?, Added' })).toBeVisible();

    await page.getByRole('button', { name: 'Remove When?, as in v2' }).click();
    await expect(toasts(page).getByText(/^Removed When\?, as in v2\. Saved as v\d+\.$/)).toBeVisible();
    await expect(page.getByRole('group', { name: 'When?, Added' })).toHaveCount(0);
    await toasts(page).getByRole('button', { name: /^Undo/ }).click();
    await expect(page.getByRole('group', { name: 'When?, Added' })).toBeVisible();

    // Restoring a field inside an item restores only it.
    await page.getByRole('button', { name: 'Restore v2’s value of Where are you?, Answer' }).click();
    await expect(page.locator('[data-restored]')).toContainText('By the harbour.');
    await expect(page.getByRole('group', { name: 'When?, Added' })).toBeVisible();
});

test('Restore all asks, saves, and returns to the editor with Undo', async ({ page }) => {
    test.setTimeout(60_000);
    const { title } = await changedArticle(page);
    await compareWithLive(page);

    await page.getByRole('button', { name: 'Restore all of v1…' }).click();
    const ask = page.getByRole('dialog', { name: 'Restore all of v1?' });
    await expect(ask).toContainText('which undoes these 2 changes');
    await expect(ask).toContainText('Title and Body');
    await expect(ask).toContainText('stays in History as v3');
    await ask.getByRole('button', { name: 'Restore all of v1' }).click();

    await expect(bar(page)).toHaveCount(0);
    await expect(toasts(page).getByText('Draft restored from v1.')).toBeVisible();
    const titleBox = page.getByRole('textbox', { name: /^Title/ }).first();
    await expect(titleBox).toHaveValue(title);
    await expect(page.getByText(/Saved as v4/)).toBeVisible();

    await toasts(page).getByRole('button', { name: /^Undo/ }).click();
    await expect(toasts(page).getByText('Undone. Saved as v5.')).toBeVisible();
    await expect(titleBox).toHaveValue(`${title}, revised`);
});

test('two versions where neither is the draft: nothing to restore', async ({ page }) => {
    test.setTimeout(60_000);
    const { url } = await changedArticle(page);
    await page.goto(`${url}?compare=1..3`);
    await expect(bar(page)).toBeVisible();
    await expect(heads(page)).toContainText(/v1.*v3/);
    await expect(heads(page)).not.toContainText('Draft');
    await expect(counter(page)).toHaveText('Change 1 of 2');
    await expect(page.getByRole('button', { name: /^Restore/ })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Restore all/ })).toHaveCount(0);

    // A head's menu picks another side; the older stays on the start side.
    await page.getByRole('button', { name: 'v3, choose another version' }).click();
    await page.getByRole('menuitem', { name: /^Draft/ }).click();
    await expect(heads(page)).toContainText('Draft');
    await expect(page.getByRole('button', { name: 'Restore v1’s value of Title' })).toBeVisible();
});

test('a version shown read-only compares with the draft', async ({ page }) => {
    test.setTimeout(60_000);
    const { url } = await changedArticle(page);
    await page.goto(`${url}/versions/1`);
    await settle(page);
    await page.getByRole('link', { name: 'Compare with the current draft' }).click();
    await expect(bar(page)).toBeVisible();
    await expect(heads(page)).toContainText(/v1.*Draft/);
});

test('History gives every version a row, and marks what is live and what is a draft', async ({ page }) => {
    const { url } = await changedArticle(page);
    await page.goto(url);
    await settle(page);
    await page.getByRole('tab', { name: 'History', exact: true }).click();
    const history = page.getByRole('tabpanel');
    // v1 was created, v2 published it, v3 changed it and is not published:
    // none is missing, the publish is what is live, and v3 is the draft.
    const row = (n: number) => history.locator('li li').filter({ hasText: new RegExp(`^v${n}`) });
    await expect(history.locator('li li')).toHaveText([/^v3/, /^v2/, /^v1/]);
    await expect(row(3).getByText('Draft', { exact: true })).toBeVisible();
    await expect(row(2)).toContainText(/Published by E2E Admin/);
    await expect(row(2).getByText('Live', { exact: true })).toBeVisible();
    await expect(row(1)).not.toContainText('Live');
    await expect(row(1)).not.toContainText('Draft');
    await shot(page, 'history-rows');
    // A publish opens as any version does.
    await row(2).getByRole('link').click();
    await expect(page).toHaveURL(/\/versions\/2(#|$)/);
    await expect(page.getByRole('link', { name: 'Back to current' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Compare with the current draft' })).toHaveCount(0);
});

test('narrow screens show one column, each change inline', async ({ page }) => {
    test.setTimeout(60_000);
    const { url } = await changedArticle(page);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`${url}?compare=live`);
    await expect(page.getByRole('heading', { name: 'Comparing', exact: true })).toBeVisible();
    const titleRow = page.getByRole('group', { name: 'Title, Changed' });
    // One value with the change inline: kept, removed and added words.
    await expect(titleRow.locator('ins')).toHaveCount(1);
    await expect(titleRow.locator('.grid-cols-2')).toHaveCount(0);
    // The counter and the list are in a bar at the bottom.
    await expect(counter(page)).toBeVisible();
    await page.getByRole('button', { name: 'Next change (J)' }).click();
    await expect(titleRow).toBeFocused();
    const extra = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(extra).toBeLessThanOrEqual(0);
    await shot(page, 'compare-versions-390');
    await expectAccessible(page, 'comparing versions at 390 px');
});

for (const width of [1280, 1440]) {
    test(`comparing versions passes axe in light and dark at ${width}`, async ({ page }) => {
        test.setTimeout(90_000);
        await page.setViewportSize({ width, height: 900 });
        await calloutArticle(page);
        await compareWithLive(page);
        await page.keyboard.press('j');
        await expectAccessible(page, `comparing versions at ${width}`);
        await shot(page, `compare-versions-${width}-light`);
        await page.getByRole('button', { name: 'Changes', exact: true }).click();
        await expectAccessible(page, `the list of changes at ${width}`);
        await page.keyboard.press('Escape');
        await page.emulateMedia({ colorScheme: 'dark' });
        await expectAccessible(page, `comparing versions at ${width}, dark`);
        await shot(page, `compare-versions-${width}-dark`);
        await page.getByRole('button', { name: 'v2, choose another version' }).click();
        await expectAccessible(page, `a version menu at ${width}, dark`);
        await page.keyboard.press('Escape');
        await page.getByRole('button', { name: 'Restore all of v2…' }).click();
        await expectAccessible(page, `Restore all at ${width}, dark`);
    });
}
