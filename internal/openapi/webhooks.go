package openapi

import (
	"strings"

	"github.com/panniercms/pannier/internal/brand"
)

// The webhooks section (ADR 0045, section 2): OpenAPI 3.1's top-level
// "webhooks" describes the requests the site sends, one per event, each
// with the payload's format 1, so generators emit types for receivers.

// WebhookEventNames are the events a webhook may receive, by family.
var WebhookEventNames = map[string][]string{
	"record":     {"record.created", "record.updated", "record.deleted", "record.published", "record.unpublished", "record.scheduled", "record.unscheduled"},
	"schedule":   {"schedule.failed"},
	"media":      {"media.created", "media.updated", "media.deleted"},
	"submission": {"submission.created", "submission.updated", "submission.deleted"},
	"review":     {"review.requested", "review.approved", "review.changes_requested"},
	"comment":    {"comment.created", "comment.resolved", "comment.reopened"},
	"mail":       {"mail.failed"},
	"schema":     {"schema.applied"},
	"release":    {"release.published"},
	"webhook":    {"webhook.test"},
}

func webhookSchemas() Object {
	nullableString := Object{"type": []any{"string", "null"}}
	return Object{
		"WebhookActor": Object{
			"type":        "object",
			"description": "Who caused the event. A visitor has a kind only.",
			"required":    []string{"kind"},
			"properties": Object{
				"kind": Object{"type": "string", "enum": []any{"user", "service", "token", "system", "visitor"}},
				"id":   Object{"type": "string"},
				"name": Object{"type": "string"},
			},
		},
		"WebhookRecordData": Object{
			"type":     "object",
			"required": []string{"collection", "id", "version", "locales", "changed_fields", "restored_from"},
			"properties": Object{
				"collection":     Object{"type": "string"},
				"id":             Object{"type": "string", "format": "uuid"},
				"version":        Object{"type": "integer", "description": "The record's version after the change. It only grows: ignore a message with an older version than one you handled."},
				"locales":        Object{"type": "array", "items": Object{"type": "string"}, "description": "The content locales whose values changed; every locale for a publish, unpublish or delete. Empty on a site without locales."},
				"changed_fields": Object{"type": "array", "items": Object{"type": "string"}, "description": "The fields that changed, without those the webhook's role may not read."},
				"restored_from":  Object{"type": []any{"integer", "null"}, "description": "The version a restore brought back."},
				"release_id":     Object{"type": "string", "format": "uuid", "description": "The release whose publish or revert made the change, when one did; a release's events share a changeset_id."},
				"schedule": Object{"type": "object", "description": "For record.scheduled and record.unscheduled.", "properties": Object{
					"action": Object{"type": "string", "enum": []any{"publish", "unpublish"}},
					"at":     Object{"type": "string", "format": "date-time"},
				}},
				"record": Object{"type": "object", "additionalProperties": true,
					"description": "Only when the webhook includes the record: the record as the API's single-record response gives it to the webhook's role, every locale under _locales, relations as IDs."},
				"record_omitted": Object{"type": "string", "enum": []any{"too_large"}, "description": "The record was left out because the body would be too large; read it through the API."},
			},
		},
		"WebhookMediaData": Object{
			"type":     "object",
			"required": []string{"id", "version", "changed_fields"},
			"properties": Object{
				"id":             Object{"type": "string", "format": "uuid"},
				"version":        Object{"type": "integer"},
				"changed_fields": Object{"type": "array", "items": Object{"type": "string"}},
				"folder_id":      nullableString,
				"record":         Object{"type": "object", "additionalProperties": true, "description": "Only when the webhook includes the record: the item as the API gives it."},
				"record_omitted": Object{"type": "string", "enum": []any{"too_large"}},
			},
		},
		"WebhookScheduleFailedData": Object{
			"type":     "object",
			"required": []string{"collection", "id", "action", "reason", "message"},
			"properties": Object{
				"collection": Object{"type": "string"},
				"id":         Object{"type": "string", "format": "uuid"},
				"action":     Object{"type": "string", "enum": []any{"publish", "unpublish"}},
				"reason":     Object{"type": "string", "description": "Why, as a message key."},
				"message":    Object{"type": "string", "description": "Why, in English."},
			},
		},
		"WebhookSubmissionData": Object{
			"type":        "object",
			"description": "A visitor's submission to a form. Spam sends nothing; a submission an editor releases from spam is submission.created.",
			"required":    []string{"form_id", "form_slug", "form_version", "id", "status", "locale", "created_at"},
			"properties": Object{
				"form_id":         Object{"type": "string", "format": "uuid"},
				"form_slug":       Object{"type": "string", "description": "Empty when the form's version is gone."},
				"form_version":    Object{"type": "integer", "description": "The form's version the submission answered."},
				"id":              Object{"type": "string", "format": "uuid"},
				"status":          Object{"type": "string", "enum": []any{"new", "read", "done", "spam"}},
				"previous_status": Object{"type": "string", "enum": []any{"new", "read", "done", "spam"}, "description": "The status before an editor's change (submission.updated), or spam for a submission.created that released one from spam."},
				"locale":          Object{"type": "string"},
				"created_at":      Object{"type": "string", "format": "date-time"},
				"reason":          Object{"type": "string", "enum": []any{"manual", "retention", "erasure", "form deleted"}, "description": "Why it was deleted, on submission.deleted."},
				"values": Object{"type": "object", "additionalProperties": true,
					"description": "The answers by field name, on submission.created only, when the webhook includes submitted values, its role may read the form's submissions and its URL is https://. Sensitive answers are never sent."},
				"values_omitted": Object{"type": "string", "enum": []any{"too_large"}, "description": "The values were left out because the body would be too large; read them through the API."},
			},
		},
		"WebhookReviewData": Object{
			"type":     "object",
			"required": []string{"collection", "id", "version", "workflow", "stage", "review_id", "verdict"},
			"properties": Object{
				"collection": Object{"type": "string"},
				"id":         Object{"type": "string", "format": "uuid"},
				"version":    Object{"type": "integer", "description": "The version under review."},
				"workflow":   Object{"type": "string", "description": "The workflow's name."},
				"stage":      Object{"type": "string", "description": "The key of the stage the document is in after the event."},
				"review_id":  Object{"type": []any{"string", "null"}, "description": "Null on review.requested."},
				"verdict":    Object{"type": []any{"string", "null"}, "enum": []any{"approve", "request_changes", nil}},
				"approved":   Object{"type": "boolean", "description": "On review.approved: the document gathered the approvals its stage needs and may be published."},
				"body":       Object{"type": "string", "description": "The reviewer's comment, only when the webhook includes the record."},
			},
		},
		"WebhookCommentData": Object{
			"type":     "object",
			"required": []string{"collection", "id", "thread_id", "comment_id", "path"},
			"properties": Object{
				"collection": Object{"type": "string"},
				"id":         Object{"type": "string", "format": "uuid", "description": "The record's ID."},
				"thread_id":  Object{"type": "string", "format": "uuid"},
				"comment_id": Object{"type": "string", "format": "uuid", "description": "The new comment on comment.created; the thread's first comment otherwise."},
				"path":       Object{"type": "string", "description": "The field the thread is about, or empty for the whole record."},
				"body":       Object{"type": "string", "description": "The comment's text, on comment.created, only when the webhook includes the record."},
			},
		},
		"WebhookMailFailedData": Object{
			"type":        "object",
			"description": "An email that failed for good. Never an address or a subject.",
			"required":    []string{"id", "mailable", "reason"},
			"properties": Object{
				"id":       Object{"type": "string", "description": "The email log's row."},
				"mailable": Object{"type": "string"},
				"reason":   Object{"type": "string", "description": "A code: not_set_up, sign_in_refused, refused, unreachable, certificate, rejected, cap or other."},
			},
		},
		"WebhookSchemaAppliedData": Object{
			"type":        "object",
			"description": "The collections pannier:migrate added, changed and removed, those the webhook's role may read.",
			"required":    []string{"added", "changed", "removed"},
			"properties": Object{
				"added":   Object{"type": "array", "items": Object{"type": "string"}},
				"changed": Object{"type": "array", "items": Object{"type": "string"}},
				"removed": Object{"type": "array", "items": Object{"type": "string"}},
			},
		},
		"WebhookReleasePublishedData": Object{
			"type":        "object",
			"description": "A release published as a whole: the records it published or unpublished, those the webhook's role may read. Each record also has its own record event with the same changeset_id.",
			"required":    []string{"id", "title", "items"},
			"properties": Object{
				"id":    Object{"type": "string", "format": "uuid"},
				"title": Object{"type": "string"},
				"items": Object{"type": "array", "items": Object{
					"type":     "object",
					"required": []string{"collection", "id", "action", "version"},
					"properties": Object{
						"collection": Object{"type": "string"},
						"id":         Object{"type": "string", "format": "uuid"},
						"action":     Object{"type": "string", "enum": []any{"publish", "unpublish"}},
						"version":    Object{"type": "integer", "description": "The version published; 0 for an unpublish."},
					},
				}},
			},
		},
		"WebhookTestData": Object{
			"type":     "object",
			"required": []string{"webhook", "name", "message"},
			"properties": Object{
				"webhook": Object{"type": "string", "format": "uuid"},
				"name":    Object{"type": "string"},
				"message": Object{"type": "string"},
			},
		},
	}
}

// webhookEventSchema is the envelope of one family's events.
func webhookEventSchema(types []string, data string) Object {
	return Object{
		"type":        "object",
		"description": "A webhook request's body, payload format 1. Receivers must ignore keys they do not know.",
		"required":    []string{"format", "id", "type", "occurred_at", "site", "actor", "changeset_id", "data"},
		"properties": Object{
			"format":       Object{"type": "integer", "const": 1},
			"id":           Object{"type": "string", "format": "uuid", "description": "The event's ID, the same for every webhook that receives it. Deduplicate on the webhook-id header instead."},
			"type":         Object{"type": "string", "enum": anySlice(types)},
			"occurred_at":  Object{"type": "string", "format": "date-time"},
			"site":         Object{"type": "string", "description": "The site's APP_URL."},
			"actor":        ref("WebhookActor"),
			"changeset_id": Object{"type": []any{"string", "null"}, "description": "Bulk actions send one event per record sharing a changeset_id."},
			"data":         ref(data),
		},
	}
}

func webhookSection() (Object, Object) {
	schemas := webhookSchemas()
	families := []struct{ name, family, data string }{
		{"WebhookRecordEvent", "record", "WebhookRecordData"},
		{"WebhookScheduleFailedEvent", "schedule", "WebhookScheduleFailedData"},
		{"WebhookMediaEvent", "media", "WebhookMediaData"},
		{"WebhookSubmissionEvent", "submission", "WebhookSubmissionData"},
		{"WebhookReviewEvent", "review", "WebhookReviewData"},
		{"WebhookCommentEvent", "comment", "WebhookCommentData"},
		{"WebhookMailFailedEvent", "mail", "WebhookMailFailedData"},
		{"WebhookSchemaAppliedEvent", "schema", "WebhookSchemaAppliedData"},
		{"WebhookReleasePublishedEvent", "release", "WebhookReleasePublishedData"},
		{"WebhookTestEvent", "webhook", "WebhookTestData"},
	}
	var oneOf []any
	mapping := Object{}
	hooks := Object{}
	for _, f := range families {
		schemas[f.name] = webhookEventSchema(WebhookEventNames[f.family], f.data)
		oneOf = append(oneOf, ref(f.name))
		for _, t := range WebhookEventNames[f.family] {
			mapping[t] = "#/components/schemas/" + f.name
			hooks[t] = Object{"post": Object{
				"summary":     t,
				"description": "Sent to every webhook subscribed to " + t + " (or its family, " + strings.SplitN(t, ".", 2)[0] + ".*) whose role may read what it is about. Signed with Standard Webhooks v1: verify webhook-signature before trusting the body.",
				"tags":        []string{"Webhooks"},
				"parameters": []Object{
					headerParam("webhook-id", "The message's ID, the same on every retry and on Redeliver: deduplicate on it."),
					headerParam("webhook-timestamp", "When this attempt was signed, in Unix seconds. Refuse one more than five minutes from your clock."),
					headerParam("webhook-signature", "v1, and the base64 of HMAC-SHA256 over id.timestamp.body with the secret; two, separated by a space, during a rotation."),
					headerParam("Pannier-Event", "The event's type."),
					headerParam("Pannier-Webhook", "The webhook's ID."),
					headerParam("Pannier-Attempt", "The attempt's number, from 1."),
				},
				"requestBody": Object{"required": true, "content": Object{"application/json": Object{"schema": ref(f.name)}}},
				"responses": Object{
					"2XX": Object{"description": "Received. Anything else is retried, up to 9 attempts over about three days."},
					"410": Object{"description": "The receiver no longer exists: " + brand.Name + " turns the webhook off."},
				},
			}}
		}
	}
	schemas["WebhookEvent"] = Object{
		"description":   "Any webhook request's body, by type.",
		"oneOf":         oneOf,
		"discriminator": Object{"propertyName": "type", "mapping": mapping},
	}
	return hooks, schemas
}

func headerParam(name, description string) Object {
	return Object{"name": name, "in": "header", "required": true, "description": description, "schema": Object{"type": "string"}}
}
