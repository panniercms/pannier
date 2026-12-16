import { t } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import type { WebhookResult, WebhookRow, WebhookStatus } from '@/types';

// What the Webhooks tool says about a webhook's state and its messages
// (ADR 0045), and its two JSON calls, Send test and Redeliver.

export function statusLabel(status: WebhookStatus): string {
    switch (status) {
        case 'enabled':
            return t('webhooks.status.enabled');
        case 'paused':
            return t('webhooks.status.paused');
    }
    return t('webhooks.status.disabled');
}

export function statusTone(status: WebhookStatus): 'success' | 'warning' | 'danger' {
    return status === 'enabled' ? 'success' : status === 'paused' ? 'warning' : 'danger';
}

// reasonText says why a webhook is paused or turned off.
export function reasonText(w: Pick<WebhookRow, 'reason' | 'reasonData'>): string {
    switch (w.reason) {
        case 'manual':
            return t('webhooks.reason.manual');
        case 'failing':
            return t('webhooks.reason.failing');
        case 'gone':
            return t('webhooks.reason.gone');
        case 'restored':
            return t('webhooks.reason.restored', { date: w.reasonData.date ?? '' });
        case 'address_changed':
            return t('webhooks.reason.addressChanged', { old: w.reasonData.old ?? '', new: w.reasonData.new ?? '' });
    }
    return '';
}

export function messageStatusLabel(status: string): string {
    switch (status) {
        case 'pending':
            return t('webhooks.message.pending');
        case 'delivered':
            return t('webhooks.message.delivered');
    }
    return t('webhooks.message.failed');
}

export function messageStatusTone(status: string): 'success' | 'warning' | 'danger' {
    return status === 'delivered' ? 'success' : status === 'pending' ? 'warning' : 'danger';
}

// failureText says what a failure code means.
export function failureText(code: string): string {
    switch (code) {
        case '':
            return '';
        case 'timeout':
            return t('server.webhooks.reason.timeout');
        case 'refused':
            return t('server.webhooks.reason.refused');
        case 'dns':
            return t('server.webhooks.reason.dns');
        case 'tls':
            return t('server.webhooks.reason.tls');
        case 'redirect':
            return t('server.webhooks.reason.redirect');
        case 'status_4xx':
            return t('server.webhooks.reason.status_4xx');
        case 'status_5xx':
            return t('server.webhooks.reason.status_5xx');
        case 'too_large':
            return t('server.webhooks.reason.too_large');
        case 'blocked_address':
            return t('server.webhooks.reason.blocked_address');
        case 'secret_unreadable':
            return t('server.webhooks.reason.secret_unreadable');
        case 'no_body':
            return t('server.webhooks.reason.no_body');
    }
    return t('server.webhooks.reason.other');
}

// postJSON sends a JSON action and returns its answer, or throws an Error
// with the server's message.
export async function postJSON(url: string): Promise<WebhookResult> {
    const response = await fetch(url, {
        method: 'POST',
        headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
        body: '{}',
    });
    const body = (await response.json().catch(() => ({}))) as Partial<WebhookResult> & { message?: string };
    if (!response.ok) {
        throw new Error(body.message ?? t('webhooks.requestFailed'));
    }
    return body as WebhookResult;
}
