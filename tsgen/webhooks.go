package tsgen

import "strings"

// writeWebhooks writes the types of the requests the site's webhooks send
// (ADR 0045): the payload's format 1, as a union on type.
func writeWebhooks(b *strings.Builder) {
	b.WriteString(`
/** Who caused a webhook's event. A visitor has a kind only. */
export interface WebhookActor {
    kind: 'user' | 'service' | 'token' | 'system' | 'visitor';
    id?: string;
    name?: string;
}

/** The envelope of every webhook request, payload format 1. Ignore keys you do not know. */
interface WebhookEnvelope<T extends string, D> {
    format: 1;
    /** The event's ID. Deduplicate on the webhook-id header instead, which is the message's. */
    id: string;
    type: T;
    occurred_at: string;
    /** The site's APP_URL. */
    site: string;
    actor: WebhookActor;
    /** Bulk actions send one event per record sharing it. */
    changeset_id: string | null;
    data: D;
}

/** What a record event is about. */
export interface WebhookRecordData {
    collection: string;
    id: string;
    /** It only grows: ignore an older version than one you handled. */
    version: number;
    locales: string[];
    changed_fields: string[];
    restored_from: number | null;
    schedule?: { action: 'publish' | 'unpublish'; at: string };
    /** The release whose publish or revert made the change, when one did. */
    release_id?: string;
    /** Only when the webhook includes the record, as its role reads it. */
    record?: Record<string, unknown>;
    record_omitted?: 'too_large';
}

/** What a media event is about. */
export interface WebhookMediaData {
    id: string;
    version: number;
    changed_fields: string[];
    folder_id: string | null;
    record?: Record<string, unknown>;
    record_omitted?: 'too_large';
}

/** What a submission event is about. Spam sends nothing. */
export interface WebhookSubmissionData {
    form_id: string;
    form_slug: string;
    form_version: number;
    id: string;
    status: 'new' | 'read' | 'done' | 'spam';
    /** Before an editor's change; spam for a submission released from spam. */
    previous_status?: 'new' | 'read' | 'done' | 'spam';
    locale: string;
    created_at: string;
    /** Why it was deleted, on submission.deleted. */
    reason?: 'manual' | 'retention' | 'erasure' | 'form deleted';
    /** On submission.created, when the webhook includes submitted values. Never sensitive answers. */
    values?: Record<string, unknown>;
    values_omitted?: 'too_large';
}

/** What a review event is about. */
export interface WebhookReviewData {
    collection: string;
    id: string;
    version: number;
    workflow: string;
    stage: string;
    review_id: string | null;
    verdict: 'approve' | 'request_changes' | null;
    /** On review.approved: the document may be published. */
    approved?: boolean;
    /** Only when the webhook includes the record. */
    body?: string;
}

/** What a comment event is about. */
export interface WebhookCommentData {
    collection: string;
    /** The record's ID. */
    id: string;
    thread_id: string;
    comment_id: string;
    path: string;
    /** On comment.created, only when the webhook includes the record. */
    body?: string;
}

export type WebhookEvent =
    | WebhookEnvelope<
          | 'record.created'
          | 'record.updated'
          | 'record.deleted'
          | 'record.published'
          | 'record.unpublished'
          | 'record.scheduled'
          | 'record.unscheduled',
          WebhookRecordData
      >
    | WebhookEnvelope<'media.created' | 'media.updated' | 'media.deleted', WebhookMediaData>
    | WebhookEnvelope<
          'schedule.failed',
          { collection: string; id: string; action: 'publish' | 'unpublish'; reason: string; message: string }
      >
    | WebhookEnvelope<'submission.created' | 'submission.updated' | 'submission.deleted', WebhookSubmissionData>
    | WebhookEnvelope<'review.requested' | 'review.approved' | 'review.changes_requested', WebhookReviewData>
    | WebhookEnvelope<'comment.created' | 'comment.resolved' | 'comment.reopened', WebhookCommentData>
    | WebhookEnvelope<'mail.failed', { id: string; mailable: string; reason: string }>
    | WebhookEnvelope<'schema.applied', { added: string[]; changed: string[]; removed: string[] }>
    | WebhookEnvelope<
          'release.published',
          {
              id: string;
              title: string;
              items: { collection: string; id: string; action: 'publish' | 'unpublish'; version: number }[];
          }
      >
    | WebhookEnvelope<'webhook.test', { webhook: string; name: string; message: string }>;

/** A webhook, as /api/v1/webhooks returns it. Its secret is shown only by create and rotate. */
export interface WebhookSubscription {
    id: string;
    name: string;
    /** Whole for a token that may update @webhooks, otherwise as url_masked. */
    url: string;
    url_masked: string;
    status: 'enabled' | 'paused' | 'disabled';
    /** Why it is paused or disabled; empty when it is on. */
    reason: '' | 'manual' | 'failing' | 'gone' | 'restored' | 'address_changed' | (string & {});
    reason_data: Record<string, string> | null;
    events: string[];
    collections: string[];
    locales: string[];
    reads_as: string;
    include_record: boolean;
    include_drafts: boolean;
    include_values: boolean;
    concurrency: number;
    format: number;
    /** The custom headers' names; their values are never shown. */
    headers: string[];
    secret_set_at: string;
    previous_until: string | null;
    site_url: string;
    /** Declared in the site's code: it cannot be changed, deleted or rotated through the API. */
    declared: boolean;
    enabled_at: string;
    last_success_at: string | null;
    last_failure_at: string | null;
    created_at: string;
    updated_at: string;
}

/** What POST /api/v1/webhooks and PATCH /api/v1/webhooks/{id} take. */
export interface WebhookSubscriptionInput {
    name: string;
    url: string;
    events: string[];
    collections?: string[];
    locales?: string[];
    reads_as?: string;
    include_record?: boolean;
    include_drafts?: boolean;
    include_values?: boolean;
    concurrency?: number;
    /** Every custom header; an empty value keeps the saved one. Leave it out to keep them all. */
    headers?: { name: string; value?: string }[];
}

/** A webhook with its secret, shown this once by create and rotate. */
export interface WebhookSecret {
    data: WebhookSubscription;
    secret: string;
}

/** A message of a webhook's delivery log (GET /api/v1/webhooks/{id}/messages), without its body. */
export interface WebhookMessage {
    /** The webhook-id header the receiver saw. */
    id: string;
    webhook_id: string;
    event_id: string;
    type: string;
    subject: string;
    subject_id: string;
    personal: boolean;
    reads_as: string;
    test: boolean;
    status: 'pending' | 'delivered' | 'failed';
    attempts: number;
    next_attempt_at: string | null;
    last_error: string;
    last_status: number | null;
    created_at: string;
    delivered_at: string | null;
    updated_at: string;
}
`)
}
