package tsgen

import "strings"

// Forms (ADR 0034): a form's fields change without a deploy, so there is
// no type per form; these are the shapes that do not change.

// writeForms writes FormDefinition, the FormField union by type,
// SubmissionResult, SubmissionFile and SubmissionErrors.
func writeForms(b *strings.Builder) {
	b.WriteString(`
/** Rich text in a form's definition: the document, and the same as HTML. */
export interface FormRichText {
    doc: unknown;
    html: string;
}

/** What every field of a form has. */
interface FormFieldBase {
    /** The key its answer is sent under. */
    name: string;
    label: string;
    help?: string;
    required?: boolean;
}

/** One field of a form, by type (GET /api/v1/forms/{form}/definition). */
export type FormField =
    | (FormFieldBase & { type: 'text'; placeholder?: string; max_length: number; autocomplete?: string })
    | (FormFieldBase & { type: 'email'; placeholder?: string })
    | (FormFieldBase & { type: 'textarea'; placeholder?: string; max_length: number })
    | (FormFieldBase & { type: 'number'; min?: number; max?: number; /** Digits after the point; a decimal is sent as a string. */ decimals?: number })
    | (FormFieldBase & {
          type: 'select';
          /** With checkboxes, the answer is a list of values. */
          display: 'dropdown' | 'radio' | 'checkboxes';
          options: { value: string; label: string }[];
      })
    | (FormFieldBase & { type: 'checkbox'; default?: boolean })
    | (FormFieldBase & { type: 'date'; min?: string; max?: string; not_in_past?: boolean })
    | (FormFieldBase & { type: 'consent'; text?: FormRichText })
    | (FormFieldBase & {
          type: 'file';
          /** The kinds of file it takes, judged from each file's bytes. */
          accept: ('pdf' | 'png' | 'jpeg' | 'webp' | 'text' | 'docx' | 'odt')[];
          /** The same as an HTML accept attribute: MIME types and extensions. */
          accept_types: string;
          /** The largest file, in bytes. */
          max_size: number;
          /** How many files, from 1 to 5. Send them as multipart/form-data under the field's name. */
          max_files: number;
      })
    | { type: 'message'; text?: FormRichText };

/** A published form, as a front end renders it. */
export interface FormDefinition {
    id: string;
    slug: string;
    /** The published version, which a submission records. */
    _version: number;
    _locale?: string;
    title: string;
    status: 'open' | 'closed';
    /** Empty for the visitor's word for Send. */
    submit_label: string;
    submit_url: string;
    /** An input to add, hidden from people, which must stay empty. */
    honeypot?: string;
    /** The captcha the form asks for, when the site has a provider: draw the provider's widget with site_key, and send its token under field. */
    captcha?: { provider: 'turnstile' | 'hcaptcha' | 'recaptcha' | 'recaptcha-v3' | (string & {}); site_key: string; field: string };
    fields: FormField[];
    closed_message?: FormRichText;
}

/** The answer to POST /api/v1/forms/{form}/submissions. */
export interface SubmissionResult {
    id: string;
    _form: string;
    _form_version: number;
    _created_at: string;
    confirmation: { type: 'message'; message?: unknown; html?: string } | { type: 'redirect'; url: string };
}

/** A file a visitor sent with a submission: download it with GET /api/v1/submissions/{id}/files/{file}. */
export interface SubmissionFile {
    id: string;
    /** The file field it was sent under. */
    field: string;
    /** The name the visitor's browser gave, cleaned. */
    name: string;
    /** The MIME type judged from its bytes. */
    type: string;
    size: number;
    sha256: string;
    created_at: string;
}

/** A refused submission: a 422, 409 or 429, in the visitor's language. */
export interface SubmissionErrors {
    message: string;
    /** The messages by field name. */
    errors?: Record<string, string[]>;
}
`)
}
