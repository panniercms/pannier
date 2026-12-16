import { Link, useForm, usePage } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { Button, Field, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { LanguageOption, SharedProps } from '@/types';

// ForgotPassword asks for an address to send a reset link to (ADR 0038,
// section 3). The answer is the same whether or not the address has an
// account, so it never tells anyone who has one.
export default function ForgotPassword({ languages }: { languages: LanguageOption[] }) {
    const { pannier, flash } = usePage<SharedProps>().props;
    const form = useForm('post', `${pannier.path}/forgot-password`, { email: '' });

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ onError: () => focusFirstInvalid(el) });
    }

    return (
        <AuthFrame
            title={t('forgot.title')}
            intro={t('forgot.intro')}
            footer={<GuestLanguagePicker languages={languages} />}
        >
            {flash.status && (
                <div role="status" className="mb-5 rounded-lg bg-accent-soft p-3 text-[13px] text-accent-text">
                    {flash.status}
                </div>
            )}
            <form onSubmit={submit} className="space-y-4" noValidate>
                <Field id="email" label={t('common.email')} error={form.errors.email}>
                    <input
                        id="email"
                        type="email"
                        autoComplete="email"
                        autoFocus
                        required
                        className={inputClass}
                        value={form.data.email}
                        aria-invalid={form.errors.email ? true : undefined}
                        aria-describedby={describedBy('email', undefined, form.errors.email)}
                        onChange={(e) => form.setData('email', e.target.value)}
                    />
                </Field>
                <Button type="submit" className="h-9 w-full" disabled={form.processing}>
                    {t('forgot.submit')}
                </Button>
                <p className="text-center text-[13px]">
                    <Link
                        href={`${pannier.path}/login`}
                        className="text-accent-text underline-offset-2 hover:underline"
                    >
                        {t('forgot.back')}
                    </Link>
                </p>
            </form>
        </AuthFrame>
    );
}
