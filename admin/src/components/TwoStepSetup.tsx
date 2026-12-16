import { useForm, usePage } from '@inertiajs/react';
import { Check, Copy, Download } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { useToast } from '@/components/Toasts';
import { Button, Field, buttonClass, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { SharedProps, TOTPSetup } from '@/types';

// Setting up an authenticator app (ADR 0038, phase 2b), on Account and on
// the page a role that requires two-step sign-in sends people to.

// SetUpApp shows the new secret as a QR code and as text, then takes one
// code from the app to turn two-step sign-in on.
export function SetUpApp({
    setup,
    base,
    digits,
    onCancel,
}: {
    setup: TOTPSetup;
    base: string;
    digits: number;
    onCancel: () => void;
}) {
    const form = useForm('post', base, { code: '' });
    const [copied, setCopied] = useState(false);
    const toast = useToast();

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ preserveScroll: true, onError: () => focusFirstInvalid(el) });
    }

    return (
        <div className="space-y-4 rounded-lg bg-raised p-4 ring-1 ring-line">
            <ol className="list-decimal space-y-4 ps-5 text-[13px] marker:text-muted">
                <li className="space-y-3">
                    <p>{t('twoFactor.scan')}</p>
                    <svg
                        viewBox={`0 0 ${setup.qr.size} ${setup.qr.size}`}
                        role="img"
                        aria-label={t('twoFactor.qrLabel')}
                        className="size-44 rounded-md ring-1 ring-line"
                        shapeRendering="crispEdges"
                    >
                        <rect width={setup.qr.size} height={setup.qr.size} fill="var(--qr-light)" />
                        <path d={setup.qr.path} fill="var(--qr-dark)" />
                    </svg>
                    <p className="text-muted">{t('twoFactor.noScan')}</p>
                    <div className="flex flex-wrap items-center gap-2">
                        <code
                            data-testid="totp-secret"
                            tabIndex={0}
                            aria-label={t('twoFactor.keyLabel')}
                            className="rounded-md bg-surface px-2.5 py-1.5 font-mono text-[13px] tracking-wider ring-1 ring-line"
                        >
                            {setup.grouped}
                        </code>
                        <Button
                            tone="secondary"
                            size="sm"
                            onClick={() =>
                                void navigator.clipboard.writeText(setup.secret).then(() => {
                                    setCopied(true);
                                    toast(t('twoFactor.keyCopied'));
                                })
                            }
                        >
                            {copied ? (
                                <Check className="size-3.5" aria-hidden />
                            ) : (
                                <Copy className="size-3.5" aria-hidden />
                            )}
                            {copied ? t('common.copied') : t('twoFactor.copyKey')}
                        </Button>
                        <a href={setup.uri} className={buttonClass('ghost', 'sm')}>
                            {t('twoFactor.openApp')}
                        </a>
                    </div>
                </li>
                <li>
                    <form onSubmit={submit} noValidate className="space-y-3">
                        <Field
                            id="totp-code"
                            label={t('twoFactor.confirmLabel')}
                            help={t('twoFactor.codeHelp', { count: digits })}
                            error={form.errors.code}
                        >
                            <input
                                id="totp-code"
                                type="text"
                                inputMode="numeric"
                                autoComplete="one-time-code"
                                spellCheck={false}
                                className={`${inputClass} max-w-48 font-mono tracking-wider`}
                                value={form.data.code}
                                aria-invalid={form.errors.code ? true : undefined}
                                aria-describedby={describedBy('totp-code', 'x', form.errors.code)}
                                onChange={(e) => form.setData('code', e.target.value)}
                            />
                        </Field>
                        <div className="flex flex-wrap gap-2">
                            <Button type="submit" disabled={form.processing || form.data.code.trim() === ''}>
                                {t('twoFactor.turnOn')}
                            </Button>
                            <Button tone="secondary" onClick={onCancel}>
                                {t('common.cancel')}
                            </Button>
                        </div>
                    </form>
                </li>
            </ol>
        </div>
    );
}

// RecoveryCodes shows new recovery codes once, to copy or download.
export function RecoveryCodes({ codes }: { codes: string[] }) {
    const { pannier } = usePage<SharedProps>().props;
    const toast = useToast();
    const text = codes.join('\n') + '\n';
    const href = `data:text/plain;charset=utf-8,${encodeURIComponent(text)}`;
    return (
        <div className="space-y-3 rounded-lg bg-success-soft p-4 ring-1 ring-line">
            <div>
                <h3 className="text-[13px] font-semibold">{t('twoFactor.codesTitle')}</h3>
                <p className="text-[13px] text-muted">{t('twoFactor.codesIntro')}</p>
            </div>
            <ul
                data-testid="recovery-codes"
                aria-label={t('twoFactor.codesTitle')}
                // A code never breaks across lines, where it could be copied
                // wrongly: two columns only where both fit, as on Account,
                // one in the narrow sign-in card.
                className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,22ch),1fr))] gap-x-6 gap-y-1 rounded-md bg-surface p-3 font-mono text-[13px] tracking-wider ring-1 ring-line"
            >
                {codes.map((c) => (
                    <li key={c} className="whitespace-nowrap">
                        {c}
                    </li>
                ))}
            </ul>
            <div className="flex flex-wrap gap-2">
                <Button
                    tone="secondary"
                    size="sm"
                    onClick={() =>
                        void navigator.clipboard.writeText(text).then(() => toast(t('twoFactor.codesCopied')))
                    }
                >
                    <Copy className="size-3.5" aria-hidden /> {t('twoFactor.copyCodes')}
                </Button>
                <a
                    href={href}
                    download={t('twoFactor.codesFile', { site: pannier.name })}
                    className={buttonClass('secondary', 'sm')}
                >
                    <Download className="size-3.5" aria-hidden /> {t('twoFactor.downloadCodes')}
                </a>
            </div>
        </div>
    );
}
