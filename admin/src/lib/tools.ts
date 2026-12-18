import { usePage } from '@inertiajs/react';
import {
    Activity,
    ClipboardCheck,
    Images,
    Inbox,
    ListChecks,
    Mail,
    Package,
    ServerCog,
    ShieldCheck,
    Sparkles,
    UsersRound,
    Webhook,
    Workflow,
    type LucideIcon,
} from 'lucide-react';

import { t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { SharedProps } from '@/types';

// The admin's tools besides content, as data: the sidebar draws them and
// the command palette offers them under "Go to". Each shows only when the
// server says the user may use it (the shared `pannier.tools`).
//
// The "main" group sits under Content: the tools of everyone's work, Media
// and Activity (each person sees the changes their roles let them read).
// The "settings" group under it is how the site is set up: people, roles,
// mail and the system. A new tool is one more entry here, in the order the
// sidebar shows it; API tokens, webhooks and backups belong in settings.

export type ToolGroup = 'main' | 'settings';

export interface Tool {
    id: string;
    label: string;
    // The rail's name, when the language has a shorter one than label.
    short?: string;
    icon: LucideIcon;
    href: string;
    // The page components that count as this tool, for aria-current.
    page: string;
    pages?: string[];
    group: ToolGroup;
}

export function useTools(): Tool[] {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const tools: (Tool & { enabled: boolean | undefined })[] = [
        {
            id: 'media',
            label: t('nav.media'),
            icon: Images,
            href: paths.media,
            page: 'Media',
            group: 'main',
            enabled: pannier.tools.media,
        },
        {
            id: 'activity',
            label: t('nav.activity'),
            short: t('nav.short.activity'),
            icon: Activity,
            href: paths.activity,
            page: 'Activity',
            group: 'main',
            enabled: pannier.tools.activity,
        },
        {
            id: 'reviews',
            label: t('nav.reviews'),
            short: t('nav.short.reviews'),
            icon: ClipboardCheck,
            href: `${paths.root}/reviews`,
            page: 'Reviews',
            group: 'main',
            enabled: pannier.tools.reviews,
        },
        {
            id: 'releases',
            label: t('nav.releases'),
            icon: Package,
            href: `${paths.root}/releases`,
            page: 'Releases',
            pages: ['Release'],
            group: 'main',
            enabled: pannier.tools.releases,
        },
        {
            id: 'submissions',
            label: t('nav.submissions'),
            short: t('nav.short.submissions'),
            icon: Inbox,
            href: `${paths.root}/submissions`,
            page: 'SubmissionsTool',
            group: 'main',
            enabled: pannier.tools.submissions,
        },
        {
            id: 'users',
            label: t('nav.users'),
            icon: UsersRound,
            href: paths.users,
            page: 'Users',
            group: 'settings',
            enabled: pannier.tools.users,
        },
        {
            id: 'roles',
            label: t('nav.roles'),
            icon: ShieldCheck,
            href: paths.roles,
            page: 'Roles',
            group: 'settings',
            enabled: pannier.tools.roles,
        },
        {
            id: 'workflows',
            label: t('nav.workflows'),
            icon: Workflow,
            href: `${paths.root}/workflows`,
            page: 'Workflows',
            group: 'settings',
            enabled: pannier.tools.workflows,
        },
        {
            id: 'webhooks',
            label: t('nav.webhooks'),
            icon: Webhook,
            href: `${paths.root}/webhooks`,
            page: 'Webhooks',
            pages: ['Webhook'],
            group: 'settings',
            enabled: pannier.tools.webhooks,
        },
        {
            id: 'mail',
            label: t('nav.mail'),
            icon: Mail,
            href: paths.mail,
            page: 'Mail',
            pages: ['MailLog'],
            group: 'settings',
            enabled: pannier.tools.mail,
        },
        {
            // AI in the editor (ADR 0053), beside Mail: who may set up mail
            // sets it up.
            id: 'ai',
            label: t('nav.ai'),
            icon: Sparkles,
            href: paths.ai,
            page: 'AI',
            group: 'settings',
            enabled: pannier.tools.ai,
        },
        {
            // Background work (ADR 0050, section 6): queued and failed
            // jobs and the workflows' runs, beside System.
            id: 'jobs',
            label: t('nav.jobs'),
            icon: ListChecks,
            href: `${paths.root}/jobs`,
            page: 'Jobs',
            group: 'settings',
            enabled: pannier.tools.jobs,
        },
        {
            id: 'system',
            label: t('nav.system'),
            icon: ServerCog,
            href: paths.system,
            page: 'System',
            group: 'settings',
            enabled: pannier.tools.system,
        },
    ];
    return tools.filter((tool) => tool.enabled);
}

// isCurrentTool reports whether the page component belongs to tool.
export function isCurrentTool(tool: Tool, component: string): boolean {
    return component === tool.page || (tool.pages ?? []).includes(component);
}
