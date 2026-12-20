import fs from 'node:fs';
import { expect, test } from 'vitest';

// @ts-expect-error A script of the repository, not part of the build.
import { regions, formatOf } from '../../scripts/formats.mjs';
import { languages } from '@/locales/languages';

// The server writes the dates in its messages and the timeline's cards
// from a file of Intl's formats (internal/adminui/formats.go, written by
// scripts/formats.mjs). This keeps the file in step with the browser's
// Intl: run `make update-golden` when it fails.
test('the server’s formats file matches Intl', () => {
    const file = new URL('../../../internal/adminui/formats.json', import.meta.url);
    const golden = JSON.parse(fs.readFileSync(file, 'utf8')) as Record<string, unknown>;
    const tags = [...new Set([...languages.map((l) => l.tag), ...(regions as string[])])].sort();
    const want = Object.fromEntries(tags.map((tag) => [tag, (formatOf as (tag: string) => unknown)(tag)]));
    expect(golden).toEqual(want);
});
