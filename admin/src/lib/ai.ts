import { diffField, type FieldDiff } from '@/lib/compareDiff';
import { t, type MessageKey } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import { sameValue } from '@/lib/values';
import type { FieldMeta, Value } from '@/types';

// AI in the editor (ADR 0053): what AI filled in a form, which stays marked
// "Suggested by AI" until the person edits it or saves, and what a save
// reports of it. Nothing here saves: a suggestion is an unsaved change.

export type AITask = 'translate' | 'alt_text' | 'shorten' | 'rewrite' | 'fix_spelling' | 'seo';

// TextTask is a task of a text field's menu (ADR 0053, phase 2).
export type TextTask = 'shorten' | 'rewrite' | 'fix_spelling';

export const textTasks: TextTask[] = ['shorten', 'rewrite', 'fix_spelling'];

// Suggestions are the values AI put in a form, by field, with the task that
// made each and the model ("anthropic/claude-opus-5-5").
export interface Suggestions {
    values: Record<string, Value>;
    tasks: Record<string, AITask>;
    model: string;
}

export const noSuggestions: Suggestions = { values: {}, tasks: {}, model: '' };

// suggest adds what a task filled to the suggestions so far.
export function suggest(s: Suggestions, task: AITask, model: string, values: Record<string, Value>): Suggestions {
    const tasks = { ...s.tasks };
    for (const name of Object.keys(values)) {
        tasks[name] = task;
    }
    return { values: { ...s.values, ...values }, tasks, model };
}

// isSuggested reports whether a field still holds what AI filled: an edit
// that changes it, even back and forth to something else, ends the mark.
export function isSuggested(s: Suggestions, name: string, current: Value): boolean {
    return name in s.values && sameValue(s.values[name] ?? null, current);
}

// settle forgets each suggestion the form no longer holds, so a manual
// edit ends its mark for good: typing AI's text again is the person's
// own. It returns s itself when nothing changed.
export function settle(s: Suggestions, data: Record<string, Value>): Suggestions {
    const gone = Object.keys(s.values).filter((name) => !sameValue(s.values[name] ?? null, data[name] ?? null));
    if (gone.length === 0) {
        return s;
    }
    const values = { ...s.values };
    const tasks = { ...s.tasks };
    for (const name of gone) {
        delete values[name];
        delete tasks[name];
    }
    return { ...s, values, tasks };
}

// withdraw takes back what a task filled in names, for its Undo: each
// field gets the suggestion it had before, or none.
export function withdraw(s: Suggestions, before: Suggestions, names: string[]): Suggestions {
    const values = { ...s.values };
    const tasks = { ...s.tasks };
    for (const name of names) {
        if (name in before.values) {
            values[name] = before.values[name] ?? null;
            const task = before.tasks[name];
            if (task) {
                tasks[name] = task;
            }
        } else {
            delete values[name];
            delete tasks[name];
        }
    }
    return { ...s, values, tasks, model: before.model || s.model };
}

// unchangedSince splits the fields of an answer into those the form still
// holds as they were when the request was sent, which the answer may fill,
// and those the person changed meanwhile, which it leaves alone.
export function unchangedSince(
    sent: Record<string, Value>,
    now: Record<string, Value>,
    names: string[],
): { kept: string[]; changed: string[] } {
    const kept: string[] = [];
    const changed: string[] = [];
    for (const name of names) {
        (sameValue(sent[name] ?? null, now[name] ?? null) ? kept : changed).push(name);
    }
    return { kept, changed };
}

// parseLimit reads a limit as typed: empty is no limit (null), digits a
// whole number from 1 to max; anything else, such as "12,000" or "1.5",
// is not a limit (undefined), so the form says so rather than saving none.
export function parseLimit(text: string, max: number): number | null | undefined {
    const v = text.trim();
    if (v === '') {
        return null;
    }
    if (!/^\d+$/.test(v)) {
        return undefined;
    }
    const n = Number(v);
    return Number.isSafeInteger(n) && n >= 1 && n <= max ? n : undefined;
}

// suggestedFields are the fields that still hold AI's value, among names.
export function suggestedFields(s: Suggestions, data: Record<string, Value>, names: string[]): string[] {
    return names.filter((name) => isSuggested(s, name, data[name] ?? null));
}

export interface AINote {
    tasks: AITask[];
    fields: string[];
    // by names the task that filled each field, so the server keeps only
    // the tasks of the fields the save changes.
    by: Record<string, AITask>;
    model: string;
}

// aiNote is what a save sends of the suggestions (ADR 0053, section 7):
// the fields it sends that still hold AI's value, the tasks that filled
// them and the model; undefined when there are none, as when the person
// edited every suggestion. The server keeps those the save changes.
export function aiNote(s: Suggestions, data: Record<string, Value>, sent: string[]): AINote | undefined {
    const fields = suggestedFields(s, data, sent);
    if (fields.length === 0 || !s.model) {
        return undefined;
    }
    const tasks = [...new Set(fields.map((f) => s.tasks[f]).filter((task): task is AITask => !!task))];
    const by: Record<string, AITask> = {};
    for (const f of fields) {
        const task = s.tasks[f];
        if (task) {
            by[f] = task;
        }
    }
    return { tasks, fields, by, model: s.model };
}

// modelLabel names a model as people know it: "anthropic/claude-opus-5-5"
// is Claude Opus 5.5; another model is its ID.
export function modelLabel(ref: string): string {
    const id = ref.includes('/') ? ref.slice(ref.indexOf('/') + 1) : ref;
    const m = /^claude-([a-z]+)-(\d+)(?:-(\d+))?$/.exec(id);
    if (!m || !m[1] || !m[2]) {
        return id;
    }
    const family = m[1].charAt(0).toUpperCase() + m[1].slice(1);
    return `Claude ${family} ${m[3] ? `${m[2]}.${m[3]}` : m[2]}`;
}

// providerLabel names a provider.
export function providerLabel(provider: string): string {
    return provider === 'openai' ? t('ai.provider.openai') : t('ai.provider.anthropic');
}

export class AIError extends Error {}

// askAI posts a task to the admin and returns its answer, or throws an
// AIError with the server's sentence: a refusal, a limit, or the provider's
// failure in plain words.
export async function askAI<T>(url: string, body: unknown, signal?: AbortSignal): Promise<T> {
    let res: Response;
    try {
        res = await fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            signal,
            headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
            body: JSON.stringify(body),
        });
    } catch (e) {
        if (e instanceof DOMException && e.name === 'AbortError') {
            throw e;
        }
        throw new AIError(t('ai.offline'));
    }
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
        throw new AIError(typeof data.message === 'string' && data.message ? data.message : t('ai.failed'));
    }
    return data as T;
}

// The answers of the tasks.
export interface TranslateAnswer {
    values: Record<string, Value>;
    fields: string[];
    skipped: string[];
    model: string;
}

export interface AltTextAnswer {
    alt: string;
    model: string;
    edge: number;
}

// A text task's answer: the field's new value.
export interface TextAnswer {
    field: string;
    value: Value;
    task: TextTask;
    model: string;
}

// Search engine fields' answer: the search title and description, by
// field, of those the person may change.
export interface SEOAnswer {
    values: Record<string, string>;
    fields: string[];
    model: string;
}

// suggestionDiff is what the compare of a text task shows (ADR 0053,
// section 1): the field's value now against AI's, word by word for text
// and block by block for rich text; null when AI changed nothing.
export function suggestionDiff(field: FieldMeta, now: Value, suggested: Value): FieldDiff | null {
    if (sameValue(now ?? null, suggested ?? null)) {
        return null;
    }
    return diffField(field, now, suggested, [field.name], field.name);
}

// aiCause names what a save with AI's suggestions did, for Activity and
// History: one task's own sentence, or the combined one for several.
export function aiCause(
    tasks: string[],
): 'translated' | 'shortened' | 'rewrote' | 'spelling' | 'seo' | 'several' | 'edited' {
    const known = tasks.filter((task) => task !== 'alt_text');
    if (known.length > 1) {
        return 'several';
    }
    switch (known[0]) {
        case 'translate':
            return 'translated';
        case 'shorten':
            return 'shortened';
        case 'rewrite':
            return 'rewrote';
        case 'fix_spelling':
            return 'spelling';
        case 'seo':
            return 'seo';
    }
    return 'edited';
}

// aiTaskNames lists the tasks of a save as people read them, for the
// combined sentence: "Translate, Shorten".
export function aiTaskNames(tasks: string[]): string[] {
    return tasks.filter((task) => task !== 'alt_text').map((task) => t(`ai.task.${task}` as MessageKey));
}
