import type { Page } from '@playwright/test';

import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Releases (ADR 0031, section 3): the administrator makes a release, adds
// two articles to it from their editor, resolves a conflict (one was
// published outside the release since), publishes the release as a whole,
// reverts it, schedules it and unschedules it. Other tests create articles
// too, so everything is found by its own title.

test.describe.configure({ mode: 'serial' });

const unique = () => Math.random().toString(36).slice(2, 7);

async function newArticle(page: Page, title: string): Promise<string> {
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    return page.url();
}

const releasesRail = (page: Page) =>
    page.getByRole('complementary', { name: 'Document details' }).getByRole('region', { name: 'Releases' });

async function addToRelease(page: Page, release: string) {
    await releasesRail(page).getByRole('button', { name: 'Add to release…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Add to release' });
    await dialog.getByRole('radio', { name: release }).check();
    await dialog.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(toasts(page).getByText(`Added to “${release}”.`)).toBeVisible();
}

test('making a release, adding documents, a conflict, publishing, reverting and scheduling', async ({ page }) => {
    const tag = unique();
    const release = `Spring launch ${tag}`;

    // The Releases tool, empty or not, and a new release.
    await page.goto('/admin/releases');
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Releases', level: 1 })).toBeVisible();
    await expectAccessible(page, 'the Releases tool');
    await page.getByRole('button', { name: 'New release' }).click();
    const create = page.getByRole('dialog', { name: 'New release' });
    await create.getByRole('button', { name: 'Create release' }).click();
    await expect(create.getByText('Give the release a title.')).toBeVisible();
    await expectAccessible(page, 'the New release dialog');
    await create.getByRole('textbox', { name: /^Title/ }).fill(release);
    await create.getByRole('button', { name: 'Create release' }).click();
    await page.waitForURL(/\/admin\/releases\/[0-9a-f-]{36}$/);
    const releaseURL = page.url();
    await expect(
        toasts(page).getByText(`Release “${release}” created. Add documents from their editor.`),
    ).toBeVisible();
    await expect(page.getByText('No documents in this release')).toBeVisible();
    await expectAccessible(page, 'an empty release');

    // Two articles, added from their editor; the second is live already.
    const fresh = `Fresh ${tag}`;
    await newArticle(page, fresh);
    await expectAccessible(page, 'the editor with its Releases section');
    await addToRelease(page, release);
    await expect(releasesRail(page).getByRole('link', { name: release })).toBeVisible();

    const live = `Live ${tag}`;
    const liveURL = await newArticle(page, live);
    await page
        .getByRole('button', { name: /^Publish/ })
        .first()
        .click();
    await expect(toasts(page).getByText(/Article (was )?published/)).toBeVisible();
    await page.reload();
    await settle(page);
    await addToRelease(page, release);

    // Published again outside the release: a conflict.
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`${live} (hotfix)`);
    await page.getByRole('button', { name: /^Save/ }).first().click();
    await settle(page);
    await page.goto(liveURL);
    await settle(page);
    await page
        .getByRole('button', { name: /^Publish/ })
        .first()
        .click();
    await expect(toasts(page).getByText(/Article (was )?published/)).toBeVisible();

    await page.goto(releaseURL);
    await settle(page);
    const items = page.getByRole('region', { name: /^Documents/ });
    await expect(items.getByRole('link', { name: fresh })).toBeVisible();
    await expect(items.getByText('Conflict')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Publish release' })).toBeDisabled();
    await expectAccessible(page, 'a release with a conflict');
    await items.getByRole('button', { name: 'Keep release version' }).click();
    await expect(
        toasts(page).getByText('The release keeps its version; it will overwrite what is live.'),
    ).toBeVisible();

    // Publish the release as a whole.
    await page.getByRole('button', { name: 'Publish release' }).click();
    const confirm = page.getByRole('dialog', { name: `Publish “${release}”?` });
    await expectAccessible(page, 'the Publish release dialog');
    await confirm.getByRole('button', { name: 'Publish release' }).click();
    await expect(toasts(page).getByText(`“${release}” is published: 2 documents changed.`)).toBeVisible();
    await expect(page.getByText('Published', { exact: true }).first()).toBeVisible();

    // Revert it: the fresh article is a draft again.
    await page.getByRole('button', { name: 'Revert' }).click();
    const revert = page.getByRole('dialog', { name: `Revert “${release}”?` });
    await expectAccessible(page, 'the Revert dialog');
    await revert.getByRole('button', { name: 'Revert' }).click();
    await expect(toasts(page).getByText(`“${release}” is reverted.`)).toBeVisible();

    // Schedule it, then take the schedule back.
    await page.getByRole('button', { name: 'Schedule' }).click();
    const schedule = page.getByRole('dialog', { name: 'Schedule the release' });
    const when = new Date(Date.now() + 24 * 60 * 60 * 1000);
    const pad = (n: number) => String(n).padStart(2, '0');
    await schedule
        .getByLabel('Publish on')
        .fill(
            `${when.getFullYear()}-${pad(when.getMonth() + 1)}-${pad(when.getDate())}T${pad(when.getHours())}:${pad(when.getMinutes())}`,
        );
    await expectAccessible(page, 'the Schedule dialog');
    await schedule.getByRole('button', { name: 'Schedule' }).click();
    await expect(toasts(page).getByText(`“${release}” is scheduled.`)).toBeVisible();
    await page.getByRole('button', { name: 'Unschedule' }).click();
    await expect(toasts(page).getByText(`“${release}” is no longer scheduled.`)).toBeVisible();

    // Activity lists the release's changes.
    await page.goto('/admin/activity?group=reviews');
    await settle(page);
    await expect(page.getByText(new RegExp(`published the release ${release}`)).first()).toBeVisible();
});

test('the Releases tool works from the keyboard', async ({ page }) => {
    const release = `Keyboard ${unique()}`;
    await page.goto('/admin/releases');
    await settle(page);
    const button = page.getByRole('button', { name: 'New release' });
    await button.focus();
    await page.keyboard.press('Enter');
    const create = page.getByRole('dialog', { name: 'New release' });
    await expect(create.getByRole('textbox', { name: /^Title/ })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(create).toBeHidden();
    await expect(button).toBeFocused();
    // The dialog's close event comes a moment after Escape.
    await page.waitForTimeout(200);
    await button.press('Enter');
    await expect(create.getByRole('textbox', { name: /^Title/ })).toBeFocused();
    await page.keyboard.type(release);
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/releases\/[0-9a-f-]{36}$/);
    await settle(page);
    await page.goto('/admin/releases');
    await settle(page);
    const link = page.getByRole('link', { name: new RegExp(release) });
    await link.focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(/\/admin\/releases\/[0-9a-f-]{36}$/);
    await expect(page.getByRole('heading', { name: new RegExp(release), level: 1 })).toBeVisible();
});
