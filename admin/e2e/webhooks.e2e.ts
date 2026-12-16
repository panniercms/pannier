import type { Browser, Page } from '@playwright/test';
import { execFile } from 'node:child_process';
import { createHmac } from 'node:crypto';
import http from 'node:http';
import type { AddressInfo } from 'node:net';

import { expect, expectAccessible, settle, signInWithForm, test, toasts } from './fixtures';

// Webhooks (ADR 0045, phase 2): an administrator creates a webhook to a
// receiver this test runs on loopback (global-setup.ts allows private
// hosts), copies its secret, shown once, sends a test, which the receiver
// can verify, opens the delivery log and redelivers the test with the same
// webhook-id. Nothing leaves the machine.

test.describe.configure({ mode: 'serial' });

interface Received {
    headers: http.IncomingHttpHeaders;
    body: string;
}

function receiver(): Promise<{ url: string; got: Received[]; close: () => void }> {
    const got: Received[] = [];
    const server = http.createServer((req, res) => {
        let body = '';
        req.on('data', (chunk) => (body += chunk));
        req.on('end', () => {
            got.push({ headers: req.headers, body });
            res.writeHead(204).end();
        });
    });
    return new Promise((resolve) => {
        server.listen(0, '127.0.0.1', () => {
            const { port } = server.address() as AddressInfo;
            resolve({ url: `http://127.0.0.1:${port}/hook`, got, close: () => server.close() });
        });
    });
}

// verify is the docs' JavaScript snippet: Standard Webhooks v1.
function verify(secret: string, headers: http.IncomingHttpHeaders, body: string): boolean {
    const key = Buffer.from(secret.replace(/^whsec_/, ''), 'base64');
    const id = String(headers['webhook-id']);
    const ts = String(headers['webhook-timestamp']);
    if (!/^\d+$/.test(ts) || Math.abs(Date.now() / 1000 - Number(ts)) > 300) {
        return false;
    }
    const want = createHmac('sha256', key).update(`${id}.${ts}.`).update(body).digest('base64');
    return String(headers['webhook-signature'] ?? '')
        .split(' ')
        .some((part) => part === `v1,${want}`);
}

test('creating a webhook, its secret once, Send test, the log and Redeliver', async ({ page }) => {
    const hook = await receiver();
    try {
        await page.goto('/admin/webhooks');
        await settle(page);
        await expect(page.getByRole('heading', { name: 'Webhooks', level: 1 })).toBeVisible();
        await expectAccessible(page, 'the Webhooks tool');

        await page.getByRole('button', { name: 'New webhook' }).click();
        const dialog = page.getByRole('dialog', { name: 'New webhook' });
        await dialog.getByRole('textbox', { name: /^Name/ }).fill('Site rebuild');
        await dialog.getByRole('textbox', { name: /^URL/ }).fill(hook.url);
        await expect(dialog.getByRole('checkbox', { name: 'record.published' })).toBeChecked();
        // Phase 3's families are offered, and a form's answers are opt-in.
        await expect(dialog.getByRole('checkbox', { name: 'Every submission.* event' })).not.toBeChecked();
        await expect(dialog.getByRole('checkbox', { name: 'review.changes_requested' })).toBeVisible();
        await expect(dialog.getByRole('checkbox', { name: /^Submitted values/ })).not.toBeChecked();
        await expectAccessible(page, 'the new webhook form');
        await dialog.getByRole('button', { name: 'Create webhook' }).click();

        await page.waitForURL(/\/admin\/webhooks\/[0-9a-f-]{36}$/);
        await expect(toasts(page).getByText(/The webhook Site rebuild was created/)).toBeVisible();
        const secret = (await page.getByTestId('webhook-secret').textContent()) ?? '';
        expect(secret).toMatch(/^whsec_[A-Za-z0-9+/]{43}=$/);
        await expectAccessible(page, 'a webhook with its new secret');

        // Shown once: a reload has no secret.
        await page.reload();
        await settle(page);
        await expect(page.getByTestId('webhook-secret')).toHaveCount(0);
        await expect(page.getByText(/It is shown only when it is made/)).toBeVisible();

        // Send test: delivered, and the receiver can verify it.
        await page.getByRole('button', { name: 'Send test' }).click();
        const test = page.getByRole('dialog', { name: 'Test delivery' });
        await expect(test.getByText(/Delivered: the receiver answered 204/)).toBeVisible();
        expect(hook.got).toHaveLength(1);
        const first = hook.got[0]!;
        expect(JSON.parse(first.body).type).toBe('webhook.test');
        expect(verify(secret, first.headers, first.body)).toBe(true);
        expect(
            verify(
                secret.replace(/^whsec_(.)/, (_, c: string) => 'whsec_' + (c === 'A' ? 'B' : 'A')),
                first.headers,
                first.body,
            ),
        ).toBe(false);
        await expectAccessible(page, 'the test result');
        await test.getByRole('button', { name: 'Close' }).click();

        // The delivery log holds it; Redeliver sends it again with the same
        // webhook-id.
        await page.getByRole('link', { name: 'Deliveries' }).click();
        await page.waitForURL(/\/deliveries/);
        await settle(page);
        const table = page.getByRole('table');
        await expect(table.getByRole('row').filter({ hasText: 'webhook.test' })).toContainText('Delivered');
        await expectAccessible(page, 'the delivery log');
        await table.getByRole('row').filter({ hasText: 'webhook.test' }).getByRole('link').click();
        const message = page.getByRole('dialog', { name: 'Message' });
        await expect(message.getByText(/Attempt 1/)).toBeVisible();
        await expectAccessible(page, 'a message with its attempts');
        await message.getByRole('button', { name: 'Redeliver' }).click();
        await expect(toasts(page).getByText('The message was delivered again.')).toBeVisible();
        await expect.poll(() => hook.got.length).toBe(2);
        expect(hook.got[1]!.headers['webhook-id']).toBe(first.headers['webhook-id']);
        expect(verify(secret, hook.got[1]!.headers, hook.got[1]!.body)).toBe(true);
    } finally {
        hook.close();
    }
});

// deliver runs a delivery pass, as the every-minute task would, on the
// server's database (global-setup.ts). Asynchronously, so this process's
// receiver can answer meanwhile.
function deliver(): Promise<void> {
    const cmd = JSON.parse(process.env.PANNIER_E2E_COMMAND ?? '{}') as {
        binary: string;
        cwd: string;
        env: NodeJS.ProcessEnv;
    };
    return new Promise((resolve, reject) => {
        execFile(cmd.binary, ['pannier:webhooks', 'deliver'], { cwd: cmd.cwd, env: cmd.env }, (err) =>
            err ? reject(err) : resolve(),
        );
    });
}

async function signInAs(browser: Browser, baseURL: string | undefined, email: string): Promise<Page> {
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const page = await context.newPage();
    await signInWithForm(page, email);
    return page;
}

// The log keeps each body's role (ADR 0045, note of 2026-12-10): someone
// who may read the Webhooks tool, with a role below the webhook's, sees
// that a message was sent but not its body, and cannot send it again.
test('a body written as a stronger role is not shown to a weaker one', async ({ page, browser, baseURL }) => {
    const hook = await receiver();
    try {
        await page.goto('/admin/webhooks');
        await settle(page);
        await page.getByRole('button', { name: 'New webhook' }).click();
        const dialog = page.getByRole('dialog', { name: 'New webhook' });
        await dialog.getByRole('textbox', { name: /^Name/ }).fill('Admin feed');
        await dialog.getByRole('textbox', { name: /^URL/ }).fill(hook.url);
        await dialog.getByRole('checkbox', { name: 'Every record.* event' }).check();
        await dialog.getByRole('combobox', { name: /^Reads as/ }).selectOption('admin');
        await dialog.getByRole('checkbox', { name: /^The record/ }).check();
        await dialog.getByRole('button', { name: 'Create webhook' }).click();
        await page.waitForURL(/\/admin\/webhooks\/[0-9a-f-]{36}$/);
        const webhook = new URL(page.url()).pathname;

        const name = `Hidden author ${Math.random().toString(36).slice(2, 7)}`;
        await page.goto('/admin/collections/authors/new');
        await settle(page);
        await page.getByRole('textbox', { name: /^Name/ }).first().fill(name);
        await page.getByRole('button', { name: /^(Save|Create|Create draft)$/ }).click();
        await page.waitForURL(/\/admin\/collections\/authors\/[0-9a-f-]{36}/);
        await deliver();
        await expect.poll(() => hook.got.some((r) => r.body.includes(name))).toBe(true);

        const hana = await signInAs(browser, baseURL, 'hana@example.com');
        await hana.goto(`${webhook}/deliveries`);
        await settle(hana);
        const row = hana.getByRole('table').getByRole('row').filter({ hasText: 'record.created' }).first();
        await expect(row).toContainText('Delivered');
        await row.getByRole('link').click();
        const message = hana.getByRole('dialog', { name: 'Message' });
        await expect(message.getByText(/written as a role that may see more than yours/)).toBeVisible();
        await expect(message.getByText(name)).toHaveCount(0);
        await expect(message.getByRole('button', { name: 'Redeliver' })).toHaveCount(0);
        await expectAccessible(hana, 'a message whose body is not shown');
        await hana.context().close();

        // The administrator, whose role covers Admin, sees it.
        await page.goto(`${webhook}/deliveries`);
        await settle(page);
        await page
            .getByRole('table')
            .getByRole('row')
            .filter({ hasText: 'record.created' })
            .first()
            .getByRole('link')
            .click();
        await expect(page.getByRole('dialog', { name: 'Message' }).getByText(name, { exact: false })).toBeVisible();
    } finally {
        hook.close();
    }
});
