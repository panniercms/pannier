import { describe, expect, test } from 'vite-plus/test';

import {
    aiCause,
    aiNote,
    isSuggested,
    modelLabel,
    noSuggestions,
    parseLimit,
    settle,
    suggest,
    suggestedFields,
    suggestionDiff,
    unchangedSince,
    withdraw,
} from '@/lib/ai';
import { richDiff, side, wordDiff } from '@/lib/compareDiff';
import type { FieldMeta, RichText, Value } from '@/types';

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
            by: { title: 'translate' },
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

// Phase 2 (ADR 0053): the text tasks' compare, and the marks and cause of
// what they and Search engine fields fill.
const field = (name: string, kind: FieldMeta['kind'] = 'text') => ({ name, label: name, kind }) as FieldMeta;

describe('the compare of a text task', () => {
    test('shows what AI took out and what it added, word by word', () => {
        const diff = suggestionDiff(
            field('summary', 'longtext'),
            'Welcome to our old harbour.',
            'Welcome to the harbour.',
        );
        expect(diff?.status).toBe('changed');
        const segs = wordDiff('Welcome to our old harbour.', 'Welcome to the harbour.');
        expect(
            side(segs, 'before')
                .filter((s) => s.op === 'del')
                .map((s) => s.text.trim()),
        ).toEqual(['our old']);
        expect(
            side(segs, 'after')
                .filter((s) => s.op === 'ins')
                .map((s) => s.text.trim()),
        ).toEqual(['the']);
    });

    test('compares rich text block by block', () => {
        const diff = suggestionDiff(field('body', 'richtext'), doc('Helo harbour'), doc('Hello harbour'));
        expect(diff?.before).toEqual(doc('Helo harbour'));
        expect(diff?.after).toEqual(doc('Hello harbour'));
        expect(richDiff(diff?.before, diff?.after).map((r) => r.op)).toEqual(['changed']);
    });

    test('has nothing to show when AI changed nothing', () => {
        expect(suggestionDiff(field('title'), 'Hello', 'Hello')).toBeNull();
        expect(suggestionDiff(field('body', 'richtext'), doc('Same'), doc('Same'))).toBeNull();
    });
});

describe('marks and the cause of phase 2', () => {
    const model = 'anthropic/claude-opus-5-5';

    test('an accepted suggestion is marked until the field is edited, and undo ends it', () => {
        const s = suggest(noSuggestions, 'shorten', model, { summary: 'Short.' });
        expect(isSuggested(s, 'summary', 'Short.')).toBe(true);
        expect(isSuggested(s, 'summary', 'Short!')).toBe(false);
        // Undo puts the old value back: not AI's, so not marked.
        expect(isSuggested(s, 'summary', 'The long text it was.')).toBe(false);
    });

    test('a field asked again keeps only its latest task', () => {
        let s = suggest(noSuggestions, 'shorten', model, { summary: 'Short.' });
        s = suggest(s, 'fix_spelling', model, { summary: 'Short, fixed.' });
        expect(s.tasks.summary).toBe('fix_spelling');
        expect(isSuggested(s, 'summary', 'Short.')).toBe(false);
    });

    test('a save names every task whose fields it sends unedited', () => {
        let s = suggest(noSuggestions, 'seo', model, { seo_title: 'Harbour', seo_description: 'All about it.' });
        s = suggest(s, 'rewrite', model, { summary: 'Friendlier.' });
        const data: Record<string, Value> = {
            seo_title: 'Harbour',
            seo_description: 'Edited.',
            summary: 'Friendlier.',
        };
        expect(aiNote(s, data, ['seo_title', 'seo_description', 'summary'])).toEqual({
            tasks: ['seo', 'rewrite'],
            fields: ['seo_title', 'summary'],
            by: { seo_title: 'seo', summary: 'rewrite' },
            model,
        });
    });
});

describe('the sentence of a save with AI', () => {
    test('one task has its own', () => {
        expect(aiCause(['translate'])).toBe('translated');
        expect(aiCause(['shorten'])).toBe('shortened');
        expect(aiCause(['rewrite'])).toBe('rewrote');
        expect(aiCause(['fix_spelling'])).toBe('spelling');
        expect(aiCause(['seo'])).toBe('seo');
    });

    test('several share one, and an unknown task is an edit', () => {
        expect(aiCause(['seo', 'shorten'])).toBe('several');
        expect(aiCause(['translate', 'rewrite'])).toBe('several');
        expect(aiCause(['later_task'])).toBe('edited');
    });
});

// The review fixes (ADR 0053, note of 2026-12-17).
describe('a mark ends with the edit', () => {
    const model = 'anthropic/claude-opus-5-5';

    test('typing the suggestion again does not bring its mark back', () => {
        const filled = suggest(noSuggestions, 'seo', model, { seo_title: 'Harbour' });
        const edited = settle(filled, { seo_title: 'Harbour!' });
        expect(isSuggested(edited, 'seo_title', 'Harbour')).toBe(false);
        expect(
            aiNote(settle(edited, { seo_title: 'Harbour' }), { seo_title: 'Harbour' }, ['seo_title']),
        ).toBeUndefined();
    });

    test('settling keeps the suggestions the form still holds, as they were', () => {
        const filled = suggest(noSuggestions, 'translate', model, { title: 'Bonjour', summary: 'Bienvenue' });
        expect(settle(filled, { title: 'Bonjour', summary: 'Bienvenue' })).toBe(filled);
        expect(Object.keys(settle(filled, { title: 'Bonjour', summary: 'x' }).values)).toEqual(['title']);
    });

    test('undo gives each field the suggestion it had before', () => {
        const before = suggest(noSuggestions, 'translate', model, { title: 'Bonjour' });
        const after = suggest(before, 'shorten', model, { title: 'Salut', summary: 'Court.' });
        const undone = withdraw(after, before, ['title', 'summary']);
        expect(undone.values).toEqual({ title: 'Bonjour' });
        expect(undone.tasks).toEqual({ title: 'translate' });
    });
});

describe('an answer that arrives late', () => {
    test('fills only the fields the person left as they were', () => {
        expect(
            unchangedSince({ title: '', summary: '' }, { title: 'Mon titre', summary: '' }, ['title', 'summary']),
        ).toEqual({
            kept: ['summary'],
            changed: ['title'],
        });
    });
});

describe('a limit as typed', () => {
    test('is a whole number, or empty for none', () => {
        expect(parseLimit('', 100)).toBeNull();
        expect(parseLimit(' 12000 ', 100000)).toBe(12000);
    });

    test('is refused rather than saved as none', () => {
        for (const text of ['12,000', '1.5', '-3', '0', 'ten', '1e3', '100001']) {
            expect(parseLimit(text, 100000)).toBeUndefined();
        }
    });
});
