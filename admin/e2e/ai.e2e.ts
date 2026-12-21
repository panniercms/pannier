import type { Browser, Page } from '@playwright/test';
import { deflateSync } from 'node:zlib';

import { fakeAltText } from './fake-ai';
import { expect, expectAccessible, settle, shot, signInAs, test, toasts } from './fixtures';

// AI in the editor (ADR 0053, phase 1) against the stand-in provider of
// fake-ai.ts, whose address the environment locks: an administrator saves
// a made-up key, a translator translates an article and writes alt text,
// each suggestion marked until edited, and the save says AI helped. No
// request leaves the machine.
//
// The tests share one article and one image, so they run in order.
test.describe.configure({ mode: 'serial' });

const key = 'sk-ant-e2e-made-up-key-not-real-7f3a';
const unique = Math.random().toString(36).slice(2, 7);
const articleTitle = `Harbour walk ${unique}`;
const imageName = `ai-cover-${unique}.png`;
let articleURL = '';

// png encodes a w×h image of two colours, so the copy Alt text sends has
// a shape (a real 1×1 sample would do, but a picture reads better).
function png(w = 300, h = 200): Buffer {
    const crcTable = Array.from({ length: 256 }, (_, n) => {
        let c = n;
        for (let k = 0; k < 8; k++) {
            c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
        }
        return c >>> 0;
    });
    const crc = (buf: Buffer) => {
        let c = 0xffffffff;
        for (const b of buf) {
            c = (crcTable[(c ^ b) & 0xff] ?? 0) ^ (c >>> 8);
        }
        return (c ^ 0xffffffff) >>> 0;
    };
    const chunk = (type: string, data: Buffer) => {
        const len = Buffer.alloc(4);
        len.writeUInt32BE(data.length);
        const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
        const sum = Buffer.alloc(4);
        sum.writeUInt32BE(crc(body));
        return Buffer.concat([len, body, sum]);
    };
    const header = Buffer.alloc(13);
    header.writeUInt32BE(w, 0);
    header.writeUInt32BE(h, 4);
    header[8] = 8; // bit depth
    header[9] = 2; // RGB
    const rows = Buffer.alloc((w * 3 + 1) * h);
    for (let y = 0; y < h; y++) {
        for (let x = 0; x < w; x++) {
            const i = y * (w * 3 + 1) + 1 + x * 3;
            const sea = y > h * 0.6;
            rows[i] = sea ? 30 : 140;
            rows[i + 1] = sea ? 90 : 190;
            rows[i + 2] = sea ? 160 : 230;
        }
    }
    return Buffer.concat([
        Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
        chunk('IHDR', header),
        chunk('IDAT', deflateSync(rows)),
        chunk('IEND', Buffer.alloc(0)),
    ]);
}

// both screenshots a page in light and dark, for a person reviewing it.
async function both(page: Page, name: string) {
    await shot(page, `${name}-light`);
    await page.emulateMedia({ colorScheme: 'dark' });
    await page.waitForTimeout(150);
    await shot(page, `${name}-dark`);
    await page.emulateMedia({ colorScheme: 'light' });
}

async function as(browser: Browser, baseURL: string | undefined, email: string) {
    test.info().setTimeout(test.info().timeout + 30_000);
    return signInAs(browser, baseURL, email);
}

test('an administrator turns AI on with a key, which the page never shows', async ({ browser, baseURL }) => {
    const { context, page } = await as(browser, baseURL, 'aria@example.com');
    await page.goto('/admin/ai');
    await settle(page);
    const status = page.getByRole('status').filter({ hasText: /^AI is/ });
    await expect(status).toHaveText('AI is off until a key is saved.');
    // The environment sets the address: locked, and it says by what.
    await expect(page.getByRole('textbox', { name: 'Address' })).toBeDisabled();
    await expect(page.getByText("Set by PANNIER_AI_BASE_URL in the server's environment.")).toBeVisible();
    await expectAccessible(page, 'the AI settings, off');

    // By keyboard: the key, then Save.
    const field = page.getByLabel('API key');
    await field.focus();
    await page.keyboard.type(key);
    const saveButton = page.getByRole('button', { name: 'Save', exact: true });
    await saveButton.focus();
    await page.keyboard.press('Enter');
    await expect(status).toHaveText('AI is on: Claude Opus 5.5, through Anthropic. Roles decide who may use it.');
    await expect(page.getByText(/^A key ending in 7f3a is saved/)).toBeVisible();
    expect(await page.content()).not.toContain(key);

    // The model picker lists what the provider's models endpoint returns.
    await page.getByRole('button', { name: 'List models' }).click();
    await expect(page.getByRole('combobox', { name: 'Model' })).toContainText('Claude Opus 5.5 (claude-opus-5-5)');
    await expectAccessible(page, 'the AI settings, on');
    await both(page, 'ai-settings');

    // The article the translator works on, with a cover of its own.
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(articleTitle);
    await page.locator('[contenteditable="true"]').first().click();
    await page.keyboard.type('A walk along the old harbour, from the lighthouse to the fish market.');
    await page.getByRole('tab', { name: 'Media', exact: true }).click();
    const cover = page.getByRole('group', { name: /^Image/ });
    await cover.locator('input[type="file"]').setInputFiles({ name: imageName, mimeType: 'image/png', buffer: png() });
    await expect(cover.getByText(imageName)).toBeVisible();
    await page.getByRole('tab', { name: 'Content', exact: true }).click();
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    articleURL = new URL(page.url()).pathname;
    await context.close();
});

// savedAI waits for the AI settings' save to be answered (Inertia follows
// its redirect, so the answer is the page again).
function savedAI(page: Page) {
    return page.waitForResponse((r) => r.url().endsWith('/admin/ai') && r.request().method() === 'PUT');
}

test('a limit that is not a whole number is said, and the key goes only where it was saved for', async ({
    browser,
    baseURL,
}) => {
    const { context, page } = await as(browser, baseURL, 'aria@example.com');
    await page.goto('/admin/ai');
    await settle(page);
    // "12,000" is not a number the server takes: the field says so, and
    // nothing is saved as no limit.
    const daily = page.getByRole('textbox', { name: 'Requests a day per person' });
    await daily.fill('12,000');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(daily).toHaveAttribute('aria-invalid', 'true');
    await expect(page.getByText(/^Enter a whole number from 1 to 100,000/)).toBeVisible();
    await expectAccessible(page, 'the AI settings, a limit refused');
    await daily.fill('12000');
    // Each save finishes before the reload, or the reload can show the
    // value from before it.
    let saved = savedAI(page);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await saved;
    await expect(daily).not.toHaveAttribute('aria-invalid', 'true');
    await page.reload();
    await settle(page);
    await expect(daily).toHaveValue('12000');
    await daily.fill('');
    saved = savedAI(page);
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await saved;
    await page.reload();
    await settle(page);
    await expect(daily).toHaveValue('');

    // Another provider would need its own key: the page says so before
    // saving, and going back says nothing more.
    const provider = page.getByRole('combobox', { name: 'Provider' });
    const warning = page.getByText(
        'Changing the provider or address removes the saved key; enter the key for the new one.',
    );
    await provider.selectOption({ label: 'OpenAI-compatible service' });
    await expect(warning).toBeVisible();
    await provider.selectOption({ label: 'Anthropic' });
    await expect(warning).toBeHidden();
    await expect(page.getByText(/^A key ending in 7f3a is saved/)).toBeVisible();

    // Another provider starts clean: the old one's model, speed and
    // address do not carry over, and coming back restores what is saved.
    const model = page.getByRole('textbox', { name: 'Model' });
    const speed = page.getByRole('combobox', { name: 'Speed' });
    const savedModel = await model.inputValue();
    const savedSpeed = await speed.inputValue();
    // Fast names the models that have it, from the server's list; a model
    // without it is said before saving, and Fast cannot be chosen for it.
    await expect(
        page.getByText(
            'Fast answers sooner and costs twice as much. It is available on Claude Opus 5.5 and Claude Fable 5.2.',
        ),
    ).toBeVisible();
    await speed.selectOption({ label: 'Fast' });
    await model.fill('claude-sonnet-5-5');
    const noFast = page.getByText(
        'Claude Sonnet 5.5 has no fast mode. Fast is available on Claude Opus 5.5 and Claude Fable 5.2.',
    );
    await expect(noFast).toBeVisible();
    await speed.selectOption({ label: 'Standard' });
    await expect(speed.getByRole('option', { name: 'Fast' })).toBeDisabled();
    await expect(noFast).toBeVisible();
    await provider.selectOption({ label: 'OpenAI-compatible service' });
    await expect(page.getByRole('textbox', { name: 'Model' })).toHaveValue('');
    await expect(speed).toHaveValue('');
    // The address here comes from the environment (the fake provider's),
    // so it is locked and stays.
    await expect(page.getByRole('textbox', { name: 'Address' })).toBeDisabled();
    await expect(page.getByRole('textbox', { name: 'Address' })).not.toHaveValue('');
    await expect(page.getByRole('combobox', { name: 'Reasoning' })).toHaveValue('');
    await provider.selectOption({ label: 'Anthropic' });
    await expect(page.getByRole('textbox', { name: 'Model' })).toHaveValue(savedModel);
    await expect(speed).toHaveValue(savedSpeed);
    await expect(page.getByText(/^A key ending in 7f3a is saved/)).toBeVisible();
    await context.close();
});

test('Translate fills the form unsaved, marked until edited, and the save says so', async ({ browser, baseURL }) => {
    expect(articleURL).not.toBe('');
    const { context, page } = await as(browser, baseURL, 'ivy@example.com');
    await page.goto(`${articleURL}?locale=fr`);
    await settle(page);
    const title = page.getByRole('textbox', { name: /^Title/ }).first();
    await expect(title).toHaveValue('');

    // On an empty translation, beside "Fill from English". By keyboard.
    const translate = page.getByRole('button', { name: 'Translate from English', exact: true });
    await translate.focus();
    await page.keyboard.press('Enter');
    await expect(
        toasts(page).getByText(/^Translated \d+ fields? from English\. Review (it|them), then save\.$/),
    ).toBeVisible();
    await expect(title).toHaveValue(`FR · ${articleTitle}`);
    const marks = page.getByText('Suggested by AI', { exact: true });
    await expect(marks.first()).toBeVisible();
    const marked = await marks.count();
    expect(marked).toBeGreaterThan(0);
    // Unsaved: the editor says so.
    await expect(page.getByText(/^\d+ unsaved changes?$/)).toBeVisible();
    await expectAccessible(page, 'the editor with a translation from AI');
    await both(page, 'ai-translate');

    // The body is suggested too, and stays so: the save says AI helped.
    expect(marked).toBe(2);
    await expect(page.locator('.ProseMirror').first()).toContainText(
        'FR · A walk along the old harbour, from the lighthouse to the fish market.',
    );

    // Undo in its toast puts back what the form held, marks and all; then
    // the translation again.
    await toasts(page).getByRole('button', { name: 'Undo' }).click();
    await expect(title).toHaveValue('');
    await expect(marks).toHaveCount(0);
    await page.getByRole('button', { name: 'Translate from English', exact: true }).click();
    await expect(title).toHaveValue(`FR · ${articleTitle}`);
    await expect(marks).toHaveCount(marked);

    // Editing a suggestion ends its mark, for good: typing its text back
    // is the person's own.
    await title.focus();
    await page.keyboard.press('End');
    await page.keyboard.type(' !');
    await expect(marks).toHaveCount(marked - 1);
    await page.keyboard.press('Backspace');
    await page.keyboard.press('Backspace');
    await expect(title).toHaveValue(`FR · ${articleTitle}`);
    await expect(marks).toHaveCount(marked - 1);

    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();
    await expect(marks).toHaveCount(0);
    await context.close();
});

test('Activity tells AI-assisted saves apart, with the model', async ({ page }) => {
    await page.goto('/admin/activity?ai=1');
    await settle(page);
    await expect(page.getByRole('checkbox', { name: 'AI assisted only' })).toBeChecked();
    await expect(page.getByText(`Ivy Translator translated ${articleTitle}`, { exact: false }).first()).toBeVisible();
    await expect(page.getByText('with AI (Claude Opus 5.5)').first()).toBeVisible();
    await expectAccessible(page, 'Activity, AI assisted only');
});

test('Alt text from an image field and from the media library', async ({ browser, baseURL }) => {
    expect(articleURL).not.toBe('');
    const { context, page } = await as(browser, baseURL, 'ivy@example.com');

    // The image field: its Alt text dialog, filled in unsaved.
    await page.goto(articleURL);
    await settle(page);
    await page.getByRole('tab', { name: 'Media', exact: true }).click();
    await page.getByRole('button', { name: 'Alt text of the image' }).click();
    const dialog = page.getByRole('dialog', { name: `Alt text for ${imageName}` });
    await expect(dialog).toBeVisible();
    await expect(
        dialog.getByText(
            /^Sends a copy of the image, at most 1,024 pixels on its longer side, and this record's title/,
        ),
    ).toBeVisible();
    const write = dialog.getByRole('button', { name: 'Write with AI' });
    await write.focus();
    await page.keyboard.press('Enter');
    const alt = dialog.getByRole('textbox', { name: /^Alt text/ });
    await expect(alt).toHaveValue(fakeAltText);
    await expect(dialog.getByText('Suggested by AI', { exact: true })).toBeVisible();
    await expect(alt).toBeFocused();
    await expectAccessible(page, "the image field's alt text dialog");
    await both(page, 'ai-alt-text-field');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);

    // The media library: the same, then saved.
    await page.goto('/admin/media');
    await settle(page);
    await page.getByRole('searchbox').first().fill(imageName);
    await page
        .getByRole('link', { name: new RegExp(imageName.replace('.', '\\.')) })
        .first()
        .click();
    const item = page.getByRole('dialog', { name: imageName });
    await expect(item).toBeVisible();
    await item.getByRole('button', { name: 'Write with AI' }).click();
    const libraryAlt = item.getByRole('textbox', { name: /^Alt text/ });
    await expect(libraryAlt).toHaveValue(fakeAltText);
    await expect(item.getByText('Suggested by AI', { exact: true })).toBeVisible();
    await expectAccessible(page, 'a media item with alt text from AI');
    await both(page, 'ai-alt-text-library');
    await item.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(item.getByText('Suggested by AI', { exact: true })).toHaveCount(0);
    await context.close();
});

// Phase 2 (ADR 0053): Shorten, Rewrite and Fix spelling in a field's menu,
// each shown beside the old text before it replaces it, and Suggest in the
// Search engines card. The stand-in cuts at the first comma, adds the
// instruction to a rewrite, fixes "teh" and writes the search fields from
// the title and text.

test('Shorten from a field’s menu: compare, accept, marked, and the save says so', async ({ browser, baseURL }) => {
    expect(articleURL).not.toBe('');
    const { context, page } = await as(browser, baseURL, 'ivy@example.com');
    await page.goto(articleURL);
    await settle(page);
    const body = page.locator('.ProseMirror').first();
    await expect(body).toContainText('A walk along the old harbour, from the lighthouse to the fish market.');

    // By keyboard: the field's AI button, its menu, Shorten.
    const menu = page.getByRole('button', { name: 'AI for Body', exact: true });
    await menu.focus();
    await page.keyboard.press('Enter');
    const items = page.getByRole('menu', { name: 'AI for Body' });
    await expect(items.getByRole('menuitem')).toHaveText(['Shorten', 'Rewrite…', 'Fix spelling']);
    await expect(items.getByRole('menuitem', { name: 'Shorten' })).toBeFocused();
    await page.keyboard.press('Enter');

    // The compare: the text now, with what AI took out struck through, and
    // the suggestion beside it. Nothing has changed yet.
    const dialog = page.getByRole('dialog', { name: 'Shorten Body' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(/^Only this field's text is sent, to Claude Opus 5\.5\./)).toBeVisible();
    const now = dialog.getByRole('region', { name: 'Now' });
    const suggestion = dialog.getByRole('region', { name: 'Suggestion' });
    await expect(suggestion).toContainText('A walk along the old harbour.');
    await expect(now.locator('del').first()).toBeVisible();
    // The screen-reader words ("removed", "added") are placed within their
    // own side, which scrolls: placed against the dialog, a long text's
    // would stretch the dialog past its sides and give it a scrollbar.
    for (const side of [now, suggestion]) {
        expect(
            await side.evaluate((el) =>
                [...el.querySelectorAll<HTMLElement>('.sr-only')].every((s) => s.offsetParent === el),
            ),
        ).toBe(true);
    }
    await expect(body).toContainText('from the lighthouse');
    const accept = dialog.getByRole('button', { name: 'Accept', exact: true });
    await expect(accept).toBeFocused();
    await expectAccessible(page, 'the compare of a text task');
    await both(page, 'ai-shorten');

    // Enter accepts: the form has it, unsaved and marked, the cursor in it.
    await page.keyboard.press('Enter');
    await expect(dialog).toHaveCount(0);
    await expect(toasts(page).getByText('AI’s suggestion is in Body, unsaved. Review it, then save.')).toBeVisible();
    await expect(body).toHaveText('A walk along the old harbour.');
    await expect(page.getByText('Suggested by AI', { exact: true })).toHaveCount(1);
    await expect(page.getByText(/^\d+ unsaved changes?$/)).toBeVisible();
    await expectAccessible(page, 'the editor with a shortened field');
    await both(page, 'ai-shorten-accepted');

    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();
    await expect(page.getByText('Suggested by AI', { exact: true })).toHaveCount(0);
    await context.close();
});

test('Rewrite takes an instruction, and Discard leaves the field as it was', async ({ browser, baseURL }) => {
    expect(articleURL).not.toBe('');
    const { context, page } = await as(browser, baseURL, 'ivy@example.com');
    await page.goto(articleURL);
    await settle(page);
    const title = page.getByRole('textbox', { name: /^Title/ }).first();
    await expect(title).toHaveValue(articleTitle);

    // The title's menu, beside it.
    await page.getByRole('button', { name: 'AI for Title', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Rewrite…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Rewrite Title' });
    const how = dialog.getByRole('textbox', { name: 'How to rewrite it' });
    await expect(how).toBeFocused();
    await page.keyboard.type('for children');
    await page.keyboard.press('Enter');
    // What AI added is underlined, and said as "added:" to a screen reader.
    const added = dialog.getByRole('region', { name: 'Suggestion' }).locator('ins');
    await expect(added).toContainText('(rewritten for children)');
    await expect(dialog.getByRole('button', { name: 'Ask again' })).toBeVisible();
    await expectAccessible(page, 'Rewrite with an instruction');
    await both(page, 'ai-rewrite');

    await dialog.getByRole('button', { name: 'Discard' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(title).toHaveValue(articleTitle);
    await expect(page.getByText('Suggested by AI', { exact: true })).toHaveCount(0);
    await context.close();
});

test('Fix spelling and Suggest search engine fields, saved as one AI-assisted save', async ({ browser, baseURL }) => {
    expect(articleURL).not.toBe('');
    const { context, page } = await as(browser, baseURL, 'ivy@example.com');
    await page.goto(articleURL);
    await settle(page);

    // A typo, unsaved: Fix spelling sends what the form holds.
    const title = page.getByRole('textbox', { name: /^Title/ }).first();
    await title.fill(`${articleTitle} for teh family`);
    await page.getByRole('button', { name: 'AI for Title', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Fix spelling' }).click();
    const dialog = page.getByRole('dialog', { name: 'Fix spelling in Title' });
    await expect(dialog.getByRole('region', { name: 'Suggestion' }).locator('ins')).toHaveText(/the$/);
    await expect(dialog.getByRole('region', { name: 'Now' }).locator('del')).toContainText('teh');
    // The dialog has finished opening before it is pictured.
    await page.waitForTimeout(250);
    await both(page, 'ai-fix-spelling');
    await dialog.getByRole('button', { name: 'Accept', exact: true }).click();
    await expect(title).toHaveValue(`${articleTitle} for the family`);
    await expect(page.getByText('Suggested by AI', { exact: true })).toHaveCount(1);

    // Search engines: Suggest fills the title and description, both marked.
    await page.getByRole('tab', { name: /^Search engines/ }).click();
    const suggest = page.getByRole('button', { name: 'Suggest a search title and description with AI' });
    await expect(
        page.getByText(/^Sends the record's title, its main text and its address to Claude Opus 5\.5\./),
    ).toBeVisible();
    await suggest.scrollIntoViewIfNeeded();
    await both(page, 'ai-seo-suggest');
    await suggest.focus();
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText('AI filled 2 search engine fields. Review them, then save.')).toBeVisible();
    await expect(page.getByRole('textbox', { name: /^Search title/ })).toHaveValue(
        `${articleTitle} for the family: a short guide`,
    );
    await expect(page.getByRole('textbox', { name: /^Search description/ })).toHaveValue(
        'A walk along the old harbour.',
    );
    // The title Fix spelling changed is still marked too.
    await expect(page.getByText('Suggested by AI', { exact: true })).toHaveCount(3);
    await expectAccessible(page, 'Search engine fields from AI');
    await both(page, 'ai-seo');

    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByText(/Saved as v\d+/)).toBeVisible();
    await context.close();
});

test('Activity names each phase 2 task, and several in one save', async ({ page }) => {
    await page.goto('/admin/activity?ai=1');
    await settle(page);
    await expect(
        page.getByText(`Ivy Translator shortened text in ${articleTitle}`, { exact: false }).first(),
    ).toBeVisible();
    await expect(
        page.getByText('with AI: Fix spelling and Search engine fields (Claude Opus 5.5)', { exact: false }).first(),
    ).toBeVisible();
    await expectAccessible(page, 'Activity with phase 2 tasks');
});
