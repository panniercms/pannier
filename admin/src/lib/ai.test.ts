import { describe, expect, test } from 'vite-plus/test';

import { aiNote, isSuggested, modelLabel, noSuggestions, suggest, suggestedFields } from '@/lib/ai';
import type { RichText, Value } from '@/types';

const doc = (text: string): RichText => ({
    type: 'doc',
    content: [{ type: 'paragraph', content: [{ type: 'text', text }] }],
});

describe('suggestions', () => {
    const model = 'anthropic/claude-opus-5-5';
    const filled = suggest(noSuggestions, 'translate', model, { title: 'Bonjour', body: doc('Le port') });

    test('a field stays suggested while it holds what AI filled', () => {
        expect(isSuggested(filled, 'title', 'Bonjour')).toBe(true);
        // A rich text document equal in value, not in identity, still is.
        expect(isSuggested(filled, 'body', doc('Le port'))).toBe(true);
        expect(isSuggested(filled, 'summary', 'Bonjour')).toBe(false);
    });

    test('an edit ends the mark, even one that is undone to something else', () => {
        expect(isSuggested(filled, 'title', 'Bonjour !')).toBe(false);
        expect(isSuggested(filled, 'body', doc('Le vieux port'))).toBe(false);
        expect(isSuggested(filled, 'title', '')).toBe(false);
    });

    test('a later task adds its fields and keeps the others', () => {
        const more = suggest(filled, 'alt_text', 'openai/vision', { alt: 'Boats' });
        expect(more.tasks).toEqual({ title: 'translate', body: 'translate', alt: 'alt_text' });
        expect(more.model).toBe('openai/vision');
        expect(
            suggestedFields(more, { title: 'Bonjour', body: doc('x'), alt: 'Boats' }, ['title', 'body', 'alt']),
        ).toEqual(['title', 'alt']);
    });
});

describe('the save payload', () => {
    const model = 'anthropic/claude-opus-5-5';
    const filled = suggest(noSuggestions, 'translate', model, { title: 'Bonjour', summary: 'Bienvenue' });
    const data: Record<string, Value> = { title: 'Bonjour', summary: 'Bienvenue au port', rank: 3 };

    test('names the fields saved unedited, with their tasks and the model', () => {
        expect(aiNote(filled, data, ['title', 'summary', 'rank'])).toEqual({
            tasks: ['translate'],
            fields: ['title'],
            model,
        });
    });

    test('leaves out a suggested field the save does not send', () => {
        expect(aiNote(filled, data, ['summary', 'rank'])).toBeUndefined();
    });

    test('says nothing when the person edited every suggestion', () => {
        expect(aiNote(filled, { title: 'Salut', summary: 'Bienvenue au port' }, ['title', 'summary'])).toBeUndefined();
    });

    test('says nothing without suggestions', () => {
        expect(aiNote(noSuggestions, data, ['title'])).toBeUndefined();
    });
});

describe('modelLabel', () => {
    test('names Claude models as people know them', () => {
        expect(modelLabel('anthropic/claude-opus-5-5')).toBe('Claude Opus 5.5');
        expect(modelLabel('claude-haiku-5-5')).toBe('Claude Haiku 5.5');
        expect(modelLabel('anthropic/claude-opus-5')).toBe('Claude Opus 5');
    });

    test('keeps any other model as its ID', () => {
        expect(modelLabel('openai/gpt-5-mini')).toBe('gpt-5-mini');
        expect(modelLabel('openai/llama3.3:70b')).toBe('llama3.3:70b');
    });
});
