package openapi

import "github.com/panniercms/pannier/schema"

// Comments (ADR 0031, phase 3a): threads on a record, about the whole
// record or one of its fields.

// commentSchemas describe a thread, its comments and a comment's input.
func commentSchemas() Object {
	dateTime := Object{"type": "string", "format": "date-time"}
	nullableTime := Object{"type": []string{"string", "null"}, "format": "date-time"}
	author := Object{
		"type":     "object",
		"required": []string{"kind", "name"},
		"properties": Object{
			"kind": Object{"type": "string", "enum": []string{"user", "token", "system"}},
			"id":   Object{"type": "string"},
			"name": Object{"type": "string", "description": "The name when they wrote it."},
		},
	}
	return Object{
		"CommentAuthor": author,
		"Comment": Object{
			"type":     "object",
			"required": []string{"id", "thread_id", "body", "mentions", "author", "created_at", "edited_at"},
			"properties": Object{
				"id":        Object{"type": "string", "format": "uuid"},
				"thread_id": Object{"type": "string", "format": "uuid", "description": "The thread's first comment; the same as id for the first comment."},
				"body":      Object{"type": "string", "description": "Plain text. A mention reads as @ and the person's name; mentions says who they are."},
				"mentions": Object{"type": "array", "items": Object{
					"type": "object", "required": []string{"id", "name"},
					"properties": Object{"id": Object{"type": "string", "format": "uuid"}, "name": Object{"type": "string"}},
				}},
				"author":     ref("CommentAuthor"),
				"created_at": dateTime,
				"edited_at":  nullableTime,
			},
		},
		"CommentThread": Object{
			"type":        "object",
			"description": "A conversation about a record, or one of its fields. Resolving keeps it, closed.",
			"required":    []string{"id", "collection", "record_id", "path", "quote", "version", "resolved_at", "resolved_by", "comments"},
			"properties": Object{
				"id":         Object{"type": "string", "format": "uuid"},
				"collection": Object{"type": "string"},
				"record_id":  Object{"type": "string", "format": "uuid"},
				"path": Object{"type": "string", "description": "The field the thread is about, or empty for the whole record. " +
					"A field inside a group or blocks item is named by the list, the item's _key and the sub-field, joined with dots (sections.b7Kq2mXa.heading), so the anchor survives reordering."},
				"quote":       Object{"type": "string", "description": "The text of the field the thread is about, when it is about part of it."},
				"version":     Object{"type": "integer", "description": "The record's version the thread was started on."},
				"resolved_at": nullableTime,
				"resolved_by": Object{"anyOf": []any{ref("CommentAuthor"), Object{"type": "null"}}},
				"comments":    Object{"type": "array", "items": ref("Comment"), "description": "The first comment and its replies, oldest first."},
			},
		},
		"CommentInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"body"},
			"properties": Object{
				"body":      Object{"type": "string", "maxLength": 5000},
				"mentions":  Object{"type": "array", "maxItems": 20, "items": Object{"type": "string", "format": "uuid"}, "description": "The IDs of the users the comment mentions. Those who may read the record are notified in the admin."},
				"thread_id": Object{"type": "string", "format": "uuid", "description": "Reply to this thread. Replying to a resolved thread opens it again."},
				"path":      Object{"type": "string", "description": "For a new thread: the field it is about (see CommentThread.path)."},
				"quote":     Object{"type": "string", "maxLength": 500, "description": "For a new thread about a field: the text it is about."},
				"version":   Object{"type": "integer", "description": "For a new thread: the version it is about. The latest when left out."},
			},
		},
		"CommentEdit": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"body"},
			"properties": Object{
				"body":     Object{"type": "string", "maxLength": 5000},
				"mentions": Object{"type": "array", "maxItems": 20, "items": Object{"type": "string", "format": "uuid"}, "description": "Everyone the comment mentions now. People added are notified."},
			},
		},
	}
}

// commentPaths are the comment routes of c.
func commentPaths(c *schema.Collection, base, name string, tag []string) Object {
	one := Object{
		"type": "object", "required": []string{"data"},
		"properties": Object{"data": ref("CommentThread")},
	}
	needs := "Needs a token whose role may read " + c.Name + "."
	if c.Drafts {
		needs = "Needs a token whose role may preview " + c.Name + "."
	}
	commentParam := Object{"name": "comment", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}}
	threadParam := Object{"name": "thread", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"},
		"description": "The thread's ID: its first comment's."}
	return Object{
		base + "/{id}/comments": Object{
			"parameters": []Object{idParam()},
			"get": Object{
				"operationId": "list" + name + "Comments",
				"summary":     "List the comment threads of " + article(c) + ", oldest first",
				"description": needs,
				"tags":        tag,
				"parameters": []Object{
					{"name": "status", "in": "query", "description": "open or resolved threads only.",
						"schema": Object{"type": "string", "enum": []string{"open", "resolved"}}},
					queryParam("path", "string", "Only threads about this field, or the items and fields inside it."),
				},
				"responses": responses("200", Object{
					"type": "object", "required": []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("CommentThread")}},
				}, "401", "403", "404", "422"),
			},
			"post": Object{
				"operationId": "comment" + name,
				"summary":     "Start a comment thread on " + article(c) + ", or reply to one",
				"description": needs + " Answers the whole thread.",
				"tags":        tag,
				"requestBody": body("CommentInput"),
				"responses":   responses("201", one, "401", "403", "404", "422"),
			},
		},
		base + "/{id}/comments/{comment}": Object{
			"parameters": []Object{idParam(), commentParam},
			"patch": Object{
				"operationId": "edit" + name + "Comment",
				"summary":     "Change the text of your own comment",
				"tags":        tag,
				"requestBody": body("CommentEdit"),
				"responses":   responses("200", one, "401", "403", "404", "422"),
			},
			"delete": Object{
				"operationId": "delete" + name + "Comment",
				"summary":     "Delete a comment; a thread's first comment deletes the thread",
				"description": "Anyone deletes their own comments. Deleting someone else's, or a thread others replied to, needs permission to update " + c.Name + ".",
				"tags":        tag,
				"responses":   responses("204", nil, "401", "403", "404"),
			},
		},
		base + "/{id}/comments/{thread}/resolve": Object{
			"parameters": []Object{idParam(), threadParam},
			"post": Object{
				"operationId": "resolve" + name + "Thread",
				"summary":     "Resolve a comment thread",
				"tags":        tag,
				"responses":   responses("200", one, "401", "403", "404"),
			},
		},
		base + "/{id}/comments/{thread}/reopen": Object{
			"parameters": []Object{idParam(), threadParam},
			"post": Object{
				"operationId": "reopen" + name + "Thread",
				"summary":     "Reopen a resolved comment thread",
				"tags":        tag,
				"responses":   responses("200", one, "401", "403", "404"),
			},
		},
	}
}
