import { useForm, usePage } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { Button, Field, NewPassword, describedBy, focusFirstInvalid } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { LanguageOption, SharedProps } from '@/types';

// ResetPassword sets a new password with a reset link (ADR 0038, section
// 3). The address is shown, not asked for, and sits in a hidden username
// field so a password manager saves the new password for the right account.
export default function ResetPassword({
    email,
    languages,
    minPassword,
}: {
    email: string;
    languages: LanguageOption[];
    minPassword: number;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const form = useForm('post', `${pannier.path}/reset`, { password: '' });

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ onError: () => focusFirstInvalid(el) });
    }

    const help = t('reset.passwordHelp', { count: minPassword });
    return (
        <AuthFrame
            title={t('reset.title')}
            intro={t('reset.intro')}
            footer={<GuestLanguagePicker languages={languages} />}
        >
            <form onSubmit={submit} className="space-y-4" noValidate>
                <div className="space-y-1">
                    <p className="text-[13px] font-medium">{t('reset.account')}</p>
                    <p className="text-[14px] break-all text-fg">{email}</p>
                    <input type="email" name="username" autoComplete="username" value={email} readOnly hidden />
                </div>
                <Field id="password" label={t('reset.password')} help={help} error={form.errors.password}>
                    <NewPassword
                        id="password"
                        autoFocus
                        value={form.data.password}
                        invalid={Boolean(form.errors.password)}
                        describedBy={describedBy('password', help, form.errors.password)}
                        onChange={(v) => form.setData('password', v)}
                    />
                </Field>
                <Button type="submit" className="h-9 w-full" disabled={form.processing}>
                    {t('reset.submit')}
                </Button>
            </form>
        </AuthFrame>
    );
}
