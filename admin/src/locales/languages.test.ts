import { expect, test } from 'vite-plus/test';

import { languages } from './languages';

// The registry (ADR 0036) and the catalogues in this directory must agree:
// the build writes one JSON file per entry, and the server offers what the
// registry lists. server.ts is not a language: en.ts includes it.

const files = Object.keys(
    import.meta.glob(['./*.ts', '!./languages.ts', '!./server.ts', '!./*.test.ts'], { eager: false }),
).map((path) => path.slice(2, -3));

test('every catalogue is in the registry, and every entry has a catalogue', () => {
    const tags = languages.map((l) => l.tag);
    expect([...tags].sort()).toEqual([...files].sort());
});

test('English comes first', () => {
    expect(languages[0]).toMatchObject({ tag: 'en' });
});

test('tags are canonical BCP 47, and unique', () => {
    for (const { tag } of languages) {
        expect(Intl.getCanonicalLocales(tag)[0], tag).toBe(tag);
    }
    expect(new Set(languages.map((l) => l.tag)).size).toBe(languages.length);
});

test('Portuguese is European Portuguese', () => {
    // Intl reads a bare "pt" as Brazilian (ADR 0036, question 6).
    const tags: string[] = languages.map((l) => l.tag);
    expect(tags).not.toContain('pt');
    expect(tags).toContain('pt-PT');
});

test('each language has a name in itself and a direction', () => {
    for (const l of languages) {
        expect(l.name.trim(), l.tag).not.toBe('');
        expect(['ltr', 'rtl']).toContain(l.dir);
    }
});
