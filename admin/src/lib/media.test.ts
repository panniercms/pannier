import { describe, expect, test } from 'vite-plus/test';

import { leavesFile } from '@/lib/media';

const file = '/admin/media/01a29acb-2939-7518-bf41-5a47e4fc009a';
const here = { pathname: file, search: '' };
const get = (url: string, only: string[] = []) => ({ method: 'get', url: new URL(url, 'http://localhost'), only });

describe('leavesFile', () => {
    test('the search typed before the file opened reloads the list behind it, and stays', () => {
        expect(leavesFile(get(`${file}?search=harbour`, ['library']), here)).toBe(false);
    });

    test('the address on view, or a write, stays', () => {
        expect(leavesFile(get(file), here)).toBe(false);
        expect(leavesFile({ ...get(file), method: 'patch' }, here)).toBe(false);
        expect(leavesFile({ ...get('/admin/media/other'), method: 'delete' }, here)).toBe(false);
    });

    test('another file, closing or another page leaves', () => {
        expect(leavesFile(get('/admin/media/01a29acb-0000-7518-bf41-5a47e4fc009a', ['library']), here)).toBe(true);
        expect(leavesFile(get('/admin/media?search=harbour'), here)).toBe(true);
        expect(leavesFile(get('/admin/media?sort=name', ['library']), here)).toBe(true);
        expect(leavesFile(get('/admin/'), here)).toBe(true);
    });

    test('a visit to this file that loads it again, or all of the page, leaves', () => {
        expect(leavesFile(get(`${file}?folder=root`), here)).toBe(true);
        expect(leavesFile(get(`${file}?folder=root`, ['library', 'folders', 'selected']), here)).toBe(true);
    });
});
