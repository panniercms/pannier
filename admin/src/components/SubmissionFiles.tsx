import { Download, FileText, TriangleAlert } from 'lucide-react';

import { t } from '@/lib/i18n';
import { formatBytes } from '@/lib/media';

import { buttonClass } from '@/components/ui';

// SubmissionFile is a file a visitor sent with a form (ADR 0034, phase 4).
export interface SubmissionFile {
    id: string;
    name: string;
    type: string;
    typeName: string;
    size: number;
    href: string;
}

// SubmissionFiles lists files a visitor sent: each one's name, kind and
// size, and a link that downloads it. The admin never opens or shows a
// visitor's file: no preview, no thumbnail, and the download is an
// attachment the server sends.
export function SubmissionFiles({ files }: { files: SubmissionFile[] }) {
    return (
        <ul className="space-y-1.5">
            {files.map((f) => (
                <li
                    key={f.id}
                    className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-line px-3 py-2"
                >
                    <FileText className="size-4 shrink-0 text-muted" aria-hidden />
                    <span className="min-w-0 flex-1">
                        <span className="block text-[13px] font-medium break-all">{f.name}</span>
                        <span className="block text-[12px] text-muted">
                            {t('submissions.fileMeta', { type: f.typeName || f.type, size: formatBytes(f.size) })}
                        </span>
                    </span>
                    <a
                        href={f.href}
                        download
                        className={buttonClass('secondary', 'sm')}
                        aria-label={t('submissions.downloadFile', { name: f.name })}
                    >
                        <Download className="size-3.5" aria-hidden />
                        {t('submissions.download')}
                    </a>
                </li>
            ))}
        </ul>
    );
}

// FilesWarning is the note above files visitors sent.
export function FilesWarning() {
    return (
        <p role="note" className="flex items-start gap-2 rounded-lg bg-warning-soft px-3 py-2 text-[13px]">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden />
            <span>{t('submissions.filesWarning')}</span>
        </p>
    );
}
