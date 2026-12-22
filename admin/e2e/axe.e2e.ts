import {
    account,
    bell,
    admin,
    confirmIfAsked,
    expect,
    expectAccessible,
    openNotifications,
    setPreviewChoices,
    signInAs,
    signInWithForm,
    test,
} from './fixtures';
import { changedArticle } from './drafts';
import { importedCalendar, newReservation, newRoom, timeline } from './reservations';

// axe with the WCAG 2.2 AA tags on every screen docs/accessibility.md
// lists. The projects in playwright.config.ts run this file in the light
// theme, the dark theme, and 320 CSS px wide.

test.describe('signed out', () => {
    test.use({ storageState: { cookies: [], origins: [] } });

    // The public form of ADR 0034, with its errors shown.
    test('the public contact form with errors', async ({ page }) => {
        await page.goto('/pages/contact');
        await page.getByRole('button', { name: 'Send message' }).click();
        await expect(page.getByRole('heading', { name: 'There is a problem' })).toBeVisible();
        await expectAccessible(page, 'the public contact form with errors');
    });

    // A role that requires two-step sign-in sends Gwen, who has none, to
    // set it up (ADR 0038, note of 2026-12-11).
    test('setting up a required second factor', async ({ page }) => {
        await signInWithForm(page, 'gwen@example.com', '**/admin/two-factor/required');
        await expect(page.getByRole('heading', { level: 1, name: 'Set up two-step sign-in' })).toBeVisible();
        await expectAccessible(page, 'setting up a required second factor');
        await page.getByRole('button', { name: 'Set up an authenticator app' }).click();
        await expect(page.getByTestId('totp-secret')).toBeVisible();
        await expectAccessible(page, 'setting up a required authenticator app');
    });

    test('sign-in', async ({ page }) => {
        await page.goto('/admin/login');
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
        await expectAccessible(page, 'sign-in');
    });
});

const screens: [name: string, path: string][] = [
    ['Home', '/admin/'],
    ['a collection table', '/admin/collections/articles'],
    ['a page tree', '/admin/collections/pages'],
    ['a new redirect', '/admin/collections/redirects/new'],
    // The redirects' log of missing pages (ADR 0033), which global-setup.ts
    // seeds, hostile paths included.
    ['missing pages', '/admin/collections/redirects/missing'],
    // A data collection (ADR 0050): its table, and a new record with the
    // reference Pannier fills shown read-only.
    ['a data collection table', '/admin/collections/reservations'],
    ['a new reservation', '/admin/collections/reservations/new'],
    // Its timeline (ADR 0050, phase 3): the grid, or the day's agenda when
    // narrow.
    ['a timeline', '/admin/collections/reservations?view=timeline'],
    // Its calendar sync (ADR 0050, phase 4): feeds and imported calendars.
    ['calendar sync', '/admin/collections/reservations/calendar-sync'],
    // The site strings (ADR 0040) on the string translation screen (ADR
    // 0046), in English, where each shows its default from Go.
    ['the site strings', '/admin/strings?locale=en'],
    ['Media', '/admin/media'],
    ['Users', '/admin/users'],
    ['Roles', '/admin/roles'],
    // A role, with "Require two-step sign-in" on (ADR 0038, note of 2026-12-11).
    ['a role', '/admin/roles/guarded'],
    ['Activity', '/admin/activity'],
    ['Account', '/admin/account'],
    ['Notifications', '/admin/notifications?filter=all'],
    // Review workflows (ADR 0031, phase 3b): the tool and My reviews.
    ['Workflows', '/admin/workflows'],
    ['My reviews', '/admin/reviews'],
    // Settings → Webhooks (ADR 0045, phase 2).
    ['Webhooks', '/admin/webhooks'],
    // Settings → Jobs (ADR 0050, section 6): queued, failed, processes.
    ['Jobs', '/admin/jobs'],
    ['Jobs, Failed', '/admin/jobs?tab=failed'],
    ['Jobs, Processes', '/admin/jobs?tab=processes'],
    // The Mail tool's backup connection and alerts (ADR 0035, phase 3). The
    // Domain check reads DNS, so mail-alerts.e2e.ts checks it with a fake
    // answer.
    ['the Mail tool, Backup connection', '/admin/mail/backup'],
    ['the Mail tool, Alerts', '/admin/mail/alerts'],
];

for (const [name, path] of screens) {
    test(name, async ({ page }) => {
        await page.goto(path);
        await expect(page.locator('main')).toBeVisible();
        await expectAccessible(page, name);
    });
}

// A timeline with a bar in it (ADR 0050, phase 3): the grid, or the day's
// agenda when narrow.
test('a timeline with a reservation', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Ada Lovelace', '2031-07-01', '2031-07-03');
    await timeline(page, room.id, '2031-07-01');
    await expect(page.locator('main')).toBeVisible();
    await expectAccessible(page, 'a timeline with a reservation');
});

// A timeline with dates an imported calendar blocks (ADR 0050, phase 4),
// beside a reservation: the grid, or the day's agenda when narrow.
test('a timeline with blocked dates', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Ada Lovelace', '2031-07-01', '2031-07-03');
    importedCalendar(room.id, 'Moorland Stays', [['2031-07-03', '2031-07-06']]);
    await timeline(page, room.id, '2031-07-01');
    await expect(page.locator('main')).toBeVisible();
    await expectAccessible(page, 'a timeline with blocked dates');
});

// Creating from a free day (ideas #41): a bar's card, the chosen days with
// their prompt, and the New form filled in; when narrow, the agenda's New
// button on a free room and the same form.
test('a timeline’s card, its prompt and the New form it fills in', async ({ page }) => {
    const room = await newRoom(page);
    await newReservation(page, room.id, 'Ada Lovelace', '2031-07-02', '2031-07-04');
    await timeline(page, room.id, '2031-06-30');
    if ((page.viewportSize()?.width ?? 1280) < 640) {
        await page.getByRole('button', { name: 'Next day' }).click();
        await page.getByRole('button', { name: 'Next day' }).click();
        await page.getByRole('button', { name: 'Next day' }).click();
        await page.getByRole('button', { name: 'Next day' }).click();
        const start = page.getByRole('link', { name: `New reservation in ${room.name} from tonight` });
        await expect(start).toBeVisible();
        await expectAccessible(page, 'the agenda with New on a free room');
        await start.click();
    } else {
        await page.locator('[data-bar]').first().focus();
        await expect(page.locator('[data-bar-card]')).toBeVisible();
        await expectAccessible(page, 'a timeline with a bar’s card');
        await page.getByRole('gridcell', { name: `${room.name}, Monday, July 7, free` }).click();
        await expect(page.getByRole('dialog', { name: /^New reservation in / })).toBeVisible();
        await expectAccessible(page, 'a timeline with chosen days and the prompt');
        await page.keyboard.press('Enter');
    }
    await page.waitForURL(/\/admin\/collections\/reservations\/new\?/);
    await expect(page.getByText('Filled in').first()).toBeVisible();
    await expectAccessible(page, 'a New form filled in from a timeline');
});

// A form's editor and its submissions, with one open (ADR 0034).
test('a form and its submissions', async ({ page }) => {
    await page.goto('/admin/collections/forms');
    await page.getByText('Contact us').first().click();
    await page.waitForURL(/\/admin\/collections\/forms\/[0-9a-f-]{36}/);
    await expectAccessible(page, 'a form');
    await page
        .getByRole('navigation', { name: 'Form and submissions' })
        .getByRole('link', { name: /Submissions/ })
        .click();
    await expect(page.getByRole('table')).toBeVisible();
    await expectAccessible(page, 'submissions');
    await page.locator('tbody th button').first().click();
    await expect(page.getByRole('dialog', { name: 'Submission' }).getByText('Details')).toBeVisible();
    await expectAccessible(page, 'a submission');
});

// The navigation (ADR 0022, note of 2026-12-11): the rail with an area's
// list column, a record with its list shown, and the drawer of a narrow
// screen, opened. The screens above check the rail and the column on every
// page as well.
test('the rail and the Site list column', async ({ page }) => {
    await page.goto('/admin/collections/menus');
    await expect(page.locator('main')).toBeVisible();
    const wide = (page.viewportSize()?.width ?? 0) >= 768;
    if (wide) {
        await expect(page.getByRole('navigation', { name: 'Site', exact: true })).toBeVisible();
    }
    await expectAccessible(page, 'the rail and the Site list column');
});

test('a record with its list column shown', async ({ page }) => {
    // Other tests add articles in parallel, so the sample one is found by
    // search rather than on the first page.
    await page.goto('/admin/collections/articles?search=Analytical');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await expect(page.getByRole('toolbar').first()).toBeVisible();
    if ((page.viewportSize()?.width ?? 0) >= 768) {
        await page.getByRole('button', { name: /^Show list/ }).click();
        await expect(page.getByRole('navigation', { name: 'Content', exact: true })).toBeVisible();
    }
    await expectAccessible(page, 'a record with its list column');
});

test('the navigation drawer, open', async ({ page }) => {
    if ((page.viewportSize()?.width ?? 0) >= 768) {
        await page.setViewportSize({ width: 390, height: 844 });
    }
    await page.goto('/admin/collections/articles');
    await page.getByRole('button', { name: 'Open menu' }).click();
    await expect(page.getByRole('dialog', { name: 'Main' })).toBeVisible();
    await expectAccessible(page, 'the navigation drawer');
});

// The System page fetches pannier:doctor's checks after it shows; axe runs
// once they are in, with every check shown, and so do the index
// suggestions (ADR 0049), none on a server that has just started.
test('System', async ({ page }) => {
    await page.goto('/admin/system');
    await expect(page.getByRole('status').filter({ hasText: /checks/ })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByText(/^No suggestions\./)).toBeVisible();
    const all = page.getByText(/Show every check/);
    if (await all.isVisible()) {
        await all.click();
    }
    await expectAccessible(page, 'System');
});

test('the editor, an article with rich text', async ({ page }) => {
    await page.goto('/admin/collections/articles?search=Analytical');
    await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().click();
    await expect(page.getByRole('toolbar').first()).toBeVisible();
    await expectAccessible(page, 'the article editor');
});

// Comparing versions (ADR 0024, note of 2026-12-15): side by side when
// wide enough, one column with each change inline at 320 px.
test('the editor comparing a draft with live', async ({ page }) => {
    test.setTimeout(60_000);
    const { url } = await changedArticle(page);
    await page.goto(`${url}?compare=live`);
    await expect(page.getByRole('heading', { name: /^Comparing/ })).toBeVisible();
    await expect(page.locator('[data-change]')).toHaveCount(2);
    await expectAccessible(page, 'the editor comparing a draft with live');
});

test('the editor with tabs, on its Search engines tab', async ({ page }) => {
    await page.goto('/admin/collections/articles?search=Analytical');
    const href = await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().getAttribute('href');
    await page.goto(`${href}#search-engines`);
    await expect(page.getByRole('tabpanel', { name: 'Search engines' })).toBeVisible();
    await expectAccessible(page, 'the article editor, Search engines tab');
});

test('the editor, a page with blocks', async ({ page }) => {
    await page.goto('/admin/collections/pages');
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await expect(page.locator('main')).toBeVisible();
    await expectAccessible(page, 'the page editor');
});

test('a media item', async ({ page }) => {
    await page.goto('/admin/media');
    await page
        .getByRole('link', { name: /harbour\.png/ })
        .first()
        .click();
    await expect(page.getByRole('dialog', { name: 'harbour.png' })).toBeVisible();
    await expectAccessible(page, 'a media item');
});

// In another language: the language switcher, and the texts it lacks
// shown as fallbacks with Copy from English (ADR 0055, section 6).
test('a media item in another language', async ({ page }) => {
    await page.goto('/admin/media');
    const href = await page
        .getByRole('link', { name: /harbour\.png/ })
        .first()
        .getAttribute('href');
    await page.goto(`${href}${href!.includes('?') ? '&' : '?'}locale=fr`);
    const dialog = page.getByRole('dialog', { name: 'harbour.png' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTitle(/^Content language: Français/)).toBeVisible();
    await expectAccessible(page, 'a media item in another language');
});

test('the media library as a list', async ({ page }) => {
    await page.goto('/admin/media');
    await page.getByRole('button', { name: 'Show as a list' }).click();
    await expect(page.getByRole('table', { name: 'Media library' })).toBeVisible();
    await expectAccessible(page, 'the media library as a list');
});

// The dashboard's editor and its gallery (ADR 0047), without saving:
// light, dark and 320 px, as every test of this file.
test('Home in edit mode, and the widget gallery', async ({ page }) => {
    await page.goto('/admin/');
    await page.getByRole('button', { name: 'Edit dashboard' }).click();
    await expect(page.getByRole('region', { name: 'Editing your dashboard.' })).toBeVisible();
    await expectAccessible(page, 'Home in edit mode');
    await page.getByRole('button', { name: 'Add widget' }).click();
    await expect(page.getByRole('dialog', { name: 'Add a widget' })).toBeVisible();
    await expectAccessible(page, 'the widget gallery');
    await page.getByRole('dialog', { name: 'Add a widget' }).getByRole('button', { name: 'Add Note' }).click();
    await expect(page.getByRole('dialog', { name: 'Add Note' })).toBeVisible();
    await expectAccessible(page, "a widget's settings");
});

// A role's default in the editor, with the role picker (ADR 0047), without
// saving.
test("a role's default dashboard, with the role picker", async ({ page }) => {
    await page.goto('/admin/?layout=default&role=editor');
    await expect(page.getByRole('combobox', { name: 'Default for' })).toHaveValue('editor');
    await expectAccessible(page, "a role's default dashboard");
});

// The reference app's own widget (app/content/widgets.go), drawn by the
// admin: placed by a person of this project's own (global-setup.ts).
test("an application's own widget on Home", async ({ browser, baseURL }, testInfo) => {
    const { context, page } = await signInAs(browser, baseURL, `axe-${testInfo.project.name}@example.com`);
    const card = page.getByRole('region', { name: 'Recently published' });
    if ((await card.count()) === 0) {
        await page.getByRole('button', { name: 'Edit dashboard' }).click();
        await page.getByRole('button', { name: 'Add widget' }).click();
        await page
            .getByRole('dialog', { name: 'Add a widget' })
            .getByRole('button', { name: 'Add Recently published' })
            .click();
        await page
            .getByRole('dialog', { name: 'Add Recently published' })
            .getByRole('button', { name: 'Add', exact: true })
            .click();
        await page.getByRole('button', { name: 'Done' }).click();
    }
    // The newest articles, which other tests publish too, so not a particular one.
    await expect(card.getByRole('link', { name: /^(?!All articles \()/ }).first()).toBeVisible();
    await expectAccessible(page, "an application's own widget");
    await context.close();
});

test('the ⌘K palette', async ({ page }) => {
    await page.goto('/admin/');
    await expect(page.locator('main')).toBeVisible();
    await page.keyboard.press('ControlOrMeta+k');
    const input = page.getByRole('combobox', { name: 'Search records, collections and commands' });
    await expect(input).toBeFocused();
    await input.fill('engine');
    await expect(page.getByRole('option').first()).toBeVisible();
    await expectAccessible(page, 'the ⌘K palette');
});

// The account menu (the owner's request of 2026-12-11): the avatar with its
// unread dot, the menu open with Notifications and its count, and the panel
// that item opens: beside the rail on wide screens, in the drawer on narrow
// ones.
test('the account menu, with unread notifications', async ({ page }) => {
    await page.goto('/admin/');
    if ((page.viewportSize()?.width ?? 0) < 768) {
        await page.getByRole('button', { name: 'Open menu' }).click();
        await expect(account(page).getByTestId('unread-dot')).toBeVisible();
    } else {
        await expect(bell(page)).toHaveAccessibleName(/^Notifications, \d+ unread$/);
    }
    await expectAccessible(page, 'the account with its unread dot');
    await account(page).click();
    await expect(page.getByRole('menuitem', { name: /^Notifications \d+ unread$/ })).toBeVisible();
    await expectAccessible(page, 'the account menu');
});

test('the notifications panel', async ({ page }) => {
    await page.goto('/admin/');
    const panel = await openNotifications(page);
    await expect(panel.getByRole('link', { name: /Nora/ }).first()).toBeVisible();
    await expectAccessible(page, 'the notifications panel');
});

// The kinds of ADR 0042's phase 1b, as the server sends them: an accepted
// invitation, a reset link used, and failed email in the danger tone.
test('the notifications panel with accepted invitations, reset links and failed email', async ({ page }) => {
    const at = new Date().toISOString();
    const item = (id: string, kind: string, text: string, href: string, tone: string, actor: string) => ({
        id,
        kind,
        text,
        href,
        count: 1,
        tone,
        actor: { name: actor, kind: actor === 'Mail' ? 'system' : 'user' },
        createdAt: at,
        updatedAt: at,
        readAt: null,
    });
    await page.route('**/admin/notifications/recent', (route) =>
        route.fulfill({
            json: {
                items: [
                    item(
                        '01a25b73-0000-7000-8000-000000000001',
                        'mail.failed',
                        '3 emails could not be sent. The latest: the mail server refused the email.',
                        '/admin/mail',
                        'danger',
                        'Mail',
                    ),
                    item(
                        '01a25b73-0000-7000-8000-000000000002',
                        'invite.accepted',
                        'Grace accepted your invitation and joined as Editor.',
                        '/admin/users',
                        'neutral',
                        'Grace',
                    ),
                    item(
                        '01a25b73-0000-7000-8000-000000000003',
                        'password.reset_link_used',
                        'Edith set a new password with the link you made.',
                        '/admin/users',
                        'neutral',
                        'Edith',
                    ),
                ],
                unread: 3,
                more: false,
            },
        }),
    );
    await page.goto('/admin/');
    const panel = await openNotifications(page);
    await expect(panel.getByRole('link', { name: /emails could not be sent/ })).toBeVisible();
    await expect(panel.getByRole('link', { name: /accepted your invitation/ })).toBeVisible();
    await expect(panel.getByRole('link', { name: /with the link you made/ })).toBeVisible();
    await expectAccessible(page, 'the notifications panel with phase 1b items');
});

// API tokens (ADR 0031): the new token dialog with its permission matrix,
// and a service account's page with its tokens.
test('the new token dialog, with permissions', async ({ page }) => {
    await page.goto('/admin/account');
    await page.getByRole('button', { name: 'New token' }).click();
    const create = page.getByRole('dialog', { name: 'New API token' });
    await create.getByRole('checkbox', { name: /Limit what this token may do/ }).check();
    await expect(create.getByRole('combobox', { name: 'Read Articles', exact: true })).toBeVisible();
    await expectAccessible(page, 'the new token dialog');
});

// Agent tokens (ADR 0039): the dialog with the kind chosen, and the
// "Connect an agent" panel with the new token.
test('the new agent token dialog, and connecting an agent', async ({ page }) => {
    await page.goto('/admin/account');
    await page.getByRole('button', { name: 'New token' }).click();
    const create = page.getByRole('dialog', { name: 'New API token' });
    await create.getByRole('radio', { name: /Agent token/ }).check();
    await expect(create.getByRole('checkbox', { name: 'Create Every collection' })).toBeChecked();
    await expectAccessible(page, 'the new agent token dialog');
    await create.getByLabel('Name').fill(`Axe agent ${Date.now()}`);
    await create.getByRole('button', { name: 'Create token' }).click();
    const connect = page.getByRole('heading', { name: 'Connect an agent' });
    await confirmIfAsked(page, connect);
    await expect(connect).toBeVisible();
    await expectAccessible(page, 'the connect an agent panel');
});

test('a service account', async ({ page }) => {
    await page.goto('/admin/users');
    await page.getByRole('link', { name: /Deploy bot/ }).click();
    await expect(page.getByText('CI deploy')).toBeVisible();
    await expectAccessible(page, 'a service account');
});

// The link input (ADR 0040), in each of its kinds: the site settings'
// announcement link, shown without saving.
// A short list opens its cards, so every entry and its submenu show, with
// the "Not published" badge of the draft's entry.
test('the menu editor, every entry open', async ({ page }) => {
    await page.goto('/admin/collections/menus');
    await page.getByRole('link', { name: 'Main menu' }).first().click();
    await expect(page.getByRole('list', { name: 'Submenu' }).first()).toBeVisible();
    await expectAccessible(page, 'the menu editor');
});

test('the link input, each kind', async ({ page }) => {
    await page.goto('/admin/collections/settings');
    await expect(page.locator('main')).toBeVisible();
    const on = page.getByRole('switch', { name: 'Show an announcement' });
    if ((await on.getAttribute('aria-checked')) !== 'true') {
        await on.click();
    }
    const link = page.getByRole('group', { name: /^Link/ });
    for (const kind of ['Content', 'Address', 'File']) {
        await link.getByRole('radiogroup').getByText(kind, { exact: true }).click();
        await expectAccessible(page, `the link input, ${kind}`);
    }
});

// Multi-selects (ADR 0041): checkboxes are in the article editor above; the
// combobox with chips, open, and the table's filter for one.
test('a multi-select combobox, open', async ({ page }) => {
    await page.goto('/admin/collections/authors');
    await page.getByRole('link', { name: 'Ada Lovelace', exact: true }).first().click();
    const box = page.getByRole('combobox', { name: /^Expertise/ });
    await box.focus();
    await page.keyboard.press('ArrowDown');
    await expect(page.getByRole('listbox', { name: /^Expertise/ })).toBeVisible();
    await expectAccessible(page, 'the expertise combobox, open');
});

test('a multi-select filter', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await page.getByRole('button', { name: 'Add filter' }).click();
    await page.getByRole('button', { name: 'Audience', exact: true }).click();
    await expect(page.getByRole('checkbox', { name: 'beginners' })).toBeVisible();
    await expectAccessible(page, 'the audience filter');
});

// Reverse fields (ADR 0041): an author with its Articles card.
test('an author with its Articles card', async ({ page }) => {
    await page.goto('/admin/collections/authors');
    await page.getByRole('link', { name: 'Grace Hopper', exact: true }).first().click();
    await expect(page.getByRole('region', { name: /^Articles/ })).toBeVisible();
    await expectAccessible(page, "the author's Articles card");
});

// Live preview (ADR 0032): an article with the preview column open, beside
// the form or over it at 320 px, the site framed in it.
test('an article with the live preview', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    const href = await page.evaluate(
        () =>
            [...document.querySelectorAll<HTMLAnchorElement>('a[href]')]
                .map((a) => a.getAttribute('href') ?? '')
                .find((h) => /\/collections\/articles\/[0-9a-f-]{36}$/.test(h)) ?? '',
    );
    await page.goto(href);
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    const column = page.getByRole('complementary', { name: 'Live preview' });
    await expect(column).toBeVisible();
    await expect(page.frameLocator('iframe').first().getByRole('heading', { level: 1 })).toBeVisible({
        timeout: 15_000,
    });
    await expectAccessible(page, 'the live preview column');
    // The search previews in the column (ADR 0033, note of 2026-12-10).
    // A narrow toolbar keeps the search views in its More menu.
    const more = column.getByRole('button', { name: 'More preview tools' });
    if (await more.isVisible()) {
        await more.click();
        await page.getByRole('menuitem', { name: 'Search result' }).click();
    } else {
        await column.getByRole('button', { name: 'Search result', exact: true }).click();
    }
    await expect(column.getByRole('region', { name: 'Search result' }).getByRole('term').first()).toBeVisible();
    await expectAccessible(page, 'the search result in the live preview column');
});

// A page in Preview (ADR 0032, phase 3 and the note of 2026-12-15): the
// outline beside the preview, then a block's fields; at 320 px the preview
// opens over the edit pane, which shows when it goes back to the form.
test('a page in Preview, a block selected', async ({ page }) => {
    await page.goto('/admin/collections/pages');
    await setPreviewChoices(page, {});
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    const narrow = (page.viewportSize()?.width ?? 0) < 768;
    if (narrow) {
        // Over the form: shown from the Preview button, then back.
        await page.getByRole('button', { name: 'Preview', exact: true }).click();
        await expect(page.getByRole('complementary', { name: 'Live preview' })).toBeVisible();
        await expectAccessible(page, 'a page’s preview over the outline');
        await page.getByRole('button', { name: 'Back to the form' }).click();
    }
    const outline = page.getByRole('region', { name: 'Outline' });
    await expect(outline).toBeVisible();
    if (!narrow) {
        await expect(page.frameLocator('iframe').first().getByRole('heading', { level: 1 })).toBeVisible({
            timeout: 15_000,
        });
        await expectAccessible(page, 'a page in Preview, the outline');
    }
    await outline
        .getByRole('list', { name: 'Sections' })
        .getByRole('button')
        .filter({ hasText: 'Hero' })
        .first()
        .click();
    await expect(page.getByRole('heading', { name: 'Hero 1', level: 2 })).toBeFocused();
    await expectAccessible(page, 'a page in Preview, a block’s fields');
});

// Preview's panes, folded, and Focus with the drawer, at a laptop's 1280
// and a 1440 px window, light and dark (the narrow project has no room for
// them: the preview opens over the form there).
test('Preview folded, and Focus with the drawer, at 1280 and 1440', async ({ page }) => {
    test.skip((page.viewportSize()?.width ?? 0) < 768, 'no room for two panes at 320 px');
    test.setTimeout(60_000);
    await page.goto('/admin/collections/pages');
    await setPreviewChoices(page, {});
    await page.getByRole('link', { name: 'About', exact: true }).first().click();
    await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
    const column = page.getByRole('complementary', { name: 'Live preview' });
    const edit = column.getByRole('button', { name: 'Click to edit' });
    await expect(edit).toBeEnabled({ timeout: 15_000 });
    for (const width of [1280, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        const handle = page.getByRole('separator', { name: 'Resize the preview' });
        await handle.focus();
        await page.keyboard.press('Home');
        await expect(page.getByRole('button', { name: 'Show the form' })).toBeVisible();
        await expectAccessible(page, `Preview with the edit pane folded, ${width} px`);
        await page.getByRole('button', { name: 'Show the form' }).click();

        await column.getByRole('button', { name: 'Focus on the preview' }).click();
        if ((await edit.getAttribute('aria-pressed')) !== 'true') {
            await edit.click();
        }
        await page.frameLocator('iframe').first().getByRole('heading', { name: 'A small kitchen for content' }).click();
        await expect(page.getByRole('region', { name: /Hero 1.*Heading/ })).toBeVisible();
        await expectAccessible(page, `Focus with the drawer, ${width} px`);
        await page.getByRole('button', { name: 'Back to the preview' }).click();
        await column.getByRole('button', { name: 'Leave focus' }).click();
        // The cursor goes back to the Focus button, a frame later.
        await expect(column.getByRole('button', { name: 'Focus on the preview' })).toBeFocused();
    }
});

// A record without a page layout in Preview: its form beside the preview.
test('an article in Preview at 1280 and 1440', async ({ page }) => {
    test.skip((page.viewportSize()?.width ?? 0) < 768, 'the preview opens over the form at 320 px');
    await page.goto('/admin/collections/articles');
    const href = await page.evaluate(
        () =>
            [...document.querySelectorAll<HTMLAnchorElement>('a[href]')]
                .map((a) => a.getAttribute('href') ?? '')
                .find((h) => /\/collections\/articles\/[0-9a-f-]{36}$/.test(h)) ?? '',
    );
    await page.goto(href);
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    await expect(page.frameLocator('iframe').first().getByRole('heading', { level: 1 })).toBeVisible({
        timeout: 15_000,
    });
    for (const width of [1280, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await expect(page.getByRole('separator', { name: 'Resize the preview' })).toBeVisible();
        await expectAccessible(page, `an article in Preview, ${width} px`);
    }
});

// Comments (ADR 0031, phase 3a): the rail's Comments view with a
// conversation, and the field's count, in every project.
test('an article with a conversation in the comments rail', async ({ page }) => {
    await page.goto('/admin/collections/articles/new');
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(`Axe comments ${Math.random().toString(36).slice(2, 7)}`);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    const rail = page.getByRole('complementary', { name: 'Document details' });
    if (!(await rail.isVisible())) {
        await page.getByRole('button', { name: /details and history/ }).click();
    }
    await rail.getByRole('tab', { name: /^Comments/ }).click();
    await rail.getByRole('combobox', { name: 'About' }).selectOption({ label: 'About Slug' });
    await rail.getByRole('textbox', { name: 'Comment', exact: true }).fill('Is the slug right?');
    await rail.getByRole('button', { name: 'Comment', exact: true }).click();
    await expect(rail.getByRole('article', { name: 'About Slug' })).toBeVisible();
    await expectAccessible(page, 'the comments rail');
});

// "View as" (ADR 0043): a user's access, explained, and the admin as they
// see it under its banner, in every project. A session of its own, since
// viewing as someone belongs to a session and the shared one must not.
test('a user’s access and the View as banner', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, admin.email);
    await page.goto('/admin/roles');
    await page.getByRole('button', { name: 'View as…' }).click();
    const dialog = page.getByRole('dialog', { name: 'View the admin as someone' });
    await dialog.getByLabel('Person').selectOption({ label: 'Cora Columnist (Columnist)' });
    await dialog.getByRole('button', { name: 'Show their access' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Access of Cora Columnist' })).toBeVisible();
    await expectAccessible(page, 'a user’s access');
    await page.getByRole('button', { name: 'Open as Cora Columnist' }).click();
    await expect(page.getByRole('region', { name: 'Viewing as someone else' })).toBeVisible();
    await expectAccessible(page, 'the admin viewed as a user');
    await context.close();
});
