// Writes internal/adminui/testdata/plurals.json: the plural category
// Intl.PluralRules gives each registry language for the whole numbers 0 to
// 200 and 1,000,000 (ADR 0036, section 4). The server picks the forms of
// the messages it writes with its own table of rules, and a Go test checks
// that table against this file, so Go and the browser pick the same form.
// `make update-golden` runs it; src/lib/plurals.test.ts fails when it is
// stale.
//
//   node scripts/plurals.mjs            write the file
//   node scripts/plurals.mjs --print    print it instead
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const counts = [...Array.from({ length: 201 }, (_, n) => n), 1_000_000];

// pluralsFor returns, for each tag, the category of each count.
export function pluralsFor(tags) {
    const out = {};
    for (const tag of tags) {
        const rules = new Intl.PluralRules(tag);
        out[tag] = Object.fromEntries(counts.map((n) => [String(n), rules.select(n)]));
    }
    return out;
}

// The registry's tags, read from languages.ts without importing TypeScript.
export function registryTags(file) {
    return [...fs.readFileSync(file, 'utf8').matchAll(/\btag: '([^']+)'/g)].map((m) => m[1]);
}

// render writes one line per language.
export function render(tags) {
    const lines = Object.entries(pluralsFor(tags)).map(([tag, m]) => `  ${JSON.stringify(tag)}: ${JSON.stringify(m)}`);
    return `{\n${lines.join(',\n')}\n}\n`;
}

const here = path.dirname(fileURLToPath(import.meta.url));
export const registryFile = path.join(here, '..', 'src', 'locales', 'languages.ts');
export const goldenFile = path.join(here, '..', '..', 'internal', 'adminui', 'testdata', 'plurals.json');

if (process.argv[1] === fileURLToPath(import.meta.url)) {
    const text = render(registryTags(registryFile));
    if (process.argv.includes('--print')) {
        process.stdout.write(text);
    } else {
        fs.mkdirSync(path.dirname(goldenFile), { recursive: true });
        fs.writeFileSync(goldenFile, text);
    }
}
