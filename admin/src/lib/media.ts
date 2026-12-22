import { createContext } from 'react';

import { formatNumber, t } from '@/lib/i18n';
import { currentLocale } from '@/lib/locales';
import type { FocalPoint, MediaFolder, MediaFolders, MediaItem } from '@/types';

// Helpers for the media library page and the media pickers.

// KnownMedia holds library items an input may show besides the record's
// own, by ID, such as the image the Search engines card suggests.
export const KnownMedia = createContext<Record<string, MediaItem>>({});

// xsrfToken reads the token Laravel Go keeps in the XSRF-TOKEN cookie, which
// a fetch must send back for the server to accept a write.
export function xsrfToken(): string {
    const match = document.cookie.match(/(?:^|;\s*)XSRF-TOKEN=([^;]*)/);
    return match?.[1] ? decodeURIComponent(match[1]) : '';
}

export class UploadError extends Error {}

// UploadTarget is where an upload goes (ADR 0044): a folder by its ID,
// or by its path, which the server makes when it is missing (a field's
// upload folder). Neither is the top level.
export type UploadTarget = { folder?: string; folderPath?: string };

// uploadFile sends one file to the library and returns the new item, or
// throws an UploadError with the server's message. Alt text given here is
// in the content locale on view (ADR 0055, section 6).
export async function uploadFile(root: string, file: File, alt?: string, to: UploadTarget = {}): Promise<MediaItem> {
    const body = new FormData();
    body.append('file', file);
    if (alt) {
        body.append('alt', alt);
    }
    if (to.folderPath) {
        body.append('folder_path', to.folderPath);
    } else if (to.folder) {
        body.append('folder', to.folder);
    }
    let response: Response;
    try {
        const locale = currentLocale();
        response = await fetch(`${root}/media${locale ? `?locale=${encodeURIComponent(locale)}` : ''}`, {
            method: 'POST',
            body,
            headers: { Accept: 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
        });
    } catch {
        throw new UploadError(t('media.couldNotSend', { name: file.name }));
    }
    const data = (await response.json().catch(() => ({}))) as {
        message?: string;
        errors?: Record<string, string[]>;
    } & Partial<MediaItem>;
    if (!response.ok) {
        const first = data.errors ? Object.values(data.errors).flat()[0] : undefined;
        throw new UploadError(
            t('media.uploadFailed', {
                name: file.name,
                reason: first ?? data.message ?? t('media.uploadFailedReason'),
            }),
        );
    }
    return data as MediaItem;
}

// LibraryScope is where a picker looks (ADR 0044, section 8): a folder's
// ID, ROOT for the files in no folder, or '' for the whole library, which
// is the picker's top level; and with all, a search covers the whole
// library from inside a folder.
export type LibraryScope = { folder: string; all?: boolean };

// ROOT names the files in no folder to the server.
export const ROOT = 'root';

// searchLibrary fetches one page of the library for a picker. Without a
// search, a folder's own files; with one, the folder's and those of the
// folders inside it, or the whole library at the top level or with all.
export async function searchLibrary(
    root: string,
    q: string,
    type: string,
    offset: number,
    signal?: AbortSignal,
    scope: LibraryScope = { folder: '' },
): Promise<{ data: MediaItem[]; total: number }> {
    const params = new URLSearchParams({ q, type, offset: String(offset) });
    if (scope.folder) {
        params.set('folder', scope.folder);
    }
    if (scope.all) {
        params.set('all', '1');
    }
    // Alt text in the content locale on view.
    const locale = currentLocale();
    if (locale) {
        params.set('locale', locale);
    }
    const response = await fetch(`${root}/media/search?${params}`, { headers: { Accept: 'application/json' }, signal });
    if (!response.ok) {
        return { data: [], total: 0 };
    }
    return response.json();
}

// fetchFolders fetches the library's folders for a picker's tree, or null
// when they cannot be read.
export async function fetchFolders(root: string, signal?: AbortSignal): Promise<MediaFolders | null> {
    const response = await fetch(`${root}/media/folders`, { headers: { Accept: 'application/json' }, signal });
    if (!response.ok) {
        return null;
    }
    return response.json();
}

// folderByPath finds the folder at a path such as "Campaigns/Spring",
// comparing names without case as the server does, or returns undefined
// while it does not exist yet.
export function folderByPath(folders: MediaFolder[], path: string): MediaFolder | undefined {
    const names = path
        .split('/')
        .map((n) => n.trim().toLocaleLowerCase())
        .filter((n) => n !== '');
    if (names.length === 0) {
        return undefined;
    }
    return folders.find(
        (f) => f.path.length === names.length && f.path.every((n, i) => n.toLocaleLowerCase() === names[i]),
    );
}

// folderPathLabel writes a field's upload folder as the library does: its
// names with " / " between them. Folder names are data, never translated.
export function folderPathLabel(path: string): string {
    return path
        .split('/')
        .map((n) => n.trim())
        .filter((n) => n !== '')
        .join(' / ');
}

// accepts reports whether a MIME type matches a field's patterns, as
// schema.Field.Accepts does: an exact type, or "image/*" for a family.
export function accepts(patterns: string[] | null | undefined, mimeType: string): boolean {
    if (!patterns || patterns.length === 0) {
        return true;
    }
    return patterns.some((p) => (p.endsWith('/*') ? mimeType.startsWith(p.slice(0, -1)) : p === mimeType));
}

// acceptFilter turns a field's patterns into the library's type filter when
// they name one family, such as "image/*" → "image/".
export function acceptFilter(patterns: string[] | null | undefined): string {
    if (patterns?.length === 1 && patterns[0]?.endsWith('/*')) {
        return patterns[0].slice(0, -1);
    }
    return '';
}

// acceptAttribute is the file input's accept attribute.
export function acceptAttribute(patterns: string[] | null | undefined, types: string[]): string {
    return (patterns && patterns.length > 0 ? patterns : types).join(',');
}

// thumbnailURL is the address of an image's thumbnail variant, or of the
// original when it has none.
export function thumbnailURL(item: Pick<MediaItem, 'url' | 'variants'>): string | null {
    return item.variants?.thumbnail?.url ?? item.url;
}

// cropPosition is the CSS object-position that shows the part of an image
// a cover crop to the shape frameW × frameH keeps, as the server cuts it
// (ImagePreset.plan in store/images.go): the largest rectangle of that
// shape centred on the focal point and kept inside the image.
export function cropPosition(
    width: number | null,
    height: number | null,
    focal: FocalPoint | null,
    frameW: number,
    frameH: number,
): string {
    const fx = focal?.x ?? 0.5;
    const fy = focal?.y ?? 0.5;
    if (!width || !height || frameW <= 0 || frameH <= 0) {
        return `${fx * 100}% ${fy * 100}%`;
    }
    const place = (point: number, size: number, cut: number) => {
        if (cut >= size) {
            return 50;
        }
        const start = Math.min(Math.max(point * size - cut / 2, 0), size - cut);
        return (start / (size - cut)) * 100;
    };
    if (width * frameH > height * frameW) {
        return `${place(fx, width, (height * frameW) / frameH)}% 50%`;
    }
    return `50% ${place(fy, height, (width * frameH) / frameW)}%`;
}

export function isImage(item: Pick<MediaItem, 'mime_type'>): boolean {
    return item.mime_type.startsWith('image/');
}

export function formatBytes(n: number): string {
    if (n < 1024) {
        return t('media.bytes', { value: formatNumber(n) });
    }
    if (n < 1024 * 1024) {
        const digits = n < 10 * 1024 ? 1 : 0;
        const value = formatNumber(n / 1024, { minimumFractionDigits: digits, maximumFractionDigits: digits });
        return t('media.kilobytes', { value });
    }
    return t('media.megabytes', { value: formatNumber(n / (1024 * 1024), { maximumFractionDigits: 1 }) });
}

// typeLabel names a MIME type for people: "PNG image", "PDF".
export function typeLabel(mimeType: string): string {
    const [family, sub = ''] = mimeType.split('/');
    const name = sub.replace(/^x-/, '').replace('jpeg', 'jpg').replace('mpeg', 'mp3').toUpperCase();
    switch (family) {
        case 'image':
            return t('media.typeImage', { name });
        case 'video':
            return t('media.typeVideo', { name });
        case 'audio':
            return t('media.typeAudio', { name });
    }
    return name || mimeType;
}

export function typeFilters() {
    return [
        { value: '', label: t('media.filter.all') },
        { value: 'image/', label: t('media.filter.images') },
        { value: 'video/', label: t('media.filter.video') },
        { value: 'audio/', label: t('media.filter.audio') },
        { value: 'application/pdf', label: t('media.filter.pdfs') },
    ];
}

// leavesFile says whether a visit asked for while the library's file
// dialog has unsaved changes would lose them. A GET to another address
// does: the previous or next file, closing, a link in the sidebar. A
// visit that stays on the file does not: one to the address on view, or
// a partial reload of the list behind the dialog that leaves the file as
// it is, such as the search a person typed just before opening the file,
// which fires a moment later.
export function leavesFile(
    visit: { method: string; url: URL; only: string[] },
    here: { pathname: string; search: string },
): boolean {
    if (visit.method !== 'get') {
        return false;
    }
    if (visit.url.pathname !== here.pathname) {
        return true;
    }
    if (visit.url.search === here.search) {
        return false;
    }
    return visit.only.length === 0 || visit.only.includes('selected');
}
