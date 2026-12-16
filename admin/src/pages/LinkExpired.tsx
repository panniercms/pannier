import { Link, usePage } from '@inertiajs/react';
import { LinkIcon } from 'lucide-react';

import AuthFrame from '@/components/AuthFrame';
import { GuestLanguagePicker } from '@/components/LanguagePicker';
import { buttonClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { LanguageOption, SharedProps } from '@/types';

// LinkExpired is the one page for an invite or reset link that no longer
// works (ADR 0038, section 1): spent, revoked and expired look the same.
export default function LinkExpired({
    message,
    forgot,
    languages,
}: {
    message: string;
    forgot: boolean;
    languages: LanguageOption[];
}) {
    const { pannier } = usePage<SharedProps>().props;
    return (
        <AuthFrame title={t('linkExpired.title')} footer={<GuestLanguagePicker languages={languages} />}>
            <div className="space-y-5">
                <p role="status" className="flex gap-2.5 text-[14px]">
                    <LinkIcon className="mt-0.5 size-4 shrink-0 text-muted" aria-hidden />
                    {message}
                </p>
                <div className="flex flex-col gap-2">
                    {forgot && (
                        <Link
                            href={`${pannier.path}/forgot-password`}
                            className={`${buttonClass('primary')} h-9 w-full`}
                        >
                            {t('login.forgot')}
                        </Link>
                    )}
                    <Link
                        href={`${pannier.path}/login`}
                        className={`${buttonClass(forgot ? 'secondary' : 'primary')} h-9 w-full`}
                    >
                        {t('linkExpired.signIn')}
                    </Link>
                </div>
            </div>
        </AuthFrame>
    );
}
