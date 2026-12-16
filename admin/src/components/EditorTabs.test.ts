import { describe, expect, test } from 'vite-plus/test';

import { buildTabs, tabSlug } from '@/components/EditorTabs';
import type { CollectionMeta, FieldMeta } from '@/types';

const field = (name: string, more: Partial<FieldMeta> = {}): FieldMeta => ({
    name,
    kind: 'text',
    label: name,
    help: '',
    required: false,
    private: false,
    options: null,
    target: '',
    source: '',
    maxLength: 255,
    places: 0,
    default: null,
    accept: null,
    ...more,
});

const collection = (tabs?: { first: string }): CollectionMeta => ({
    name: 'products',
    label: 'Products',
    singular: 'Product',
    icon: '',
    single: false,
    drafts: false,
    titleField: 'title',
    fields: [],
    columns: [],
    tabs,
});

describe('buildTabs', () => {
    test('a collection without tabs has none', () => {
        expect(buildTabs(collection(), [field('body')], [field('seo_title')])).toEqual([]);
    });

    test('fields without a tab come first, tabs follow their first field, search engines last', () => {
        const tabs = buildTabs(
            collection({ first: '' }),
            [
                field('price', { tab: 'Pricing', section: 'Regular' }),
                field('body'),
                field('vendor', { tab: 'Supply chain' }),
                field('sale', { tab: 'Pricing', section: 'Offer' }),
            ],
            [field('seo_title')],
        );
        expect(tabs.map((tab) => [tab.id, tab.title])).toEqual([
            ['content', 'Content'],
            ['pricing', 'Pricing'],
            ['supply-chain', 'Supply chain'],
            ['search-engines', 'Search engines'],
        ]);
        // Tabs hold sections.
        expect(tabs[1]?.groups.map((g) => [g.title, g.fields.map((f) => f.name)])).toEqual([
            ['Regular', ['price']],
            ['Offer', ['sale']],
        ]);
        expect(tabs[3]?.seo?.map((f) => f.name)).toEqual(['seo_title']);
    });

    test('FirstTab renames the first tab, and a field may name it', () => {
        const tabs = buildTabs(
            collection({ first: 'Event' }),
            [field('starts'), field('venue', { tab: 'Place' }), field('ends', { tab: 'Event' })],
            [],
        );
        expect(tabs.map((tab) => [tab.id, tab.title])).toEqual([
            ['event', 'Event'],
            ['place', 'Place'],
        ]);
        expect(tabs[0]?.groups[0]?.fields.map((f) => f.name)).toEqual(['starts', 'ends']);
    });

    test('an empty first tab is left out', () => {
        const tabs = buildTabs(collection({ first: '' }), [field('price', { tab: 'Pricing' })], []);
        expect(tabs.map((tab) => tab.id)).toEqual(['pricing']);
    });
});

describe('tabSlug', () => {
    test('titles become ids for the address', () => {
        expect(tabSlug('Search engines')).toBe('search-engines');
        expect(tabSlug('  Prices & offers ')).toBe('prices-offers');
        expect(tabSlug('Τιμές')).toBe('τιμές');
        expect(tabSlug('!!')).toBe('tab');
    });
});
