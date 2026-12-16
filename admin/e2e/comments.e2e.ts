import type { Page } from '@playwright/test';

import { bell, expect, expectAccessible, openNotifications, settle, signInWithForm, test } from './fixtures';

// Comments (ADR 0031, phase 3a): a conversation about a field, started from
// the keyboard, with a mention picked from the list; a reply; resolving;
// and the notification the mentioned person gets, which leads back to the
// conversation. Nora, an editor, is made by global-setup.ts.

const unique = () => Math.random().toString(36).slice(2, 7);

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

test('commenting on a field, mentioning, replying and resolving', async ({ page, browser, baseURL }) => {
    const tag = unique();
    const title = `Comments ${tag}`;
    await newArticle(page, title);

    // ⌘⌥M (Ctrl+Alt+M) in a field starts a conversation about it.
    const slug = page.getByRole('textbox', { name: /^Slug/ });
    await slug.focus();
    await page.keyboard.press('ControlOrMeta+Alt+KeyM');
    const rail = page.getByRole('complementary', { name: 'Document details' });
    await expect(rail.getByRole('tab', { name: 'Comments' })).toHaveAttribute('aria-selected', 'true');
    await expect(rail.getByRole('combobox', { name: 'About' })).toHaveValue('slug');
    const text = rail.getByRole('textbox', { name: 'Comment', exact: true });
    await expect(text).toBeFocused();

    // "@" offers the people who may read the article; Enter takes one.
    await text.pressSequentially('Is this short enough? @No');
    const option = rail.getByRole('option', { name: 'Nora' });
    await expect(option).toBeVisible();
    await expect(text).toHaveAttribute('aria-activedescendant', /.+/);
    await page.keyboard.press('Enter');
    await expect(text).toHaveValue('Is this short enough? @Nora ');
    await text.pressSequentially('what do you think?');
    await page.keyboard.press('ControlOrMeta+Enter');

    const thread = rail.getByRole('article', { name: 'About Slug' });
    await expect(thread).toBeVisible();
    await expect(thread.getByText('@Nora')).toBeVisible();
    // The field shows its count, which the keyboard reaches.
    const marker = page.getByRole('button', { name: '1 open comment on Slug' });
    await expect(marker).toBeVisible();
    await expect(rail.getByRole('tab', { name: 'Comments 1 open' })).toBeVisible();
    await expectAccessible(page, 'the document with a conversation about a field');

    // A reply.
    await thread.getByRole('button', { name: 'Reply' }).click();
    const reply = thread.getByRole('textbox', { name: 'Reply' });
    await expect(reply).toBeFocused();
    await reply.fill('Shortened it.');
    await thread.getByRole('button', { name: 'Reply', exact: true }).last().click();
    await expect(thread.getByText('Shortened it.')).toBeVisible();

    // Resolving moves it to Resolved and takes the field's count away.
    await thread.getByRole('button', { name: 'Resolve' }).click();
    await expect(marker).toBeHidden();
    await expect(rail.getByRole('button', { name: 'Open (0)' })).toHaveAttribute('aria-pressed', 'true');
    await rail.getByRole('button', { name: 'Resolved (1)' }).click();
    await expect(rail.getByRole('article', { name: 'About Slug' }).getByText(/Resolved by E2E Admin/)).toBeVisible();
    await expectAccessible(page, 'resolved conversations');

    // Nora is told, and the notification opens the conversation.
    const nora = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const her = await nora.newPage();
    await signInWithForm(her, 'nora@example.com');
    await expect(bell(her)).toHaveAccessibleName(/^Notifications, \d+ unread$/);
    const panel = await openNotifications(her);
    const item = panel.getByRole('link', { name: new RegExp(`E2E Admin mentioned you in a comment on ${title}`) });
    await expect(item).toBeVisible();
    await expectAccessible(her, 'the notifications panel with a mention');
    await item.click();
    await her.waitForURL(/\?comment=/);
    const herRail = her.getByRole('complementary', { name: 'Document details' });
    await expect(herRail.getByRole('tab', { name: 'Comments' })).toHaveAttribute('aria-selected', 'true');
    await expect(herRail.getByRole('article', { name: 'About Slug' })).toBeFocused();
    await nora.close();
});

test('a field’s count opens its conversations, and Go to the field comes back', async ({ page }) => {
    const tag = unique();
    await newArticle(page, `Counts ${tag}`);
    const rail = page.getByRole('complementary', { name: 'Document details' });
    await rail.getByRole('tab', { name: 'Comments' }).click();
    await rail.getByRole('combobox', { name: 'About' }).selectOption({ label: 'About Slug' });
    await rail.getByRole('textbox', { name: 'Comment', exact: true }).fill('Check the slug.');
    await rail.getByRole('button', { name: 'Comment', exact: true }).click();
    const thread = rail.getByRole('article', { name: 'About Slug' });
    await expect(thread).toBeVisible();

    await rail.getByRole('tab', { name: 'Details' }).click();
    await page.getByRole('button', { name: '1 open comment on Slug' }).click();
    await expect(rail.getByRole('tab', { name: /Comments/ })).toHaveAttribute('aria-selected', 'true');
    await expect(thread).toBeFocused();
    await thread.getByRole('button', { name: 'About Slug' }).click();
    await expect(page.getByRole('textbox', { name: /^Slug/ })).toBeFocused();
});
