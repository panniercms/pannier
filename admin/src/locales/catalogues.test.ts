import { describe, expect, test } from 'vitest';
import { en } from './en';

// Every translation of the admin (docs/translating.md) must use only English's
// keys and keep their placeholders and tags, and give each message that depends on a number
// every plural form its language has.

const files = import.meta.glob<Record<string, unknown>>(
    ['./*.ts', '!./en.ts', '!./server.ts', '!./languages.ts', '!./*.test.ts'],
    {
        eager: true,
        import: 'default',
    },
);

const placeholders = (text: string) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
const tags = (text: string) => [...text.matchAll(/<\/?([a-z][\w-]*)>/g)].map((m) => m[0]).sort();
const forms = (message: unknown): Record<string, string> =>
    typeof message === 'string' ? { other: message } : (message as Record<string, string>);

const source = en as Record<string, unknown>;

test('English is the source of every catalogue', () => {
    expect(Object.keys(source).length).toBeGreaterThan(0);
});

describe.each(Object.entries(files).map(([path, catalogue]) => [path.slice(2, -3), catalogue] as const))(
    'the %s catalogue',
    (tag, catalogue) => {
        const categories = new Intl.PluralRules(tag).resolvedOptions().pluralCategories;

        test('has a default export', () => {
            expect(catalogue, `${tag}.ts must "export default" its messages`).toBeTypeOf('object');
        });

        // A key left out falls back to English, so a new English message
        // does not break the build; `npm run i18n:missing` lists them.
        test('has no keys that en.ts lacks', () => {
            expect(
                Object.keys(catalogue ?? {}).filter((k) => !(k in source)),
                'keys not in en.ts',
            ).toEqual([]);
        });

        test('keeps placeholders, tags and plural forms', () => {
            const problems: string[] = [];
            for (const [key, message] of Object.entries(catalogue ?? {})) {
                if (!(key in source)) {
                    continue;
                }
                const want = forms(source[key]);
                const plural = typeof source[key] !== 'string';
                if (plural !== (typeof message !== 'string')) {
                    problems.push(`${key}: ${plural ? 'needs plural forms' : 'must be a plain string'}`);
                    continue;
                }
                const got = forms(message);
                if (plural) {
                    for (const c of categories) {
                        if (typeof got[c] !== 'string') {
                            problems.push(`${key}: missing the "${c}" form`);
                        }
                    }
                }
                const allowed = new Set(Object.values(want).flatMap(placeholders));
                const wantTags = tags(want.other).join(' ');
                for (const [form, text] of Object.entries(got)) {
                    if (typeof text !== 'string' || text.trim() === '') {
                        problems.push(`${key}.${form}: empty`);
                        continue;
                    }
                    const extra = placeholders(text).filter((p) => !allowed.has(p));
                    if (extra.length > 0) {
                        problems.push(`${key}.${form}: unknown placeholder {${extra.join('}, {')}}`);
                    }
                    if (tags(text).join(' ') !== wantTags) {
                        problems.push(`${key}.${form}: tags differ from English (${wantTags || 'none'})`);
                    }
                }
                // Every placeholder English uses must appear in the "other" form,
                // except count, which a language may spell out ("one document").
                const lost = placeholders(want.other).filter((p) => !placeholders(got.other ?? '').includes(p));
                if (lost.length > 0 && !(plural && lost.every((p) => p === 'count'))) {
                    problems.push(`${key}: lost placeholder {${lost.join('}, {')}}`);
                }
            }
            expect(problems).toEqual([]);
        });
    },
);
