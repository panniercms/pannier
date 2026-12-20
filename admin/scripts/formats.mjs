// Writes internal/adminui/formats.json: how Intl writes a date (dateStyle
// medium), a date and time (with timeStyle short) and a number in each
// registry language and the regions people most often pair with them. The
// server writes the dates and numbers inside its messages and on the
// timeline's cards from this file (internal/adminui/formats.go), so they
// read as the admin writes them in the browser. `make update-golden` runs
// it; src/lib/formats.test.ts fails when it is stale.
//
//   node scripts/formats.mjs            write the file
//   node scripts/formats.mjs --print    print it instead
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { registryFile, registryTags } from './plurals.mjs';

// Regions whose dates or numbers differ from their language's own.
export const regions = [
    'en-AU',
    'en-CA',
    'en-GB',
    'en-IE',
    'en-IN',
    'en-NZ',
    'en-ZA',
    'de-AT',
    'de-CH',
    'es-419',
    'es-AR',
    'es-MX',
    'es-US',
    'fr-BE',
    'fr-CA',
    'fr-CH',
    'it-CH',
    'nl-BE',
    'pt',
    'pt-BR',
];

// A template is a list of literals and fields: {day}, {month}, {year},
// {hour}, {minute} and {period} (AM or PM).
function template(parts) {
    return parts.map((p) => {
        switch (p.type) {
            case 'day':
            case 'month':
            case 'year':
            case 'hour':
            case 'minute':
                return `{${p.type}}`;
            case 'dayPeriod':
                return '{period}';
            default:
                return p.value;
        }
    });
}

// formatOf is one locale's formats.
export function formatOf(tag) {
    const date = new Intl.DateTimeFormat(tag, { dateStyle: 'medium', timeZone: 'UTC' });
    const dateTime = new Intl.DateTimeFormat(tag, { dateStyle: 'medium', timeStyle: 'short', timeZone: 'UTC' });
    // The 2nd of each month, at 1:05 and 13:05: whether day, month and hour
    // are padded, the months as a date names them, and AM and PM.
    const sample = (m, h = 1) => new Date(Date.UTC(2026, m, 2, h, 5));
    const part = (f, d, type) => f.formatToParts(d).find((p) => p.type === type)?.value ?? '';
    const months = Array.from({ length: 12 }, (_, m) => part(date, sample(m), 'month'));
    for (let m = 0; m < 12; m++) {
        if (part(dateTime, sample(m), 'month') !== months[m]) {
            throw new Error(`${tag}: a date and a date-time name month ${m + 1} differently`);
        }
    }
    const numeric = months.every((m) => /^\d+$/.test(m));
    const group = (n) => new Intl.NumberFormat(tag).formatToParts(n).find((p) => p.type === 'group')?.value ?? '';
    return {
        date: template(date.formatToParts(sample(0))),
        dateTime: template(dateTime.formatToParts(sample(0))),
        months: numeric ? [] : months,
        monthPad: numeric && months[0].length === 2,
        dayPad: part(date, sample(0), 'day').length === 2,
        hourPad: part(dateTime, sample(0), 'hour').length === 2,
        hour12: dateTime.resolvedOptions().hour12 === true,
        periods: [part(dateTime, sample(0, 1), 'dayPeriod'), part(dateTime, sample(0, 13), 'dayPeriod')],
        decimal: new Intl.NumberFormat(tag).formatToParts(1.5).find((p) => p.type === 'decimal')?.value ?? '.',
        group: group(1_234_567),
        groupFour: group(1234) !== '',
    };
}

// render writes one line per locale.
export function render(tags) {
    const all = [...new Set([...tags, ...regions])].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    const lines = all.map((tag) => `  ${JSON.stringify(tag)}: ${JSON.stringify(formatOf(tag))}`);
    return `{\n${lines.join(',\n')}\n}\n`;
}

const here = path.dirname(fileURLToPath(import.meta.url));
export const formatsFile = path.join(here, '..', '..', 'internal', 'adminui', 'formats.json');

if (process.argv[1] === fileURLToPath(import.meta.url)) {
    const text = render(registryTags(registryFile));
    if (process.argv.includes('--print')) {
        process.stdout.write(text);
    } else {
        fs.writeFileSync(formatsFile, text);
    }
}
