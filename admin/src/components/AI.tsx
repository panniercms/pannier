import { useForm, usePage } from '@inertiajs/react';
import { ExternalLink, LoaderCircle, Minimize2, PenLine, SpellCheck, Sparkles } from 'lucide-react';
import { useEffect, useId, useRef, useState, type FormEvent } from 'react';

import { DiffValue } from '@/components/DiffValue';
import { useToast } from '@/components/Toasts';
import { Button, Dialog, Field, Menu, buttonClass, describedBy, inputClass } from '@/components/ui';
import {
    AIError,
    askAI,
    isSuggested,
    modelLabel,
    noSuggestions,
    settle,
    suggest,
    aiNote,
    suggestionDiff,
    withdraw,
    type AltTextAnswer,
    type TextAnswer,
    type TextTask,
} from '@/lib/ai';
import { keepDecorative } from '@/lib/decorative';
import { formatNumber, t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { FieldMeta, MediaItem, SharedProps, Value } from '@/types';

// AI in the editor's controls (ADR 0053). They show only when the server
// says AI is on for the person (the shared pannier.ai).

// useAI is the person's AI, or null: whether its controls show, and the
// model ("anthropic/claude-opus-5-5").
export function useAI(): { model: string; edge: number } | null {
    const { pannier } = usePage<SharedProps>().props;
    return pannier.ai ?? null;
}

// AIMark follows the label of a field AI filled, until the person edits
// it or saves: a suggestion to review, not yet the person's text.
export function AIMark() {
    return (
        <span className="ms-1 inline-flex items-center gap-0.5 self-center rounded bg-accent-soft px-1 py-0.5 text-[11px] leading-none font-medium text-accent-text">
            <Sparkles className="size-3" aria-hidden />
            {t('ai.suggested')}
        </span>
    );
}

// AIButton starts a task: "Write with AI", busy while it runs.
export function AIButton({
    label,
    busyLabel,
    busy,
    disabled,
    onClick,
    describedById,
    ariaLabel,
}: {
    label: string;
    busyLabel: string;
    busy: boolean;
    disabled?: boolean;
    onClick: () => void;
    describedById?: string;
    // A longer name, which starts with the visible label (WCAG 2.5.3).
    ariaLabel?: string;
}) {
    return (
        <Button
            tone="secondary"
            size="sm"
            disabled={busy || disabled}
            onClick={onClick}
            aria-label={busy ? undefined : ariaLabel}
            aria-describedby={describedById}
            aria-busy={busy || undefined}
        >
            {busy ? (
                <LoaderCircle className="size-4 animate-spin" aria-hidden />
            ) : (
                <Sparkles className="size-4" aria-hidden />
            )}
            {busy ? busyLabel : label}
        </Button>
    );
}

// useAltText asks for alt text: the media library's form and the image
// field's dialog share it. It returns the request's state and a function
// that resolves with the answer, or null after a failure it has toasted.
export function useAltText() {
    const paths = usePaths();
    const toast = useToast();
    const [busy, setBusy] = useState(false);
    const abort = useRef<AbortController | null>(null);
    useEffect(() => () => abort.current?.abort(), []);
    async function write(body: {
        media: string;
        collection?: string;
        id?: string;
        locale?: string;
    }): Promise<AltTextAnswer | null> {
        abort.current?.abort();
        const controller = new AbortController();
        abort.current = controller;
        setBusy(true);
        try {
            return await askAI<AltTextAnswer>(paths.aiAltText, body, controller.signal);
        } catch (e) {
            if (e instanceof AIError) {
                toast(e.message, 'error');
            }
            return null;
        } finally {
            if (abort.current === controller) {
                setBusy(false);
            }
        }
    }
    return { busy, write };
}

// useAltFill keeps an alt text field's suggestion: it fills AI's answer
// only while the field holds what it held when AI was asked (else a toast
// says so and the person's text stays), marks it until the person edits
// it, and offers an Undo that puts back the text and mark it had.
export function useAltFill(alt: string, setAlt: (alt: string) => void) {
    const toast = useToast();
    const [suggestions, setSuggestions] = useState(noSuggestions);
    const now = useRef(alt);
    now.current = alt;
    const marks = useRef(suggestions);
    marks.current = suggestions;
    useEffect(() => setSuggestions((s) => settle(s, { alt })), [alt]);
    function fill(answer: AltTextAnswer, sent: string): boolean {
        if (now.current !== sent) {
            toast(t('ai.changedMeanwhile', { count: 1, fields: t('media.altText') }), 'error');
            return false;
        }
        const before = now.current;
        const prev = marks.current;
        setAlt(answer.alt);
        setSuggestions((s) => suggest(s, 'alt_text', answer.model, { alt: answer.alt }));
        toast(t('ai.altText.filled'), 'success', {
            label: t('common.undo'),
            undo: true,
            onSelect: () => {
                setAlt(before);
                setSuggestions((s) => withdraw(s, prev, ['alt']));
            },
        });
        return true;
    }
    return { suggestions, setSuggestions, fill };
}

// altTextNote says what Alt text sends, beside its button.
export function altTextNote(model: string, edge: number, withTitle: boolean): string {
    return withTitle
        ? t('ai.altText.noteWithTitle', { edge: formatNumber(edge), model: modelLabel(model) })
        : t('ai.altText.note', { edge: formatNumber(edge), model: modelLabel(model) });
}

// AltTextDialog is the image field's "Alt text": the file's alt text in
// the media library, which AI may write from a resized copy of the image
// and the record's title, filled in unsaved until the person saves it.
export function AltTextDialog({
    item,
    open,
    onClose,
    record,
    canEdit,
}: {
    item: MediaItem;
    open: boolean;
    onClose: () => void;
    // The record whose image field opened it, and the locale being edited.
    record?: { collection: string; id: string; locale?: string };
    canEdit: boolean;
}) {
    const paths = usePaths();
    const toast = useToast();
    const ai = useAI();
    const { busy, write } = useAltText();
    const form = useForm<{ alt: string }>('patch', `${paths.media}/${item.id}`, { alt: item.alt ?? '' });
    const { suggestions, setSuggestions, fill } = useAltFill(form.data.alt, (alt) => form.setData('alt', alt));
    useEffect(() => {
        if (open) {
            form.setDefaults({ alt: item.alt ?? '' });
            form.reset();
            setSuggestions(noSuggestions);
        }
        // Opening starts from the library's alt text.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [open, item.id]);
    const suggested = isSuggested(suggestions, 'alt', form.data.alt);

    async function writeAlt() {
        const sent = form.data.alt;
        const answer = await write({ media: item.id, ...record });
        if (answer && fill(answer, sent)) {
            document.getElementById('field-alt-text')?.focus();
        }
    }

    function save(e: FormEvent) {
        e.preventDefault();
        if (!canEdit || form.processing || !form.isDirty) {
            return;
        }
        const note = aiNote(suggestions, form.data, ['alt']);
        form.transform((data) => (note ? { ...data, _ai: note } : data));
        form.submit({
            preserveScroll: true,
            preserveState: true,
            onSuccess: () => {
                toast(t('ai.altText.saved'));
                onClose();
            },
        });
    }

    const id = 'field-alt-text';
    const help = t('ai.altText.dialogHelp');
    return (
        <Dialog open={open} onClose={onClose} labelledBy="alt-text-title" className="max-w-lg">
            <form onSubmit={save} noValidate>
                <div className="space-y-4 p-5">
                    <div>
                        <h2 id="alt-text-title" className="text-[15px] font-semibold">
                            {t('ai.altText.dialogTitle', { file: item.filename })}
                        </h2>
                        <p className="mt-0.5 text-[13px] text-muted">{t('ai.altText.dialogIntro')}</p>
                    </div>
                    <Field
                        id={id}
                        label={t('media.altText')}
                        help={help}
                        error={form.errors.alt}
                        hint={suggested ? <AIMark /> : undefined}
                    >
                        <textarea
                            id={id}
                            rows={3}
                            maxLength={500}
                            disabled={!canEdit || form.processing}
                            readOnly={busy}
                            value={form.data.alt}
                            onChange={(e) => form.setData('alt', e.target.value)}
                            aria-describedby={describedBy(id, help, form.errors.alt)}
                            aria-invalid={form.errors.alt ? true : undefined}
                            className={`${inputClass} resize-y [field-sizing:content]`}
                        />
                    </Field>
                    {ai && canEdit && (
                        <div className="space-y-1.5">
                            <AIButton
                                label={t('ai.altText.write')}
                                busyLabel={t('ai.altText.writing')}
                                busy={busy}
                                disabled={form.processing}
                                onClick={() => void writeAlt()}
                                describedById="alt-text-ai-note"
                            />
                            <p id="alt-text-ai-note" className="text-[12px] text-muted">
                                {altTextNote(ai.model, ai.edge, !!record)}
                            </p>
                        </div>
                    )}
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    {canEdit && (
                        <Button type="submit" disabled={!form.isDirty || form.processing}>
                            {t('common.save')}
                        </Button>
                    )}
                </div>
            </form>
        </Dialog>
    );
}

// The provider's terms, which govern what it keeps (ADR 0053, section 4).
// An OpenAI-compatible service's are its own, which Pannier cannot name.
export const anthropicTerms = 'https://www.anthropic.com/legal/commercial-terms';

// SentList says what each task sends, and nothing else (ADR 0053,
// section 4).
export function SentList({ edge }: { edge: number }) {
    return (
        <dl className="space-y-3 text-[13px]">
            <div>
                <dt className="font-medium">{t('ai.task.translate')}</dt>
                <dd className="text-muted">{t('ai.sent.translate')}</dd>
            </div>
            <div>
                <dt className="font-medium">{t('ai.task.alt_text')}</dt>
                <dd className="text-muted">{t('ai.sent.altText', { edge: formatNumber(edge) })}</dd>
            </div>
            <div>
                <dt className="font-medium">{t('ai.sent.textTasks')}</dt>
                <dd className="text-muted">{t('ai.sent.text')}</dd>
            </div>
            <div>
                <dt className="font-medium">{t('ai.task.seo')}</dt>
                <dd className="text-muted">{t('ai.sent.seo', { chars: formatNumber(seoTextChars) })}</dd>
            </div>
            <div>
                <dt className="font-medium">{t('ai.sent.neverTitle')}</dt>
                <dd className="text-muted">{t('ai.sent.never')}</dd>
            </div>
        </dl>
    );
}

// Terms says whose terms govern what the provider keeps.
export function Terms({ provider }: { provider: string }) {
    return provider === 'openai' ? (
        <p className="text-[13px] text-muted">{t('ai.terms.openai')}</p>
    ) : (
        <p className="text-[13px] text-muted">
            {t('ai.terms.anthropic')}{' '}
            <a
                href={anthropicTerms}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 font-medium text-accent-text hover:underline"
            >
                {t('ai.terms.anthropicLink')}
                <ExternalLink className="size-3.5" aria-hidden />
            </a>
        </p>
    );
}

// seoTextChars is how much of a record's main text Search engine fields
// sends at most, as the server cuts it (ai.MaxEditText).
const seoTextChars = 30000;

const taskIcons = { shorten: Minimize2, rewrite: PenLine, fix_spelling: SpellCheck };

// AIFieldMenu is the menu of AI's text tasks on a text, long text or rich
// text field (ADR 0053, phase 2): Shorten, Rewrite… and Fix spelling. In a
// field's corner it shows while the field is hovered or has focus, as the
// comment marker does; beside the title it always shows.
export function AIFieldMenu({
    field,
    empty,
    onPick,
    place = 'corner',
}: {
    field: FieldMeta;
    // Whether the field has no text yet: the tasks wait for some.
    empty: boolean;
    onPick: (task: TextTask) => void;
    place?: 'corner' | 'title';
}) {
    const label = t('ai.text.menu', { field: field.label });
    const hint = empty ? t('ai.text.emptyHint') : undefined;
    return (
        <Menu
            label={label}
            align="end"
            items={(['shorten', 'rewrite', 'fix_spelling'] as TextTask[]).map((task) => ({
                label: task === 'rewrite' ? t('ai.text.rewriteItem') : t(`ai.task.${task}`),
                icon: taskIcons[task],
                disabled: empty,
                hint,
                onSelect: () => onPick(task),
            }))}
            trigger={(props) => (
                <button
                    type="button"
                    {...props}
                    aria-label={label}
                    title={label}
                    className={`grid size-6 place-items-center rounded-md text-subtle transition-opacity hover:bg-hover hover:text-fg aria-expanded:bg-hover aria-expanded:text-fg ${
                        place === 'corner'
                            ? 'opacity-0 group-focus-within/field:opacity-100 group-hover/field:opacity-100 focus-visible:opacity-100 aria-expanded:opacity-100'
                            : ''
                    }`}
                >
                    <Sparkles className="size-3.5" aria-hidden />
                </button>
            )}
        />
    );
}

// TextRequest is a text task the person picked from a field's menu: the
// field, its value as the form holds it, and where it is.
export interface TextRequest {
    task: TextTask;
    field: FieldMeta;
    value: Value;
    collection: string;
    id: string;
    locale: string;
    // The language of the value, for lang and dir.
    lang: string;
    dir: 'ltr' | 'rtl';
}

const noLookups = { before: { titles: {}, media: {} }, after: { titles: {}, media: {} } };

// AITextDialog runs a text task and shows its answer beside the field's
// value before it replaces it (ADR 0053, section 1): the text now with
// what AI took out struck through, the suggestion with what it added
// underlined. Accept fills the form, unsaved; Discard leaves it as it was.
// Shorten and Fix spelling ask at once; Rewrite first takes an optional
// instruction.
export function AITextDialog({
    request,
    onClose,
    onAccept,
    maxInstruction,
}: {
    request: TextRequest | null;
    onClose: () => void;
    onAccept: (answer: TextAnswer) => void;
    maxInstruction: number;
}) {
    const paths = usePaths();
    const ai = useAI();
    const id = useId();
    const [answer, setAnswer] = useState<TextAnswer | null>(null);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const [instruction, setInstruction] = useState('');
    const abort = useRef<AbortController | null>(null);
    const accept = useRef<HTMLButtonElement>(null);

    async function ask(req: TextRequest, how: string) {
        abort.current?.abort();
        const controller = new AbortController();
        abort.current = controller;
        setBusy(true);
        setError('');
        setAnswer(null);
        try {
            const got = await askAI<TextAnswer>(
                paths.aiText,
                {
                    task: req.task,
                    collection: req.collection,
                    id: req.id,
                    field: req.field.name,
                    locale: req.locale,
                    instruction: req.task === 'rewrite' ? how : '',
                    value: keepDecorative(req.value),
                },
                controller.signal,
            );
            if (abort.current === controller) {
                setAnswer(got);
            }
        } catch (e) {
            if (e instanceof AIError && abort.current === controller) {
                setError(e.message);
            }
        } finally {
            if (abort.current === controller) {
                setBusy(false);
            }
        }
    }

    // Opening starts afresh; Shorten and Fix spelling ask at once.
    useEffect(() => {
        setAnswer(null);
        setError('');
        setInstruction('');
        if (request && request.task !== 'rewrite') {
            void ask(request, '');
        }
        return () => abort.current?.abort();
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [request]);

    // The answer arrives: the cursor goes to Accept, so Enter takes it.
    const diff = answer && request ? suggestionDiff(request.field, request.value, answer.value) : null;
    const changed = diff !== null;
    useEffect(() => {
        if (changed) {
            accept.current?.focus();
        }
    }, [changed]);

    if (!request || !ai) {
        return null;
    }
    const { field, task } = request;
    const titleId = `${id}-title`;
    const rewrite = task === 'rewrite';
    const instructionId = `${id}-instruction`;
    const instructionHelp = t('ai.text.instructionHelp', { max: formatNumber(maxInstruction) });
    const side = (which: 'before' | 'after') => (
        <section
            aria-labelledby={`${id}-${which}`}
            // It scrolls when the text is long, so it takes focus to be read
            // from the keyboard. Relative: the diff's screen-reader words
            // are absolutely placed, and must stay inside this side rather
            // than stretch the dialog.
            tabIndex={0}
            className="relative max-h-[45vh] min-w-0 overflow-y-auto rounded-lg p-0.5 focus-visible:outline-2 focus-visible:outline-accent"
        >
            <h3 id={`${id}-${which}`} className="mb-1.5 text-[12px] font-medium text-subtle">
                {which === 'before' ? t('ai.text.now') : t('ai.text.suggestion')}
            </h3>
            {diff && <DiffValue diff={diff} at={which} lookups={noLookups} code={request.lang} dir={request.dir} />}
        </section>
    );
    return (
        <Dialog open onClose={onClose} labelledBy={titleId} className="max-w-3xl">
            <div className="space-y-4 p-5">
                <div>
                    <h2 id={titleId} className="text-[15px] font-semibold">
                        {t(`ai.text.title.${task}`, { field: field.label })}
                    </h2>
                    <p className="mt-0.5 text-[13px] text-muted">
                        {t('ai.text.intro', { model: modelLabel(answer?.model ?? ai.model) })}
                    </p>
                </div>
                {rewrite && (
                    <div className="space-y-1.5">
                        <label htmlFor={instructionId} className="block text-[13px] font-medium">
                            {t('ai.text.instruction')}
                        </label>
                        <div className="flex flex-wrap gap-2">
                            <input
                                id={instructionId}
                                type="text"
                                autoFocus
                                maxLength={maxInstruction}
                                value={instruction}
                                disabled={busy}
                                onChange={(e) => setInstruction(e.target.value)}
                                onKeyDown={(e) => {
                                    if (e.key === 'Enter') {
                                        e.preventDefault();
                                        void ask(request, instruction);
                                    }
                                }}
                                aria-describedby={`${instructionId}-help`}
                                className={`${inputClass} min-w-0 flex-1 basis-60`}
                            />
                            <AIButton
                                label={answer || error ? t('ai.text.again') : t('ai.text.rewrite')}
                                busyLabel={t('ai.text.busy.rewrite')}
                                busy={busy}
                                onClick={() => void ask(request, instruction)}
                            />
                        </div>
                        <p id={`${instructionId}-help`} className="text-[12px] text-muted">
                            {instructionHelp}
                        </p>
                    </div>
                )}
                <div aria-live="polite">
                    {busy && (
                        <p role="status" className="flex items-center gap-2 text-[13px] text-muted">
                            <LoaderCircle className="size-4 animate-spin" aria-hidden />
                            {t(`ai.text.busy.${task}`)}
                        </p>
                    )}
                    {error && (
                        <p role="alert" className="text-[13px] text-danger">
                            {error}
                        </p>
                    )}
                    {answer && !changed && <p className="text-[13px] text-muted">{t('ai.text.same')}</p>}
                </div>
                {answer && changed && (
                    <div className="grid gap-3 sm:grid-cols-2" lang={request.lang || undefined} dir={request.dir}>
                        {side('before')}
                        {side('after')}
                    </div>
                )}
            </div>
            <div className="flex flex-wrap items-center gap-2 border-t border-line bg-raised px-5 py-3">
                {!rewrite && (answer || error) && !busy && (
                    <Button tone="ghost" size="sm" onClick={() => void ask(request, '')}>
                        {t('ai.text.again')}
                    </Button>
                )}
                <div className="ms-auto flex gap-2">
                    <Button tone="secondary" onClick={onClose}>
                        {t('ai.text.discard')}
                    </Button>
                    <button
                        ref={accept}
                        type="button"
                        disabled={!changed || busy}
                        onClick={() => answer && onAccept(answer)}
                        className={buttonClass()}
                    >
                        {t('ai.text.accept')}
                    </button>
                </div>
            </div>
        </Dialog>
    );
}
