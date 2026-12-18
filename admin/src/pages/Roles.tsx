import { Head, Link, router, useForm, usePage } from '@inertiajs/react';
import { ChevronLeft, Copy, Eye, Plus, ShieldCheck, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { PermissionMatrix, everyCollection } from '@/components/PermissionMatrix';
import Studio from '@/components/Studio';
import { slugify } from '@/components/FieldInput';
import {
    Badge,
    Button,
    CardHeader,
    ConfirmDialog,
    Dialog,
    EmptyState,
    Field,
    Page,
    buttonClass,
    cardClass,
    describedBy,
    inputClass,
} from '@/components/ui';
import { formatList, t } from '@/lib/i18n';
import { modKey, modShortcut, useHotkey } from '@/lib/keys';
import { useContentLocales } from '@/lib/locales';
import { usePaths } from '@/lib/paths';
import type { Action, Decisions, FieldRules, Permissions, RoleRow, SharedProps, Subject } from '@/types';

interface Props {
    roles: RoleRow[];
    subjects: Subject[];
    selected: { role: RoleRow | null } | null;
    can: Decisions;
    // Whom a full-access administrator may view the admin as (ADR 0043);
    // null for anyone else.
    people: ViewAsPerson[] | null;
}

interface ViewAsPerson {
    id: string;
    name: string;
    role: string;
    active: boolean;
}

const every = everyCollection;

// The limits of the Public role, each with the reason shown in the matrix.
// The server enforces the same rules.
function publicLock(subject: Subject, action: Action): string | null {
    if (subject.name === every) {
        return t('roles.lock.publicEvery');
    }
    if (subject.name === '@mail') {
        return t('server.access.publicMail');
    }
    if (subject.name === '@webhooks') {
        return t('server.access.publicWebhooks');
    }
    if (subject.name === '@calendars') {
        return t('server.access.publicCalendars');
    }
    if (subject.name === '@jobs') {
        return t('server.access.publicJobs');
    }
    if (subject.name === '@ai') {
        return t('server.access.publicAI');
    }
    if (subject.group === 'system') {
        return t('roles.lock.publicSystem');
    }
    if (action === 'preview') {
        return t('roles.lock.publicDrafts');
    }
    if (action !== 'read') {
        return t('roles.lock.publicReadOnly');
    }
    return null;
}

// Roles decide what people and tokens may do. Each role grants actions on
// each collection, on every collection at once, and on users and roles.
export default function Roles({ roles, subjects, selected, can, people }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const locales = useContentLocales();
    const activeName = selected?.role?.name;
    const [viewAs, setViewAs] = useState(false);

    return (
        <Page
            fill
            title={t('roles.title')}
            count={roles.length}
            actions={
                <>
                    {people && people.length > 0 && (
                        <Button tone="secondary" onClick={() => setViewAs(true)}>
                            <Eye className="size-4" aria-hidden />
                            {t('viewAs.menu')}
                        </Button>
                    )}
                    {can.create.allowed && (
                        <Link href={`${paths.roles}/new`} className={buttonClass('primary')}>
                            <Plus className="size-4" aria-hidden />
                            {t('roles.add')}
                        </Link>
                    )}
                </>
            }
        >
            {people && (
                <ViewAsDialog
                    open={viewAs}
                    onClose={() => setViewAs(false)}
                    people={people}
                    roles={roles}
                    role={activeName}
                />
            )}
            <Head title={t('app.pageTitle', { title: t('roles.title'), site: pannier.name })} />
            <div className="flex min-h-0 flex-1 items-start gap-4">
                <section
                    aria-label={t('roles.title')}
                    // Below 1536 pixels a chosen role's permissions need the
                    // width: the list gives way to a choice above the role.
                    className={`${cardClass} max-h-full w-full shrink-0 flex-col md:w-72 ${selected ? 'hidden 2xl:flex' : 'flex'}`}
                >
                    <ul className="scrollbar-thin min-h-0 overflow-y-auto p-1.5">
                        {roles.map((r) => (
                            <li key={r.name}>
                                <Link
                                    href={`${paths.roles}/${r.name}`}
                                    preserveScroll
                                    aria-current={r.name === activeName ? 'page' : undefined}
                                    className={`block rounded-md px-2.5 py-2 transition-colors ${
                                        r.name === activeName ? 'bg-accent-soft' : 'hover:bg-hover'
                                    }`}
                                >
                                    {/* The name keeps its room: the badge and the count
                                        move to a second line before it is cut. */}
                                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                                        <span className="max-w-full min-w-0 truncate text-[13px] font-medium">
                                            {r.label}
                                        </span>
                                        {r.super && <Badge tone="accent">{t('roles.fullAccess')}</Badge>}
                                        {/* Subtle text is too faint on the selected row in the dark theme. */}
                                        <span
                                            className={`ms-auto text-[12px] whitespace-nowrap tabular-nums ${r.name === activeName ? 'text-muted' : 'text-subtle'}`}
                                        >
                                            {r.public ? t('roles.anyone') : t('roles.userCount', { count: r.users })}
                                        </span>
                                    </span>
                                    {r.description && (
                                        <span className="mt-0.5 block truncate text-[12px] text-muted">
                                            {r.description}
                                        </span>
                                    )}
                                    {locales.on && !r.super && r.locales.length > 0 && (
                                        <span
                                            className={`mt-0.5 block truncate text-[12px] ${r.name === activeName ? 'text-muted' : 'text-subtle'}`}
                                        >
                                            {formatList(r.locales.map(locales.label))}
                                        </span>
                                    )}
                                </Link>
                            </li>
                        ))}
                    </ul>
                </section>
                <div
                    className={`max-h-full min-h-0 min-w-0 flex-1 flex-col gap-3 ${selected ? 'flex' : 'hidden md:flex'}`}
                >
                    {selected && (
                        <div className="hidden shrink-0 items-center gap-2 md:flex 2xl:hidden">
                            <label htmlFor="role-choice" className="text-[13px] font-medium">
                                {t('roles.choose')}
                            </label>
                            <select
                                id="role-choice"
                                className={`${inputClass} max-w-72`}
                                value={activeName ?? ''}
                                onChange={(e) => router.visit(`${paths.roles}/${e.target.value}`)}
                            >
                                {!activeName && (
                                    <option value="" disabled>
                                        {t('roles.add')}
                                    </option>
                                )}
                                {roles.map((r) => (
                                    <option key={r.name} value={r.name}>
                                        {r.label}
                                    </option>
                                ))}
                            </select>
                        </div>
                    )}
                    <div className={`${cardClass} flex min-h-0 flex-col`}>
                        {selected ? (
                            <RoleEditor
                                key={selected.role ? `${selected.role.name}:${JSON.stringify(selected.role)}` : 'new'}
                                role={selected.role}
                                subjects={subjects}
                                can={can}
                                publicRole={roles.find((r) => r.public) ?? null}
                            />
                        ) : (
                            <EmptyState icon={ShieldCheck} title={t('roles.chooseTitle')}>
                                {t('roles.chooseBody')}
                            </EmptyState>
                        )}
                    </div>
                </div>
            </div>
        </Page>
    );
}

Roles.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// ViewAsDialog picks whom to view the admin as (ADR 0043): someone with the
// selected role first, then anyone. It opens their access, explained, from
// where "Open as" shows the admin as they see it.
function ViewAsDialog({
    open,
    onClose,
    people,
    roles,
    role,
}: {
    open: boolean;
    onClose: () => void;
    people: ViewAsPerson[];
    roles: RoleRow[];
    role: string | undefined;
}) {
    const paths = usePaths();
    const sorted = [...people].sort(
        (a, b) => Number(b.role === role) - Number(a.role === role) || a.name.localeCompare(b.name),
    );
    const [chosen, setChosen] = useState(sorted[0]?.id ?? '');
    const labelOf = (name: string) => roles.find((r) => r.name === name)?.label ?? name;
    function submit(e: FormEvent) {
        e.preventDefault();
        if (chosen) {
            router.visit(`${paths.root}/view-as/${chosen}`);
        }
    }
    return (
        <Dialog open={open} onClose={onClose} labelledBy="view-as-title">
            <form onSubmit={submit} className="p-5">
                <h2 id="view-as-title" className="text-[15px] font-semibold">
                    {t('viewAs.dialogTitle')}
                </h2>
                <p id="view-as-help" className="mt-1 text-[13px] text-muted">
                    {t('viewAs.dialogBody')}
                </p>
                <div className="mt-4">
                    <Field id="view-as-person" label={t('viewAs.person')}>
                        <select
                            id="view-as-person"
                            className={inputClass}
                            value={chosen}
                            onChange={(e) => setChosen(e.target.value)}
                            aria-describedby="view-as-help"
                        >
                            {sorted.map((p) => (
                                <option key={p.id} value={p.id}>
                                    {p.active
                                        ? t('viewAs.option', { name: p.name, role: labelOf(p.role) })
                                        : t('viewAs.optionDeactivated', { name: p.name, role: labelOf(p.role) })}
                                </option>
                            ))}
                        </select>
                    </Field>
                </div>
                <div className="mt-5 flex justify-end gap-2">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={!chosen}>
                        {t('viewAs.continue')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

function RoleEditor({
    role,
    subjects,
    can,
    publicRole,
}: {
    role: RoleRow | null;
    subjects: Subject[];
    can: Decisions;
    publicRole: RoleRow | null;
}) {
    const paths = usePaths();
    const locales = useContentLocales();
    const isNew = role === null;
    const editable = (isNew ? can.create.allowed : can.update.allowed) && (isNew || role.editable);
    const form = useForm(isNew ? 'post' : 'patch', isNew ? paths.roles : `${paths.roles}/${role.name}`, {
        name: role?.name ?? '',
        label: role?.label ?? '',
        description: role?.description ?? '',
        super: role?.super ?? false,
        permissions: (role?.permissions ?? {}) as Permissions,
        // The content locales the role may edit (ADR 0029); empty is all.
        locales: role?.locales ?? [],
        // Field rules (ADR 0043): collection to field path to state.
        fields: (role?.fields ?? {}) as FieldRules,
        // "Require two-step sign-in" (ADR 0038, note of 2026-12-11): off
        // unless someone turns it on.
        require_second_factor: role?.requireSecondFactor ?? false,
    });
    // A site in one language has no locales to pick: the form leaves them
    // out, so the role keeps what it has.
    form.transform((data) => {
        if (locales.on) {
            return data;
        }
        const { locales: _, ...rest } = data;
        return rest as typeof data;
    });
    const someLocales = form.data.locales.length > 0;
    function setLocales(codes: string[]) {
        // In configured order.
        form.setData(
            'locales',
            locales.locales.map((l) => l.code).filter((c) => codes.includes(c)),
        );
    }
    const [nameTouched, setNameTouched] = useState(false);
    const [confirm, setConfirm] = useState(false);
    // Turning "Require two-step sign-in" on for a role with people asks
    // first, with how many of them it sends to set it up.
    const [confirmRequire, setConfirmRequire] = useState(false);
    const turningOnRequire = !isNew && !role.requireSecondFactor && form.data.require_second_factor;
    const isAdmin = role?.name === 'admin';
    const isPublic = role?.public ?? false;

    function save(e?: FormEvent, confirmed = false) {
        e?.preventDefault();
        if (!editable || form.processing) {
            return;
        }
        if (turningOnRequire && !confirmed) {
            setConfirmRequire(true);
            return;
        }
        form.submit({ preserveScroll: true, onFinish: () => setConfirmRequire(false) });
    }
    useHotkey('s', () => save(), editable);

    let deleteBlocked = '';
    if (isAdmin) {
        deleteBlocked = t('roles.deleteBlocked.admin');
    } else if (isPublic) {
        deleteBlocked = t('roles.deleteBlocked.public');
    } else if ((role?.users ?? 0) > 0) {
        deleteBlocked = t('roles.deleteBlocked.hasUsers');
    }

    return (
        <form onSubmit={save} noValidate className="flex min-h-0 flex-col">
            <CardHeader className="ps-4 sm:ps-5">
                <Link
                    href={paths.roles}
                    className="-ms-1 grid size-8 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg md:hidden"
                    aria-label={t('roles.allRoles')}
                >
                    <ChevronLeft className="size-4" aria-hidden />
                </Link>
                <h2 className="truncate text-[14px] font-semibold">{isNew ? t('roles.add') : role.label}</h2>
                {!isNew && <code className="hidden text-[12px] text-subtle sm:inline">{role.name}</code>}
                <div className="flex-1" />
                {!isNew && can.create.allowed && role.editable && (
                    // A new role with the same permissions, opened to be
                    // renamed and changed. It copies the saved role.
                    <Button
                        tone="ghost"
                        size="sm"
                        disabled={form.isDirty || form.processing}
                        title={form.isDirty ? t('roles.duplicateSaveFirst') : t('roles.duplicate')}
                        onClick={() => router.post(`${paths.roles}/${role.name}/duplicate`)}
                    >
                        {/* On a phone the icon alone, so the role's name keeps the row. */}
                        <Copy className="size-3.5" aria-hidden />
                        <span className="max-sm:sr-only">{t('roles.duplicate')}</span>
                    </Button>
                )}
                {!isNew && can.delete.allowed && role.editable && (
                    <Button
                        tone="ghost"
                        size="sm"
                        disabled={deleteBlocked !== ''}
                        title={deleteBlocked || t('common.delete')}
                        onClick={() => setConfirm(true)}
                    >
                        <Trash2 className="size-3.5" aria-hidden />
                        <span className="max-sm:sr-only">{t('common.delete')}</span>
                    </Button>
                )}
            </CardHeader>
            <div className="scrollbar-thin min-h-0 overflow-y-auto">
                <div className="w-full space-y-8 px-4 pt-3 pb-6 sm:px-5">
                    {!isNew && !role.editable && (
                        <p className="rounded-lg bg-raised p-3 text-[13px] text-muted">{t('roles.readOnlyNotice')}</p>
                    )}
                    <div className="grid gap-5 sm:grid-cols-2">
                        <Field
                            id="label"
                            label={t('roles.label')}
                            help={isPublic ? t('roles.labelHelpPublic') : undefined}
                            error={form.errors.label}
                            required
                        >
                            <input
                                id="label"
                                className={inputClass}
                                value={form.data.label}
                                disabled={!editable || isPublic}
                                placeholder={t('roles.labelPlaceholder')}
                                aria-invalid={form.errors.label ? true : undefined}
                                aria-describedby={describedBy('label', undefined, form.errors.label)}
                                onChange={(e) => {
                                    form.setData((d) => ({
                                        ...d,
                                        label: e.target.value,
                                        name:
                                            isNew && !nameTouched ? slugify(e.target.value).replace(/-/g, '_') : d.name,
                                    }));
                                }}
                            />
                        </Field>
                        <Field
                            id="name"
                            label={t('roles.key')}
                            help={isNew ? t('roles.nameHelp') : undefined}
                            error={form.errors.name}
                            required
                        >
                            <input
                                id="name"
                                className={`${inputClass} font-mono text-[13px]`}
                                value={form.data.name}
                                disabled={!isNew || !editable}
                                placeholder={t('roles.namePlaceholder')}
                                aria-invalid={form.errors.name ? true : undefined}
                                aria-describedby={describedBy('name', isNew ? 'x' : undefined, form.errors.name)}
                                onChange={(e) => {
                                    setNameTouched(true);
                                    form.setData('name', e.target.value);
                                }}
                            />
                        </Field>
                    </div>
                    <Field id="description" label={t('roles.description')} error={form.errors.description}>
                        <input
                            id="description"
                            className={inputClass}
                            value={form.data.description}
                            disabled={!editable}
                            placeholder={t('roles.descriptionPlaceholder')}
                            onChange={(e) => form.setData('description', e.target.value)}
                        />
                    </Field>

                    {!isPublic && (
                        <label
                            className={`flex items-start justify-between gap-4 rounded-lg p-3 ring-1 ring-line ${
                                !editable || isAdmin ? 'opacity-70' : 'cursor-pointer'
                            }`}
                        >
                            <span>
                                <span className="block text-[13px] font-medium">{t('roles.fullAccess')}</span>
                                <span className="block text-[13px] text-muted">
                                    {isAdmin ? t('roles.fullAccessHelpAdmin') : t('roles.fullAccessHelp')}
                                </span>
                                {form.errors.super && (
                                    <span className="mt-1 block text-[13px] text-danger">{form.errors.super}</span>
                                )}
                            </span>
                            <input
                                type="checkbox"
                                role="switch"
                                checked={form.data.super}
                                disabled={!editable || isAdmin}
                                onChange={(e) => form.setData('super', e.target.checked)}
                                className="peer sr-only"
                            />
                            <span
                                aria-hidden="true"
                                className={`relative mt-0.5 inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors peer-focus-visible:outline-2 peer-focus-visible:outline-accent ${
                                    form.data.super ? 'bg-accent' : 'bg-line-field'
                                }`}
                            >
                                <span
                                    className={`inline-block size-4 rounded-full shadow-sm transition-transform ${
                                        form.data.super
                                            ? 'ltr:translate-x-[18px] rtl:-translate-x-[18px] bg-accent-fg'
                                            : 'ltr:translate-x-0.5 rtl:-translate-x-0.5 bg-white'
                                    }`}
                                />
                            </span>
                        </label>
                    )}

                    {!isPublic && (
                        <SwitchRow
                            id="require-second-factor"
                            label={t('roles.requireSecondFactor')}
                            help={t('roles.requireSecondFactorHelp')}
                            checked={form.data.require_second_factor}
                            disabled={!editable}
                            error={form.errors.require_second_factor}
                            onChange={(on) => form.setData('require_second_factor', on)}
                        />
                    )}

                    {locales.on && !isPublic && (
                        <section aria-labelledby="locales-heading" className="space-y-3">
                            <div>
                                <h3 id="locales-heading" className="text-[13px] font-semibold">
                                    {t('roles.locales')}
                                </h3>
                                <p className="text-[13px] text-muted">
                                    {form.data.super
                                        ? t('roles.localesHelpSuper')
                                        : t('roles.localesHelp', { locale: locales.label(locales.defaultCode) })}
                                </p>
                                {form.errors.locales && (
                                    <p className="mt-1 text-[13px] text-danger">{form.errors.locales}</p>
                                )}
                            </div>
                            <div
                                role="radiogroup"
                                aria-labelledby="locales-heading"
                                className={`space-y-2 ${form.data.super ? 'opacity-50' : ''}`}
                            >
                                <label className="flex items-center gap-2 text-[13px]">
                                    <input
                                        type="radio"
                                        name="locales-mode"
                                        className="size-3.5 accent-[var(--accent)]"
                                        checked={!someLocales}
                                        disabled={!editable || form.data.super}
                                        onChange={() => setLocales([])}
                                    />
                                    {t('roles.localesAll')}
                                </label>
                                <label className="flex items-center gap-2 text-[13px]">
                                    <input
                                        type="radio"
                                        name="locales-mode"
                                        className="size-3.5 accent-[var(--accent)]"
                                        checked={someLocales}
                                        disabled={!editable || form.data.super}
                                        onChange={() =>
                                            setLocales(
                                                locales.locales
                                                    .filter((l) => !l.default)
                                                    .map((l) => l.code)
                                                    .slice(0, 1),
                                            )
                                        }
                                    />
                                    {t('roles.localesSome')}
                                </label>
                                {someLocales && (
                                    <div className="flex flex-wrap gap-1.5 ps-5.5">
                                        {locales.locales.map((l) => {
                                            const on = form.data.locales.includes(l.code);
                                            return (
                                                <label
                                                    key={l.code}
                                                    lang={l.code}
                                                    className={`inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-[13px] ring-1 transition-colors ${
                                                        on
                                                            ? 'bg-accent-soft text-accent-text ring-accent/30'
                                                            : 'text-muted ring-line-field hover:bg-hover hover:text-fg'
                                                    }`}
                                                >
                                                    <input
                                                        type="checkbox"
                                                        className="size-3.5 accent-[var(--accent)]"
                                                        checked={on}
                                                        disabled={!editable || form.data.super}
                                                        onChange={(e) =>
                                                            setLocales(
                                                                e.target.checked
                                                                    ? [...form.data.locales, l.code]
                                                                    : form.data.locales.filter((c) => c !== l.code),
                                                            )
                                                        }
                                                    />
                                                    {l.label}
                                                </label>
                                            );
                                        })}
                                    </div>
                                )}
                            </div>
                        </section>
                    )}

                    <section aria-labelledby="permissions-heading" className="space-y-3">
                        <div>
                            <h3 id="permissions-heading" className="text-[13px] font-semibold">
                                {t('roles.permissions')}
                            </h3>
                            <p className="text-[13px] text-muted">
                                {isPublic
                                    ? t('roles.permissionsHelpPublic')
                                    : form.data.super
                                      ? t('roles.permissionsHelpSuper')
                                      : t('roles.permissionsHelp')}
                            </p>
                            {!isPublic && !form.data.super && (
                                <p className="text-[13px] text-muted">{t('roles.own.help')}</p>
                            )}
                            {form.errors.permissions && (
                                <p className="mt-1 text-[13px] text-danger">{form.errors.permissions}</p>
                            )}
                        </div>
                        <PermissionMatrix
                            subjects={subjects}
                            permissions={form.data.permissions}
                            onChange={(next) => form.setData('permissions', next)}
                            disabled={!editable}
                            all={form.data.super}
                            locked={isPublic ? publicLock : undefined}
                            owned={!isPublic}
                            labelledBy="permissions-heading"
                            fields={{
                                rules: form.data.fields,
                                onChange: (next) => form.setData('fields', next),
                                isPublic,
                                // Anyone reads the field on the site: the Public
                                // role reads the collection and does not hide it.
                                publicReads: (collection, path) => {
                                    if (!publicRole?.permissions[collection]?.includes('read')) {
                                        return false;
                                    }
                                    const hidden = publicRole.fields[collection] ?? {};
                                    return hidden[path] !== 'hidden' && hidden[path.split('.')[0] ?? ''] !== 'hidden';
                                },
                            }}
                        />
                        {form.errors.fields && <p className="text-[13px] text-danger">{form.errors.fields}</p>}
                        <p className="text-[12px] text-subtle">{t('roles.ceiling')}</p>
                    </section>
                </div>
            </div>
            {editable && (
                <div className="flex h-14 shrink-0 items-center justify-end gap-3 rounded-b-xl bg-raised px-4 sm:px-5">
                    <p className="flex-1 text-[13px] text-muted">{form.isDirty ? t('common.unsavedChanges') : ''}</p>
                    <Button
                        type="submit"
                        disabled={form.processing || (!isNew && !form.isDirty)}
                        aria-keyshortcuts={modShortcut('S')}
                    >
                        {isNew ? t('roles.addSubmit') : t('common.save')}
                        <span className="ms-1 hidden text-[11px] opacity-70 sm:inline" aria-hidden>
                            {/* i18n-ignore: a key name */}
                            {modKey}S
                        </span>
                    </Button>
                </div>
            )}
            {!isNew && (
                <ConfirmDialog
                    open={confirmRequire}
                    onClose={() => setConfirmRequire(false)}
                    onConfirm={() => save(undefined, true)}
                    title={t('roles.requireTitle', { label: role.label })}
                    confirm={t('roles.requireConfirm')}
                    tone="primary"
                    busy={form.processing}
                >
                    <p>
                        {role.withoutSecondFactor > 0
                            ? t('roles.requireBody', { count: role.withoutSecondFactor })
                            : t('roles.requireBodyNone')}
                    </p>
                    <p className="mt-2">{t('roles.requireTokens')}</p>
                </ConfirmDialog>
            )}
            {!isNew && (
                <ConfirmDialog
                    open={confirm}
                    onClose={() => setConfirm(false)}
                    onConfirm={() =>
                        router.delete(`${paths.roles}/${role.name}`, { onFinish: () => setConfirm(false) })
                    }
                    title={t('roles.deleteTitle', { label: role.label })}
                    confirm={t('common.delete')}
                >
                    {t('roles.deleteBody')}
                </ConfirmDialog>
            )}
        </form>
    );
}

// SwitchRow is a setting of the role that is on or off, as a labelled
// switch with its explanation.
function SwitchRow({
    id,
    label,
    help,
    checked,
    disabled,
    error,
    onChange,
}: {
    id: string;
    label: string;
    help: string;
    checked: boolean;
    disabled: boolean;
    error?: string;
    onChange: (on: boolean) => void;
}) {
    return (
        <label
            htmlFor={id}
            className={`flex items-start justify-between gap-4 rounded-lg p-3 ring-1 ring-line ${
                disabled ? 'opacity-70' : 'cursor-pointer'
            }`}
        >
            <span>
                <span className="block text-[13px] font-medium">{label}</span>
                <span id={`${id}-help`} className="block text-[13px] text-muted">
                    {help}
                </span>
                {error && (
                    <span id={`${id}-error`} className="mt-1 block text-[13px] text-danger">
                        {error}
                    </span>
                )}
            </span>
            <input
                id={id}
                type="checkbox"
                role="switch"
                checked={checked}
                disabled={disabled}
                aria-describedby={error ? `${id}-help ${id}-error` : `${id}-help`}
                onChange={(e) => onChange(e.target.checked)}
                className="peer sr-only"
            />
            <span
                aria-hidden="true"
                className={`relative mt-0.5 inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors peer-focus-visible:outline-2 peer-focus-visible:outline-accent ${
                    checked ? 'bg-accent' : 'bg-line-field'
                }`}
            >
                <span
                    className={`inline-block size-4 rounded-full shadow-sm transition-transform ${
                        checked
                            ? 'ltr:translate-x-[18px] rtl:-translate-x-[18px] bg-accent-fg'
                            : 'ltr:translate-x-0.5 rtl:-translate-x-0.5 bg-white'
                    }`}
                />
            </span>
        </label>
    );
}
