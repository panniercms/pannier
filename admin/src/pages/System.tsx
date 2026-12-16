import { Head, Link, router, usePage } from '@inertiajs/react';
import { CircleCheck, CircleX, ClipboardCopy, Gauge, RefreshCw, TriangleAlert, type LucideIcon } from 'lucide-react';
import { useId, type ReactNode } from 'react';

import { SentList, Terms } from '@/components/AI';
import Studio from '@/components/Studio';
import { useToast } from '@/components/Toasts';
import { Trans } from '@/components/Trans';
import { Button, Page, SkeletonText, cardClass } from '@/components/ui';
import { useDelayedFlag, useReloading } from '@/lib/delayed';
import { formatDate } from '@/lib/format';
import { modelLabel, providerLabel } from '@/lib/ai';
import { formatNumber, t, type MessageKey } from '@/lib/i18n';
import { formatBytes } from '@/lib/media';
import { usePaths } from '@/lib/paths';
import type {
    IndexSuggestion,
    SharedProps,
    SystemBackup,
    SystemCheck,
    SystemCheckGroup,
    AISystem,
    SystemItem,
    SystemMail,
    SystemPerformance,
    SystemSection,
} from '@/types';

interface Props {
    sections: SystemSection[];
    mail: SystemMail | null;
    // AI in the editor (ADR 0053), or null without it.
    ai: AISystem | null;
    // pannier:doctor's checks, deferred: undefined until they have run.
    checks?: SystemCheckGroup[];
    // Index suggestions (ADR 0049), deferred like the checks. Absent when
    // the server offers none at all.
    performance?: SystemPerformance;
}

// System shows how the site is set up and whether it is healthy, for
// roles with full access: each value with where it comes from (an
// environment variable, the application's Go code, or the default), and
// pannier:doctor's checks. Configuration stays in code and in the
// environment, so nothing here can be changed; "Copy diagnostics" puts a
// plain-text summary, without secrets, on the clipboard for a support
// request.
export default function System({ sections, mail, ai, checks, performance }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const toast = useToast();
    const reloading = useReloading('checks');
    const running = checks === undefined || reloading;

    function runAgain() {
        router.reload({ only: ['checks'] });
    }

    function copy() {
        const text = diagnostics(pannier.name, sections, mail, checks, performance, ai);
        if (!navigator.clipboard) {
            toast(t('system.copyFailed'), 'error');
            return;
        }
        navigator.clipboard.writeText(text).then(
            () => toast(t('system.copied')),
            () => toast(t('system.copyFailed'), 'error'),
        );
    }

    return (
        <Page
            title={t('system.title')}
            description={t('system.intro')}
            actions={
                <Button tone="secondary" onClick={copy} disabled={checks === undefined}>
                    <ClipboardCopy className="size-4" aria-hidden />
                    {t('system.copy')}
                </Button>
            }
        >
            <Head title={t('app.pageTitle', { title: t('system.title'), site: pannier.name })} />
            <div className="space-y-4">
                <Health checks={checks} running={running} onRun={runAgain} />
                <Performance performance={performance} />
                {sections.map((section) => (
                    <Section key={section.id} id={section.id} title={sectionTitle(section.id)}>
                        <Values items={section.items} />
                    </Section>
                ))}
                {mail && <MailLine mail={mail} />}
                {ai && <AISection ai={ai} />}
            </div>
        </Page>
    );
}

System.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

const sectionTitles: Record<string, MessageKey> = {
    site: 'system.section.site',
    storage: 'system.section.storage',
    forms: 'system.section.forms',
    webhooks: 'system.section.webhooks',
};

function sectionTitle(id: string): string {
    const key = sectionTitles[id];
    return key ? t(key) : id;
}

function Section({
    id,
    title,
    intro,
    actions,
    children,
}: {
    id: string;
    title: string;
    intro?: ReactNode;
    actions?: ReactNode;
    children: ReactNode;
}) {
    const headingId = useId();
    return (
        <section aria-labelledby={headingId} className={`${cardClass} p-4 sm:p-5`} data-section={id}>
            <div className="mb-3 flex flex-wrap items-start gap-x-4 gap-y-2">
                {/* Narrow, the actions wrap below the heading rather than squeeze it. */}
                <div className="min-w-0 flex-[1_1_16rem]">
                    <h2 id={headingId} className="text-[14px] font-semibold">
                        {title}
                    </h2>
                    {intro && <div className="mt-0.5 text-[13px] text-muted">{intro}</div>}
                </div>
                {actions}
            </div>
            {children}
        </section>
    );
}

// The labels of the values the server sends, by id. A value the admin
// does not know yet shows its id.
const itemLabels: Record<string, MessageKey> = {
    name: 'system.item.name',
    url: 'system.item.url',
    siteURL: 'system.item.siteURL',
    environment: 'system.item.environment',
    debug: 'system.item.debug',
    indexed: 'system.item.indexed',
    adminPath: 'system.item.adminPath',
    pannierVersion: 'system.item.pannierVersion',
    laravelVersion: 'system.item.laravelVersion',
    goVersion: 'system.item.goVersion',
    database: 'system.item.database',
    session: 'system.item.session',
    cache: 'system.item.cache',
    queue: 'system.item.queue',
    timeZone: 'system.item.timeZone',
    defaultLocale: 'system.item.defaultLocale',
    locales: 'system.item.locales',
    adminLanguage: 'system.item.adminLanguage',
    adminLanguages: 'system.item.adminLanguages',
    mediaDisk: 'system.item.mediaDisk',
    mediaLocation: 'system.item.mediaLocation',
    mediaMaxSize: 'system.item.mediaMaxSize',
    mediaTypes: 'system.item.mediaTypes',
    imagePresets: 'system.item.imagePresets',
    storagePath: 'system.item.storagePath',
    lastBackup: 'system.item.lastBackup',
    captchaProvider: 'system.item.captchaProvider',
    captchaSiteKey: 'system.item.captchaSiteKey',
    captchaSecret: 'system.item.captchaSecret',
    captchaMinScore: 'system.item.captchaMinScore',
    captchaCSP: 'system.item.captchaCSP',
    webhooksOn: 'system.item.webhooksOn',
    webhooksSending: 'system.item.webhooksSending',
    webhooksBacklog: 'system.item.webhooksBacklog',
    webhooksPrivateHosts: 'system.item.webhooksPrivateHosts',
    webhooksProxy: 'system.item.webhooksProxy',
    webhooksTimeout: 'system.item.webhooksTimeout',
    webhooksRetention: 'system.item.webhooksRetention',
};

// Help under a value, for the ones whose meaning is not plain.
const itemHelp: Record<string, MessageKey> = {
    timeZone: 'system.help.timeZone',
    indexed: 'system.help.indexed',
    defaultLocale: 'system.help.defaultLocale',
    lastBackup: 'system.help.lastBackup',
    captchaProvider: 'system.help.captchaProvider',
    captchaSecret: 'system.help.captchaSecret',
    captchaMinScore: 'system.help.captchaMinScore',
    captchaCSP: 'system.help.captchaCSP',
    webhooksPrivateHosts: 'system.help.webhooksPrivateHosts',
};

// itemLabel names a value; product is the product's name (ADR 0013).
function itemLabel(id: string, product: string): string {
    const key = itemLabels[id];
    return key ? t(key, { name: product }) : id;
}

// Values lists a section's values, each with where it comes from.
function Values({ items }: { items: SystemItem[] }) {
    const { pannier } = usePage<SharedProps>().props;
    return (
        <dl className="divide-y divide-line text-[13px]">
            {items.map((item) => {
                const help = itemHelp[item.id];
                return (
                    <div
                        key={item.id}
                        className="grid gap-x-4 gap-y-0.5 py-2.5 first:pt-0 last:pb-0 sm:grid-cols-[12rem_1fr]"
                    >
                        <dt className="font-medium text-muted">{itemLabel(item.id, pannier.name)}</dt>
                        <dd className="min-w-0">
                            <div className="break-words">{valueText(item)}</div>
                            {help && <p className="mt-0.5 text-[12px] text-muted">{t(help)}</p>}
                            <p className="mt-0.5 text-[12px] text-subtle">
                                <Source source={item.source} />
                            </p>
                        </dd>
                    </div>
                );
            })}
        </dl>
    );
}

const code = (text: ReactNode) => <code className="font-mono text-[12px] break-all text-muted">{text}</code>;

function Source({ source }: { source: SystemItem['source'] }) {
    const name = source.name ?? '';
    switch (source.kind) {
        case 'env':
            return <Trans k="system.source.env" params={{ name }} values={{ name: code(name) }} />;
        case 'code':
            return <Trans k="system.source.code" params={{ name }} values={{ name: code(name) }} />;
        case 'build':
            return <>{t('system.source.build')}</>;
        case 'server':
            return <>{t('system.source.server')}</>;
        case 'database':
            return <>{t('system.source.database')}</>;
        default:
            return <>{t('system.source.default')}</>;
    }
}

// backupOf is a backup value, or undefined when none is recorded.
function backupOf(item: SystemItem): SystemBackup | undefined {
    const v = item.value;
    return v && typeof v === 'object' && !Array.isArray(v) ? v : undefined;
}

// isEmpty reports a value that is not set, or an empty list.
function isEmpty(item: SystemItem): boolean {
    const v = item.value;
    return v === null || v === '' || (Array.isArray(v) && v.length === 0);
}

// plainValue writes a value as text: the diagnostics use it, and the page
// for every value but a backup's.
function plainValue(item: SystemItem): string {
    const v = item.value;
    if (item.format === 'backup') {
        const b = backupOf(item);
        return b
            ? `${t('system.backup.made', { when: formatDate(b.at) })} ${b.where || b.name}`
            : t('system.backup.none');
    }
    if (isEmpty(item)) {
        return item.format === 'list' ? t('system.none') : t('system.notSet');
    }
    if (item.format === 'ratio' && Array.isArray(v)) {
        return t('system.webhooks.ratio', { on: formatNumber(Number(v[0])), total: formatNumber(Number(v[1])) });
    }
    if (item.format === 'webhookSending') {
        return v === 'worker' ? t('system.webhooks.worker') : t('system.webhooks.task');
    }
    if (Array.isArray(v)) {
        return v.join(', ');
    }
    if (item.format === 'flag') {
        return v ? t('system.on') : t('system.off');
    }
    if (typeof v === 'number') {
        return item.format === 'bytes' ? formatBytes(v) : formatNumber(v);
    }
    return typeof v === 'string' ? v : '';
}

// valueText writes a value as the page shows it.
function valueText(item: SystemItem): ReactNode {
    const b = backupOf(item);
    if (item.format === 'backup' && b) {
        return (
            <>
                {t('system.backup.made', { when: formatDate(b.at) })} {code(b.where || b.name)}
            </>
        );
    }
    if (isEmpty(item)) {
        return <span className="text-muted">{plainValue(item)}</span>;
    }
    return plainValue(item);
}

function plainSource(source: SystemItem['source']): string {
    const name = source.name ?? '';
    switch (source.kind) {
        case 'env':
            return t('system.source.env', { name });
        case 'code':
            return t('system.source.code', { name });
        case 'build':
            return t('system.source.build');
        case 'server':
            return t('system.source.server');
        case 'database':
            return t('system.source.database');
    }
    return t('system.source.default');
}

// aiText says in one sentence whether AI is on, and with what.
function aiText(ai: AISystem): string {
    if (!ai.on) {
        return t('system.ai.off');
    }
    return t('system.ai.on', { model: modelLabel(ai.model), provider: providerLabel(ai.provider) });
}

// AISection is AI in the editor (ADR 0053): the provider and model, the
// limits, this month's usage per model and per person, what each task
// sends, and whose terms govern what the provider keeps.
function AISection({ ai }: { ai: AISystem }) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const u = ai.usage;
    const limit = (n: number | null) => (n === null ? t('system.ai.noLimit') : formatNumber(n));
    return (
        <Section
            id="ai"
            title={t('system.section.ai')}
            intro={aiText(ai)}
            actions={
                pannier.tools.ai ? (
                    <Link
                        href={paths.ai}
                        className="text-[13px] font-medium text-accent-text underline-offset-2 hover:underline"
                    >
                        {t('system.ai.open')}
                    </Link>
                ) : undefined
            }
        >
            <div className="space-y-4 text-[13px]">
                <dl className="grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
                    <dt className="text-muted">{t('system.ai.monthly')}</dt>
                    <dd>{limit(ai.monthlyTokens)}</dd>
                    <dt className="text-muted">{t('system.ai.daily')}</dt>
                    <dd>{limit(ai.dailyRequests)}</dd>
                    <dt className="text-muted">{t('system.ai.thisMonth')}</dt>
                    <dd>{t('ai.usageThisMonth', { tokens: formatNumber(u.tokens), count: u.requests })}</dd>
                </dl>
                {u.models.length > 0 && (
                    <UsageTable
                        caption={t('system.ai.byModel')}
                        head={t('system.ai.model')}
                        rows={u.models.map((m) => ({
                            key: `${m.provider}/${m.model}`,
                            name: `${modelLabel(m.model)} · ${providerLabel(m.provider)}`,
                            requests: m.requests,
                            input: m.input_tokens,
                            output: m.output_tokens,
                        }))}
                    />
                )}
                {u.people.length > 0 && (
                    <UsageTable
                        caption={t('system.ai.byPerson')}
                        head={t('system.ai.person')}
                        rows={u.people.map((p) => ({
                            key: p.user_id || p.name,
                            name: p.name,
                            requests: p.requests,
                            input: p.input_tokens,
                            output: p.output_tokens,
                        }))}
                    />
                )}
                <div className="space-y-2">
                    <h3 className="text-[13px] font-semibold">{t('ai.sent')}</h3>
                    <SentList edge={ai.edge} />
                    <Terms provider={ai.provider} />
                </div>
            </div>
        </Section>
    );
}

function UsageTable({
    caption,
    head,
    rows,
}: {
    caption: string;
    head: string;
    rows: { key: string; name: string; requests: number; input: number; output: number }[];
}) {
    return (
        <div className="-mx-4 overflow-x-auto sm:-mx-5">
            <table className="w-full text-[13px] [&_tr>*:first-child]:ps-4 sm:[&_tr>*:first-child]:ps-5 [&_tr>*:last-child]:pe-4 sm:[&_tr>*:last-child]:pe-5">
                <caption className="px-4 pb-1 text-start text-[12px] font-medium text-subtle sm:px-5">
                    {caption}
                </caption>
                <thead>
                    <tr className="border-b border-line text-[12px] text-muted">
                        <th scope="col" className="py-1.5 text-start font-medium">
                            {head}
                        </th>
                        <th scope="col" className="px-2 py-1.5 text-end font-medium">
                            {t('system.ai.requests')}
                        </th>
                        <th scope="col" className="px-2 py-1.5 text-end font-medium">
                            {t('system.ai.input')}
                        </th>
                        <th scope="col" className="py-1.5 text-end font-medium">
                            {t('system.ai.output')}
                        </th>
                    </tr>
                </thead>
                <tbody className="divide-y divide-line">
                    {rows.map((r) => (
                        <tr key={r.key}>
                            <th scope="row" className="py-1.5 text-start font-normal">
                                {r.name}
                            </th>
                            <td className="px-2 py-1.5 text-end tabular-nums">{formatNumber(r.requests)}</td>
                            <td className="px-2 py-1.5 text-end tabular-nums">{formatNumber(r.input)}</td>
                            <td className="py-1.5 text-end tabular-nums">{formatNumber(r.output)}</td>
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    );
}

// MailLine says in one sentence how the site sends email, and links to
// the Mail page.
function MailLine({ mail }: { mail: SystemMail }) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const warning = mail.managed && !mail.setUp;
    return (
        <Section
            id="mail"
            title={t('system.section.mail')}
            actions={
                pannier.tools.mail ? (
                    <Link
                        href={paths.mail}
                        className="text-[13px] font-medium text-accent-text underline-offset-2 hover:underline"
                    >
                        {t('system.mail.open')}
                    </Link>
                ) : undefined
            }
        >
            <p className="flex items-start gap-2.5 text-[13px]">
                {warning ? (
                    <TriangleAlert className="mt-px size-4 shrink-0 text-warning" aria-hidden />
                ) : (
                    <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
                )}
                <span>{mailText(mail)}</span>
            </p>
        </Section>
    );
}

function mailText(mail: SystemMail): string {
    if (!mail.managed) {
        return t('system.mail.code', { mailer: mail.mailer });
    }
    if (!mail.setUp) {
        return t('system.mail.notSetUp');
    }
    if (mail.kind === 'smtp') {
        return t('system.mail.smtp', { host: mail.host });
    }
    return t('system.mail.resend');
}

const statusIcons: Record<SystemCheck['status'], { icon: LucideIcon; className: string; label: MessageKey }> = {
    ok: { icon: CircleCheck, className: 'text-success', label: 'system.status.ok' },
    warn: { icon: TriangleAlert, className: 'text-warning', label: 'system.status.warn' },
    fail: { icon: CircleX, className: 'text-danger', label: 'system.status.fail' },
};

// The names of pannier:doctor's checks, by the id the server sends.
const checkTitles: Record<string, MessageKey> = {
    runtime: 'system.check.runtime',
    toolchain: 'system.check.toolchain',
    configuration: 'system.check.configuration',
    adminLanguages: 'system.check.adminLanguages',
    database: 'system.check.database',
    migrations: 'system.check.migrations',
    backups: 'system.check.backups',
    audit: 'system.check.audit',
    directories: 'system.check.directories',
    hooks: 'system.check.hooks',
    searchEngines: 'system.check.searchEngines',
    production: 'system.check.production',
    mail: 'system.check.mail',
    demoContent: 'system.check.demoContent',
    goTypes: 'system.check.goTypes',
};

function checkTitle(id: string): string {
    const key = checkTitles[id];
    return key ? t(key) : id;
}

function tally(groups: SystemCheckGroup[]) {
    const all = groups.flatMap((g) => g.checks);
    return {
        total: all.length,
        failed: all.filter((c) => c.status === 'fail').length,
        warned: all.filter((c) => c.status === 'warn').length,
    };
}

// Health is pannier:doctor's report: a summary that screen readers hear
// when the checks finish, then each check with what it found and how to
// fix it. The checks' own sentences are pannier:doctor's, in English, as
// the command prints them.
function Health({ checks, running, onRun }: { checks?: SystemCheckGroup[]; running: boolean; onRun: () => void }) {
    const skeleton = useDelayedFlag(running);
    const counts = checks ? tally(checks) : undefined;
    let summary = '';
    if (counts && !running) {
        summary =
            counts.failed + counts.warned === 0
                ? t('system.health.passed', { count: counts.total })
                : t('system.health.problems', {
                      failed: counts.failed,
                      warned: counts.warned,
                      total: counts.total,
                  });
    }
    return (
        <Section
            id="health"
            title={t('system.section.health')}
            intro={t('system.health.intro')}
            actions={
                <Button tone="secondary" size="sm" onClick={onRun} disabled={running}>
                    <RefreshCw
                        className={`size-3.5 ${running ? 'animate-spin motion-reduce:animate-none' : ''}`}
                        aria-hidden
                    />
                    {t('system.health.run')}
                </Button>
            }
        >
            <p role="status" className="mb-3 text-[13px] font-medium empty:hidden">
                {running ? <span className="sr-only">{t('system.health.running')}</span> : summary}
            </p>
            <div aria-busy={running || undefined}>
                {skeleton ? <HealthSkeleton /> : checks && <CheckList groups={checks} />}
            </div>
        </Section>
    );
}

function HealthSkeleton() {
    return (
        <div className="space-y-4">
            {[0, 1, 2].map((i) => (
                <div key={i} className="space-y-2">
                    <SkeletonText className="text-[13px]" width="30%" />
                    <SkeletonText className="text-[13px]" lines={2} width="90%" />
                </div>
            ))}
        </div>
    );
}

// CheckList shows the checks that need attention, by check; those that
// passed wait behind a disclosure, so the problems are what one sees.
function CheckList({ groups }: { groups: SystemCheckGroup[] }) {
    const problems = groups
        .map((g) => ({ ...g, checks: g.checks.filter((c) => c.status !== 'ok') }))
        .filter((g) => g.checks.length > 0);
    const passed = groups.reduce((n, g) => n + g.checks.filter((c) => c.status === 'ok').length, 0);
    return (
        <div className="space-y-4">
            {problems.length > 0 && <CheckGroups groups={problems} />}
            {passed > 0 && (
                <details className="group text-[13px]">
                    <summary className="w-fit cursor-pointer rounded-md font-medium text-accent-text underline-offset-2 hover:underline">
                        {t('system.health.showPassed', { count: passed })}
                    </summary>
                    <div className="mt-3">
                        <CheckGroups groups={groups} />
                    </div>
                </details>
            )}
        </div>
    );
}

function CheckGroups({ groups }: { groups: SystemCheckGroup[] }) {
    return (
        <div className="space-y-4">
            {groups.map((group) => (
                <div key={group.id}>
                    <h3 className="mb-1.5 text-[13px] font-semibold">{checkTitle(group.id)}</h3>
                    <ul className="space-y-1.5">
                        {group.checks.map((check, i) => (
                            <CheckRow key={i} check={check} />
                        ))}
                    </ul>
                </div>
            ))}
        </div>
    );
}

function CheckRow({ check }: { check: SystemCheck }) {
    const s = statusIcons[check.status] ?? statusIcons.warn;
    const Icon = s.icon;
    return (
        <li className="flex items-start gap-2.5 text-[13px]">
            <Icon className={`mt-px size-4 shrink-0 ${s.className}`} role="img" aria-label={t(s.label)} />
            <div className="min-w-0 break-words">
                <span lang="en">
                    <span className="font-medium">{check.name}</span>
                    {/* i18n-ignore: punctuation between pannier:doctor's own text */}
                    {': '}
                    {check.message}
                </span>
                {check.fix && (
                    <p className="mt-0.5 text-[12px] text-muted">
                        <Trans
                            k="system.health.fix"
                            params={{ fix: check.fix }}
                            values={{ fix: <span lang="en">{check.fix}</span> }}
                        />
                    </p>
                )}
            </div>
        </li>
    );
}

// diagnostics is the page as plain text, for a support request. It holds
// what the page shows and nothing more, so no secret.
function diagnostics(
    site: string,
    sections: SystemSection[],
    mail: SystemMail | null,
    checks?: SystemCheckGroup[],
    performance?: SystemPerformance,
    ai?: AISystem | null,
): string {
    const lines = [t('system.diagnostics.heading', { site, when: new Date().toISOString() }), ''];
    for (const section of sections) {
        lines.push(sectionTitle(section.id));
        for (const item of section.items) {
            lines.push(`  ${itemLabel(item.id, site)}: ${plainValue(item)} (${plainSource(item.source)})`);
        }
        lines.push('');
    }
    if (mail) {
        lines.push(t('system.section.mail'), `  ${mailText(mail)}`, '');
    }
    if (ai) {
        lines.push(t('system.section.ai'), `  ${aiText(ai)}`, '');
    }
    if (checks) {
        lines.push(t('system.section.health'));
        for (const group of checks) {
            lines.push(`  ${checkTitle(group.id)}`);
            for (const c of group.checks) {
                lines.push(`    [${c.status}] ${c.name}: ${c.message}`);
                if (c.fix) {
                    lines.push(`           ${t('system.health.fix', { fix: c.fix })}`);
                }
            }
        }
    }
    if (performance) {
        lines.push('', t('system.section.performance'), `  ${performanceIntro(performance)}`);
        if (performance.suggestions.length === 0) {
            lines.push(`  ${performanceNone(performance)}`);
        }
        for (const s of performance.suggestions) {
            lines.push(`  - ${suggestionText(s, performance.slowMs)}`);
        }
    }
    return lines.join('\n') + '\n';
}

function performanceIntro(p: SystemPerformance): string {
    return t('system.performance.intro', { since: formatDate(p.since) });
}

function performanceNone(p: SystemPerformance): string {
    return t('system.performance.none', { ms: formatNumber(p.slowMs), records: formatNumber(p.minRecords) });
}

function suggestionParams(s: IndexSuggestion, slowMs: number) {
    return {
        collection: s.collectionLabel || s.collection,
        field: s.fieldLabel || s.field,
        slow: formatNumber(s.slow),
        lists: formatNumber(s.lists),
        ms: formatNumber(slowMs),
        average: formatNumber(s.averageMs, { maximumFractionDigits: 0 }),
        records: formatNumber(s.records),
    };
}

const suggestionKeys = {
    sort: 'system.performance.sort',
    filter: 'system.performance.filter',
} as const satisfies Record<IndexSuggestion['use'], MessageKey>;

function suggestionText(s: IndexSuggestion, slowMs: number): string {
    const fix = t('system.performance.fix', {
        field: s.field,
        option: 'schema.Indexed',
        command: 'pannier:migrate',
    });
    return `${t(suggestionKeys[s.use], suggestionParams(s, slowMs))} ${fix}`;
}

// Performance suggests schema.Indexed for fields that lists often sort or
// filter by and that are often slow (ADR 0049). The schema is Go code, so
// the page says what to change and does not change it.
function Performance({ performance }: { performance?: SystemPerformance }) {
    const skeleton = useDelayedFlag(performance === undefined);
    return (
        <Section
            id="performance"
            title={t('system.section.performance')}
            intro={performance ? performanceIntro(performance) : t('system.performance.introLoading')}
        >
            <div aria-busy={performance === undefined || undefined}>
                {skeleton && <SkeletonText className="text-[13px]" lines={2} width="80%" />}
                {performance && performance.suggestions.length === 0 && (
                    <p className="flex items-start gap-2.5 text-[13px]">
                        <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
                        <span>{performanceNone(performance)}</span>
                    </p>
                )}
                {performance && performance.suggestions.length > 0 && (
                    <>
                        <ul className="space-y-3">
                            {performance.suggestions.map((s) => (
                                <SuggestionRow key={`${s.collection}.${s.field}`} s={s} slowMs={performance.slowMs} />
                            ))}
                        </ul>
                        <p className="mt-3 text-[12px] text-muted">{t('system.performance.verify')}</p>
                    </>
                )}
            </div>
        </Section>
    );
}

function SuggestionRow({ s, slowMs }: { s: IndexSuggestion; slowMs: number }) {
    return (
        <li className="flex items-start gap-2.5 text-[13px]">
            <Gauge className="mt-px size-4 shrink-0 text-warning" aria-hidden />
            <div className="min-w-0 break-words">
                <p>{t(suggestionKeys[s.use], suggestionParams(s, slowMs))}</p>
                <p className="mt-0.5 text-[12px] text-muted">
                    <Trans
                        k="system.performance.fix"
                        params={{ field: s.field, option: 'schema.Indexed', command: 'pannier:migrate' }}
                        values={{
                            field: code(s.field),
                            option: code('schema.Indexed'),
                            command: code('pannier:migrate'),
                        }}
                    />
                </p>
            </div>
        </li>
    );
}
