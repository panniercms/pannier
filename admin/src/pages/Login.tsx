import { Link, useForm, usePage } from '@inertiajs/react';
import { Fingerprint, KeyRound } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { Button, Field, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import { PasskeyError, conditionalAvailable, getPasskey, passkeysSupported, postJSON } from '@/lib/passkeys';
import type { LanguageOption, SharedProps } from '@/types';

export default function Login({
    needsSetup,
    languages,
    forgot,
    passkeys,
    site,
}: {
    needsSetup: boolean;
    // The site's name, which the heading names, as the invitation does.
    site: string;
    languages: LanguageOption[];
    // Mail is set up, so "Forgot password?" can email a reset link (ADR
    // 0038); without it, people ask an administrator.
    forgot: boolean;
    // Passkeys can be used on this site (ADR 0038, phase 2a).
    passkeys: boolean;
}) {
    const { pannier, flash } = usePage<SharedProps>().props;
    const form = useForm('post', `${pannier.path}/login`, { email: '', password: '', remember: false });
    const passkey = usePasskeySignIn(passkeys, pannier.path, form.data.remember);
    // A refused sign-in is the form's error, not a field's: a wrong
    // password does not mean the email is wrong.
    const refused = (form.errors as Record<string, string | undefined>).signIn;

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ onError: () => focusFirstInvalid(el), onFinish: () => form.reset('password') });
    }

    return (
        <AuthFrame
            title={t('login.title', { name: site || pannier.name })}
            footer={<GuestLanguagePicker languages={languages} />}
        >
            {flash.status && (
                <div role="status" className="mb-5 rounded-lg bg-accent-soft p-3 text-[13px] text-accent-text">
                    {flash.status}
                </div>
            )}
            {needsSetup && (
                <div
                    role="status"
                    className="mb-5 flex gap-2.5 rounded-lg bg-accent-soft p-3 text-[13px] text-accent-text"
                >
                    <KeyRound className="mt-0.5 size-4 shrink-0" aria-hidden />
                    <p>{t('login.needsSetup')}</p>
                </div>
            )}
            <form onSubmit={submit} className="space-y-4" noValidate>
                {refused && (
                    <p role="alert" className="rounded-lg bg-danger-soft p-3 text-[13px] text-danger">
                        {refused}
                    </p>
                )}
                <Field id="email" label={t('common.email')} error={form.errors.email}>
                    <input
                        id="email"
                        type="email"
                        // "webauthn" lets the browser offer passkeys in this
                        // field's autofill (conditional mediation).
                        autoComplete={passkey.offered ? 'username webauthn' : 'username'}
                        autoFocus
                        required
                        className={inputClass}
                        value={form.data.email}
                        aria-invalid={form.errors.email ? true : undefined}
                        aria-describedby={describedBy('email', undefined, form.errors.email)}
                        onChange={(e) => form.setData('email', e.target.value)}
                    />
                </Field>
                <Field id="password" label={t('common.password')} error={form.errors.password}>
                    <input
                        id="password"
                        type="password"
                        autoComplete="current-password"
                        required
                        className={inputClass}
                        value={form.data.password}
                        aria-invalid={form.errors.password ? true : undefined}
                        aria-describedby={describedBy('password', undefined, form.errors.password)}
                        onChange={(e) => form.setData('password', e.target.value)}
                    />
                </Field>
                {!needsSetup && (
                    <p className="-mt-2 text-[13px] text-muted">
                        {forgot ? (
                            <Link
                                href={`${pannier.path}/forgot-password`}
                                className="text-accent-text underline-offset-2 hover:underline"
                            >
                                {t('login.forgot')}
                            </Link>
                        ) : (
                            t('login.askAdmin')
                        )}
                    </p>
                )}
                <label className="flex items-center gap-2 text-[13px] text-muted">
                    <input
                        type="checkbox"
                        className="size-4 rounded accent-[var(--accent)]"
                        checked={form.data.remember}
                        onChange={(e) => form.setData('remember', e.target.checked)}
                    />
                    {t('login.remember')}
                </label>
                <Button type="submit" className="h-9 w-full" disabled={form.processing}>
                    {t('login.submit')}
                </Button>
            </form>
            {passkey.offered && (
                <div className="mt-5 space-y-3">
                    <div className="flex items-center gap-3 text-[12px] text-muted" aria-hidden="true">
                        <span className="h-px flex-1 bg-line" />
                        {t('login.or')}
                        <span className="h-px flex-1 bg-line" />
                    </div>
                    <Button
                        tone="secondary"
                        className="h-9 w-full"
                        disabled={passkey.busy}
                        aria-describedby={passkey.error ? 'passkey-error' : undefined}
                        onClick={passkey.signIn}
                    >
                        <Fingerprint className="size-4" aria-hidden /> {t('login.passkey')}
                    </Button>
                    <p id="passkey-error" role="alert" className="min-h-[1lh] text-[13px] text-danger empty:min-h-0">
                        {passkey.error}
                    </p>
                </div>
            )}
        </AuthFrame>
    );
}

// usePasskeySignIn signs in with a passkey: from the email field's autofill,
// started when the page opens where the browser offers it, and from the
// button, which stops the autofill request and opens the browser's dialog.
// Both send the browser's answer to the server, which signs the person in
// and says where to go.
function usePasskeySignIn(available: boolean, path: string, remember: boolean) {
    const offered = available && passkeysSupported();
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const autofill = useRef<AbortController | null>(null);
    const rememberRef = useRef(remember);
    rememberRef.current = remember;

    async function finish(credential: Record<string, unknown>) {
        const res = await postJSON<{ location: string }>(`${path}/passkeys/sign-in`, {
            credential,
            remember: rememberRef.current,
        });
        // A full load: the language may change on signing in.
        window.location.assign(res.location);
    }

    useEffect(() => {
        if (!offered) {
            return;
        }
        let stopped = false;
        void (async () => {
            if (!(await conditionalAvailable()) || stopped) {
                return;
            }
            const controller = new AbortController();
            autofill.current = controller;
            try {
                const credential = await getPasskey(
                    `${path}/passkeys/options`,
                    { conditional: true },
                    controller.signal,
                    'conditional',
                );
                setBusy(true);
                await finish(credential);
            } catch (e) {
                // A cancelled autofill request is the button taking over, or
                // the page closing: nothing to say.
                if (e instanceof PasskeyError && e.kind !== 'cancelled' && !stopped) {
                    setError(e.message);
                    setBusy(false);
                }
            }
        })();
        return () => {
            stopped = true;
            autofill.current?.abort();
        };
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [offered, path]);

    async function signIn() {
        autofill.current?.abort();
        autofill.current = null;
        setError('');
        setBusy(true);
        try {
            await finish(await getPasskey(`${path}/passkeys/options`, { conditional: false }));
        } catch (e) {
            setError(e instanceof PasskeyError ? e.message : t('passkeys.error'));
            setBusy(false);
        }
    }

    return { offered, busy, error, signIn };
}
