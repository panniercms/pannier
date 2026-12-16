import type { Browser, BrowserContext, CDPSession, Page } from '@playwright/test';

import { admin } from './account';
import { expect, expectAccessible, settle, test, toasts } from './fixtures';

// Passkeys (ADR 0038, phase 2a), with Chromium's virtual authenticator over
// the DevTools protocol: no device, no system dialog, no Touch ID. Each test
// signs in as its own person in a fresh browser context, so removing a
// password never signs the shared admin out.

// An authenticator like a phone's or a laptop's: it keeps discoverable
// credentials, verifies the user (a PIN or biometric) and answers at once.
async function addAuthenticator(cdp: CDPSession): Promise<string> {
    await cdp.send('WebAuthn.enable', { enableUI: false });
    const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', {
        options: {
            protocol: 'ctap2',
            transport: 'internal',
            hasResidentKey: true,
            hasUserVerification: true,
            isUserVerified: true,
            automaticPresenceSimulation: true,
        },
    });
    return authenticatorId;
}

interface Person {
    context: BrowserContext;
    page: Page;
    cdp: CDPSession;
    authenticator: string;
}

// signedIn opens a fresh browser, without the shared admin's session, with a
// virtual authenticator, signed in as email with the password.
async function signedIn(browser: Browser, baseURL: string, email: string): Promise<Person> {
    const context = await browser.newContext({ baseURL, storageState: undefined });
    const page = await context.newPage();
    const cdp = await context.newCDPSession(page);
    const authenticator = await addAuthenticator(cdp);
    await page.goto('/admin/login');
    await page.getByLabel('Email').fill(email);
    await page.getByLabel('Password', { exact: true }).fill(admin.password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await page.waitForURL('**/admin/');
    return { context, page, cdp, authenticator };
}

// addPasskey adds a passkey on Account and names it.
async function addPasskey(page: Page, name: string) {
    await page.goto('/admin/account');
    await settle(page);
    await page.getByRole('button', { name: 'Add a passkey' }).click();
    const naming = page.getByRole('dialog', { name: 'Name this passkey' });
    await expect(naming).toBeVisible();
    await naming.getByLabel('Name').fill(name);
    await naming.getByRole('button', { name: 'Save' }).click();
    await expect(naming).toBeHidden();
    await expect(page.getByRole('list', { name: 'Passkeys' }).getByText(name, { exact: true })).toBeVisible();
}

// signOut ends the session but keeps the page, and its authenticator.
async function signOut(person: Person) {
    await person.context.clearCookies();
    await person.page.goto('/admin/login');
    await settle(person.page);
}

// withoutAutofill makes the page's browser one that offers no passkeys in a
// field's autofill, so the sign-in page relies on its button. Chromium's
// virtual authenticator answers an autofill request at once, which would
// sign in before the button could be pressed.
async function withoutAutofill(page: Page) {
    await page.addInitScript(() => {
        Object.defineProperty(window.PublicKeyCredential, 'isConditionalMediationAvailable', {
            value: async () => false,
        });
    });
}

test('a passkey is added on Account and signs in with the button', async ({ browser, baseURL }) => {
    const pia = await signedIn(browser, baseURL!, 'pia@example.com');
    await addPasskey(pia.page, 'Test laptop');
    const { credentials } = await pia.cdp.send('WebAuthn.getCredentials', { authenticatorId: pia.authenticator });
    expect(credentials).toHaveLength(1);
    expect(credentials[0].isResidentCredential).toBe(true);
    await expectAccessible(pia.page, 'Account with a passkey');

    await withoutAutofill(pia.page);
    await signOut(pia);
    const button = pia.page.getByRole('button', { name: 'Sign in with a passkey' });
    await expect(button).toBeVisible();
    await expect(pia.page.getByLabel('Email')).toHaveAttribute('autocomplete', 'username webauthn');
    await expect(pia.page).toHaveURL(/\/admin\/login$/);
    await expectAccessible(pia.page, 'the sign-in page with passkeys');
    await button.click();
    await pia.page.waitForURL('**/admin/');
    await pia.page.goto('/admin/account');
    await expect(pia.page.getByText('Signed in with a passkey').first()).toBeVisible();
    await pia.context.close();
});

test('a passkey in the email field’s autofill signs in', async ({ browser, baseURL }) => {
    const paula = await signedIn(browser, baseURL!, 'paula@example.com');
    await addPasskey(paula.page, 'Autofill key');
    // The sign-in page starts a conditional request when it opens, so the
    // browser offers the passkey in the email field's autofill. Chromium's
    // virtual authenticator picks it at once, as a person choosing it would:
    // the page signs in without a click or a typed address.
    await paula.context.clearCookies();
    const signIn = paula.page.waitForResponse((r) => r.url().endsWith('/admin/passkeys/sign-in') && r.ok());
    const options = paula.page.waitForRequest(
        (r) => r.url().endsWith('/admin/passkeys/options') && r.postData()?.includes('"conditional":true') === true,
    );
    await paula.page.goto('/admin/login');
    await options;
    await signIn;
    await paula.page.waitForURL('**/admin/');
    await paula.page.goto('/admin/account');
    await expect(paula.page.getByText('Signed in with a passkey').first()).toBeVisible();
    await paula.context.close();
});

test('a passkey is renamed and removed', async ({ browser, baseURL }) => {
    const pia = await signedIn(browser, baseURL!, 'petra@example.com');
    await addPasskey(pia.page, 'Old phone');
    await pia.page.getByRole('button', { name: 'Rename Old phone' }).click();
    const naming = pia.page.getByRole('dialog', { name: 'Name this passkey' });
    await naming.getByLabel('Name').fill('Lost phone');
    await naming.getByRole('button', { name: 'Save' }).click();
    const list = pia.page.getByRole('list', { name: 'Passkeys' });
    await expect(list.getByText('Lost phone', { exact: true })).toBeVisible();

    await pia.page.getByRole('button', { name: 'Remove Lost phone' }).click();
    const confirm = pia.page.getByRole('dialog', { name: 'Remove the passkey “Lost phone”?' });
    await expectAccessible(pia.page, 'the remove passkey dialog');
    await confirm.getByRole('button', { name: 'Remove passkey' }).click();
    await expect(pia.page.getByText('You have no passkeys yet.')).toBeVisible();
    await pia.context.close();
});

test('two passkeys let you remove your password, and then both stay', async ({ browser, baseURL }) => {
    const pablo = await signedIn(browser, baseURL!, 'pablo@example.com');
    await addPasskey(pablo.page, 'Laptop');
    const remove = pablo.page.getByRole('button', { name: 'Remove password…' });
    await expect(remove).toBeDisabled();
    await expect(pablo.page.getByText('Add 2 passkeys first, so one lost device cannot lock you out.')).toBeVisible();

    // A second passkey, from a second authenticator (the first holds one for
    // this account already and would refuse).
    await pablo.cdp.send('WebAuthn.setAutomaticPresenceSimulation', {
        authenticatorId: pablo.authenticator,
        enabled: false,
    });
    await pablo.cdp.send('WebAuthn.removeVirtualAuthenticator', { authenticatorId: pablo.authenticator });
    pablo.authenticator = await addAuthenticator(pablo.cdp);
    await addPasskey(pablo.page, 'Phone');

    await expect(remove).toBeEnabled();
    await remove.click();
    const dialog = pablo.page.getByRole('dialog', { name: 'Remove your password?' });
    await expect(dialog).toBeVisible();
    await expectAccessible(pablo.page, 'the remove password dialog');
    await dialog.getByRole('button', { name: 'Remove password' }).click();
    await expect(
        toasts(pablo.page).getByText('Your password was removed. Sign in with a passkey from now on.'),
    ).toBeVisible();
    await expect(pablo.page.getByText(/You sign in with passkeys only/)).toBeVisible();

    // Neither passkey may go now.
    await pablo.page.getByRole('button', { name: 'Remove Laptop' }).click();
    await pablo.page
        .getByRole('dialog', { name: 'Remove the passkey “Laptop”?' })
        .getByRole('button', { name: 'Remove passkey' })
        .click();
    await expect(
        toasts(pablo.page).getByText(
            'You have no password, so you need at least 2 passkeys. Add another one or set a password first.',
        ),
    ).toBeVisible();
    await expect(pablo.page.getByRole('list', { name: 'Passkeys' }).getByText('Laptop', { exact: true })).toBeVisible();

    // The password no longer signs in; the passkey does.
    await withoutAutofill(pablo.page);
    await signOut(pablo);
    await pablo.page.getByLabel('Email').fill('pablo@example.com');
    await pablo.page.getByLabel('Password', { exact: true }).fill(admin.password);
    await pablo.page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(pablo.page.getByText('Wrong email or password.')).toBeVisible();
    await pablo.page.getByRole('button', { name: 'Sign in with a passkey' }).click();
    await pablo.page.waitForURL('**/admin/');
    await pablo.context.close();
});

test('an administrator removes a passkey on a lost device', async ({ browser, baseURL, page }) => {
    const owner = await signedIn(browser, baseURL!, 'pia@example.com');
    const name = `Stolen ${Date.now()}`;
    await addPasskey(owner.page, name);
    await owner.context.close();

    // The shared admin, on Users.
    await page.goto('/admin/users');
    await page.getByRole('link', { name: /Pia Passkey/ }).click();
    const section = page.getByRole('region', { name: 'Passkeys' });
    await expect(section.getByText(name, { exact: true })).toBeVisible();
    await expectAccessible(page, 'a user with passkeys on Users');
    await section.getByRole('button', { name: `Remove ${name}` }).click();
    await page
        .getByRole('dialog', { name: `Remove the passkey “${name}” of Pia Passkey?` })
        .getByRole('button', { name: 'Remove passkey' })
        .click();
    await expect(toasts(page).getByText(`The passkey ${name} of Pia Passkey was removed.`)).toBeVisible();
    await expect(section.getByText(name, { exact: true })).toHaveCount(0);
});
