import { Head, Link, useForm, usePage } from '@inertiajs/react';
import { CircleCheck, LoaderCircle, TriangleAlert } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { SentList, Terms } from '@/components/AI';
import { LockMark, Section } from '@/components/MailConnection';
import Studio from '@/components/Studio';
import { useToast } from '@/components/Toasts';
import { Button, Field, Page, describedBy, inputClass, readingColumn } from '@/components/ui';
import { modelLabel, parseLimit, providerLabel } from '@/lib/ai';
import { formatDate } from '@/lib/format';
import { formatList, formatNumber, t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { AISettings, Permission, SharedProps } from '@/types';

interface Props {
    ai: AISettings;
    usage: { tokens: number; requests: number; start: string };
    providers: string[];
    defaultModel: string;
    // The Anthropic models that have fast mode, as the server checks them.
    fastModels: string[];
    // The longer side of the copy of an image Alt text sends.
    edge: number;
    can: { update: Permission };
}

// The limits' bounds, as the server checks them.
const maxLimits = { monthly_tokens: 1_000_000_000_000, daily_requests: 100_000 } as const;

// keyVariable sets the key; while it does, it also sets where requests go.
const keyVariable = 'PANNIER_AI_API_KEY';

interface AIForm {
    provider: string;
    model: string;
    base_url: string;
    api_key: string;
    remove_key: boolean;
    monthly_tokens: string;
    daily_requests: string;
    reasoning: string;
    speed: string;
}

// AI is where an administrator sets up AI in the editor (ADR 0053): the
// provider, the site's key, the model and the limits. Fields the server's
// environment sets are locked and say which variable sets them. The key
// never comes to the page: it knows only whether one is saved, when and by
// whom, and its last four characters. Nothing is sent until a role is
// given "Use AI" in Roles.
export default function AI({ ai, usage, providers, defaultModel, fastModels, edge, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const editable = can.update.allowed;
    const form = useForm<AIForm>('put', paths.ai, {
        provider: ai.provider,
        model: ai.model,
        base_url: ai.base_url,
        api_key: '',
        remove_key: false,
        monthly_tokens: ai.monthly_tokens === null ? '' : String(ai.monthly_tokens),
        daily_requests: ai.daily_requests === null ? '' : String(ai.daily_requests),
        reasoning: ai.reasoning,
        speed: ai.speed,
    });
    const d = form.data;
    const locked = (field: string) => ai.locked[field];
    const lockHelp = (field: string) => {
        const variable = locked(field);
        if (!variable) {
            return undefined;
        }
        // A key from the environment goes only where the environment says.
        return variable === keyVariable && field !== 'api_key'
            ? t('ai.lockedByKey', { variable })
            : t('ai.locked', { variable });
    };
    const openai = d.provider === 'openai';
    // Fast is Anthropic's fast mode on the models that have it, named from
    // the server's list; any OpenAI-compatible model may ask for priority.
    const modelInForm = d.model.trim() || defaultModel;
    const fastNames = formatList(fastModels.map(modelLabel));
    const fastHere = openai || fastModels.some((m) => modelInForm === m || modelInForm.startsWith(`${m}-`));
    const speedHelp = openai
        ? t('ai.speedHelpOpenAI')
        : fastHere
          ? t('ai.speedHelp', { models: fastNames })
          : t('ai.speedUnavailable', { model: modelLabel(modelInForm), models: fastNames });

    // Another provider starts from a clean slate: its model, address,
    // reasoning and speed are not the old one's, and a key typed for the
    // old one is not sent to it. Coming back restores what is saved.
    // Fields the environment sets stay as they are.
    function changeProvider(next: string) {
        const back = next === ai.provider;
        const keep = (field: 'model' | 'base_url' | 'reasoning' | 'speed', prev: AIForm) =>
            locked(field) ? prev[field] : back ? ai[field] : '';
        form.setData((prev) => ({
            ...prev,
            provider: next,
            api_key: '',
            remove_key: false,
            model: keep('model', prev),
            base_url: keep('base_url', prev),
            reasoning: keep('reasoning', prev),
            speed: keep('speed', prev),
        }));
        form.clearErrors('provider', 'api_key', 'model', 'base_url', 'reasoning', 'speed');
    }

    function submit(e: FormEvent) {
        e.preventDefault();
        if (!editable || form.processing) {
            return;
        }
        // A limit that is not a whole number is said, never saved as none.
        form.clearErrors('monthly_tokens', 'daily_requests');
        let invalid = false;
        for (const field of ['monthly_tokens', 'daily_requests'] as const) {
            if (parseLimit(d[field], maxLimits[field]) === undefined) {
                form.setError(field, t('ai.limitInvalid', { max: formatNumber(maxLimits[field]) }));
                invalid = true;
            }
        }
        if (invalid) {
            return;
        }
        form.transform((data) => ({
            ...data,
            monthly_tokens: parseLimit(data.monthly_tokens, maxLimits.monthly_tokens) ?? null,
            daily_requests: parseLimit(data.daily_requests, maxLimits.daily_requests) ?? null,
        }));
        form.submit({
            preserveScroll: true,
            onSuccess: () => form.setData((prev) => ({ ...prev, api_key: '', remove_key: false })),
        });
    }

    return (
        <Page width="wide" title={t('ai.title')} description={t('ai.intro')}>
            <Head title={t('app.pageTitle', { title: t('ai.title'), site: pannier.name })} />
            <div className={readingColumn}>
                <Status ai={ai} />
                <form onSubmit={submit} noValidate className="space-y-4">
                    <Section
                        title={t('ai.provider')}
                        intro={openai ? t('ai.provider.openaiNote') : t('ai.provider.anthropicNote')}
                    >
                        <Field
                            id="ai-provider"
                            label={t('ai.field.provider')}
                            help={lockHelp('provider')}
                            error={form.errors.provider}
                            hint={<LockMark locked={!!locked('provider')} />}
                        >
                            <select
                                id="ai-provider"
                                className={inputClass}
                                value={d.provider}
                                disabled={!editable || !!locked('provider')}
                                onChange={(e) => changeProvider(e.target.value)}
                                aria-describedby={describedBy(
                                    'ai-provider',
                                    lockHelp('provider'),
                                    form.errors.provider,
                                )}
                            >
                                {providers.map((p) => (
                                    <option key={p} value={p}>
                                        {providerLabel(p)}
                                    </option>
                                ))}
                            </select>
                        </Field>
                        {(openai || d.base_url !== '' || locked('base_url')) && (
                            <TextInput
                                form={form}
                                field="base_url"
                                label={t('ai.field.base_url')}
                                help={
                                    lockHelp('base_url') ??
                                    (openai ? t('ai.baseURLHelp') : t('ai.baseURLAnthropicHelp'))
                                }
                                editable={editable && !locked('base_url')}
                                locked={!!locked('base_url')}
                                // i18n-ignore: an example address
                                placeholder={openai ? 'https://api.openai.com/v1' : 'https://api.anthropic.com'}
                                inputMode="url"
                            />
                        )}
                        <KeyField ai={ai} form={form} editable={editable} />
                        {/* Keyed by provider: a listed model belongs to the provider it was listed from. */}
                        <ModelField
                            key={d.provider}
                            ai={ai}
                            form={form}
                            editable={editable}
                            defaultModel={defaultModel}
                        />
                        {openai && (
                            <Choice
                                form={form}
                                field="reasoning"
                                label={t('ai.field.reasoning')}
                                help={lockHelp('reasoning') ?? t('ai.reasoningHelp')}
                                editable={editable && !locked('reasoning')}
                                locked={!!locked('reasoning')}
                                options={[
                                    ['', t('ai.reasoning.default')],
                                    ['low', t('ai.reasoning.low')],
                                    ['medium', t('ai.reasoning.medium')],
                                    ['high', t('ai.reasoning.high')],
                                ]}
                            />
                        )}
                        <Choice
                            form={form}
                            field="speed"
                            label={t('ai.field.speed')}
                            help={lockHelp('speed') ?? speedHelp}
                            editable={editable && !locked('speed')}
                            locked={!!locked('speed')}
                            options={[
                                ['', t('ai.speed.standard')],
                                ['fast', t('ai.speed.fast')],
                            ]}
                            // A model without fast mode cannot be given Fast; a Fast
                            // already chosen stays visible, and the help says why.
                            unavailable={fastHere || d.speed === 'fast' ? [] : ['fast']}
                        />
                    </Section>

                    <Section title={t('ai.limits')} intro={t('ai.limitsIntro')}>
                        <div className="grid gap-5 sm:grid-cols-2">
                            <TextInput
                                form={form}
                                field="monthly_tokens"
                                label={t('ai.field.monthly_tokens')}
                                help={t('ai.monthlyHelp')}
                                editable={editable}
                                inputMode="numeric"
                            />
                            <TextInput
                                form={form}
                                field="daily_requests"
                                label={t('ai.field.daily_requests')}
                                help={t('ai.dailyHelp')}
                                editable={editable}
                                inputMode="numeric"
                            />
                        </div>
                        <p className="text-[13px] text-muted">
                            {t('ai.usageThisMonth', { tokens: formatNumber(usage.tokens), count: usage.requests })}
                        </p>
                    </Section>

                    <Section title={t('ai.who')}>
                        <p className="text-[13px]">
                            {t('ai.whoBody')}{' '}
                            <Link href={paths.roles} className="font-medium text-accent-text hover:underline">
                                {t('ai.openRoles')}
                            </Link>
                        </p>
                    </Section>

                    <Section title={t('ai.sent')} intro={t('ai.sentIntro')}>
                        <SentList edge={edge} />
                        <Terms provider={d.provider} />
                    </Section>

                    {editable && (
                        <div className="flex items-center justify-end gap-3">
                            {ai.updatedAt && (
                                <span className="text-[12px] text-muted">
                                    {t('ai.savedBy', { when: formatDate(ai.updatedAt), name: ai.updatedBy })}
                                </span>
                            )}
                            <Button type="submit" disabled={form.processing || !form.isDirty}>
                                {t('common.save')}
                            </Button>
                        </div>
                    )}
                </form>
            </div>
        </Page>
    );
}

AI.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// Status says in one sentence whether AI is on, and with what.
function Status({ ai }: { ai: AISettings }) {
    let warning = false;
    let text: string;
    if (ai.key.state === 'unreadable') {
        warning = true;
        text = t('ai.status.unreadable');
    } else if (!ai.on) {
        warning = true;
        text = t('ai.status.off');
    } else {
        text = t('ai.status.on', { model: modelLabel(ai.modelInUse), provider: providerLabel(ai.provider) });
    }
    return (
        <div
            role="status"
            className={`flex items-start gap-2.5 rounded-xl p-3.5 text-[13px] ${warning ? 'bg-warning-soft' : 'bg-surface shadow-card'}`}
        >
            {warning ? (
                <TriangleAlert className="mt-px size-4 shrink-0 text-warning" aria-hidden />
            ) : (
                <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
            )}
            <span>{text}</span>
        </div>
    );
}

type AIFormHandle = ReturnType<typeof useForm<AIForm>>;

function TextInput({
    form,
    field,
    label,
    help,
    editable,
    locked = false,
    placeholder,
    inputMode,
}: {
    form: AIFormHandle;
    field: 'base_url' | 'monthly_tokens' | 'daily_requests' | 'model';
    label: string;
    help?: string;
    editable: boolean;
    locked?: boolean;
    placeholder?: string;
    inputMode?: 'url' | 'numeric' | 'text';
}) {
    const id = `ai-${field}`;
    const errors: Record<string, string | undefined> = form.errors;
    const error = errors[field];
    return (
        <Field id={id} label={label} help={help} error={error} hint={<LockMark locked={locked} />}>
            <input
                id={id}
                type="text"
                inputMode={inputMode}
                autoComplete="off"
                spellCheck={false}
                className={inputClass}
                value={form.data[field]}
                placeholder={placeholder}
                disabled={!editable}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy(id, help, error)}
                onChange={(e) => form.setData(field, e.target.value)}
            />
        </Field>
    );
}

// Choice is a select of a few settings, such as the reasoning setting and
// the speed: the first option sends nothing.
function Choice({
    form,
    field,
    label,
    help,
    editable,
    locked,
    options,
    unavailable = [],
}: {
    form: AIFormHandle;
    field: 'reasoning' | 'speed';
    label: string;
    help: string;
    editable: boolean;
    locked: boolean;
    options: [string, string][];
    // Options shown but not choosable.
    unavailable?: string[];
}) {
    const id = `ai-${field}`;
    const errors: Record<string, string | undefined> = form.errors;
    const error = errors[field];
    const value = form.data[field];
    return (
        <Field id={id} label={label} help={help} error={error} hint={<LockMark locked={locked} />}>
            <select
                id={id}
                className={inputClass}
                value={value}
                disabled={!editable}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy(id, help, error)}
                onChange={(e) => form.setData(field, e.target.value)}
            >
                {/* A value set by the environment that is not an option still shows. */}
                {!options.some(([v]) => v === value) && <option value={value}>{value}</option>}
                {options.map(([v, text]) => (
                    <option key={v} value={v} disabled={unavailable.includes(v)}>
                        {text}
                    </option>
                ))}
            </select>
        </Field>
    );
}

// KeyField takes a new key; a saved one stays unless replaced or removed.
function KeyField({ ai, form, editable }: { ai: AISettings; form: AIFormHandle; editable: boolean }) {
    const variable = ai.locked.api_key;
    const stored = (ai.key.state === 'set' || ai.key.state === 'previous_key') && !form.data.remove_key;
    // A saved key goes only to the provider and address it was saved for:
    // a save that changes either removes it, unless it brings a new key.
    const moving =
        stored &&
        form.data.api_key.trim() === '' &&
        (form.data.provider !== ai.provider || form.data.base_url.trim().replace(/\/+$/, '') !== ai.base_url);
    const saved = stored && !moving;
    let help: string | undefined;
    if (variable) {
        help = t('ai.locked', { variable });
    } else if (moving) {
        help = t('ai.key.destinationChanged');
    } else if (saved) {
        help = ai.key.hint
            ? t('ai.key.savedHint', { hint: ai.key.hint, when: formatDate(ai.key.setAt), name: ai.key.setBy })
            : t('ai.key.saved', { when: formatDate(ai.key.setAt), name: ai.key.setBy });
    } else if (ai.key.state === 'unreadable') {
        help = t('ai.key.unreadable');
    } else if (form.data.remove_key) {
        help = t('ai.key.removing');
    } else {
        help = t('ai.key.none');
    }
    const error = form.errors.api_key;
    return (
        <Field
            id="ai-key"
            label={t('ai.field.api_key')}
            help={help}
            error={error}
            hint={<LockMark locked={!!variable} />}
        >
            <div className="flex gap-2">
                <input
                    id="ai-key"
                    type="password"
                    autoComplete="new-password"
                    spellCheck={false}
                    className={inputClass}
                    value={form.data.api_key}
                    placeholder={saved ? t('ai.key.keep') : ''}
                    disabled={!editable || !!variable}
                    aria-invalid={error ? true : undefined}
                    aria-describedby={describedBy('ai-key', help, error)}
                    onChange={(e) => form.setData((prev) => ({ ...prev, api_key: e.target.value, remove_key: false }))}
                />
                {editable && !variable && saved && (
                    <Button
                        tone="ghost"
                        onClick={() => form.setData((prev) => ({ ...prev, api_key: '', remove_key: true }))}
                    >
                        {t('ai.key.remove')}
                    </Button>
                )}
            </div>
        </Field>
    );
}

// ModelField names the model: typed, or picked from the list the
// provider's models endpoint returns for the saved key.
function ModelField({
    ai,
    form,
    editable,
    defaultModel,
}: {
    ai: AISettings;
    form: AIFormHandle;
    editable: boolean;
    defaultModel: string;
}) {
    const paths = usePaths();
    const toast = useToast();
    const [models, setModels] = useState<{ id: string; name: string }[] | null>(null);
    const [loading, setLoading] = useState(false);
    const variable = ai.locked.model;
    const openai = form.data.provider === 'openai';
    const help = variable
        ? t('ai.locked', { variable })
        : openai
          ? t('ai.modelHelpOpenAI')
          : t('ai.modelHelp', { model: modelLabel(defaultModel) });
    // The list needs the saved key, for the provider that key is for.
    const canList = editable && ai.on && form.data.provider === ai.provider && !form.isDirty;

    async function load() {
        setLoading(true);
        try {
            const res = await fetch(paths.aiModels, {
                headers: { Accept: 'application/json' },
                credentials: 'same-origin',
            });
            const data = (await res.json().catch(() => ({}))) as {
                models?: { id: string; name: string }[];
                message?: string;
            };
            if (!res.ok || !data.models) {
                toast(data.message || t('ai.failed'), 'error');
                return;
            }
            setModels(data.models);
            if (data.models.length === 0) {
                toast(t('ai.modelsNone'));
            }
        } catch {
            toast(t('ai.offline'), 'error');
        } finally {
            setLoading(false);
        }
    }

    const error = form.errors.model;
    const listed = models && models.length > 0;
    return (
        <Field
            id="ai-model"
            label={t('ai.field.model')}
            help={help}
            error={error}
            hint={<LockMark locked={!!variable} />}
        >
            <div className="flex gap-2">
                {listed ? (
                    <select
                        id="ai-model"
                        className={inputClass}
                        value={form.data.model}
                        disabled={!editable || !!variable}
                        aria-invalid={error ? true : undefined}
                        aria-describedby={describedBy('ai-model', help, error)}
                        onChange={(e) => form.setData('model', e.target.value)}
                    >
                        {!openai && (
                            <option value="">{t('ai.modelDefault', { model: modelLabel(defaultModel) })}</option>
                        )}
                        {form.data.model !== '' && !models.some((m) => m.id === form.data.model) && (
                            <option value={form.data.model}>{form.data.model}</option>
                        )}
                        {models.map((m) => (
                            <option key={m.id} value={m.id}>
                                {m.name === m.id ? m.id : `${m.name} (${m.id})`}
                            </option>
                        ))}
                    </select>
                ) : (
                    <input
                        id="ai-model"
                        type="text"
                        autoComplete="off"
                        spellCheck={false}
                        className={inputClass}
                        value={form.data.model}
                        placeholder={openai ? '' : defaultModel}
                        disabled={!editable || !!variable}
                        aria-invalid={error ? true : undefined}
                        aria-describedby={describedBy('ai-model', help, error)}
                        onChange={(e) => form.setData('model', e.target.value)}
                    />
                )}
                {canList && !variable && (
                    <Button
                        tone="secondary"
                        onClick={() => void load()}
                        disabled={loading}
                        aria-busy={loading || undefined}
                    >
                        {loading && <LoaderCircle className="size-4 animate-spin" aria-hidden />}
                        {listed ? t('ai.modelsReload') : t('ai.modelsLoad')}
                    </Button>
                )}
            </div>
        </Field>
    );
}
