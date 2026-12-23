package openapi

// The activity log (ADR 0031): GET /audit and GET /audit/export.

// auditSchemas describe an entry of the activity log and a page of them.
func auditSchemas() Object {
	return Object{
		"AuditEntry": Object{
			"type":     "object",
			"required": []string{"kind", "id", "created_at", "event", "outcome", "actor", "data"},
			"properties": Object{
				"kind":       Object{"type": "string", "enum": []string{"version", "event"}, "description": "A version (a change to something with state) or an audit event (a sign-in, token use, a schema apply, a backup…)."},
				"id":         Object{"type": "string", "format": "uuid"},
				"created_at": Object{"type": "string", "format": "date-time"},
				"event":      Object{"type": "string", "description": "What happened, such as record.published, user.updated, token.revoked, auth.signed_in or auth.sign_in_failed."},
				"outcome":    Object{"type": "string", "enum": []string{"ok", "failed", "denied"}},
				"actor": Object{
					"type":     "object",
					"required": []string{"kind", "name"},
					"properties": Object{
						"kind": Object{"type": "string", "enum": []string{"user", "token", "system", ""}, "description": "Empty for a failed sign-in with an email address that belongs to nobody."},
						"id":   Object{"type": "string"},
						"name": Object{"type": "string"},
					},
				},
				"subject":      Object{"type": "string", "description": "A collection, @media, or one of Pannier's tables such as pannier_users."},
				"subject_id":   Object{"type": "string"},
				"title":        Object{"type": "string", "description": "The subject as people know it: a record's title, a user's or token's name, a role's label, a file name."},
				"changeset_id": Object{"type": "string", "format": "uuid"},
				"via":          Object{"type": "string", "enum": []string{"admin", "api", "local", "cli", "schedule", "system", "agent", "release", "action", "job", "workflow"}, "description": "Where the change came from. Versions written before the audit log existed have none."},
				"ip":           Object{"type": "string", "description": "The client's address, as the AuditIPs setting keeps it."},
				"user_agent":   Object{"type": "string"},
				"host":         Object{"type": "string", "description": "The operating-system user and host that ran a command."},
				"note":         Object{"type": "string"},
				"client":       Object{"type": "string", "description": "For a change an AI agent made: the agent's own name and version, as it reported them (ADR 0039)."},
				"action":       Object{"type": "string", "description": "For a change a record action made (via action): the action's ID (ADR 0050)."},
				"action_by": Object{
					"type": "object", "required": []string{"kind", "name"},
					"description": "For a change a record action made: who ran it, also when the action wrote as the system.",
					"properties":  Object{"kind": Object{"type": "string"}, "id": Object{"type": "string"}, "name": Object{"type": "string"}},
				},
				"job":     Object{"type": "string", "description": "For a change or event in a queued job (via job) or a workflow step (via workflow): the job's or the workflow's name, as Laravel Go records it (ADR 0050)."},
				"number":  Object{"type": "integer", "description": "For a version: its number. Read the snapshot from the record's versions."},
				"op":      Object{"type": "string", "enum": []string{"create", "update", "delete", "publish", "unpublish"}},
				"changed": Object{"type": "array", "items": Object{"type": "string"}},
				"cause":   ref("VersionCause"),
				"data":    Object{"type": "object", "description": "Event-specific details. Never a password, a token's text or a snapshot. For a version with a cause: release_title, the release's title now (absent once it is deleted), and original, the title of the record a duplicate copies while it exists and the token may read it."},
			},
		},
		"AuditPage": Object{
			"type":     "object",
			"required": []string{"data", "next_cursor"},
			"properties": Object{
				"data":        Object{"type": "array", "items": ref("AuditEntry")},
				"next_cursor": Object{"type": []string{"string", "null"}, "description": "Pass as cursor for older entries; null at the end."},
			},
		},
	}
}

// auditParams are the activity log's filters.
func auditParams() []Object {
	return []Object{
		queryParam("since", "string", "From this date (2026-12-01) or time (RFC 3339)."),
		queryParam("until", "string", "Before this time, or to the end of this date."),
		queryParam("event", "string", "Event names or patterns, comma-separated, such as auth.* or record.published."),
		queryParam("group", "string", "content, publishing, media, people, auth, schema, reviews or submissions; comma-separated."),
		queryParam("actor", "string", "user:<id>, token:<id>, or a kind: user, token, system."),
		queryParam("subject", "string", "A collection, @media, or one of Pannier's tables such as pannier_users."),
		queryParam("subject_id", "string", "One record, user or token."),
		queryParam("changeset", "string", "The versions of one changeset."),
		queryParam("failed", "boolean", "Only events that failed or were denied, and the versions that record a failure: a schedule or a scheduled release that could not be carried out."),
		queryParam("ai", "boolean", "Only the record versions saved with suggestions AI made in the admin's form (ADR 0053), whose cause has ai; no events."),
	}
}

func auditPaths(basePath string) Object {
	base := basePath + "/audit"
	tag := []string{"Activity log"}
	description := "Content changes follow each collection's read permission (preview for collections with drafts). Changes to users, tokens and roles, and every audit event, need read on @audit. A token that may read neither gets a 403."
	return Object{
		base: Object{
			"get": Object{
				"operationId": "listAudit",
				"summary":     "List the activity log, newest first",
				"description": description,
				"tags":        tag,
				"parameters": append(auditParams(),
					queryParam("cursor", "string", "The next_cursor of the page before."),
					queryParam("limit", "integer", "Entries per page, 1 to 500. Default 50."),
				),
				"responses": responses("200", ref("AuditPage"), "401", "403", "422"),
			},
		},
		base + "/export": Object{
			"get": Object{
				"operationId": "exportAudit",
				"summary":     "Download the activity log as JSON Lines or CSV",
				"description": description + " The download is streamed, and recorded as an audit.exported event.",
				"tags":        tag,
				"parameters": append(auditParams(),
					Object{"name": "format", "in": "query", "description": "jsonl (default) or csv.", "schema": Object{"type": "string", "enum": []string{"jsonl", "csv"}}},
				),
				"responses": Object{
					"200": Object{
						"description": "One entry per line (JSON Lines), or a CSV file with a header row.",
						"content": Object{
							"application/x-ndjson": Object{"schema": Object{"type": "string"}},
							"text/csv":             Object{"schema": Object{"type": "string"}},
						},
					},
					"401": responses("200", nil, "401")["401"],
					"403": responses("200", nil, "403")["403"],
					"422": responses("200", nil, "422")["422"],
				},
			},
		},
	}
}
