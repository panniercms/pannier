import { Fingerprint } from 'lucide-react';
import { useEffect, useState, type FormEvent, type ReactNode } from 'react';

import { Button, Dialog, Field, describedBy, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import { PasskeyError, getPasskey, passkeysSupported, postJSON } from '@/lib/passkeys';
import { usePaths } from '@/lib/paths';
import type { ConfirmIdentityState } from '@/types';

// "Confirm it's you" (ADR 0038): the dialog that asks for your password or a
// passkey, shared by Account and the API token panels.

// Confirm asks the signed-in person to prove who they are (their password or
// a passkey) before a change to how they sign in, or before creating or
// rotating an API token, unless they did in the last 5 minutes. ask runs
// then once they have; again asks even so, when the server answered that
// the confirmation had run out.
export interface Confirm {
    confirmed: () => boolean;
    ask: (then: () => void) => void;
    again: (then: () => void) => void;
    dialog: ReactNode;
}

export function useConfirm(identity: ConfirmIdentityState): Confirm {
    const [until, setUntil] = useState<number>(identity.confirmedUntil ? Date.parse(identity.confirmedUntil) : 0);
    const [pending, setPending] = useState<(() => void) | null>(null);
    useEffect(() => {
        setUntil(identity.confirmedUntil ? Date.parse(identity.confirmedUntil) : 0);
    }, [identity.confirmedUntil]);
    // A few seconds of margin, so a request does not arrive just after.
    const confirmed = () => until - 5000 > Date.now();
    const ask = (then: () => void) => {
        if (confirmed()) {
            then();
        } else {
            setPending(() => then);
        }
    };
    const again = (then: () => void) => {
        setUntil(0);
        setPending(() => then);
    };
    const dialog = (
        <ConfirmIdentity
            open={pending !== null}
            hasPassword={identity.hasPassword}
            hasPasskeys={identity.hasPasskeys && passkeysSupported()}
            onClose={() => setPending(null)}
            onConfirmed={(at) => {
                setUntil(at);
                const then = pending;
                setPending(null);
                then?.();
            }}
        />
    );
    return { confirmed, ask, again, dialog };
}

function ConfirmIdentity({
    open,
    hasPassword,
    hasPasskeys,
    onClose,
    onConfirmed,
}: {
    open: boolean;
    hasPassword: boolean;
    hasPasskeys: boolean;
    onClose: () => void;
    onConfirmed: (until: number) => void;
}) {
    const paths = usePaths();
    const [password, setPassword] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    useEffect(() => {
        if (!open) {
            setPassword('');
            setError('');
            setBusy(false);
        }
    }, [open]);

    async function send(body: Record<string, unknown>) {
        const res = await postJSON<{ confirmedUntil: string }>(`${paths.account}/confirm`, body);
        onConfirmed(Date.parse(res.confirmedUntil));
    }

    async function withPassword(e: FormEvent) {
        e.preventDefault();
        setBusy(true);
        setError('');
        try {
            await send({ password });
        } catch (err) {
            setError(err instanceof PasskeyError ? err.message : t('passkeys.error'));
            setBusy(false);
        }
    }

    async function withPasskey() {
        setBusy(true);
        setError('');
        try {
            await send({ credential: await getPasskey(`${paths.account}/confirm/options`, {}) });
        } catch (err) {
            setError(err instanceof PasskeyError ? err.message : t('passkeys.error'));
            setBusy(false);
        }
    }

    return (
        <Dialog open={open} onClose={onClose} title={t('passkeys.confirmTitle')}>
            <form onSubmit={withPassword} noValidate>
                <div className="space-y-4 p-5">
                    <div className="space-y-1">
                        <h2 className="text-[15px] font-semibold">{t('passkeys.confirmTitle')}</h2>
                        <p className="text-[13px] text-muted">{t('passkeys.confirmIntro')}</p>
                    </div>
                    {hasPassword && (
                        <Field id="confirm-password" label={t('account.currentPassword')} error={error || undefined}>
                            <input
                                id="confirm-password"
                                type="password"
                                autoComplete="current-password"
                                autoFocus
                                className={inputClass}
                                value={password}
                                aria-invalid={error ? true : undefined}
                                aria-describedby={describedBy('confirm-password', undefined, error || undefined)}
                                onChange={(e) => setPassword(e.target.value)}
                            />
                        </Field>
                    )}
                    {!hasPassword && error && (
                        <p role="alert" className="text-[13px] text-danger">
                            {error}
                        </p>
                    )}
                    {hasPasskeys && (
                        <Button tone="secondary" className="w-full" disabled={busy} onClick={withPasskey}>
                            <Fingerprint className="size-4" aria-hidden /> {t('passkeys.confirmWithPasskey')}
                        </Button>
                    )}
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    {hasPassword && (
                        <Button type="submit" disabled={busy || password === ''}>
                            {t('passkeys.confirmSubmit')}
                        </Button>
                    )}
                </div>
            </form>
        </Dialog>
    );
}
