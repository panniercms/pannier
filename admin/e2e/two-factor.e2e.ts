import { createHmac } from 'node:crypto';

import type { Browser, Page } from '@playwright/test';

import { admin } from './account';
import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Two-step sign-in (ADR 0038, phase 2b). No authenticator app: the test
// reads the setup key the page shows and computes codes itself (RFC 6238,
// HMAC-SHA1, 6 digits, 30 seconds). Each test signs in as its own person in
// a fresh browser context.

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

// totp is the code of secret steps away from now.
function totp(secret: string, steps = 0): string {
    const counter = Buffer.alloc(8);
    counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + steps));
    const mac = createHmac('sha1', base32(secret)).update(counter).digest();
    const offset = mac[mac.length - 1] & 0x0f;
    const code = (mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000;
    return code.toString().padStart(6, '0');
}

async function signedIn(browser: Browser, baseURL: string, email: string) {
    const context = await browser.newContext({ baseURL, storageState: undefined });
    const page = await context.newPage();
    await signInWithPassword(page, email);
    await page.waitForURL('**/admin/');
    return { context, page };
}

async function signInWithPassword(page: Page, email: string) {
    await page.goto('/admin/login');
    await page.getByLabel('Email').fill(email);
    await page.getByLabel('Password', { exact: true }).fill(admin.password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
}

// setUp turns two-step sign-in on for the signed-in person of page and
// returns the setup key and the recovery codes shown once.
async function setUp(page: Page): Promise<{ secret: string; codes: string[] }> {
    await page.goto('/admin/account');
    await settle(page);
    // Signing in just now counts as proving who you are.
    await page.getByRole('button', { name: 'Set up an authenticator app' }).click();
    await expect(page.getByRole('img', { name: 'QR code to add this site to an authenticator app' })).toBeVisible();
    const secret = (await page.getByTestId('totp-secret').innerText()).replace(/\s/g, '');
    expect(secret).toMatch(/^[A-Z2-7]{32}$/);
    await expect(page.getByRole('link', { name: 'Open in an app' })).toHaveAttribute('href', /^otpauth:\/\/totp\//);
    const field = page.getByLabel('Enter the code the app shows now');
    await expect(field).toHaveAttribute('autocomplete', 'one-time-code');
    await expect(field).toHaveAttribute('inputmode', 'numeric');
    await field.fill(totp(secret));
    await page.getByRole('button', { name: 'Turn on' }).click();
    await expect(toasts(page).getByText(/Two-step sign-in is on\./)).toBeVisible();
    const list = page.getByTestId('recovery-codes').getByRole('listitem');
    await expect(list).toHaveCount(10);
    const codes = await list.allInnerTexts();
    return { secret, codes };
}

test('two-step sign-in is set up on Account and asked for after the password', async ({ browser, baseURL }) => {
    const tom = await signedIn(browser, baseURL!, 'tom@example.com');
    await tom.page.goto('/admin/account');
    await settle(tom.page);
    await tom.page.getByRole('button', { name: 'Set up an authenticator app' }).click();
    await expect(tom.page.getByTestId('totp-secret')).toBeVisible();
    await expectAccessible(tom.page, 'setting up an authenticator app');
    // Cancel, then set it up for real: a new key replaces the first.
    await tom.page.getByRole('button', { name: 'Cancel' }).click();
    const { secret, codes } = await setUp(tom.page);
    expect(codes.every((c) => /^[A-Z2-7]{4}(-[A-Z2-7]{4}){3}$/.test(c))).toBe(true);
    await expectAccessible(tom.page, 'Account with new recovery codes');
    // Shown once.
    await tom.page.reload();
    await expect(tom.page.getByTestId('recovery-codes')).toHaveCount(0);
    await expect(tom.page.getByText('10 of 10 recovery codes left.')).toBeVisible();

    // The password alone does not sign in.
    await tom.context.clearCookies();
    await signInWithPassword(tom.page, 'tom@example.com');
    await tom.page.waitForURL('**/admin/two-factor');
    await expect(tom.page.getByText('Signing in as tom@example.com')).toBeVisible();
    await expectAccessible(tom.page, 'the code page');
    const code = tom.page.getByLabel('Code from your authenticator app');
    await expect(code).toBeFocused();
    await expect(code).toHaveAttribute('autocomplete', 'one-time-code');
    await expect(code).toHaveAttribute('inputmode', 'numeric');

    // A wrong code is said under the field, and nothing submits by itself.
    await tom.page.keyboard.type('000000');
    await expect(tom.page).toHaveURL(/\/admin\/two-factor$/);
    await tom.page.keyboard.press('Enter');
    await expect(tom.page.getByText(/This code is not right\./)).toBeVisible();
    await expect(code).toHaveAttribute('aria-invalid', 'true');

    // By keyboard: the next step's code (the setup used this one), then Enter.
    await code.focus();
    await tom.page.keyboard.type(totp(secret, 1));
    await tom.page.keyboard.press('Enter');
    await tom.page.waitForURL('**/admin/');
    await tom.page.goto('/admin/account');
    await expect(tom.page.getByText('Signed in with a code').first()).toBeVisible();
    await tom.context.close();
});

test('a recovery code signs in once', async ({ browser, baseURL }) => {
    const tess = await signedIn(browser, baseURL!, 'tess@example.com');
    const { codes } = await setUp(tess.page);
    await tess.context.clearCookies();
    await signInWithPassword(tess.page, 'tess@example.com');
    await tess.page.waitForURL('**/admin/two-factor');

    // Switch by keyboard; the field takes the focus back.
    const toggle = tess.page.getByRole('button', { name: 'Use a recovery code instead' });
    await toggle.focus();
    await tess.page.keyboard.press('Enter');
    const field = tess.page.getByLabel('Recovery code');
    await expect(field).toBeFocused();
    await expectAccessible(tess.page, 'the code page asking for a recovery code');
    // Pasted in lower case, as WCAG 3.3.8 asks to allow.
    await field.fill(codes[0].toLowerCase());
    await tess.page.getByRole('button', { name: 'Continue' }).click();
    await tess.page.waitForURL('**/admin/account#two-factor');
    await expect(
        toasts(tess.page).getByText(
            'You signed in with a recovery code. You have 9 left; make new ones below when you run low.',
        ),
    ).toBeVisible();
    await expect(tess.page.getByText('9 of 10 recovery codes left.')).toBeVisible();

    // The same code again is refused.
    await tess.context.clearCookies();
    await signInWithPassword(tess.page, 'tess@example.com');
    await tess.page.waitForURL('**/admin/two-factor');
    await tess.page.getByRole('button', { name: 'Use a recovery code instead' }).click();
    await tess.page.getByLabel('Recovery code').fill(codes[0]);
    await tess.page.getByRole('button', { name: 'Continue' }).click();
    await expect(tess.page.getByText('This is not one of your unused recovery codes.')).toBeVisible();
    await tess.context.close();
});

test('an administrator removes two-step sign-in for a lost phone', async ({ browser, baseURL, page }) => {
    const toby = await signedIn(browser, baseURL!, 'toby@example.com');
    await setUp(toby.page);
    await toby.context.close();

    // The shared admin, on Users.
    await page.goto('/admin/users');
    await page.getByRole('link', { name: /Toby Lost/ }).click();
    const section = page.getByRole('region', { name: /^Two-step sign-in/ });
    await expect(
        section.getByText('Toby Lost enters a code from an authenticator app after their password.'),
    ).toBeVisible();
    await expectAccessible(page, 'a user with two-step sign-in on Users');
    await section.getByRole('button', { name: 'Remove two-step sign-in' }).click();
    const dialog = page.getByRole('dialog', { name: 'Remove two-step sign-in of Toby Lost?' });
    await expectAccessible(page, 'the remove two-step sign-in dialog');
    await dialog.getByRole('button', { name: 'Remove two-step sign-in' }).click();
    await expect(
        toasts(page).getByText(
            'Two-step sign-in of Toby Lost was removed. They sign in with their password alone until they set it up again.',
        ),
    ).toBeVisible();
    await expect(section.getByText('Toby Lost has not set up two-step sign-in.')).toBeVisible();

    // Toby signs in with the password alone.
    const again = await signedIn(browser, baseURL!, 'toby@example.com');
    await expect(again.page).toHaveURL(/\/admin\/$/);
    await again.context.close();
});
