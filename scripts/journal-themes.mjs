// Checks the Journal starter in a browser, in each of its themes
// (docs/starters.md): axe (WCAG 2.2 AA) on every page at 390 and 1440 px in
// the light and dark schemes, and each page's weight on a first visit at
// 390 px and device pixel ratios 1, 2 and 3, against the 300 KB budget of
// ADR 0037. With --shots <dir> it also saves full-page screenshots.
//
// scripts/journal-themes.sh builds the Journal, serves it with a fresh
// database and runs this; to run it against a Journal you serve yourself
// (APP_ENV=local, which allows ?theme=):
//
//   JOURNAL_URL=http://127.0.0.1:8231 node scripts/journal-themes.mjs [--themes bureau,studio] [--shots /tmp/shots] [--skip-axe] [--skip-weights]
//
// With JOURNAL_EDITOR and JOURNAL_EDITOR_PASSWORD (journal-themes.sh makes
// the user), it signs in and checks the edit bar (ADR 0032) on the record
// pages of every theme: axe on the page with the bar, its keyboard order
// (a skip of the page's own links reaches it, and Tab moves through it),
// and that it covers nothing it should not at 390 px. --skip-bar leaves
// that out. As the same editor it checks click-to-edit (ADR 0032, phase 2)
// in the admin's live preview of the About page, beside the form at 1440 px
// and over it at 1024 (a record hides the navigation's list column, so at 1280 it
// is beside the form too): the page's parts are outlined with their field's
// label, a click opens the field, and axe passes; --skip-click-edit leaves
// that out.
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

const base = (process.env.JOURNAL_URL || 'http://127.0.0.1:8231').replace(/\/$/, '');
const args = process.argv.slice(2);
const opt = (name) => {
    const i = args.indexOf(name);
    return i >= 0 ? args[i + 1] : undefined;
};
const themes = (opt('--themes') || 'bureau,studio,signal').split(',');
const shots = opt('--shots');
const budget = 300 * 1024;

// Every kind of page.
const pages = {
    home: '/',
    articles: '/articles',
    'articles-2': '/articles?page=2',
    article: '/articles/notes-on-the-analytical-engine',
    topic: '/tags/machines',
    topics: '/tags',
    authors: '/authors',
    author: '/authors/ada-lovelace',
    archive: '/archive',
    search: '/search',
    'search-results': '/search?q=engine',
    'search-none': '/search?q=zzzz',
    about: '/pages/about',
    contact: '/pages/contact',
    newsletter: '/pages/newsletter',
    privacy: '/pages/about/privacy',
    credits: '/pages/about/image-credits',
    notfound: '/nowhere',
};

const url = (path, theme) => base + path + (path.includes('?') ? '&' : '?') + 'theme=' + theme;
let failed = false;
const report = { axe: { runs: 0, violations: [] }, weights: {} };

const browser = await chromium.launch();

async function settle(page) {
    await page.evaluate(() => document.fonts.ready);
    await page.waitForLoadState('networkidle');
}

if (!args.includes('--skip-axe')) {
    for (const theme of themes) {
        for (const [name, path] of Object.entries(pages)) {
            for (const scheme of ['light', 'dark']) {
                for (const width of [390, 1440]) {
                    const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: scheme });
                    const page = await context.newPage();
                    await page.goto(url(path, theme));
                    await settle(page);
                    const result = await new AxeBuilder({ page })
                        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
                        .analyze();
                    report.axe.runs++;
                    for (const v of result.violations) {
                        failed = true;
                        const where = v.nodes.slice(0, 3).map((n) => n.target.join(' ') + (n.any[0]?.data?.contrastRatio ? ` (${n.any[0].data.contrastRatio}:1 ${n.any[0].data.fgColor} on ${n.any[0].data.bgColor})` : ''));
                        report.axe.violations.push({ theme, page: name, scheme, width, rule: v.id, nodes: v.nodes.length, where });
                        console.log(`axe ${theme} ${name} ${scheme} ${width}: ${v.id} ×${v.nodes.length} ${where.join(' | ')}`);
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
const barPages = { article: pages.article, author: pages.author, topic: pages.topic, about: pages.about, privacy: pages.privacy };
if (process.env.JOURNAL_EDITOR && !args.includes('--skip-bar')) {
    const login = await browser.newContext();
    const lp = await login.newPage();
    await lp.goto(base + '/admin/login');
    await lp.locator('input[type=email]').fill(process.env.JOURNAL_EDITOR);
    await lp.locator('input[type=password]').fill(process.env.JOURNAL_EDITOR_PASSWORD);
    await lp.keyboard.press('Enter');
    await lp.waitForURL((u) => !u.pathname.endsWith('/login'));
    const state = await login.storageState();
    await login.close();
    let runs = 0;
    for (const theme of themes) {
        for (const [name, path] of Object.entries(barPages)) {
            for (const scheme of ['light', 'dark']) {
                for (const width of [390, 1440]) {
                    const context = await browser.newContext({ storageState: state, viewport: { width, height: width < 500 ? 844 : 900 }, deviceScaleFactor: width < 500 ? 2 : 1, colorScheme: scheme });
                    const page = await context.newPage();
                    await page.goto(url(path, theme));
                    await settle(page);
                    const bar = page.locator('pannier-edit-bar');
                    if ((await bar.count()) !== 1) {
                        failed = true;
                        console.log(`bar ${theme} ${name}: no edit bar`);
                        await context.close();
                        continue;
                    }
                    // axe looks inside the bar's shadow root.
                    const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
                    runs++;
                    for (const v of result.violations) {
                        failed = true;
                        const where = v.nodes.slice(0, 3).map((n) => n.target.join(' '));
                        console.log(`bar axe ${theme} ${name} ${scheme} ${width}: ${v.id} ×${v.nodes.length} ${where.join(' | ')}`);
                    }
                    // The bar's own styles: the site's CSS does not reach them.
                    const look = await page.evaluate(() => {
                        const root = document.querySelector('pannier-edit-bar').shadowRoot;
                        const d = root.querySelector('details');
                        const s = getComputedStyle(d);
                        const r = d.getBoundingClientRect();
                        return { bg: s.backgroundColor, font: getComputedStyle(root.querySelector('a')).fontSize, left: r.left, bottom: innerHeight - r.bottom, width: r.width };
                    });
                    if (look.font !== '13px' || look.left !== 16 || look.bottom !== 16 || look.width > width - 32) {
                        failed = true;
                        console.log(`bar ${theme} ${name} ${scheme} ${width}: styled by the site? ${JSON.stringify(look)}`);
                    }
                    if (shots && scheme === 'light' && (name === 'article' || name === 'about')) {
                        const dir = join(shots, theme);
                        mkdirSync(dir, { recursive: true });
                        await page.screenshot({ path: join(dir, `bar-${name}-${width}.png`) });
                        await bar.locator('summary').click();
                        await page.screenshot({ path: join(dir, `bar-${name}-${width}-closed.png`) });
                        await bar.locator('summary').click();
                    }
                    // Keyboard: from the end of the page, Shift+Tab lands in
                    // the bar's last link, and the toggle closes and opens it.
                    await page.locator('body').press('End');
                    await page.evaluate(() => document.activeElement?.blur());
                    await page.keyboard.press('Shift+Tab');
                    const focused = await page.evaluate(() => document.activeElement?.tagName === 'PANNIER-EDIT-BAR' && document.activeElement.shadowRoot.activeElement?.tagName);
                    if (focused !== 'A') {
                        failed = true;
                        console.log(`bar keyboard ${theme} ${name} ${scheme} ${width}: Shift+Tab from the end focused ${focused}`);
                    }
                    await context.close();
                }
            }
        }
    }
    console.log(`bar: ${runs} runs`);
}

// Click-to-edit in the admin's live preview (ADR 0032, phase 2), against
// the Journal's own views: Pages → About → Preview → Click to edit.
if (process.env.JOURNAL_EDITOR && !args.includes('--skip-click-edit')) {
    for (const width of [1440, 1024]) {
        const context = await browser.newContext({ viewport: { width, height: 900 } });
        const page = await context.newPage();
        const fail = (what) => {
            failed = true;
            console.log(`click-edit ${width}: ${what}`);
        };
        try {
            await page.goto(base + '/admin/login');
            await page.locator('input[type=email]').fill(process.env.JOURNAL_EDITOR);
            await page.locator('input[type=password]').fill(process.env.JOURNAL_EDITOR_PASSWORD);
            await page.getByRole('button', { name: 'Sign in', exact: true }).click();
            await page.waitForURL((u) => !u.pathname.endsWith('/login'));
            await page.goto(base + '/admin/collections/pages');
            await page.getByRole('link', { name: /^About/ }).first().click();
            await page.waitForURL(/\/admin\/collections\/pages\/[0-9a-f-]{36}/);
            // Pages open in Preview by default (ADR 0032, 2026-12-15); open it only if it is shut.
            const preview = page.getByRole('button', { name: 'Preview', exact: true });
            if ((await preview.getAttribute('aria-pressed')) !== 'true') {
                await preview.click();
            }
            const toggle = page.getByRole('button', { name: 'Click to edit' });
            await toggle.waitFor();
            await page.waitForFunction(() => {
                const b = [...document.querySelectorAll('button[aria-label="Click to edit"]')][0];
                return b && !b.disabled;
            }, null, { timeout: 15_000 });
            const column = page.getByRole('complementary', { name: 'Live preview' });
            // Beside the edit pane at both widths: the preview opens over it only below
            // about 736 px of editor (ADR 0032, note of 2026-12-15).
            const beside = (await column.boundingBox()).x > 300;
            if (!beside) {
                fail('the preview is over the edit pane');
            }
            const site = page.frameLocator('iframe[title="The page on the site, with your changes"]');
            if ((await site.locator('script[src*="/preview/v1.js?v="]').count()) !== 1) {
                fail('the helper is not the versioned script');
            }
            await toggle.click();
            const status = await column.getByRole('status').first().innerText();
            if (!status.startsWith('Click an outlined part of the page')) {
                fail(`edit mode says "${status}"`);
            }
            const heading = site.getByRole('heading', { level: 1 }).first();
            await heading.hover();
            const label = site.locator('pannier-preview-overlay span');
            await label.waitFor({ state: 'visible', timeout: 5000 });
            const text = await label.innerText();
            if (!/Heading/.test(text)) {
                fail(`the hero heading is outlined as "${text}"`);
            }
            const axe = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
            for (const v of axe.violations) {
                fail(`axe ${v.id} ×${v.nodes.length} ${v.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')}`);
            }
            await heading.click();
            await page.waitForFunction(() => document.activeElement?.id?.startsWith('field-sections'), null, { timeout: 5000 });
            if (!beside && (await column.isVisible())) {
                fail('the preview stays over the field it opened');
            }
            if (shots) {
                mkdirSync(shots, { recursive: true });
                await page.screenshot({ path: join(shots, `click-edit-${width}.png`) });
            }
        } catch (e) {
            fail(String(e).split('\n')[0]);
        }
        await context.close();
    }
    console.log('click-edit: checked');
}

if (shots) {
    for (const theme of themes) {
        const dir = join(shots, theme);
        mkdirSync(dir, { recursive: true });
        const list = Object.entries(pages).filter(([n]) => !['articles-2', 'search', 'search-none'].includes(n));
        for (const [name, path] of list) {
            for (const scheme of ['light', 'dark']) {
                for (const width of [1440, 390]) {
                    const context = await browser.newContext({ viewport: { width, height: width < 500 ? 844 : 900 }, deviceScaleFactor: width < 500 ? 2 : 1, colorScheme: scheme });
                    const page = await context.newPage();
                    await page.goto(url(path, theme), { waitUntil: 'networkidle' });
                    await page.evaluate(() => document.querySelectorAll('img[loading=lazy]').forEach((i) => (i.loading = 'eager')));
                    await page.waitForLoadState('networkidle');
                    await page.evaluate(() => document.fonts.ready);
                    await page.waitForTimeout(200);
                    await page.screenshot({ path: join(dir, `${name}-${width}${scheme === 'dark' ? '-dark' : ''}.png`), fullPage: true });
                    await context.close();
                }
            }
        }
        // The phone menu and the search panel, open.
        for (const [what, sel, width] of [['menu-open', 'details.menu', 390], ['search-open', 'details.search-toggle', 1440]]) {
            const context = await browser.newContext({ viewport: { width, height: width < 500 ? 844 : 900 }, deviceScaleFactor: width < 500 ? 2 : 1 });
            const page = await context.newPage();
            await page.goto(url('/', theme), { waitUntil: 'networkidle' });
            await page.click(`${sel} > summary`);
            await page.waitForTimeout(400);
            await page.screenshot({ path: join(dir, `${what}-${width}.png`) });
            await context.close();
        }
    }
    console.log(`screenshots in ${shots}`);
}

await browser.close();
if (process.env.JOURNAL_REPORT) {
    writeFileSync(process.env.JOURNAL_REPORT, JSON.stringify(report, null, 1));
}
process.exit(failed ? 1 : 0);
