import type { Browser, Page } from '@playwright/test';

import { expect, expectAccessible, settle, signInWithForm, test } from './fixtures';

// Own records in the editor (ADR 0043, the follow-ups to phase 2). Wendy
// Writer (global-setup.ts) reads only her own authors and pages, and only
// her own articles' drafts. A related record she cannot open has no Open
// button; the mention picker offers only people who can read this very
// document; and the page tree shows a placeholder for a parent she cannot
// open, so her page keeps its place under it.

const unique = () => Math.random().toString(36).slice(2, 7);

async function signInAs(browser: Browser, baseURL: string | undefined, email: string): Promise<Page> {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, email);
    return page;
}

async function newArticle(page: Page, title: string): Promise<string> {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    return new URL(page.url()).pathname;
}

// mentionable types "@Writer" in a new conversation about the slug and
// returns the picker's list.
async function mentionWriters(page: Page) {
    await page.getByRole('textbox', { name: /^Slug/ }).focus();
    await page.keyboard.press('ControlOrMeta+Alt+KeyM');
    const rail = page.getByRole('complementary', { name: 'Document details' });
    const text = rail.getByRole('textbox', { name: 'Comment', exact: true });
    await expect(text).toBeFocused();
    await text.pressSequentially('@Writer');
    const list = rail.getByRole('listbox', { name: 'People to mention' });
    // Walt, an editor, may read every article: the list has loaded.
    await expect(list.getByRole('option', { name: 'Walt Writer' })).toBeVisible();
    return list;
}

test('a related record she cannot open has no Open button', async ({ page, browser, baseURL }) => {
    // A published article of the seed's, by Ada Lovelace, whose author
    // record belongs to nobody. Wendy's table lists only her own drafts, so
    // the administrator finds it.
    await page.goto('/admin/collections/articles');
    await settle(page);
    await page
        .getByRole('link', { name: /Notes on the Analytical Engine/ })
        .first()
        .click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    const article = new URL(page.url()).pathname;

    const wendy = await signInAs(browser, baseURL, 'wendy@example.com');
    // Authors, which she reads only her own of, is in her Content list.
    await wendy.goto('/admin/collections/articles');
    await settle(wendy);
    await expect(
        wendy.getByRole('navigation', { name: 'Content', exact: true }).getByRole('link', { name: /^Authors/ }),
    ).toBeVisible();
    await wendy.goto(article);
    await settle(wendy);
    // Ada Lovelace is not hers: the author is named so, with nothing to
    // open, and the keyboard passes no Open button by.
    const author = wendy.getByRole('button', { name: /^Author/ }).first();
    await expect(author).toContainText('A record you cannot open');
    await expect(wendy.getByRole('link', { name: 'Open the related author' })).toHaveCount(0);
    await expect(wendy.getByTitle('You cannot open this record.')).toBeVisible();
    await expectAccessible(wendy, 'a relation to a record the reader cannot open');
    await wendy.context().close();
});

test('the mention picker offers only people who can read this document', async ({ page, browser, baseURL }) => {
    const tag = unique();
    // An article of the administrator's: Wendy may not read its draft.
    await newArticle(page, `Mentions ${tag}`);
    let list = await mentionWriters(page);
    await expect(list.getByRole('option', { name: 'Wendy Writer' })).toHaveCount(0);
    await expectAccessible(page, 'the mention picker without someone who cannot read the document');

    // Her own article: she is offered.
    const wendy = await signInAs(browser, baseURL, 'wendy@example.com');
    const hers = await newArticle(wendy, `Wendy's ${tag}`);
    await wendy.context().close();
    await page.goto(hers);
    await settle(page);
    list = await mentionWriters(page);
    await expect(list.getByRole('option', { name: 'Wendy Writer' })).toBeVisible();
});

test('a page under a parent she cannot open keeps its place in the tree', async ({ page, browser, baseURL }) => {
    const tag = unique();
    // About, from the seed, belongs to nobody: Wendy cannot open it.
    const tree = await page.request.get('/admin/collections/pages/tree', { headers: { Accept: 'application/json' } });
    const about = ((await tree.json()) as { nodes: { id: string; title: string }[] }).nodes.find(
        (n) => n.title === 'About',
    );
    expect(about).toBeTruthy();

    const wendy = await signInAs(browser, baseURL, 'wendy@example.com');
    // "Add inside" needs a parent she can open; a prefilled parent is
    // only an ID, and the save checks it as always.
    await wendy.goto(`/admin/collections/pages/new?${new URLSearchParams({ 'prefill[parent]': about!.id })}`);
    await settle(wendy);
    const title = `Wendy's page ${tag}`;
    await wendy
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await wendy.getByRole('button', { name: /^(Save|Create|Create draft)$/ }).click();
    await wendy.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    await settle(wendy);
    // In her editor, the parent is one she cannot open.
    await expect(wendy.getByText('A record you cannot open').first()).toBeVisible();
    await expect(wendy.getByRole('link', { name: /^Open the related parent/ })).toHaveCount(0);

    await wendy.goto('/admin/collections/pages');
    const placeholder = wendy.getByRole('treeitem', { name: /^A page you cannot open/ });
    await expect(placeholder).toBeVisible();
    await expect(placeholder).toHaveAttribute('aria-level', '1');
    await expect(placeholder).toContainText('Pages of yours are inside it');
    await expect(placeholder.getByRole('link')).toHaveCount(0);
    await expect(wendy.getByRole('treeitem', { name: /^About\b/ })).toHaveCount(0);
    // The keyboard opens it like any page; Enter opens it too, never a page
    // that is not found.
    await placeholder.focus();
    await wendy.keyboard.press('ArrowRight');
    await expect(placeholder).toHaveAttribute('aria-expanded', 'true');
    const mine = wendy.getByRole('treeitem', { name: new RegExp(`^${title}`) });
    await expect(mine).toHaveAttribute('aria-level', '2');
    await expect(wendy.getByRole('treeitem', { name: /^Team\b/ })).toHaveCount(0);
    await wendy.keyboard.press('Enter');
    await expect(placeholder).toHaveAttribute('aria-expanded', 'false');
    await expect(wendy).toHaveURL(/\/admin\/collections\/pages$/);
    // Nothing in the toolbar acts on it.
    await expect(wendy.getByRole('button', { name: /^Move A page you cannot open/ })).toHaveCount(0);
    await expectAccessible(wendy, 'the page tree with a placeholder for a parent the reader cannot open');
    await wendy.context().close();
});
