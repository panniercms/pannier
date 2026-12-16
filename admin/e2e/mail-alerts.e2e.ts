import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// The Mail tool's tabs of ADR 0035, phase 3: a backup connection, the
// alerts and the Domain check. Nothing here sends email or reads DNS: the
// site has no main connection in these tests, so a saved backup is never
// used, and the Domain check's answer comes from the test (page.route), as
// the Go tests read DNS from a fake resolver. Each test puts back what it
// changed.

test.describe.configure({ mode: 'serial' });

test('setting a backup connection, with the keyboard, and removing it', async ({ page }) => {
    await page.goto('/admin/mail/backup');
    await settle(page);
    await expect(page.getByRole('link', { name: 'Backup connection' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('status').filter({ hasText: 'Set up the main connection' })).toBeVisible();
    await expectAccessible(page, 'the Backup connection tab');

    // With the keyboard: choose SMTP, type the host, save with Enter.
    const kind = page.getByLabel('Send through');
    await kind.focus();
    await kind.selectOption('smtp');
    await page.keyboard.press('Tab');
    await expect(page.getByLabel('Host')).toBeFocused();
    await page.keyboard.type('smtp-backup.example.com');
    await page.getByLabel('Password').fill('backup-app-password');
    await expectAccessible(page, 'the backup connection form');
    await page.getByRole('button', { name: 'Save' }).focus();
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText('The backup connection was saved.')).toBeVisible();

    // The page knows a password is saved, never the password.
    await page.reload();
    await settle(page);
    await expect(page.getByLabel('Host')).toHaveValue('smtp-backup.example.com');
    await expect(page.getByLabel('Password')).toHaveValue('');
    await expect(page.getByText(/Saved .* by /)).toBeVisible();
    expect(await page.content()).not.toContain('backup-app-password');

    // Put it back: no backup.
    await page.getByLabel('Send through').selectOption('');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(toasts(page).getByText('The backup connection was saved.')).toBeVisible();
    await expect(page.getByLabel('Host')).toHaveCount(0);
});

test('setting alert addresses and a webhook', async ({ page }) => {
    await page.goto('/admin/mail/alerts');
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Mail', level: 1 })).toBeVisible();
    await expect(page.getByText('No alerts yet.')).toBeVisible();
    await expect(page.getByText(/Without a backup connection, alerts show in the admin/)).toBeVisible();
    await expectAccessible(page, 'the Alerts tab');

    // A webhook that is not HTTPS is refused, below its field.
    await page.getByLabel('Alert addresses').fill('ops@example.com\nnoc@example.com');
    await page.getByLabel('Webhook address').fill('http://hooks.example.com/services/T/B/X');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByText("The webhook's address must start with https://.")).toBeVisible();
    await expect(page.getByLabel('Webhook address')).toHaveAttribute('aria-invalid', 'true');
    await expectAccessible(page, 'the Alerts tab with an error');

    await page.getByLabel('Webhook address').fill('https://hooks.example.com/services/T000/B000/SECRETTOKEN');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(toasts(page).getByText('The alert settings were saved.')).toBeVisible();
    await page.reload();
    await settle(page);
    await expect(page.getByLabel('Alert addresses')).toHaveValue('ops@example.com\nnoc@example.com');
    await expect(page.getByText('A webhook address is saved.', { exact: false })).toBeVisible();
    expect(await page.content()).not.toContain('SECRETTOKEN');

    // Put it back with the keyboard: Remove, then Save.
    await page.getByRole('button', { name: 'Remove' }).focus();
    await page.keyboard.press('Enter');
    await expect(page.getByText('The webhook address will be removed when you save.')).toBeVisible();
    await page.getByLabel('Alert addresses').fill('');
    await page.getByRole('button', { name: 'Save' }).focus();
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText('The alert settings were saved.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Remove' })).toHaveCount(0);
});

test("the Domain check's results", async ({ page }) => {
    let checks = 0;
    await page.route('**/admin/mail/domain/check', async (route) => {
        checks++;
        await route.fulfill({
            json: {
                domain: 'example.com',
                kind: '',
                selector: '',
                checks: [
                    {
                        check: 'spf',
                        status: 'ok',
                        code: 'spf.ok',
                        name: 'example.com',
                        records: ['v=spf1 include:_spf.example.net -all'],
                        lookups: 2,
                        text: 'example.com has one SPF record, which needs 2 DNS lookups.',
                    },
                    {
                        check: 'dkim',
                        status: 'info',
                        code: 'dkim.no_selector',
                        name: '',
                        records: [],
                        text: 'The DKIM selector your mail server signs with cannot be guessed. Enter it below to check its key.',
                    },
                    {
                        check: 'dmarc',
                        status: 'fail',
                        code: 'dmarc.multiple',
                        name: '_dmarc.example.com',
                        records: ['v=DMARC1; p=none', 'v=DMARC1; p=reject'],
                        text: '_dmarc.example.com has 2 DMARC records; mailbox providers ignore them all. Keep one.',
                    },
                ],
            },
        });
    });
    await page.goto('/admin/mail/domain');
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Records of example.com' })).toBeVisible();
    const results = page.getByRole('list').filter({ hasText: 'SPF' });
    await expect(results.getByRole('listitem')).toHaveCount(3);
    await expect(page.getByRole('img', { name: 'Good' })).toBeVisible();
    await expect(page.getByRole('img', { name: 'Note' })).toBeVisible();
    await expect(page.getByRole('img', { name: 'Problem' })).toBeVisible();
    await expect(page.getByText('v=spf1 include:_spf.example.net -all')).toBeVisible();
    await expect(page.getByText('Read at _dmarc.example.com')).toBeVisible();
    await expectAccessible(page, 'the Domain check tab');
    expect(checks).toBe(1);

    // Check again, with the keyboard.
    await page.getByRole('button', { name: 'Check again' }).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => checks).toBe(2);

    // A selector that is not one is refused below its field.
    await page.getByLabel('Selector').fill('not a selector!');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByText('Enter the selector only, such as s1 or google')).toBeVisible();
    await expect(page.getByLabel('Selector')).toHaveAttribute('aria-invalid', 'true');
});
