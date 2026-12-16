import { Link, router, usePage } from '@inertiajs/react';
import { Fingerprint, LogOut, ShieldCheck } from 'lucide-react';
import { useState } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { useConfirm } from '@/components/ConfirmIdentity';
import { ToastProvider } from '@/components/Toasts';
import { RecoveryCodes, SetUpApp } from '@/components/TwoStepSetup';
import { Button, buttonClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import { PasskeyError, createPasskey, passkeysSupported, postJSON } from '@/lib/passkeys';
import { usePaths } from '@/lib/paths';
import type { AccountPasskeys, AccountSecondFactor, SharedProps, TOTPSetup } from '@/types';

// SecondFactorRequired is where a role that requires two-step sign-in sends
// its people who have not set it up (ADR 0038, note of 2026-12-11): an
// authenticator app, or a passkey, before anything else in the admin. Only
// setting one up and signing out work until then.
export default function SecondFactorRequired({
    role,
    done,
    passkeys,
    secondFactor,
}: {
    // The person's role, by its label.
    role: string;
    // Whether a second factor is set up now: the recovery codes are shown
    // once, then the admin opens.
    done: boolean;
    passkeys: AccountPasskeys;
    secondFactor: AccountSecondFactor;
}) {
    const { pannier, flash } = usePage<SharedProps>().props;
    const paths = usePaths();
    const confirm = useConfirm({
        confirmedUntil: passkeys.confirmedUntil,
        hasPassword: passkeys.hasPassword,
        hasPasskeys: passkeys.list.length > 0,
    });
    const base = `${paths.account}/two-factor`;
    const [setup, setSetup] = useState<TOTPSetup | null>(null);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const codes = flash.recoveryCodes ?? '';
    const canPasskey = passkeys.available && passkeysSupported();

    function beginApp() {
        confirm.ask(async () => {
            setBusy(true);
            setError('');
            try {
                setSetup(await postJSON<TOTPSetup>(`${base}/setup`, {}));
            } catch (e) {
                if (e instanceof PasskeyError && e.kind === 'confirm') {
                    confirm.ask(beginApp);
                } else {
                    setError(e instanceof PasskeyError ? e.message : t('passkeys.error'));
                }
            } finally {
                setBusy(false);
            }
        });
    }

    function addPasskey() {
        confirm.ask(async () => {
            setBusy(true);
            setError('');
            try {
                const credential = await createPasskey(`${paths.account}/passkeys/options`);
                await postJSON(`${paths.account}/passkeys`, { credential });
                // With a second factor now, the page opens the admin.
                router.reload();
            } catch (e) {
                if (e instanceof PasskeyError && e.kind === 'confirm') {
                    confirm.ask(addPasskey);
                } else {
                    setError(e instanceof PasskeyError ? e.message : t('passkeys.error'));
                }
            } finally {
                setBusy(false);
            }
        });
    }

    const signOut = (
        <div className="mt-4 flex justify-center">
            <Button tone="ghost" size="sm" onClick={() => router.post(`${pannier.path}/logout`)}>
                <LogOut className="size-3.5" aria-hidden /> {t('shell.signOut')}
            </Button>
        </div>
    );

    if (done) {
        return (
            <AuthFrame title={t('twoFactor.requiredDoneTitle')} intro={t('twoFactor.requiredDoneIntro')}>
                <div className="space-y-4">
                    {codes && <RecoveryCodes codes={codes.split('\n')} />}
                    <Link href={paths.home} className={`${buttonClass('primary')} h-9 w-full justify-center`}>
                        {t('twoFactor.requiredContinue')}
                    </Link>
                </div>
            </AuthFrame>
        );
    }

    return (
        <AuthFrame title={t('twoFactor.requiredTitle')} intro={t('twoFactor.requiredIntro', { role })} footer={signOut}>
            <div className="space-y-5">
                <section aria-labelledby="required-app" className="space-y-2">
                    <h2 id="required-app" className="text-[13px] font-semibold">
                        {t('twoFactor.requiredApp')}
                    </h2>
                    <p className="text-[13px] text-muted">
                        {t('twoFactor.accountIntro', { count: secondFactor.digits })}
                    </p>
                    {setup ? (
                        <SetUpApp
                            setup={setup}
                            base={base}
                            digits={secondFactor.digits}
                            onCancel={() => setSetup(null)}
                        />
                    ) : (
                        <Button tone="secondary" disabled={busy} onClick={beginApp}>
                            <ShieldCheck className="size-3.5" aria-hidden /> {t('twoFactor.setUp')}
                        </Button>
                    )}
                </section>
                {canPasskey && !setup && (
                    <section aria-labelledby="required-passkey" className="space-y-2 border-t border-line pt-4">
                        <h2 id="required-passkey" className="text-[13px] font-semibold">
                            {t('twoFactor.requiredPasskey')}
                        </h2>
                        <p className="text-[13px] text-muted">{t('twoFactor.requiredPasskeyHelp')}</p>
                        <Button tone="secondary" disabled={busy} onClick={addPasskey}>
                            <Fingerprint className="size-3.5" aria-hidden /> {t('passkeys.add')}
                        </Button>
                    </section>
                )}
                <p role="alert" className="text-[13px] text-danger empty:hidden">
                    {error}
                </p>
            </div>
            {confirm.dialog}
        </AuthFrame>
    );
}

// Copying the key or the recovery codes says so in a toast.
SecondFactorRequired.layout = (page: React.ReactNode) => <ToastProvider>{page}</ToastProvider>;
