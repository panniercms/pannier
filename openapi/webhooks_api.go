package openapi

import "fmt"

// The webhooks' REST API (ADR 0045, phase 4): /webhooks and
// /webhooks/{id}/messages, for tokens whose permissions name @webhooks.

const webhookTokenNote = "Needs a token whose permissions name @webhooks with %s, and whose role allows it; a token without permissions, or an agent's, never manages webhooks."

// webhookAPISchemas describe a webhook, its input and its delivery log.
func webhookAPISchemas() Object {
	dateTime := Object{"type": "string", "format": "date-time"}
	nullableTime := Object{"type": []string{"string", "null"}, "format": "date-time"}
	list := Object{"type": "array", "items": Object{"type": "string"}}
	return Object{
		"WebhookSubscription": Object{
			"type":        "object",
			"description": "A webhook. Its secret is never shown, only when it is created or rotated.",
			"required": []string{"id", "name", "url", "url_masked", "status", "reason", "events", "collections", "locales", "reads_as",
				"include_record", "include_drafts", "include_values", "concurrency", "format", "headers", "secret_set_at", "previous_until",
				"declared", "last_success_at", "last_failure_at", "created_at", "updated_at"},
			"properties": Object{
				"id":              Object{"type": "string", "format": "uuid"},
				"name":            Object{"type": "string"},
				"url":             Object{"type": "string", "description": "Whole for a token that may update @webhooks; otherwise as url_masked. Empty when this server's keys cannot read it."},
				"url_masked":      Object{"type": "string", "description": "The scheme and host, with the path and query hidden: https://example.com/…"},
				"status":          Object{"type": "string", "enum": []string{"enabled", "paused", "disabled"}},
				"reason":          Object{"type": "string", "description": "Why it is paused or disabled: manual, failing, gone, restored or address_changed; empty when it is on."},
				"reason_data":     Object{"type": []string{"object", "null"}, "additionalProperties": Object{"type": "string"}},
				"events":          list,
				"collections":     Object{"type": "array", "items": Object{"type": "string"}, "description": "Empty for every collection its role may read."},
				"locales":         Object{"type": "array", "items": Object{"type": "string"}, "description": "Empty for every locale."},
				"reads_as":        Object{"type": "string", "description": "The role whose view every message is rendered through."},
				"include_record":  Object{"type": "boolean"},
				"include_drafts":  Object{"type": "boolean"},
				"include_values":  Object{"type": "boolean"},
				"concurrency":     Object{"type": "integer", "minimum": 1, "maximum": 8},
				"format":          Object{"type": "integer", "description": "The payload format its messages use."},
				"headers":         Object{"type": "array", "items": Object{"type": "string"}, "description": "The custom headers' names; their values are never shown."},
				"secret_set_at":   dateTime,
				"previous_until":  Object{"type": []string{"string", "null"}, "format": "date-time", "description": "Until when the secret it replaced still signs beside it."},
				"site_url":        Object{"type": "string", "description": "The site's address when it was saved; a different one pauses it."},
				"declared":        Object{"type": "boolean", "description": "Declared in the site's code: it cannot be changed, deleted or rotated here."},
				"enabled_at":      dateTime,
				"last_success_at": nullableTime,
				"last_failure_at": nullableTime,
				"created_at":      dateTime,
				"updated_at":      dateTime,
			},
		},
		"WebhookHeader": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"name"},
			"properties": Object{
				"name":  Object{"type": "string", "description": "Not webhook-*, Pannier-*, Host, Content-* or User-Agent."},
				"value": Object{"type": "string", "description": "Empty keeps the value saved."},
			},
		},
		"WebhookSubscriptionInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"name", "url", "events"},
			"properties": Object{
				"name":           Object{"type": "string", "maxLength": 80},
				"url":            Object{"type": "string", "maxLength": 2000, "description": "https:// on a public address."},
				"events":         Object{"type": "array", "minItems": 1, "items": Object{"type": "string"}, "description": "Event names, or families such as record.*; * alone is not offered."},
				"collections":    list,
				"locales":        list,
				"reads_as":       Object{"type": "string", "description": "A role the token's role covers; public when left out."},
				"include_record": Object{"type": "boolean"},
				"include_drafts": Object{"type": "boolean"},
				"include_values": Object{"type": "boolean"},
				"concurrency":    Object{"type": "integer", "minimum": 1, "maximum": 8},
				"headers":        Object{"type": "array", "maxItems": 10, "items": ref("WebhookHeader"), "description": "Every custom header; one left out is removed. Leave the list out to keep them as they are."},
			},
		},
		"WebhookSecret": Object{
			"type":     "object",
			"required": []string{"data", "secret"},
			"properties": Object{
				"data":   ref("WebhookSubscription"),
				"secret": Object{"type": "string", "description": "whsec_ and base64: shown this once. Give it to the receiver now."},
			},
		},
		"WebhookMessage": Object{
			"type":        "object",
			"description": "A message of the delivery log, without its body.",
			"required":    []string{"id", "webhook_id", "event_id", "type", "subject", "subject_id", "status", "attempts", "test", "created_at"},
			"properties": Object{
				"id":              Object{"type": "string", "description": "The webhook-id header the receiver saw."},
				"webhook_id":      Object{"type": "string", "format": "uuid"},
				"event_id":        Object{"type": "string", "format": "uuid"},
				"type":            Object{"type": "string"},
				"subject":         Object{"type": "string"},
				"subject_id":      Object{"type": "string"},
				"personal":        Object{"type": "boolean", "description": "It carries a visitor's answers; its body is dropped once delivered."},
				"reads_as":        Object{"type": "string", "description": "The role its body was rendered as."},
				"test":            Object{"type": "boolean"},
				"status":          Object{"type": "string", "enum": []string{"pending", "delivered", "failed"}},
				"attempts":        Object{"type": "integer"},
				"next_attempt_at": nullableTime,
				"last_error":      Object{"type": "string"},
				"last_status":     Object{"type": []string{"integer", "null"}},
				"created_at":      dateTime,
				"delivered_at":    nullableTime,
				"updated_at":      dateTime,
			},
		},
		"WebhookMessagePage": Object{
			"type":     "object",
			"required": []string{"data", "total"},
			"properties": Object{
				"data":  Object{"type": "array", "items": ref("WebhookMessage")},
				"total": Object{"type": "integer"},
			},
		},
	}
}

// webhookAPIPaths are the webhooks' routes.
func webhookAPIPaths(basePath string) Object {
	base := basePath + "/webhooks"
	tag := []string{"Webhooks"}
	one := Object{"type": "object", "required": []string{"data"}, "properties": Object{"data": ref("WebhookSubscription")}}
	param := Object{"name": "id", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}, "description": "The webhook's ID."}
	readNote := fmt.Sprintf(webhookTokenNote, "read")
	updateNote := fmt.Sprintf(webhookTokenNote, "update")
	return Object{
		base: Object{
			"get": Object{
				"operationId": "listWebhooks",
				"summary":     "List the webhooks, by name",
				"description": readNote,
				"tags":        tag,
				"responses": responses("200", Object{
					"type": "object", "required": []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("WebhookSubscription")}},
				}, "401", "403"),
			},
			"post": Object{
				"operationId": "createWebhook",
				"summary":     "Create a webhook, and get its secret",
				"description": updateNote + " The response holds the secret, which is never shown again.",
				"tags":        tag,
				"requestBody": body("WebhookSubscriptionInput"),
				"responses":   responses("201", ref("WebhookSecret"), "401", "403", "422"),
			},
		},
		base + "/{id}": Object{
			"parameters": []Object{param},
			"get": Object{
				"operationId": "showWebhook",
				"summary":     "Read a webhook",
				"description": readNote,
				"tags":        tag,
				"responses":   responses("200", one, "401", "403", "404"),
			},
			"patch": Object{
				"operationId": "updateWebhook",
				"summary":     "Replace a webhook's settings",
				"description": updateNote + " Send all of them. A new URL or role drops the bodies of the messages not yet delivered. A webhook declared in code answers 409.",
				"tags":        tag,
				"requestBody": body("WebhookSubscriptionInput"),
				"responses":   responses("200", one, "401", "403", "404", "409", "422"),
			},
			"delete": Object{
				"operationId": "deleteWebhook",
				"summary":     "Delete a webhook with its delivery log",
				"description": updateNote + " A webhook declared in code answers 409.",
				"tags":        tag,
				"responses":   responses("204", nil, "401", "403", "404", "409"),
			},
		},
		base + "/{id}/rotate": Object{
			"parameters": []Object{param},
			"post": Object{
				"operationId": "rotateWebhookSecret",
				"summary":     "Give a webhook a new secret",
				"description": updateNote + " The old secret keeps signing beside the new one for overlap_hours (0, 1, 24 or 168; 24 when left out). A webhook declared in code answers 409: its secret comes from the server's environment.",
				"tags":        tag,
				"requestBody": Object{"required": false, "content": Object{"application/json": Object{"schema": Object{
					"type": "object", "additionalProperties": false,
					"properties": Object{"overlap_hours": Object{"type": "integer", "enum": []int{0, 1, 24, 168}}},
				}}}},
				"responses": responses("200", ref("WebhookSecret"), "401", "403", "404", "409", "422"),
			},
		},
		base + "/{id}/messages": Object{
			"parameters": []Object{param},
			"get": Object{
				"operationId": "listWebhookMessages",
				"summary":     "Read a webhook's delivery log, newest first",
				"description": readNote + " Bodies are not included.",
				"tags":        tag,
				"parameters": []Object{
					queryParam("status", "string", "pending, delivered or failed; several separated by commas."),
					queryParam("type", "string", "Only messages of this event type."),
					queryParamFormat("since", "string", "date-time", "Only messages made at or after this time."),
					queryParamFormat("until", "string", "date-time", "Only messages made before this time."),
					queryParam("limit", "integer", "Messages per page, 1 to 100. Default 25."),
					queryParam("offset", "integer", "Number of messages to skip."),
				},
				"responses": responses("200", ref("WebhookMessagePage"), "401", "403", "404", "422"),
			},
		},
	}
}
