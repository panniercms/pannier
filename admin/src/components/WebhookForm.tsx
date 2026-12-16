import { Plus, Trash2 } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { t } from '@/lib/i18n';
import type { WebhookChoices, WebhookRow } from '@/types';

import { Button, describedBy, Field, IconButton, inputClass } from '@/components/ui';

// WebhookForm is a webhook's settings (ADR 0045, section 7): its name and
// URL, the events it hears of (whole families or one by one), the
// collections and locales that limit them, the role it reads as, whether
// it receives the record, draft changes and submitted values, how many
// requests it may have in flight, and its custom headers, whose values are
// secret: a saved header shows as set, and an empty value keeps it.

export interface WebhookValues {
    name: string;
    url: string;
    events: string[];
    collections: string[];
    locales: string[];
    reads_as: string;
    include_record: boolean;
    include_drafts: boolean;
    include_values: boolean;
    concurrency: number;
    headers: { name: string; value: string; saved: boolean }[];
}

export function valuesOf(w: WebhookRow | null): WebhookValues {
    if (!w) {
        return {
            name: '',
            url: '',
            events: ['record.published', 'record.unpublished', 'record.deleted'],
            collections: [],
            locales: [],
            reads_as: 'public',
            include_record: false,
            include_drafts: false,
            include_values: false,
            concurrency: 1,
            headers: [],
        };
    }
    return {
        name: w.name,
        url: w.url,
        events: [...w.events],
        collections: [...w.collections],
        locales: [...w.locales],
        reads_as: w.readsAs,
        include_record: w.includeRecord,
        include_drafts: w.includeDrafts,
        include_values: w.includeValues,
        concurrency: w.concurrency,
        headers: w.headers.map((name) => ({ name, value: '', saved: true })),
    };
}

// payloadOf is what the server takes: headers without the saved flag.
export function payloadOf(v: WebhookValues): Record<string, unknown> {
    return { ...v, headers: v.headers.map((h) => ({ name: h.name, value: h.value })) };
}

const maxHeaders = 10;

export function WebhookForm({
    initial,
    choices,
    errors,
    busy,
    submitLabel,
    onSubmit,
    onCancel,
}: {
    initial: WebhookValues;
    choices: WebhookChoices;
    errors: Record<string, string>;
    busy: boolean;
    submitLabel: string;
    onSubmit: (v: WebhookValues) => void;
    onCancel?: () => void;
}) {
    const id = useId();
    const [v, setV] = useState<WebhookValues>(initial);
    const [someCollections, setSomeCollections] = useState(initial.collections.length > 0);
    const [someLocales, setSomeLocales] = useState(initial.locales.length > 0);
    const set = (change: Partial<WebhookValues>) => setV((prev) => ({ ...prev, ...change }));
    const toggle = (list: string[], value: string, on: boolean) =>
        on ? [...list.filter((x) => x !== value), value] : list.filter((x) => x !== value);

    function submit(e: FormEvent) {
        e.preventDefault();
        onSubmit({
            ...v,
            collections: someCollections ? v.collections : [],
            locales: someLocales ? v.locales : [],
        });
    }

    const byFamily = choices.families.map((family) => {
        const prefix = family.slice(0, -1);
        return { family, events: choices.events.filter((e) => e.startsWith(prefix)) };
    });

    return (
        <form onSubmit={submit} noValidate className="space-y-5" aria-busy={busy || undefined}>
            <div className="grid gap-4 sm:grid-cols-2">
                <Field id={`${id}-name`} label={t('webhooks.form.name')} error={errors.name} required>
                    <input
                        id={`${id}-name`}
                        className={inputClass}
                        value={v.name}
                        maxLength={80}
                        autoComplete="off"
                        aria-invalid={errors.name ? true : undefined}
                        aria-describedby={describedBy(`${id}-name`, undefined, errors.name)}
                        onChange={(e) => set({ name: e.target.value })}
                    />
                </Field>
                <Field
                    id={`${id}-url`}
                    label={t('webhooks.form.url')}
                    help={choices.allowPrivate ? t('webhooks.form.urlHelpPrivate') : t('webhooks.form.urlHelp')}
                    error={errors.url}
                    required
                >
                    <input
                        id={`${id}-url`}
                        type="url"
                        inputMode="url"
                        className={`${inputClass} font-mono`}
                        value={v.url}
                        maxLength={2000}
                        autoComplete="off"
                        spellCheck={false}
                        aria-invalid={errors.url ? true : undefined}
                        aria-describedby={describedBy(`${id}-url`, 'help', errors.url)}
                        onChange={(e) => set({ url: e.target.value })}
                    />
                </Field>
            </div>

            <fieldset className="space-y-2" aria-describedby={errors.events ? `${id}-events-error` : undefined}>
                <legend className="text-[13px] font-medium">{t('webhooks.form.events')}</legend>
                <p className="text-[13px] text-muted">{t('webhooks.form.eventsHelp')}</p>
                <div className="grid gap-3 sm:grid-cols-3">
                    {byFamily.map(({ family, events }) => {
                        const whole = v.events.includes(family);
                        return (
                            <div key={family} className="space-y-1.5 rounded-lg p-3 ring-1 ring-line">
                                <label className="flex min-h-6 items-center gap-2 text-[13px] font-medium">
                                    <input
                                        type="checkbox"
                                        checked={whole}
                                        onChange={(e) =>
                                            set({
                                                events: e.target.checked
                                                    ? [
                                                          ...v.events.filter(
                                                              (x) => x !== family && !events.includes(x),
                                                          ),
                                                          family,
                                                      ]
                                                    : v.events.filter((x) => x !== family),
                                            })
                                        }
                                    />
                                    {t('webhooks.form.family', { family })}
                                </label>
                                <ul className="ps-5">
                                    {events.map((name) => (
                                        <li key={name}>
                                            <label className="flex min-h-6 min-w-0 items-center gap-2 font-mono text-[12px]">
                                                <input
                                                    type="checkbox"
                                                    checked={whole || v.events.includes(name)}
                                                    disabled={whole}
                                                    onChange={(e) =>
                                                        set({ events: toggle(v.events, name, e.target.checked) })
                                                    }
                                                />
                                                {/* A long name (review.changes_requested) wraps in its card. */}
                                                <span className="min-w-0 [overflow-wrap:anywhere]">{name}</span>
                                            </label>
                                        </li>
                                    ))}
                                </ul>
                            </div>
                        );
                    })}
                </div>
                {errors.events && (
                    <p id={`${id}-events-error`} className="text-[13px] text-danger">
                        {errors.events}
                    </p>
                )}
            </fieldset>

            <fieldset className="space-y-2">
                <legend className="text-[13px] font-medium">{t('webhooks.form.collections')}</legend>
                <div className="flex flex-wrap gap-x-4 gap-y-1.5 text-[13px]">
                    <label className="inline-flex items-center gap-2">
                        <input
                            type="radio"
                            name={`${id}-collections`}
                            checked={!someCollections}
                            onChange={() => setSomeCollections(false)}
                        />
                        {t('webhooks.form.allCollections')}
                    </label>
                    <label className="inline-flex items-center gap-2">
                        <input
                            type="radio"
                            name={`${id}-collections`}
                            checked={someCollections}
                            onChange={() => setSomeCollections(true)}
                        />
                        {t('webhooks.form.someCollections')}
                    </label>
                </div>
                {someCollections && (
                    <ul className="flex flex-wrap gap-x-4 gap-y-1.5 ps-1" aria-label={t('webhooks.form.collections')}>
                        {choices.collections.map((c) => (
                            <li key={c.name}>
                                <label className="inline-flex items-center gap-2 text-[13px]">
                                    <input
                                        type="checkbox"
                                        checked={v.collections.includes(c.name)}
                                        onChange={(e) =>
                                            set({ collections: toggle(v.collections, c.name, e.target.checked) })
                                        }
                                    />
                                    {c.label}
                                </label>
                            </li>
                        ))}
                    </ul>
                )}
                {errors.collections && <p className="text-[13px] text-danger">{errors.collections}</p>}
            </fieldset>

            {choices.locales.length > 0 && (
                <fieldset className="space-y-2">
                    <legend className="text-[13px] font-medium">{t('webhooks.form.locales')}</legend>
                    <div className="flex flex-wrap gap-x-4 gap-y-1.5 text-[13px]">
                        <label className="inline-flex items-center gap-2">
                            <input
                                type="radio"
                                name={`${id}-locales`}
                                checked={!someLocales}
                                onChange={() => setSomeLocales(false)}
                            />
                            {t('webhooks.form.allLocales')}
                        </label>
                        <label className="inline-flex items-center gap-2">
                            <input
                                type="radio"
                                name={`${id}-locales`}
                                checked={someLocales}
                                onChange={() => setSomeLocales(true)}
                            />
                            {t('webhooks.form.someLocales')}
                        </label>
                    </div>
                    {someLocales && (
                        <ul className="flex flex-wrap gap-x-4 gap-y-1.5 ps-1" aria-label={t('webhooks.form.locales')}>
                            {choices.locales.map((l) => (
                                <li key={l.code}>
                                    <label className="inline-flex items-center gap-2 text-[13px]">
                                        <input
                                            type="checkbox"
                                            checked={v.locales.includes(l.code)}
                                            onChange={(e) =>
                                                set({ locales: toggle(v.locales, l.code, e.target.checked) })
                                            }
                                        />
                                        {l.label}
                                    </label>
                                </li>
                            ))}
                        </ul>
                    )}
                    {errors.locales && <p className="text-[13px] text-danger">{errors.locales}</p>}
                </fieldset>
            )}

            <div className="grid gap-4 sm:grid-cols-2">
                <Field
                    id={`${id}-role`}
                    label={t('webhooks.form.readsAs')}
                    help={t('webhooks.form.readsAsHelp')}
                    error={errors.reads_as}
                >
                    <select
                        id={`${id}-role`}
                        className={inputClass}
                        value={v.reads_as}
                        aria-invalid={errors.reads_as ? true : undefined}
                        aria-describedby={describedBy(`${id}-role`, 'help', errors.reads_as)}
                        onChange={(e) => set({ reads_as: e.target.value })}
                    >
                        {choices.roles.map((r) => (
                            <option key={r.name} value={r.name} disabled={!r.allowed}>
                                {r.allowed ? r.label : t('webhooks.form.roleTooStrong', { role: r.label })}
                            </option>
                        ))}
                    </select>
                </Field>
                <Field
                    id={`${id}-concurrency`}
                    label={t('webhooks.form.concurrency')}
                    help={t('webhooks.form.concurrencyHelp')}
                    error={errors.concurrency}
                >
                    <select
                        id={`${id}-concurrency`}
                        className={inputClass}
                        value={v.concurrency}
                        aria-describedby={describedBy(`${id}-concurrency`, 'help', errors.concurrency)}
                        onChange={(e) => set({ concurrency: Number(e.target.value) })}
                    >
                        {[1, 2, 3, 4, 5, 6, 7, 8].map((n) => (
                            <option key={n} value={n}>
                                {n}
                            </option>
                        ))}
                    </select>
                </Field>
            </div>

            <fieldset className="space-y-2">
                <legend className="text-[13px] font-medium">{t('webhooks.form.include')}</legend>
                <label className="flex items-start gap-2 text-[13px]">
                    <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={v.include_record}
                        aria-describedby={`${id}-record-help`}
                        onChange={(e) => set({ include_record: e.target.checked })}
                    />
                    <span>
                        {t('webhooks.form.includeRecord')}
                        <span id={`${id}-record-help`} className="block text-muted">
                            {t('webhooks.form.includeRecordHelp')}
                        </span>
                    </span>
                </label>
                <label className="flex items-start gap-2 text-[13px]">
                    <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={v.include_drafts}
                        aria-describedby={`${id}-drafts-help`}
                        onChange={(e) => set({ include_drafts: e.target.checked })}
                    />
                    <span>
                        {t('webhooks.form.includeDrafts')}
                        <span id={`${id}-drafts-help`} className="block text-muted">
                            {t('webhooks.form.includeDraftsHelp')}
                        </span>
                    </span>
                </label>
                <label className="flex items-start gap-2 text-[13px]">
                    <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={v.include_values}
                        aria-describedby={`${id}-values-help`}
                        onChange={(e) => set({ include_values: e.target.checked })}
                    />
                    <span>
                        {t('webhooks.form.includeValues')}
                        <span id={`${id}-values-help`} className="block text-muted">
                            {t('webhooks.form.includeValuesHelp')}
                        </span>
                    </span>
                </label>
            </fieldset>

            <fieldset className="space-y-2">
                <legend className="text-[13px] font-medium">{t('webhooks.form.headers')}</legend>
                <p className="text-[13px] text-muted">{t('webhooks.form.headersHelp')}</p>
                {v.headers.length > 0 && (
                    <ul className="space-y-2">
                        {v.headers.map((h, i) => (
                            <li key={i} className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
                                <input
                                    className={`${inputClass} font-mono`}
                                    value={h.name}
                                    aria-label={t('webhooks.form.headerName', { n: i + 1 })}
                                    placeholder={t('webhooks.form.headerNamePlaceholder')}
                                    autoComplete="off"
                                    spellCheck={false}
                                    onChange={(e) =>
                                        set({
                                            headers: v.headers.map((x, j) =>
                                                j === i ? { ...x, name: e.target.value, saved: false } : x,
                                            ),
                                        })
                                    }
                                />
                                <input
                                    className={`${inputClass} font-mono`}
                                    type="password"
                                    value={h.value}
                                    aria-label={t('webhooks.form.headerValue', { n: i + 1 })}
                                    placeholder={h.saved ? t('webhooks.form.headerSaved') : ''}
                                    autoComplete="new-password"
                                    onChange={(e) =>
                                        set({
                                            headers: v.headers.map((x, j) =>
                                                j === i ? { ...x, value: e.target.value } : x,
                                            ),
                                        })
                                    }
                                />
                                <IconButton
                                    icon={Trash2}
                                    label={t('webhooks.form.removeHeader', { name: h.name || String(i + 1) })}
                                    onClick={() => set({ headers: v.headers.filter((_, j) => j !== i) })}
                                />
                            </li>
                        ))}
                    </ul>
                )}
                {v.headers.length < maxHeaders && (
                    <Button
                        tone="secondary"
                        size="sm"
                        onClick={() => set({ headers: [...v.headers, { name: '', value: '', saved: false }] })}
                    >
                        <Plus className="size-3.5" aria-hidden />
                        {t('webhooks.form.addHeader')}
                    </Button>
                )}
                {errors.headers && <p className="text-[13px] text-danger">{errors.headers}</p>}
            </fieldset>

            <div className="flex justify-end gap-2 border-t border-line pt-4">
                {onCancel && (
                    <Button tone="secondary" onClick={onCancel}>
                        {t('common.cancel')}
                    </Button>
                )}
                <Button type="submit" disabled={busy}>
                    {submitLabel}
                </Button>
            </div>
        </form>
    );
}
