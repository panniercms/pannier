// Checks the Studio starter in a browser, in each of its themes
// (docs/starters.md): axe (WCAG 2.2 AA) on every page at 390 and 1440 px in
// the light and dark schemes, and each page's weight on a first visit at
// 390 px and device pixel ratios 1, 2 and 3, against the 300 KB budget of
// ADR 0037. With --shots <dir> it also saves full-page screenshots, as
// <dir>/<theme>/<page>-<width>[-dark].png.
//
// The scheme is given with ?scheme= as well as the browser's preference,
// since Bold is dark whatever the device prefers: "light" checks its light
// variant.
//
// scripts/studio-themes.sh builds Studio, serves it with a fresh database
// and runs this; to run it against a Studio you serve yourself
// (APP_ENV=local, which allows ?theme= and ?scheme=):
//
//   STUDIO_URL=http://127.0.0.1:8295 node scripts/studio-themes.mjs [--themes warm,bold] [--shots /tmp/shots] [--skip-axe] [--skip-weights] [--skip-bar]
//
// With STUDIO_EDITOR and STUDIO_EDITOR_PASSWORD (studio-themes.sh makes
// the user), it signs in and runs axe on the record pages with the edit bar
// (ADR 0032) in every theme; --skip-bar leaves that out.
//
// It uses Playwright and axe-core from admin/node_modules (npm ci in admin/).
// It exits 1 when axe finds a violation or a page is over budget.
import { createRequire } from 'node:module';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(join(root, 'admin', 'package.json'));
const { chromium } = require('playwright');
const AxeBuilder = require('@axe-core/playwright').default;

const base = (process.env.STUDIO_URL || 'http://127.0.0.1:8241').replace(/\/$/, '');
const args = process.argv.slice(2);
const opt = (name) => {
    const i = args.indexOf(name);
    return i >= 0 ? args[i + 1] : undefined;
};
const themes = (opt('--themes') || 'warm,bold,calm').split(',');
const shots = opt('--shots');
const budget = 300 * 1024;
const tags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

// Every kind of page.
const pages = {
    home: '/',
    services: '/services',
    service: '/services/websites',
    'service-brand': '/services/brand-identity',
    about: '/about',
    work: '/work',
    how: '/how-we-work',
    contact: '/contact',
    privacy: '/privacy',
    notfound: '/nowhere',
};
// The pages the screenshots show.
const shotPages = ['home', 'service', 'about', 'contact', 'services', 'work', 'notfound'];

const url = (path, theme, scheme) => base + path + (path.includes('?') ? '&' : '?') + 'theme=' + theme + (scheme ? '&scheme=' + scheme : '');
let failed = false;
const report = { axe: { runs: 0, violations: [] }, weights: {} };

const browser = await chromium.launch();

async function settle(page) {
    await page.evaluate(() => document.fonts.ready);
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

if (!args.includes('--skip-axe')) {
    for (const theme of themes) {
        for (const [name, path] of Object.entries(pages)) {
            for (const scheme of ['light', 'dark']) {
                for (const width of [390, 1440]) {
                    const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: scheme });
                    const page = await context.newPage();
                    await page.goto(url(path, theme, scheme));
                    await settle(page);
                    await axe(page, { theme, page: name, scheme, width });
                    // The phone menu, open.
                    if (width === 390 && name === 'home') {
                        await page.click('details.menu > summary');
                        await axe(page, { theme, page: 'menu-open', scheme, width });
                    }
                    await context.close();
                }
            }
        }
    }
    console.log(`axe: ${report.axe.runs} runs, ${report.axe.violations.length} violations`);
}

if (!args.includes('--skip-weights')) {
    for (const theme of themes) {
        report.weights[theme] = {};
        for (const [name, path] of Object.entries(pages)) {
            for (const dpr of [1, 2, 3]) {
                const context = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: dpr, isMobile: true });
                const page = await context.newPage();
                const sizes = new Map();
                page.on('response', async (res) => {
                    try {
                        sizes.set(res.url(), { type: res.request().resourceType(), bytes: (await res.body()).length });
                    } catch {
                        // a redirect has no body
                    }
                });
                await page.goto(url(path, theme), { waitUntil: 'networkidle' });
                await page.waitForTimeout(300);
                await page.waitForLoadState('networkidle');
                const parts = {};
                let total = 0;
                for (const { type, bytes } of sizes.values()) {
                    total += bytes;
                    parts[type] = (parts[type] || 0) + bytes;
                }
                report.weights[theme][`${name}@${dpr}x`] = { total, parts };
                if (total > budget) {
                    failed = true;
                    console.log(`weight ${theme} ${name} @${dpr}x: ${Math.round(total / 1024)} KB, over the 300 KB budget ${JSON.stringify(parts)}`);
                }
                await context.close();
            }
        }
        const rows = Object.entries(report.weights[theme]);
        const max = rows.reduce((a, [k, v]) => (v.total > a[1] ? [k, v.total] : a), ['', 0]);
        console.log(`weights ${theme}: heaviest ${max[0]} ${Math.round(max[1] / 1024)} KB`);
    }
}

// The edit bar (ADR 0032), as a signed-in editor sees it.
if (process.env.STUDIO_EDITOR && !args.includes('--skip-bar')) {
    const login = await browser.newContext();
    const lp = await login.newPage();
    await lp.goto(base + '/admin/login');
    await lp.locator('input[type=email]').fill(process.env.STUDIO_EDITOR);
    await lp.locator('input[type=password]').fill(process.env.STUDIO_EDITOR_PASSWORD);
    await lp.keyboard.press('Enter');
    await lp.waitForURL((u) => !u.pathname.endsWith('/login'));
    const state = await login.storageState();
    await login.close();
    for (const theme of themes) {
        for (const name of ['home', 'service', 'about']) {
            for (const width of [390, 1440]) {
                const context = await browser.newContext({ storageState: state, viewport: { width, height: 900 } });
                const page = await context.newPage();
                await page.goto(url(pages[name], theme));
                await settle(page);
                if ((await page.locator('pannier-edit-bar').count()) !== 1) {
                    failed = true;
                    console.log(`bar ${theme} ${name}: no edit bar`);
                }
                await axe(page, { theme, page: `bar-${name}`, width });
                await context.close();
            }
        }
    }
    console.log('bar: checked');
}

if (shots) {
    for (const theme of themes) {
        const dir = join(shots, theme);
        mkdirSync(dir, { recursive: true });
        for (const name of shotPages) {
            for (const scheme of ['light', 'dark']) {
                for (const width of [1440, 390]) {
                    const context = await browser.newContext({ viewport: { width, height: width < 500 ? 844 : 900 }, deviceScaleFactor: width < 500 ? 2 : 1, colorScheme: scheme });
                    const page = await context.newPage();
                    await page.goto(url(pages[name], theme, scheme), { waitUntil: 'networkidle' });
                    await page.evaluate(() => document.querySelectorAll('img[loading=lazy]').forEach((i) => (i.loading = 'eager')));
                    await page.waitForLoadState('networkidle');
                    await page.evaluate(() => document.fonts.ready);
                    await page.waitForTimeout(200);
                    await page.screenshot({ path: join(dir, `${name}-${width}${scheme === 'dark' ? '-dark' : ''}.png`), fullPage: true });
                    await context.close();
                }
            }
        }
        const context = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
        const page = await context.newPage();
        await page.goto(url('/', theme), { waitUntil: 'networkidle' });
        await page.click('details.menu > summary');
        await page.waitForTimeout(300);
        await page.screenshot({ path: join(dir, 'menu-open-390.png') });
        await context.close();
    }
    console.log(`screenshots in ${shots}`);
}

await browser.close();
if (process.env.STUDIO_REPORT) {
    writeFileSync(process.env.STUDIO_REPORT, JSON.stringify(report, null, 1));
}
process.exit(failed ? 1 : 0);
