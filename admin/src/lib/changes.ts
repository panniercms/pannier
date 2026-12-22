import { t, type MessageKey } from '@/lib/i18n';
import type { FieldNames } from '@/types';

// What a version changed (version.Changed) is a list of keys: a field's
// name, a localized field's with its locale's code ("slug.el", ADR 0029),
// and for media its own keys. Groups and blocks change as a whole field,
// so their keys are the field's name too. Every place that lists what
// changed names the keys with changeLabeler, never as they are stored.

// The keys of a media item's versions (store/media.go).
const mediaLabels: Record<string, MessageKey> = {
    alt: 'media.altText',
    caption: 'media.caption',
    filename: 'media.fileName',
    focal_point: 'media.focalPoint',
    folder: 'media.folders.column',
};

export interface ChangeLocales {
    // More than one locale, so a localized field's key says which.
    on: boolean;
    // A locale's label, as written in pannier.locales.
    label: (code: string) => string;
}

// changeLabeler returns a function that names a changed key: the field's
// label, with the language's name for a localized field ("Slug
// (Ελληνικά)"). names describes the collection's fields; without it, or
// for a key it does not know, the key's own name is shown. For media
// pass "media".
export function changeLabeler(
    names: FieldNames | 'media' | undefined,
    locales: ChangeLocales,
): (key: string) => string {
    return (key) => {
        // Field names hold no dots, and locale codes none either.
        const dot = key.indexOf('.');
        const name = dot < 0 ? key : key.slice(0, dot);
        const code = dot < 0 ? '' : key.slice(dot + 1);
        let label = name;
        if (names === 'media') {
            label = mediaLabels[name] ? t(mediaLabels[name]) : name;
        } else {
            const field = names?.fields.find((f) => f.name === name);
            if (field) {
                label = field.label;
            }
        }
        return code && locales.on ? t('locale.fieldIn', { field: label, locale: locales.label(code) }) : label;
    };
}
