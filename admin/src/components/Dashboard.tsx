import { router } from '@inertiajs/react';
import { ArrowDown, ArrowUp, GripVertical, Plus, Settings2, Trash2, TriangleAlert } from 'lucide-react';
import { useEffect, useRef, useState, type DragEvent, type FormEvent, type KeyboardEvent } from 'react';

import {
    Button,
    compactSelectClass,
    ConfirmDialog,
    describedBy,
    Dialog,
    Field,
    IconButton,
    inputClass,
} from '@/components/ui';
import { Widget, type WidgetContext } from '@/components/Widgets';
import { isRtl } from '@/lib/direction';
import { t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type {
    CollectionSummary,
    DashboardLayout,
    DashboardRole,
    Placement,
    WidgetDef,
    WidgetResult,
    WidgetSetting,
    WidgetSize,
} from '@/types';

// The home dashboard (ADR 0047): widgets in a grid that follows the width
// of the page's column, not the window's, so it works beside the rail and
// in a narrow window alike:
//   - 56rem and wider: twelve columns. Small takes four (a third), medium
//     six (a half), wide eight (two thirds), full twelve.
//   - 42rem to 56rem (a tablet): two columns. Small and medium take one,
//     wide and full both.
//   - narrower (a phone): one column; every widget takes it all.
// Widgets keep the layout's order in every width, so the reading and tab
// order is the order on screen.
//
// Editing: Edit dashboard turns each widget into a frame with a grip to
// drag it, Move earlier and Move later buttons (also Alt and an arrow key
// on the focused frame), its size, its settings and Remove. Add widget
// opens the gallery. Done saves the layout; Cancel puts it back.
const grid = 'grid grid-cols-1 gap-4 @2xl:grid-cols-2 @4xl:grid-cols-12';
const spans: Record<WidgetSize, string> = {
    small: '@2xl:col-span-1 @4xl:col-span-4',
    medium: '@2xl:col-span-1 @4xl:col-span-6',
    wide: '@2xl:col-span-2 @4xl:col-span-8',
    full: '@2xl:col-span-2 @4xl:col-span-12',
};

export interface DashboardProps {
    layout: DashboardLayout;
    widgets: Record<string, WidgetResult>;
    gallery: WidgetDef[];
    collections: CollectionSummary[];
    canEditDefault: boolean;
    // The roles whose default may be edited, while editing a default.
    roles: DashboardRole[] | null;
    maxWidgets: number;
    editing: boolean;
    onEditing: (editing: boolean) => void;
}

export default function Dashboard({
    layout,
    widgets,
    gallery,
    collections,
    canEditDefault,
    roles,
    maxWidgets,
    editing,
    onEditing,
}: DashboardProps) {
    const paths = usePaths();
    const defs = new Map(gallery.map((d) => [d.id, d]));
    const titleOf = (p: Placement) => defs.get(p.widget)?.title ?? p.widget;
    const [draft, setDraft] = useState<Placement[]>(layout.widgets);
    const [announcement, setAnnouncement] = useState('');
    const [adding, setAdding] = useState(false);
    const [configuring, setConfiguring] = useState<{ placement: Placement; def: WidgetDef; isNew: boolean } | null>(
        null,
    );
    const [resetting, setResetting] = useState(false);
    const [saving, setSaving] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [drag, setDrag] = useState<{ id: string; over: number | null } | null>(null);
    const [armed, setArmed] = useState<string | null>(null);
    // Where focus goes after the next render: a frame, or one of its
    // buttons.
    const focusNext = useRef<{ id: string; control?: string } | null>(null);
    const isDefault = layout.editing === 'default';
    // The role whose default is edited; '' for the site's.
    const role = isDefault ? layout.role : '';
    const roleLabel = roles?.find((r) => r.name === role)?.label ?? role;
    const defaultURL = role ? `${paths.dashboardDefault}?role=${encodeURIComponent(role)}` : paths.dashboardDefault;
    const editingLabel = !isDefault
        ? t('dashboard.editingMine')
        : role
          ? t('dashboard.editingRoleDefault', { role: roleLabel })
          : t('dashboard.editingDefault');

    // A new layout from the server (saved, reset) replaces the draft.
    useEffect(() => {
        setDraft(layout.widgets);
    }, [layout]);

    useEffect(() => {
        const next = focusNext.current;
        if (!next) {
            return;
        }
        focusNext.current = null;
        const control = next.control
            ? document.querySelector<HTMLElement>(`[data-control="${next.id}:${next.control}"]`)
            : null;
        if (control && !(control as HTMLButtonElement).disabled) {
            control.focus();
            return;
        }
        document.getElementById(`frame-${next.id}`)?.focus();
    });

    function announce(text: string) {
        // Cleared first, so the same sentence twice is read twice.
        setAnnouncement('');
        requestAnimationFrame(() => setAnnouncement(text));
    }

    function move(from: number, to: number, control?: string) {
        if (to < 0 || to >= draft.length || from === to) {
            return;
        }
        const next = [...draft];
        const [item] = next.splice(from, 1);
        next.splice(to, 0, item);
        setDraft(next);
        focusNext.current = { id: item.id, control };
        announce(t('dashboard.moved', { title: titleOf(item), position: to + 1, total: next.length }));
    }

    function resize(index: number, size: WidgetSize) {
        const item = draft[index];
        setDraft(draft.map((p, i) => (i === index ? { ...p, size } : p)));
        announce(t('dashboard.resized', { title: titleOf(item), size: sizeLabel(size) }));
    }

    function remove(index: number) {
        const item = draft[index];
        const next = draft.filter((_, i) => i !== index);
        setDraft(next);
        const neighbour = next[index] ?? next[index - 1];
        if (neighbour) {
            focusNext.current = { id: neighbour.id };
        } else {
            requestAnimationFrame(() => document.getElementById('dashboard-add')?.focus());
        }
        announce(t('dashboard.removed', { title: titleOf(item) }));
    }

    function newID(def: WidgetDef): string {
        const taken = new Set(draft.map((p) => p.id));
        // A placement's ID has no dot: an application's "shop.orders" is
        // placed as "shop-orders".
        const base = def.id.replaceAll('.', '-');
        if (!def.multiple && !taken.has(base)) {
            return base;
        }
        let n = 1;
        while (taken.has(`${base}-${n}`)) {
            n++;
        }
        return `${base}-${n}`;
    }

    function defaults(def: WidgetDef): Record<string, string | number> {
        const out: Record<string, string | number> = {};
        for (const s of def.settings) {
            if (s.default !== null && s.default !== undefined) {
                out[s.name] = s.default;
            } else if (s.kind === 'choice' && s.required && s.options?.length) {
                out[s.name] = s.options[0].value;
            }
        }
        return out;
    }

    function add(def: WidgetDef) {
        const placement: Placement = { id: newID(def), widget: def.id, size: def.size, settings: defaults(def) };
        setAdding(false);
        // A widget with something to set opens its settings first.
        if (def.settings.length > 0) {
            setConfiguring({ placement, def, isNew: true });
            return;
        }
        place(placement);
    }

    function place(placement: Placement) {
        setDraft((d) => [...d, placement]);
        focusNext.current = { id: placement.id };
        announce(t('dashboard.added', { title: titleOf(placement) }));
    }

    function configure(placement: Placement, isNew: boolean) {
        setConfiguring(null);
        if (isNew) {
            place(placement);
            return;
        }
        setDraft((d) => d.map((p) => (p.id === placement.id ? placement : p)));
        focusNext.current = { id: placement.id, control: 'settings' };
    }

    function onFrameKey(e: KeyboardEvent<HTMLElement>, index: number) {
        if (!e.altKey || e.ctrlKey || e.metaKey) {
            return;
        }
        // A select uses Alt and the arrows to open itself.
        if ((e.target as HTMLElement).tagName === 'SELECT') {
            return;
        }
        const rtl = isRtl(e.currentTarget);
        const earlier = e.key === 'ArrowUp' || e.key === (rtl ? 'ArrowRight' : 'ArrowLeft');
        const later = e.key === 'ArrowDown' || e.key === (rtl ? 'ArrowLeft' : 'ArrowRight');
        if (!earlier && !later) {
            return;
        }
        e.preventDefault();
        const target =
            e.target === e.currentTarget ? undefined : (e.target as HTMLElement).dataset.control?.split(':')[1];
        move(index, earlier ? index - 1 : index + 1, target);
    }

    function onDragOver(e: DragEvent, index: number) {
        if (!drag) {
            return;
        }
        e.preventDefault();
        e.dataTransfer.dropEffect = 'move';
        if (drag.over !== index) {
            setDrag({ ...drag, over: index });
        }
    }

    function onDrop(e: DragEvent) {
        if (!drag) {
            return;
        }
        e.preventDefault();
        const from = draft.findIndex((p) => p.id === drag.id);
        if (from >= 0 && drag.over !== null) {
            move(from, drag.over);
        }
        setDrag(null);
        setArmed(null);
    }

    function cancel() {
        setDraft(layout.widgets);
        setErrors({});
        if (isDefault) {
            router.get(paths.home);
            return;
        }
        onEditing(false);
    }

    function done() {
        setSaving(true);
        setErrors({});
        const body = {
            version: layout.version,
            widgets: draft.map((p) => ({ id: p.id, widget: p.widget, size: p.size, settings: p.settings ?? {} })),
        };
        router.put(isDefault ? defaultURL : paths.dashboard, body, {
            preserveScroll: true,
            preserveState: 'errors',
            onError: (errs) => setErrors(errs as Record<string, string>),
            onSuccess: () => onEditing(false),
            onFinish: () => setSaving(false),
        });
    }

    function reset() {
        setResetting(false);
        router.delete(isDefault ? defaultURL : paths.dashboard, {
            preserveScroll: true,
            onSuccess: () => onEditing(false),
        });
    }

    const shown = editing ? draft : layout.widgets;
    const placed = new Set(draft.map((p) => p.widget));
    const errorList = Object.entries(errors);
    const canReset = !isDefault ? layout.source === 'user' : role ? layout.source === 'role' : layout.source === 'site';
    const resetLabel = !isDefault
        ? t('dashboard.reset')
        : role
          ? t('dashboard.resetRoleDefault')
          : t('dashboard.resetDefault');
    const context = (p: Placement): WidgetContext => ({ collections, title: titleOf(p), editing });

    return (
        <div className="space-y-4">
            <p className="sr-only" aria-live="polite" aria-atomic="true">
                {announcement}
            </p>
            {editing && (
                <div
                    role="region"
                    aria-label={editingLabel}
                    className="sticky top-0 z-10 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl bg-accent-soft px-4 py-3 shadow-card"
                >
                    <p className="min-w-0 flex-1 basis-60 text-[13px]">
                        <span className="font-semibold">{editingLabel}</span>{' '}
                        <span className="text-muted">
                            {!isDefault
                                ? t('dashboard.editingHint')
                                : role
                                  ? t('dashboard.editingRoleDefaultHint')
                                  : t('dashboard.editingDefaultHint')}
                        </span>
                    </p>
                    {isDefault && roles && (
                        <div className="flex items-center gap-2">
                            <label htmlFor="dashboard-role" className="text-[13px] font-medium">
                                {t('dashboard.defaultFor')}
                            </label>
                            {/* Another default is another page: what was not
                                saved is left behind, which the description says. */}
                            <select
                                id="dashboard-role"
                                value={role}
                                aria-describedby="dashboard-role-hint"
                                onChange={(e) =>
                                    router.get(
                                        paths.home,
                                        e.target.value
                                            ? { layout: 'default', role: e.target.value }
                                            : { layout: 'default' },
                                    )
                                }
                                className={compactSelectClass}
                            >
                                <option value="">{t('dashboard.defaultForEveryone')}</option>
                                {roles.map((r) => (
                                    <option key={r.name} value={r.name}>
                                        {r.label}
                                    </option>
                                ))}
                            </select>
                            <span id="dashboard-role-hint" className="sr-only">
                                {t('dashboard.defaultForChanged')}
                            </span>
                        </div>
                    )}
                    <div className="flex flex-wrap items-center gap-2">
                        <Button
                            id="dashboard-add"
                            tone="secondary"
                            onClick={() => setAdding(true)}
                            disabled={draft.length >= maxWidgets}
                        >
                            <Plus className="size-4" aria-hidden />
                            {t('dashboard.add')}
                        </Button>
                        {canReset && (
                            <Button tone="ghost" onClick={() => setResetting(true)}>
                                {resetLabel}
                            </Button>
                        )}
                        {!isDefault && canEditDefault && (
                            <Button tone="ghost" onClick={() => router.get(paths.home, { layout: 'default' })}>
                                {t('dashboard.editDefault')}
                            </Button>
                        )}
                        <Button tone="secondary" onClick={cancel}>
                            {t('common.cancel')}
                        </Button>
                        <Button onClick={done} disabled={saving}>
                            {t('dashboard.done')}
                        </Button>
                    </div>
                </div>
            )}
            {editing && errorList.length > 0 && (
                <div role="alert" className="space-y-1 rounded-xl bg-danger-soft px-4 py-3 text-[13px]">
                    <p className="flex items-center gap-2 font-medium text-danger">
                        <TriangleAlert className="size-4 shrink-0" aria-hidden />
                        {t('dashboard.notSaved')}
                    </p>
                    <ul className="list-disc ps-10">
                        {errorList.map(([key, message]) => (
                            <li key={key}>{message}</li>
                        ))}
                    </ul>
                </div>
            )}

            {shown.length === 0 ? (
                <div className="rounded-xl bg-surface px-4 py-8 text-center shadow-card">
                    <p className="text-[14px] font-medium">{t('dashboard.emptyTitle')}</p>
                    <p className="mt-1 text-[13px] text-muted">
                        {editing ? t('dashboard.emptyEditing') : t('dashboard.emptyBody')}
                    </p>
                </div>
            ) : (
                <div className="@container">
                    <ol aria-label={t('dashboard.widgets')} className={grid}>
                        {shown.map((p, i) => {
                            const def = defs.get(p.widget);
                            const result = editing && !(p.id in widgets) ? undefined : widgets[p.id];
                            const content = <Widget placement={p} result={result} context={context(p)} />;
                            if (!editing) {
                                return (
                                    <li key={p.id} className={`min-w-0 ${spans[p.size]}`}>
                                        {content}
                                    </li>
                                );
                            }
                            const title = titleOf(p);
                            const invalid = errorList.some(([key]) => key.startsWith(`widgets.${i}.`));
                            return (
                                <li
                                    key={p.id}
                                    className={`min-w-0 ${spans[p.size]}`}
                                    draggable={armed === p.id}
                                    onDragStart={(e) => {
                                        e.dataTransfer.effectAllowed = 'move';
                                        e.dataTransfer.setData('text/plain', title);
                                        setDrag({ id: p.id, over: null });
                                    }}
                                    onDragOver={(e) => onDragOver(e, i)}
                                    onDrop={onDrop}
                                    onDragEnd={() => {
                                        setDrag(null);
                                        setArmed(null);
                                    }}
                                >
                                    <div
                                        id={`frame-${p.id}`}
                                        role="group"
                                        tabIndex={0}
                                        aria-label={t('dashboard.frame', {
                                            title,
                                            position: i + 1,
                                            total: shown.length,
                                            size: sizeLabel(p.size),
                                        })}
                                        aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
                                        onKeyDown={(e) => onFrameKey(e, i)}
                                        className={`flex h-full flex-col rounded-xl bg-raised ring-2 transition-opacity key-visible:ring-accent focus-visible:outline-none ${
                                            invalid
                                                ? 'ring-danger'
                                                : drag && drag.over === i && drag.id !== p.id
                                                  ? 'ring-accent'
                                                  : 'ring-line-strong'
                                        } ${drag?.id === p.id ? 'opacity-50' : ''}`}
                                    >
                                        <div className="flex flex-wrap items-center gap-1 px-1.5 py-1.5">
                                            <span
                                                aria-hidden="true"
                                                title={t('dashboard.dragToMove')}
                                                onPointerDown={() => setArmed(p.id)}
                                                onPointerUp={() => setArmed(null)}
                                                className="grid h-8 w-5 shrink-0 cursor-grab place-items-center rounded text-subtle hover:text-fg active:cursor-grabbing"
                                            >
                                                <GripVertical className="size-4" />
                                            </span>
                                            {/* The card below shows the title; here it is only
                                                read out, so it is not shown twice. */}
                                            <span className="min-w-0 flex-1">
                                                <span className="sr-only">{title}</span>
                                            </span>
                                            <select
                                                aria-label={t('dashboard.sizeOf', { title })}
                                                value={p.size}
                                                onChange={(e) => resize(i, e.target.value as WidgetSize)}
                                                className={compactSelectClass}
                                            >
                                                {(def?.sizes ?? [p.size]).map((s) => (
                                                    <option key={s} value={s}>
                                                        {sizeLabel(s)}
                                                    </option>
                                                ))}
                                            </select>
                                            <IconButton
                                                icon={ArrowUp}
                                                label={t('dashboard.moveEarlier', { title })}
                                                data-control={`${p.id}:earlier`}
                                                disabled={i === 0}
                                                onClick={() => move(i, i - 1, 'earlier')}
                                            />
                                            <IconButton
                                                icon={ArrowDown}
                                                label={t('dashboard.moveLater', { title })}
                                                data-control={`${p.id}:later`}
                                                disabled={i === shown.length - 1}
                                                onClick={() => move(i, i + 1, 'later')}
                                            />
                                            {def && def.settings.length > 0 && (
                                                <IconButton
                                                    icon={Settings2}
                                                    label={t('dashboard.settingsOf', { title })}
                                                    data-control={`${p.id}:settings`}
                                                    onClick={() => setConfiguring({ placement: p, def, isNew: false })}
                                                />
                                            )}
                                            <IconButton
                                                icon={Trash2}
                                                label={t('dashboard.remove', { title })}
                                                onClick={() => remove(i)}
                                            />
                                        </div>
                                        {/* The widget as it will look, not usable while editing. */}
                                        <div inert className="flex-1 px-1.5 pb-1.5">
                                            {content}
                                        </div>
                                    </div>
                                </li>
                            );
                        })}
                    </ol>
                </div>
            )}

            {editing && (
                <Gallery
                    open={adding}
                    gallery={gallery}
                    placed={placed}
                    full={draft.length >= maxWidgets}
                    maxWidgets={maxWidgets}
                    onClose={() => setAdding(false)}
                    onAdd={add}
                />
            )}
            {configuring && (
                <SettingsDialog
                    key={configuring.placement.id}
                    placement={configuring.placement}
                    def={configuring.def}
                    isNew={configuring.isNew}
                    onClose={() => {
                        const wasNew = configuring.isNew;
                        const id = configuring.placement.id;
                        setConfiguring(null);
                        if (wasNew) {
                            requestAnimationFrame(() => document.getElementById('dashboard-add')?.focus());
                        } else {
                            focusNext.current = { id, control: 'settings' };
                        }
                    }}
                    onSave={(p) => configure(p, configuring.isNew)}
                />
            )}
            <ConfirmDialog
                open={resetting}
                onClose={() => setResetting(false)}
                onConfirm={reset}
                title={
                    !isDefault
                        ? t('dashboard.resetTitle')
                        : role
                          ? t('dashboard.resetRoleDefaultTitle', { role: roleLabel })
                          : t('dashboard.resetDefaultTitle')
                }
                confirm={resetLabel}
            >
                {!isDefault
                    ? t('dashboard.resetBody')
                    : role
                      ? t('dashboard.resetRoleDefaultBody')
                      : t('dashboard.resetDefaultBody')}
            </ConfirmDialog>
        </div>
    );
}

export function sizeLabel(size: WidgetSize): string {
    return t(`dashboard.size.${size}`);
}

// Gallery lists the widgets the reader may add, by name and description.
function Gallery({
    open,
    gallery,
    placed,
    full,
    maxWidgets,
    onClose,
    onAdd,
}: {
    open: boolean;
    gallery: WidgetDef[];
    placed: Set<string>;
    full: boolean;
    maxWidgets: number;
    onClose: () => void;
    onAdd: (def: WidgetDef) => void;
}) {
    return (
        <Dialog open={open} onClose={onClose} labelledBy="gallery-title" className="max-w-xl">
            <div className="flex max-h-[80vh] flex-col">
                <div className="space-y-1 p-5 pb-3">
                    <h2 id="gallery-title" className="text-[15px] font-semibold">
                        {t('dashboard.galleryTitle')}
                    </h2>
                    <p className="text-[13px] text-muted">
                        {full ? t('dashboard.galleryFull', { count: maxWidgets }) : t('dashboard.galleryHint')}
                    </p>
                </div>
                <ul className="scrollbar-thin min-h-0 flex-1 space-y-1 overflow-y-auto px-3 pb-3">
                    {gallery.map((def) => {
                        const there = !def.multiple && placed.has(def.id);
                        return (
                            <li
                                key={def.id}
                                className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg px-2 py-2.5 hover:bg-hover"
                            >
                                <div className="min-w-0 flex-1 basis-48">
                                    <p id={`gallery-${def.id}`} className="text-[13px] font-medium">
                                        {def.title}
                                    </p>
                                    <p id={`gallery-${def.id}-about`} className="text-[12px] text-muted">
                                        {def.description}
                                    </p>
                                </div>
                                {there ? (
                                    <span className="text-[12px] text-subtle">{t('dashboard.alreadyThere')}</span>
                                ) : (
                                    <Button
                                        tone="secondary"
                                        size="sm"
                                        disabled={full}
                                        aria-label={t('dashboard.addOne', { title: def.title })}
                                        aria-describedby={`gallery-${def.id}-about`}
                                        onClick={() => onAdd(def)}
                                    >
                                        <Plus className="size-3.5" aria-hidden />
                                        {t('dashboard.addShort')}
                                    </Button>
                                )}
                            </li>
                        );
                    })}
                </ul>
                <div className="flex justify-end border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('dashboard.close')}
                    </Button>
                </div>
            </div>
        </Dialog>
    );
}

// SettingsDialog sets a placed widget's settings, such as the collection
// "Latest in a collection" lists or a note's text.
function SettingsDialog({
    placement,
    def,
    isNew,
    onClose,
    onSave,
}: {
    placement: Placement;
    def: WidgetDef;
    isNew: boolean;
    onClose: () => void;
    onSave: (p: Placement) => void;
}) {
    const [values, setValues] = useState<Record<string, string>>(() =>
        Object.fromEntries(def.settings.map((s) => [s.name, String(placement.settings?.[s.name] ?? '')])),
    );
    const [problems, setProblems] = useState<Record<string, string>>({});

    function check(s: WidgetSetting, raw: string): string | null {
        const v = raw.trim();
        if (v === '') {
            return s.required && s.default === null ? t('dashboard.settingRequired', { setting: s.label }) : null;
        }
        if (s.kind === 'number') {
            const n = Number(v);
            if (!Number.isInteger(n) || n < s.min || n > s.max) {
                return t('dashboard.settingNumber', { setting: s.label, min: s.min, max: s.max });
            }
        }
        // Counted in code points, as the server counts.
        if (s.maxLength > 0 && Array.from(v).length > s.maxLength) {
            return t('dashboard.settingTooLong', { setting: s.label, count: s.maxLength });
        }
        if (s.kind === 'link' && !/^(https?:\/\/[^\s]+|\/(?!\/)\S*)$/.test(v)) {
            return t('dashboard.settingLink', { setting: s.label });
        }
        return null;
    }

    function submit(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const found: Record<string, string> = {};
        for (const s of def.settings) {
            const problem = check(s, values[s.name] ?? '');
            if (problem) {
                found[s.name] = problem;
            }
        }
        setProblems(found);
        if (Object.keys(found).length > 0) {
            const first = def.settings.find((s) => found[s.name]);
            document.getElementById(`setting-${first?.name}`)?.focus();
            return;
        }
        const settings: Record<string, string | number> = {};
        for (const s of def.settings) {
            const v = (values[s.name] ?? '').trim();
            if (v !== '') {
                settings[s.name] = s.kind === 'number' ? Number(v) : v;
            }
        }
        onSave({ ...placement, settings });
    }

    return (
        <Dialog open onClose={onClose} labelledBy="settings-title" className="max-w-md">
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <div className="space-y-1">
                        <h2 id="settings-title" className="text-[15px] font-semibold">
                            {isNew
                                ? t('dashboard.settingsNew', { title: def.title })
                                : t('dashboard.settingsTitle', { title: def.title })}
                        </h2>
                        <p className="text-[13px] text-muted">{def.description}</p>
                    </div>
                    {def.settings.map((s) => {
                        const id = `setting-${s.name}`;
                        const value = values[s.name] ?? '';
                        const set = (v: string) => setValues((all) => ({ ...all, [s.name]: v }));
                        const common = {
                            id,
                            value,
                            'aria-invalid': problems[s.name] ? true : undefined,
                            'aria-describedby': describedBy(id, undefined, problems[s.name]),
                            className: inputClass,
                        };
                        return (
                            <Field
                                key={s.name}
                                id={id}
                                label={s.label}
                                required={s.required && s.default === null}
                                error={problems[s.name]}
                            >
                                {s.kind === 'choice' ? (
                                    <select {...common} onChange={(e) => set(e.target.value)}>
                                        {(s.options ?? []).map((o) => (
                                            <option key={o.value} value={o.value}>
                                                {o.label}
                                            </option>
                                        ))}
                                    </select>
                                ) : s.kind === 'number' ? (
                                    <input
                                        {...common}
                                        type="number"
                                        min={s.min}
                                        max={s.max}
                                        step={1}
                                        onChange={(e) => set(e.target.value)}
                                    />
                                ) : s.multiline ? (
                                    <textarea {...common} rows={4} onChange={(e) => set(e.target.value)} />
                                ) : (
                                    <input
                                        {...common}
                                        type="text"
                                        inputMode={s.kind === 'link' ? 'url' : undefined}
                                        dir={s.kind === 'link' ? 'ltr' : undefined}
                                        onChange={(e) => set(e.target.value)}
                                    />
                                )}
                            </Field>
                        );
                    })}
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit">{isNew ? t('dashboard.addShort') : t('dashboard.apply')}</Button>
                </div>
            </form>
        </Dialog>
    );
}
