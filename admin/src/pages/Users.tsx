import { Head, Link, router, useForm, usePage } from '@inertiajs/react';
import {
    ArrowRightLeft,
    Bot,
    Check,
    ChevronLeft,
    Copy,
    Ellipsis,
    Eye,
    Fingerprint,
    History,
    KeyRound,
    Link2,
    LogOut,
    Mail,
    Plus,
    RotateCcw,
    Send,
    ShieldCheck,
    Trash2,
    UserCheck,
    UserX,
    UsersRound,
} from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { LanguageSelect } from '@/components/LanguagePicker';
import { RecordsChoice, ownedTotal, type RecordsChoiceValue } from '@/components/RecordsChoice';
import Studio from '@/components/Studio';
import { TokenSecret, TokensPanel } from '@/components/Tokens';
import { useToast } from '@/components/Toasts';
import {
    Avatar,
    Badge,
    Button,
    ConfirmDialog,
    buttonClass,
    EmptyState,
    Field,
    CardHeader,
    Menu,
    Page,
    cardClass,
    describedBy,
    focusFirstInvalid,
    inputClass,
} from '@/components/ui';
import { formatDate, timeAgo } from '@/lib/format';
import { formatList, t, type MessageKey } from '@/lib/i18n';
import { modKey, modShortcut, useHotkey } from '@/lib/keys';
import { useContentLocales } from '@/lib/locales';
import { usePaths } from '@/lib/paths';
import type {
    Decisions,
    InviteRow,
    LanguageOption,
    PasskeyRow,
    RoleOption,
    SharedProps,
    Token,
    TokenFormOptions,
    UserRow,
    UserStatusOption,
} from '@/types';

interface Props {
    // The users with the status the filter chooses (ADR 0038), or, for
    // Invited, the pending invites.
    users: UserRow[];
    invites: InviteRow[];
    status: string;
    statuses: UserStatusOption[];
    roles: RoleOption[];
    // A user, the invite form (user null), or a pending invite.
    selected: { user: UserRow | null; tokens: Token[]; service?: boolean } | { invite: InviteRow } | null;
    can: Decisions;
    // The admin languages offered (ADR 0036), for each user's language.
    languages: LanguageOption[];
    // Whether invites and reset links can be emailed, or only shown to copy.
    mail: boolean;
    // What the token form offers, for service accounts (ADR 0031).
    tokenForm: TokenFormOptions;
}

// The names of the Users list's filters.
const statusLabels: Record<string, MessageKey> = {
    active: 'users.status.active',
    invited: 'users.status.invited',
    deactivated: 'users.status.deactivated',
};

const emptyLabels: Record<string, MessageKey> = {
    active: 'users.noneActive',
    invited: 'users.noneInvited',
    deactivated: 'users.noneDeactivated',
};

// Users lists the people who can sign in and the people invited, and edits
// one of them. Administrators invite people rather than type passwords for
// them, and help someone who forgot theirs with a reset link (ADR 0038).
export default function Users({
    users,
    invites,
    status,
    statuses,
    roles,
    selected,
    can,
    languages,
    mail,
    tokenForm,
}: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const invite = selected && 'invite' in selected ? selected.invite : null;
    const editing = selected && 'user' in selected ? selected : null;
    const activeId = invite?.id ?? editing?.user?.id;
    const roleLabel = (name: string) => roles.find((r) => r.name === name)?.label ?? name;

    return (
        <Page
            fill
            title={t('users.title')}
            count={statuses.find((s) => s.name === 'active')?.count ?? users.length}
            actions={
                can.create.allowed && (
                    <>
                        <Link href={`${paths.users}/new?kind=service`} className={buttonClass('secondary')}>
                            <Bot className="size-4" aria-hidden />
                            {t('users.newService')}
                        </Link>
                        <Link href={`${paths.users}/new`} className={buttonClass('primary')}>
                            <Plus className="size-4" aria-hidden />
                            {t('users.invite')}
                        </Link>
                    </>
                )
            }
        >
            <Head title={t('app.pageTitle', { title: t('users.title'), site: pannier.name })} />
            <div className="flex min-h-0 flex-1 items-start gap-4">
                <section
                    aria-label={t('users.title')}
                    className={`${cardClass} max-h-full w-full shrink-0 flex-col md:w-72 ${selected ? 'hidden md:flex' : 'flex'}`}
                >
                    <nav aria-label={t('users.statusFilter')} className="flex shrink-0 gap-1 p-1.5 pb-0">
                        {statuses.map((s) => (
                            <Link
                                key={s.name}
                                href={`${paths.users}?${new URLSearchParams({ status: s.name }).toString()}`}
                                preserveScroll
                                aria-current={s.name === status ? 'page' : undefined}
                                className={`flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-medium transition-colors ${
                                    s.name === status
                                        ? 'bg-accent-soft text-fg'
                                        : 'text-muted hover:bg-hover hover:text-fg'
                                }`}
                            >
                                {statusLabels[s.name] ? t(statusLabels[s.name]) : s.name}
                                {/* Muted on the chosen tab's soft background, where subtle
                                    falls short of 4.5:1 in dark mode (WCAG 1.4.3). */}
                                <span className={`tabular-nums ${s.name === status ? 'text-muted' : 'text-subtle'}`}>
                                    {s.count}
                                </span>
                            </Link>
                        ))}
                    </nav>
                    {(status === 'invited' ? invites.length : users.length) === 0 && (
                        <p className="px-4 py-6 text-[13px] text-muted">
                            {t(emptyLabels[status] ?? 'users.noneActive')}
                        </p>
                    )}
                    {status === 'invited' && (
                        <ul className="scrollbar-thin min-h-0 overflow-y-auto p-1.5">
                            {invites.map((i) => (
                                <li key={i.id}>
                                    <Link
                                        href={`${paths.users}/invites/${i.id}`}
                                        preserveScroll
                                        aria-current={i.id === activeId ? 'page' : undefined}
                                        className={`flex items-center gap-3 rounded-md px-2.5 py-2 transition-colors ${
                                            i.id === activeId ? 'bg-accent-soft' : 'hover:bg-hover'
                                        }`}
                                    >
                                        <Avatar name={i.name || i.email} />
                                        <span className="min-w-0 flex-1">
                                            <span className="block truncate text-[13px] font-medium">{i.email}</span>
                                            <span className="block truncate text-[12px] text-muted">
                                                {t('users.invitedBy', {
                                                    name: i.invitedBy,
                                                    when: timeAgo(i.createdAt),
                                                })}
                                            </span>
                                        </span>
                                        {i.expired ? (
                                            <Badge tone="warning">{t('users.inviteExpired')}</Badge>
                                        ) : (
                                            <Badge>{roleLabel(i.role)}</Badge>
                                        )}
                                    </Link>
                                </li>
                            ))}
                        </ul>
                    )}
                    <ul
                        className={`scrollbar-thin min-h-0 overflow-y-auto p-1.5 ${status === 'invited' ? 'hidden' : ''}`}
                    >
                        {users.map((u) => (
                            <li key={u.id}>
                                <Link
                                    href={`${paths.users}/${u.id}`}
                                    preserveScroll
                                    aria-current={u.id === activeId ? 'page' : undefined}
                                    className={`flex items-center gap-3 rounded-md px-2.5 py-2 transition-colors ${
                                        u.id === activeId ? 'bg-accent-soft' : 'hover:bg-hover'
                                    }`}
                                >
                                    <Avatar name={u.name} />
                                    <span className="min-w-0 flex-1">
                                        <span className="block truncate text-[13px] font-medium">
                                            {u.name}
                                            {u.isSelf && (
                                                <span className="font-normal text-subtle"> {t('users.you')}</span>
                                            )}
                                        </span>
                                        {u.email && (
                                            <span className="block truncate text-[12px] text-muted">{u.email}</span>
                                        )}
                                        {u.deactivatedAt && (
                                            <span className="block truncate text-[12px] text-subtle">
                                                {deactivatedLine(u)}
                                            </span>
                                        )}
                                        {u.missingSecondFactor && (
                                            // Their role requires it (ADR 0038, note of
                                            // 2026-12-11): they are asked at their next visit.
                                            <span className="block truncate text-[12px] text-muted">
                                                {t('users.noSecondFactor')}
                                            </span>
                                        )}
                                    </span>
                                    <span className="flex shrink-0 flex-col items-end gap-1">
                                        <Badge tone={u.role === 'admin' ? 'accent' : 'neutral'}>
                                            {roleLabel(u.role)}
                                        </Badge>
                                        {u.service && <Badge>{t('users.service')}</Badge>}
                                    </span>
                                </Link>
                            </li>
                        ))}
                    </ul>
                </section>
                <div
                    className={`${cardClass} max-h-full min-w-0 flex-1 flex-col ${selected ? 'flex' : 'hidden md:flex'}`}
                >
                    {invite ? (
                        <InviteDetails key={invite.id} invite={invite} roleLabel={roleLabel} mail={mail} />
                    ) : editing && editing.user === null && editing.service ? (
                        <ServiceForm roles={roles} can={can} />
                    ) : editing && editing.user === null ? (
                        <InviteForm roles={roles} languages={languages} can={can} mail={mail} />
                    ) : editing?.user ? (
                        <UserEditor
                            key={`${editing.user.id}:${editing.user.role}:${editing.user.email}`}
                            user={editing.user}
                            tokens={editing.tokens}
                            roles={roles}
                            languages={languages}
                            can={can}
                            mail={mail}
                            tokenForm={tokenForm}
                        />
                    ) : (
                        <EmptyState icon={UsersRound} title={t('users.chooseTitle')}>
                            {t('users.chooseBody')}
                        </EmptyState>
                    )}
                </div>
            </div>
        </Page>
    );
}

Users.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// deactivatedLine says when, and by whom, a user was deactivated.
function deactivatedLine(u: UserRow): string {
    const when = timeAgo(u.deactivatedAt ?? '');
    return u.deactivatedBy
        ? t('users.deactivatedBy', { when, name: u.deactivatedBy })
        : t('users.deactivatedWhen', { when });
}

// Account actions are the user's menu (ADR 0038): what each does needs a
// confirmation that names it.
type AccountAction = 'deactivate' | 'reactivate' | 'signOut' | 'resetLink' | 'emailReset' | 'transfer';

// ShownLink shows a new invite or reset link once, to copy (ADR 0038), as
// Account shows a new API token.
function ShownLink({ link, help }: { link: string; help: string }) {
    const toast = useToast();
    const [copied, setCopied] = useState(false);
    return (
        <div className="space-y-2 rounded-lg bg-success-soft p-4 ring-1 ring-line">
            <p className="text-[13px] font-medium">{t('users.linkOnce')}</p>
            <div className="flex gap-2">
                <code className="min-w-0 flex-1 rounded-md bg-surface px-2.5 py-1.5 font-mono text-[12px] break-all ring-1 ring-line">
                    {link}
                </code>
                <Button
                    tone="secondary"
                    onClick={() =>
                        void navigator.clipboard.writeText(link).then(() => {
                            setCopied(true);
                            toast(t('users.linkCopied'));
                        })
                    }
                >
                    {copied ? <Check className="size-4" aria-hidden /> : <Copy className="size-4" aria-hidden />}
                    {copied ? t('common.copied') : t('common.copy')}
                </Button>
            </div>
            <p className="text-[12px] text-muted">{help}</p>
            <p role="status" className="sr-only">
                {copied ? t('users.linkCopied') : ''}
            </p>
        </div>
    );
}

// RoleChoice is the role radio group of the invite form and the user form.
function RoleChoice({
    roles,
    value,
    disabled,
    error,
    onChange,
}: {
    roles: RoleOption[];
    value: string;
    disabled: boolean;
    error?: string;
    onChange: (role: string) => void;
}) {
    const locales = useContentLocales();
    const chosen = roles.find((r) => r.name === value);
    return (
        <fieldset aria-describedby={error ? 'role-error' : undefined}>
            <legend className="mb-1.5 text-[13px] font-medium">{t('common.role')}</legend>
            <div className="grid gap-2 sm:grid-cols-2">
                {roles.map((r) => (
                    <label
                        key={r.name}
                        title={r.assignable ? undefined : t('users.roleNotAssignable')}
                        className={`flex cursor-pointer gap-2.5 rounded-lg p-3 ring-1 transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent ${
                            value === r.name ? 'bg-accent-soft ring-accent' : 'ring-line hover:bg-hover'
                        } ${!r.assignable || disabled ? 'cursor-not-allowed opacity-50' : ''}`}
                    >
                        <input
                            type="radio"
                            name="role"
                            value={r.name}
                            checked={value === r.name}
                            disabled={!r.assignable || disabled}
                            onChange={() => onChange(r.name)}
                            className="mt-0.5 accent-[var(--accent)]"
                        />
                        <span className="min-w-0">
                            <span className="block text-[13px] font-medium">{r.label}</span>
                            {r.description && <span className="block text-[12px] text-muted">{r.description}</span>}
                        </span>
                    </label>
                ))}
            </div>
            {/* Locales belong to the role, not the person (ADR 0029). */}
            {locales.on && chosen && !chosen.super && (chosen.locales ?? []).length > 0 && (
                <p className="mt-1.5 text-[12px] text-muted">
                    {t('users.roleLocales', { locales: formatList(chosen.locales.map(locales.label)) })}
                </p>
            )}
            {error && (
                <p id="role-error" className="mt-1.5 text-[13px] text-danger">
                    {error}
                </p>
            )}
        </fieldset>
    );
}

// EditorHeader is the top of the right-hand card, with the way back to the
// list on small screens.
function EditorHeader({ title, children }: { title: string; children?: React.ReactNode }) {
    const paths = usePaths();
    return (
        <CardHeader className="ps-4 sm:ps-5">
            <Link
                href={paths.users}
                className="-ms-1 grid size-8 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg md:hidden"
                aria-label={t('users.allUsers')}
            >
                <ChevronLeft className="size-4" aria-hidden />
            </Link>
            <h2 className="truncate text-[14px] font-semibold">{title}</h2>
            <div className="flex-1" />
            {children}
        </CardHeader>
    );
}

// InviteForm invites someone (ADR 0038, section 2): an email address, a
// role the inviter covers, a language and a name they may change.
function InviteForm({
    roles,
    languages,
    can,
    mail,
}: {
    roles: RoleOption[];
    languages: LanguageOption[];
    can: Decisions;
    mail: boolean;
}) {
    const paths = usePaths();
    const editable = can.create.allowed;
    const form = useForm('post', `${paths.users}/invites`, {
        email: '',
        role:
            roles.find((r) => r.name === 'editor' && r.assignable)?.name ?? roles.find((r) => r.assignable)?.name ?? '',
        name: '',
        language: '',
    });

    function submit(e?: FormEvent) {
        e?.preventDefault();
        if (!editable || form.processing) {
            return;
        }
        const el = (e?.currentTarget as HTMLFormElement | undefined) ?? null;
        form.submit({ preserveScroll: true, onError: () => focusFirstInvalid(el) });
    }
    useHotkey('s', () => submit(), editable);

    return (
        <form onSubmit={submit} noValidate className="flex min-h-0 flex-col">
            <EditorHeader title={t('users.invite')} />
            <div className="scrollbar-thin min-h-0 overflow-y-auto">
                <div className="w-full space-y-5 px-4 pt-3 pb-6 sm:px-5">
                    <p className="text-[13px] text-muted">
                        {mail ? t('users.inviteIntro') : t('users.inviteIntroNoMail')}
                    </p>
                    <Field id="email" label={t('common.email')} error={form.errors.email} required>
                        <input
                            id="email"
                            type="email"
                            autoComplete="email"
                            className={inputClass}
                            value={form.data.email}
                            disabled={!editable}
                            aria-invalid={form.errors.email ? true : undefined}
                            aria-describedby={describedBy('email', undefined, form.errors.email)}
                            onChange={(e) => form.setData('email', e.target.value)}
                        />
                    </Field>
                    <RoleChoice
                        roles={roles}
                        value={form.data.role}
                        disabled={!editable}
                        error={form.errors.role}
                        onChange={(role) => form.setData('role', role)}
                    />
                    {languages.length > 1 && (
                        <Field
                            id="language"
                            label={t('language.label')}
                            help={t('users.inviteLanguageHelp')}
                            error={form.errors.language}
                        >
                            <LanguageSelect
                                id="language"
                                value={form.data.language}
                                languages={languages}
                                automatic=""
                                disabled={!editable}
                                describedBy={describedBy('language', 'x', form.errors.language)}
                                onChange={(tag) => form.setData('language', tag)}
                            />
                        </Field>
                    )}
                    <Field
                        id="name"
                        label={t('users.inviteName')}
                        help={t('users.inviteNameHelp')}
                        error={form.errors.name}
                    >
                        <input
                            id="name"
                            autoComplete="off"
                            className={inputClass}
                            value={form.data.name}
                            disabled={!editable}
                            aria-invalid={form.errors.name ? true : undefined}
                            aria-describedby={describedBy('name', 'x', form.errors.name)}
                            onChange={(e) => form.setData('name', e.target.value)}
                        />
                    </Field>
                </div>
            </div>
            {editable && (
                <div className="flex h-14 shrink-0 items-center justify-end gap-3 rounded-b-xl bg-raised px-4 sm:px-5">
                    <Button type="submit" disabled={form.processing} aria-keyshortcuts={modShortcut('S')}>
                        {mail ? <Send className="size-3.5" aria-hidden /> : <Link2 className="size-3.5" aria-hidden />}
                        {mail ? t('users.inviteSubmit') : t('users.inviteSubmitNoMail')}
                    </Button>
                </div>
            )}
        </form>
    );
}

// ServiceForm creates a service account (ADR 0031): a name, a role the
// creator covers and an optional email address. It cannot sign in; its
// tokens are created on its page next.
function ServiceForm({ roles, can }: { roles: RoleOption[]; can: Decisions }) {
    const paths = usePaths();
    const editable = can.create.allowed;
    const form = useForm('post', `${paths.users}/service`, {
        name: '',
        email: '',
        role:
            roles.find((r) => r.name === 'editor' && r.assignable)?.name ?? roles.find((r) => r.assignable)?.name ?? '',
    });

    function submit(e?: FormEvent) {
        e?.preventDefault();
        if (!editable || form.processing) {
            return;
        }
        const el = (e?.currentTarget as HTMLFormElement | undefined) ?? null;
        form.submit({ preserveScroll: true, onError: () => focusFirstInvalid(el) });
    }
    useHotkey('s', () => submit(), editable);

    return (
        <form onSubmit={submit} noValidate className="flex min-h-0 flex-col">
            <EditorHeader title={t('users.newService')} />
            <div className="scrollbar-thin min-h-0 overflow-y-auto">
                <div className="w-full space-y-5 px-4 pt-3 pb-6 sm:px-5">
                    <p className="text-[13px] text-muted">{t('users.serviceIntro')}</p>
                    <Field id="name" label={t('common.name')} error={form.errors.name} required>
                        <input
                            id="name"
                            autoComplete="off"
                            className={inputClass}
                            placeholder={t('account.tokenNamePlaceholder')}
                            value={form.data.name}
                            disabled={!editable}
                            aria-invalid={form.errors.name ? true : undefined}
                            aria-describedby={describedBy('name', undefined, form.errors.name)}
                            onChange={(e) => form.setData('name', e.target.value)}
                        />
                    </Field>
                    <Field
                        id="email"
                        label={t('common.email')}
                        help={t('users.serviceEmailHelp')}
                        error={form.errors.email}
                    >
                        <input
                            id="email"
                            type="email"
                            autoComplete="off"
                            className={inputClass}
                            value={form.data.email}
                            disabled={!editable}
                            aria-invalid={form.errors.email ? true : undefined}
                            aria-describedby={describedBy('email', 'x', form.errors.email)}
                            onChange={(e) => form.setData('email', e.target.value)}
                        />
                    </Field>
                    <RoleChoice
                        roles={roles}
                        value={form.data.role}
                        disabled={!editable}
                        error={form.errors.role}
                        onChange={(role) => form.setData('role', role)}
                    />
                </div>
            </div>
            {editable && (
                <div className="flex h-14 shrink-0 items-center justify-end gap-3 rounded-b-xl bg-raised px-4 sm:px-5">
                    <Button type="submit" disabled={form.processing} aria-keyshortcuts={modShortcut('S')}>
                        <Bot className="size-3.5" aria-hidden /> {t('users.serviceCreate')}
                    </Button>
                </div>
            )}
        </form>
    );
}

type InviteAction = 'resend' | 'link' | 'revoke';

// InviteDetails is a pending invite: who and what it is for, until when its
// link works, and re-send, a new link to copy, or revoke.
function InviteDetails({
    invite,
    roleLabel,
    mail,
}: {
    invite: InviteRow;
    roleLabel: (name: string) => string;
    mail: boolean;
}) {
    const paths = usePaths();
    const { flash } = usePage<SharedProps>().props;
    const [action, setAction] = useState<InviteAction | null>(null);
    const [busy, setBusy] = useState(false);
    const base = `${paths.users}/invites/${invite.id}`;

    function run(which: InviteAction) {
        setBusy(true);
        const done = {
            preserveScroll: true,
            onFinish: () => {
                setBusy(false);
                setAction(null);
            },
        };
        if (which === 'revoke') {
            router.delete(base, done);
        } else {
            router.post(`${base}/${which}`, {}, done);
        }
    }

    return (
        <div className="flex min-h-0 flex-col">
            <EditorHeader title={invite.email}>
                {invite.expired && <Badge tone="warning">{t('users.inviteExpired')}</Badge>}
            </EditorHeader>
            <div className="scrollbar-thin min-h-0 overflow-y-auto">
                <div className="w-full space-y-5 px-4 pt-3 pb-6 sm:px-5">
                    {flash.link && (
                        <ShownLink link={flash.link} help={t('users.inviteLinkHelp', { email: invite.email })} />
                    )}
                    <div className="flex items-start gap-4">
                        <Avatar name={invite.name || invite.email} />
                        <div className="space-y-1 text-[13px]">
                            <p className="font-medium">{t('users.invitedRole', { role: roleLabel(invite.role) })}</p>
                            <p className="text-muted">
                                {t('users.invitedBy', { name: invite.invitedBy, when: timeAgo(invite.createdAt) })}
                            </p>
                            <p className="text-muted">
                                {invite.delivery === 'mail'
                                    ? t('users.inviteEmailed', { when: timeAgo(invite.updatedAt) })
                                    : t('users.inviteShown', { when: timeAgo(invite.updatedAt) })}
                            </p>
                            <p className={invite.expired ? 'text-warning' : 'text-muted'}>
                                {invite.expired
                                    ? t('users.inviteExpiredOn', { date: formatDate(invite.expiresAt) })
                                    : t('users.inviteWorksUntil', { date: formatDate(invite.expiresAt) })}
                            </p>
                        </div>
                    </div>
                    {invite.manageable && (
                        <div className="flex flex-wrap gap-2">
                            {mail && (
                                <Button tone="secondary" onClick={() => setAction('resend')}>
                                    <RotateCcw className="size-3.5" aria-hidden /> {t('users.resend')}
                                </Button>
                            )}
                            <Button tone="secondary" onClick={() => setAction('link')}>
                                <Link2 className="size-3.5" aria-hidden /> {t('users.copyLink')}
                            </Button>
                            <Button tone="ghost" onClick={() => setAction('revoke')}>
                                <Trash2 className="size-3.5" aria-hidden /> {t('users.revokeInvite')}
                            </Button>
                        </div>
                    )}
                </div>
            </div>
            <ConfirmDialog
                open={action === 'resend'}
                onClose={() => setAction(null)}
                onConfirm={() => run('resend')}
                busy={busy}
                tone="primary"
                title={t('users.resendTitle', { email: invite.email })}
                confirm={t('users.resend')}
            >
                {t('users.resendBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'link'}
                onClose={() => setAction(null)}
                onConfirm={() => run('link')}
                busy={busy}
                tone="primary"
                title={t('users.newLinkTitle', { email: invite.email })}
                confirm={t('users.copyLink')}
            >
                {t('users.newLinkBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'revoke'}
                onClose={() => setAction(null)}
                onConfirm={() => run('revoke')}
                busy={busy}
                title={t('users.revokeInviteTitle', { email: invite.email })}
                confirm={t('users.revokeInvite')}
            >
                {t('users.revokeInviteBody')}
            </ConfirmDialog>
        </div>
    );
}

function UserEditor({
    user,
    tokens,
    roles,
    languages,
    can,
    mail,
    tokenForm,
}: {
    user: UserRow;
    tokens: Token[];
    roles: RoleOption[];
    languages: LanguageOption[];
    can: Decisions;
    mail: boolean;
    tokenForm: TokenFormOptions;
}) {
    const paths = usePaths();
    const { pannier, flash } = usePage<SharedProps>().props;
    const activityOf = (actor: string) => `${paths.activity}?${new URLSearchParams({ actor }).toString()}`;
    const editable = can.update.allowed;
    const form = useForm('patch', `${paths.users}/${user.id}`, {
        name: user.name,
        email: user.email,
        role: user.role,
        language: user.language,
    });
    const [confirm, setConfirm] = useState<string | null>(null);
    const [action, setAction] = useState<AccountAction | null>(null);
    // A passkey to remove (ADR 0038): one on a lost device.
    const [removingPasskey, setRemovingPasskey] = useState<PasskeyRow | null>(null);
    // Removing two-step sign-in (ADR 0038, phase 2b): a lost phone and lost
    // recovery codes.
    const [removingFactor, setRemovingFactor] = useState(false);
    const [busy, setBusy] = useState(false);
    // "Tell them by email" in the Deactivate dialog, off by default.
    const [notify, setNotify] = useState(false);
    // Where their records go, in Transfer records… and the delete dialog
    // (ADR 0043): nothing is chosen until someone chooses.
    const owned = user.owned ?? [];
    const owns = ownedTotal(owned) > 0;
    const [records, setRecords] = useState<RecordsChoiceValue>({ records: 'transfer', to: '' });
    const recordsChosen = records.records === 'none' || records.to !== '';
    // Deactivating, reactivating, signing out and reset links need update
    // and a role that covers the user's; nobody does them to themselves here
    // (Account signs out your other devices and changes your password).
    const manageable = can.update.allowed && user.manageable === true && !user.isSelf;
    const deactivated = user.deactivatedAt !== null;

    function transfer() {
        setBusy(true);
        router.post(
            `${paths.users}/${user.id}/transfer-records`,
            { to: records.records === 'none' ? '' : records.to },
            {
                preserveScroll: true,
                onFinish: () => {
                    setBusy(false);
                    setAction(null);
                },
            },
        );
    }

    function act(which: AccountAction) {
        const path = {
            deactivate: 'deactivate',
            reactivate: 'reactivate',
            signOut: 'sign-out',
            resetLink: 'reset-link',
            emailReset: 'reset-link',
            transfer: 'transfer-records',
        }[which];
        const data =
            which === 'deactivate'
                ? { notify: mail && notify }
                : which === 'resetLink'
                  ? { delivery: 'shown' }
                  : which === 'emailReset'
                    ? { delivery: 'mail' }
                    : {};
        setBusy(true);
        router.post(`${paths.users}/${user.id}/${path}`, data, {
            preserveScroll: true,
            onFinish: () => {
                setBusy(false);
                setAction(null);
                setNotify(false);
            },
        });
    }

    function save(e?: FormEvent) {
        e?.preventDefault();
        if (!editable || form.processing) {
            return;
        }
        form.submit({ preserveScroll: true });
    }
    useHotkey('s', () => save(), editable);

    // Transfer records… (ADR 0043): offered while the user owns any, active
    // or deactivated, since deactivating keeps them theirs.
    const transferItem = owns
        ? [{ label: t('users.records.transfer'), icon: ArrowRightLeft, onSelect: () => setAction('transfer') }]
        : [];
    // "View as" (ADR 0043): a full-access administrator sees this user's
    // access, explained, and may open the admin as they see it.
    const viewAsItem =
        pannier.viewAs && !user.isSelf
            ? [{ label: t('viewAs.menu'), icon: Eye, onSelect: () => router.visit(`${paths.root}/view-as/${user.id}`) }]
            : [];
    const menu = deactivated
        ? [{ label: t('users.reactivate'), icon: UserCheck, onSelect: () => setAction('reactivate') }, ...transferItem]
        : user.service
          ? // A service account has no password and no sessions (ADR 0031).
            [{ label: t('users.deactivate'), icon: UserX, danger: true, onSelect: () => setAction('deactivate') }]
          : [
                { label: t('users.resetLink'), icon: Link2, onSelect: () => setAction('resetLink') },
                ...(mail
                    ? [{ label: t('users.emailResetLink'), icon: Mail, onSelect: () => setAction('emailReset') }]
                    : []),
                { label: t('users.signOut'), icon: LogOut, onSelect: () => setAction('signOut') },
                ...transferItem,
                {
                    label: t('users.deactivate'),
                    icon: UserX,
                    danger: true,
                    onSelect: () => setAction('deactivate'),
                },
            ];

    return (
        <form onSubmit={save} noValidate className="flex min-h-0 flex-col">
            <EditorHeader title={user.name}>
                {pannier.tools.activity && (
                    <Link href={activityOf(`user:${user.id}`)} className={buttonClass('ghost', 'sm')}>
                        <History className="size-3.5" aria-hidden /> {t('users.activity')}
                    </Link>
                )}
                {can.delete.allowed && (
                    <Button tone="ghost" size="sm" onClick={() => setConfirm('user')}>
                        <Trash2 className="size-3.5" aria-hidden /> {t('common.remove')}
                    </Button>
                )}
                {(manageable || viewAsItem.length > 0) && (
                    <Menu
                        label={t('users.accountMenu', { name: user.name })}
                        trigger={(props) => (
                            <button
                                type="button"
                                {...props}
                                className="grid size-8 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                                aria-label={t('users.accountMenu', { name: user.name })}
                                title={t('users.accountMenu', { name: user.name })}
                            >
                                <Ellipsis className="size-4" aria-hidden />
                            </button>
                        )}
                        items={
                            manageable
                                ? [...viewAsItem, ...(viewAsItem.length > 0 ? (['separator'] as const) : []), ...menu]
                                : viewAsItem
                        }
                    />
                )}
            </EditorHeader>
            <div className="scrollbar-thin min-h-0 overflow-y-auto">
                <div className="w-full space-y-8 px-4 pt-3 pb-6 sm:px-5">
                    {flash.link && <ShownLink link={flash.link} help={t('users.resetLinkHelp', { name: user.name })} />}
                    {deactivated && (
                        <div role="status" className="flex items-start gap-2.5 rounded-lg bg-raised p-3 text-[13px]">
                            <UserX className="mt-0.5 size-4 shrink-0 text-muted" aria-hidden />
                            <p>
                                <span className="font-medium text-fg">{deactivatedLine(user)}</span>{' '}
                                <span className="text-muted">{t('users.deactivatedBody')}</span>
                            </p>
                        </div>
                    )}
                    <div className="flex items-center gap-4">
                        <Avatar name={user.name} />
                        <p className="text-[13px] text-muted">
                            {t(user.isSelf ? 'users.joinedSelf' : 'users.joined', {
                                date: formatDate(user.createdAt),
                            })}
                        </p>
                    </div>
                    <div className="space-y-5">
                        <Field id="name" label={t('common.name')} error={form.errors.name} required>
                            <input
                                id="name"
                                className={inputClass}
                                value={form.data.name}
                                disabled={!editable}
                                aria-invalid={form.errors.name ? true : undefined}
                                aria-describedby={describedBy('name', undefined, form.errors.name)}
                                onChange={(e) => form.setData('name', e.target.value)}
                            />
                        </Field>
                        <Field
                            id="email"
                            label={t('common.email')}
                            help={user.service ? t('users.serviceEmailHelp') : undefined}
                            error={form.errors.email}
                            required={!user.service}
                        >
                            <input
                                id="email"
                                type="email"
                                className={inputClass}
                                value={form.data.email}
                                disabled={!editable}
                                aria-invalid={form.errors.email ? true : undefined}
                                aria-describedby={describedBy(
                                    'email',
                                    user.service ? 'x' : undefined,
                                    form.errors.email,
                                )}
                                onChange={(e) => form.setData('email', e.target.value)}
                            />
                        </Field>
                        <RoleChoice
                            roles={roles}
                            value={form.data.role}
                            disabled={!editable}
                            error={form.errors.role}
                            onChange={(role) => form.setData('role', role)}
                        />
                        {languages.length > 1 && !user.service && (
                            <Field
                                id="language"
                                label={t('language.label')}
                                help={t('users.languageHelp')}
                                error={form.errors.language}
                            >
                                <LanguageSelect
                                    id="language"
                                    value={form.data.language}
                                    languages={languages}
                                    automatic=""
                                    disabled={!editable}
                                    describedBy={describedBy('language', 'x', form.errors.language)}
                                    onChange={(tag) => form.setData('language', tag)}
                                />
                            </Field>
                        )}
                        {!user.isSelf && (
                            <p className="flex items-start gap-2 text-[12px] text-muted">
                                <KeyRound className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                                {user.service ? t('users.serviceNote') : t('users.passwordNote')}
                            </p>
                        )}
                    </div>

                    <section aria-labelledby="tokens-heading" className="space-y-3">
                        <div>
                            <h3 id="tokens-heading" className="flex items-center gap-2 text-[13px] font-semibold">
                                <KeyRound className="size-4 text-muted" aria-hidden /> {t('users.tokensTitle')}
                            </h3>
                            {!user.isSelf && (
                                <p className="text-[12px] text-muted">
                                    {user.service ? t('users.serviceTokens') : t('users.personTokens')}
                                </p>
                            )}
                        </div>
                        {user.service && flash.token && (
                            <TokenSecret
                                plain={flash.token}
                                agent={flash.tokenAudience === 'agent' ? tokenForm.agents : null}
                            />
                        )}
                        <TokensPanel
                            tokens={tokens}
                            roles={roles}
                            ownerRole={user.role}
                            base={`${paths.users}/${user.id}/tokens`}
                            options={tokenForm}
                            canCreate={user.service && manageable && !deactivated}
                            canRotate={user.service && manageable}
                            canRevoke={can.update.allowed && (user.manageable === true || user.isSelf)}
                            activityOf={pannier.tools.activity ? (token) => activityOf(`token:${token.id}`) : undefined}
                            empty={user.isSelf ? t('users.noTokensSelf') : t('users.noTokens', { name: user.name })}
                            newTitle={t('tokens.newTitleFor', { name: user.name })}
                        />
                    </section>

                    {!user.service && user.passkeys && (
                        <section aria-labelledby="passkeys-heading" className="space-y-3">
                            <div>
                                <h3 id="passkeys-heading" className="flex items-center gap-2 text-[13px] font-semibold">
                                    <Fingerprint className="size-4 text-muted" aria-hidden /> {t('passkeys.title')}
                                    {user.hasPassword === false && <Badge>{t('users.noPassword')}</Badge>}
                                </h3>
                                {!user.isSelf && (
                                    <p className="text-[12px] text-muted">
                                        {user.hasPassword === false
                                            ? t('users.passkeysNoPassword', { name: user.name })
                                            : t('users.passkeysIntro')}
                                    </p>
                                )}
                            </div>
                            {user.passkeys.length === 0 ? (
                                <p className="text-[13px] text-muted">
                                    {user.isSelf ? t('passkeys.empty') : t('users.noPasskeys', { name: user.name })}
                                </p>
                            ) : (
                                <ul className="divide-y divide-line rounded-lg ring-1 ring-line">
                                    {user.passkeys.map((p) => (
                                        <li key={p.id} className="flex items-center gap-3 px-3 py-2 text-[13px]">
                                            <span className="min-w-0 flex-1">
                                                <span className="block truncate font-medium">{p.name}</span>
                                                <span className="block truncate text-[12px] text-muted">
                                                    {p.lastUsedAt
                                                        ? t('passkeys.addedLastUsed', {
                                                              added: formatDate(p.createdAt),
                                                              used: formatDate(p.lastUsedAt),
                                                          })
                                                        : t('passkeys.addedNeverUsed', {
                                                              added: formatDate(p.createdAt),
                                                          })}
                                                </span>
                                            </span>
                                            {manageable && (
                                                <Button
                                                    tone="ghost"
                                                    size="sm"
                                                    aria-label={t('passkeys.removeLabel', { name: p.name })}
                                                    onClick={() => setRemovingPasskey(p)}
                                                >
                                                    <Trash2 className="size-3.5" aria-hidden /> {t('common.remove')}
                                                </Button>
                                            )}
                                        </li>
                                    ))}
                                </ul>
                            )}
                        </section>
                    )}

                    {!user.service && user.secondFactor !== undefined && (
                        <section aria-labelledby="two-factor-heading" className="space-y-3">
                            <div>
                                <h3
                                    id="two-factor-heading"
                                    className="flex items-center gap-2 text-[13px] font-semibold"
                                >
                                    <ShieldCheck className="size-4 text-muted" aria-hidden />{' '}
                                    {t('twoFactor.accountTitle')}
                                    {user.secondFactor && <Badge tone="success">{t('twoFactor.on')}</Badge>}
                                </h3>
                                <p className="text-[12px] text-muted">
                                    {user.secondFactor
                                        ? t('users.twoFactorOn', { name: user.name })
                                        : t('users.twoFactorOff', { name: user.name })}
                                </p>
                            </div>
                            {user.secondFactor && manageable && (
                                <Button tone="secondary" size="sm" onClick={() => setRemovingFactor(true)}>
                                    {t('users.removeTwoFactor')}
                                </Button>
                            )}
                        </section>
                    )}
                </div>
            </div>
            {editable && (
                <div className="flex h-14 shrink-0 items-center justify-end gap-3 rounded-b-xl bg-raised px-4 sm:px-5">
                    <p className="flex-1 text-[13px] text-muted">{form.isDirty ? t('common.unsavedChanges') : ''}</p>
                    <Button
                        type="submit"
                        disabled={form.processing || !form.isDirty}
                        aria-keyshortcuts={modShortcut('S')}
                    >
                        {t('common.save')}
                        <span className="ms-1 hidden text-[11px] opacity-70 sm:inline" aria-hidden>
                            {/* i18n-ignore: a key name */}
                            {modKey}S
                        </span>
                    </Button>
                </div>
            )}

            <ConfirmDialog
                open={confirm === 'user'}
                onClose={() => setConfirm(null)}
                onConfirm={() =>
                    (!owns || recordsChosen) &&
                    router.delete(`${paths.users}/${user.id}`, {
                        data: owns ? records : {},
                        onFinish: () => setConfirm(null),
                    })
                }
                busy={owns && !recordsChosen}
                title={user.isSelf ? t('users.removeSelfTitle') : t('users.removeTitle', { name: user.name })}
                confirm={user.isSelf ? t('account.deleteConfirm') : t('common.remove')}
            >
                <div className="space-y-3">
                    <p>{user.isSelf ? t('users.removeSelfBody') : t('users.removeBody')}</p>
                    {owns && (
                        <RecordsChoice
                            name={user.name}
                            owned={owned}
                            owners={user.owners ?? []}
                            value={records}
                            onChange={setRecords}
                        />
                    )}
                </div>
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'transfer'}
                onClose={() => setAction(null)}
                onConfirm={() => recordsChosen && transfer()}
                busy={busy || !recordsChosen}
                tone="primary"
                title={t('users.records.transferTitle', { name: user.name })}
                confirm={t('users.records.transferConfirm')}
            >
                <div className="space-y-3">
                    <p>{t('users.records.transferBody')}</p>
                    <RecordsChoice
                        name={user.name}
                        owned={owned}
                        owners={user.owners ?? []}
                        value={records}
                        onChange={setRecords}
                    />
                </div>
            </ConfirmDialog>
            <ConfirmDialog
                open={removingPasskey !== null}
                onClose={() => setRemovingPasskey(null)}
                onConfirm={() =>
                    removingPasskey &&
                    router.delete(`${paths.users}/${user.id}/passkeys/${removingPasskey.id}`, {
                        preserveScroll: true,
                        onFinish: () => setRemovingPasskey(null),
                    })
                }
                title={t('users.removePasskeyTitle', { name: removingPasskey?.name ?? '', user: user.name })}
                confirm={t('passkeys.removeConfirm')}
            >
                {t('users.removePasskeyBody', { name: user.name })}
            </ConfirmDialog>
            <ConfirmDialog
                open={removingFactor}
                onClose={() => setRemovingFactor(false)}
                onConfirm={() =>
                    router.post(
                        `${paths.users}/${user.id}/remove-second-factor`,
                        {},
                        { preserveScroll: true, onFinish: () => setRemovingFactor(false) },
                    )
                }
                title={t('users.removeTwoFactorTitle', { name: user.name })}
                confirm={t('users.removeTwoFactor')}
            >
                {t('users.removeTwoFactorBody', { name: user.name })}
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'deactivate'}
                onClose={() => setAction(null)}
                onConfirm={() => act('deactivate')}
                busy={busy}
                title={t('users.deactivateTitle', { name: user.name })}
                confirm={t('users.deactivate')}
            >
                <div className="space-y-3">
                    {(user.schedules ?? 0) > 0 && (
                        <p className="font-medium text-fg">
                            {t('users.deactivateSchedules', { name: user.name, count: user.schedules ?? 0 })}
                        </p>
                    )}
                    <p>{t('users.deactivateBody')}</p>
                    {mail && (
                        <label className="flex items-start gap-2 text-fg">
                            <input
                                type="checkbox"
                                className="mt-0.5 size-4 rounded accent-[var(--accent)]"
                                checked={notify}
                                aria-describedby="deactivate-notify-help"
                                onChange={(e) => setNotify(e.target.checked)}
                            />
                            <span>
                                {t('users.deactivateNotify', { name: user.name })}
                                <span id="deactivate-notify-help" className="block text-[12px] text-muted">
                                    {t('users.deactivateNotifyHelp')}
                                </span>
                            </span>
                        </label>
                    )}
                </div>
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'reactivate'}
                onClose={() => setAction(null)}
                onConfirm={() => act('reactivate')}
                busy={busy}
                tone="primary"
                title={t('users.reactivateTitle', { name: user.name })}
                confirm={t('users.reactivate')}
            >
                {t('users.reactivateBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'signOut'}
                onClose={() => setAction(null)}
                onConfirm={() => act('signOut')}
                busy={busy}
                tone="primary"
                title={t('users.signOutTitle', { name: user.name })}
                confirm={t('users.signOut')}
            >
                {t('users.signOutBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'resetLink'}
                onClose={() => setAction(null)}
                onConfirm={() => act('resetLink')}
                busy={busy}
                tone="primary"
                title={t('users.resetLinkTitle', { name: user.name })}
                confirm={t('users.resetLink')}
            >
                {t('users.resetLinkBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={action === 'emailReset'}
                onClose={() => setAction(null)}
                onConfirm={() => act('emailReset')}
                busy={busy}
                tone="primary"
                title={t('users.emailResetTitle', { name: user.name })}
                confirm={t('users.emailResetLink')}
            >
                {t('users.emailResetBody')}
            </ConfirmDialog>
        </form>
    );
}
