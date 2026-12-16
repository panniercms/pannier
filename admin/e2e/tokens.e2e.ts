import type { Page } from '@playwright/test';

import { admin } from './account';
import { expect, settle, test } from './fixtures';

// API tokens in the admin (ADR 0031, phase 2): created with an expiry and
// permissions, shown once, rotated with a grace period, and revoked; and a
// service account's tokens on Users. Each test uses its own token name, as
// the tests share one admin.

const secret = /^pannier_1_[A-Za-z0-9_-]{43}$/;

// confirmIfAsked passes "Confirm it's you", which creating or rotating a
// token asks for unless the admin proved who they are in the last 5
// minutes (ADR 0038, note of 2026-12-11). Whether it asks depends on when
// global-setup signed in, so it waits for either the question or the new
// secret.
async function confirmIfAsked(page: Page) {
    const ask = page.getByRole('dialog', { name: 'Confirm it’s you' });
    await expect(ask.or(page.getByTestId('token-secret'))).toBeVisible();
    if (await ask.isVisible()) {
        await ask.getByLabel('Current password').fill(admin.password);
        await ask.getByRole('button', { name: 'Confirm', exact: true }).click();
        await expect(ask).toBeHidden();
    }
}

test('a token is created with an expiry and permissions, shown once, rotated and revoked', async ({ page }) => {
    const name = `E2E build ${Date.now()}`;
    await page.goto('/admin/account');
    await settle(page);
    await page.getByRole('button', { name: 'New token' }).click();
    const create = page.getByRole('dialog', { name: 'New API token' });
    await expect(create).toBeVisible();
    await create.getByLabel('Name').fill(name);
    await create.getByLabel('Expires after').selectOption('30');
    await create.getByRole('checkbox', { name: /Limit what this token may do/ }).check();
    // Read, Edit, Delete, Publish and Read drafts are None, Own or All (ADR 0043).
    await create.getByRole('combobox', { name: 'Read Articles', exact: true }).selectOption('all');
    await create.getByRole('button', { name: 'Create token' }).click();
    await confirmIfAsked(page);
    await expect(create).toBeHidden();

    const shown = page.getByTestId('token-secret');
    await expect(shown).toHaveText(secret);
    const first = (await shown.textContent()) ?? '';
    const row = page.getByRole('listitem').filter({ hasText: name });
    await expect(row.getByText('Limited permissions')).toBeVisible();
    await expect(row.getByText(/^Expires /)).toBeVisible();

    // Shown once: gone after the next visit.
    await page.reload();
    await expect(page.getByTestId('token-secret')).toHaveCount(0);

    // Rotate: a new secret, and the old one works for the grace period.
    await page.getByRole('button', { name: `Rotate ${name}` }).click();
    const rotate = page.getByRole('dialog', { name: `Rotate “${name}”?` });
    await expect(rotate.getByLabel('The old secret keeps working')).toHaveValue('24');
    await rotate.getByRole('button', { name: 'Rotate' }).click();
    await confirmIfAsked(page);
    await expect(rotate).toBeHidden();
    await expect(page.getByTestId('token-secret')).toHaveText(secret);
    expect(await page.getByTestId('token-secret').textContent()).not.toBe(first);
    await expect(
        page
            .getByRole('listitem')
            .filter({ hasText: name })
            .getByText(/old secret works until/),
    ).toBeVisible();

    // Revoke.
    await page.getByRole('button', { name: `Revoke ${name}` }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Revoke' }).click();
    await expect(page.getByRole('listitem').filter({ hasText: name })).toHaveCount(0);
});

test('creating a token asks “Confirm it’s you” once the last proof is over 5 minutes old', async ({ page }) => {
    const name = `E2E confirm ${Date.now()}`;
    // The browser's clock moves on 6 minutes, so the page counts the
    // sign-in's proof as run out and asks before it sends anything.
    await page.clock.install();
    await page.goto('/admin/account');
    await settle(page);
    await page.clock.fastForward('06:00');
    await page.getByRole('button', { name: 'New token' }).click();
    const create = page.getByRole('dialog', { name: 'New API token' });
    await create.getByLabel('Name').fill(name);
    await create.getByRole('button', { name: 'Create token' }).click();
    const ask = page.getByRole('dialog', { name: 'Confirm it’s you' });
    await expect(ask).toBeVisible();
    await expect(page.getByTestId('token-secret')).toHaveCount(0);
    await ask.getByLabel('Current password').fill('not the password');
    await ask.getByRole('button', { name: 'Confirm', exact: true }).click();
    await expect(ask.getByText('This is not your current password.')).toBeVisible();
    await ask.getByLabel('Current password').fill(admin.password);
    await ask.getByRole('button', { name: 'Confirm', exact: true }).click();
    await expect(ask).toBeHidden();
    await expect(page.getByTestId('token-secret')).toHaveText(secret);

    await page.getByRole('button', { name: `Revoke ${name}` }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Revoke' }).click();
    await expect(page.getByRole('listitem').filter({ hasText: name })).toHaveCount(0);
});

test('the token dialog is reached and left with the keyboard', async ({ page }) => {
    await page.goto('/admin/account');
    await settle(page);
    const open = page.getByRole('button', { name: 'New token' });
    await open.focus();
    await page.keyboard.press('Enter');
    const create = page.getByRole('dialog', { name: 'New API token' });
    await expect(create.getByLabel('Name')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(create).toBeHidden();
});

test('a service account gets its tokens on Users', async ({ page }) => {
    await page.goto('/admin/users');
    await page.getByRole('link', { name: /Deploy bot/ }).click();
    await expect(page.getByText('CI deploy')).toBeVisible();
    await expect(page.getByText('A service account has no password and cannot sign in.')).toBeVisible();
    const name = `Indexer ${Date.now()}`;
    await page.getByRole('button', { name: 'New token' }).click();
    const create = page.getByRole('dialog', { name: 'New API token for Deploy bot' });
    await create.getByLabel('Name').fill(name);
    await create.getByRole('button', { name: 'Create token' }).click();
    await confirmIfAsked(page);
    await expect(page.getByTestId('token-secret')).toHaveText(secret);
    await expect(page.getByRole('listitem').filter({ hasText: name })).toBeVisible();
});

// Agent tokens (ADR 0039): their own kind, with safe permissions to start
// (read and save drafts, never publish or delete), and the panel that says
// how to connect an agent, with the endpoint and the token filled in.
test('an agent token is created with safe permissions, and shows how to connect', async ({ page }) => {
    const name = `E2E agent ${Date.now()}`;
    await page.goto('/admin/account');
    await settle(page);
    await page.getByRole('button', { name: 'New token' }).click();
    const create = page.getByRole('dialog', { name: 'New API token' });
    await create.getByRole('radio', { name: /Agent token/ }).check();
    await expect(create.getByLabel('Expires after')).toHaveValue('30');
    // Safe to start: read and drafts, no publish or delete; no system rows.
    await expect(create.getByRole('combobox', { name: 'Edit Every collection', exact: true })).toHaveValue('all');
    await expect(create.getByRole('combobox', { name: 'Publish Every collection', exact: true })).toHaveValue('none');
    await expect(create.getByRole('combobox', { name: 'Delete Every collection', exact: true })).toHaveValue('none');
    await expect(create.getByRole('checkbox', { name: /Users$/ })).toHaveCount(0);
    await create.getByLabel('Name').fill(name);
    await create.getByRole('button', { name: 'Create token' }).click();
    await confirmIfAsked(page);
    await expect(create).toBeHidden();

    const shown = page.getByTestId('token-secret');
    await expect(shown).toHaveText(secret);
    const plain = (await shown.textContent()) ?? '';
    const connect = page.getByRole('region', { name: 'Connect an agent' });
    await expect(connect.getByLabel('MCP endpoint', { exact: true })).toHaveText(/\/mcp$/);
    await expect(connect.getByLabel('Claude Code, in a terminal', { exact: true })).toContainText(`Bearer ${plain}`);
    await expect(connect.getByLabel(/^Clients that run.*stdio/)).toContainText(
        `PANNIER_TOKEN=${plain} go run . pannier:mcp`,
    );
    const row = page.getByRole('listitem').filter({ hasText: name });
    await expect(row.getByText('Agent', { exact: true })).toBeVisible();

    // It works at the MCP endpoint, and not at the REST API.
    const rest = await page.request.get('/api/v1/articles', { headers: { Authorization: `Bearer ${plain}` } });
    expect(rest.status()).toBe(403);
    const mcp = await page.request.post('/mcp', {
        headers: { Authorization: `Bearer ${plain}`, Accept: 'application/json, text/event-stream' },
        data: {
            jsonrpc: '2.0',
            id: 1,
            method: 'initialize',
            params: { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'e2e', version: '1' } },
        },
    });
    expect(mcp.status()).toBe(200);

    await page.getByRole('button', { name: `Revoke ${name}` }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Revoke' }).click();
    await expect(page.getByRole('listitem').filter({ hasText: name })).toHaveCount(0);
});
