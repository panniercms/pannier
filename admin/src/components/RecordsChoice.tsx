import { useId } from 'react';

import { inputClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { OwnedRecords, OwnerOption } from '@/types';

// What happens to the records a user owns (ADR 0043): given to someone
// else, or left without an owner, which only roles that reach every record
// can then open. Transfer records… and the delete dialog ask it; deleting
// never decides it silently.

export interface RecordsChoiceValue {
    records: 'transfer' | 'none';
    to: string;
}

// ownedSummary is "Articles 10, Pages 2".
export function ownedSummary(owned: OwnedRecords[]): string {
    return owned.map((o) => t('users.records.ofCollection', { collection: o.label, count: o.count })).join(', ');
}

export function ownedTotal(owned: OwnedRecords[]): number {
    return owned.reduce((n, o) => n + o.count, 0);
}

export function RecordsChoice({
    name,
    owned,
    owners,
    value,
    onChange,
}: {
    name: string;
    owned: OwnedRecords[];
    owners: OwnerOption[];
    value: RecordsChoiceValue;
    onChange: (next: RecordsChoiceValue) => void;
}) {
    const id = useId();
    const total = ownedTotal(owned);
    return (
        <fieldset className="space-y-2 text-fg">
            <legend className="mb-1 text-[13px]">
                <span className="font-medium">{t('users.records.owns', { name, count: total })}</span>{' '}
                <span className="text-muted">{ownedSummary(owned)}</span>
            </legend>
            <div className="flex flex-wrap items-center gap-2">
                <label className="inline-flex items-center gap-2">
                    <input
                        type="radio"
                        name={`${id}-records`}
                        className="size-4 accent-[var(--accent)]"
                        checked={value.records === 'transfer'}
                        onChange={() => onChange({ ...value, records: 'transfer' })}
                    />
                    {t('users.records.giveTo')}
                </label>
                <select
                    aria-label={t('users.records.newOwner')}
                    className={`${inputClass} w-auto min-w-40`}
                    value={value.to}
                    disabled={value.records !== 'transfer'}
                    onChange={(e) => onChange({ records: 'transfer', to: e.target.value })}
                >
                    <option value="">{t('users.records.choose')}</option>
                    {owners.map((o) => (
                        <option key={o.id} value={o.id}>
                            {o.name}
                        </option>
                    ))}
                </select>
            </div>
            <label className="flex items-start gap-2">
                <input
                    type="radio"
                    name={`${id}-records`}
                    className="mt-0.5 size-4 accent-[var(--accent)]"
                    checked={value.records === 'none'}
                    aria-describedby={`${id}-none-help`}
                    onChange={() => onChange({ records: 'none', to: '' })}
                />
                <span>
                    {t('users.records.noOwner')}
                    <span id={`${id}-none-help`} className="block text-[12px] text-muted">
                        {t('users.records.noOwnerHelp')}
                    </span>
                </span>
            </label>
        </fieldset>
    );
}
