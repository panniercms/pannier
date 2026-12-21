import { Check, ChevronRight, TriangleAlert } from 'lucide-react';
import { Fragment, useState } from 'react';

import { compactSelectClass } from '@/components/ui';
import { t } from '@/lib/i18n';
import type { Action, FieldRules, FieldState, Grant, MatrixField, Permissions, Subject } from '@/types';

// PermissionMatrix is the grid of subjects × actions that roles are made of
// (ADR 0015). A token's permissions use the same grid (ADR 0031), so both
// edit it here.

export const matrixActions: Action[] = ['read', 'create', 'update', 'delete', 'publish', 'preview', 'approve'];

export const everyCollection = '*';

// Own records (ADR 0043): these actions may be given for every record, for
// the records the user owns only ("update:own"), or not at all. Create has
// no own form: what one creates is one's own.
export const ownActions: Action[] = ['read', 'update', 'delete', 'publish', 'preview'];

export type Reach = 'none' | 'own' | 'all';

const reachRank: Record<Reach, number> = { none: 0, own: 1, all: 2 };

// own is the stored own form of an action.
export const own = (a: Action): Grant => `${a}:own`;

// reachOf is how far a subject's own permissions take an action: every
// record, own records only, or none. It ignores "Every collection".
export function reachOf(perms: Permissions, subject: string, action: Action): Reach {
    const list = perms[subject] ?? [];
    if (list.includes(action)) {
        return 'all';
    }
    return ownActions.includes(action) && list.includes(own(action)) ? 'own' : 'none';
}

// wider returns the wider of two reaches.
export function wider(a: Reach, b: Reach): Reach {
    return reachRank[a] >= reachRank[b] ? a : b;
}

// order keeps a subject's grants in the matrix's order, each action's own
// form in its place, and the grants the matrix has no column for after.
function order(grants: Set<Grant>): Grant[] {
    const known: Grant[] = matrixActions.flatMap((a): Grant[] => [a, own(a)]);
    return [...known.filter((g) => grants.has(g)), ...[...grants].filter((g) => !known.includes(g))];
}

// setReach gives action on subject for every record, own records, or none
// (ADR 0043). As with the checkboxes, changing something implies seeing
// it, as far as it reaches: Edit for own records brings Read for own
// records unless Read is given already, and with drafts Read drafts too.
export function setReach(perms: Permissions, subject: Subject, action: Action, reach: Reach): Permissions {
    const current = new Set<Grant>(perms[subject.name] ?? []);
    const put = (a: Action, r: Reach) => {
        current.delete(a);
        current.delete(own(a));
        if (r === 'all') {
            current.add(a);
        } else if (r === 'own') {
            current.add(own(a));
        }
    };
    const at = (a: Action): Reach => (current.has(a) ? 'all' : current.has(own(a)) ? 'own' : 'none');
    put(action, reach);
    if (reach !== 'none' && action !== 'read') {
        put('read', wider(at('read'), reach));
        if (subject.drafts && ['update', 'publish'].includes(action)) {
            put('preview', wider(at('preview'), reach));
        }
    }
    if (action === 'read' && reach === 'none') {
        current.clear();
    }
    const next = { ...perms, [subject.name]: order(current) };
    if (next[subject.name]?.length === 0) {
        delete next[subject.name];
    }
    return next;
}

// reachWarnings are the matrix's warnings about own records on one row:
// an action that reaches further than Read, so the role would change
// records it cannot find.
export function reachWarnings(reach: (a: Action) => Reach, subject: Subject): string[] {
    const read = reach('read');
    return (['update', 'delete', 'publish'] as Action[])
        .filter((a) => reach(a) !== 'none' && reachRank[reach(a)] > reachRank[read])
        .map((a) =>
            t('roles.own.warnWider', {
                action: t(`roles.action.${a}`),
                subject: subject.label,
            }),
        );
}

// Publish, Read drafts and Approve apply only to collections with drafts,
// and to "Every collection", which covers them. Approve counts in review
// workflows (ADR 0031).
const draftActions: Action[] = ['publish', 'preview', 'approve'];

function draftsLock(subject: Subject, action: Action): string | null {
    if (!draftActions.includes(action) || subject.drafts) {
        return null;
    }
    if (subject.name === '@media') {
        return t('roles.lock.mediaNoDrafts');
    }
    if (subject.group === 'system') {
        return t('roles.lock.systemNoDrafts');
    }
    return t('roles.lock.noDrafts', { subject: subject.label });
}

// The audit log is only read: nobody writes to it by hand (ADR 0031).
function auditLock(subject: Subject, action: Action): string | null {
    return subject.name === '@audit' && action !== 'read' ? t('roles.lock.auditReadOnly') : null;
}

// Only read, update and delete apply to the mail settings (ADR 0035).
function mailLock(subject: Subject, action: Action): string | null {
    return subject.name === '@mail' && !['read', 'update', 'delete'].includes(action)
        ? t('roles.lock.mailActions')
        : null;
}

// Only read and update apply to the review workflows (ADR 0031).
function workflowsLock(subject: Subject, action: Action): string | null {
    return subject.name === '@workflows' && !['read', 'update'].includes(action)
        ? t('roles.lock.workflowActions')
        : null;
}

// Only read and update apply to the webhooks (ADR 0045).
function webhooksLock(subject: Subject, action: Action): string | null {
    return subject.name === '@webhooks' && !['read', 'update'].includes(action) ? t('roles.lock.webhookActions') : null;
}

// Only read and update apply to calendar sync (ADR 0050).
function calendarsLock(subject: Subject, action: Action): string | null {
    return subject.name === '@calendars' && !['read', 'update'].includes(action)
        ? t('roles.lock.calendarActions')
        : null;
}

// Only read and update apply to the jobs (ADR 0050, section 6).
function jobsLock(subject: Subject, action: Action): string | null {
    return subject.name === '@jobs' && !['read', 'update'].includes(action) ? t('roles.lock.jobActions') : null;
}

// Read, create, update and delete apply to the releases (ADR 0031).
function releasesLock(subject: Subject, action: Action): string | null {
    return subject.name === '@releases' && !['read', 'create', 'update', 'delete'].includes(action)
        ? t('roles.lock.releaseActions')
        : null;
}

// Only update applies to the default dashboard (ADR 0047).
function dashboardLock(subject: Subject, action: Action): string | null {
    return subject.name === '@dashboard' && action !== 'update' ? t('roles.lock.dashboardActions') : null;
}

// Read, create, update and delete apply to submissions (ADR 0034).
function submissionsLock(subject: Subject, action: Action): string | null {
    return subject.group === 'submissions' && !['read', 'create', 'update', 'delete'].includes(action)
        ? t('roles.lock.submissionActions')
        : null;
}

// allForms is the subject of every form's submissions.
export const allForms = '@submissions';

// everyAction is the subject of every record action (ADR 0050); each
// action's own is "@actions/<id>". Run is all they take.
export const everyAction = '@actions';

// toggleRun gives or takes run on a record action's subject.
export function toggleRun(perms: Permissions, subject: string, on: boolean): Permissions {
    const next = { ...perms };
    if (on) {
        next[subject] = ['run'];
    } else {
        delete next[subject];
    }
    return next;
}

// builtInLock is why an action means nothing on a subject, or null.
function builtInLock(subject: Subject, action: Action): string | null {
    if (subject.group === 'submissions') {
        return submissionsLock(subject, action);
    }
    return (
        (subject.group === 'system'
            ? (auditLock(subject, action) ??
              mailLock(subject, action) ??
              workflowsLock(subject, action) ??
              webhooksLock(subject, action) ??
              calendarsLock(subject, action) ??
              jobsLock(subject, action) ??
              releasesLock(subject, action) ??
              dashboardLock(subject, action))
            : null) ?? draftsLock(subject, action)
    );
}

// togglePermission turns action on or off for subject. Changing something
// implies seeing it; with drafts, what you change is the draft, so Read
// drafts comes with it, and can still be taken away on its own.
export function togglePermission(perms: Permissions, subject: Subject, action: Action, on: boolean): Permissions {
    const current = new Set<Grant>(perms[subject.name] ?? []);
    if (on) {
        current.add(action);
        if (action !== 'read') {
            current.add('read');
        }
        if (subject.drafts && ['create', 'update', 'publish', 'approve'].includes(action)) {
            current.add('preview');
        }
    } else {
        current.delete(action);
        if (action === 'read') {
            current.clear();
        }
    }
    // Keep actions the matrix has no column for, so saving never drops them.
    const next = { ...perms, [subject.name]: order(current) };
    if (next[subject.name]?.length === 0) {
        delete next[subject.name];
    }
    return next;
}

// setFieldState returns rules with path of collection set to state; null
// (editable) removes the rule, and a collection left without rules.
export function setFieldState(
    rules: FieldRules,
    collection: string,
    path: string,
    state: FieldState | null,
): FieldRules {
    const next: FieldRules = { ...rules, [collection]: { ...rules[collection] } };
    const of = next[collection] ?? {};
    if (state === null) {
        delete of[path];
    } else {
        of[path] = state;
    }
    if (Object.keys(of).length === 0) {
        delete next[collection];
    }
    return next;
}

// FieldOptions are what the matrix's field rows need (ADR 0043): the
// role's field rules, whether the role is the Public role (which never
// writes, so nothing is read-only for it), and whether Public reads a field
// on the site anyway (so hiding it here hides it from drafts and history
// only).
export interface FieldOptions {
    rules: FieldRules;
    onChange: (next: FieldRules) => void;
    isPublic: boolean;
    publicReads: (collection: string, path: string) => boolean;
}

export function PermissionMatrix({
    subjects,
    permissions,
    onChange,
    disabled = false,
    all = false,
    locked,
    labelledBy,
    fields,
    owned = true,
    ceiling,
}: {
    subjects: Subject[];
    permissions: Permissions;
    onChange: (next: Permissions) => void;
    disabled?: boolean;
    // all shows every cell granted (full access), dimmed.
    all?: boolean;
    // locked says why the caller refuses an action on a subject, or null.
    locked?: (subject: Subject, action: Action) => string | null;
    labelledBy?: string;
    // fields unfolds each collection's row into its fields (roles only;
    // token scopes have no field rules).
    fields?: FieldOptions;
    // owned offers own records (ADR 0043) on the subjects whose records
    // have owners; the Public role owns nothing.
    owned?: boolean;
    // ceiling is the most an action may reach on a subject (a token's
    // role), or every record when not given.
    ceiling?: (subject: Subject, action: Action) => Reach;
}) {
    const [open, setOpen] = useState<string[]>([]);
    const has = (subject: string, action: Action) => permissions[subject]?.includes(action) ?? false;
    // What "Every collection" gives a collection's row.
    const inheritedReach = (s: Subject, a: Action): Reach =>
        s.group === 'content' && s.name !== everyCollection && s.name !== '@media'
            ? reachOf(permissions, everyCollection, a)
            : 'none';
    const reachAt = (s: Subject, a: Action): Reach =>
        all ? 'all' : wider(reachOf(permissions, s.name, a), inheritedReach(s, a));
    const content = subjects.filter((s) => s.group === 'content');
    const system = subjects.filter((s) => s.group === 'system');
    const submissions = subjects.filter((s) => s.group === 'submissions');
    const actionRows = subjects.filter((s) => s.group === 'actions');
    // AI in the editor (ADR 0053): full access does not include it, so its
    // row stays open for a full-access role, apart from the rest.
    const aiRows = subjects.filter((s) => s.group === 'ai');
    const lockOf = (s: Subject, a: Action) => locked?.(s, a) ?? builtInLock(s, a);
    const grants = (s: Subject, a: Action) => reachAt(s, a) !== 'none';
    const unfolds = (s: Subject) =>
        fields !== undefined && !all && s.group === 'content' && (s.fields?.length ?? 0) > 0;
    const row = (s: Subject) => {
        const isOpen = unfolds(s) && open.includes(s.name);
        const limited = Object.keys(fields?.rules[s.name] ?? {}).length;
        return (
            <Fragment key={s.name}>
                <PermissionRow
                    subject={s}
                    disabled={disabled || all}
                    checked={(a) => all || has(s.name, a)}
                    inherited={(a) =>
                        (s.group === 'content' && s.name !== everyCollection && has(everyCollection, a)) ||
                        (s.group === 'submissions' && s.name !== allForms && has(allForms, a))
                    }
                    locked={(a) => lockOf(s, a)}
                    onToggle={(a, on) => onChange(togglePermission(permissions, s, a, on))}
                    ownable={(a) => owned && !all && (s.owned ?? false) && ownActions.includes(a)}
                    reach={(a) => reachAt(s, a)}
                    inheritedReach={(a) => inheritedReach(s, a)}
                    ceiling={(a) => ceiling?.(s, a) ?? 'all'}
                    onReach={(a, r) => onChange(setReach(permissions, s, a, r))}
                    warnings={owned && !all && s.owned ? reachWarnings((a) => reachAt(s, a), s) : []}
                    emphasis={s.name === everyCollection || s.name === allForms}
                    disclosure={
                        unfolds(s) ? (
                            <button
                                type="button"
                                aria-expanded={isOpen}
                                aria-controls={`fields-${s.name}`}
                                onClick={() =>
                                    setOpen((o) =>
                                        o.includes(s.name) ? o.filter((n) => n !== s.name) : [...o, s.name],
                                    )
                                }
                                className="mt-0.5 inline-flex items-center gap-0.5 rounded text-[12px] text-muted hover:text-fg key-visible:outline-2 key-visible:outline-accent"
                            >
                                <ChevronRight
                                    className={`size-3.5 transition-transform ${isOpen ? 'rotate-90 rtl:-rotate-90' : ''}`}
                                    aria-hidden
                                />
                                {limited > 0 ? t('roles.fields.limited', { count: limited }) : t('roles.fields.toggle')}
                            </button>
                        ) : undefined
                    }
                />
                {isOpen && fields && (
                    <tr id={`fields-${s.name}`}>
                        <td colSpan={matrixActions.length + 1} className="bg-raised/40 px-0 py-2">
                            <FieldRows
                                subject={s}
                                options={fields}
                                disabled={disabled}
                                creates={grants(s, 'create')}
                                writes={grants(s, 'create') || grants(s, 'update')}
                                reads={grants(s, 'read')}
                            />
                        </td>
                    </tr>
                )}
            </Fragment>
        );
    };
    return (
        <div className="-mx-4 overflow-x-auto sm:-mx-5">
            <table
                aria-labelledby={labelledBy}
                className={`w-full text-[13px] [&_tr>*:first-child]:ps-4 sm:[&_tr>*:first-child]:ps-5 [&_tr>*:last-child]:pe-4 sm:[&_tr>*:last-child]:pe-5 ${pinFirst} ${all ? 'opacity-50' : ''}`}
            >
                <thead>
                    <tr className="border-b border-line bg-raised text-start text-[12px] text-muted">
                        <th scope="col" className="px-3 py-2 font-medium">
                            <span className="sr-only">{t('roles.subject')}</span>
                        </th>
                        {matrixActions.map((a) => (
                            <th key={a} scope="col" className="w-16 px-1.5 py-2 text-center leading-tight font-medium">
                                {t(`roles.action.${a}`)}
                            </th>
                        ))}
                    </tr>
                </thead>
                <tbody className="divide-y divide-line">
                    {content.length > 0 && <GroupRow label={t('roles.groupContent')} />}
                    {content.map(row)}
                    {system.length > 0 && <GroupRow label={t('roles.groupSystem')} />}
                    {system.map(row)}
                    {submissions.length > 0 && <GroupRow label={t('roles.groupSubmissions')} />}
                    {submissions.map(row)}
                    {actionRows.length > 0 && <GroupRow label={t('roles.groupActions')} />}
                    {actionRows.map((s) => (
                        <RunRow
                            key={s.name}
                            subject={s}
                            disabled={disabled || all}
                            checked={all || (permissions[s.name]?.includes('run') ?? false)}
                            inherited={
                                !all && s.name !== everyAction && (permissions[everyAction]?.includes('run') ?? false)
                            }
                            locked={locked?.(s, 'run') ?? null}
                            onToggle={(on) => onChange(toggleRun(permissions, s.name, on))}
                        />
                    ))}
                </tbody>
            </table>
            {aiRows.length > 0 && (
                <table
                    aria-labelledby={labelledBy}
                    className={`mt-2 w-full text-[13px] [&_tr>*:first-child]:ps-4 sm:[&_tr>*:first-child]:ps-5 [&_tr>*:last-child]:pe-4 sm:[&_tr>*:last-child]:pe-5`}
                >
                    <tbody className="divide-y divide-line">
                        <GroupRow label={t('roles.groupAI')} />
                        {aiRows.map((s) => (
                            <RunRow
                                key={s.name}
                                subject={s}
                                action="use"
                                disabled={disabled}
                                checked={permissions[s.name]?.includes('use') ?? false}
                                inherited={false}
                                locked={locked?.(s, 'use') ?? null}
                                note={t('roles.aiHelp')}
                                onToggle={(on) => onChange(toggleUse(permissions, s.name, on))}
                            />
                        ))}
                    </tbody>
                </table>
            )}
        </div>
    );
}

// toggleUse gives or takes use on AI in the editor (ADR 0053).
export function toggleUse(perms: Permissions, subject: string, on: boolean): Permissions {
    const next = { ...perms };
    if (on) {
        next[subject] = ['use'];
    } else {
        delete next[subject];
    }
    return next;
}

// The subjects' column stays in view while a narrow matrix scrolls
// sideways (its cells need a background to cover what passes under them).
const pinFirst = [
    '[&>thead>tr>th:first-child]:sticky [&>thead>tr>th:first-child]:start-0 [&>thead>tr>th:first-child]:z-[1] [&>thead>tr>th:first-child]:bg-raised',
    '[&>tbody>tr>th:first-child:not([colspan])]:sticky [&>tbody>tr>th:first-child:not([colspan])]:start-0',
    '[&>tbody>tr>th:first-child:not([colspan])]:z-[1] [&>tbody>tr>th:first-child:not([colspan])]:bg-surface',
].join(' ');

function GroupRow({ label }: { label: string }) {
    return (
        <tr>
            <th
                colSpan={matrixActions.length + 1}
                scope="colgroup"
                className="bg-raised/60 px-3 pt-3 pb-1 text-start text-[11px] font-medium tracking-wide text-subtle uppercase"
            >
                {label}
            </th>
        </tr>
    );
}

function PermissionRow({
    subject,
    disabled,
    checked,
    inherited,
    locked,
    onToggle,
    ownable,
    reach,
    inheritedReach,
    ceiling,
    onReach,
    warnings,
    emphasis = false,
    disclosure,
}: {
    subject: Subject;
    disabled: boolean;
    checked: (a: Action) => boolean;
    inherited: (a: Action) => boolean;
    // locked returns why the action cannot be given here, or null.
    locked: (a: Action) => string | null;
    onToggle: (a: Action, on: boolean) => void;
    // ownable says the cell is a choice of none, own and all (ADR 0043);
    // reach is what it holds, inheritedReach what "Every collection" gives
    // it, ceiling the most it may hold.
    ownable: (a: Action) => boolean;
    reach: (a: Action) => Reach;
    inheritedReach: (a: Action) => Reach;
    ceiling: (a: Action) => Reach;
    onReach: (a: Action, r: Reach) => void;
    warnings: string[];
    emphasis?: boolean;
    // The button that unfolds the collection's fields (ADR 0043).
    disclosure?: React.ReactNode;
}) {
    const warningsID = `own-warnings-${subject.name}`.replace(/[^a-zA-Z0-9_-]/g, '-');
    return (
        <tr className="hover:bg-hover/50">
            <th scope="row" className={`px-3 py-2 text-start ${emphasis ? 'font-semibold' : 'font-normal'}`}>
                {subject.label}
                {disclosure && <div>{disclosure}</div>}
                {warnings.length > 0 && (
                    <div id={warningsID}>
                        {warnings.map((note) => (
                            <p
                                key={note}
                                className="mt-0.5 flex items-start gap-1 text-[12px] font-normal text-warning"
                            >
                                <TriangleAlert className="mt-0.5 size-3 shrink-0" aria-hidden />
                                {note}
                            </p>
                        ))}
                    </div>
                )}
            </th>
            {matrixActions.map((a) => {
                const lock = locked(a);
                if (lock === null && ownable(a)) {
                    return (
                        <td key={a} className="px-1.5 py-2 text-center">
                            <ReachCell
                                action={a}
                                subject={subject}
                                value={reach(a)}
                                from={inheritedReach(a)}
                                ceiling={ceiling(a)}
                                disabled={disabled}
                                describedBy={warnings.length > 0 ? warningsID : undefined}
                                onChange={(r) => onReach(a, r)}
                            />
                        </td>
                    );
                }
                // A locked cell shows nothing granted, even when "Every
                // collection" or full access would grant it, because the
                // action means nothing there.
                const from = lock === null && inherited(a);
                return (
                    <td key={a} className="px-1.5 py-2 text-center">
                        <input
                            type="checkbox"
                            aria-label={t('roles.cellLabel', {
                                action: t(`roles.action.${a}`),
                                subject: subject.label,
                            })}
                            title={
                                lock ??
                                (from
                                    ? subject.group === 'submissions'
                                        ? t('roles.grantedByAllForms')
                                        : t('roles.grantedByEvery')
                                    : undefined)
                            }
                            checked={lock === null && (checked(a) || from)}
                            disabled={disabled || from || lock !== null}
                            onChange={(e) => onToggle(a, e.target.checked)}
                            className={`size-4 accent-[var(--accent)] ${lock !== null ? 'disabled:opacity-25' : 'disabled:opacity-60'}`}
                        />
                    </td>
                );
            })}
        </tr>
    );
}

// RunRow is a record action's row (ADR 0050): one checkbox, Run, across
// the columns, since none of the others applies to an action.
function RunRow({
    subject,
    action = 'run',
    disabled,
    checked,
    inherited,
    locked,
    note,
    onToggle,
}: {
    subject: Subject;
    // The one action the row holds: run for a record action, use for AI.
    action?: 'run' | 'use';
    disabled: boolean;
    checked: boolean;
    inherited: boolean;
    locked: string | null;
    // A line after the checkbox that explains the row.
    note?: string;
    onToggle: (on: boolean) => void;
}) {
    const id = `${action}-${subject.name}`.replace(/[^a-zA-Z0-9_-]/g, '-');
    return (
        <tr className="hover:bg-hover/50">
            <th
                scope="row"
                className={`px-3 py-2 text-start ${subject.name === everyAction ? 'font-semibold' : 'font-normal'}`}
            >
                {subject.label}
            </th>
            <td colSpan={matrixActions.length} className="px-1.5 py-2">
                {/* One flex row, so the note sits on the checkbox's centre line, not its baseline. */}
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <label htmlFor={id} className="inline-flex items-center gap-2 text-[13px]">
                        <input
                            id={id}
                            type="checkbox"
                            aria-label={t('roles.cellLabel', {
                                action: t(`roles.action.${action}`),
                                subject: subject.label,
                            })}
                            title={locked ?? (inherited ? t('roles.grantedByEveryAction') : undefined)}
                            checked={locked === null && (checked || inherited)}
                            disabled={disabled || inherited || locked !== null}
                            onChange={(e) => onToggle(e.target.checked)}
                            className={`size-4 accent-[var(--accent)] ${locked !== null ? 'disabled:opacity-25' : 'disabled:opacity-60'}`}
                        />
                        <span aria-hidden className="text-muted">
                            {t(`roles.action.${action}`)}
                        </span>
                    </label>
                    {note && <span className="text-[12px] text-subtle">{note}</span>}
                </div>
            </td>
        </tr>
    );
}

const reachLabels: Record<Reach, () => string> = {
    none: () => t('roles.own.none'),
    own: () => t('roles.own.own'),
    all: () => t('roles.own.all'),
};

// ReachCell is one cell of an action that may be given for own records
// (ADR 0043, section 5): a native select of none, own and all, labelled
// "Edit Articles", so keyboards and screen readers get it for free. What
// "Every collection" gives cannot be taken away here, and a token's cell
// cannot go past its role. The read view shows a check, "Own" or nothing.
function ReachCell({
    action,
    subject,
    value,
    from,
    ceiling,
    disabled,
    describedBy,
    onChange,
}: {
    action: Action;
    subject: Subject;
    value: Reach;
    from: Reach;
    ceiling: Reach;
    disabled: boolean;
    describedBy?: string;
    onChange: (r: Reach) => void;
}) {
    const label = t('roles.cellLabel', { action: t(`roles.action.${action}`), subject: subject.label });
    if (disabled) {
        return (
            <span className="inline-flex items-center text-[12px] text-muted">
                {value === 'all' && <Check className="size-4 text-fg" aria-hidden />}
                {value === 'own' && <span aria-hidden>{t('roles.own.own')}</span>}
                <span className="sr-only">{t('roles.own.cellRead', { cell: label, reach: reachLabels[value]() })}</span>
            </span>
        );
    }
    const title = from !== 'none' ? t('roles.own.fromEvery', { reach: reachLabels[from]().toLowerCase() }) : undefined;
    return (
        <select
            aria-label={label}
            aria-describedby={describedBy}
            title={title}
            value={value}
            onChange={(e) => onChange(e.target.value as Reach)}
            className={`${compactSelectClass} w-[5.5rem] text-[12px]`}
        >
            {(['none', 'own', 'all'] as Reach[]).map((r) => (
                <option
                    key={r}
                    value={r}
                    disabled={reachRank[r] < reachRank[from] || reachRank[r] > reachRank[ceiling]}
                >
                    {reachLabels[r]()}
                </option>
            ))}
        </select>
    );
}

const fieldStates: { state: FieldState | null; label: () => string }[] = [
    { state: null, label: () => t('roles.fields.editable') },
    { state: 'read', label: () => t('roles.fields.readOnly') },
    { state: 'hidden', label: () => t('roles.fields.hidden') },
];

// FieldRows is a collection's fields in the roles matrix (ADR 0043, section
// 5): one row per field in form order, sub-fields indented, each with a
// radio group (Editable, Read-only, Hidden), and the warnings that apply
// beside the rule.
function FieldRows({
    subject,
    options,
    disabled,
    creates,
    writes,
    reads,
}: {
    subject: Subject;
    options: FieldOptions;
    disabled: boolean;
    creates: boolean;
    writes: boolean;
    reads: boolean;
}) {
    const rules = options.rules[subject.name] ?? {};
    const list = subject.fields ?? [];
    const labelOf = (path: string) => list.find((f) => f.path === path)?.label ?? path;
    // The state a path gets from its own rule or a rule on its list.
    const stateOf = (f: MatrixField): FieldState | null => {
        const own = rules[f.path];
        const outer = f.depth > 0 ? rules[f.path.split('.')[0] ?? ''] : undefined;
        if (outer === 'hidden' || own === 'hidden') {
            return 'hidden';
        }
        return own ?? outer ?? null;
    };
    const warnings = (f: MatrixField, state: FieldState | null): string[] => {
        const out: string[] = [];
        if (state === null) {
            return out;
        }
        if (f.required && (f.depth === 0 ? creates : writes) && !options.isPublic) {
            out.push(t('roles.fields.warnRequired', { field: f.label, collection: subject.label }));
        }
        if (state === 'hidden' && !options.isPublic && options.publicReads(subject.name, f.path)) {
            out.push(t('roles.fields.warnPublic', { field: f.label }));
        }
        if (state === 'hidden') {
            const shown = (f.namedBy ?? []).filter((name) => rules[name] !== 'hidden');
            if (shown.length > 0) {
                out.push(t('roles.fields.warnRule', { field: f.label, other: labelOf(shown[0] ?? '') }));
            }
        }
        return out;
    };
    return (
        <div>
            {!reads && <p className="px-4 pb-2 text-[12px] text-muted sm:px-5">{t('roles.fields.noRead')}</p>}
            <table className="w-full text-[13px]">
                <caption className="sr-only">{t('roles.fields.caption', { collection: subject.label })}</caption>
                <thead>
                    <tr className="text-start text-[12px] text-muted">
                        <th scope="col" className="px-4 py-1 font-medium sm:px-5">
                            {t('roles.fields.field')}
                        </th>
                        <th scope="col" className="px-3 py-1 font-medium">
                            {t('roles.fields.state')}
                        </th>
                    </tr>
                </thead>
                <tbody>
                    {list.map((f) => {
                        const state = stateOf(f);
                        const inheritedFromList = f.depth > 0 && rules[f.path] === undefined && state !== null;
                        const id = `field-rule-${subject.name}-${f.path}`.replace(/[^a-zA-Z0-9_-]/g, '-');
                        const notes = warnings(f, rules[f.path] ?? null);
                        return (
                            <tr key={f.path} className="align-top">
                                <th
                                    scope="row"
                                    className={`py-1.5 pe-3 text-start font-normal ${f.depth > 0 ? 'ps-9 sm:ps-10' : 'ps-4 sm:ps-5'}`}
                                >
                                    <span id={`${id}-label`}>{f.label}</span>
                                    {notes.map((note) => (
                                        <p
                                            key={note}
                                            className="mt-0.5 flex items-start gap-1 text-[12px] text-warning"
                                        >
                                            <TriangleAlert className="mt-0.5 size-3 shrink-0" aria-hidden />
                                            {note}
                                        </p>
                                    ))}
                                    {inheritedFromList && (
                                        <p className="mt-0.5 text-[12px] text-subtle">{t('roles.fields.fromList')}</p>
                                    )}
                                </th>
                                <td className="px-3 py-1.5">
                                    <div
                                        role="radiogroup"
                                        aria-labelledby={`${id}-label`}
                                        className="flex flex-wrap gap-x-4 gap-y-1"
                                    >
                                        {fieldStates.map((o) => {
                                            // Why an option is not offered: its
                                            // description, and its title.
                                            const lock =
                                                o.state === 'hidden' && f.neverHidden
                                                    ? t('roles.fields.neverHidden', { field: f.label })
                                                    : o.state === 'read' && options.isPublic
                                                      ? t('roles.fields.publicReadOnly')
                                                      : null;
                                            return (
                                                <label
                                                    key={o.state ?? 'editable'}
                                                    title={lock ?? undefined}
                                                    className={`inline-flex items-center gap-1.5 ${lock ? 'text-subtle' : ''}`}
                                                >
                                                    <input
                                                        type="radio"
                                                        name={id}
                                                        className="size-3.5 accent-[var(--accent)]"
                                                        checked={(rules[f.path] ?? null) === o.state}
                                                        disabled={disabled || lock !== null}
                                                        aria-describedby={lock ? `${id}-${o.state}-why` : undefined}
                                                        onChange={() =>
                                                            options.onChange(
                                                                setFieldState(
                                                                    options.rules,
                                                                    subject.name,
                                                                    f.path,
                                                                    o.state,
                                                                ),
                                                            )
                                                        }
                                                    />
                                                    {o.label()}
                                                </label>
                                            );
                                        })}
                                        {f.neverHidden && (
                                            <span id={`${id}-hidden-why`} className="sr-only">
                                                {t('roles.fields.neverHidden', { field: f.label })}
                                            </span>
                                        )}
                                        {options.isPublic && (
                                            <span id={`${id}-read-why`} className="sr-only">
                                                {t('roles.fields.publicReadOnly')}
                                            </span>
                                        )}
                                    </div>
                                </td>
                            </tr>
                        );
                    })}
                </tbody>
            </table>
        </div>
    );
}
