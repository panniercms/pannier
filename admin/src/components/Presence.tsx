import { formatDate, timeAgo } from '@/lib/format';
import { formatList, t } from '@/lib/i18n';
import type { ListPresence, PresencePerson } from '@/types';

import { Avatar } from './ui';

// Who else has a document open (ADR 0028): the avatar stack in the
// document header, the people in the details rail, and the dot on a
// document list row.

// others leaves out the user's own other tabs.
function others(people: PresencePerson[]): PresencePerson[] {
    return people.filter((p) => !p.self);
}

// PeopleStack is the compact row of avatars in the document header, shown
// while others have the document open, the rail closed or not. It opens
// the details rail.
export function PeopleStack({ people, onOpen }: { people: PresencePerson[]; onOpen: () => void }) {
    const shown = others(people);
    if (shown.length === 0) {
        return null;
    }
    const label = t('presence.stackLabel', { names: formatList(shown.map((p) => p.name)) });
    const more = shown.length - 3;
    return (
        <button
            type="button"
            onClick={onOpen}
            title={label}
            className="flex h-8 items-center rounded-md px-1.5 transition-colors hover:bg-hover"
        >
            {/* The name comes from this text, not aria-label, so the
                initials shown need not be part of it (WCAG 2.5.3). */}
            <span className="sr-only">{label}</span>
            <span aria-hidden className="flex -space-x-1.5">
                {shown.slice(0, 3).map((p, i) => (
                    <span key={`${p.name}:${i}`} className="relative rounded-full ring-2 ring-surface">
                        <Avatar name={p.name} size="sm" />
                        {p.editing && (
                            <span
                                aria-hidden
                                className="absolute -end-0.5 -bottom-0.5 size-2 rounded-full bg-accent ring-2 ring-surface"
                            />
                        )}
                    </span>
                ))}
            </span>
            {more > 0 && (
                <span aria-hidden className="ms-1 text-[12px] text-muted tabular-nums">
                    {t('presence.more', { count: more })}
                </span>
            )}
        </button>
    );
}

// PeopleList lists everyone on the document for the details rail, the
// user's other tabs last, as "You".
export function PeopleList({ people }: { people: PresencePerson[] }) {
    return (
        <ul className="space-y-2.5">
            {people.map((p, i) => (
                <li key={`${p.name}:${p.self}:${i}`} className="flex items-start gap-2.5 text-[13px]">
                    <Avatar name={p.name} size="sm" />
                    <p className="min-w-0 flex-1">
                        <span className="block truncate font-medium">{p.self ? t('presence.you') : p.name}</span>
                        <span className="block truncate text-[12px] text-subtle" title={formatDate(p.since)}>
                            {p.self ? t('presence.anotherTab') : t('presence.openedAgo', { ago: timeAgo(p.since) })}
                        </span>
                    </p>
                    {p.editing && (
                        <span
                            className="inline-flex shrink-0 items-center gap-1.5 text-[12px] text-accent-text"
                            title={t('presence.editingTitle')}
                        >
                            <span className="size-1.5 rounded-full bg-accent" aria-hidden />
                            {t('presence.editing')}
                        </span>
                    )}
                </li>
            ))}
        </ul>
    );
}

// AlsoEditing is the quiet line an editor shows when you have unsaved
// changes and someone else does too.
export function AlsoEditing({ people }: { people: PresencePerson[] }) {
    const editing = others(people).filter((p) => p.editing);
    const first = editing[0];
    if (!first) {
        return null;
    }
    return (
        <p role="status" className="flex items-center gap-2 text-[13px] text-muted">
            <span className="size-2 shrink-0 rounded-full bg-warning" aria-hidden />
            {editing.length === 1
                ? t('presence.alsoEditing', { name: first.name })
                : t('presence.alsoEditingMore', { name: first.name, count: editing.length - 1 })}
        </p>
    );
}

// PresenceDot marks a document list row that others have open.
export function PresenceDot({ people }: { people: ListPresence[string] | undefined }) {
    if (!people || people.length === 0) {
        return null;
    }
    const names = formatList(people.map((p) => p.name));
    const editing = people.some((p) => p.editing);
    const label = editing ? t('presence.listEditing', { names }) : t('presence.listOpen', { names });
    return (
        <span title={label} aria-label={label} role="img" className="inline-flex shrink-0">
            <span className={`size-2 rounded-full ${editing ? 'bg-accent' : 'bg-success'}`} aria-hidden />
        </span>
    );
}
