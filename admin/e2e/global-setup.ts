import { chromium, type FullConfig } from '@playwright/test';
import { execFileSync, spawn } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
// node:sqlite is Node's own (22.13+), so seeding needs no driver.
import { DatabaseSync } from 'node:sqlite';
import { fileURLToPath } from 'node:url';

import { admin } from './account';
import { missingPages } from './missing';
import { startFakeAI } from './fake-ai';

const here = path.dirname(fileURLToPath(import.meta.url));
const appDir = path.resolve(here, '../../app');
const stateFile = path.join(here, '.state/admin.json');

// freePort asks the system for a port nobody is listening on. Never 8000,
// where `make dev` runs.
function freePort(): Promise<number> {
    return new Promise((resolve, reject) => {
        const server = net.createServer();
        server.unref();
        server.on('error', reject);
        server.listen(0, '127.0.0.1', () => {
            const { port } = server.address() as net.AddressInfo;
            server.close(() => resolve(port));
        });
    });
}

async function waitUp(url: string, log: () => string) {
    const deadline = Date.now() + 30_000;
    while (Date.now() < deadline) {
        try {
            if ((await fetch(`${url}/up`)).ok) {
                return;
            }
        } catch {
            // Not listening yet.
        }
        await new Promise((r) => setTimeout(r, 200));
    }
    throw new Error(`Pannier did not start on ${url}:\n${log()}`);
}

// A 1×1 PNG, so Media has an image to show.
function samplePNG(): Buffer {
    return Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
        'base64',
    );
}

// seedMissingPages fills the redirects' log of missing pages (ADR 0033)
// for missing-pages.e2e.ts and axe.e2e.ts. The site under test is not
// indexed, so it logs none itself; the Go tests cover the counting. Paths
// are stored percent-encoded, as Pannier writes them: one with a
// right-to-left override and a very long one, which the page must show
// safely.
function seedMissingPages(file: string) {
    const db = new DatabaseSync(file);
    const now = Date.now();
    // As Pannier's SQLite driver writes a time.
    const at = (hours: number) =>
        new Date(now - hours * 3_600_000).toISOString().replace('T', ' ').slice(0, 19) + '+00:00';
    const rows: [
        id: string,
        path: string,
        locale: string,
        hits: number,
        last: number,
        host: string | null,
        from: string | null,
        ignored: boolean,
    ][] = [
        ['e2e-missing-1', missingPages.upload, 'en', 42, 2, 'www.google.com', null, false],
        ['e2e-missing-2', missingPages.room, 'en', 17, 5, null, '/our-rooms', false],
        ['e2e-missing-3', missingPages.cafe, 'fr', 5, 30, null, null, false],
        ['e2e-missing-4', missingPages.hostile, 'en', 2, 50, 'bing.com', null, false],
        ['e2e-missing-5', missingPages.long, 'en', 1, 100, null, null, false],
        ['e2e-missing-6', missingPages.spanish, 'es', 3, 10, 'duckduckgo.com', null, false],
        ['e2e-missing-7', missingPages.ignored, 'en', 9, 1, null, null, true],
    ];
    const insert = db.prepare(
        'INSERT INTO pannier_missing_pages (id, path, locale, hits, first_seen_at, last_seen_at, referrer_host, referrer_path, ignored_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)',
    );
    for (const [id, p, locale, hits, last, host, from, ignored] of rows) {
        insert.run(id, p, locale, hits, at(last + 24 * 20), at(last), host, from, ignored ? at(0) : null);
    }
    db.close();
}

// globalSetup builds the reference app, migrates and seeds a new SQLite
// database in a temporary directory, creates the test admin, starts the
// server on a free port and signs in once, saving the session for every
// test. PANNIER_E2E_BINARY skips the build (CI builds it in an earlier step).
export default async function globalSetup(_config: FullConfig) {
    const work = fs.mkdtempSync(path.join(os.tmpdir(), 'pannier-e2e-'));
    let binary = process.env.PANNIER_E2E_BINARY;
    if (!binary) {
        binary = path.join(work, 'pannier');
        execFileSync('go', ['build', '-o', binary, '.'], { cwd: appDir, stdio: 'inherit' });
    }
    binary = path.resolve(binary);

    const port = await freePort();
    // AI in the editor (ADR 0053) talks to a stand-in on loopback, never a
    // real provider (fake-ai.ts). The address is locked by the
    // environment; ai.e2e.ts saves a made-up key in the admin.
    const ai = await startFakeAI();
    // The server listens on 127.0.0.1, but the tests use "localhost": a
    // passkey belongs to a host name, and WebAuthn refuses an IP address as
    // one (ADR 0038, phase 2a). Chromium resolves localhost to the loopback
    // address itself.
    const url = `http://localhost:${port}`;
    const direct = `http://127.0.0.1:${port}`;
    const env = {
        ...process.env,
        APP_ENV: 'local',
        APP_DEBUG: 'false',
        APP_URL: url,
        SERVER_PORT: String(port),
        DATABASE_URL: `sqlite:${path.join(work, 'pannier.sqlite')}`,
        PANNIER_KEY_FILE: path.join(work, 'app.key'),
        SESSION_DRIVER: 'cookie',
        LOG_LEVEL: 'warn',
        OTEL_SDK_DISABLED: 'true',
        // The reference app's captcha is a stand-in that looks like
        // Turnstile and asks no one (app/content/captcha.go); the tests
        // answer the widget's script themselves (captcha.e2e.ts).
        PANNIER_E2E_CAPTCHA: '1',
        // Webhooks may call the tests' own receiver on loopback
        // (webhooks.e2e.ts); never the internet.
        PANNIER_WEBHOOKS_PRIVATE_HOSTS: 'allow',
        PANNIER_AI_BASE_URL: ai.url,
    };
    // The working directory is the temporary one, so storage/ (uploads,
    // logs) is created there and app/storage is left alone.
    const run = (...args: string[]) => execFileSync(binary, args, { cwd: work, env, stdio: 'pipe' });
    run('migrate', '--force');
    run('pannier:migrate', '-n');
    // Before db:seed, so the seeder's own development admin is not made.
    run('pannier:user', admin.email, '--name', admin.name, '--role', 'admin', '--password', admin.password);
    // The sample submissions' emails go out as they are written, as with the
    // app's .env.example, so the email log has rows.
    execFileSync(binary, ['db:seed'], { cwd: work, env: { ...env, QUEUE_CONNECTION: 'sync' }, stdio: 'pipe' });
    // Two notifications for the admin (ADR 0042): someone else deactivates
    // and reactivates an editor, so the bell, its panel and the page have
    // items to show.
    run('pannier:user', 'nora@example.com', '--name', 'Nora', '--role', 'editor', '--password', admin.password);
    run('pannier:user', 'nora@example.com', '--deactivate');
    run('pannier:user', 'nora@example.com', '--reactivate');
    // People for the passkey tests (ADR 0038, phase 2a), so removing a
    // password never signs the shared admin out.
    for (const [email, name] of [
        ['pia@example.com', 'Pia Passkey'],
        ['pablo@example.com', 'Pablo Passwordless'],
        ['petra@example.com', 'Petra Lost'],
        ['paula@example.com', 'Paula Autofill'],
    ]) {
        run('pannier:user', email, '--name', name, '--role', 'editor', '--password', admin.password);
    }
    // People for the two-step sign-in tests (ADR 0038, phase 2b), each with
    // their own authenticator secret.
    for (const [email, name] of [
        ['tom@example.com', 'Tom Totp'],
        ['tess@example.com', 'Tess Recovery'],
        ['toby@example.com', 'Toby Lost'],
    ]) {
        run('pannier:user', email, '--name', name, '--role', 'editor', '--password', admin.password);
    }
    // Requiring two-step sign-in per role (ADR 0038, note of 2026-12-11,
    // required-two-factor.e2e.ts): a role that requires it, with Gus, who
    // sets it up, Gwen, whom axe.e2e.ts keeps on the setup page, and Greta,
    // who sets it up in Greek (required-two-factor-el.e2e.ts); and a role
    // the Roles test turns it on for, with Cleo.
    run('pannier:role', 'guarded', '--label', 'Guarded', '--require-second-factor', '--allow', 'authors=read');
    run('pannier:user', 'gus@example.com', '--name', 'Gus Guarded', '--role', 'guarded', '--password', admin.password);
    run(
        'pannier:user',
        'gwen@example.com',
        '--name',
        'Gwen Guarded',
        '--role',
        'guarded',
        '--password',
        admin.password,
    );
    run(
        'pannier:user',
        'greta@example.com',
        '--name',
        'Greta Guarded',
        '--role',
        'guarded',
        '--password',
        admin.password,
    );
    // A reader of the reservations' timeline who may not create one
    // (timeline.e2e.ts, ideas #41).
    run('pannier:role', 'deskread', '--label', 'Desk reader', '--allow', 'reservations=read', '--allow', 'rooms=read');
    run(
        'pannier:user',
        'desmond@example.com',
        '--name',
        'Desmond Desk',
        '--role',
        'deskread',
        '--password',
        admin.password,
    );
    run('pannier:role', 'checked', '--label', 'Checked', '--allow', 'authors=read');
    run(
        'pannier:user',
        'cleo@example.com',
        '--name',
        'Cleo Checked',
        '--role',
        'checked',
        '--password',
        admin.password,
    );
    // An administrator of her own for turning it on, so the shared admin's
    // Activity stays as activity.e2e.ts pages through it.
    run('pannier:user', 'rhea@example.com', '--name', 'Rhea Roles', '--role', 'admin', '--password', admin.password);
    // The dashboard tests (ADR 0047, dashboard.e2e.ts): an administrator
    // who arranges her own dashboard and sets the default, and an editor
    // who sees it, so the shared admin's home page is left alone.
    run(
        'pannier:user',
        'dana@example.com',
        '--name',
        'Dana Dashboard',
        '--role',
        'admin',
        '--password',
        admin.password,
    );
    run('pannier:user', 'dex@example.com', '--name', 'Dex Newcomer', '--role', 'editor', '--password', admin.password);
    // An administrator who places the Today widget (today.e2e.ts), so the
    // shared admin's home page is left alone.
    run('pannier:user', 'tia@example.com', '--name', 'Tia Today', '--role', 'admin', '--password', admin.password);
    // A role whose default dashboard dashboard.e2e.ts sets, and a person
    // with it who sees it (ADR 0047). People who place the reference app's
    // own widget on their dashboard for axe, one per project, so the runs
    // do not change each other's page.
    run(
        'pannier:role',
        'dashreader',
        '--label',
        'Dashboard reader',
        '--allow',
        'articles=read',
        '--allow',
        'authors=read',
    );
    run(
        'pannier:user',
        'dora@example.com',
        '--name',
        'Dora Reader',
        '--role',
        'dashreader',
        '--password',
        admin.password,
    );
    for (const project of ['light', 'dark', 'narrow']) {
        run(
            'pannier:user',
            `axe-${project}@example.com`,
            '--name',
            `Axel ${project}`,
            '--role',
            'editor',
            '--password',
            admin.password,
        );
    }
    // A role whose field rules the matrix test sets (ADR 0043), and its user,
    // who then sees the editor with them.
    run('pannier:role', 'fielder', '--label', 'Fielder', '--allow', 'authors=read,update');
    run(
        'pannier:user',
        'fran@example.com',
        '--name',
        'Fran Fielder',
        '--role',
        'fielder',
        '--password',
        admin.password,
    );
    // A translator whose role the fill test makes read the title only
    // (fill-locale.e2e.ts).
    run('pannier:role', 'linguist', '--label', 'Linguist', '--allow', 'articles=read,update,preview');
    run(
        'pannier:user',
        'lena@example.com',
        '--name',
        'Lena Linguist',
        '--role',
        'linguist',
        '--password',
        admin.password,
    );
    // Own records (ADR 0043): a role that edits and deletes its own authors
    // only, two people with it, and someone to give records to.
    run(
        'pannier:role',
        'contributor',
        '--label',
        'Contributor',
        '--allow',
        'authors=read,create,update:own,delete:own',
    );
    run(
        'pannier:user',
        'olga@example.com',
        '--name',
        'Olga Owner',
        '--role',
        'contributor',
        '--password',
        admin.password,
    );
    run(
        'pannier:user',
        'otto@example.com',
        '--name',
        'Otto Other',
        '--role',
        'contributor',
        '--password',
        admin.password,
    );
    run('pannier:user', 'tara@example.com', '--name', 'Tara Taker', '--role', 'editor', '--password', admin.password);
    // A role that reaches only its own authors and pages, and drafts of its
    // own articles (ADR 0043, own.e2e.ts's follow-ups in reach.e2e.ts); its
    // user, and an editor whose name shares a word with hers for the
    // mention picker.
    run(
        'pannier:role',
        'writer',
        '--label',
        'Writer',
        '--allow',
        'authors=read:own,create,update:own',
        '--allow',
        'articles=read,create,update:own,preview:own',
        '--allow',
        'pages=read:own,preview:own,create,update:own',
    );
    run(
        'pannier:user',
        'wendy@example.com',
        '--name',
        'Wendy Writer',
        '--role',
        'writer',
        '--password',
        admin.password,
    );
    run('pannier:user', 'walt@example.com', '--name', 'Walt Writer', '--role', 'editor', '--password', admin.password);
    // A columnist (ADR 0043, viewas.e2e.ts): reads articles, writes their
    // own, and the reference app's own rules (app/content/rules.go) make
    // the article's date read-only for them.
    run('pannier:role', 'columnist', '--label', 'Columnist', '--allow', 'articles=read,create,update:own,preview:own');
    run(
        'pannier:user',
        'cora@example.com',
        '--name',
        'Cora Columnist',
        '--role',
        'columnist',
        '--password',
        admin.password,
    );
    // Review workflows (ADR 0031, phase 3b): an announcer who may publish
    // announcements once approved, and a reviewer who approves them.
    run(
        'pannier:role',
        'announcer',
        '--label',
        'Announcer',
        '--allow',
        'announcements=read,create,update,publish,preview',
    );
    run(
        'pannier:user',
        'anna@example.com',
        '--name',
        'Anna Announcer',
        '--role',
        'announcer',
        '--password',
        admin.password,
    );
    run('pannier:role', 'reviewer', '--label', 'Reviewer', '--allow', 'announcements=read,update,preview,approve');
    run(
        'pannier:user',
        'rita@example.com',
        '--name',
        'Rita Reviewer',
        '--role',
        'reviewer',
        '--password',
        admin.password,
    );
    // A service account with a token (ADR 0031), for Users and its token list.
    run('pannier:user', 'deploy@example.com', '--service', '--name', 'Deploy bot', '--role', 'editor');
    run('pannier:token', 'deploy@example.com', '--name', 'CI deploy', '--expires', '30', '--allow', 'articles=read');
    // Someone who reads the Webhooks tool with a role below Admin
    // (webhooks.e2e.ts): an Admin-reading webhook's bodies are not shown to
    // her.
    run(
        'pannier:role',
        'hookwatcher',
        '--label',
        'Hook watcher',
        '--allow',
        'articles=read',
        '--allow',
        '@webhooks=read',
    );
    run(
        'pannier:user',
        'hana@example.com',
        '--name',
        'Hana Watcher',
        '--role',
        'hookwatcher',
        '--password',
        admin.password,
    );

    // AI in the editor (ADR 0053, ai.e2e.ts): an administrator of her own
    // who saves the key, and a translator whose role may use AI on
    // articles and the media library.
    run('pannier:user', 'aria@example.com', '--name', 'Aria Admin', '--role', 'admin', '--password', admin.password);
    run(
        'pannier:role',
        'translator',
        '--label',
        'Translator',
        '--allow',
        'articles=read,update,preview',
        '--allow',
        '@media=read,update',
        '--allow',
        '@ai=use',
    );
    run(
        'pannier:user',
        'ivy@example.com',
        '--name',
        'Ivy Translator',
        '--role',
        'translator',
        '--password',
        admin.password,
    );

    seedMissingPages(path.join(work, 'pannier.sqlite'));

    let output = '';
    const server = spawn(binary, [], { cwd: work, env, stdio: ['ignore', 'pipe', 'pipe'] });
    server.stdout.on('data', (d) => (output += d));
    server.stderr.on('data', (d) => (output += d));
    const stop = () => {
        server.kill();
        ai.close();
        fs.rmSync(work, { recursive: true, force: true });
    };
    try {
        await waitUp(direct, () => output);
        process.env.PANNIER_E2E_URL = url;
        // A spec may run one of the app's commands on the same database,
        // such as a webhook delivery pass (webhooks.e2e.ts).
        process.env.PANNIER_E2E_COMMAND = JSON.stringify({ binary, cwd: work, env });

        const browser = await chromium.launch();
        const page = await browser.newPage({ baseURL: url });
        await page.goto('/admin/login');
        await page.getByLabel('Email').fill(admin.email);
        await page.getByLabel('Password').fill(admin.password);
        await page.getByRole('button', { name: 'Sign in', exact: true }).click();
        await page.waitForURL(`${url}/admin/`);
        // One image in the library, for Media and a media item.
        await page.goto('/admin/media');
        await page.locator('input[type="file"]').first().setInputFiles({
            name: 'harbour.png',
            mimeType: 'image/png',
            buffer: samplePNG(),
        });
        await page
            .getByRole('link', { name: /harbour\.png/ })
            .first()
            .waitFor();
        // Pages open in Preview until a person chooses (ADR 0032, note of
        // 2026-12-15). The shared admin has chosen the form for pages, so
        // the tests that are not about Preview see it; those that are set
        // their own choices (setPreviewChoices in fixtures.ts).
        await page.evaluate(() => {
            const data = document.querySelector('script[data-page="app"]')?.textContent ?? '{}';
            const id = (JSON.parse(data) as { props?: { auth?: { user?: { id?: string } } } }).props?.auth?.user?.id;
            localStorage.setItem(
                `pannier.preview.${id}`,
                JSON.stringify({ open: { pages: false }, pane: {}, folded: {} }),
            );
        });
        fs.mkdirSync(path.dirname(stateFile), { recursive: true });
        await page.context().storageState({ path: stateFile });
        await browser.close();
    } catch (e) {
        stop();
        throw e;
    }
    return stop;
}
