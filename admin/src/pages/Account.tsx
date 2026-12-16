import { Head, router, useForm, usePage } from '@inertiajs/react';
import { Fingerprint, LogOut, Pencil, ShieldCheck, Trash2 } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

import { useConfirm, type Confirm } from '@/components/ConfirmIdentity';
import { LanguageSelect, TranslationNote } from '@/components/LanguagePicker';
import { RecordsChoice, ownedTotal, type RecordsChoiceValue } from '@/components/RecordsChoice';
import Studio from '@/components/Studio';
import { TokenSecret, TokensPanel } from '@/components/Tokens';
import { RecoveryCodes, SetUpApp } from '@/components/TwoStepSetup';
import {
    Avatar,
    Badge,
    Button,
    ConfirmDialog,
    Dialog,
    Field,
    IconButton,
    Page,
    cardClass,
    describedBy,
    focusFirstInvalid,
    inputClass,
} from '@/components/ui';
import { formatDate } from '@/lib/format';
import { t } from '@/lib/i18n';
import { PasskeyError, createPasskey, passkeysSupported, postJSON } from '@/lib/passkeys';
import { usePaths } from '@/lib/paths';
import type {
    AccountPasskeys,
    AccountSecondFactor,
    LanguageOption,
    PasskeyRow,
    RoleOption,
    SharedProps,
    SignInEvent,
    Token,
    TokenFormOptions,
    TOTPSetup,
    UserRow,
} from '@/types';

interface Props {
    user: UserRow;
    tokens: Token[];
    tokenForm: TokenFormOptions;
    roles: RoleOption[];
    // Your own recent sign-ins (ADR 0031), newest first.
    signIns: SignInEvent[];
    // Whether your role may delete users, and so your own account.
    canDelete: boolean;
    // The admin languages offered (ADR 0036), and the one "Automatic"
    // gives now: the browser's, the site's default or English.
    languages: LanguageOption[];
    automaticLanguage: string;
    // Your passkeys (ADR 0038, phase 2a).
    passkeys: AccountPasskeys;
    // Two-step sign-in (ADR 0038, phase 2b).
    secondFactor: AccountSecondFactor;
}

// Account is where you change your own details and password, and create
// API tokens for your programs.
export default function Account({
    user,
    tokens,
    roles,
    signIns,
    canDelete,
    languages,
    automaticLanguage,
    tokenForm,
    passkeys,
    secondFactor,
}: Props) {
    const { pannier, flash, auth } = usePage<SharedProps>().props;
    const confirm = useConfirm({
        confirmedUntil: passkeys.confirmedUntil,
        hasPassword: passkeys.hasPassword,
        hasPasskeys: passkeys.list.length > 0,
    });
    return (
        <Page
            width="narrow"
            title={t('account.title')}
            description={
                <span className="flex items-center gap-2">
                    <Avatar name={user.name} size="sm" />
                    <span>
                        <span className="font-medium text-fg">{user.name}</span>
                        {' · '}
                        {t('account.roleJoined', {
                            role: auth.user?.roleLabel ?? '',
                            date: formatDate(user.createdAt),
                        })}
                    </span>
                </span>
            }
        >
            <Head title={t('app.pageTitle', { title: t('account.title'), site: pannier.name })} />
            <div className="space-y-4">
                <Profile
                    key={`${user.name}:${user.email}`}
                    user={user}
                    hasPassword={passkeys.hasPassword}
                    confirm={confirm}
                />
                {passkeys.available && <Passkeys passkeys={passkeys} confirm={confirm} />}
                <TwoStep factor={secondFactor} codes={flash.recoveryCodes ?? ''} confirm={confirm} />
                {languages.length > 1 && (
                    <Language choice={user.language} languages={languages} automatic={automaticLanguage} />
                )}
                <SignOutOthers />
                <Tokens
                    tokens={tokens}
                    roles={roles}
                    userRole={user.role}
                    plain={flash.token}
                    agent={flash.tokenAudience === 'agent'}
                    options={tokenForm}
                    confirm={confirm}
                />
                <SignIns events={signIns} />
                {canDelete && <DeleteAccount user={user} />}
            </div>
            {confirm.dialog}
        </Page>
    );
}

Account.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// Section is one card of the page, its title and introduction inside it.
function Section({ title, intro, children }: { title: string; intro?: string; children: React.ReactNode }) {
    return (
        <section className={`${cardClass} space-y-4 p-4 sm:p-5`}>
            <div>
                <h2 className="text-[14px] font-semibold">{title}</h2>
                {intro && <p className="mt-0.5 text-[13px] text-muted">{intro}</p>}
            </div>
            {children}
        </section>
    );
}

function Profile({ user, hasPassword, confirm }: { user: UserRow; hasPassword: boolean; confirm: Confirm }) {
    const paths = usePaths();
    const form = useForm('patch', paths.account, {
        name: user.name,
        email: user.email,
        password: '',
        current_password: '',
    });
    const needsCurrent = form.data.password !== '' || form.data.email.trim().toLowerCase() !== user.email;

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({
            preserveScroll: true,
            onError: () => focusFirstInvalid(el),
            onSuccess: () => form.reset('password', 'current_password'),
        });
    }

    return (
        <Section title={t('account.profileTitle')}>
            <form onSubmit={submit} noValidate className="space-y-5">
                <div className="grid gap-5 sm:grid-cols-2">
                    <Field id="name" label={t('common.name')} error={form.errors.name} required>
                        <input
                            id="name"
                            autoComplete="name"
                            className={inputClass}
                            value={form.data.name}
                            aria-invalid={form.errors.name ? true : undefined}
                            aria-describedby={describedBy('name', undefined, form.errors.name)}
                            onChange={(e) => form.setData('name', e.target.value)}
                        />
                    </Field>
                    <Field id="email" label={t('common.email')} error={form.errors.email} required>
                        <input
                            id="email"
                            type="email"
                            autoComplete="username"
                            className={inputClass}
                            value={form.data.email}
                            aria-invalid={form.errors.email ? true : undefined}
                            aria-describedby={describedBy('email', undefined, form.errors.email)}
                            onChange={(e) => form.setData('email', e.target.value)}
                        />
                    </Field>
                </div>
                <Field
                    id="password"
                    label={t('account.newPassword')}
                    help={t('account.newPasswordHelp')}
                    error={form.errors.password}
                >
                    <input
                        id="password"
                        type="password"
                        autoComplete="new-password"
                        className={inputClass}
                        value={form.data.password}
                        aria-invalid={form.errors.password ? true : undefined}
                        aria-describedby={describedBy('password', 'x', form.errors.password)}
                        onChange={(e) => form.setData('password', e.target.value)}
                    />
                </Field>
                <p className="-mt-2 text-[12px] text-muted">{t('account.passwordTokens')}</p>
                {needsCurrent && !hasPassword && (
                    // Without a password (ADR 0038), a passkey proves it is you.
                    <div className="flex flex-wrap items-center gap-3 rounded-lg bg-raised p-3 text-[13px]">
                        <p id="current_password" className="min-w-0 flex-1 text-muted">
                            {confirm.confirmed() ? t('account.confirmedForNow') : t('account.confirmNoPassword')}
                        </p>
                        {!confirm.confirmed() && (
                            <Button tone="secondary" onClick={() => confirm.ask(() => undefined)}>
                                {t('passkeys.confirmButton')}
                            </Button>
                        )}
                        {form.errors.current_password && (
                            <p className="w-full text-danger">{form.errors.current_password}</p>
                        )}
                    </div>
                )}
                {needsCurrent && hasPassword && (
                    <Field
                        id="current_password"
                        label={t('account.currentPassword')}
                        help={t('account.currentPasswordHelp')}
                        error={form.errors.current_password}
                        required
                    >
                        <input
                            id="current_password"
                            type="password"
                            autoComplete="current-password"
                            className={inputClass}
                            value={form.data.current_password}
                            aria-invalid={form.errors.current_password ? true : undefined}
                            aria-describedby={describedBy('current_password', 'x', form.errors.current_password)}
                            onChange={(e) => form.setData('current_password', e.target.value)}
                        />
                    </Field>
                )}
                <div className="flex justify-end">
                    <Button type="submit" disabled={form.processing || !form.isDirty}>
                        {t('common.save')}
                    </Button>
                </div>
            </form>
        </Section>
    );
}

// Language is your interface language: "Automatic" or one of the offered
// languages. Saving loads the page again in full, in the new language. The
// command palette's "Change language" opens it (#language).
function Language({
    choice,
    languages,
    automatic,
}: {
    choice: string;
    languages: LanguageOption[];
    automatic: string;
}) {
    const paths = usePaths();
    const form = useForm('put', `${paths.account}/language`, { language: choice });
    const select = useRef<HTMLDivElement>(null);
    const automaticName = languages.find((l) => l.tag === automatic)?.name ?? '';
    const shown = languages.find((l) => l.tag === (form.data.language || automatic));

    useEffect(() => {
        if (window.location.hash === '#language') {
            select.current?.scrollIntoView({ block: 'center' });
            select.current?.querySelector('select')?.focus();
        }
    }, []);

    function submit(e: FormEvent) {
        e.preventDefault();
        form.submit({ preserveScroll: true });
    }

    return (
        <section id="language" className={`${cardClass} scroll-mt-4 space-y-4 p-4 sm:p-5`}>
            <div>
                <h2 className="text-[14px] font-semibold">{t('account.languageTitle')}</h2>
                <p className="mt-0.5 text-[13px] text-muted">{t('account.languageIntro')}</p>
            </div>
            <form onSubmit={submit} noValidate className="space-y-3">
                <div ref={select} className="flex flex-col gap-3 sm:flex-row sm:items-start">
                    <div className="min-w-0 flex-1 space-y-1.5">
                        <label htmlFor="language-choice" className="sr-only">
                            {t('language.label')}
                        </label>
                        <LanguageSelect
                            id="language-choice"
                            value={form.data.language}
                            languages={languages}
                            automatic={automaticName}
                            describedBy={shown && shown.tag !== 'en' ? 'language-note' : undefined}
                            onChange={(tag) => form.setData('language', tag)}
                        />
                        {form.errors.language && <p className="text-[13px] text-danger">{form.errors.language}</p>}
                    </div>
                    <Button type="submit" className="h-[34px]" disabled={form.processing || !form.isDirty}>
                        {t('common.save')}
                    </Button>
                </div>
                <TranslationNote id="language-note" language={shown} />
            </form>
        </section>
    );
}

// Tokens are your API tokens (ADR 0031): each expires unless you choose
// never, may be narrowed below your role, and may be rotated.
function Tokens({
    tokens,
    roles,
    userRole,
    plain,
    agent,
    options,
    confirm,
}: {
    tokens: Token[];
    roles: RoleOption[];
    userRole: string;
    plain: string;
    // Whether the new token is an agent token.
    agent: boolean;
    options: TokenFormOptions;
    confirm: Confirm;
}) {
    const paths = usePaths();
    return (
        <Section title={t('account.tokensTitle')} intro={t('account.tokensIntro')}>
            {plain && <TokenSecret plain={plain} agent={agent ? options.agents : null} />}
            <TokensPanel
                tokens={tokens}
                roles={roles.filter((r) => r.assignable)}
                ownerRole={userRole}
                base={`${paths.account}/tokens`}
                options={options}
                confirm={confirm}
                canCreate
                canRotate
                canRevoke
                empty={t('users.noTokensSelf')}
                newTitle={t('tokens.newTitle')}
            />
        </Section>
    );
}

// SignOutOthers ends your other sessions and "remember me" cookies, such as
// on a computer you forgot to sign out of (ADR 0038). It asks for nothing:
// it only removes access. This browser stays signed in.
function SignOutOthers() {
    const paths = usePaths();
    const [busy, setBusy] = useState(false);
    return (
        <Section title={t('account.signOutTitle')} intro={t('account.signOutIntro')}>
            <div className="flex flex-wrap items-center gap-3">
                <Button
                    tone="secondary"
                    disabled={busy}
                    onClick={() => {
                        setBusy(true);
                        router.post(
                            `${paths.account}/sign-out-others`,
                            {},
                            { preserveScroll: true, onFinish: () => setBusy(false) },
                        );
                    }}
                >
                    <LogOut className="size-3.5" aria-hidden /> {t('account.signOutButton')}
                </Button>
                <p className="text-[13px] text-muted">{t('account.signOutTokens')}</p>
            </div>
        </Section>
    );
}

// DeleteAccount lets you remove your own account. The server refuses when you
// are the only administrator, and says so in a message.
function DeleteAccount({ user }: { user: UserRow }) {
    const paths = usePaths();
    const [open, setOpen] = useState(false);
    // Where your records go (ADR 0043): asked, never decided silently.
    const owned = user.owned ?? [];
    const owns = ownedTotal(owned) > 0;
    const [records, setRecords] = useState<RecordsChoiceValue>({ records: 'transfer', to: '' });
    const chosen = records.records === 'none' || records.to !== '';
    return (
        <Section title={t('account.deleteTitle')} intro={t('account.deleteIntro')}>
            <div>
                <Button tone="danger" onClick={() => setOpen(true)}>
                    {t('account.deleteButton')}
                </Button>
            </div>
            <ConfirmDialog
                open={open}
                onClose={() => setOpen(false)}
                onConfirm={() =>
                    (!owns || chosen) &&
                    router.delete(paths.account, { data: owns ? records : {}, onFinish: () => setOpen(false) })
                }
                busy={owns && !chosen}
                title={t('users.removeSelfTitle')}
                confirm={t('account.deleteConfirm')}
            >
                <div className="space-y-3">
                    <p>{t('users.removeSelfBody')}</p>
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
        </Section>
    );
}

// SignIns lists your recent sign-ins, so you can spot one that was not you.
function SignIns({ events }: { events: SignInEvent[] }) {
    return (
        <Section title={t('account.signInsTitle')} intro={t('account.signInsIntro')}>
            {events.length === 0 ? (
                <p className="text-[13px] text-muted">{t('account.signInsEmpty')}</p>
            ) : (
                <ul className="-mx-3 divide-y divide-line">
                    {events.map((e) => (
                        <li key={e.id} className="flex items-center gap-3 px-3 py-2.5 text-[13px]">
                            <span className="min-w-0 flex-1">
                                <span className="block font-medium">{signInLabel(e)}</span>
                                <span className="block truncate text-[12px] text-muted" title={e.user_agent}>
                                    {e.ip
                                        ? t('account.signInWhen', { when: formatDate(e.created_at), ip: e.ip })
                                        : t('account.signInWhenNoIP', { when: formatDate(e.created_at) })}
                                </span>
                            </span>
                            {e.outcome !== 'ok' && (
                                <Badge tone="danger">
                                    {e.outcome === 'denied'
                                        ? t('activity.outcome.denied')
                                        : t('activity.outcome.failed')}
                                </Badge>
                            )}
                        </li>
                    ))}
                </ul>
            )}
        </Section>
    );
}

function signInLabel(e: SignInEvent): string {
    switch (e.event) {
        case 'auth.signed_in':
            if (e.data?.second_factor === 'recovery_code') {
                return t('account.signIn.recoveryCode');
            }
            if (e.data?.second_factor === 'totp') {
                return t('account.signIn.totp');
            }
            return e.data?.method === 'passkey' ? t('account.signIn.passkey') : t('account.signIn.signedIn');
        case 'auth.signed_out':
            return t('account.signIn.signedOut');
        case 'auth.signed_out_everywhere':
            return e.data?.except_current === true
                ? t('account.signIn.signedOutOthers')
                : t('account.signIn.signedOutEverywhere');
    }
    switch (e.data?.reason) {
        case 'throttled':
            return t('account.signIn.throttled');
        case 'deactivated':
            return t('account.signIn.deactivated');
        case 'passkey':
            return t('account.signIn.passkeyFailed');
        case 'second_factor':
            return e.data?.throttled === true ? t('account.signIn.codeThrottled') : t('account.signIn.codeFailed');
    }
    return t('account.signIn.failed');
}

// --- Passkeys (ADR 0038, phase 2a) -------------------------------------------

// Passkeys lists your passkeys: add one (after proving who you are), name
// it, remove it, and remove your password once you have two.
function Passkeys({ passkeys, confirm }: { passkeys: AccountPasskeys; confirm: Confirm }) {
    const paths = usePaths();
    const supported = passkeysSupported();
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const [naming, setNaming] = useState<PasskeyRow | null>(null);
    const [removing, setRemoving] = useState<PasskeyRow | null>(null);
    const [removingPassword, setRemovingPassword] = useState(false);
    const enough = passkeys.list.length >= passkeys.minimum;

    function add() {
        confirm.ask(async () => {
            setBusy(true);
            setError('');
            try {
                const credential = await createPasskey(`${paths.account}/passkeys/options`);
                const res = await postJSON<{ passkey: PasskeyRow }>(`${paths.account}/passkeys`, { credential });
                router.reload({ onFinish: () => setNaming(res.passkey) });
            } catch (e) {
                if (e instanceof PasskeyError && e.kind === 'confirm') {
                    confirm.ask(add);
                } else {
                    setError(e instanceof PasskeyError ? e.message : t('passkeys.error'));
                }
            } finally {
                setBusy(false);
            }
        });
    }

    return (
        <Section title={t('passkeys.title')} intro={t('passkeys.intro')}>
            {passkeys.list.length === 0 ? (
                <p className="text-[13px] text-muted">{t('passkeys.empty')}</p>
            ) : (
                <ul className="-mx-3 divide-y divide-line" aria-label={t('passkeys.title')}>
                    {passkeys.list.map((p) => (
                        <li key={p.id} className="flex items-center gap-3 px-3 py-2.5 text-[13px]">
                            <Fingerprint className="size-4 shrink-0 text-muted" aria-hidden />
                            <span className="min-w-0 flex-1">
                                <span className="flex items-center gap-2">
                                    <span className="truncate font-medium">{p.name}</span>
                                    {p.synced && <Badge>{t('passkeys.synced')}</Badge>}
                                </span>
                                <span className="block truncate text-[12px] text-muted">{passkeyWhen(p)}</span>
                            </span>
                            <IconButton
                                icon={Pencil}
                                label={t('passkeys.renameLabel', { name: p.name })}
                                onClick={() => setNaming(p)}
                            />
                            <IconButton
                                icon={Trash2}
                                label={t('passkeys.removeLabel', { name: p.name })}
                                onClick={() => setRemoving(p)}
                            />
                        </li>
                    ))}
                </ul>
            )}
            <div className="flex flex-wrap items-center gap-3">
                <Button
                    tone="secondary"
                    disabled={busy || !supported}
                    aria-describedby={error ? 'passkey-add-error' : undefined}
                    onClick={add}
                >
                    <Fingerprint className="size-3.5" aria-hidden /> {t('passkeys.add')}
                </Button>
                {!supported && <p className="text-[13px] text-muted">{t('passkeys.unsupported')}</p>}
            </div>
            <p id="passkey-add-error" role="alert" className="text-[13px] text-danger empty:hidden">
                {error}
            </p>
            <div className="space-y-2 border-t border-line pt-4">
                <h3 className="text-[13px] font-semibold">{t('passkeys.passwordTitle')}</h3>
                {passkeys.hasPassword ? (
                    <>
                        <p className="text-[13px] text-muted">
                            {t('passkeys.passwordIntro', { count: passkeys.minimum })}
                        </p>
                        <div className="flex flex-wrap items-center gap-3">
                            <Button
                                tone="secondary"
                                disabled={!enough}
                                aria-describedby={enough ? undefined : 'password-needs'}
                                onClick={() => confirm.ask(() => setRemovingPassword(true))}
                            >
                                {t('passkeys.removePassword')}
                            </Button>
                            {!enough && (
                                <p id="password-needs" className="text-[13px] text-muted">
                                    {t('passkeys.passwordNeeds', { count: passkeys.minimum })}
                                </p>
                            )}
                        </div>
                    </>
                ) : (
                    <p className="text-[13px] text-muted">{t('passkeys.noPassword', { count: passkeys.minimum })}</p>
                )}
            </div>
            {naming && <NamePasskey passkey={naming} onClose={() => setNaming(null)} />}
            <ConfirmDialog
                open={removing !== null}
                onClose={() => setRemoving(null)}
                onConfirm={() =>
                    removing &&
                    router.delete(`${paths.account}/passkeys/${removing.id}`, {
                        preserveScroll: true,
                        onFinish: () => setRemoving(null),
                    })
                }
                title={t('passkeys.removeTitle', { name: removing?.name ?? '' })}
                confirm={t('passkeys.removeConfirm')}
            >
                {t('passkeys.removeBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={removingPassword}
                onClose={() => setRemovingPassword(false)}
                onConfirm={() =>
                    router.delete(`${paths.account}/password`, {
                        preserveScroll: true,
                        onFinish: () => setRemovingPassword(false),
                    })
                }
                title={t('passkeys.removePasswordTitle')}
                confirm={t('passkeys.removePasswordConfirm')}
            >
                {t('passkeys.removePasswordBody')}
            </ConfirmDialog>
        </Section>
    );
}

function passkeyWhen(p: PasskeyRow): string {
    const added = formatDate(p.createdAt);
    if (!p.lastUsedAt) {
        return t('passkeys.addedNeverUsed', { added });
    }
    return t('passkeys.addedLastUsed', { added, used: formatDate(p.lastUsedAt) });
}

// NamePasskey names a passkey: right after adding it, with the name Pannier
// suggested, or later from the list.
function NamePasskey({ passkey, onClose }: { passkey: PasskeyRow; onClose: () => void }) {
    const paths = usePaths();
    const form = useForm('patch', `${paths.account}/passkeys/${passkey.id}`, { name: passkey.name });
    function submit(e: FormEvent) {
        e.preventDefault();
        form.submit({ preserveScroll: true, onSuccess: onClose });
    }
    return (
        <Dialog open onClose={onClose} title={t('passkeys.nameTitle')}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <div className="space-y-1">
                        <h2 className="text-[15px] font-semibold">{t('passkeys.nameTitle')}</h2>
                        <p className="text-[13px] text-muted">{t('passkeys.nameIntro')}</p>
                    </div>
                    <Field id="passkey-name" label={t('common.name')} error={form.errors.name} required>
                        <input
                            id="passkey-name"
                            autoFocus
                            autoComplete="off"
                            maxLength={100}
                            className={inputClass}
                            value={form.data.name}
                            aria-invalid={form.errors.name ? true : undefined}
                            aria-describedby={describedBy('passkey-name', undefined, form.errors.name)}
                            onChange={(e) => form.setData('name', e.target.value)}
                        />
                    </Field>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={form.processing}>
                        {t('common.save')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// --- Two-step sign-in (ADR 0038, phase 2b) -------------------------------------

// TwoStep is two-step sign-in: after your password, a code from an
// authenticator app or a password manager. Setting it up, new recovery
// codes and turning it off ask who you are first; the setup is finished
// with a code from the app, so a wrong scan never locks anyone out.
function TwoStep({ factor, codes, confirm }: { factor: AccountSecondFactor; codes: string; confirm: Confirm }) {
    const paths = usePaths();
    const [setup, setSetup] = useState<TOTPSetup | null>(null);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const [turningOff, setTurningOff] = useState(false);
    const base = `${paths.account}/two-factor`;

    function begin() {
        confirm.ask(async () => {
            setBusy(true);
            setError('');
            try {
                setSetup(await postJSON<TOTPSetup>(`${base}/setup`, {}));
            } catch (e) {
                if (e instanceof PasskeyError && e.kind === 'confirm') {
                    confirm.ask(begin);
                } else {
                    setError(e instanceof PasskeyError ? e.message : t('passkeys.error'));
                }
            } finally {
                setBusy(false);
            }
        });
    }

    return (
        <section id="two-factor" className={`${cardClass} scroll-mt-4 space-y-4 p-4 sm:p-5`}>
            <div>
                <h2 className="flex items-center gap-2 text-[14px] font-semibold">
                    {t('twoFactor.accountTitle')}
                    {factor.on && <Badge tone="success">{t('twoFactor.on')}</Badge>}
                </h2>
                <p className="mt-0.5 text-[13px] text-muted">{t('twoFactor.accountIntro', { count: factor.digits })}</p>
            </div>
            {codes && <RecoveryCodes codes={codes.split('\n')} />}
            {factor.on ? (
                <>
                    {factor.state === 'unreadable' && (
                        <p role="status" className="rounded-lg bg-danger-soft p-3 text-[13px] text-danger">
                            {t('twoFactor.accountUnreadable')}
                        </p>
                    )}
                    <p className="flex items-start gap-2 text-[13px]">
                        <ShieldCheck className="mt-0.5 size-4 shrink-0 text-success" aria-hidden />
                        <span>
                            {t('twoFactor.onSince', { date: formatDate(factor.confirmedAt ?? '') })}{' '}
                            <span className={factor.recoveryLeft <= 2 ? 'font-medium text-danger' : 'text-muted'}>
                                {t('twoFactor.recoveryLeft', {
                                    count: factor.recoveryLeft,
                                    total: factor.recoveryTotal,
                                })}
                            </span>
                        </span>
                    </p>
                    <div className="flex flex-wrap gap-2">
                        <Button
                            tone="secondary"
                            onClick={() =>
                                confirm.ask(() => router.post(`${base}/recovery-codes`, {}, { preserveScroll: true }))
                            }
                        >
                            {t('twoFactor.newCodes')}
                        </Button>
                        <Button tone="secondary" onClick={() => confirm.ask(() => setTurningOff(true))}>
                            {t('twoFactor.turnOff')}
                        </Button>
                    </div>
                    <ConfirmDialog
                        open={turningOff}
                        onClose={() => setTurningOff(false)}
                        onConfirm={() =>
                            router.delete(base, { preserveScroll: true, onFinish: () => setTurningOff(false) })
                        }
                        title={t('twoFactor.turnOffTitle')}
                        confirm={t('twoFactor.turnOff')}
                    >
                        {t('twoFactor.turnOffBody')}
                    </ConfirmDialog>
                </>
            ) : setup ? (
                <SetUpApp setup={setup} base={base} digits={factor.digits} onCancel={() => setSetup(null)} />
            ) : (
                <div className="space-y-2">
                    <Button
                        tone="secondary"
                        disabled={busy}
                        aria-describedby={error ? 'two-factor-error' : undefined}
                        onClick={begin}
                    >
                        <ShieldCheck className="size-3.5" aria-hidden /> {t('twoFactor.setUp')}
                    </Button>
                    <p id="two-factor-error" role="alert" className="text-[13px] text-danger empty:hidden">
                        {error}
                    </p>
                </div>
            )}
        </section>
    );
}
