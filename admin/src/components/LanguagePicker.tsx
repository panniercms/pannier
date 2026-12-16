import { router, usePage } from '@inertiajs/react';
import { Languages } from 'lucide-react';
import { useMemo } from 'react';

import { compare, t } from '@/lib/i18n';
import type { LanguageOption, SharedProps } from '@/types';

import { inputClass } from './ui';

// The interface language pickers (ADR 0036). Each language is named in
// itself, with its lang, so it reads right whatever the interface is in.
// Choosing one loads the page again in full: the catalogue, <html lang> and
// the text the server sends all change together.

// translatingDocs says how to suggest a correction to a translation.
export const translatingDocs = 'https://github.com/panniercms/pannier/blob/main/docs/translating.md';

// sorted puts English, the admin's source language, first, then the others
// by name in the interface language.
function useSorted(languages: LanguageOption[]): LanguageOption[] {
    return useMemo(
        () => [...languages].sort((a, b) => Number(b.tag === 'en') - Number(a.tag === 'en') || compare(a.name, b.name)),
        [languages],
    );
}

// LanguageSelect is a select of the offered languages. With automatic set
// (the name of the language "Automatic" gives now, or "" when unknown), it
// starts with "Automatic", whose value is "".
export function LanguageSelect({
    id,
    value,
    languages,
    automatic,
    disabled,
    describedBy,
    onChange,
}: {
    id: string;
    value: string;
    languages: LanguageOption[];
    automatic?: string;
    disabled?: boolean;
    describedBy?: string;
    onChange: (tag: string) => void;
}) {
    const sorted = useSorted(languages);
    return (
        <select
            id={id}
            className={inputClass}
            value={value}
            disabled={disabled}
            aria-describedby={describedBy}
            onChange={(e) => onChange(e.target.value)}
        >
            {automatic !== undefined && (
                <option value="">
                    {automatic ? t('language.automaticCurrently', { language: automatic }) : t('language.automatic')}
                </option>
            )}
            {sorted.map((l) => (
                <option key={l.tag} value={l.tag} lang={l.tag} dir={l.dir}>
                    {l.name}
                </option>
            ))}
        </select>
    );
}

// TranslationNote says, under a language other than English, that its
// translation was made with AI and links to how to suggest a correction.
export function TranslationNote({ id, language }: { id?: string; language: LanguageOption | undefined }) {
    if (!language || language.tag === 'en') {
        return null;
    }
    return (
        <p id={id} className="text-[12px] text-muted">
            {t('language.aiNote')}{' '}
            <a href={translatingDocs} target="_blank" rel="noreferrer" className="text-accent-text hover:underline">
                {t('language.correctionLink')}
            </a>
        </p>
    );
}

// GuestLanguagePicker is the small select at the foot of the sign-in and
// setup pages. The server keeps the choice in a cookie; signing in keeps it
// as the person's own choice when they have none.
export function GuestLanguagePicker({ languages }: { languages: LanguageOption[] }) {
    const { pannier } = usePage<SharedProps>().props;
    const sorted = useSorted(languages);
    if (languages.length < 2) {
        return null;
    }
    return (
        <div className="mt-4 flex items-center justify-center gap-1.5 text-[13px] text-muted">
            <Languages className="size-4" aria-hidden />
            <label htmlFor="guest-language" className="sr-only">
                {t('language.label')}
            </label>
            <select
                id="guest-language"
                className="rounded-md border-0 bg-transparent py-1 pe-6 ps-1 text-[13px] text-muted hover:text-fg focus:ring-1 focus:ring-subtle key-focus:ring-2 key-focus:ring-accent focus:outline-none"
                value={pannier.language.tag}
                onChange={(e) => router.post(`${pannier.path}/language`, { language: e.target.value })}
            >
                {sorted.map((l) => (
                    <option key={l.tag} value={l.tag} lang={l.tag} dir={l.dir}>
                        {l.name}
                    </option>
                ))}
            </select>
        </div>
    );
}
