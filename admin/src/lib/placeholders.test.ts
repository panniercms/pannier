import { describe, expect, test } from 'vite-plus/test';

import { placeholderProblems, placeholders } from '@/lib/placeholders';

describe('placeholders', () => {
    test('lists each placeholder once, in order', () => {
        expect(placeholders('Page {page} of {pages}, {page}, {not one} and {}')).toEqual(['page', 'pages']);
    });

    test('finds dropped and misspelt placeholders', () => {
        expect(placeholderProblems('By {author}', 'Par {author}')).toEqual({ missing: [], unknown: [] });
        expect(placeholderProblems('By {author}', 'Par {autor}')).toEqual({ missing: ['author'], unknown: ['autor'] });
        expect(placeholderProblems('Page {page} of {pages}', 'Page {page}')).toEqual({
            missing: ['pages'],
            unknown: [],
        });
        expect(placeholderProblems('By {author}', '')).toEqual({ missing: [], unknown: [] });
    });
});
