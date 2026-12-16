import {
    Files,
    File,
    Languages,
    ListTree,
    MapPin,
    Mic,
    Newspaper,
    SlidersHorizontal,
    Tag,
    UsersRound,
} from 'lucide-react';
import { describe, expect, test } from 'vite-plus/test';

import { collectionIcon, icons } from '@/lib/collectionIcon';

describe('collectionIcon', () => {
    test('the collections of the reference app get their kind', () => {
        expect(collectionIcon('articles')).toBe(Newspaper);
        expect(collectionIcon('authors')).toBe(UsersRound);
        expect(collectionIcon('tags')).toBe(Tag);
        expect(collectionIcon('pages')).toBe(File);
        expect(collectionIcon('menus')).toBe(ListTree);
        expect(collectionIcon('strings')).toBe(Languages);
    });

    test('a word after an underscore or a hyphen counts', () => {
        expect(collectionIcon('site_settings', true)).toBe(SlidersHorizontal);
        expect(collectionIcon('blog-posts')).toBe(Newspaper);
    });

    test('anything else is a page, or a stack of pages', () => {
        expect(collectionIcon('widgets')).toBe(Files);
        expect(collectionIcon('widgets', true)).toBe(File);
    });

    test('the icon the developer chose wins over the name', () => {
        expect(collectionIcon('dispatches', false, 'mic')).toBe(Mic);
        expect(collectionIcon('articles', false, 'map-pin')).toBe(MapPin);
    });

    test('an icon the admin does not ship falls back to the name', () => {
        expect(collectionIcon('articles', false, 'spaceship')).toBe(Newspaper);
        expect(collectionIcon('widgets', false, 'toString')).toBe(Files);
        expect(collectionIcon('widgets', false, '')).toBe(Files);
    });

    test('every icon is a kebab-case lucide name with a component', () => {
        const names = Object.keys(icons);
        expect(names.length).toBeGreaterThanOrEqual(40);
        expect(names.length).toBeLessThanOrEqual(60);
        for (const name of names) {
            expect(name).toMatch(/^[a-z][a-z0-9]*(-[a-z0-9]+)*$/);
            expect(icons[name]).toBeTruthy();
        }
    });
});
