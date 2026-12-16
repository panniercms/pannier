import { Head, Link, router, usePage } from '@inertiajs/react';
import { ChevronLeft, Eye, Lock } from 'lucide-react';
import { useState } from 'react';

import Studio from '@/components/Studio';
import { Badge, Button, Page, cardClass } from '@/components/ui';
import { t, type MessageKey } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { AccessAction, AccessCollection, AccessTool, Action, Reach, SharedProps } from '@/types';

interface Props {
    person: {
        id: string;
        name: string;
        email: string;
        role: string;
        roleLabel: string;
        super: boolean;
        active: boolean;
        service: boolean;
    };
    collections: AccessCollection[];
    tools: AccessTool[];
    canOpen: boolean;
}

// The words of each action, as the roles matrix names them.
function actionLabel(action: Action): string {
    return t(`roles.action.${action}` as MessageKey);
}

// What an action reaches, as a badge: every record, own records, some
// records (an application's rule), or nothing.
function ReachBadge({ action }: { action: Pick<AccessAction, 'allowed' | 'reach' | 'narrowed'> }) {
    if (!action.allowed || action.reach === 'none') {
        return <Badge tone="neutral">{t('viewAs.reach.none')}</Badge>;
    }
    const reach: Record<Exclude<Reach, 'none'>, MessageKey> = {
        all: action.narrowed ? 'viewAs.reach.some' : 'viewAs.reach.all',
        own: action.narrowed ? 'viewAs.reach.someOwn' : 'viewAs.reach.own',
    };
    return (
        <Badge tone={action.reach === 'all' && !action.narrowed ? 'success' : 'accent'}>{t(reach[action.reach])}</Badge>
    );
}

// ViewAs explains one user's access (ADR 0043, "View as"): for each
// collection, which records each action reaches and why, and the fields
// they may not change, each with the reason the editor would see; then the
// admin's own tools. "Open as" shows the admin as they see it, read-only.
export default function ViewAs({ person, collections, tools, canOpen }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const [busy, setBusy] = useState(false);
    function open() {
        setBusy(true);
        router.post(`${paths.root}/view-as/${person.id}`, {}, { onFinish: () => setBusy(false) });
    }
    const title = t('viewAs.title', { name: person.name });
    return (
        <Page
            width="wide"
            header={
                <header className="mb-4 sm:mb-6">
                    <div className="mb-1">
                        <Link
                            href={`${paths.users}/${person.id}`}
                            className="inline-flex items-center gap-1 rounded-md text-[13px] text-muted hover:text-fg"
                        >
                            <ChevronLeft className="size-4" aria-hidden />
                            {t('viewAs.back', { name: person.name })}
                        </Link>
                    </div>
                    <div className="flex flex-wrap items-start gap-x-4 gap-y-2">
                        <div className="min-w-0 flex-1">
                            <h1 className="text-[24px] leading-tight font-semibold tracking-[-0.02em]">{title}</h1>
                            <p className="mt-1 text-[13px] text-muted">
                                {person.super
                                    ? t('viewAs.superBody', { name: person.name, role: person.roleLabel })
                                    : t('viewAs.body', { name: person.name, role: person.roleLabel })}
                            </p>
                        </div>
                        <Button onClick={open} disabled={!canOpen || busy} aria-describedby="view-as-open-help">
                            <Eye className="size-4" aria-hidden />
                            {t('viewAs.open', { name: person.name })}
                        </Button>
                    </div>
                    <p id="view-as-open-help" className="mt-2 text-[13px] text-muted">
                        {t('viewAs.openHelp')}
                    </p>
                </header>
            }
        >
            <Head title={t('app.pageTitle', { title, site: pannier.name })} />
            <div className="space-y-4">
                {collections.map((c) => (
                    <CollectionAccess key={c.name} collection={c} />
                ))}
                <section aria-labelledby="view-as-tools" className={`${cardClass} p-4 sm:p-5`}>
                    <h2 id="view-as-tools" className="mb-3 text-[15px] font-semibold">
                        {t('viewAs.tools')}
                    </h2>
                    <table className="w-full text-start text-[13px]">
                        <thead className="sr-only">
                            <tr>
                                <th scope="col">{t('viewAs.col.what')}</th>
                                <th scope="col">{t('viewAs.col.access')}</th>
                                <th scope="col">{t('viewAs.col.why')}</th>
                            </tr>
                        </thead>
                        <tbody>
                            {tools.flatMap((tool) =>
                                tool.actions.map((a, i) => (
                                    <tr
                                        key={`${tool.subject}:${a.action}`}
                                        className="border-t border-line first:border-t-0"
                                    >
                                        <th scope="row" className="py-2 pe-3 align-top font-medium">
                                            {i === 0 ? tool.label : <span className="sr-only">{tool.label}</span>}{' '}
                                            <span className="font-normal text-muted">{actionLabel(a.action)}</span>
                                        </th>
                                        <td className="py-2 pe-3 align-top">
                                            <Badge tone={a.allowed ? 'success' : 'neutral'}>
                                                {a.allowed ? t('viewAs.reach.yes') : t('viewAs.reach.none')}
                                            </Badge>
                                        </td>
                                        <td className="py-2 align-top text-muted">{a.reason}</td>
                                    </tr>
                                )),
                            )}
                        </tbody>
                    </table>
                </section>
            </div>
        </Page>
    );
}

function CollectionAccess({ collection }: { collection: AccessCollection }) {
    const id = `view-as-${collection.name}`;
    return (
        <section aria-labelledby={id} className={`${cardClass} p-4 sm:p-5`} data-testid={`access-${collection.name}`}>
            <h2 id={id} className="mb-3 text-[15px] font-semibold">
                {collection.label}
            </h2>
            <table className="w-full text-start text-[13px]">
                <thead className="sr-only">
                    <tr>
                        <th scope="col">{t('viewAs.col.action')}</th>
                        <th scope="col">{t('viewAs.col.access')}</th>
                        <th scope="col">{t('viewAs.col.why')}</th>
                    </tr>
                </thead>
                <tbody>
                    {collection.actions.map((a) => (
                        <tr key={a.action} className="border-t border-line first:border-t-0">
                            <th scope="row" className="w-40 py-2 pe-3 align-top font-medium">
                                {actionLabel(a.action)}
                            </th>
                            <td className="w-36 py-2 pe-3 align-top">
                                <ReachBadge action={a} />
                            </td>
                            <td className="py-2 align-top text-muted">
                                {a.reason}
                                {a.narrowed && a.outside && (
                                    <span className="mt-0.5 block">{t('viewAs.outside', { reason: a.outside })}</span>
                                )}
                            </td>
                        </tr>
                    ))}
                </tbody>
            </table>
            {collection.fields.length > 0 && (
                <>
                    <h3 className="mt-4 mb-2 text-[13px] font-semibold">{t('viewAs.fields')}</h3>
                    <table className="w-full text-start text-[13px]">
                        <thead className="sr-only">
                            <tr>
                                <th scope="col">{t('viewAs.col.field')}</th>
                                <th scope="col">{t('viewAs.col.access')}</th>
                                <th scope="col">{t('viewAs.col.why')}</th>
                            </tr>
                        </thead>
                        <tbody>
                            {collection.fields.map((f) => (
                                <tr key={f.path} className="border-t border-line first:border-t-0">
                                    <th scope="row" className="w-40 py-2 pe-3 align-top font-medium">
                                        <span className="inline-flex items-center gap-1.5">
                                            <Lock className="size-3.5 text-muted" aria-hidden />
                                            {f.label}
                                        </span>
                                    </th>
                                    <td className="w-36 py-2 pe-3 align-top">
                                        <Badge tone={f.state === 'hidden' ? 'danger' : 'warning'}>
                                            {f.state === 'hidden'
                                                ? t('roles.fields.hidden')
                                                : t('roles.fields.readOnly')}
                                        </Badge>
                                    </td>
                                    <td className="py-2 align-top text-muted">{f.reason}</td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </>
            )}
        </section>
    );
}

ViewAs.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;
