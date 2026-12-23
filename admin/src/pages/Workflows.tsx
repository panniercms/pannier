import { Head, router, usePage } from '@inertiajs/react';
import { ArrowDown, ArrowUp, Plus, Trash2, Workflow as WorkflowIcon } from 'lucide-react';
import { useEffect, useId, useState, type FormEvent } from 'react';

import { CodeKeyActions } from '@/components/CodeKey';
import Studio from '@/components/Studio';
import { formatList, t } from '@/lib/i18n';
import type { Permission, SharedProps, Workflow, WorkflowStage } from '@/types';

import {
    Badge,
    Button,
    cardClass,
    CardHeader,
    ConfirmDialog,
    EmptyState,
    Field,
    IconButton,
    inputClass,
    Page,
} from '@/components/ui';

// Workflows is the tool that sets up review workflows (ADR 0031, phase
// 3b): for each, the collections with drafts it applies to, and its stages
// in order. A stage that may be published asks for approvals from the
// roles it names; the first stage is where documents start and where a
// request for changes sends them.

interface Props {
    workflows: Workflow[];
    collections: { name: string; label: string }[];
    roles: { name: string; label: string; approves: boolean }[];
    can: { update: Permission };
}

interface Draft {
    id: string;
    name: string;
    label: string;
    collections: string[];
    stages: WorkflowStage[];
}

const starter = (): Draft => ({
    id: '',
    name: '',
    label: '',
    collections: [],
    stages: [
        { key: 'draft', label: t('workflows.defaultDraft') },
        { key: 'in_review', label: t('workflows.defaultInReview') },
        { key: 'approved', label: t('workflows.defaultApproved'), publishable: true, approvals: 1, approvers: [] },
    ],
});

// keyOf makes a stage or workflow key from its label: lowercase ASCII,
// digits and underscores.
function keyOf(label: string): string {
    return (
        label
            .normalize('NFKD')
            .toLowerCase()
            .replace(/[^a-z0-9]+/g, '_')
            .replace(/^_+|_+$/g, '')
            .replace(/^[^a-z]+/, '')
            .slice(0, 40) || 'stage'
    );
}

export default function Workflows({ workflows, collections, roles, can }: Props) {
    const { pannier, errors } = usePage<SharedProps>().props;
    const open = typeof window === 'undefined' ? '' : (new URLSearchParams(window.location.search).get('open') ?? '');
    const [draft, setDraft] = useState<Draft | null>(null);
    const [deleting, setDeleting] = useState<Workflow | null>(null);
    const [busy, setBusy] = useState(false);
    const editing = can.update.allowed;

    useEffect(() => {
        const w = workflows.find((x) => x.id === open);
        if (w && editing) {
            setDraft({ ...w, stages: w.stages.map((s) => ({ ...s })) });
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [open]);

    const label = (name: string, list: { name: string; label: string }[]) =>
        list.find((x) => x.name === name)?.label ?? name;
    const taken = (name: string) => workflows.find((w) => w.id !== draft?.id && w.collections.includes(name));

    function save(e: FormEvent) {
        e.preventDefault();
        if (!draft || busy) {
            return;
        }
        // Stages are plain objects; Inertia's payload type wants an index
        // signature they lack.
        const body = {
            name: draft.name,
            label: draft.label,
            collections: draft.collections,
            stages: draft.stages.map((s) => ({ ...s })),
        } as unknown as Record<string, string>;
        const options = {
            preserveScroll: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
        };
        if (draft.id) {
            router.put(`${pannier.path}/workflows/${draft.id}`, body, options);
        } else {
            router.post(`${pannier.path}/workflows`, body, options);
        }
    }

    function remove() {
        if (!deleting) {
            return;
        }
        router.delete(`${pannier.path}/workflows/${deleting.id}`, {
            onStart: () => setBusy(true),
            onFinish: () => {
                setBusy(false);
                setDeleting(null);
                setDraft(null);
            },
        });
    }

    return (
        <Page
            title={t('workflows.title')}
            description={t('workflows.intro')}
            actions={
                editing && (
                    <Button onClick={() => setDraft(starter())}>
                        <Plus className="size-4" aria-hidden />
                        {t('workflows.new')}
                    </Button>
                )
            }
        >
            <Head title={t('app.pageTitle', { title: t('workflows.title'), site: pannier.name })} />
            <div className="space-y-4">
                {workflows.length === 0 && !draft && (
                    <section className={cardClass}>
                        <EmptyState icon={WorkflowIcon} title={t('workflows.none')}>
                            {t('workflows.noneHint')}
                        </EmptyState>
                    </section>
                )}
                {workflows.length > 0 && (
                    <section aria-labelledby="workflows-list" className={cardClass}>
                        <CardHeader>
                            <h2 id="workflows-list" className="text-[13px] font-medium">
                                {t('workflows.list')}
                            </h2>
                        </CardHeader>
                        <ul className="divide-y divide-line/60">
                            {workflows.map((w) => (
                                <li key={w.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
                                    <div className="min-w-0 flex-1 space-y-0.5">
                                        <p className="font-medium">{w.label}</p>
                                        <p className="text-[12px] text-muted">
                                            {w.collections.length > 0
                                                ? t('workflows.appliesTo', {
                                                      collections: formatList(
                                                          w.collections.map((c) => label(c, collections)),
                                                      ),
                                                  })
                                                : t('workflows.appliesToNone')}
                                        </p>
                                        <ol
                                            aria-label={t('workflows.stagesOf', { workflow: w.label })}
                                            className="flex flex-wrap gap-1 pt-1"
                                        >
                                            {w.stages.map((s) => (
                                                <li key={s.key}>
                                                    <Badge tone={s.publishable ? 'success' : 'neutral'}>
                                                        {s.label}
                                                    </Badge>
                                                </li>
                                            ))}
                                        </ol>
                                    </div>
                                    {editing && (
                                        <div className="flex gap-1">
                                            <Button
                                                tone="secondary"
                                                size="sm"
                                                onClick={() =>
                                                    setDraft({ ...w, stages: w.stages.map((s) => ({ ...s })) })
                                                }
                                                aria-label={t('workflows.editNamed', { workflow: w.label })}
                                            >
                                                {t('workflows.edit')}
                                            </Button>
                                            <IconButton
                                                icon={Trash2}
                                                label={t('workflows.deleteNamed', { workflow: w.label })}
                                                onClick={() => setDeleting(w)}
                                            />
                                        </div>
                                    )}
                                </li>
                            ))}
                        </ul>
                    </section>
                )}
                {draft && (
                    <WorkflowForm
                        // A form per workflow: its saved keys start locked.
                        key={draft.id ?? 'new'}
                        draft={draft}
                        onChange={setDraft}
                        onSubmit={save}
                        onCancel={() => setDraft(null)}
                        collections={collections}
                        roles={roles}
                        taken={taken}
                        errors={errors}
                        busy={busy}
                    />
                )}
            </div>
            <ConfirmDialog
                open={deleting !== null}
                onClose={() => setDeleting(null)}
                onConfirm={remove}
                busy={busy}
                title={t('workflows.deleteTitle', { workflow: deleting?.label ?? '' })}
                confirm={t('workflows.delete')}
            >
                {t('workflows.deleteBody')}
            </ConfirmDialog>
        </Page>
    );
}

function WorkflowForm({
    draft,
    onChange,
    onSubmit,
    onCancel,
    collections,
    roles,
    taken,
    errors,
    busy,
}: {
    draft: Draft;
    onChange: (d: Draft) => void;
    onSubmit: (e: FormEvent) => void;
    onCancel: () => void;
    collections: { name: string; label: string }[];
    roles: { name: string; label: string; approves: boolean }[];
    taken: (collection: string) => Workflow | undefined;
    errors: Record<string, string>;
    busy: boolean;
}) {
    const id = useId();
    // The keys the code uses (pannier:workflows, the API, records at a
    // stage): a saved workflow's are read-only until Change… unlocks them.
    const [nameLocked, setNameLocked] = useState(() => !!draft.id);
    const [savedKeys, setSavedKeys] = useState(() => new Set(draft.id ? draft.stages.map((s) => s.key) : []));
    const unlockKey = (key: string) =>
        setSavedKeys((keys) => {
            const next = new Set(keys);
            next.delete(key);
            return next;
        });
    const set = (change: Partial<Draft>) => onChange({ ...draft, ...change });
    const setStage = (i: number, change: Partial<WorkflowStage>) =>
        set({ stages: draft.stages.map((s, j) => (j === i ? { ...s, ...change } : s)) });
    const moveStage = (i: number, by: number) => {
        const stages = [...draft.stages];
        const [s] = stages.splice(i, 1);
        if (s) {
            stages.splice(i + by, 0, s);
        }
        set({ stages });
    };
    const stageError = (s: WorkflowStage) => errors[`stages.${s.key}`];
    return (
        <form onSubmit={onSubmit} noValidate aria-labelledby={`${id}-title`} className={cardClass}>
            <CardHeader>
                <h2 id={`${id}-title`} className="text-[13px] font-medium">
                    {draft.id ? t('workflows.editTitle', { workflow: draft.label }) : t('workflows.newTitle')}
                </h2>
            </CardHeader>
            <div className="space-y-5 p-4">
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field id={`${id}-label`} label={t('workflows.label')} error={errors.label} required>
                        <input
                            id={`${id}-label`}
                            className={inputClass}
                            value={draft.label}
                            maxLength={80}
                            aria-invalid={errors.label ? true : undefined}
                            aria-describedby={errors.label ? `${id}-label-error` : undefined}
                            onChange={(e) =>
                                set({
                                    label: e.target.value,
                                    name: draft.id ? draft.name : keyOf(e.target.value),
                                })
                            }
                        />
                    </Field>
                    <Field
                        id={`${id}-name`}
                        label={t('workflows.name')}
                        help={t('workflows.nameHelp')}
                        error={errors.name}
                        required
                    >
                        <div className="flex gap-2">
                            <input
                                id={`${id}-name`}
                                className={`${inputClass} min-w-0 flex-1 font-mono ${nameLocked ? 'bg-raised text-muted' : ''}`}
                                value={draft.name}
                                maxLength={40}
                                readOnly={nameLocked || undefined}
                                aria-readonly={nameLocked || undefined}
                                aria-invalid={errors.name ? true : undefined}
                                aria-describedby={`${id}-name-help${errors.name ? ` ${id}-name-error` : ''}`}
                                onChange={(e) => set({ name: e.target.value })}
                            />
                            {nameLocked && (
                                <CodeKeyActions
                                    inputId={`${id}-name`}
                                    label={t('workflows.name')}
                                    value={draft.name}
                                    warning={t('workflows.nameHelp')}
                                    onUnlock={() => setNameLocked(false)}
                                />
                            )}
                        </div>
                    </Field>
                </div>
                <fieldset className="space-y-2">
                    <legend className="text-[13px] font-medium">{t('workflows.collections')}</legend>
                    <p className="text-[13px] text-muted">{t('workflows.collectionsHelp')}</p>
                    {collections.length === 0 ? (
                        <p className="text-[13px] text-muted">{t('workflows.noDraftCollections')}</p>
                    ) : (
                        <ul className="flex flex-wrap gap-x-4 gap-y-1.5">
                            {collections.map((c) => {
                                const other = taken(c.name);
                                return (
                                    <li key={c.name}>
                                        <label className="inline-flex items-center gap-2 text-[13px]">
                                            <input
                                                type="checkbox"
                                                checked={draft.collections.includes(c.name)}
                                                disabled={!!other}
                                                onChange={(e) =>
                                                    set({
                                                        collections: e.target.checked
                                                            ? [...draft.collections, c.name]
                                                            : draft.collections.filter((x) => x !== c.name),
                                                    })
                                                }
                                            />
                                            {c.label}
                                            {other && (
                                                <span className="text-[12px] text-subtle">
                                                    {t('workflows.inOther', { workflow: other.label })}
                                                </span>
                                            )}
                                        </label>
                                    </li>
                                );
                            })}
                        </ul>
                    )}
                    {errors.collections && <p className="text-[13px] text-danger">{errors.collections}</p>}
                </fieldset>
                <fieldset className="space-y-2">
                    <legend className="text-[13px] font-medium">{t('workflows.stages')}</legend>
                    <p className="text-[13px] text-muted">{t('workflows.stagesHelp')}</p>
                    {errors.stages && <p className="text-[13px] text-danger">{errors.stages}</p>}
                    <ol className="space-y-2">
                        {draft.stages.map((s, i) => {
                            const sid = `${id}-stage-${i}`;
                            const error = stageError(s);
                            return (
                                <li key={i} className="space-y-2 rounded-lg border border-line p-3">
                                    <div className="flex flex-wrap items-end gap-2">
                                        <div className="min-w-40 flex-1 space-y-1">
                                            <label htmlFor={`${sid}-label`} className="block text-[12px] font-medium">
                                                {t('workflows.stageLabel', { n: i + 1 })}
                                            </label>
                                            <input
                                                id={`${sid}-label`}
                                                className={inputClass}
                                                value={s.label}
                                                maxLength={60}
                                                aria-invalid={error ? true : undefined}
                                                aria-describedby={error ? `${sid}-error` : undefined}
                                                onChange={(e) =>
                                                    setStage(i, {
                                                        label: e.target.value,
                                                        key: draft.id && s.key ? s.key : keyOf(e.target.value),
                                                    })
                                                }
                                            />
                                        </div>
                                        <div className="space-y-1">
                                            <label htmlFor={`${sid}-key`} className="block text-[12px] font-medium">
                                                {t('workflows.stageKey')}
                                            </label>
                                            <div className="flex gap-2">
                                                <input
                                                    id={`${sid}-key`}
                                                    className={`${inputClass} w-40 font-mono ${savedKeys.has(s.key) ? 'bg-raised text-muted' : ''}`}
                                                    value={s.key}
                                                    maxLength={40}
                                                    readOnly={savedKeys.has(s.key) || undefined}
                                                    aria-readonly={savedKeys.has(s.key) || undefined}
                                                    onChange={(e) => setStage(i, { key: e.target.value })}
                                                />
                                                {savedKeys.has(s.key) && (
                                                    <CodeKeyActions
                                                        inputId={`${sid}-key`}
                                                        label={t('workflows.stageKeyOf', { stage: s.label })}
                                                        value={s.key}
                                                        onUnlock={() => unlockKey(s.key)}
                                                    />
                                                )}
                                            </div>
                                        </div>
                                        <div className="flex gap-0.5">
                                            <IconButton
                                                icon={ArrowUp}
                                                label={t('workflows.stageUp', { stage: s.label })}
                                                disabled={i === 0}
                                                onClick={() => moveStage(i, -1)}
                                            />
                                            <IconButton
                                                icon={ArrowDown}
                                                label={t('workflows.stageDown', { stage: s.label })}
                                                disabled={i === draft.stages.length - 1}
                                                onClick={() => moveStage(i, 1)}
                                            />
                                            <IconButton
                                                icon={Trash2}
                                                label={t('workflows.stageRemove', { stage: s.label })}
                                                disabled={draft.stages.length <= 2}
                                                onClick={() => set({ stages: draft.stages.filter((_, j) => j !== i) })}
                                            />
                                        </div>
                                    </div>
                                    <label className="inline-flex items-center gap-2 text-[13px]">
                                        <input
                                            type="checkbox"
                                            checked={!!s.publishable}
                                            disabled={i === 0}
                                            onChange={(e) =>
                                                setStage(
                                                    i,
                                                    e.target.checked
                                                        ? {
                                                              publishable: true,
                                                              approvals: s.approvals || 1,
                                                              approvers: s.approvers ?? [],
                                                          }
                                                        : {
                                                              publishable: false,
                                                              approvals: undefined,
                                                              approvers: undefined,
                                                              self_approval: undefined,
                                                          },
                                                )
                                            }
                                        />
                                        {t('workflows.publishable')}
                                    </label>
                                    {s.publishable && (
                                        <div className="space-y-2 border-s-2 border-line ps-3">
                                            <div className="flex flex-wrap items-center gap-2">
                                                <label htmlFor={`${sid}-approvals`} className="text-[13px]">
                                                    {t('workflows.approvals')}
                                                </label>
                                                <input
                                                    id={`${sid}-approvals`}
                                                    type="number"
                                                    min={1}
                                                    max={20}
                                                    className={`${inputClass} w-20 tabular-nums`}
                                                    value={s.approvals ?? 1}
                                                    onChange={(e) =>
                                                        setStage(i, {
                                                            approvals: Math.max(1, Number(e.target.value) || 1),
                                                        })
                                                    }
                                                />
                                            </div>
                                            <fieldset className="space-y-1">
                                                <legend className="text-[13px]">{t('workflows.approvers')}</legend>
                                                <p className="text-[12px] text-muted">{t('workflows.approversHelp')}</p>
                                                <ul className="flex flex-wrap gap-x-4 gap-y-1">
                                                    {roles.map((r) => (
                                                        <li key={r.name}>
                                                            <label className="inline-flex items-center gap-2 text-[13px]">
                                                                <input
                                                                    type="checkbox"
                                                                    checked={(s.approvers ?? []).includes(r.name)}
                                                                    onChange={(e) =>
                                                                        setStage(i, {
                                                                            approvers: e.target.checked
                                                                                ? [...(s.approvers ?? []), r.name]
                                                                                : (s.approvers ?? []).filter(
                                                                                      (x) => x !== r.name,
                                                                                  ),
                                                                        })
                                                                    }
                                                                />
                                                                {r.label}
                                                                {!r.approves && (
                                                                    <span className="text-[12px] text-warning">
                                                                        {t('workflows.cannotApprove')}
                                                                    </span>
                                                                )}
                                                            </label>
                                                        </li>
                                                    ))}
                                                </ul>
                                            </fieldset>
                                            <label className="inline-flex items-center gap-2 text-[13px]">
                                                <input
                                                    type="checkbox"
                                                    checked={!!s.self_approval}
                                                    onChange={(e) =>
                                                        setStage(i, { self_approval: e.target.checked || undefined })
                                                    }
                                                />
                                                {t('workflows.selfApproval')}
                                            </label>
                                        </div>
                                    )}
                                    {error && (
                                        <p id={`${sid}-error`} className="text-[13px] text-danger">
                                            {error}
                                        </p>
                                    )}
                                </li>
                            );
                        })}
                    </ol>
                    <Button
                        tone="secondary"
                        size="sm"
                        disabled={draft.stages.length >= 20}
                        onClick={() =>
                            set({
                                stages: [
                                    ...draft.stages.slice(0, -1),
                                    { key: '', label: '' },
                                    ...draft.stages.slice(-1),
                                ],
                            })
                        }
                    >
                        <Plus className="size-3.5" aria-hidden />
                        {t('workflows.addStage')}
                    </Button>
                </fieldset>
            </div>
            <div className="flex justify-end gap-2 border-t border-line px-4 py-3">
                <Button tone="secondary" onClick={onCancel}>
                    {t('common.cancel')}
                </Button>
                <Button type="submit" disabled={busy}>
                    {draft.id ? t('workflows.save') : t('workflows.create')}
                </Button>
            </div>
        </form>
    );
}

Workflows.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;
