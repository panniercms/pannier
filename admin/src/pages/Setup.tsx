import { useForm, usePage } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { Button, Field, describedBy, focusFirstInvalid, inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { LanguageOption, SharedProps } from '@/types';

function setupFields() {
    return [
        { name: 'name', label: t('setup.name'), type: 'text', autoComplete: 'name', help: '' },
        { name: 'email', label: t('common.email'), type: 'email', autoComplete: 'username', help: '' },
        {
            name: 'password',
            label: t('common.password'),
            type: 'password',
            autoComplete: 'new-password',
            help: t('setup.passwordHelp'),
        },
        {
            name: 'password_confirmation',
            label: t('setup.repeatPassword'),
            type: 'password',
            autoComplete: 'new-password',
            help: '',
        },
    ] as const;
}

// Setup creates the first administrator from the one-time link that the
// server prints when it has no users.
// The language picked at its foot is saved on the new account.
export default function Setup({ token, languages }: { token: string; languages: LanguageOption[] }) {
    const { pannier } = usePage<SharedProps>().props;
    const form = useForm('post', `${pannier.path}/setup/${token}`, {
        name: '',
        email: '',
        password: '',
        password_confirmation: '',
    });

    function submit(e: FormEvent) {
        e.preventDefault();
        const el = e.currentTarget as HTMLFormElement;
        form.submit({ onError: () => focusFirstInvalid(el) });
    }

    return (
        <AuthFrame
            title={t('setup.title')}
            intro={t('setup.intro')}
            footer={<GuestLanguagePicker languages={languages} />}
        >
            <form onSubmit={submit} className="space-y-4" noValidate>
                {setupFields().map((f, i) => (
                    <Field key={f.name} id={f.name} label={f.label} help={f.help} error={form.errors[f.name]}>
                        <input
                            id={f.name}
                            type={f.type}
                            autoComplete={f.autoComplete}
                            autoFocus={i === 0}
                            className={inputClass}
                            value={form.data[f.name]}
                            aria-invalid={form.errors[f.name] ? true : undefined}
                            aria-describedby={describedBy(f.name, f.help, form.errors[f.name])}
                            onChange={(e) => form.setData(f.name, e.target.value)}
                        />
                    </Field>
                ))}
                <Button type="submit" className="h-9 w-full" disabled={form.processing}>
                    {t('setup.submit')}
                </Button>
            </form>
        </AuthFrame>
    );
}
