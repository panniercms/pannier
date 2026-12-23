package openapi

// Releases (ADR 0031, section 3): named sets of changes to records of
// collections with drafts, published together, scheduled, previewed through
// ?release= on reads, and reverted.

// releaseSchemas describe a release, its documents and their input.
func releaseSchemas() Object {
	dateTime := Object{"type": "string", "format": "date-time"}
	nullableTime := Object{"type": []any{"string", "null"}, "format": "date-time"}
	status := Object{"type": "string", "enum": []string{"open", "scheduled", "published", "reverted"}}
	revision := Object{"type": "integer", "minimum": 1, "description": "The release's revision the caller saw: a release changed since is refused with a 409. Leave it out to skip the check."}
	problem := Object{
		"type":     "object",
		"required": []string{"code", "message"},
		"properties": Object{
			"item":    Object{"type": "string", "description": "The document, as collection/id; absent for the release as a whole."},
			"code":    Object{"type": "string", "enum": []string{"conflict", "missing", "invalid", "approval", "denied", "scheduled", "empty", "link"}},
			"message": Object{"type": "string"},
			"linked":  Object{"type": "object", "description": "For a link warning: the record linked to, neither published nor in the release.", "additionalProperties": true},
		},
	}
	release := Object{
		"type":     "object",
		"required": []string{"id", "title", "description", "status", "revision", "publish_at", "published_at", "created_by", "created_at", "updated_at", "items"},
		"properties": Object{
			"id":                     Object{"type": "string", "format": "uuid"},
			"title":                  Object{"type": "string", "maxLength": 120},
			"description":            Object{"type": "string"},
			"status":                 status,
			"revision":               Object{"type": "integer", "description": "Goes up with every change to the release or its documents."},
			"publish_at":             nullableTime,
			"published_at":           nullableTime,
			"published_changeset_id": Object{"type": "string", "format": "uuid"},
			"reverted_changeset_id":  Object{"type": "string", "format": "uuid"},
			"error":                  Object{"type": "string", "description": "Why its schedule last failed."},
			"created_by":             ref("ReviewActor"),
			"created_at":             dateTime,
			"updated_at":             dateTime,
			"items":                  Object{"type": "integer", "description": "How many documents it holds."},
		},
	}
	item := Object{
		"type":     "object",
		"required": []string{"collection", "record_id", "action", "version", "base", "previous", "added_by", "added_at", "title", "latest", "live", "missing", "changed_since_added", "conflict", "changed_since_published"},
		"properties": Object{
			"collection":              Object{"type": "string"},
			"record_id":               Object{"type": "string", "format": "uuid"},
			"action":                  Object{"type": "string", "enum": []string{"publish", "unpublish"}},
			"version":                 Object{"type": "integer", "description": "The save the release publishes, pinned when added or updated; 0 for an unpublish."},
			"base":                    Object{"type": "integer", "description": "The record's latest publish or unpublish version when added; 0 when it never was."},
			"previous":                Object{"type": []any{"integer", "null"}, "description": "Once published: the save that was published before, which a revert brings back; null when the record was not published."},
			"added_by":                ref("ReviewActor"),
			"added_at":                dateTime,
			"title":                   Object{"description": "The record's title, as its working copy has it."},
			"latest":                  Object{"type": "integer", "description": "The record's latest save."},
			"live":                    Object{"type": "integer", "description": "The record's latest publish or unpublish version now."},
			"missing":                 Object{"type": "boolean", "description": "The record was deleted: remove it from the release."},
			"changed_since_added":     Object{"type": "boolean", "description": "Saved after the pinned version; update the item to publish the latest."},
			"conflict":                Object{"type": "boolean", "description": "Published or unpublished outside the release since it was added: publishing refuses until it is resolved."},
			"changed_since_published": Object{"type": "boolean", "description": "For a published release: the record's published state changed since, so a revert leaves it alone unless it is included."},
		},
	}
	detail := Object{
		"allOf": []any{ref("Release"), Object{
			"type":     "object",
			"required": []string{"items", "hidden", "blockers", "warnings"},
			"properties": Object{
				"items":    Object{"type": "array", "items": ref("ReleaseItem")},
				"hidden":   Object{"type": "integer", "description": "Documents in collections the token may not preview, left out."},
				"blockers": Object{"type": "array", "items": ref("ReleaseProblem"), "description": "What must be resolved before it is published or scheduled."},
				"warnings": Object{"type": "array", "items": ref("ReleaseProblem")},
			},
		}},
	}
	return Object{
		"Release":        release,
		"ReleaseItem":    item,
		"ReleaseProblem": problem,
		"ReleaseDetail":  detail,
		"ReleaseInput": Object{
			"type":     "object",
			"required": []string{"title"},
			"properties": Object{
				"title":       Object{"type": "string", "minLength": 1, "maxLength": 120},
				"description": Object{"type": "string", "maxLength": 2000},
				"_revision":   revision,
			},
		},
		"ReleaseItemInput": Object{
			"type":     "object",
			"required": []string{"collection", "id"},
			"properties": Object{
				"collection": Object{"type": "string", "description": "A collection with drafts."},
				"id":         Object{"type": "string", "format": "uuid"},
				"action":     Object{"type": "string", "enum": []string{"publish", "unpublish"}, "description": "publish (the default) pins the record's latest save."},
				"_version":   Object{"type": "integer", "description": "The record's version the caller saw: a record saved since is refused with a 409."},
				"_revision":  revision,
			},
		},
		"ReleaseItemUpdate": Object{
			"type":     "object",
			"required": []string{"resolve"},
			"properties": Object{
				"resolve":   Object{"type": "string", "enum": []string{"latest", "keep"}, "description": "latest pins the latest save; keep keeps the pinned version. Both accept what is published now, which resolves a conflict."},
				"_revision": revision,
			},
		},
		"ReleaseRevision": Object{
			"type":       "object",
			"properties": Object{"_revision": revision},
		},
		"ReleaseSchedule": Object{
			"type":     "object",
			"required": []string{"publish_at"},
			"properties": Object{
				"publish_at": dateTime,
				"_revision":  revision,
			},
		},
		"ReleaseRevert": Object{
			"type": "object",
			"properties": Object{
				"_revision": revision,
				"include":   Object{"type": "array", "items": Object{"type": "string"}, "description": "Documents (collection/id) whose published state changed since the release, reverted all the same."},
			},
		},
		"ReleaseBlocked": Object{
			"type":     "object",
			"required": []string{"message", "problems"},
			"properties": Object{
				"message":  Object{"type": "string"},
				"problems": Object{"type": "array", "items": ref("ReleaseProblem")},
			},
		},
	}
}

// releasePaths are the routes of the releases.
func releasePaths(basePath string) Object {
	base := basePath + "/releases"
	tag := []string{"Releases"}
	one := Object{"type": "object", "required": []string{"data"}, "properties": Object{"data": ref("Release")}}
	detail := Object{"type": "object", "required": []string{"data"}, "properties": Object{"data": ref("ReleaseDetail")}}
	id := Object{"name": "id", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}}
	collection := Object{"name": "collection", "in": "path", "required": true, "schema": Object{"type": "string"}}
	record := Object{"name": "record", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}}
	blocked := func(r Object) Object {
		r["409"] = Object{"description": "The release changed since the caller saw it, is not open, or has blockers, each listed.",
			"content": Object{"application/json": Object{"schema": ref("ReleaseBlocked")}}}
		return r
	}
	return Object{
		base: Object{
			"get": Object{
				"operationId": "listReleases",
				"summary":     "List the releases",
				"description": "The most recently changed first. Needs a token whose role may read @releases.",
				"tags":        tag,
				"parameters":  []Object{queryParam("status", "string", "Keep the releases with these statuses, separated by commas: open, scheduled, published, reverted.")},
				"responses": responses("200", Object{
					"type": "object", "required": []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("Release")}},
				}, "401", "403", "422"),
			},
			"post": Object{
				"operationId": "createRelease",
				"summary":     "Create a release",
				"description": "Needs a token whose role may create @releases.",
				"tags":        tag,
				"requestBody": body("ReleaseInput"),
				"responses":   responses("201", one, "401", "403", "422"),
			},
		},
		base + "/{id}": Object{
			"parameters": []Object{id},
			"get": Object{
				"operationId": "showRelease",
				"summary":     "Read a release with its documents, blockers and warnings",
				"tags":        tag,
				"responses":   responses("200", detail, "401", "403", "404"),
			},
			"patch": Object{
				"operationId": "updateRelease",
				"summary":     "Change a release's title and description",
				"description": "Needs a token whose role may update @releases.",
				"tags":        tag,
				"requestBody": body("ReleaseInput"),
				"responses":   responses("200", one, "401", "403", "404", "409", "422"),
			},
			"delete": Object{
				"operationId": "deleteRelease",
				"summary":     "Delete a release",
				"description": "Cancels its schedule. What it published stays published, and its history stays. Needs a token whose role may delete @releases.",
				"tags":        tag,
				"responses":   responses("204", nil, "401", "403", "404"),
			},
		},
		base + "/{id}/items": Object{
			"parameters": []Object{id},
			"post": Object{
				"operationId": "addToRelease",
				"summary":     "Add a document to a release, or change what the release does to it",
				"description": "A publish pins the record's latest save. Needs update on @releases and preview on the collection; the release must be open or reverted.",
				"tags":        tag,
				"requestBody": body("ReleaseItemInput"),
				"responses":   responses("200", detail, "401", "403", "404", "409", "422"),
			},
		},
		base + "/{id}/items/{collection}/{record}": Object{
			"parameters": []Object{id, collection, record},
			"patch": Object{
				"operationId": "updateReleaseItem",
				"summary":     "Bring a document of a release up to date, or resolve its conflict",
				"tags":        tag,
				"requestBody": body("ReleaseItemUpdate"),
				"responses":   responses("200", detail, "401", "403", "404", "409", "422"),
			},
			"delete": Object{
				"operationId": "removeFromRelease",
				"summary":     "Take a document out of a release",
				"tags":        tag,
				"parameters":  []Object{queryParam("_revision", "integer", "The release's revision the caller saw.")},
				"responses":   responses("200", detail, "401", "403", "404", "409"),
			},
		},
		base + "/{id}/publish": Object{
			"parameters": []Object{id},
			"post": Object{
				"operationId": "publishRelease",
				"summary":     "Publish a release as a whole",
				"description": "In one transaction and one changeset: each document's pinned version is published, or the document unpublished. All or nothing. Needs update on @releases and publish on every collection the release touches; every pinned version must validate and, where a review workflow applies, be approved.",
				"tags":        tag,
				"requestBody": Object{"required": false, "content": Object{"application/json": Object{"schema": ref("ReleaseRevision")}}},
				"responses":   blocked(responses("200", detail, "401", "403", "404")),
			},
		},
		base + "/{id}/schedule": Object{
			"parameters": []Object{id},
			"put": Object{
				"operationId": "scheduleRelease",
				"summary":     "Schedule a release",
				"description": "Its documents cannot change until it is unscheduled, and none may have a publish schedule of its own. It is checked again when it runs; a failure opens it again with the reason.",
				"tags":        tag,
				"requestBody": body("ReleaseSchedule"),
				"responses":   blocked(responses("200", detail, "401", "403", "404", "422")),
			},
			"post": Object{
				"operationId": "scheduleReleaseByPost",
				"deprecated":  true,
				"summary":     "Schedule a release (use PUT)",
				"description": "The same as PUT, which replaces it in 0.8.",
				"tags":        tag,
				"requestBody": body("ReleaseSchedule"),
				"responses":   blocked(responses("200", detail, "401", "403", "404", "422")),
			},
			"delete": Object{
				"operationId": "unscheduleRelease",
				"summary":     "Cancel a release's schedule",
				"tags":        tag,
				"responses":   responses("200", detail, "401", "403", "404"),
			},
		},
		base + "/{id}/revert": Object{
			"parameters": []Object{id},
			"post": Object{
				"operationId": "revertRelease",
				"summary":     "Revert a published release",
				"description": "In one changeset, each document gets back the published state the release replaced. Documents whose published state changed since are left alone unless included.",
				"tags":        tag,
				"requestBody": Object{"required": false, "content": Object{"application/json": Object{"schema": ref("ReleaseRevert")}}},
				"responses": responses("200", Object{
					"type": "object", "required": []string{"data", "skipped"},
					"properties": Object{
						"data":    ref("ReleaseDetail"),
						"skipped": Object{"type": "array", "items": Object{"type": "string"}, "description": "Documents left alone, as collection/id."},
					},
				}, "401", "403", "404", "409", "422"),
			},
		},
	}
}
