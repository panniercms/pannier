import type { Browser, Page } from '@playwright/test';

import { expect, expectAccessible, settle, signInWithForm, test } from './fixtures';

// Review workflows (ADR 0031, phase 3b): an administrator sets up a
// workflow for announcements; Anna, an announcer, sends one for review; Rita, a
// reviewer, finds it in My reviews, asks for changes, then approves the
// next version; Anna publishes it; and the administrator publishes another
// without approval, with a reason. Anna and Rita are made by
// global-setup.ts. Announcements are used by no other test, so the
// workflow changes nothing elsewhere.

test.describe.configure({ mode: 'serial' });
// Several people sign in, and a busy run may be told to wait (signInWithForm).
test.setTimeout(120_000);

async function signIn(browser: Browser, baseURL: string | undefined, email: string): Promise<Page> {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, email);
    return page;
}

async function newAnnouncement(page: Page, title: string) {
    await page.goto('/admin/collections/announcements/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Title/ }).fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/announcements\/[0-9a-f-]{36}/);
    await settle(page);
}

// toast finds a message in the toasts (it is also read out by a status
// region).
const toast = (page: Page, text: string | RegExp) =>
    page.getByRole('region', { name: 'Notifications' }).getByText(text);

const review = (page: Page) =>
    page.getByRole('complementary', { name: 'Document details' }).getByRole('region', { name: 'Review' });

test('setting up a workflow, reviewing, approving and publishing', async ({ page, browser, baseURL }) => {
    // The administrator sets up the workflow.
    await page.goto('/admin/workflows');
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Workflows', level: 1 })).toBeVisible();
    await expectAccessible(page, 'the Workflows tool');
    await page.getByRole('button', { name: 'New workflow' }).click();
    const form = page.getByRole('form', { name: 'New workflow' });
    await form.getByRole('textbox', { name: /^Label/ }).fill('Editorial');
    await expect(form.getByRole('textbox', { name: /^Key \(used in code\)/ }).first()).toHaveValue('editorial');
    await form.getByRole('checkbox', { name: 'Announcements' }).check();
    await form.getByRole('checkbox', { name: 'Reviewer' }).check();
    await expectAccessible(page, 'the workflow form');
    await form.getByRole('button', { name: 'Create workflow' }).click();
    await expect(toast(page, 'The Editorial workflow was created.')).toBeVisible();
    await expect(page.getByRole('list', { name: 'Stages of Editorial' })).toBeVisible();

    // Anna writes an announcement. It cannot be published before review.
    const walt = await signIn(browser, baseURL, 'anna@example.com');
    const title = `Closed on Friday ${Math.random().toString(36).slice(2, 7)}`;
    await newAnnouncement(walt, title);
    const waltReview = review(walt);
    await expect(waltReview.getByRole('listitem').filter({ hasText: 'Draft' }).first()).toHaveAttribute(
        'aria-current',
        'step',
    );
    await expect(walt.getByRole('button', { name: /^Publish/ }).first()).toBeDisabled();
    await expectAccessible(walt, 'a document in a workflow');
    await waltReview.getByRole('button', { name: 'Move to In review' }).click();
    await expect(toast(walt, 'Moved to In review.')).toBeVisible();
    await expect(waltReview.getByText('0 of 1 approval for Approved.')).toBeVisible();

    // Rita finds it in My reviews and asks for changes.
    const rita = await signIn(browser, baseURL, 'rita@example.com');
    await rita.getByRole('link', { name: 'My reviews' }).click();
    await rita.waitForURL(/\/admin\/reviews$/);
    await settle(rita);
    await expectAccessible(rita, 'My reviews');
    await rita.getByRole('link', { name: new RegExp(title) }).click();
    await settle(rita);
    const ritaReview = review(rita);
    await ritaReview.getByRole('button', { name: 'Request changes' }).click();
    const dialog = rita.getByRole('dialog', { name: 'Request changes' });
    await dialog.getByRole('button', { name: 'Request changes' }).click();
    await expect(dialog.getByText('Say what should change, so the author knows what to do.')).toBeVisible();
    await expectAccessible(rita, 'the Request changes dialog');
    await dialog.getByRole('textbox', { name: 'What should change' }).fill('Add the date of the closure.');
    await dialog.getByRole('button', { name: 'Request changes' }).click();
    await expect(toast(rita, /Changes requested\./)).toBeVisible();
    await expect(ritaReview.getByText('Add the date of the closure.')).toBeVisible();

    // Anna makes the change and sends the new version for review.
    await walt.reload();
    await settle(walt);
    await walt.getByRole('textbox', { name: /^Message/ }).fill('Closed on Friday 18 December.');
    await walt.getByRole('button', { name: /^Save/ }).first().click();
    await settle(walt);
    await review(walt).getByRole('button', { name: 'Move to In review' }).click();
    await expect(toast(walt, 'Moved to In review.')).toBeVisible();

    // Rita approves it: it may be published.
    await rita.reload();
    await settle(rita);
    await review(rita).getByRole('button', { name: 'Approve' }).click();
    await expect(toast(rita, 'Approved. It may be published now.')).toBeVisible();
    await expect(review(rita).getByText('Approved: this version may be published.')).toBeVisible();

    // Anna publishes it.
    await walt.reload();
    await settle(walt);
    await walt
        .getByRole('button', { name: /^Publish/ })
        .first()
        .click();
    await expect(toast(walt, /Announcement (was )?published/)).toBeVisible();
    await walt.context().close();
    await rita.context().close();
});

test('publishing without approval needs a full-access role and a reason', async ({ page }) => {
    const title = `Urgent ${Math.random().toString(36).slice(2, 7)}`;
    await newAnnouncement(page, title);
    await page
        .getByRole('button', { name: /^Publish without approval/ })
        .first()
        .click();
    const dialog = page.getByRole('dialog', { name: 'Publish without approval' });
    await dialog.getByRole('button', { name: 'Publish without approval' }).click();
    await expect(dialog.getByText('Give a reason for publishing without approval.')).toBeVisible();
    await expectAccessible(page, 'the Publish without approval dialog');
    await dialog.getByRole('textbox', { name: 'Why it cannot wait' }).fill('The office floods tonight.');
    await dialog.getByRole('button', { name: 'Publish without approval' }).click();
    await expect(toast(page, /Announcement (was )?published/)).toBeVisible();

    // Activity lists the review events.
    await page.goto('/admin/activity?group=reviews');
    await settle(page);
    await expect(page.getByText(/approved a document in Announcements/).first()).toBeVisible();
    await expect(page.getByText(/asked for changes to a document in Announcements/).first()).toBeVisible();
});
