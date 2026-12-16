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

    // Editing a suggestion ends its mark.
    await title.focus();
    await page.keyboard.press('End');
    await page.keyboard.type(' !');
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
