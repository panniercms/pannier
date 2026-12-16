import { createContext, useEffect, useRef } from 'react';

import { formatList, t } from '@/lib/i18n';
import { announce } from '@/lib/navigation';
import type { Scope } from '@/lib/rules';

// RuleRoot carries the record's top-level scope down to the inputs of
// groups and blocks, whose sub-fields' rules may name a top-level field
// with a leading "/" (ADR 0041). Null outside an editor with rules.
export const RuleRoot = createContext<Scope | null>(null);

// A field a rule may show: key identifies it, label is what it is called,
// and within is the item it belongs to ("" at the top level).
export interface Shown {
    key: string;
    label: string;
    within: string;
}

// useAnnounceShown tells screen readers, politely and once per change,
// which fields a rule has just shown: fields that were hidden a moment ago
// in an item that was already there. Fields that hide are not announced;
// they are simply gone, like a collapsed section.
// scopes lists the items there are now, by key, with "" for the top level.
export function useAnnounceShown(shown: Shown[], scopes: string[] = ['']) {
    const before = useRef<{ keys: Set<string>; within: Set<string> } | null>(null);
    const signature = shown.map((s) => s.key).join('\u0000') + '\u0001' + scopes.join('\u0000');
    useEffect(() => {
        const prev = before.current;
        before.current = { keys: new Set(shown.map((s) => s.key)), within: new Set(scopes) };
        if (!prev) {
            return;
        }
        const appeared = shown.filter((s) => !prev.keys.has(s.key) && (s.within === '' || prev.within.has(s.within)));
        if (appeared.length > 0) {
            const labels = appeared.map((s) => s.label);
            announce(t('editor.fieldsShown', { count: labels.length, fields: formatList(labels) }));
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps -- only when the set changes
    }, [signature]);
}
