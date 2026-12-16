import { useId, useState, type FormEvent } from 'react';

import FieldInput from '@/components/FieldInput';
import { Button, Dialog, focusFirstInvalid, type MenuItem } from '@/components/ui';
import { actionIcon } from '@/lib/actionIcon';
import { t } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import type { ActionMeta, Value } from '@/types';

// Record actions (ADR 0050, section 3): the application's buttons on a
// collection's records, drawn with the admin's own patterns. The editor
// puts them in its main button and that button's menu, the table in each
// row's menu and, for those that take a selection, in its selection bar.
// One that asks first, or has a small form, opens ActionDialog; the rest
// run at once. Whatever happens is said in a toast, or in the dialog for
// the form's errors.

// actionItems are the menu items of actions: the others first, then the
// destructive ones after a separator, in the danger colour, as Delete is
// in the editor's menu. disabled says why an item cannot be chosen now,
// or null.
export function actionItems(
    actions: ActionMeta[],
    onSelect: (action: ActionMeta) => void,
    disabled: (action: ActionMeta) => string | null = () => null,
): (MenuItem | 'separator')[] {
    const item = (a: ActionMeta): MenuItem => {
        const why = disabled(a);
        return {
            label: a.label,
            icon: actionIcon(a.icon),
            danger: a.tone === 'danger',
            disabled: why !== null,
            hint: why ?? undefined,
            onSelect: () => onSelect(a),
        };
    };
    const calm = actions.filter((a) => a.tone !== 'danger').map(item);
    const danger = actions.filter((a) => a.tone === 'danger').map(item);
    return [...calm, ...(calm.length > 0 && danger.length > 0 ? (['separator'] as const) : []), ...danger];
}

// asks reports whether an action opens its dialog before it runs.
export function asks(action: ActionMeta): boolean {
    return action.confirm || action.fields.length > 0;
}

// The answer to a run: its message, or why it did not run, with the form's
// errors by field.
export interface ActionAnswer {
    ok: boolean;
    message: string;
    errors?: Record<string, string>;
}

// postAction sends a run to url and reads the answer.
export async function postAction(url: string, body: Record<string, unknown>): Promise<ActionAnswer> {
    try {
        const response = await fetch(url, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
            body: JSON.stringify(body),
        });
        const data = (await response.json().catch(() => ({}))) as {
            message?: string;
            errors?: Record<string, string[] | string>;
        };
        const errors: Record<string, string> = {};
        for (const [key, value] of Object.entries(data.errors ?? {})) {
            const first = Array.isArray(value) ? value[0] : value;
            if (first) {
                errors[key] = first;
            }
        }
        return { ok: response.ok, message: data.message ?? (response.ok ? '' : t('actions.failed')), errors };
    } catch {
        return { ok: false, message: t('actions.failed') };
    }
}

// buttonLabel is an action's label on the button that runs it: without the
// "…" that says the label opens a dialog first.
export function buttonLabel(action: ActionMeta): string {
    return action.label.replace(/\s*(…|\.\.\.)$/, '');
}

// ActionDialog asks before an action runs, with its confirmation and its
// small form, in the admin's dialog: focus starts in the form (or on the
// button that runs it), Escape cancels, and the form's errors show under
// their fields with focus moved to the first. onRun answers with the
// errors, or null when the run is done and the dialog may close.
export function ActionDialog({
    action,
    text,
    onClose,
    onRun,
}: {
    action: ActionMeta | null;
    // What it asks, such as "Cancel the stay of Ada?": the confirmation
    // filled in for one record, or a sentence of the admin's for a
    // selection.
    text: string;
    onClose: () => void;
    onRun: (input: Record<string, Value>) => Promise<Record<string, string> | null>;
}) {
    return (
        <Dialog open={action !== null} onClose={onClose} title={action ? buttonLabel(action) : ''}>
            {action && <ActionForm key={action.id} action={action} text={text} onClose={onClose} onRun={onRun} />}
        </Dialog>
    );
}

function ActionForm({
    action,
    text,
    onClose,
    onRun,
}: {
    action: ActionMeta;
    text: string;
    onClose: () => void;
    onRun: (input: Record<string, Value>) => Promise<Record<string, string> | null>;
}) {
    const id = useId();
    const [values, setValues] = useState<Record<string, Value>>(() =>
        Object.fromEntries(action.fields.map((f) => [f.name, f.default ?? (f.kind === 'boolean' ? false : null)])),
    );
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [busy, setBusy] = useState(false);
    const danger = action.tone === 'danger';

    async function submit(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const form = e.currentTarget;
        setBusy(true);
        const problems = await onRun(values);
        setBusy(false);
        if (problems) {
            setErrors(problems);
            requestAnimationFrame(() => focusFirstInvalid(form));
        }
    }

    return (
        <form onSubmit={(e) => void submit(e)} noValidate aria-labelledby={`${id}-title`}>
            <div className="space-y-4 p-5">
                <div className="space-y-2">
                    <h2 id={`${id}-title`} className="text-[15px] font-semibold">
                        {buttonLabel(action)}
                    </h2>
                    {text && <p className="text-[13px] text-muted">{text}</p>}
                </div>
                {action.fields.map((field) => (
                    <FieldInput
                        key={field.name}
                        // Its own ids, apart from the editor's fields behind it.
                        field={{ ...field, name: `action-${field.name}` }}
                        value={values[field.name] ?? null}
                        values={values}
                        error={errors[field.name]}
                        disabled={busy}
                        options={[]}
                        onChange={(value) => setValues((v) => ({ ...v, [field.name]: value }))}
                    />
                ))}
            </div>
            <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                <Button tone="secondary" onClick={onClose}>
                    {/* Beside a destructive action such as "Cancel booking",
                        "Cancel" would read as the action itself. */}
                    {danger ? t('actions.goBack') : t('common.cancel')}
                </Button>
                <Button
                    type="submit"
                    tone={danger ? 'danger' : 'primary'}
                    disabled={busy}
                    autoFocus={action.fields.length === 0}
                >
                    {buttonLabel(action)}
                </Button>
            </div>
        </form>
    );
}
