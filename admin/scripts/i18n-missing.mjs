// Lists, per language, the admin messages that are not translated yet and
// fall back to English (docs/translating.md). Informational: it never fails.
import fs from 'node:fs';
import path from 'node:path';

const dir = path.join(import.meta.dirname, '..', 'src', 'locales');
const keys = (file) =>
    [...fs.readFileSync(path.join(dir, file), 'utf8').matchAll(/^ {4}'([^']+)':/gm)].map((m) => m[1]);
// en.ts includes server.ts, the English of the messages Go writes.
const english = [...keys('server.ts'), ...keys('en.ts')];
const files = fs.readdirSync(dir).filter((f) => /^[a-z]{2,3}(-[A-Za-z0-9]+)*\.ts$/.test(f) && f !== 'en.ts');

for (const file of files.sort()) {
    const have = new Set(keys(file));
    const missing = english.filter((k) => !have.has(k));
    console.log(`${file.slice(0, -3)}: ${missing.length === 0 ? 'complete' : `${missing.length} untranslated`}`);
    for (const k of missing) {
        console.log(`  ${k}`);
    }
}
