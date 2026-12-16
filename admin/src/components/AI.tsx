import { useForm, usePage } from '@inertiajs/react';
import { ExternalLink, LoaderCircle, Sparkles } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

import { useToast } from '@/components/Toasts';
import { Button, Dialog, Field, describedBy, inputClass } from '@/components/ui';
import { AIError, askAI, isSuggested, modelLabel, noSuggestions, suggest, aiNote, type AltTextAnswer } from '@/lib/ai';
import { formatNumber, t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { MediaItem, SharedProps } from '@/types';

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
}: {
    label: string;
    busyLabel: string;
    busy: boolean;
    disabled?: boolean;
    onClick: () => void;
    describedById?: string;
}) {
    return (
        <Button
            tone="secondary"
            size="sm"
            disabled={busy || disabled}
            onClick={onClick}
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
    const [suggestions, setSuggestions] = useState(noSuggestions);
    const form = useForm<{ alt: string }>('patch', `${paths.media}/${item.id}`, { alt: item.alt ?? '' });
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
        const answer = await write({ media: item.id, ...record });
        if (answer) {
            form.setData('alt', answer.alt);
            setSuggestions((s) => suggest(s, 'alt_text', answer.model, { alt: answer.alt }));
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
