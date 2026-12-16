// A Vite plugin that writes the admin's catalogues as JSON (ADR 0036):
// dist/locales/<tag>.json for every language but English, which stays in
// app.js as the fallback of every key, and dist/locales/index.json, the
// registry (src/locales/languages.ts) that the server reads. The browser
// fetches the one catalogue in use; the build stays one bundle, because
// JSON is fetched, not imported.
//
// The catalogues are TypeScript; Node strips their types when it imports
// them (Node 22.18 and later, as package.json's engines require).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import type { Plugin } from 'vite';

const dir = fileURLToPath(new URL('../src/locales/', import.meta.url));
const english = 'en';

interface Entry {
    tag: string;
}

// load imports a module of src/locales afresh, so a dev server sees edits.
async function load(file: string): Promise<Record<string, unknown>> {
    const url = `${pathToFileURL(path.join(dir, file)).href}?t=${Date.now()}`;
    return (await import(url)) as Record<string, unknown>;
}

// build returns every file to write under locales/, by name.
export async function buildCatalogues(): Promise<Map<string, string>> {
    const { languages } = (await load('languages.ts')) as { languages: Entry[] };
    const files = new Map<string, string>();
    files.set('index.json', JSON.stringify(languages));
    const listed = new Set(languages.map((l) => l.tag));
    for (const file of fs.readdirSync(dir)) {
        const tag = file.replace(/\.ts$/, '');
        if (/^[a-z]{2,3}(-[A-Za-z0-9]+)*\.ts$/.test(file) && !listed.has(tag)) {
            throw new Error(`src/locales/${file} is not in src/locales/languages.ts: add the language there.`);
        }
    }
    for (const { tag } of languages) {
        if (tag === english) {
            continue;
        }
        const file = `${tag}.ts`;
        if (!fs.existsSync(path.join(dir, file))) {
            throw new Error(`src/locales/languages.ts lists ${tag}, but src/locales/${file} does not exist.`);
        }
        const catalogue = (await load(file)).default;
        if (!catalogue || typeof catalogue !== 'object') {
            throw new Error(`src/locales/${file} must "export default" its messages.`);
        }
        files.set(`${tag}.json`, JSON.stringify(catalogue));
    }
    return files;
}

export function catalogues(base: string): Plugin {
    const prefix = `${base.replace(/\/$/, '')}/locales/`;
    return {
        name: 'pannier-catalogues',
        async generateBundle() {
            for (const [name, source] of await buildCatalogues()) {
                this.emitFile({ type: 'asset', fileName: `locales/${name}`, source });
            }
        },
        // make dev-admin: the server points the page at the dev server's
        // catalogues, written from the source on each request.
        configureServer(server) {
            server.middlewares.use((req, res, next) => {
                const url = (req.url ?? '').split('?')[0];
                if (!url.startsWith(prefix)) {
                    next();
                    return;
                }
                buildCatalogues().then(
                    (files) => {
                        const body = files.get(url.slice(prefix.length));
                        if (body === undefined) {
                            next();
                            return;
                        }
                        res.setHeader('Content-Type', 'application/json; charset=utf-8');
                        res.end(body);
                    },
                    (err: unknown) => next(err),
                );
            });
        },
    };
}
