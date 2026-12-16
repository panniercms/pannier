import { Link, useForm, usePage } from '@inertiajs/react';
import { Fingerprint, KeyRound, Smartphone } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { Button, Field, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import { PasskeyError, getPasskey, passkeysSupported, postJSON } from '@/lib/passkeys';
import type { LanguageOption, SharedProps } from '@/types';

// TwoFactor asks for the second step after a correct password (ADR 0038,
// phase 2b): a code from the authenticator app, or a recovery code, or a
// passkey, which is two factors on its own.
//
// WCAG 3.3.8: the field takes paste and a password manager's filling
// (autocomplete="one-time-code"), and nothing submits by itself when six
// digits are in: the person presses Continue.
export default function TwoFactor({
    email,
    languages,
    unreadable,
    passkeys,
    digits,
}: {
    email: string;
    languages: LanguageOption[];
    // The secret cannot be read on this server any more: only a recovery
    // code or a passkey works.
    unreadable: boolean;
    passkeys: boolean;
    digits: number;
}) {
    const { pannier, flash } = usePage<SharedProps>().props;
    const form = useForm('post', `${pannier.path}/two-factor`, { code: '', recovery: unreadable });
    const recovery = form.data.recovery;
    const [passkeyError, setPasskeyError] = useState('');
    const [busy, setBusy] = useState(false);

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ onError: () => focusFirstInvalid(el), onFinish: () => form.reset('code') });
    }

    function switchTo(useRecovery: boolean) {
        form.clearErrors();
        form.setData({ code: '', recovery: useRecovery });
        // The field changes meaning; put the person back in it.
        requestAnimationFrame(() => document.getElementById('code')?.focus());
    }

    async function withPasskey() {
        setBusy(true);
        setPasskeyError('');
        try {
            const credential = await getPasskey(`${pannier.path}/passkeys/options`, { conditional: false });
            const res = await postJSON<{ location: string }>(`${pannier.path}/passkeys/sign-in`, { credential });
            window.location.assign(res.location);
        } catch (e) {
            setPasskeyError(e instanceof PasskeyError ? e.message : t('passkeys.error'));
            setBusy(false);
        }
    }

    return (
        <AuthFrame
            title={t('twoFactor.title')}
            intro={t('twoFactor.signingInAs', { email })}
            footer={<GuestLanguagePicker languages={languages} />}
        >
            {flash.status && (
                <div role="status" className="mb-5 rounded-lg bg-accent-soft p-3 text-[13px] text-accent-text">
                    {flash.status}
                </div>
            )}
            {unreadable && (
                <p className="mb-5 rounded-lg bg-raised p-3 text-[13px] text-muted">{t('twoFactor.unreadable')}</p>
            )}
            <form onSubmit={submit} className="space-y-4" noValidate>
                <Field
                    id="code"
                    label={recovery ? t('twoFactor.recoveryLabel') : t('twoFactor.codeLabel')}
                    help={recovery ? t('twoFactor.recoveryHelp') : t('twoFactor.codeHelp', { count: digits })}
                    error={form.errors.code}
                >
                    <input
                        // A new element for each kind, so a password manager
                        // and the browser see a fresh field.
                        key={recovery ? 'recovery' : 'totp'}
                        id="code"
                        type="text"
                        autoComplete="one-time-code"
                        inputMode={recovery ? 'text' : 'numeric'}
                        autoCapitalize={recovery ? 'characters' : 'off'}
                        spellCheck={false}
                        autoFocus
                        required
                        className={`${inputClass} font-mono tracking-wider`}
                        value={form.data.code}
                        aria-invalid={form.errors.code ? true : undefined}
                        aria-describedby={describedBy('code', 'x', form.errors.code)}
                        onChange={(e) => form.setData('code', e.target.value)}
                    />
                </Field>
                <Button type="submit" className="h-9 w-full" disabled={form.processing}>
                    {t('twoFactor.submit')}
                </Button>
            </form>
            <div className="mt-5 space-y-2 border-t border-line pt-4 text-[13px]">
                {!unreadable && (
                    <Button tone="ghost" className="w-full justify-start" onClick={() => switchTo(!recovery)}>
                        {recovery ? (
                            <>
                                <Smartphone className="size-4" aria-hidden /> {t('twoFactor.useApp')}
                            </>
                        ) : (
                            <>
                                <KeyRound className="size-4" aria-hidden /> {t('twoFactor.useRecovery')}
                            </>
                        )}
                    </Button>
                )}
                {passkeys && passkeysSupported() && (
                    <>
                        <Button
                            tone="ghost"
                            className="w-full justify-start"
                            disabled={busy}
                            aria-describedby={passkeyError ? 'passkey-error' : undefined}
                            onClick={withPasskey}
                        >
                            <Fingerprint className="size-4" aria-hidden /> {t('twoFactor.usePasskey')}
                        </Button>
                        <p id="passkey-error" role="alert" className="text-[13px] text-danger empty:hidden">
                            {passkeyError}
                        </p>
                    </>
                )}
                <p className="pt-1 text-muted">
                    {t('twoFactor.lost')}{' '}
                    <Link href={`${pannier.path}/login`} className="text-accent-text underline underline-offset-2">
                        {t('twoFactor.startAgain')}
                    </Link>
                </p>
            </div>
        </AuthFrame>
    );
}
