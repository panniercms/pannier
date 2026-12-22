package openapi

// Forms (ADR 0034): a published form's definition and a visitor's
// submission are public; reading and changing submissions needs a token
// with @submissions. A form's fields change without a deploy, so the
// types describe what does not change: the definition, a field, the
// answer to a submit and its errors.

// formSchemas returns the schemas of the forms' endpoints.
func formSchemas() Object {
	nullableString := Object{"type": []string{"string", "null"}}
	richText := Object{
		"type": "object", "required": []string{"doc", "html"},
		"properties": Object{
			"doc":  Object{"type": "object", "description": "The rich text document."},
			"html": Object{"type": "string", "description": "The same text as HTML, ready to show."},
		},
	}
	return Object{
		"FormRichText": richText,
		"FormOption": Object{
			"type": "object", "required": []string{"value", "label"},
			"properties": Object{"value": Object{"type": "string"}, "label": Object{"type": "string"}},
		},
		"FormField": Object{
			"type": "object", "required": []string{"type"},
			"description": "One question, or a message between questions. A field's answer is sent under its name.",
			"properties": Object{
				"type":         Object{"type": "string", "enum": []string{"text", "email", "textarea", "number", "select", "checkbox", "date", "consent", "file", "message"}},
				"name":         Object{"type": "string"},
				"label":        Object{"type": "string"},
				"help":         Object{"type": "string"},
				"required":     Object{"type": "boolean"},
				"placeholder":  Object{"type": "string"},
				"max_length":   Object{"type": "integer"},
				"autocomplete": Object{"type": "string"},
				"min":          Object{"description": "A number's or a date's smallest value.", "type": []string{"number", "string"}},
				"max":          Object{"description": "A number's or a date's largest value.", "type": []string{"number", "string"}},
				"decimals":     Object{"type": "integer", "description": "Digits after the point; a decimal is sent as a string."},
				"not_in_past":  Object{"type": "boolean"},
				"display":      Object{"type": "string", "enum": []string{"dropdown", "radio", "checkboxes"}, "description": "With checkboxes, the answer is a list of values."},
				"options":      Object{"type": "array", "items": ref("FormOption")},
				"default":      Object{"type": "boolean", "description": "A checkbox that starts ticked. A consent never does."},
				"text":         ref("FormRichText"),
				"accept": Object{"type": "array", "description": "The kinds of file a file field takes, judged from each file's bytes.",
					"items": Object{"type": "string", "enum": []string{"pdf", "png", "jpeg", "webp", "text", "docx", "odt"}}},
				"accept_types": Object{"type": "string", "description": "The same as an HTML accept attribute: MIME types and extensions."},
				"max_size":     Object{"type": "integer", "description": "A file field's largest file, in bytes."},
				"max_files":    Object{"type": "integer", "description": "How many files a file field takes, from 1 to 5."},
			},
		},
		"FormDefinition": Object{
			"type":     "object",
			"required": []string{"id", "slug", "_version", "title", "status", "submit_label", "submit_url", "fields"},
			"properties": Object{
				"id":           Object{"type": "string", "format": "uuid"},
				"slug":         Object{"type": "string"},
				"_version":     Object{"type": "integer", "description": "The published version, which a submission records."},
				"_locale":      Object{"type": "string"},
				"title":        Object{"type": "string"},
				"status":       Object{"type": "string", "enum": []string{"open", "closed"}},
				"submit_label": Object{"type": "string", "description": "Empty for the visitor's word for Send."},
				"submit_url":   Object{"type": "string", "format": "uri"},
				"honeypot":     Object{"type": "string", "description": "An input to add, hidden from people, which must stay empty."},
				"captcha": Object{
					"type": "object", "required": []string{"provider", "site_key", "field"},
					"description": "The captcha the form asks for, when the site has a provider: draw the provider's widget with the site key, and send its token under field.",
					"properties": Object{
						"provider": Object{"type": "string", "description": "turnstile, hcaptcha, recaptcha, recaptcha-v3, or the site's own."},
						"site_key": Object{"type": "string"},
						"field":    Object{"type": "string", "description": "The key the token is sent under, such as cf-turnstile-response."},
					},
				},
				"fields":         Object{"type": "array", "items": ref("FormField")},
				"closed_message": ref("FormRichText"),
			},
		},
		"SubmissionResult": Object{
			"type":     "object",
			"required": []string{"id", "_form", "_form_version", "_created_at", "confirmation"},
			"properties": Object{
				"id":            Object{"type": "string", "format": "uuid"},
				"_form":         Object{"type": "string", "format": "uuid"},
				"_form_version": Object{"type": "integer"},
				"_created_at":   Object{"type": "string", "format": "date-time"},
				"confirmation": Object{
					"type": "object", "required": []string{"type"},
					"properties": Object{
						"type":    Object{"type": "string", "enum": []string{"message", "redirect"}},
						"message": Object{"type": "object", "description": "The rich text document, for a message."},
						"html":    Object{"type": "string", "description": "The message as HTML."},
						"url":     Object{"type": "string", "format": "uri", "description": "Where to go, for a redirect."},
					},
				},
			},
		},
		"SubmissionErrors": Object{
			"type":     "object",
			"required": []string{"message"},
			"properties": Object{
				"message": Object{"type": "string", "description": "The first error and how many more, in the visitor's language."},
				"errors": Object{"type": "object", "additionalProperties": Object{"type": "array", "items": Object{"type": "string"}},
					"description": "The messages by field name."},
			},
		},
		"Submission": Object{
			"type":     "object",
			"required": []string{"id", "_form", "_form_version", "_locale", "status", "data", "_created_at", "_updated_at", "delete_after"},
			"properties": Object{
				"id":            Object{"type": "string", "format": "uuid"},
				"_form":         Object{"type": "string", "format": "uuid"},
				"_form_version": Object{"type": "integer"},
				"_locale":       Object{"type": "string"},
				"status":        Object{"type": "string", "enum": []string{"new", "read", "done", "spam"}},
				"spam_reason":   Object{"type": "string"},
				"data":          Object{"type": "object", "description": "The answers by field name.", "additionalProperties": true},
				"page":          Object{"type": "string"},
				"ip":            Object{"type": "string"},
				"user_agent":    Object{"type": "string"},
				"delete_after":  Object{"type": []string{"string", "null"}, "format": "date-time"},
				"_created_at":   Object{"type": "string", "format": "date-time"},
				"_updated_at":   Object{"type": "string", "format": "date-time"},
				"_updated_by":   nullableString,
				"files":         Object{"type": "array", "items": ref("SubmissionFile"), "description": "The files sent with it, for the file fields; data holds their IDs under each field's name."},
			},
		},
		"SubmissionFile": Object{
			"type":        "object",
			"required":    []string{"id", "field", "name", "type", "size", "sha256", "created_at"},
			"description": "A file a visitor sent. Download it with GET /submissions/{id}/files/{file}; it is never opened on the server.",
			"properties": Object{
				"id":         Object{"type": "string", "format": "uuid"},
				"field":      Object{"type": "string", "description": "The file field it was sent under."},
				"name":       Object{"type": "string", "description": "The name the visitor's browser gave, cleaned."},
				"type":       Object{"type": "string", "description": "The MIME type judged from its bytes."},
				"size":       Object{"type": "integer"},
				"sha256":     Object{"type": "string", "description": "The SHA-256 of its bytes, in hex."},
				"created_at": Object{"type": "string", "format": "date-time"},
			},
		},
		"SubmissionPage": Object{
			"type": "object", "required": []string{"data", "total"},
			"properties": Object{"data": Object{"type": "array", "items": ref("Submission")}, "total": Object{"type": "integer"}},
		},
	}
}

// formPaths returns the forms' endpoints.
func formPaths(basePath string) Object {
	tags := []string{"Forms"}
	form := Object{"name": "form", "in": "path", "required": true, "description": "The form's ID or slug.", "schema": Object{"type": "string"}}
	locale := Object{"name": "locale", "in": "query", "description": "The visitor's locale: the form's labels and the messages are in it.", "schema": Object{"type": "string"}}
	errorBody := func(text string) Object {
		return Object{"description": text, "content": Object{"application/json": Object{"schema": ref("SubmissionErrors")}}}
	}
	definition := Object{
		"operationId": "getFormDefinition",
		"summary":     "Read a published form, to render it",
		"description": "Public for a published form, whatever the Public role says; private settings, such as who is emailed, are left out. Cached for 60 seconds, with an ETag.",
		"tags":        tags,
		"security":    []Object{{}},
		"parameters":  []Object{form, locale},
		"responses": Object{
			"200": Object{"description": "Success.", "content": Object{"application/json": Object{"schema": ref("FormDefinition")}}},
			"304": Object{"description": "Not modified."},
			"404": Object{"description": "No published form has this ID or slug.", "content": Object{"application/json": Object{"schema": ref("Error")}}},
		},
	}
	submit := Object{
		"operationId": "submitForm",
		"summary":     "Send a form",
		"description": "Public for a published, open form: no token and no CSRF token. Limited per IP address and form (5 a minute, 30 an hour), per form (300 an hour) and per IP address (60 an hour), unless the token may create submissions. " +
			"Send the answers by field name, the honeypot empty, the captcha's token under its field when the form has one, and an Idempotency-Key header to make a repeat return the first submission. A submission caught as spam gets the same answer as any other, and so does one whose captcha the provider could not check, which is kept as spam. A captcha token is used once: draw the widget again after any error.",
		"tags":     tags,
		"security": []Object{{}, {"token": []string{}}},
		"parameters": []Object{form, locale,
			{"name": "Idempotency-Key", "in": "header", "schema": Object{"type": "string", "maxLength": 100}}},
		"requestBody": Object{"required": true, "content": Object{
			"application/json": Object{"schema": Object{"type": "object", "additionalProperties": true}},
			"multipart/form-data": Object{"schema": Object{"type": "object", "additionalProperties": true,
				"description": "The answers as form values, and each file under its file field's name: once, repeated, or as name[0], name[1]. A JSON body cannot carry files."}},
		}},
		"responses": Object{
			"201": Object{"description": "Stored.", "content": Object{"application/json": Object{"schema": ref("SubmissionResult")}}},
			"403": errorBody("The request came from a site that Forms.Origins does not list."),
			"404": Object{"description": "No published form has this ID or slug.", "content": Object{"application/json": Object{"schema": ref("Error")}}},
			"409": errorBody("The form is closed."),
			"413": Object{"description": "The request is larger than Forms.MaxBody (64 KiB by default), or its files than the form's file fields take together (at most Forms.MaxUpload, 25 MiB by default); for a form with a file field, the message is in the visitor's language."},
			"422": errorBody("An answer is missing or not valid, or names no field of the form, or the captcha failed (under _captcha), or a file was refused: its type, its name, its size, how many, or the form's files for the day."),
			"429": errorBody("Too many submissions. Retry after the seconds in the Retry-After header."),
		},
	}
	list := Object{
		"operationId": "listSubmissions",
		"summary":     "List a form's submissions",
		"description": "Needs read on @submissions or this form's submissions. Newest first; without status, spam is left out. Recorded in the audit log.",
		"tags":        tags,
		"parameters": []Object{form,
			{"name": "status", "in": "query", "schema": Object{"type": "string", "enum": []string{"new", "read", "done", "spam"}}},
			{"name": "since", "in": "query", "schema": Object{"type": "string", "format": "date-time"}},
			{"name": "until", "in": "query", "schema": Object{"type": "string", "format": "date-time"}},
			{"name": "search", "in": "query", "description": "Text in any answer.", "schema": Object{"type": "string"}},
			{"name": "limit", "in": "query", "schema": Object{"type": "integer", "minimum": 1, "maximum": 100, "default": 25}},
			{"name": "offset", "in": "query", "schema": Object{"type": "integer", "minimum": 0}},
		},
		"responses": responses("200", ref("SubmissionPage"), "401", "403", "404"),
	}
	id := Object{"name": "id", "in": "path", "required": true, "schema": Object{"type": "string", "format": "uuid"}}
	show := Object{"operationId": "getSubmission", "summary": "Read a submission", "tags": tags, "parameters": []Object{id},
		"description": "Needs read on its form's submissions. Recorded in the audit log.",
		"responses":   responses("200", ref("Submission"), "401", "403", "404")}
	update := Object{"operationId": "updateSubmission", "summary": "Change a submission's status", "tags": tags, "parameters": []Object{id},
		"description": "Needs update on its form's submissions. Taking one out of spam sends its notifications.",
		"requestBody": Object{"required": true, "content": Object{"application/json": Object{"schema": Object{
			"type": "object", "required": []string{"status"},
			"properties": Object{"status": Object{"type": "string", "enum": []string{"new", "read", "done", "spam"}}}}}}},
		"responses": responses("200", ref("Submission"), "401", "403", "404", "422")}
	destroy := Object{"operationId": "deleteSubmission", "summary": "Delete a submission", "tags": tags, "parameters": []Object{id},
		"description": "Needs delete on its form's submissions. Recorded in the audit log, without its values.",
		"responses":   responses("204", nil, "401", "403", "404")}
	file := Object{"name": "file", "in": "path", "required": true, "description": "The file's ID, from the submission's files.", "schema": Object{"type": "string", "format": "uuid"}}
	download := Object{"operationId": "downloadSubmissionFile", "summary": "Download a file a visitor sent", "tags": tags, "parameters": []Object{id, file},
		"description": "Needs read on its form's submissions. Sent as an attachment with the type judged when it was sent, X-Content-Type-Options: nosniff and a sandbox Content-Security-Policy; Range requests work. Recorded in the audit log (submission.file_downloaded) for each download that starts at the first byte. The file comes from a stranger: Pannier never opens it.",
		"responses": Object{
			"200": Object{"description": "The file.", "content": Object{"application/octet-stream": Object{"schema": Object{"type": "string", "format": "binary"}}}},
			"206": Object{"description": "Part of the file, for a Range request."},
			"401": Object{"description": "No valid token.", "content": Object{"application/json": Object{"schema": ref("Error")}}},
			"403": Object{"description": "The token may not read this form's submissions.", "content": Object{"application/json": Object{"schema": ref("Error")}}},
			"404": Object{"description": "No such submission, no such file of it, or the file is not on the disk.", "content": Object{"application/json": Object{"schema": ref("Error")}}},
		}}
	return Object{
		basePath + "/forms/{form}/definition":       Object{"get": definition},
		basePath + "/forms/{form}/submissions":      Object{"post": submit, "get": list},
		basePath + "/submissions/{id}":              Object{"get": show, "patch": update, "delete": destroy},
		basePath + "/submissions/{id}/files/{file}": Object{"get": download},
	}
}
