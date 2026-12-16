import type { Page } from '@playwright/test';
import { createHmac } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

import { admin } from './account';
import { expect, expectAccessible, settle, test } from './fixtures';

// The page a role that requires two-step sign-in sends people to (ADR 0038,
// note of 2026-12-11), in Greek: every step is in Greek, no button cuts
// its words, and nothing scrolls sideways at 390 and 1440 px wide. The
// browser asks for Greek and Greta's admin language is "Automatic", as in
// labels.e2e.ts.
//
// With PANNIER_E2E_SHOTS=<dir>, each step at each width is saved there as
// required-two-factor-el-<step>-<width>.png, for a person to look at.

test.use({ locale: 'el-GR', storageState: { cookies: [], origins: [] } });

const shots = process.env.PANNIER_E2E_SHOTS;
const widths = [390, 1440];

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

// Words in Latin letters that belong in the Greek page: the role's label,
// which is the site's own, and the names Greek keeps as they are.
const latin = new Set(['Guarded', 'PIN', 'QR']);

// check looks at one step at each width: Greek only, no button wider than
// its words allow, no sideways scroll; and saves it when asked to.
async function check(page: Page, step: string) {
    await expect(page.locator('html')).toHaveAttribute('lang', 'el');
    const words = await page.locator('main').evaluate((main) => {
        const copy = main.cloneNode(true) as HTMLElement;
        // The key and the codes are letters and digits, not words.
        copy.querySelectorAll('[data-testid="totp-secret"], [data-testid="recovery-codes"]').forEach((n) => n.remove());
        const labels = [...main.querySelectorAll('[aria-label]')].map((n) => n.getAttribute('aria-label'));
        return [copy.innerText, ...labels].join(' ').match(/[A-Za-z]{2,}/g) ?? [];
    });
    expect(
        words.filter((w) => !latin.has(w)),
        `${step}: English left in the Greek page`,
    ).toEqual([]);
    for (const width of widths) {
        await page.setViewportSize({ width, height: 900 });
        const extra = await page.evaluate(
            () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        );
        expect(extra, `${step} at ${width} px scrolls sideways`).toBeLessThanOrEqual(0);
        const cut = await page.locator('main').evaluate((main) =>
            [...main.querySelectorAll<HTMLElement>('button, a')]
                .filter((b) => b.offsetParent !== null)
                .filter((b) => {
                    const box = b.getBoundingClientRect();
                    const outer = main.getBoundingClientRect();
                    return (
                        b.scrollWidth > b.clientWidth + 1 || box.right > outer.right + 1 || box.left < outer.left - 1
                    );
                })
                .map((b) => b.innerText.trim()),
        );
        expect(cut, `${step} at ${width} px: buttons cut or outside the card`).toEqual([]);
        if (shots) {
            fs.mkdirSync(shots, { recursive: true });
            await page.screenshot({
                path: path.join(shots, `required-two-factor-el-${step}-${width}.png`),
                fullPage: true,
            });
        }
    }
}

test('the required two-step sign-in page in Greek', async ({ page }) => {
    await page.goto('/admin/login');
    await page.getByLabel('Email').fill('greta@example.com');
    await page.getByLabel('Κωδικός πρόσβασης', { exact: true }).fill(admin.password);
    await page.getByRole('button', { name: 'Σύνδεση', exact: true }).click();
    await page.waitForURL('**/admin/two-factor/required');
    await settle(page);

    await expect(page.getByRole('heading', { level: 1, name: 'Ρύθμιση σύνδεσης σε δύο βήματα' })).toBeVisible();
    await expect(
        page.getByText('Ο ρόλος σας, Guarded, απαιτεί σύνδεση σε δύο βήματα.', { exact: false }),
    ).toBeVisible();
    await check(page, 'start');
    await expectAccessible(page, 'the required two-step sign-in page in Greek');

    await page.getByRole('button', { name: 'Ρύθμιση εφαρμογής ελέγχου ταυτότητας' }).click();
    const secret = (await page.getByTestId('totp-secret').innerText()).replace(/\s/g, '');
    await check(page, 'app');

    // A wrong code says so in Greek.
    await page.getByLabel('Εισαγάγετε τον κωδικό που δείχνει τώρα η εφαρμογή').fill('000000');
    await page.getByRole('button', { name: 'Ενεργοποίηση' }).click();
    await expect(page.locator('#totp-code')).toHaveAttribute('aria-invalid', 'true');
    await check(page, 'wrong-code');

    await page.getByLabel('Εισαγάγετε τον κωδικό που δείχνει τώρα η εφαρμογή').fill(totp(secret));
    await page.getByRole('button', { name: 'Ενεργοποίηση' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Η σύνδεση σε δύο βήματα ενεργοποιήθηκε' })).toBeVisible();
    await expect(page.getByTestId('recovery-codes').getByRole('listitem')).toHaveCount(10);
    await check(page, 'recovery-codes');
    // Each code is on one line, inside its box, at each width.
    for (const width of widths) {
        await page.setViewportSize({ width, height: 900 });
        const broken = await page.getByTestId('recovery-codes').evaluate((list) => {
            const box = list.getBoundingClientRect();
            return [...list.querySelectorAll('li')]
                .filter((li) => {
                    const r = li.getBoundingClientRect();
                    const line = parseFloat(getComputedStyle(li).lineHeight);
                    return r.height > line * 1.5 || li.scrollWidth > li.clientWidth + 1 || r.right > box.right;
                })
                .map((li) => li.textContent);
        });
        expect(broken, `recovery codes broken at ${width} px`).toEqual([]);
    }
    await expectAccessible(page, 'the recovery codes in Greek');

    await page.getByRole('link', { name: 'Συνέχεια' }).click();
    await page.waitForURL(/\/admin\/$/);
});
