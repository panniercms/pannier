import fs from 'node:fs';
import { expect, test } from 'vitest';
import { languages } from '@/locales/languages';

// The server picks the plural form of the messages it writes with its own
// rules (internal/adminui/plurals.go), checked against a file written from
// Intl.PluralRules (scripts/plurals.mjs). This keeps the file in step with
// the browser's rules and the registry: run `make update-golden` when it
// fails (ADR 0036, section 4).
test('the server plural golden file matches Intl.PluralRules', () => {
    const file = new URL('../../../internal/adminui/testdata/plurals.json', import.meta.url);
    const golden = JSON.parse(fs.readFileSync(file, 'utf8')) as Record<string, Record<string, string>>;
    const counts = [...Array.from({ length: 201 }, (_, n) => n), 1_000_000];
    const want: Record<string, Record<string, string>> = {};
    for (const { tag } of languages) {
        const rules = new Intl.PluralRules(tag);
        want[tag] = Object.fromEntries(counts.map((n) => [String(n), rules.select(n)]));
    }
    expect(golden).toEqual(want);
});
