// Checks the Fernhallow House starter in a browser (docs/starters.md): axe
// (WCAG 2.2 AA) on every page and every booking step at 390 and 1440 px, and
// each page's weight on a first visit at 390 px and device pixel ratios 1, 2
// and 3, against the 300 KB budget of ADR 0037. The booking steps are
// reached as a guest reaches them, by filling in and sending the forms:
// the held booking's page, the pretend payment provider's page, a failed
// payment, the payment being confirmed and the confirmation, and a hold
// that ran out (the server holds for BOOKING_HOLD_MINUTES, which
// fernhallow-check.sh sets to 2, so the check waits that long once), and
// a confirmed booking's link that has run out, before and after asking for
// a new one (with APP_KEY, which fernhallow-check.sh exports, the check
// signs the link with an expiry in the past). With --shots <dir> it saves
// full-page screenshots of the pages and steps at 390 and 1440 px, and, with
// FERNHALLOW_ADMIN and FERNHALLOW_ADMIN_PASSWORD, of the admin's bookings
// table and one booking at 1440 px, with its record actions: the main
// button and its menu, a row's menu and Cancel booking's dialog.
//
// scripts/fernhallow-check.sh builds the starter, serves it with a fresh
// database and runs this; to run it against one you serve yourself:
//
//   FERNHALLOW_URL=http://127.0.0.1:8296 node scripts/fernhallow-check.mjs [--shots <dir>] [--skip-axe] [--skip-weights]
//
// It uses Playwright and axe-core from admin/node_modules (npm ci in admin/).
// It exits 1 when axe finds a violation or a page is over budget.
import { createHmac } from 'node:crypto';
import { createRequire } from 'node:module';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(join(root, 'admin', 'package.json'));
const { chromium } = require('playwright');
const AxeBuilder = require('@axe-core/playwright').default;

const base = (process.env.FERNHALLOW_URL || 'http://127.0.0.1:8243').replace(/\/$/, '');
const args = process.argv.slice(2);
const opt = (name) => {
    const i = args.indexOf(name);
    return i >= 0 ? args[i + 1] : undefined;
};
const shots = opt('--shots');
const budget = 300 * 1024;
const tags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

// A stay past the demo bookings, and one the demo bookings fill (so the
// room step shows booked rooms).
const day = (n) => new Date(Date.now() + n * 86400000).toISOString().slice(0, 10);
const free = `check_in=${day(50)}&check_out=${day(53)}&guests=2`;
const busy = `check_in=${day(5)}&check_out=${day(8)}&guests=2`;

// Every kind of page, reached by its address.
const pages = {
    home: '/',
    rooms: '/rooms',
    room: '/rooms/orchard',
    breakfast: '/breakfast',
    village: '/the-village',
    privacy: '/privacy',
    credits: '/photo-credits',
    'step-1-dates': '/book',
    'step-1-errors': `/book/rooms?check_in=${day(8)}&check_out=${day(5)}&guests=2`,
    'step-2-room': `/book/rooms?${busy}&room=hayloft`,
    'step-2-free': `/book/rooms?${free}&room=orchard`,
    'step-3-details': `/book/details?${free}&room=orchard`,
    notfound: '/nowhere',
    // The other languages: longer words, other dates and prices.
    'home-fr': '/fr',
    'rooms-de': '/de/rooms',
    'room-fr': '/fr/rooms/hayloft',
    'village-de': '/de/das-dorf',
    'step-1-fr': '/fr/book',
    'step-2-de': `/de/book/rooms?${free}&room=orchard`,
    'step-3-fr': `/fr/book/details?${free}&room=orchard`,
};

let failed = false;
const report = { axe: { runs: 0, violations: [] }, weights: {} };
const browser = await chromium.launch();

async function settle(page) {
    await page.waitForLoadState('networkidle');
}

async function axe(page, where) {
    const result = await new AxeBuilder({ page }).withTags(tags).analyze();
    report.axe.runs++;
    for (const v of result.violations) {
        failed = true;
        const nodes = v.nodes.slice(0, 3).map((n) => n.target.join(' ') + (n.any[0]?.data?.contrastRatio ? ` (${n.any[0].data.contrastRatio}:1 ${n.any[0].data.fgColor} on ${n.any[0].data.bgColor})` : ''));
        report.axe.violations.push({ ...where, rule: v.id, nodes: v.nodes.length, where: nodes });
        console.log(`axe ${Object.values(where).join(' ')}: ${v.id} ×${v.nodes.length} ${nodes.join(' | ')}`);
    }
}

// hold fills in the details step and sends it, as a guest does, and waits
// for the held booking's page. Each run books a different room so none is
// taken, with its own email, as the site takes only a few bookings a day
// for one.
let booked = 0;
async function hold(page, beforeSubmit = () => {}) {
    const rooms = ['orchard', 'garden', 'mill', 'hayloft', 'dovecote', 'riverside'];
    const room = rooms[booked % rooms.length];
    const offset = 60 + 4 * Math.floor(booked / rooms.length);
    booked++;
    await page.goto(`${base}/book/details?check_in=${day(offset)}&check_out=${day(offset + 2)}&guests=2&room=${room}`);
    await page.fill('#guest_name', 'Ada Lovelace');
    await page.fill('#guest_email', `ada+${booked}@example.com`);
    await page.fill('#arrival_note', 'By train, at about four.');
    beforeSubmit();
    await Promise.all([page.waitForURL(/\/book\/stay\//), page.click('button[type=submit]')]);
    await settle(page);
}

// pay goes from a held booking's page to the provider's and pays (or makes
// the payment fail), and waits to be back on the booking's page.
async function pay(page, succeed = true) {
    await Promise.all([page.waitForURL(/\/fakepay\/checkout/), page.locator('form[action*="/pay?"] button[type=submit]').click()]);
    await settle(page);
    const button = succeed ? /^Pay £/ : 'Make the payment fail';
    await Promise.all([page.waitForURL(/\/book\/stay\//), page.getByRole('button', { name: button }).click()]);
    await settle(page);
}

// confirmed waits for the booking's page to be the confirmation: the page
// checks again every few seconds while the worker confirms the payment.
async function confirmed(page) {
    await page.getByRole('heading', { name: 'Your room is booked' }).waitFor({ timeout: 30000 });
    await settle(page);
}

// book holds a stay and pays, and waits for the confirmation.
async function book(page, beforeSubmit = () => {}) {
    await hold(page, beforeSubmit);
    await pay(page);
    await confirmed(page);
}

// The booking's page and the provider's at each step of a payment: held,
// the provider's page, failed, the payment being confirmed (when the worker
// has not confirmed it yet) and the confirmation. visit is called on each.
async function payment(page, visit) {
    await hold(page);
    await visit('step-4-held');
    await Promise.all([page.waitForURL(/\/fakepay\/checkout/), page.locator('form[action*="/pay?"] button[type=submit]').click()]);
    await settle(page);
    await visit('fakepay');
    await Promise.all([page.waitForURL(/\/book\/stay\//), page.getByRole('button', { name: 'Make the payment fail' }).click()]);
    await settle(page);
    await visit('step-4-failed');
    // The worker is paused while the guest pays, so the page shows the
    // payment being confirmed, then let go to confirm it.
    if (workerPid) process.kill(workerPid, 'SIGSTOP');
    try {
        await pay(page);
        if (await page.getByRole('heading', { name: 'Confirming your payment' }).count()) {
            await visit('step-4-paying');
        }
    } finally {
        if (workerPid) process.kill(workerPid, 'SIGCONT');
    }
    await confirmed(page);
    await visit('step-5-confirmed');
}

// expiredLink is a booking's link signed as the site signs it
// (go.laravel.com/urls: HMAC-SHA256 of the address with the app's key), but
// with an expiry an hour ago; null without APP_KEY.
function expiredLink(link) {
    const key = process.env.APP_KEY;
    if (!key) return null;
    const u = new URL(link);
    const kept = u.search
        .slice(1)
        .split('&')
        .filter((p) => p && !p.startsWith('signature=') && !p.startsWith('payment='))
        .map((p) => (p.startsWith('expires=') ? `expires=${Math.floor(Date.now() / 1000) - 3600}` : p));
    const signed = `${base}${u.pathname}?${kept.join('&')}`;
    return `${signed}&signature=${createHmac('sha256', key).update(signed).digest('hex')}`;
}

// A confirmed booking's link that has run out, then the page after asking
// for a new one. visit is called on each.
async function linkExpired(page, visit) {
    const link = expiredLink(page.url());
    if (!link) return;
    await page.goto(link);
    await page.getByRole('heading', { name: 'This link has expired' }).waitFor();
    await settle(page);
    await visit('link-expired');
    await Promise.all([page.waitForLoadState('load'), page.getByRole('button', { name: 'Email me a new link' }).click()]);
    await page.getByText('We have emailed a new link').waitFor();
    await settle(page);
    await visit('link-sent');
}

// The queue worker's process, which fernhallow-check.sh names.
const workerPid = Number(process.env.FERNHALLOW_WORKER_PID || 0);

// A hold started now, to be checked once it has run out: first its grace,
// while a payment made in time may still be on its way (ending), then
// released (expired), which the page reloads itself into.
let expiring;
async function startExpiring() {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    const page = await context.newPage();
    await hold(page);
    expiring = { url: page.url(), at: Date.now() + holdMinutes * 60000 + 2000 };
    await context.close();
}
async function expired(page, visit = async () => {}) {
    const wait = expiring.at - Date.now();
    if (wait > 0) {
        console.log(`waiting ${Math.ceil(wait / 1000)} s for a hold to run out`);
        await page.waitForTimeout(wait);
    }
    await page.goto(expiring.url);
    await settle(page);
    if (await page.locator('[data-state="ending"]').count()) {
        await visit('step-4-ending');
        console.log('waiting for the hold\'s grace to end');
    }
    await page.locator('[data-state="expired"]').waitFor({ timeout: 300000 });
    await page.getByRole('heading', { name: 'Your hold has ended' }).waitFor();
    await settle(page);
}
const holdMinutes = Number(process.env.BOOKING_HOLD_MINUTES || 2);
await startExpiring();

if (!args.includes('--skip-axe')) {
    for (const width of [390, 1440]) {
        for (const [name, path] of Object.entries(pages)) {
            const context = await browser.newContext({ viewport: { width, height: 900 } });
            const page = await context.newPage();
            await page.goto(base + path);
            await settle(page);
            await axe(page, { page: name, width });
            await context.close();
        }
        const context = await browser.newContext({ viewport: { width, height: 900 } });
        const page = await context.newPage();
        await payment(page, (name) => axe(page, { page: name, width }));
        await linkExpired(page, (name) => axe(page, { page: name, width }));
        await expired(page, (name) => axe(page, { page: name, width }));
        await axe(page, { page: 'step-4-expired', width });
        await context.close();
    }
    console.log(`axe: ${report.axe.runs} runs, ${report.axe.violations.length} violations`);
}

async function weigh(name, dpr, go) {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: dpr, isMobile: true });
    const page = await context.newPage();
    const sizes = new Map();
    let counting = false;
    page.on('response', async (res) => {
        if (!counting) return;
        try {
            sizes.set(res.url(), { type: res.request().resourceType(), bytes: (await res.body()).length });
        } catch {
            // a redirect has no body
        }
    });
    await go(page, () => (counting = true));
    await page.waitForTimeout(300);
    await page.waitForLoadState('networkidle');
    const parts = {};
    let total = 0;
    for (const { type, bytes } of sizes.values()) {
        total += bytes;
        parts[type] = (parts[type] || 0) + bytes;
    }
    report.weights[`${name}@${dpr}x`] = { total, parts };
    if (total > budget) {
        failed = true;
        console.log(`weight ${name} @${dpr}x: ${Math.round(total / 1024)} KB, over the 300 KB budget ${JSON.stringify(parts)}`);
    }
    await context.close();
}

if (!args.includes('--skip-weights')) {
    for (const [name, path] of Object.entries(pages)) {
        for (const dpr of [1, 2, 3]) {
            await weigh(name, dpr, async (page, start) => {
                start();
                await page.goto(base + path, { waitUntil: 'networkidle' });
            });
        }
    }
    // The confirmation, reached from the details step: what the browser
    // fetches from sending the form on.
    for (const dpr of [1, 2, 3]) {
        await weigh('step-5-confirmed', dpr, async (page, start) => {
            await book(page, start);
        });
    }
    const rows = Object.entries(report.weights);
    const max = rows.reduce((a, [k, v]) => (v.total > a[1] ? [k, v.total] : a), ['', 0]);
    console.log(`weights: heaviest ${max[0]} ${Math.round(max[1] / 1024)} KB`);
    for (const [k, v] of rows) console.log(`  ${k.padEnd(24)} ${Math.round(v.total / 1024)} KB`);
}

if (shots) {
    mkdirSync(shots, { recursive: true });
    const shotPages = ['home', 'rooms', 'room', 'step-1-dates', 'step-1-errors', 'step-2-room', 'step-3-details', 'breakfast', 'notfound'];
    async function shoot(page, file) {
        await page.evaluate(() => document.querySelectorAll('img[loading=lazy]').forEach((i) => (i.loading = 'eager')));
        await page.waitForLoadState('networkidle');
        await page.waitForTimeout(200);
        await page.screenshot({ path: join(shots, file), fullPage: true });
    }
    for (const width of [1440, 390]) {
        for (const name of shotPages) {
            const context = await browser.newContext({ viewport: { width, height: width < 500 ? 844 : 900 }, deviceScaleFactor: width < 500 ? 2 : 1 });
            const page = await context.newPage();
            await page.goto(base + pages[name], { waitUntil: 'networkidle' });
            await shoot(page, `${name}-${width}.png`);
            await context.close();
        }
        const context = await browser.newContext({ viewport: { width, height: width < 500 ? 844 : 900 }, deviceScaleFactor: width < 500 ? 2 : 1 });
        const page = await context.newPage();
        await payment(page, (name) => shoot(page, `${name}-${width}.png`));
        await linkExpired(page, (name) => shoot(page, `${name}-${width}.png`));
        await expired(page, (name) => shoot(page, `${name}-${width}.png`));
        await shoot(page, `step-4-expired-${width}.png`);
        await context.close();
    }
    if (process.env.FERNHALLOW_ADMIN) {
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        await page.goto(base + '/admin/login');
        await page.locator('input[type=email]').fill(process.env.FERNHALLOW_ADMIN);
        await page.locator('input[type=password]').fill(process.env.FERNHALLOW_ADMIN_PASSWORD);
        await page.keyboard.press('Enter');
        await page.waitForURL((u) => !u.pathname.endsWith('/login'));
        await page.goto(base + '/admin/collections/bookings?view=table', { waitUntil: 'networkidle' });
        await page.waitForTimeout(500);
        await page.screenshot({ path: join(shots, 'admin-bookings-1440.png'), fullPage: true });
        // The first booking in the table, in the editor.
        await page.locator('table tbody tr a').first().click();
        await page.waitForLoadState('networkidle');
        await page.waitForTimeout(500);
        await page.screenshot({ path: join(shots, 'admin-booking-1440.png'), fullPage: true });

        // The record actions (ADR 0050): a confirmed booking's Check in and
        // its menu, the table's row menu, and Cancel booking's dialog.
        const settle = async () => {
            await page.waitForLoadState('networkidle');
            await page.waitForTimeout(400);
        };
        await page.goto(base + '/admin/collections/bookings?view=table', { waitUntil: 'networkidle' });
        const confirmed = page.locator('table tbody tr', { hasText: 'Confirmed' }).first();
        // Reaching the button may scroll the table, which closes a menu
        // fixed to the window: open it again once it is in view.
        const rowMenu = confirmed.getByRole('button', { name: /^Actions for / });
        await rowMenu.scrollIntoViewIfNeeded();
        await page.waitForTimeout(200);
        await rowMenu.click();
        await page.getByRole('menu').waitFor();
        await page.waitForTimeout(300);
        await page.screenshot({ path: join(shots, 'admin-booking-row-menu-1440.png') });
        await page.keyboard.press('Escape');
        await confirmed.locator('a').first().click();
        await settle();
        await page.screenshot({ path: join(shots, 'admin-booking-action-1440.png') });
        await page.getByRole('button', { name: 'Other actions' }).click();
        await page.waitForTimeout(300);
        await page.screenshot({ path: join(shots, 'admin-booking-action-menu-1440.png') });
        await page.getByRole('menuitem', { name: 'Cancel booking…' }).click();
        await page.waitForTimeout(300);
        await page.getByRole('dialog').getByRole('textbox').fill('The guest phoned: their train was cancelled.');
        await page.screenshot({ path: join(shots, 'admin-booking-cancel-1440.png') });
        await context.close();
    }
    console.log(`screenshots in ${shots}`);
}

await browser.close();
if (process.env.FERNHALLOW_REPORT) {
    writeFileSync(process.env.FERNHALLOW_REPORT, JSON.stringify(report, null, 1));
}
process.exit(failed ? 1 : 0);
