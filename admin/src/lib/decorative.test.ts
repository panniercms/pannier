import { describe, expect, it } from 'vite-plus/test';

import { keepDecorative } from './decorative';

const image = (alt: string | null) => ({ type: 'image', attrs: { media: 'm1', alt, caption: null } });
const doc = (...content: unknown[]) => ({ type: 'doc', content });

describe('keepDecorative', () => {
    it('marks a rich text image with an empty alt as decorative', () => {
        expect(keepDecorative({ body: doc(image('')) })).toEqual({
            body: doc({ type: 'image', attrs: { media: 'm1', alt: '', caption: null, decorative: true } }),
        });
    });

    it('leaves images with alt text, or with none of their own, alone', () => {
        const values = { body: doc(image('Boats'), image(null)), title: '' };
        expect(keepDecorative(values)).toBe(values);
    });

    it('finds images in group and blocks items', () => {
        const values = { sections: [{ _key: 'a', text: doc(image('')) }] };
        const out = keepDecorative(values);
        expect(out.sections[0]?.text.content[0]).toMatchObject({ attrs: { decorative: true } });
        expect(values.sections[0]?.text.content[0]).not.toHaveProperty('attrs.decorative');
    });
});
