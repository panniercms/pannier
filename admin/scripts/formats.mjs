// Writes i18n/formats.json: how Intl writes dates and numbers in each
// registry language and the regions people most often pair with them.
//
// - For the server's messages and the timeline's cards (internal/datefmt,
//   called by internal/adminui): a date (dateStyle medium), a date and time
//   (with timeStyle short) and a number, so they read as the admin writes
//   them in the browser.
// - For i18n.FormatDate and the localdate view function (ADR 0055, section
//   2): seven styles, each with its pattern and the month and weekday names
//   as that style writes them, so a Greek, Polish, Czech, Russian or
//   Ukrainian long date has the month in the genitive and `month` alone has
//   it in the nominative, as CLDR has them.
//
// It also writes i18n/testdata/dates.json, what Intl writes for sample
// moments in every style, which Go's own test compares i18n.FormatDate with.
// Before writing, it checks each style's pattern and names against Intl for
// every day of two years. `make update-golden` runs it;
// src/lib/formats.test.ts fails when either file is stale.
//
//   node scripts/formats.mjs            write the files
//   node scripts/formats.mjs --print    print formats.json instead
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

// The styles of i18n.DateStyle, and the Intl options of each.
export const styles = {
    short: { dateStyle: 'short' },
    medium: { dateStyle: 'medium' },
    long: { dateStyle: 'long' },
    full: { dateStyle: 'full' },
    day: { weekday: 'short', day: 'numeric', month: 'short' },
    month: { month: 'long', year: 'numeric' },
    time: { timeStyle: 'short' },
};

// A template is a list of literals and fields: {day}, {month}, {year},
// {weekday}, {hour}, {minute} and {period} (AM or PM).
function template(parts) {
    return parts.map((p) => {
        switch (p.type) {
            case 'day':
            case 'month':
            case 'year':
            case 'weekday':
            case 'hour':
            case 'minute':
                return `{${p.type}}`;
            case 'dayPeriod':
                return '{period}';
            case 'literal':
                return p.value;
            default:
                throw new Error(`a date part of type ${p.type} has no field`);
        }
    });
}

const utc = (y, m, d, h = 0, min = 0) => new Date(Date.UTC(y, m, d, h, min));

// samples are the moments of i18n/testdata/dates.json; i18n's test makes
// the same ones (formats_test.go, sample). Their weekdays are all seven.
export const samples = Array.from({ length: 14 }, (_, i) =>
    utc(i === 13 ? 2009 : 2026, i % 12, 1 + ((i * 9) % 28), (i * 7) % 24, (i * 13) % 60),
);

// styleOf is one locale's style: its pattern, its month and weekday names
// (none when it writes no name), and how it writes numbers.
function styleOf(tag, options) {
    const f = new Intl.DateTimeFormat(tag, { ...options, timeZone: 'UTC' });
    const first = utc(2026, 0, 2, 1, 5);
    // V8's format writes a space where formatToParts has a narrow no-break
    // space (U+202F, as in "2:30 PM" and "a. m."): take format's, which is
    // what a page shows.
    const spaced =
        f.format(first) !==
        f
            .formatToParts(first)
            .map((p) => p.value)
            .join('');
    const text = (s) => (spaced ? s.replaceAll('\u202f', ' ') : s);
    const part = (d, type) => text(f.formatToParts(d).find((p) => p.type === type)?.value ?? '');
    const pattern = template(f.formatToParts(first)).map((p) => (/^\{\w+\}$/.test(p) ? p : text(p)));
    const has = (field) => pattern.includes(`{${field}}`);
    const months = has('month') ? Array.from({ length: 12 }, (_, m) => part(utc(2026, m, 2), 'month')) : [];
    const numeric = months.every((m) => /^\d+$/.test(m));
    // 4 January 2026 is a Sunday, as time.Weekday counts from.
    const weekdays = has('weekday') ? Array.from({ length: 7 }, (_, d) => part(utc(2026, 0, 4 + d), 'weekday')) : [];
    const resolved = f.resolvedOptions();
    if (has('hour') && !['h12', 'h23'].includes(resolved.hourCycle)) {
        throw new Error(`${tag}: hour cycle ${resolved.hourCycle}`);
    }
    return compact({
        pattern,
        months: numeric ? [] : months,
        weekdays,
        monthPad: numeric && has('month') && months[0].length === 2,
        dayPad: has('day') && part(first, 'day').length === 2,
        year2: has('year') && part(first, 'year').length === 2,
        hourPad: has('hour') && part(first, 'hour').length === 2,
        hour12: has('hour') && resolved.hourCycle === 'h12',
        periods: has('period') ? [part(utc(2026, 0, 2, 1), 'dayPeriod'), part(utc(2026, 0, 2, 13), 'dayPeriod')] : [],
    });
}

// compact leaves out what a style does not use, so the file stays small.
function compact(o) {
    return Object.fromEntries(
        Object.entries(o).filter(([, v]) => v !== false && !(Array.isArray(v) && v.length === 0)),
    );
}

// fill writes d in a style, as i18n.FormatDate does (internal/datefmt).
export function fill(style, d) {
    const pad = (n, two) => (two && n < 10 ? `0${n}` : String(n));
    return style.pattern
        .map((p) => {
            switch (p) {
                case '{day}':
                    return pad(d.getUTCDate(), style.dayPad);
                case '{month}':
                    return style.months ? style.months[d.getUTCMonth()] : pad(d.getUTCMonth() + 1, style.monthPad);
                case '{year}':
                    return style.year2 ? pad(d.getUTCFullYear() % 100, true) : String(d.getUTCFullYear());
                case '{weekday}':
                    return style.weekdays[d.getUTCDay()];
                case '{hour}': {
                    let h = d.getUTCHours();
                    if (style.hour12) {
                        h %= 12;
                        if (h === 0) h = 12;
                    }
                    return pad(h, style.hourPad);
                }
                case '{minute}':
                    return pad(d.getUTCMinutes(), true);
                case '{period}':
                    return style.periods[d.getUTCHours() < 12 ? 0 : 1];
                default:
                    return p;
            }
        })
        .join('');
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
        styles: Object.fromEntries(Object.entries(styles).map(([name, options]) => [name, styleOf(tag, options)])),
    };
}

// check fails when a style, filled in as Go fills it, writes any day of
// 2009 or 2026, at an hour that moves through the day, otherwise than Intl.
export function check(tag, format) {
    for (const [name, options] of Object.entries(styles)) {
        const f = new Intl.DateTimeFormat(tag, { ...options, timeZone: 'UTC' });
        for (const year of [2009, 2026]) {
            for (let day = 0; day < 365; day++) {
                const d = utc(year, 0, 1 + day, (day * 7) % 24, (day * 13) % 60);
                const want = f.format(d);
                const got = fill(format.styles[name], d);
                if (got !== want) {
                    throw new Error(
                        `${tag} ${name}: ${d.toISOString()} is ${JSON.stringify(want)} in Intl, ${JSON.stringify(got)} from its pattern`,
                    );
                }
            }
        }
    }
}

// tagsOf is every tag the file has, sorted.
export function tagsOf(tags) {
    return [...new Set([...tags, ...regions])].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

// render writes one line per locale.
export function render(tags) {
    const lines = tagsOf(tags).map((tag) => {
        const format = formatOf(tag);
        check(tag, format);
        return `  ${JSON.stringify(tag)}: ${JSON.stringify(format)}`;
    });
    return `{\n${lines.join(',\n')}\n}\n`;
}

// samplesOf is what Intl writes for each sample in each style of a locale.
export function samplesOf(tag) {
    return Object.fromEntries(
        Object.entries(styles).map(([name, options]) => {
            const f = new Intl.DateTimeFormat(tag, { ...options, timeZone: 'UTC' });
            return [name, samples.map((d) => f.format(d))];
        }),
    );
}

// renderSamples writes one line per locale.
export function renderSamples(tags) {
    const lines = tagsOf(tags).map((tag) => `  ${JSON.stringify(tag)}: ${JSON.stringify(samplesOf(tag))}`);
    return `{\n${lines.join(',\n')}\n}\n`;
}

const here = path.dirname(fileURLToPath(import.meta.url));
export const formatsFile = path.join(here, '..', '..', 'i18n', 'formats.json');
export const samplesFile = path.join(here, '..', '..', 'i18n', 'testdata', 'dates.json');

if (process.argv[1] === fileURLToPath(import.meta.url)) {
    const tags = registryTags(registryFile);
    const text = render(tags);
    if (process.argv.includes('--print')) {
        process.stdout.write(text);
    } else {
        fs.writeFileSync(formatsFile, text);
        fs.mkdirSync(path.dirname(samplesFile), { recursive: true });
        fs.writeFileSync(samplesFile, renderSamples(tags));
    }
}
