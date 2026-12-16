import { describe, expect, test } from 'vite-plus/test';

import { breadcrumb, canvasMeasure, fit } from '@/lib/snippet';

// Ten pixels a character, and twenty for a W, so a prefix's width is easy
// to say.
const measure = (text: string) => Array.from(text).reduce((w, c) => w + (c === 'W' ? 20 : 10), 0);

describe('fit', () => {
    test('a text within the limit is shown whole', () => {
        expect(fit('Hello', 50, measure)).toEqual({ shown: 'Hello', rest: '', width: 50, chars: 5 });
    });

    test('a text past the limit is cut at the last character that fits', () => {
        expect(fit('Hello, world', 55, measure)).toEqual({ shown: 'Hello', rest: ', world', width: 120, chars: 12 });
    });

    test('wide letters take more room', () => {
        expect(fit('WWWaa', 60, measure)).toEqual({ shown: 'WWW', rest: 'aa', width: 80, chars: 5 });
    });

    test('characters outside the BMP count once and are not split', () => {
        const got = fit('ab😀cd', 30, measure);
        expect(got.shown).toBe('ab😀');
        expect(got.chars).toBe(5);
    });

    test('nothing fits a limit narrower than one character', () => {
        expect(fit('abc', 5, measure).shown).toBe('');
    });

    test('without a canvas, a character is half the font size', () => {
        expect(canvasMeasure('20px Arial')('abcd')).toBe(40);
    });
});

describe('breadcrumb', () => {
    test('the host, then each part of the path', () => {
        expect(breadcrumb('https://example.com/articles/the-harbour')).toBe('example.com › articles › the-harbour');
    });

    test('encoded parts are decoded and a port is kept', () => {
        expect(breadcrumb('http://localhost:8194/el/articles/%CE%B3%CE%B5%CE%B9%CE%B1')).toBe(
            'localhost:8194 › el › articles › γεια',
        );
    });

    test('a home page is its host', () => {
        expect(breadcrumb('https://example.com/')).toBe('example.com');
    });

    test('text that is not a URL is shown as it is', () => {
        expect(breadcrumb('/articles/x')).toBe('/articles/x');
    });
});
