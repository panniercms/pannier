import { Check, ChevronsUpDown, X } from 'lucide-react';
import { useEffect, useId, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';

import { t } from '@/lib/i18n';
import { announce } from '@/lib/navigation';
import type { FieldMeta, Value } from '@/types';

import type { FieldInputProps } from './FieldInput';
import { usePopover } from './RecordPicker';
import { PrivateHint, describedBy } from './ui';

// A multi-select (ADR 0041): several of a field's options, kept in the
// options' order. Up to manyAt options show as checkboxes, all in view;
// more go in a combobox that filters them as you type, with the chosen
// ones as chips (the WAI-ARIA combobox pattern with a multi-selectable
// listbox).

// manyAt is the most options shown as checkboxes.
export const manyAt = 7;

// optionLabel is how an option reads: its label from the application's
// translations, else the value made readable (readableOption).
export function optionLabel(field: Pick<FieldMeta, 'optionLabels'>, option: string): string {
    return field.optionLabels?.[option] ?? readableOption(option);
}

// readableOption writes a value without a label as a label: "checked_in"
// reads "Checked in", "beginners" "Beginners". A value with a capital
// letter in it ("TypeScript", "iOS") is written as the developer wrote it.
export function readableOption(option: string): string {
    if (/\p{Lu}/u.test(option)) {
        return option;
    }
    const words = option.replace(/_+/g, ' ').trim();
    return words.charAt(0).toLocaleUpperCase() + words.slice(1);
}

// chosenOf reads a multi-select's value: the options it holds, in the
// options' order.
export function chosenOf(field: Pick<FieldMeta, 'options'>, value: Value): string[] {
    const held = Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [];
    return (field.options ?? []).filter((o) => held.includes(o));
}

// toggled returns chosen with option added or taken out, in the options'
// order.
export function toggled(options: string[], chosen: string[], option: string): string[] {
    const on = !chosen.includes(option);
    return options.filter((o) => (o === option ? on : chosen.includes(o)));
}

// limitHint says how many options, or documents of a many-to-many field,
// may be chosen, or '' for any number.
export function limitHint(field: Pick<FieldMeta, 'minItems' | 'maxItems'>): string {
    const min = field.minItems ?? 0;
    const max = field.maxItems ?? 0;
    if (min > 0 && max > 0) {
        return t('field.chooseBetween', { min, max });
    }
    if (max > 0) {
        return t('field.chooseUpTo', { count: max });
    }
    if (min > 0) {
        return t('field.chooseAtLeast', { count: min });
    }
    return '';
}

export default function MultiSelectInput(props: FieldInputProps) {
    const { field } = props;
    if ((field.options ?? []).length <= manyAt) {
        return <Checkboxes {...props} />;
    }
    return <Combobox {...props} />;
}

// Label is the field's name, with the marks a label has (ui.Field).
function Label({ props }: { props: FieldInputProps }) {
    const { field } = props;
    return (
        <>
            {field.label}
            {field.required && (
                <>
                    <span className="text-danger" aria-hidden="true">
                        *
                    </span>
                    <span className="sr-only">{t('ui.required')}</span>
                </>
            )}
            {field.private && <PrivateHint />}
            {props.labelHint}
        </>
    );
}

// Notes are the field's help, how many it takes and its error, which its
// inputs are described by.
function Notes({ props, id, at }: { props: FieldInputProps; id: string; at: 'help' | 'end' }) {
    const { field, error } = props;
    const limit = limitHint(field);
    if (at === 'help') {
        return field.help ? (
            <p id={`${id}-help`} className="-mt-0.5 text-[13px] text-muted">
                {field.help}
            </p>
        ) : null;
    }
    return (
        <>
            {limit && (
                <p id={`${id}-limit`} className="text-[12px] text-muted">
                    {limit}
                </p>
            )}
            {error && (
                <p id={`${id}-error`} className="text-[13px] text-danger">
                    {error}
                </p>
            )}
        </>
    );
}

function described(id: string, field: FieldMeta, error?: string): string | undefined {
    return (
        [describedBy(id, field.help, error), limitHint(field) && `${id}-limit`].filter(Boolean).join(' ') || undefined
    );
}

// Checkboxes shows every option, ticked or not. Once the most it takes are
// ticked, the others are disabled until one is unticked; the limit is
// written under them.
function Checkboxes(props: FieldInputProps) {
    const { field, value, onChange, disabled, error, content } = props;
    const id = `field-${field.name}`;
    const options = field.options ?? [];
    const chosen = chosenOf(field, value);
    const full = (field.maxItems ?? 0) > 0 && chosen.length >= (field.maxItems ?? 0);
    return (
        <fieldset className="space-y-1.5" aria-describedby={described(id, field, error)}>
            <legend className="mb-1.5 flex items-baseline gap-1 text-[13px] font-medium">
                <Label props={props} />
            </legend>
            <Notes props={props} id={id} at="help" />
            <div className="flex flex-wrap gap-x-4 gap-y-1" lang={content?.lang} dir={content?.dir}>
                {options.map((option, i) => {
                    const on = chosen.includes(option);
                    return (
                        <label
                            key={option}
                            className={`flex min-h-7 items-center gap-2 text-[13px] ${
                                disabled || (full && !on) ? 'cursor-not-allowed text-muted' : 'cursor-pointer'
                            }`}
                        >
                            <input
                                // The first box has the field's ID, so a link to
                                // the field (the save bar's errors) lands on it.
                                id={i === 0 ? id : `${id}-${i}`}
                                type="checkbox"
                                name={field.name}
                                value={option}
                                className="size-4 shrink-0 rounded accent-[var(--accent)]"
                                checked={on}
                                disabled={disabled || (full && !on)}
                                aria-invalid={error ? true : undefined}
                                onChange={() => {
                                    const next = toggled(options, chosen, option);
                                    onChange(next.length === 0 ? null : next);
                                }}
                            />
                            <span>{optionLabel(field, option)}</span>
                        </label>
                    );
                })}
            </div>
            <Notes props={props} id={id} at="end" />
        </fieldset>
    );
}

// Combobox filters the options by what is typed; Enter or a click chooses
// or unchooses the active one and keeps the list open for the next. The
// chosen options are chips before the input, each with a button that
// takes it out; Backspace in the empty input takes out the last.
function Combobox(props: FieldInputProps) {
    const { field, value, onChange, disabled, error, content } = props;
    const id = `field-${field.name}`;
    const listId = useId();
    const options = field.options ?? [];
    const chosen = chosenOf(field, value);
    const max = field.maxItems ?? 0;
    const full = max > 0 && chosen.length >= max;
    const { open, setOpen, box } = usePopover();
    const [query, setQuery] = useState('');
    const [active, setActive] = useState(0);
    const input = useRef<HTMLInputElement>(null);
    const list = useRef<HTMLUListElement>(null);

    const q = query.trim().toLowerCase();
    const shown = q === '' ? options : options.filter((o) => `${optionLabel(field, o)} ${o}`.toLowerCase().includes(q));
    const current = shown[Math.min(active, shown.length - 1)];

    useEffect(() => setActive(0), [q]);
    useEffect(() => {
        list.current?.querySelector('[data-active=true]')?.scrollIntoView({ block: 'nearest' });
    }, [active, open]);

    const labelOf = (o: string) => optionLabel(field, o);

    function choose(option: string) {
        const on = chosen.includes(option);
        if (!on && full) {
            return;
        }
        const next = toggled(options, chosen, option);
        onChange(next.length === 0 ? null : next);
        announce(on ? t('field.removed', { title: labelOf(option) }) : t('field.added', { title: labelOf(option) }));
    }

    // Taking a chip out keeps focus where it was: on the next chip's
    // button, else the previous one's, else the input (WCAG 2.4.3).
    function remove(option: string) {
        const at = chosen.indexOf(option);
        const after = chosen[at + 1] ?? chosen[at - 1];
        const next = chosen.filter((o) => o !== option);
        onChange(next.length === 0 ? null : next);
        announce(t('field.removed', { title: labelOf(option) }));
        requestAnimationFrame(() => {
            const target = after ? window.document.getElementById(`${id}-chip-${options.indexOf(after)}`) : null;
            (target ?? input.current)?.focus();
        });
    }

    function onKeyDown(e: ReactKeyboardEvent<HTMLInputElement>) {
        switch (e.key) {
            case 'ArrowDown':
            case 'ArrowUp': {
                e.preventDefault();
                if (!open) {
                    setOpen(true);
                    setActive(e.key === 'ArrowDown' ? 0 : Math.max(shown.length - 1, 0));
                    return;
                }
                if (shown.length > 0) {
                    const step = e.key === 'ArrowDown' ? 1 : -1;
                    setActive((a) => (Math.min(a, shown.length - 1) + step + shown.length) % shown.length);
                }
                return;
            }
            case 'Home':
            case 'End':
                if (open && query === '' && shown.length > 0) {
                    e.preventDefault();
                    setActive(e.key === 'Home' ? 0 : shown.length - 1);
                }
                return;
            case 'Enter':
                if (open && current !== undefined) {
                    e.preventDefault();
                    choose(current);
                }
                return;
            case 'Escape':
                if (open) {
                    e.preventDefault();
                    e.stopPropagation();
                    setOpen(false);
                } else if (query !== '') {
                    e.preventDefault();
                    setQuery('');
                }
                return;
            case 'Backspace': {
                const last = chosen[chosen.length - 1];
                if (query === '' && last !== undefined) {
                    e.preventDefault();
                    const next = chosen.slice(0, -1);
                    onChange(next.length === 0 ? null : next);
                    announce(t('field.removed', { title: labelOf(last) }));
                }
                return;
            }
            case 'Tab':
                setOpen(false);
        }
    }

    return (
        <div className="space-y-1.5">
            <label id={`${id}-label`} htmlFor={id} className="flex items-baseline gap-1 text-[13px] font-medium">
                <Label props={props} />
            </label>
            <Notes props={props} id={id} at="help" />
            <div ref={box} className="relative">
                <div
                    onMouseDown={(e) => {
                        // A click anywhere in the box but a chip's button
                        // goes to the input and opens the list.
                        if (disabled || (e.target as HTMLElement).closest('button')) {
                            return;
                        }
                        e.preventDefault();
                        input.current?.focus();
                        setOpen(true);
                    }}
                    className={`flex min-h-[34px] w-full flex-wrap items-center gap-1 rounded-md py-1 pe-8 ps-1.5 shadow-xs ring-1 ring-line-field focus-within:ring-1 focus-within:ring-subtle key-focus-within:ring-2 key-focus-within:ring-accent ${
                        error ? 'ring-danger' : ''
                    } ${disabled ? 'bg-raised' : 'cursor-text bg-surface'}`}
                >
                    {chosen.length > 0 && (
                        <ul aria-label={t('field.chosen', { label: field.label })} className="contents">
                            {chosen.map((option) => {
                                return (
                                    <li
                                        key={option}
                                        lang={content?.lang}
                                        dir={content?.dir}
                                        className="inline-flex h-6 max-w-full items-center gap-0.5 rounded bg-hover ps-1.5 text-[12px] font-medium text-fg ring-1 ring-line"
                                    >
                                        <span className="truncate">{labelOf(option)}</span>
                                        {!disabled && (
                                            <button
                                                id={`${id}-chip-${options.indexOf(option)}`}
                                                type="button"
                                                onClick={() => remove(option)}
                                                aria-label={t('field.removeItem', { title: labelOf(option) })}
                                                title={t('field.removeItem', { title: labelOf(option) })}
                                                className="grid size-6 shrink-0 place-items-center rounded-e text-subtle hover:text-fg"
                                            >
                                                <X className="size-3" aria-hidden />
                                            </button>
                                        )}
                                    </li>
                                );
                            })}
                        </ul>
                    )}
                    <input
                        ref={input}
                        id={id}
                        type="text"
                        role="combobox"
                        autoComplete="off"
                        disabled={disabled}
                        aria-expanded={open}
                        aria-controls={listId}
                        aria-autocomplete="list"
                        aria-activedescendant={
                            open && current !== undefined ? `${listId}-${options.indexOf(current)}` : undefined
                        }
                        aria-labelledby={`${id}-label`}
                        aria-describedby={described(id, field, error)}
                        aria-invalid={error ? true : undefined}
                        aria-required={field.required || undefined}
                        placeholder={
                            chosen.length === 0
                                ? t('field.optionsPlaceholder', { label: field.label.toLowerCase() })
                                : ''
                        }
                        value={query}
                        onChange={(e) => {
                            setQuery(e.target.value);
                            setOpen(true);
                        }}
                        onKeyDown={onKeyDown}
                        className="h-6 min-w-[8ch] flex-1 border-0 bg-transparent px-1 text-[14px] text-fg placeholder:text-subtle focus:outline-none disabled:text-muted"
                    />
                </div>
                <ChevronsUpDown
                    className="pointer-events-none absolute top-[9px] end-2.5 size-4 text-subtle"
                    aria-hidden
                />
                {/* The list stays in the page while closed, so the input's
                    aria-controls names an element that exists. */}
                <ul
                    ref={list}
                    id={listId}
                    role="listbox"
                    aria-multiselectable="true"
                    aria-labelledby={`${id}-label`}
                    hidden={!open}
                    lang={content?.lang}
                    dir={content?.dir}
                    className="scrollbar-thin animate-pop absolute top-full end-0 start-0 z-40 mt-1 max-h-64 overflow-y-auto rounded-lg border border-line bg-surface p-1 shadow-pop"
                >
                    {shown.map((option, i) => {
                        const on = chosen.includes(option);
                        const off = full && !on;
                        const isActive = option === current;
                        return (
                            <li
                                key={option}
                                id={`${listId}-${options.indexOf(option)}`}
                                role="option"
                                aria-selected={on}
                                aria-disabled={off || undefined}
                                data-active={isActive}
                                onMouseDown={(e) => e.preventDefault()}
                                onMouseEnter={() => setActive(i)}
                                onClick={() => choose(option)}
                                className={`flex min-h-8 items-center gap-2 rounded-md px-2 text-[13px] ${
                                    isActive ? 'bg-hover' : ''
                                } ${off ? 'cursor-not-allowed text-subtle' : 'cursor-pointer'}`}
                            >
                                <span
                                    aria-hidden
                                    className={`grid size-4 shrink-0 place-items-center rounded ring-1 ${
                                        on ? 'bg-accent text-accent-fg ring-accent' : 'ring-line-field'
                                    }`}
                                >
                                    {on && <Check className="size-3" strokeWidth={3} />}
                                </span>
                                <span className="min-w-0 flex-1 truncate">{labelOf(option)}</span>
                            </li>
                        );
                    })}
                    {shown.length === 0 && (
                        <li role="presentation" className="px-2 py-3 text-center text-[13px] text-muted">
                            {t('field.optionsNoMatch')}
                        </li>
                    )}
                </ul>
            </div>
            <Notes props={props} id={id} at="end" />
        </div>
    );
}
