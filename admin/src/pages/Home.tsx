import { Head, Link, usePage } from '@inertiajs/react';
import { Pencil, TriangleAlert } from 'lucide-react';
import { useState } from 'react';

import Dashboard from '@/components/Dashboard';
import Studio from '@/components/Studio';
import { Trans } from '@/components/Trans';
import { Button, cardClass, Kbd, Page } from '@/components/ui';
import { timeAgo } from '@/lib/format';
import { formatList, formatNumber, t } from '@/lib/i18n';
import { modKey } from '@/lib/keys';
import { usePaths } from '@/lib/paths';
import { useViewOnly } from '@/lib/viewingAs';
import type {
    CollectionSummary,
    DashboardLayout,
    DashboardRole,
    MailWarning,
    SharedProps,
    WidgetDef,
    WidgetResult,
} from '@/types';

interface Props {
    collections: CollectionSummary[];
    // The dashboard (ADR 0047): the layout the reader sees, each placed
    // widget's data by its ID, and the widgets they may add.
    layout: DashboardLayout;
    widgets: Record<string, WidgetResult>;
    gallery: WidgetDef[];
    // Whether the reader may set the site's default layout, and roles'.
    canEditDefault: boolean;
    // The roles whose default may be edited, while editing a default.
    roles: DashboardRole[] | null;
    maxWidgets: number;
    // Set when email is not set up, for people who may read the Mail tool
    // (ADR 0035).
    mailWarning: MailWarning | null;
    // Emails that failed in the last 24 hours, for whoever may read the
    // Mail tool (ADR 0035, section 5).
    mailFailures: { count: number; href: string } | null;
    // New submissions and failed notifications of the forms the reader may
    // read (ADR 0034), or null.
    submissions: HomeSubmissions | null;
    // Webhooks turned off, or paused by a rule, for whoever may read the
    // Webhooks tool (ADR 0045), or null.
    webhookWarning: { webhooks: { id: string; name: string; href: string }[]; href: string } | null;
}

interface HomeSubmissions {
    new: number;
    forms: { id: string; title: string; new: number; total: number; href: string }[];
    failed: { id: string; form: string; recipient: string; at: string; href: string }[];
    failedTotal: number;
}

// Home is a calm dashboard (ADR 0022): a greeting, what needs the reader
// now (mail, webhooks, form submissions), then the widgets they arranged,
// or the site's default (ADR 0047, components/Dashboard.tsx). Edit
// dashboard rearranges them; with ?layout=default, someone who may opens
// the site's default in the editor.
export default function Home({
    collections,
    layout,
    widgets,
    gallery,
    canEditDefault,
    roles,
    maxWidgets,
    mailWarning,
    mailFailures,
    submissions,
    webhookWarning,
}: Props) {
    const { pannier, auth } = usePage<SharedProps>().props;
    const paths = usePaths();
    const first = auth.user?.name.split(' ')[0] ?? '';
    // View as is read-only: the dashboard is not edited (ADR 0043).
    const viewOnly = useViewOnly();
    const [editing, setEditing] = useState(layout.editing === 'default' && !viewOnly);
    const roleLabel = roles?.find((r) => r.name === layout.role)?.label ?? layout.role;
    const isDefault = layout.editing === 'default';

    return (
        <Page
            width="wide"
            title={
                !isDefault
                    ? greeting(first)
                    : layout.role
                      ? t('dashboard.roleDefaultTitle', { role: roleLabel })
                      : t('dashboard.defaultTitle')
            }
            description={
                isDefault ? (
                    layout.role ? (
                        t('dashboard.roleDefaultDescription')
                    ) : (
                        t('dashboard.defaultDescription')
                    )
                ) : (
                    // A key to press means nothing on a touch screen.
                    <span className="pointer-coarse:hidden">
                        <Trans
                            k="home.hint"
                            params={{ shortcut: `${modKey}K` }}
                            values={{
                                kbd: () => (
                                    <span className="inline-flex translate-y-[-1px] gap-0.5 align-middle">
                                        <Kbd>{modKey}</Kbd>
                                        {/* i18n-ignore: a key name */}
                                        <Kbd>K</Kbd>
                                    </span>
                                ),
                            }}
                        />
                    </span>
                )
            }
            actions={
                editing || viewOnly ? undefined : (
                    <Button tone="secondary" onClick={() => setEditing(true)}>
                        <Pencil className="size-3.5" aria-hidden />
                        {t('dashboard.edit')}
                    </Button>
                )
            }
        >
            <Head title={t('app.pageTitle', { title: t('home.title'), site: pannier.name })} />
            <div className="space-y-6">
                {mailWarning && <MailNotice warning={mailWarning} href={paths.mail} />}
                {mailFailures && (
                    <div role="status" className="flex items-start gap-2.5 rounded-xl bg-danger-soft p-3.5 text-[13px]">
                        <TriangleAlert className="mt-px size-4 shrink-0 text-danger" aria-hidden />
                        <span className="flex-1">{t('home.mail.failures', { count: mailFailures.count })}</span>
                        <Link
                            href={mailFailures.href}
                            className="shrink-0 font-medium text-accent-text hover:underline"
                        >
                            {t('home.mail.openLog')}
                        </Link>
                    </div>
                )}
                {webhookWarning && (
                    <div
                        role="status"
                        className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl bg-warning-soft px-4 py-3 text-[13px]"
                    >
                        <TriangleAlert className="size-4 shrink-0 text-warning" aria-hidden />
                        <span className="min-w-0 flex-1">
                            {t('home.webhooks.off', {
                                count: webhookWarning.webhooks.length,
                                names: formatList(webhookWarning.webhooks.map((w) => w.name)),
                            })}
                        </span>
                        <Link href={webhookWarning.href} className="font-medium text-accent-text hover:underline">
                            {t('home.webhooks.open')}
                        </Link>
                    </div>
                )}
                {submissions?.forms && <SubmissionsCard submissions={submissions} />}
                <Dashboard
                    layout={layout}
                    widgets={widgets}
                    gallery={gallery}
                    collections={collections}
                    canEditDefault={canEditDefault}
                    roles={roles}
                    maxWidgets={maxWidgets}
                    editing={editing}
                    onEditing={setEditing}
                />
            </div>
        </Page>
    );
}

Home.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

function greeting(name: string): string {
    const h = new Date().getHours();
    const period = h < 5 ? 'evening' : h < 12 ? 'morning' : h < 18 ? 'afternoon' : 'evening';
    return name ? t(`home.${period}Named`, { name }) : t(`home.${period}`);
}

// MailNotice says that email is not set up, with a way to the Mail tool.
function MailNotice({ warning, href }: { warning: MailWarning; href: string }) {
    let text: string;
    switch (warning.reason) {
        case 'unreadable':
            text = t('home.mail.unreadable');
            break;
        case 'incomplete':
            text = t('home.mail.incomplete');
            break;
        case 'log':
            text = t('home.mail.log');
            break;
        default:
            text = warning.local ? t('home.mail.local') : t('home.mail.none');
    }
    return (
        <div
            role="status"
            className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl bg-warning-soft px-4 py-3 text-[13px]"
        >
            <TriangleAlert className="size-4 shrink-0 text-warning" aria-hidden />
            <span className="min-w-0 flex-1">{text}</span>
            <Link href={href} className="font-medium text-accent-text hover:underline">
                {t('home.mail.open')}
            </Link>
        </div>
    );
}

// SubmissionsCard lists the forms with new submissions, and the
// notifications that could not be sent, so a lost lead is seen (ADR 0034,
// section 5).
function SubmissionsCard({ submissions }: { submissions: HomeSubmissions }) {
    const { pannier } = usePage<SharedProps>().props;
    const withNew = submissions.forms.filter((f) => f.new > 0);
    if (withNew.length === 0 && submissions.failedTotal === 0) {
        return null;
    }
    return (
        <section aria-labelledby="submissions-heading" className={`${cardClass} space-y-3 p-4`}>
            <div className="flex items-baseline justify-between gap-2">
                <h2 id="submissions-heading" className="text-[13px] font-semibold text-muted">
                    {t('home.submissions.title')}
                </h2>
                <Link href={`${pannier.path}/submissions`} className="text-[13px] text-accent-text hover:underline">
                    {t('home.submissions.all', { count: submissions.new, n: formatNumber(submissions.new) })}
                </Link>
            </div>
            {withNew.length > 0 && (
                <ul className="space-y-1">
                    {withNew.map((f) => (
                        <li key={f.id}>
                            <Link
                                href={`${f.href}?status=new`}
                                className="text-[13px] text-accent-text hover:underline"
                            >
                                {t('home.submissions.new', { form: f.title, count: f.new })}
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
            {submissions.failedTotal > 0 && (
                <div role="status" className="space-y-1.5 rounded-lg bg-danger-soft px-3 py-2.5 text-[13px]">
                    <p className="flex items-center gap-2 font-medium text-danger">
                        <TriangleAlert className="size-4 shrink-0" aria-hidden />
                        {t('home.submissions.failed', { count: submissions.failedTotal })}
                    </p>
                    <ul className="space-y-1">
                        {submissions.failed.map((m) => (
                            <li key={m.id}>
                                <Link href={m.href} className="text-accent-text hover:underline">
                                    {t('home.submissions.failedItem', {
                                        form: m.form,
                                        recipient: m.recipient,
                                        when: timeAgo(m.at),
                                    })}
                                </Link>
                            </li>
                        ))}
                    </ul>
                </div>
            )}
        </section>
    );
}
