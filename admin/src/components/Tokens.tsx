import { Link, router, useForm } from '@inertiajs/react';
import { Bot, Check, Copy, History, KeyRound, Plus, RefreshCw } from 'lucide-react';
import { useState, type FormEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

import { useConfirm, type Confirm } from '@/components/ConfirmIdentity';
import { PermissionMatrix, everyCollection, own, reachOf, wider, type Reach } from '@/components/PermissionMatrix';
import { Trans } from '@/components/Trans';
import { useToast } from '@/components/Toasts';
import {
    Badge,
    Button,
    ConfirmDialog,
    Dialog,
    Field,
    describedBy,
    focusFirstInvalid,
    inputClass,
} from '@/components/ui';
import { formatDate, timeAgo } from '@/lib/format';
import { t } from '@/lib/i18n';
import type {
    Action,
    AgentTokenOptions,
    Grant,
    Permissions,
    RoleOption,
    Subject,
    Token,
    TokenFormOptions,
} from '@/types';

// API tokens (ADR 0031, phase 2): the list with each token's expiry,
// permissions, limit and last use; creating one with an expiry and
// optional permissions; rotating its secret with a grace period; and
// revoking it. Account uses it for your own tokens, Users for a service
// account's (and to revoke a person's). A new secret is shown once.

// TokenSecret shows a new token's text once, to copy, and for an agent
// token how to connect an agent with it (ADR 0039).
export function TokenSecret({ plain, agent }: { plain: string; agent?: AgentTokenOptions | null }) {
    const toast = useToast();
    const [copied, setCopied] = useState(false);
    return (
        <div className="space-y-2 rounded-lg bg-success-soft p-4 ring-1 ring-line">
            <p className="text-[13px] font-medium">{t('account.tokenOnce')}</p>
            <div className="flex gap-2">
                <code
                    data-testid="token-secret"
                    // Focusable, so a keyboard can scroll a token wider than the screen.
                    tabIndex={0}
                    className="min-w-0 flex-1 overflow-x-auto rounded-md bg-surface px-2.5 py-1.5 font-mono text-[12px] whitespace-nowrap ring-1 ring-line"
                >
                    {plain}
                </code>
                <Button
                    tone="secondary"
                    onClick={() =>
                        void navigator.clipboard.writeText(plain).then(() => {
                            setCopied(true);
                            toast(t('account.tokenCopied'));
                        })
                    }
                >
                    {copied ? <Check className="size-4" aria-hidden /> : <Copy className="size-4" aria-hidden />}
                    {copied ? t('common.copied') : t('common.copy')}
                </Button>
            </div>
            {agent ? (
                <ConnectAgent plain={plain} agent={agent} />
            ) : (
                <p className="text-[12px] text-muted">
                    <Trans
                        k="account.tokenUsage"
                        /* i18n-ignore: an HTTP header */
                        values={{ header: <code className="font-mono">Authorization: Bearer …</code> }}
                    />
                </p>
            )}
        </div>
    );
}

// endpointURL is the MCP endpoint as an absolute address.
function endpointURL(endpoint: string): string {
    return endpoint.startsWith('/') ? window.location.origin + endpoint : endpoint;
}

// ConnectAgent is the "Connect an agent" panel: the endpoint and
// configuration examples for common clients, with the new token in them.
// The formats are each client's, and are kept in docs/agents.md too.
function ConnectAgent({ plain, agent }: { plain: string; agent: AgentTokenOptions }) {
    const url = endpointURL(agent.endpoint);
    const json = JSON.stringify(
        { mcpServers: { pannier: { type: 'http', url, headers: { Authorization: `Bearer ${plain}` } } } },
        null,
        2,
    );
    const claude = `claude mcp add --transport http pannier ${url} --header "Authorization: Bearer ${plain}"`;
    const stdio = `PANNIER_TOKEN=${plain} ${agent.command}`;
    return (
        <section aria-labelledby="connect-agent" className="space-y-3 border-t border-line pt-3">
            <h3 id="connect-agent" className="flex items-center gap-2 text-[13px] font-semibold">
                <Bot className="size-4 text-muted" aria-hidden /> {t('agents.connectTitle')}
            </h3>
            <p className="text-[12px] text-muted">{t('agents.connectIntro')}</p>
            <Snippet id="agent-endpoint" label={t('agents.endpoint')} text={url} />
            <Snippet id="agent-claude" label={t('agents.claudeCode')} text={claude} />
            <Snippet id="agent-json" label={t('agents.httpConfig')} text={json} />
            <Snippet id="agent-stdio" label={t('agents.stdio')} text={stdio} />
            <p className="text-[12px] text-muted">{t('agents.snippetsNote')}</p>
        </section>
    );
}

// Snippet is a block of text to copy, with its label.
function Snippet({ id, label, text }: { id: string; label: string; text: string }) {
    const [copied, setCopied] = useState(false);
    return (
        <div className="space-y-1">
            <div className="flex items-center justify-between gap-2">
                <span id={id} className="text-[12px] font-medium">
                    {label}
                </span>
                <Button
                    tone="ghost"
                    size="sm"
                    aria-label={t('agents.copyNamed', { name: label })}
                    onClick={() => void navigator.clipboard.writeText(text).then(() => setCopied(true))}
                >
                    {copied ? <Check className="size-3.5" aria-hidden /> : <Copy className="size-3.5" aria-hidden />}
                    {copied ? t('common.copied') : t('common.copy')}
                </Button>
            </div>
            <pre
                aria-labelledby={id}
                tabIndex={0}
                className="scrollbar-thin max-h-40 overflow-auto rounded-md bg-surface px-2.5 py-1.5 font-mono text-[12px] whitespace-pre ring-1 ring-line"
            >
                {text}
            </pre>
        </div>
    );
}

// agentDefaults are an agent token's safe permissions (ADR 0039), as far
// as the role allows them: read (drafts included), create and update on
// every collection, and read and upload in the media library. Never
// publish or delete.
function agentDefaults(role: RoleOption | undefined): Permissions {
    const out: Permissions = {};
    const add = (name: string, actions: Action[]) => {
        // As far as the role reaches: its own records, or every one.
        const allowed = actions.flatMap((a): Grant[] => {
            const r = roleReach(role, { name } as Subject, a);
            return r === 'all' ? [a] : r === 'own' ? [own(a)] : [];
        });
        if (allowed.length > 0) {
            out[name] = allowed;
        }
    };
    add(everyCollection, ['read', 'preview', 'create', 'update']);
    add('@media', ['read', 'create']);
    return out;
}

// roleReach mirrors access.RoleDef.Reaches: how far a token of the role may
// reach with an action, every record, its user's own (ADR 0043) or none.
function roleReach(role: RoleOption | undefined, subject: Subject, action: Action): Reach {
    if (!role) {
        return 'none';
    }
    if (role.super) {
        return 'all';
    }
    const perms = role.permissions ?? {};
    const content = subject.name === '@media' || !subject.name.startsWith('@');
    const fromEvery =
        content && subject.name !== everyCollection ? reachOf(perms, everyCollection, action) : ('none' as Reach);
    // Own grants on "Every collection" cover collections, not the library.
    return wider(
        reachOf(perms, subject.name, action),
        subject.name === '@media' && fromEvery === 'own' ? 'none' : fromEvery,
    );
}

// privateLabels names the collections with private fields, by their labels.
function privateLabels(names: string[], subjects: Subject[]): string {
    return names.map((n) => subjects.find((s) => s.name === n)?.label ?? n).join(', ');
}

// lifetimeLabel names a lifetime in days, 0 being never.
function lifetimeLabel(days: number): string {
    return days === 0 ? t('tokens.never') : t('tokens.days', { count: days });
}

// Portal renders a dialog at the end of the page, so a form inside it is
// never nested in the page's own form (the Users editor is one).
function Portal({ children }: { children: ReactNode }) {
    return createPortal(children, document.body);
}

export function TokensPanel({
    tokens,
    roles,
    ownerRole,
    base,
    options,
    canCreate,
    canRotate,
    canRevoke,
    activityOf,
    empty,
    newTitle,
    confirm: given,
}: {
    tokens: Token[];
    roles: RoleOption[];
    // The role of the tokens' user: the default, and the most a token may have.
    ownerRole: string;
    // The tokens' URL: POST to create, …/{id}/rotate, DELETE …/{id}.
    base: string;
    options: TokenFormOptions;
    canCreate: boolean;
    canRotate: boolean;
    canRevoke: boolean;
    activityOf?: (token: Token) => string | null;
    empty: string;
    newTitle: string;
    // The page's "Confirm it's you", when it has one; otherwise the panel
    // asks with its own.
    confirm?: Confirm;
}) {
    const own = useConfirm(options.identity);
    const confirm = given ?? own;
    const [creating, setCreating] = useState(false);
    const [rotating, setRotating] = useState<Token | null>(null);
    const [revoking, setRevoking] = useState<Token | null>(null);
    const roleLabel = (name: string) => roles.find((r) => r.name === name)?.label ?? name;

    return (
        <div className="space-y-3">
            {canCreate && (
                <div>
                    <Button tone="secondary" onClick={() => setCreating(true)}>
                        <Plus className="size-4" aria-hidden /> {t('tokens.new')}
                    </Button>
                </div>
            )}
            {tokens.length === 0 ? (
                <p className="text-[13px] text-muted">{empty}</p>
            ) : (
                <ul className="-mx-3 divide-y divide-line" aria-label={t('account.tokensTitle')}>
                    {tokens.map((token) => {
                        const activity = activityOf?.(token);
                        return (
                            <li
                                key={token.id}
                                className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5 text-[13px]"
                            >
                                <span className="min-w-0 flex-1 basis-56">
                                    <span className="flex flex-wrap items-center gap-1.5">
                                        <span className="truncate font-medium">{token.name}</span>
                                        {token.audience === 'agent' && (
                                            <Badge tone="accent">
                                                <Bot className="size-3" aria-hidden /> {t('tokens.agent')}
                                            </Badge>
                                        )}
                                        <Badge>{roleLabel(token.role)}</Badge>
                                        {token.permissions !== null && token.audience !== 'agent' && (
                                            <Badge tone="accent">{t('tokens.limited')}</Badge>
                                        )}
                                        {token.private !== null && token.private.length > 0 && (
                                            <Badge tone="warning">{t('tokens.privateBadge')}</Badge>
                                        )}
                                        {token.rate_limit !== null && (
                                            <Badge>{t('tokens.perMinute', { count: token.rate_limit })}</Badge>
                                        )}
                                        {token.expired && <Badge tone="danger">{t('tokens.expired')}</Badge>}
                                    </span>
                                    <span
                                        className={`block text-[12px] ${token.expired ? 'text-danger' : 'text-muted'}`}
                                    >
                                        {token.expires_at === null
                                            ? t('tokens.neverExpires')
                                            : token.expired
                                              ? t('tokens.expiredOn', { date: formatDate(token.expires_at) })
                                              : t('tokens.expiresOn', { date: formatDate(token.expires_at) })}
                                    </span>
                                    <span className="block text-[12px] text-muted">
                                        {token.last_used_at
                                            ? token.last_used_ip
                                                ? t('account.tokenLastUsedFrom', {
                                                      created: timeAgo(token.created_at),
                                                      used: timeAgo(token.last_used_at),
                                                      ip: token.last_used_ip,
                                                  })
                                                : t('account.tokenLastUsed', {
                                                      created: timeAgo(token.created_at),
                                                      used: timeAgo(token.last_used_at),
                                                  })
                                            : t('account.tokenNeverUsed', { created: timeAgo(token.created_at) })}
                                    </span>
                                    {/* An expired token refuses its old secret too. */}
                                    {token.previous_until && !token.expired && (
                                        <span className="block text-[12px] text-warning">
                                            {t('tokens.previousUntil', { date: formatDate(token.previous_until) })}
                                        </span>
                                    )}
                                </span>
                                <span className="flex items-center gap-1">
                                    {activity && (
                                        <Link
                                            href={activity}
                                            className="grid size-7 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                                            aria-label={t('users.activityOf', { name: token.name })}
                                            title={t('users.activityOf', { name: token.name })}
                                        >
                                            <History className="size-3.5" aria-hidden />
                                        </Link>
                                    )}
                                    {canRotate && (
                                        <Button
                                            tone="ghost"
                                            size="sm"
                                            onClick={() => setRotating(token)}
                                            aria-label={t('tokens.rotateNamed', { name: token.name })}
                                        >
                                            <RefreshCw className="size-3.5" aria-hidden /> {t('tokens.rotate')}
                                        </Button>
                                    )}
                                    {canRevoke && (
                                        <Button
                                            tone="ghost"
                                            size="sm"
                                            onClick={() => setRevoking(token)}
                                            aria-label={t('tokens.revokeNamed', { name: token.name })}
                                        >
                                            {t('account.revoke')}
                                        </Button>
                                    )}
                                </span>
                            </li>
                        );
                    })}
                </ul>
            )}

            <Portal>
                {creating && (
                    <CreateTokenDialog
                        roles={roles}
                        ownerRole={ownerRole}
                        base={base}
                        options={options}
                        title={newTitle}
                        confirm={confirm}
                        onClose={() => setCreating(false)}
                    />
                )}
                {rotating && (
                    <RotateDialog
                        token={rotating}
                        base={base}
                        options={options}
                        confirm={confirm}
                        onClose={() => setRotating(null)}
                    />
                )}
                <ConfirmDialog
                    open={revoking !== null}
                    onClose={() => setRevoking(null)}
                    onConfirm={() =>
                        router.delete(`${base}/${revoking?.id ?? ''}`, {
                            preserveScroll: true,
                            onFinish: () => setRevoking(null),
                        })
                    }
                    title={t('account.revokeTitle', { name: revoking?.name ?? '' })}
                    confirm={t('account.revoke')}
                >
                    {t('account.revokeBody')}
                </ConfirmDialog>
                {!given && own.dialog}
            </Portal>
        </div>
    );
}

function CreateTokenDialog({
    roles,
    ownerRole,
    base,
    options,
    title,
    confirm,
    onClose,
}: {
    roles: RoleOption[];
    ownerRole: string;
    base: string;
    options: TokenFormOptions;
    title: string;
    confirm: Confirm;
    onClose: () => void;
}) {
    const form = useForm('post', base, {
        name: '',
        role: ownerRole,
        expires_in: options.defaultLifetime,
        rate_limit: '' as number | '',
        scoped: false,
        permissions: {} as Permissions,
        audience: 'api' as Token['audience'],
        private: [] as string[],
    });
    form.transform((data) => ({
        ...data,
        rate_limit: data.rate_limit === '' ? 0 : data.rate_limit,
        scoped: data.scoped || data.audience === 'agent',
    }));
    const role = roles.find((r) => r.name === form.data.role);
    const agents = options.agents;
    const agent = form.data.audience === 'agent';
    // An agent's permissions name collections and media only.
    const subjects = agent ? options.subjects.filter((s) => s.group === 'content') : options.subjects;

    function chooseKind(audience: Token['audience']) {
        form.setData((data) => ({
            ...data,
            audience,
            expires_in: audience === 'agent' ? (agents?.defaultLifetime ?? data.expires_in) : options.defaultLifetime,
            scoped: audience === 'agent',
            permissions: audience === 'agent' ? agentDefaults(roles.find((r) => r.name === data.role)) : {},
            private: [],
        }));
    }
    const expiresOn =
        form.data.expires_in > 0 ? new Date(Date.now() + form.data.expires_in * 86_400_000).toISOString() : '';

    function submit(e: FormEvent) {
        // The dialog is portalled, but React still bubbles its submit to an
        // enclosing form component.
        e.preventDefault();
        e.stopPropagation();
        const el = e.currentTarget as HTMLFormElement;
        // A new secret needs proof of who you are; the server asks again
        // ("confirm") when the last proof ran out meanwhile.
        const send = () =>
            form.submit({
                preserveScroll: true,
                onError: (errors) => (errors.confirm ? confirm.again(send) : focusFirstInvalid(el)),
                onSuccess: onClose,
            });
        confirm.ask(send);
    }

    return (
        <Dialog open onClose={onClose} title={title} className="max-w-2xl">
            <form onSubmit={submit} noValidate>
                <div className="scrollbar-thin max-h-[75vh] space-y-4 overflow-y-auto p-5">
                    <h2 className="text-[15px] font-semibold">{title}</h2>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field id="token-name" label={t('common.name')} error={form.errors.name} required>
                            <input
                                id="token-name"
                                className={inputClass}
                                placeholder={t('account.tokenNamePlaceholder')}
                                value={form.data.name}
                                autoFocus
                                aria-invalid={form.errors.name ? true : undefined}
                                aria-describedby={describedBy('token-name', undefined, form.errors.name)}
                                onChange={(e) => form.setData('name', e.target.value)}
                            />
                        </Field>
                        <Field id="token-role" label={t('common.role')} error={form.errors.role}>
                            <select
                                id="token-role"
                                className={inputClass}
                                value={form.data.role}
                                aria-invalid={form.errors.role ? true : undefined}
                                aria-describedby={describedBy('token-role', undefined, form.errors.role)}
                                onChange={(e) => form.setData('role', e.target.value)}
                            >
                                {roles.map((r) => (
                                    <option key={r.name} value={r.name}>
                                        {r.label}
                                    </option>
                                ))}
                            </select>
                        </Field>
                        <Field
                            id="token-expiry"
                            label={t('tokens.expiry')}
                            help={
                                form.data.expires_in > 0
                                    ? t('tokens.expiryHelp', { date: formatDate(expiresOn) })
                                    : t('tokens.expiryNeverHelp')
                            }
                            error={form.errors.expires_in}
                        >
                            <select
                                id="token-expiry"
                                className={inputClass}
                                value={form.data.expires_in}
                                aria-invalid={form.errors.expires_in ? true : undefined}
                                aria-describedby={describedBy('token-expiry', 'x', form.errors.expires_in)}
                                onChange={(e) => form.setData('expires_in', Number(e.target.value))}
                            >
                                {[...options.lifetimes, 0].map((d) => (
                                    <option key={d} value={d}>
                                        {lifetimeLabel(d)}
                                    </option>
                                ))}
                            </select>
                        </Field>
                        <Field
                            id="token-rate"
                            label={t('tokens.rateLimit')}
                            help={
                                options.rateLimit > 0
                                    ? t('tokens.rateLimitHelpSite', { count: options.rateLimit })
                                    : t('tokens.rateLimitHelpNone')
                            }
                            error={form.errors.rate_limit}
                        >
                            <input
                                id="token-rate"
                                type="number"
                                inputMode="numeric"
                                min={1}
                                className={inputClass}
                                value={form.data.rate_limit}
                                aria-invalid={form.errors.rate_limit ? true : undefined}
                                aria-describedby={describedBy('token-rate', 'x', form.errors.rate_limit)}
                                onChange={(e) =>
                                    form.setData('rate_limit', e.target.value === '' ? '' : Number(e.target.value))
                                }
                            />
                        </Field>
                    </div>
                    {agents && (
                        <fieldset className="space-y-2">
                            <legend className="text-[13px] font-medium">{t('tokens.kind')}</legend>
                            <div className="grid gap-2 sm:grid-cols-2">
                                {(['api', 'agent'] as const).map((kind) => (
                                    <label
                                        key={kind}
                                        className={`flex cursor-pointer items-start gap-2 rounded-lg p-3 text-[13px] ring-1 ${form.data.audience === kind ? 'bg-accent-soft ring-accent' : 'ring-line hover:bg-hover'}`}
                                    >
                                        <input
                                            type="radio"
                                            name="token-kind"
                                            value={kind}
                                            className="mt-0.5 size-4 accent-[var(--accent)]"
                                            checked={form.data.audience === kind}
                                            aria-describedby={`token-kind-${kind}-help`}
                                            onChange={() => chooseKind(kind)}
                                        />
                                        <span>
                                            <span className="font-medium">
                                                {kind === 'api' ? t('tokens.kindApi') : t('tokens.kindAgent')}
                                            </span>
                                            <span
                                                id={`token-kind-${kind}-help`}
                                                className="block text-[12px] text-muted"
                                            >
                                                {kind === 'api' ? t('tokens.kindApiHelp') : t('tokens.kindAgentHelp')}
                                            </span>
                                        </span>
                                    </label>
                                ))}
                            </div>
                            {form.errors.audience && <p className="text-[13px] text-danger">{form.errors.audience}</p>}
                        </fieldset>
                    )}
                    <div className="space-y-3">
                        {agent ? (
                            <p className="text-[13px]">
                                <span className="font-medium">{t('tokens.scopeTable')}</span>
                                <span id="token-scoped-help" className="block text-[12px] text-muted">
                                    {t('tokens.agentScopeHelp')}
                                </span>
                            </p>
                        ) : (
                            <label className="flex items-start gap-2 text-[13px]">
                                <input
                                    type="checkbox"
                                    className="mt-0.5 size-4 rounded accent-[var(--accent)]"
                                    checked={form.data.scoped}
                                    aria-describedby="token-scoped-help"
                                    onChange={(e) => form.setData('scoped', e.target.checked)}
                                />
                                <span>
                                    <span className="font-medium">{t('tokens.scope')}</span>
                                    <span id="token-scoped-help" className="block text-[12px] text-muted">
                                        {t('tokens.scopeHelp')}
                                    </span>
                                </span>
                            </label>
                        )}
                        {(form.data.scoped || agent) && (
                            <div className="space-y-2">
                                <p id="token-permissions" className="sr-only">
                                    {t('tokens.scopeTable')}
                                </p>
                                <PermissionMatrix
                                    subjects={subjects}
                                    permissions={form.data.permissions}
                                    onChange={(next) => form.setData('permissions', next)}
                                    locked={(s, a) =>
                                        roleReach(role, s, a) !== 'none'
                                            ? null
                                            : t('tokens.scopeLocked', { role: role?.label ?? form.data.role })
                                    }
                                    ceiling={(s, a) => roleReach(role, s, a)}
                                    labelledBy="token-permissions"
                                />
                                {form.errors.permissions && (
                                    <p className="text-[13px] text-danger">{form.errors.permissions}</p>
                                )}
                            </div>
                        )}
                        {agent && agents && agents.private.length > 0 && (
                            <label className="flex items-start gap-2 text-[13px]">
                                <input
                                    type="checkbox"
                                    className="mt-0.5 size-4 rounded accent-[var(--accent)]"
                                    checked={form.data.private.length > 0}
                                    aria-describedby="token-private-help"
                                    onChange={(e) => form.setData('private', e.target.checked ? [everyCollection] : [])}
                                />
                                <span>
                                    <span className="font-medium">{t('tokens.privateFields')}</span>
                                    <span id="token-private-help" className="block text-[12px] text-muted">
                                        {t('tokens.privateFieldsHelp', {
                                            collections: privateLabels(agents.private, options.subjects),
                                        })}
                                    </span>
                                </span>
                            </label>
                        )}
                        {form.errors.private && <p className="text-[13px] text-danger">{form.errors.private}</p>}
                    </div>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={form.processing}>
                        <KeyRound className="size-4" aria-hidden /> {t('account.createToken')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

function RotateDialog({
    token,
    base,
    options,
    confirm,
    onClose,
}: {
    token: Token;
    base: string;
    options: TokenFormOptions;
    confirm: Confirm;
    onClose: () => void;
}) {
    // "keep" sends no lifetime: the token keeps the one it has.
    const [grace, setGrace] = useState(token.expired ? 0 : options.defaultGrace);
    const [lifetime, setLifetime] = useState<'keep' | number>('keep');
    const [busy, setBusy] = useState(false);
    const graceLabel = (hours: number) =>
        hours === 0
            ? t('tokens.graceNow')
            : hours % 24 === 0
              ? t('tokens.days', { count: hours / 24 })
              : t('tokens.hours', { count: hours });

    function submit(e: FormEvent) {
        e.preventDefault();
        e.stopPropagation();
        const send = () => {
            setBusy(true);
            router.post(
                `${base}/${token.id}/rotate`,
                { grace_hours: grace, ...(lifetime === 'keep' ? {} : { expires_in: lifetime }) },
                {
                    preserveScroll: true,
                    onError: (errors) => errors.confirm && confirm.again(send),
                    onSuccess: onClose,
                    onFinish: () => setBusy(false),
                },
            );
        };
        confirm.ask(send);
    }

    return (
        <Dialog open onClose={onClose} title={t('tokens.rotateTitle', { name: token.name })}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 className="text-[15px] font-semibold">{t('tokens.rotateTitle', { name: token.name })}</h2>
                    <p className="text-[13px] text-muted">{t('tokens.rotateBody')}</p>
                    <Field
                        id="rotate-grace"
                        label={t('tokens.grace')}
                        help={token.expired ? t('tokens.graceExpired') : t('tokens.graceHelp')}
                    >
                        <select
                            id="rotate-grace"
                            className={inputClass}
                            value={grace}
                            disabled={token.expired}
                            aria-describedby="rotate-grace-help"
                            onChange={(e) => setGrace(Number(e.target.value))}
                        >
                            {options.graces.map((h) => (
                                <option key={h} value={h}>
                                    {graceLabel(h)}
                                </option>
                            ))}
                        </select>
                    </Field>
                    <Field id="rotate-expiry" label={t('tokens.newExpiry')}>
                        <select
                            id="rotate-expiry"
                            className={inputClass}
                            value={lifetime}
                            onChange={(e) => setLifetime(e.target.value === 'keep' ? 'keep' : Number(e.target.value))}
                        >
                            <option value="keep">
                                {t('tokens.sameLifetime', { lifetime: lifetimeLabel(token.lifetime_days) })}
                            </option>
                            {[...options.lifetimes, 0].map((d) => (
                                <option key={d} value={d}>
                                    {lifetimeLabel(d)}
                                </option>
                            ))}
                        </select>
                    </Field>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy}>
                        <RefreshCw className="size-4" aria-hidden /> {t('tokens.rotate')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}
