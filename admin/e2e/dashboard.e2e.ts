import type { Browser } from '@playwright/test';

import { expect, shot, signInAs, test, toasts } from './fixtures';

// The customizable dashboard (ADR 0047): edit mode with the keyboard, sizes,
// the gallery, Done and reload, Reset to default, the site's default and a
// role's as a new person sees them, and the reference app's own widget.
// Each test signs in as a person of its own (global-setup.ts), so the
// shared admin's home page is not changed.
test.describe.configure({ mode: 'serial' });

function signIn(browser: Browser, baseURL: string | undefined, email: string) {
    return signInAs(browser, baseURL, email);
}

test('arrange your own dashboard, keep it, and reset it', async ({ browser, baseURL }) => {
    const { context, page } = await signIn(browser, baseURL, 'dana@example.com');
    const widgets = page.getByRole('list', { name: 'Widgets' });
    const titles = widgets.locator(':scope > li h2');
    await expect(titles.first()).toHaveText('Continue where you left off');

    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await expect(page.getByRole('region', { name: 'Editing your dashboard.' })).toBeVisible();

    // Alt and an arrow on a focused widget moves it, and says so.
    const chart = page.getByRole('group', { name: /^Content activity,/ });
    await chart.focus();
    await page.keyboard.press('Alt+ArrowUp');
    await expect(page.getByText('Moved Content activity to position 1 of 9.')).toBeAttached();
    await expect(chart).toBeFocused();
    await expect(chart).toHaveAccessibleName('Content activity, Wide, 1 of 9');

    // The buttons do the same; focus stays on the button.
    const later = page.getByRole('button', { name: 'Move Top contributors later' });
    await later.click();
    await expect(page.getByText('Moved Top contributors to position 7 of 9.')).toBeAttached();
    await expect(later).toBeFocused();

    // A size from the widget's own list.
    await page.getByRole('combobox', { name: 'Size of Needs attention' }).selectOption('medium');
    await expect(page.getByText('Needs attention is now Medium.')).toBeAttached();

    // Remove one: focus goes to the next.
    await page.getByRole('button', { name: 'Remove Media library' }).click();
    await expect(page.getByText('Removed Media library.')).toBeAttached();

    // Add a note from the gallery, which names and describes each widget.
    await page.getByRole('button', { name: 'Add widget' }).click();
    const gallery = page.getByRole('dialog', { name: 'Add a widget' });
    await expect(gallery.getByText('A button for each collection you may create records in.')).toBeVisible();
    await expect(gallery.getByText('On the dashboard').first()).toBeVisible();
    await gallery.getByRole('button', { name: 'Add Note' }).click();
    const settings = page.getByRole('dialog', { name: 'Add Note' });
    await settings.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(settings.getByText('Text is required.')).toBeVisible();
    await settings.getByRole('textbox', { name: /^Text/ }).fill('Style guide is here.');
    await settings.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(page.getByText('Added Note.')).toBeAttached();
    await expect(page.getByRole('group', { name: /^Note,/ })).toBeFocused();

    await page.getByRole('button', { name: 'Done' }).click();
    await expect(toasts(page).getByText('Your dashboard was saved.')).toBeVisible();
    await expect(page.getByRole('region', { name: 'Editing your dashboard.' })).toBeHidden();

    const saved = [
        'Content activity',
        'Continue where you left off',
        'Coming up',
        'Publishing pipeline',
        'Needs attention',
        'Recent activity',
        'Top contributors',
        'Collections',
        'Note',
    ];
    await expect(titles).toHaveText(saved);
    await expect(page.getByText('Style guide is here.')).toBeVisible();

    // It is kept on the server.
    await page.reload();
    await expect(titles).toHaveText(saved);
    await expect(page.getByRole('heading', { name: 'Media library' })).toHaveCount(0);

    // Cancel puts back what was there.
    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await page.getByRole('button', { name: 'Remove Note' }).click();
    await page.getByRole('button', { name: 'Cancel' }).click();
    await expect(titles).toHaveText(saved);

    // Reset to default.
    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await page.getByRole('button', { name: 'Reset to default' }).click();
    await page
        .getByRole('dialog', { name: 'Reset your dashboard?' })
        .getByRole('button', { name: 'Reset to default' })
        .click();
    await expect(toasts(page).getByText('Your dashboard is back to the default.')).toBeVisible();
    await expect(titles.first()).toHaveText('Continue where you left off');
    await expect(page.getByRole('heading', { name: 'Media library' })).toBeVisible();
    await context.close();
});

test('an administrator sets the default, and a new person sees it', async ({ browser, baseURL }) => {
    const { context, page } = await signIn(browser, baseURL, 'dana@example.com');
    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await page.getByRole('button', { name: 'Edit the default' }).click();
    await expect(page.getByRole('heading', { name: 'Default dashboard', level: 1 })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Editing the default dashboard.' })).toBeVisible();

    // Pannier's default with a note on top, so other tests' home pages keep
    // their cards while this one runs.
    await page.getByRole('button', { name: 'Add widget' }).click();
    await page.getByRole('dialog', { name: 'Add a widget' }).getByRole('button', { name: 'Add Note' }).click();
    const settings = page.getByRole('dialog', { name: 'Add Note' });
    await settings.getByLabel('Title').fill('Before you write');
    await settings.getByRole('textbox', { name: /^Text/ }).fill('Read the style guide first.');
    await settings.getByLabel('Link', { exact: true }).fill('/admin/collections/pages');
    await settings.getByLabel('Link text').fill('Style guide');
    await settings.getByRole('button', { name: 'Add', exact: true }).click();
    const note = page.getByRole('group', { name: /^Note,/ });
    for (let i = 0; i < 9; i++) {
        await note.focus();
        await page.keyboard.press('Alt+ArrowUp');
    }
    await expect(note).toHaveAccessibleName('Note, Small, 1 of 10');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(toasts(page).getByText('The default dashboard was saved.')).toBeVisible();

    // Someone who never arranged their own sees it.
    const dex = await signIn(browser, baseURL, 'dex@example.com');
    await expect(dex.page.getByRole('heading', { name: 'Before you write' })).toBeVisible();
    await expect(dex.page.getByText('Read the style guide first.')).toBeVisible();
    await expect(dex.page.getByRole('link', { name: 'Style guide', exact: true })).toHaveAttribute(
        'href',
        '/admin/collections/pages',
    );
    // An editor may not change the default.
    await dex.page.getByRole('button', { name: 'Edit dashboard' }).click();
    await expect(dex.page.getByRole('button', { name: 'Edit the default' })).toHaveCount(0);
    await dex.context.close();

    // Back to the built-in one.
    await page.goto('/admin/?layout=default');
    await page.getByRole('button', { name: 'Reset to built-in' }).click();
    await page
        .getByRole('dialog', { name: 'Reset the default dashboard?' })
        .getByRole('button', { name: 'Reset to built-in' })
        .click();
    await expect(toasts(page).getByText('The default dashboard is back to the built-in one.')).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Before you write' })).toHaveCount(0);
    await context.close();
});

test("a role's default, as a person with that role sees it, with the app's own widget", async ({
    browser,
    baseURL,
}) => {
    const { context, page } = await signIn(browser, baseURL, 'dana@example.com');
    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await page.getByRole('button', { name: 'Edit the default' }).click();
    await expect(page.getByRole('heading', { name: 'Default dashboard', level: 1 })).toBeVisible();

    // The role picker: the site's default, or a role's.
    const picker = page.getByRole('combobox', { name: 'Default for' });
    await expect(picker).toHaveValue('');
    await picker.selectOption({ label: 'Dashboard reader' });
    await page.waitForURL(/role=dashreader/);
    await expect(
        page.getByRole('heading', { name: 'Default dashboard of the Dashboard reader role', level: 1 }),
    ).toBeVisible();
    const region = page.getByRole('region', { name: 'Editing the default of the Dashboard reader role.' });
    await expect(region).toBeVisible();
    await expect(page.getByRole('combobox', { name: 'Default for' })).toHaveValue('dashreader');
    // Nothing saved for the role yet: nothing to reset.
    await expect(page.getByRole('button', { name: 'Reset to site default' })).toHaveCount(0);
    await shot(page, 'role-picker', region);

    // The reference app's widget (app/content/widgets.go) comes from the
    // gallery like Pannier's own, with its setting.
    await page.getByRole('button', { name: 'Add widget' }).click();
    const gallery = page.getByRole('dialog', { name: 'Add a widget' });
    await expect(gallery.getByText('The newest articles readers of the site can see')).toBeVisible();
    await gallery.getByRole('button', { name: 'Add Recently published' }).click();
    const settings = page.getByRole('dialog', { name: 'Add Recently published' });
    await settings.getByRole('spinbutton', { name: 'How many' }).fill('3');
    await settings.getByRole('button', { name: 'Add', exact: true }).click();
    const added = page.getByRole('group', { name: /^Recently published,/ });
    await expect(added).toBeFocused();
    for (let i = 0; i < 9; i++) {
        await page.keyboard.press('Alt+ArrowUp');
    }
    await expect(added).toHaveAccessibleName('Recently published, Small, 1 of 10');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(toasts(page).getByText('The default dashboard of the Dashboard reader role was saved.')).toBeVisible();

    // Dora has that role: her home starts from it, with the widget's list
    // drawn by the admin.
    const dora = await signIn(browser, baseURL, 'dora@example.com');
    const card = dora.page.getByRole('region', { name: 'Recently published' });
    await expect(card).toBeVisible();
    // The newest articles, which other tests (Compare with live, releases)
    // publish too, so not a particular one.
    await expect(card.getByRole('link', { name: /^(?!All articles \()/ }).first()).toHaveAttribute(
        'href',
        /\/admin\/collections\/articles\/[0-9a-f-]{36}/,
    );
    await expect(card.getByRole('link', { name: /^All articles \(\d+\)$/ })).toBeVisible();
    await shot(dora.page, 'developer-widget', card);
    await shot(dora.page, 'role-default-home');
    // Reset to default is for her own layout, which she has none of.
    await dora.page.getByRole('button', { name: 'Edit dashboard' }).click();
    await expect(dora.page.getByRole('button', { name: 'Reset to default' })).toHaveCount(0);
    await dora.context.close();

    // An editor does not have that role, so does not see it.
    const dex = await signIn(browser, baseURL, 'dex@example.com');
    await expect(dex.page.getByRole('list', { name: 'Widgets' })).toBeVisible();
    await expect(dex.page.getByRole('heading', { name: 'Recently published' })).toHaveCount(0);
    await dex.context.close();

    // Back to the site's default for the role.
    await page.goto('/admin/?layout=default&role=dashreader');
    await page.getByRole('button', { name: 'Reset to site default' }).click();
    await page
        .getByRole('dialog', { name: 'Reset the default of the Dashboard reader role?' })
        .getByRole('button', { name: 'Reset to site default' })
        .click();
    await expect(
        toasts(page).getByText("The Dashboard reader role starts from the site's default dashboard again."),
    ).toBeVisible();
    await context.close();
});
