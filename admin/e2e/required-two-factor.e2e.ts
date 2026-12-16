import { createHmac } from 'node:crypto';

import type { Browser, Page } from '@playwright/test';

import { expect, expectAccessible, settle, signInWithForm, test } from './fixtures';

// Requiring two-step sign-in per role (ADR 0038, note of 2026-12-11): off
// unless someone turns it on in Roles, which asks first and says how many
// people have none yet; then those people are sent to set it up after
// their password, before anything else.

function base32(secret: string): Buffer {
    const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
    let bits = '';
    for (const c of secret.replace(/\s/g, '').toUpperCase()) {
        bits += alphabet.indexOf(c).toString(2).padStart(5, '0');
    }
    const bytes: number[] = [];
    for (let i = 0; i + 8 <= bits.length; i += 8) {
        bytes.push(parseInt(bits.slice(i, i + 8), 2));
    }
    return Buffer.from(bytes);
}

function totp(secret: string): string {
    const counter = Buffer.alloc(8);
    counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000)));
    const mac = createHmac('sha1', base32(secret)).update(counter).digest();
    const offset = mac[mac.length - 1] & 0x0f;
    const code = (mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000;
    return code.toString().padStart(6, '0');
}

async function signInAs(browser: Browser, baseURL: string, email: string): Promise<Page> {
    const context = await browser.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
    const page = await context.newPage();
    // The admin, or the setup page when the role requires a second factor.
    await signInWithForm(page, email, /\/admin\/(two-factor\/required)?$/);
    return page;
}

test('turning it on in Roles asks first, then sends the role’s people to set it up', async ({ browser, baseURL }) => {
    const page = await signInAs(browser, baseURL!, 'rhea@example.com');
    await page.waitForURL('**/admin/');
    await page.goto('/admin/roles/checked');
    await settle(page);
    const toggle = page.getByRole('switch', { name: 'Require two-step sign-in' });
    await expect(toggle).not.toBeChecked();
    // By keyboard, as the switch is a checkbox.
    await toggle.focus();
    await page.keyboard.press('Space');
    await expect(toggle).toBeChecked();
    await page.getByRole('button', { name: 'Save' }).click();

    const dialog = page.getByRole('dialog', { name: 'Require two-step sign-in for Checked?' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(/^1 person with this role has no two-step sign-in yet\./)).toBeVisible();
    await expect(dialog.getByText('API tokens keep working: they are a separate credential.')).toBeVisible();
    await expectAccessible(page, 'the confirmation to require two-step sign-in');
    // Cancel keeps the role as it was.
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    await page.getByRole('button', { name: 'Save' }).click();
    await dialog.getByRole('button', { name: 'Require it' }).click();
    await expect(dialog).toBeHidden();
    await page.reload();
    await expect(page.getByRole('switch', { name: 'Require two-step sign-in' })).toBeChecked();

    // Users notes who has none yet.
    await page.goto('/admin/users');
    await expect(
        page.getByRole('link', { name: /Cleo Checked/ }).getByText('No two-step sign-in', { exact: true }),
    ).toBeVisible();

    const cleo = await signInAs(browser, baseURL!, 'cleo@example.com');
    await cleo.waitForURL('**/admin/two-factor/required');
    await expect(cleo.getByText('Your role, Checked, requires two-step sign-in.', { exact: false })).toBeVisible();
    await cleo.context().close();
    await page.context().close();
});

test('a person whose role requires it is sent to set it up first', async ({ browser, baseURL }) => {
    const gus = await signInAs(browser, baseURL!, 'gus@example.com');
    await gus.waitForURL('**/admin/two-factor/required');
    await settle(gus);
    // Nothing else opens until then.
    await gus.goto('/admin/collections/authors');
    await gus.waitForURL('**/admin/two-factor/required');

    // Signing in just now counts as proving who you are.
    await gus.getByRole('button', { name: 'Set up an authenticator app' }).click();
    const secret = (await gus.getByTestId('totp-secret').innerText()).replace(/\s/g, '');
    await gus.getByLabel('Enter the code the app shows now').fill(totp(secret));
    await gus.getByRole('button', { name: 'Turn on' }).click();
    await expect(gus.getByRole('heading', { level: 1, name: 'Two-step sign-in is on' })).toBeVisible();
    await expect(gus.getByTestId('recovery-codes').getByRole('listitem')).toHaveCount(10);
    await expectAccessible(gus, 'the recovery codes after a required setup');
    await gus.getByRole('link', { name: 'Continue' }).click();
    await gus.waitForURL('**/admin/');
    await gus.goto('/admin/collections/authors');
    await expect(gus).toHaveURL(/\/admin\/collections\/authors$/);
    await gus.context().close();
});
