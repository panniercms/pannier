import { Check, Copy, PencilLine } from 'lucide-react';
import { useState, type ReactNode } from 'react';

import { t } from '@/lib/i18n';

import { ConfirmDialog, IconButton } from './ui';

// A value the site's code asks for, such as a menu's key, a form's handle
// or a workflow's key (schema.UsedInCode): once saved, changing it breaks
// whatever asks for the old one. So a saved value is read-only, with Copy
// beside it and "Change…", which says what changing it does before it
// unlocks the input. A new value is typed as usual.

// useCodeKey keeps whether a code key is locked: at first when it already
// has a value.
export function useCodeKey(value: string): { locked: boolean; unlock: () => void } {
    const [locked, setLocked] = useState(() => value.trim() !== '');
    return { locked, unlock: () => setLocked(false) };
}

// CodeKeyActions are the buttons beside a locked code key: Copy, and
// Change…, which asks first. inputId is the input that takes focus once
// it is unlocked; warning says what changing this key breaks.
export function CodeKeyActions({
    inputId,
    label,
    value,
    warning,
    disabled = false,
    onUnlock,
}: {
    inputId: string;
    label: string;
    value: string;
    warning?: ReactNode;
    disabled?: boolean;
    onUnlock: () => void;
}) {
    const [asking, setAsking] = useState(false);
    const [copied, setCopied] = useState(false);
    return (
        <>
            <IconButton
                icon={copied ? Check : Copy}
                label={copied ? t('common.copied') : t('codeKey.copy', { label })}
                onClick={() =>
                    void navigator.clipboard?.writeText(value).then(() => {
                        setCopied(true);
                        window.setTimeout(() => setCopied(false), 1500);
                    })
                }
                className="size-[34px] ring-1 ring-line-field"
            />
            {!disabled && (
                <button
                    type="button"
                    onClick={() => setAsking(true)}
                    aria-label={t('codeKey.changeNamed', { label })}
                    className="inline-flex h-[34px] shrink-0 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg key-visible:outline-2 key-visible:outline-accent"
                >
                    <PencilLine className="size-3.5" aria-hidden />
                    {t('codeKey.change')}
                </button>
            )}
            <ConfirmDialog
                open={asking}
                onClose={() => setAsking(false)}
                onConfirm={() => {
                    setAsking(false);
                    onUnlock();
                    requestAnimationFrame(() => {
                        const input = document.getElementById(inputId);
                        if (input instanceof HTMLInputElement) {
                            input.focus();
                            input.select();
                        }
                    });
                }}
                title={t('codeKey.title')}
                confirm={t('codeKey.confirm')}
                tone="primary"
            >
                <p>{t('codeKey.body', { value })}</p>
                {warning && <p className="mt-2">{warning}</p>}
            </ConfirmDialog>
        </>
    );
}
