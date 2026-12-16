import { useForm, usePage } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { Button, Field, NewPassword, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { LanguageOption, SharedProps } from '@/types';

// AcceptInvite creates the account an invite offers (ADR 0038, section 2):
// the invitee chooses their name and a password; the address and the role
// come with the invite.
export default function AcceptInvite({
    site,
    inviter,
    role,
    email,
    name,
    languages,
    minPassword,
}: {
    site: string;
    inviter: string;
    role: string;
    email: string;
    name: string;
    languages: LanguageOption[];
    minPassword: number;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const form = useForm('post', `${pannier.path}/invite`, { name, password: '' });

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ onError: () => focusFirstInvalid(el) });
    }

    const help = t('reset.passwordHelp', { count: minPassword });
    return (
        <AuthFrame
            title={t('acceptInvite.title', { site })}
            intro={
                // An invitation made on the command line names no inviter.
                inviter
                    ? t('acceptInvite.intro', { inviter, site, role })
                    : t('acceptInvite.introNoInviter', { site, role })
            }
            footer={<GuestLanguagePicker languages={languages} />}
        >
            <form onSubmit={submit} className="space-y-4" noValidate>
                <div className="space-y-1">
                    <p className="text-[13px] font-medium">{t('common.email')}</p>
                    <p className="text-[14px] break-all text-fg">{email}</p>
                    <input type="email" name="username" autoComplete="username" value={email} readOnly hidden />
                </div>
                <Field id="name" label={t('acceptInvite.name')} error={form.errors.name}>
                    <input
                        id="name"
                        autoComplete="name"
                        autoFocus
                        required
                        className={inputClass}
                        value={form.data.name}
                        aria-invalid={form.errors.name ? true : undefined}
                        aria-describedby={describedBy('name', undefined, form.errors.name)}
                        onChange={(e) => form.setData('name', e.target.value)}
                    />
                </Field>
                <Field id="password" label={t('common.password')} help={help} error={form.errors.password}>
                    <NewPassword
                        id="password"
                        value={form.data.password}
                        invalid={Boolean(form.errors.password)}
                        describedBy={describedBy('password', help, form.errors.password)}
                        onChange={(v) => form.setData('password', v)}
                    />
                </Field>
                <Button type="submit" className="h-9 w-full" disabled={form.processing}>
                    {t('acceptInvite.submit')}
                </Button>
            </form>
        </AuthFrame>
    );
}
