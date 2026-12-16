package tsgen

import "strings"

// Forms (ADR 0034): a form's fields change without a deploy, so there is
// no type per form; these are the shapes that do not change.

// writeForms writes FormDefinition, the FormField union by type,
// SubmissionResult and SubmissionErrors.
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

/** A refused submission: a 422, 409 or 429, in the visitor's language. */
export interface SubmissionErrors {
    message: string;
    /** The messages by field name. */
    errors?: Record<string, string[]>;
}
`)
}
