package openapi

import "github.com/panniercms/pannier/schema"

// Review workflows (ADR 0031, phase 3b): workflows as data, a record's
// stage and reviews, and the documents waiting for the caller's approval.

// workflowSchemas describe a workflow, a record's review and their input.
func workflowSchemas() Object {
	dateTime := Object{"type": "string", "format": "date-time"}
	key := Object{"type": "string", "pattern": "^[a-z][a-z0-9_]{0,39}$"}
	stage := Object{
		"type":     "object",
		"required": []string{"key", "label"},
		"properties": Object{
			"key":         key,
			"label":       Object{"type": "string", "maxLength": 60},
			"publishable": Object{"type": "boolean", "description": "A document in this stage may be published. It enters the stage only with the approvals the stage asks for, for its latest save. The first stage may not be publishable."},
			"approvals":   Object{"type": "integer", "minimum": 1, "maximum": 20, "description": "How many approvals entering the stage needs. Publishable stages only; 1 when left out."},
			"approvers":   Object{"type": "array", "items": Object{"type": "string"}, "description": "The roles whose approvals count, by name; every role that may approve when empty. Publishable stages only."},
			"self_approval": Object{"type": "boolean",
				"description": "The author of a version may approve it. Off by default. Publishable stages only."},
		},
	}
	actor := Object{
		"type":     "object",
		"required": []string{"kind", "name"},
		"properties": Object{
			"kind": Object{"type": "string", "enum": []string{"user", "token", "system"}},
			"id":   Object{"type": "string"},
			"name": Object{"type": "string", "description": "The name at the time."},
		},
	}
	nullableActor := Object{"anyOf": []any{ref("ReviewActor"), Object{"type": "null"}}}
	return Object{
		"WorkflowStage": stage,
		"ReviewActor":   actor,
		"Workflow": Object{
			"type":        "object",
			"description": "A review workflow: stages a document of its collections moves through before it may be published.",
			"required":    []string{"id", "name", "label", "collections", "stages", "created_at", "updated_at"},
			"properties": Object{
				"id":          Object{"type": "string", "format": "uuid"},
				"name":        key,
				"label":       Object{"type": "string"},
				"collections": Object{"type": "array", "items": Object{"type": "string"}, "description": "Collections with drafts; each in one workflow at most."},
				"stages":      Object{"type": "array", "items": ref("WorkflowStage")},
				"created_at":  dateTime,
				"updated_at":  dateTime,
			},
		},
		"WorkflowInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"name", "label", "stages"},
			"properties": Object{
				"name":        key,
				"label":       Object{"type": "string", "maxLength": 80},
				"collections": Object{"type": "array", "items": Object{"type": "string"}},
				"stages":      Object{"type": "array", "minItems": 2, "maxItems": 20, "items": ref("WorkflowStage")},
			},
		},
		"Review": Object{
			"type":     "object",
			"required": []string{"id", "collection", "record_id", "version", "verdict", "author", "body", "created_at", "counts"},
			"properties": Object{
				"id":         Object{"type": "string", "format": "uuid"},
				"collection": Object{"type": "string"},
				"record_id":  Object{"type": "string", "format": "uuid"},
				"version":    Object{"type": "integer", "description": "The save the review is about."},
				"verdict":    Object{"type": "string", "enum": []string{"approve", "request_changes"}},
				"author":     ref("ReviewActor"),
				"role":       Object{"type": "string", "description": "The reviewer's role when reviewing."},
				"body":       Object{"type": "string", "description": "The comment of a request for changes; may be empty for an approval."},
				"created_at": dateTime,
				"counts":     Object{"type": "boolean", "description": "The approval counts now: for the latest save, after its last request for changes, by a role the stage names, and not by the version's author unless the stage allows it."},
			},
		},
		"DocumentReview": Object{
			"type":        "object",
			"description": "Where a record stands in its collection's workflow. The stage belongs to the latest save: a save after the record moved puts it in the first stage again.",
			"required":    []string{"workflow", "stage", "version", "moved_by", "moved_at", "approved", "approvals", "needed", "next_publishable", "reviews"},
			"properties": Object{
				"workflow":         ref("Workflow"),
				"stage":            Object{"type": "string", "description": "The key of the stage the latest save is in."},
				"version":          Object{"type": "integer", "description": "The latest save."},
				"moved_by":         nullableActor,
				"moved_at":         Object{"type": []string{"string", "null"}, "format": "date-time"},
				"approved":         Object{"type": "boolean", "description": "The latest save may be published."},
				"approvals":        Object{"type": "integer", "description": "Approvals of the latest save that count."},
				"needed":           Object{"type": "integer", "description": "Approvals the publishable stage asks for."},
				"next_publishable": Object{"type": "string", "description": "The key of the stage approving leads to."},
				"reviews":          Object{"type": "array", "items": ref("Review"), "description": "Every review, the newest first."},
			},
		},
		"StageMove": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"stage"},
			"properties": Object{
				"stage":    key,
				"_version": Object{"type": "integer", "description": "The version you last saw. The move is refused with a 409 when the record was saved since."},
			},
		},
		"ReviewInput": Object{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"verdict"},
			"properties": Object{
				"verdict":  Object{"type": "string", "enum": []string{"approve", "request_changes"}},
				"body":     Object{"type": "string", "maxLength": 5000, "description": "Required to request changes: what should change."},
				"_version": Object{"type": "integer", "description": "The version you looked at. The review is refused with a 409 when the record was saved since."},
			},
		},
		"WaitingReview": Object{
			"type":     "object",
			"required": []string{"collection", "id", "title", "stage", "approval", "version", "approvals", "needed", "moved_by", "moved_at"},
			"properties": Object{
				"collection": Object{"type": "string"},
				"id":         Object{"type": "string", "format": "uuid"},
				"title":      Object{"type": "string"},
				"stage":      ref("WorkflowStage"),
				"approval":   ref("WorkflowStage"),
				"version":    Object{"type": "integer"},
				"approvals":  Object{"type": "integer"},
				"needed":     Object{"type": "integer"},
				"moved_by":   nullableActor,
				"moved_at":   dateTime,
			},
		},
	}
}

// workflowPaths are the routes of the workflows themselves.
func workflowPaths(basePath string) Object {
	base := basePath + "/workflows"
	tag := []string{"Review workflows"}
	one := Object{"type": "object", "required": []string{"data"}, "properties": Object{"data": ref("Workflow")}}
	param := Object{"name": "id", "in": "path", "required": true, "schema": Object{"type": "string"},
		"description": "The workflow's ID or name."}
	return Object{
		base: Object{
			"get": Object{
				"operationId": "listWorkflows",
				"summary":     "List the review workflows",
				"description": "Needs a token whose role may read @workflows.",
				"tags":        tag,
				"responses": responses("200", Object{
					"type": "object", "required": []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("Workflow")}},
				}, "401", "403"),
			},
			"post": Object{
				"operationId": "createWorkflow",
				"summary":     "Create a review workflow",
				"description": "Needs a token whose role may update @workflows.",
				"tags":        tag,
				"requestBody": body("WorkflowInput"),
				"responses":   responses("201", one, "401", "403", "422"),
			},
		},
		base + "/reviews": Object{
			"get": Object{
				"operationId": "listWaitingReviews",
				"summary":     "List the documents waiting for an approval the token may give",
				"description": "The longest waiting first: in a stage that waits for approvals, at their latest save, in collections where the token's role may approve, not approved by the token since the last request for changes.",
				"tags":        tag,
				"responses": responses("200", Object{
					"type": "object", "required": []string{"data"},
					"properties": Object{"data": Object{"type": "array", "items": ref("WaitingReview")}},
				}, "401"),
			},
		},
		base + "/{id}": Object{
			"parameters": []Object{param},
			"get": Object{
				"operationId": "showWorkflow",
				"summary":     "Read a review workflow",
				"tags":        tag,
				"responses":   responses("200", one, "401", "403", "404"),
			},
			"patch": Object{
				"operationId": "updateWorkflow",
				"summary":     "Replace a review workflow's settings",
				"description": "Send all of them. Documents keep their stage when its key is still in the workflow.",
				"tags":        tag,
				"requestBody": body("WorkflowInput"),
				"responses":   responses("200", one, "401", "403", "404", "422"),
			},
			"delete": Object{
				"operationId": "deleteWorkflow",
				"summary":     "Delete a review workflow",
				"description": "Its collections publish without approval again. Reviews stay in history.",
				"tags":        tag,
				"responses":   responses("204", nil, "401", "403", "404"),
			},
		},
	}
}

// reviewPaths are the review routes of c, a collection with drafts.
func reviewPaths(c *schema.Collection, base, name string, tag []string) Object {
	one := Object{"type": "object", "required": []string{"data"}, "properties": Object{"data": ref("DocumentReview")}}
	reviewParam := Object{"name": "review", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}}
	return Object{
		base + "/{id}/workflow": Object{
			"parameters": []Object{idParam()},
			"get": Object{
				"operationId": "review" + name,
				"summary":     "Read where " + article(c) + " stands in its review workflow",
				"description": "Needs a token whose role may preview " + c.Name + ". A 404 when the collection has no workflow.",
				"tags":        tag,
				"responses":   responses("200", one, "401", "403", "404"),
			},
		},
		base + "/{id}/workflow/stage": Object{
			"parameters": []Object{idParam()},
			"post": Object{
				"operationId": "move" + name + "Stage",
				"summary":     "Move " + article(c) + " to a stage of its workflow",
				"description": "Needs permission to update it. A stage that may be published needs the approvals it asks for, for the latest save.",
				"tags":        tag,
				"requestBody": body("StageMove"),
				"responses":   responses("200", one, "401", "403", "404", "409", "422"),
			},
		},
		base + "/{id}/reviews": Object{
			"parameters": []Object{idParam()},
			"post": Object{
				"operationId": "review" + name + "Version",
				"summary":     "Approve the latest save of " + article(c) + ", or ask for changes",
				"description": "Needs a token whose role may approve " + c.Name + " and is one the stage names. Nobody approves a version they made unless the stage allows it. With enough approvals the record moves to the stage that may be published; asking for changes moves it back to the first stage and tells its author.",
				"tags":        tag,
				"requestBody": body("ReviewInput"),
				"responses":   responses("201", one, "401", "403", "404", "409", "422"),
			},
		},
		base + "/{id}/reviews/{review}": Object{
			"parameters": []Object{idParam(), reviewParam},
			"delete": Object{
				"operationId": "withdraw" + name + "Review",
				"summary":     "Withdraw one of your own reviews",
				"description": "An approval the stage needed moves the record back to the stage before it.",
				"tags":        tag,
				"responses":   responses("200", one, "401", "403", "404"),
			},
		},
	}
}
