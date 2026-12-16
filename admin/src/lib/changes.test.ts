import { describe, expect, test } from 'vite-plus/test';

import { changeLabeler } from '@/lib/changes';
import type { FieldNames } from '@/types';

const labels: Record<string, string> = { en: 'English', fr: 'Français' };
const locales = { on: true, label: (code: string) => labels[code] ?? code };

const articles: FieldNames = {
    fields: [
        { name: 'title', label: 'Title' },
        { name: 'slug', label: 'Slug' },
        { name: 'sections', label: 'Sections' },
        { name: 'seo_title', label: 'Titre de recherche' },
    ],
    seo: { fields: ['seo_title'], preview: true },
};

describe('changeLabeler', () => {
    test('a localized field is named with its language', () => {
        const label = changeLabeler(articles, locales);
        expect(label('slug.fr')).toBe('Slug (Français)');
        expect(label('title.en')).toBe('Title (English)');
    });

    test('a shared field, or a group or blocks field, is named by its label', () => {
        const label = changeLabeler(articles, locales);
        expect(label('sections')).toBe('Sections');
        expect(label('sections.fr')).toBe('Sections (Français)');
    });

    test('a field is named as the server gives it, already in the admin’s language', () => {
        expect(changeLabeler(articles, locales)('seo_title')).toBe('Titre de recherche');
    });

    test('with one locale, a localized field needs no language', () => {
        expect(changeLabeler(articles, { ...locales, on: false })('slug.en')).toBe('Slug');
    });

    test('a field that is gone, or unknown fields, keep their names', () => {
        const label = changeLabeler(articles, locales);
        expect(label('subtitle')).toBe('subtitle');
        expect(label('subtitle.fr')).toBe('subtitle (Français)');
        expect(changeLabeler(undefined, locales)('slug.fr')).toBe('slug (Français)');
    });

    test('media keys are named', () => {
        const label = changeLabeler('media', locales);
        expect(label('alt')).toBe('Alt text');
        expect(label('focal_point')).toBe('Focal point');
        expect(label('filename')).toBe('File name');
    });
});
