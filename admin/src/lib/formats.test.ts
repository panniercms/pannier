import fs from 'node:fs';
import { expect, test } from 'vitest';

// @ts-expect-error A script of the repository, not part of the build.
import { regions, formatOf, samplesOf } from '../../scripts/formats.mjs';
import { languages } from '@/locales/languages';

// The server writes the dates in its messages and the timeline's cards, and
// i18n.FormatDate its seven styles (ADR 0055, section 2), from a file of
// Intl's formats (i18n/formats.json, written by scripts/formats.mjs, which
// also writes what Intl gives for sample moments in i18n/testdata/dates.json
// for Go's own test). This keeps both files in step with the browser's
// Intl: run `make update-golden` when it fails.
const tags = [...new Set([...languages.map((l) => l.tag), ...(regions as string[])])].sort();

const read = (file: string) =>
    JSON.parse(fs.readFileSync(new URL(`../../../i18n/${file}`, import.meta.url), 'utf8')) as Record<string, unknown>;

test('the server’s formats file matches Intl', () => {
    const want = Object.fromEntries(tags.map((tag) => [tag, (formatOf as (tag: string) => unknown)(tag)]));
    expect(read('formats.json')).toEqual(want);
});

test('the dates Go’s test compares with are Intl’s', () => {
    const want = Object.fromEntries(tags.map((tag) => [tag, (samplesOf as (tag: string) => unknown)(tag)]));
    expect(read('testdata/dates.json')).toEqual(want);
});
