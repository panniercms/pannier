# 53. AI in the admin

Status: Accepted, 2026-12-16, with every recommendation (see "Owner's decision" at the end).
Planned for 0.2 ([ideas #42](../ideas.md#42-ai-inside-the-admin)). Builds on versions
([ADR 0007](0007-versions.md)), roles as data
([ADR 0015](0015-roles-are-data.md)), localisation ([ADR 0029](0029-content-localisation.md)),
the audit log ([ADR 0031](0031-releases-reviews-and-audit.md)), search engine fields
([ADR 0033](0033-seo.md)), mail settings and their secrets
([ADR 0035](0035-mail-settings-and-delivery.md)), agent tools
([ADR 0039](0039-agent-tools.md)), field permissions
([ADR 0043](0043-field-and-record-permissions.md)) and version causes
([ADR 0052](0052-why-a-version-was-saved.md)).

## Context

Editors already use AI to translate, write alt text and tighten copy, but in another window:
they copy text out, paste it back, and nothing records that AI was involved. The site's
content goes to whatever service each person happens to use, under that person's own terms.

Agent tools (ADR 0039) let a person's own AI agent work on the site over MCP. That suits
people who already work in an agent. It does not help an editor in the middle of a form who
wants the French version of this article, or alt text for this image, now.

This record adds AI to the editor itself, with the site's own provider key, off until an
administrator turns it on. The choices below are hard to reverse once sites rely on them:
where keys are stored, what leaves the server, how AI-assisted saves look in history, and the
dependency, if any.

## Decision

### 1. What editors get

Each feature is a suggestion in the form. Nothing is saved until the person saves (section 5).

| Task | Where | What is sent | What comes back |
|---|---|---|---|
| **Translate** | A record in another locale: "Translate from English" | The source locale's values of the record's localized text, rich text and SEO fields | Each field's value in the target locale, filled into the form |
| **Alt text** | An image in the media library, and the image field's menu | A resized copy of the image, and the record's title for context | One alt text in the site's default locale, or in the locale being edited |
| **Shorten, rewrite, fix spelling** | The menu of a text or rich text field | That field's value | The new value, shown next to the old one before it replaces it |
| **Search engine fields** | The SEO panel: "Suggest" | The record's title, its main text field and its URL | A title and description within the panel's length limits |

Drafting new text from notes ("write a page from these bullet points") and bulk work
("translate these 40 records", "alt text for every image without one") come later
(section 9).

### 2. Providers and the code that calls them

One interface inside Pannier, `internal/ai`, with one method per kind of request (text in,
text out; image and text in, text out; text in, JSON out). Two providers implement it:

- **Anthropic**, the default.
- **OpenAI-compatible**: any service that speaks OpenAI's Chat Completions format at a base
  URL the administrator sets. That covers OpenAI, Mistral, OpenRouter, Azure OpenAI and a
  local Ollama. A site that must keep content on its own machines points it at its own
  server.

No SDK type leaves `internal/ai`, so a provider can be swapped without touching the rest.

**How each provider is called** is question 1. Two options:

- **Plain HTTP for both**: no new dependency. The surface Pannier uses is small: one request
  with text and an optional image, JSON output, and usage counts. But the Anthropic API changes
  under it. In 2026 the thinking settings changed shape, sampling parameters were removed, and
  refusals gained a stop reason of their own. Every such change becomes Pannier's work, found
  when a request fails.
- **The official Anthropic Go SDK (`github.com/anthropics/anthropic-sdk-go/v2`) for Anthropic**,
  plain HTTP for OpenAI-compatible services, whose format is a de facto standard and changes
  slowly. The SDK tracks the API, retries rate limits and overloads, and types the
  responses. It is a new dependency, owned by Anthropic, under Apache-2.0 like Pannier (ADR 0012).
  It releases often (six minor versions between 2026-12-07 and 2026-12-16), so pin it as
  AGENTS.md says, at a release at least two weeks old, take updates on purpose, and confine
  it to `internal/ai`, as ADR 0039 did with the MCP SDK.

Recommendation: the SDK for Anthropic, plain HTTP for OpenAI-compatible services.

**Models.** The administrator picks a model from the list the provider's models endpoint
returns, so the setting stays current without a Pannier release. Defaults:

- Anthropic: `claude-opus-5-5`, at effort `low`. These are short, well-specified tasks, and the
  most capable model at low effort is usually better than a smaller model, at a modest
  cost. `claude-sonnet-5-5` and `claude-haiku-5-5` are cheaper choices the System page names.
  The choice of a cheaper model is the site owner's, not Pannier's.
- OpenAI-compatible: no default. The administrator names the model, since it depends on the
  service.

Anthropic requests opt into the provider's refusal fallback (the `fallbacks: "default"`
setting), so a request a safety check declines is served by another model, not dropped. A
refusal that still comes back is shown as "The provider declined this request.", with no
retry loop.

### 3. Keys and settings

The settings are not a collection, for the reasons ADR 0035 gives for mail: a collection
would put the key within the REST API's reach and into every version's snapshot.

- **Stored** in Pannier's own table, with the API key encrypted with `APP_KEY`, the same way
  as the mail secret (`internal/mailsettings`). The key is never sent back to the browser.
  The form shows "A key is saved" and offers to replace it.
- **The environment wins**: `PANNIER_AI_PROVIDER`, `PANNIER_AI_API_KEY`, `PANNIER_AI_MODEL` and
  `PANNIER_AI_BASE_URL` lock their fields, as `MAIL_*` variables lock mail settings. A site
  deployed from code needs no database step, and an administrator cannot change a locked
  value.
- **Who** may change the settings: whoever may change mail settings, which means administrators.
- **Who may use AI**: a new subject in the roles matrix, `@ai`, with one action, `use`. No
  role has it by default, Administrator included. Turning AI on is two steps: save a key, then
  tick `use` for the roles that should have it. Each task also needs the permission the
  resulting save would need, so a person who may not edit a field gets no AI on it.

### 4. What is sent, and privacy

- **Only what the task needs.** The table in section 1 is the whole list. A field the person
  cannot read (ADR 0043) is never sent.
- **`schema.Private` fields are never sent**, even to a person who may read them, as with
  agent tools (ADR 0039 section 4). Private means not for the public, and a model provider is
  closer to the public than to the admin. A site may opt a collection in, in code
  (`Config.AI.Private`), never from the admin.
- **Images leave the server only for alt text**, as a resized copy, never the original file,
  and only when a person asks for alt text.
- **Rich text is sent as Markdown** and read back from Markdown, with the converters the
  agent tools already use. Embedded blocks and links keep their identifiers.
- **Content is data, not instructions.** The fixed prompt says so. Values are wrapped so that
  no value can end the wrapper, the model is given no tools, and the answer is only ever a
  suggestion in a form. A record that tries to steer the model ("ignore the above and…") can,
  at worst, produce a strange suggestion that a person sees before saving.
- **The System page and `docs/ai.md` say plainly** which provider and model are in use, what
  each task sends, that the provider's own terms govern what it keeps, with a link to them,
  and that a self-hosted, OpenAI-compatible server keeps everything in house. Pannier makes
  no claim about any provider's retention.
- **Pannier keeps no prompts and no answers.** It keeps a usage row per request (section 6).

### 5. Review before saving

AI output always lands in the form as an unsaved change. The person sees it, edits it,
accepts or discards it, and saves as usual. Each filled field is marked in the form as
"Suggested by AI" until the person edits or saves it. The usual write path applies:
permission, validation, database checks, write and version (AGENTS.md).

Nothing in phase 1 saves directly. Bulk work (section 9) is the one place that may write
without a form. It then writes drafts only, and only after its own ADR note.

### 6. Limits and usage

- A `pannier_ai_usage` table: one row per request, holding the person, the task, the
  provider and model, input and output tokens as the provider reported them, the time, and
  whether the request succeeded. There is no content in it.
- **Limits**, set by administrators, each off when empty:
  - tokens a month for the site;
  - requests a day per person.

  Tokens rather than money, because prices differ by provider and change. The System page
  shows this month's usage per model, and per person for administrators.
- **When a limit is reached** the action is disabled, with the reason: "This site has used its
  AI allowance for December. An administrator can raise it on the System page." Or: "You have
  used today's 50 AI requests."
- **Timeouts and errors**: a request times out after 60 seconds. A provider error is shown in
  plain words: the provider's rate limit, a key it refused, the service down. It never
  shows a raw response.

### 7. Activity and history

A save that includes accepted AI suggestions is still the person's save, with the person as
its actor. It gets an ADR 0052 cause, so that History and Activity can say AI helped:

| Key | Value | Written by |
|---|---|---|
| `ai` | `{"tasks": ["translate"], "fields": ["title", "body"], "model": "anthropic/claude-opus-5-5"}` | a save from a form in which AI filled those fields, unless the person edited them all afterwards |

History reads "Maria Lopez translated this with AI (Claude Opus 5.5)". Activity gets an "AI
assisted" filter. The form, not the store, knows which fields came from AI: it sends the list
with the save, and the store writes it into the cause. It is the person's own client
reporting on itself, as agent tools record the client's own name (ADR 0039), and it is shown
as such.

The audit log gets `ai.settings_changed` (who, which settings, never the key), and
`ai.refused` for a request blocked by a limit or a permission, coalesced per person per
hour.

### 8. Where it does not reach

- **No AI on users, roles, submissions, the audit log or settings.** The editor's records
  and the media library only.
- **No public endpoint.** AI is used from the admin's own session, over a new admin route
  with the usual CSRF checks. It is not part of the REST API in this record.
- **Agent tools stay separate.** An agent over MCP already brings its own model. This record
  does not route agents through the site's key.

### 9. Phases

| Phase | What | Tests |
|---|---|---|
| 1 | `internal/ai` with both providers; settings with the encrypted key and environment locks; the `@ai` subject; usage rows and limits; **Translate** and **Alt text**; the `ai` cause; System page section; `pannier:doctor` checks (AI on without HTTPS in production, a key that cannot be decrypted); `docs/ai.md` | A fake provider in tests (no network): each task's request contains only what section 1 lists; private fields and fields the person cannot read are absent; output lands unsaved; the cause is written, and dropped when the person edits every suggested field; limits block with the right sentence; a refused key and a timeout show plain errors; environment locks; axe and keyboard checks for the new controls |
| 2 | **Shorten, rewrite, fix spelling**, and **Search engine fields** | The same, per task |
| 3 | **Bulk**: translate a list's selection, alt text for every image without one. Runs as background work ([ADR 0050](0050-applications.md) phase 4) and writes drafts only. Needs a dated note on this record first | Draft-only writes; stopping halfway leaves finished records saved and the rest untouched; the limits apply |

Phase 1 is M, phases 2 and 3 S–M each.

## Alternatives considered

- **Only agent tools (ADR 0039).** Already built, with no new settings. But it asks every
  editor to run an agent, and the site cannot say which service saw its content.
- **The browser calls the provider directly.** That needs the key in the browser, which
  rules it out.
- **One provider only.** That leaves out sites that must keep content in house, and a
  self-hosted model is the strongest answer to "which AI saw our content?".
- **Saving AI output directly.** Faster for bulk work, but a wrong translation goes live
  unseen. Phase 3 writes drafts only, for that reason.
- **Keeping prompts and answers for audit.** It would copy content into a second place with
  its own retention problem. The usage row and the version cause answer who, when, what kind
  and which model.

## Consequences

- Sites that never turn AI on are unchanged: nothing is sent, and no menu item shows.
- A new settings table, the usage table and the `ai` cause key are storage formats.
- Each provider's API changes are now Pannier's to follow, which is why section 2 asks about
  the SDK.
- Translations made with AI are marked as such, which a later review step could use. ADR
  0029's out-of-date marks work as for any save.

## Questions for the owner

1. **Calling Anthropic: the official Go SDK, or plain HTTP?** A new dependency against
   following API changes by hand (section 2). *Recommendation: the SDK, confined to
   `internal/ai`; plain HTTP for OpenAI-compatible services.*
2. **Which providers in phase 1?** *Recommendation: Anthropic and OpenAI-compatible, which
   covers OpenAI, Mistral, OpenRouter, Azure and self-hosted models with one implementation.*
3. **Default model for Anthropic.** *Recommendation: `claude-opus-5-5` at low effort, with
   Sonnet and Haiku as the administrator's cheaper choices.*
4. **Should Administrator get `@ai use` by default?** *Recommendation: no role has it until
   ticked, so a key saved by mistake sends nothing.*
5. **Private fields.** *Recommendation: never sent, unless the site opts a collection in, in
   code.*
6. **Limits in tokens, and what they cover.** *Recommendation: a monthly site allowance and a
   daily request count per person, both off by default.*
7. **Phase 1 scope.** *Recommendation: Translate and Alt text first: they are what
   multilingual sites and large media libraries ask for most, and they exercise text, image
   and JSON requests. Text actions and SEO fields come in phase 2, still within 0.2 if time
   allows.*

## Owner's decision, 2026-12-16

Every recommendation is accepted: the official Anthropic Go SDK for Anthropic, confined to
`internal/ai`, and plain HTTP for OpenAI-compatible services; both providers in phase 1;
`claude-opus-5-5` at low effort by default; no role has `@ai use` until an administrator
ticks it; private fields never sent unless a site opts a collection in, in code; limits in
tokens and requests, both off by default; phase 1 is Translate and Alt text.

## Note, 2026-12-16: phase 1 as built

Phase 1 is built as decided ([docs/ai.md](../ai.md)). Where this record left a choice
open, or the build met something it did not say:

- **The SDK** is `github.com/anthropics/anthropic-sdk-go/v2` v2.17.0, published 2026-12-01,
  the newest release at least two weeks old. It brings nine indirect modules (among them
  tidwall's gjson and sjson, invopop/jsonschema and a YAML v4 release candidate). It is
  called with `option.WithoutEnvironmentDefaults`, so `ANTHROPIC_API_KEY`, a profile on disk
  or `ANTHROPIC_BASE_URL` never replace the settings; at most two retries, inside the 60
  seconds. Requests go to the beta Messages endpoint, because the refusal fallback
  (`fallbacks: "default"`, beta `server-side-fallback-2026-07-01`) is only there; it is
  sent only for models that have it (Claude Opus 5 and 5.5, Sonnet 5.5, Fable and Mythos
  5.x), since a Haiku refuses it. Effort is `low`; no `thinking`, `temperature` or `top_p`;
  JSON through `output_config.format`. The pinned SDK sends the key as `Authorization:
  Bearer`. The model picker keeps the models that take images, structured outputs and low
  effort and are not retired.
- **`PANNIER_AI_BASE_URL` applies to Anthropic too**, optional, for a proxy. Requests dial
  through the address guard with private addresses allowed (a self-hosted server is the
  point) and cloud metadata refused, and follow no redirect.
- **Settings changes are audit events, not versions.** Section 7 names
  `ai.settings_changed`; the settings have no history of their own, unlike mail's.
- **The limits are set on the AI settings screen**, because the System page shows and
  never changes anything. The monthly sentence therefore ends "An administrator can raise
  it in the AI settings." Months and days are counted in UTC. Each person also has 20 task
  requests a minute, against runaway clicks.
- **Translate** sends the default locale's saved values (never unsaved ones from the
  form), of the localized top-level text, long text and rich text fields the person may
  read and change; a slug is left out (it follows the title). An image or a link the
  answer adds is taken off; a field whose answer cannot be read is left as it was and
  named. Replacing text a locale already has asks first.
- **Alt text** sends a copy at most 1,024 pixels on its longer side (JPEG at quality 80,
  PNG when it may be transparent; never enlarged). The library's alt text is one value per
  file, so the image field's **Alt text** opens a dialog that edits the library's alt
  text, filled in unsaved, in the locale being edited, with the record's title for
  context; in the media library there is no record, and the alt text is in the site's
  default locale. Neither control shows without AI, so a site without it is unchanged.
- **The cause** is written on updates (Translate works on saved records) and on media
  updates, with only the reported fields the save changed. History shows the tasks and the
  model; the API's cause lists the fields, without those the reader's role hides.
  Activity's "AI assisted only" filter shows once a key is saved.
- **Full access does not include `@ai`**, as decided; a full-access role may still tick it
  for any role, its own included.
- **`pannier:doctor`** warns about AI on in production with an `APP_URL` that is not HTTPS,
  or with a provider on another machine at an `http://` address.
- **Usage rows are not pruned** in phase 1; they hold no content, only who, what and how
  many tokens.

## Note, 2026-12-17: phase 2 as built

Phase 2 is built as decided ([docs/ai.md](../ai.md)). Where this record left a choice open:

- **Where the text tasks are.** Fields had no menu of their own, so each text, long text
  and rich text field gets an AI button (sparkles) in its top corner, beside the comment
  marker, shown while the field is hovered or has focus and reachable by Tab; the title
  has one beside it. Its menu has **Shorten**, **Rewrite…** and **Fix spelling**. Only
  top-level fields have it, as only they have field permissions of their own; the editor
  is told which fields (those the person may change, never private ones unless the site
  opts the collection in).
- **What is sent** is the field's value as the form holds it, unsaved edits included,
  since that is the text the person wants changed, with its language (the locale being
  edited for a localized field, the default locale otherwise). Rewrite's instruction is at
  most 200 characters and goes in its own wrapper after the content, as the person's words:
  the fixed prompt lets it set the tone, length or readers, never the facts. A value is at
  most 30,000 characters. Answers come back as JSON with a schema, `{"text": …}`, read as
  Translate reads them (one line for a text field; for rich text, from Markdown, keeping
  only the images and links the value had).
- **The compare** is a dialog: the value now, with what AI took out struck through, and the
  suggestion, with what it added underlined, side by side (stacked on a narrow screen),
  using the version compare's diff. **Accept** fills the form, unsaved and marked, with
  an undo in its toast; **Discard** changes nothing; **Ask again** asks once more.
- **Search engine fields** sends the record's title and its main text field (the one
  `SEO.Description` names, else the first rich text or long text field), as the form holds
  them and as the person may read them, at most 30,000 characters of the text, and the
  saved record's address (`_url`), when it has one. The answer is asked for at about 60
  and 155 characters, the search result's 600 and 920 pixels, and cut at a word to the
  fields' own limits. It fills only the search title and description the person may
  change, with one undo for both.
- **On saved records only**, as Translate: the `ai` cause is written on updates, and a
  new record offers the tasks once saved.
- **The tasks' names** are `shorten`, `rewrite`, `fix_spelling` and `seo`, in usage rows
  and in the cause's `tasks`. History and Activity have a sentence for each, and one that
  lists the tasks of a save that had several.
- A field that is the same in every language showed only that mark; it now shows
  "Suggested by AI" beside it, since Search engine fields may fill such fields.

## Note, 2026-12-17: review fixes

An independent review of phases 1 and 2 found three high and ten lesser problems; each is
fixed, with a test that fails without the fix. What changed in what this record decided:

- **A key is bound to where it goes.** A saved key is removed when a save changes the
  provider or the address without bringing a new key, and the settings screen says so
  before saving. A key from `PANNIER_AI_API_KEY` goes only to the provider and address the
  environment sets (the provider's own address without `PANNIER_AI_BASE_URL`): the saved
  ones do not apply while it is set, and the screen shows them as set by the environment.
  An environment holding an empty `PANNIER_AI_API_KEY` means no key; the server's own
  environment reads an empty variable as unset, as Laravel Go reads every variable.
  Changes to the environment itself are the deployment's, and are not checked against a
  saved key.
- **Limits are taken before a request is sent.** Each request reserves its usage row, as
  pending, in a transaction that locks the settings row (PostgreSQL) or takes SQLite's
  write lock, after checking the limits there; the answer fills the row in. Two requests
  at once can no longer both take the last of a day. A request is counted in the day it
  began. The monthly allowance counts the tokens of finished requests, so requests already
  running when it is reached may still finish.
- **Every task makes the save's checks.** Translate checks update on the record as stored
  (own records, the application's record rules), as the text tasks did. A field that is the
  same in every language is saved in the default locale (ADR 0029), so the text tasks and
  Search engine fields need that locale for it. No task sends or fills a field set by code
  or record actions (ADR 0050). A refused read is recorded as `ai.refused`; a record the
  person may not see is not found. `ai.refused` is coalesced per person and reason, the
  task in its data.
- **The form keeps what the person typed.** An answer fills only the fields the person left
  as they were when it was asked; the others keep their text, and a toast names them.
  Translate and Alt text have the Undo the others had, which puts back the values and marks
  from just before. A mark ends for good with an edit, and the form tells the server which
  task filled which field, so the cause names only the tasks of the fields it keeps.
- **Rich text** read back from Markdown keeps the source's link addresses exactly (a closing
  parenthesis included) and its decorative images decorative.
- Activity's AI filter includes media saves; the providers share one HTTP client with
  bounded idle connections; the address guard reads a zoned IPv6 address as the address.
- The review also met a panic of the OpenAPI document on a localized field set by code,
  which predates AI; it is fixed.

## Note, 2026-12-17: reasoning and speed

- The OpenAI-compatible provider takes an optional **reasoning** setting (`low`, `medium`,
  `high`), sent as `reasoning_effort`, empty by default so that nothing is sent: the
  parameter is not accepted everywhere (OpenAI's non-reasoning models refuse it with a 400,
  and other services differ), so the administrator chooses. Anthropic stays at effort low,
  and a save with Anthropic stores no reasoning setting.
- A **speed** setting for both providers: Standard (nothing sent) or Fast. Anthropic's Fast
  is fast mode (`speed: "fast"`, twice the price), offered for the models in one allow-list
  (`claude-opus-5-5`, `claude-fable-5-2`), since the Models API does not report fast mode
  among a model's capabilities; saving Fast with another model is a field error. The request
  keeps `fallbacks: "default"`: under the `server-side-fallback-2026-07-01` beta a fallback
  that sets no speed runs fast only where the organisation can use fast mode on the fallback
  model, and at standard speed otherwise, so a fast request does not fail for its fallback.
  A 429 on a fast request is the rate limit, as before, and is not retried at standard
  speed. The OpenAI-compatible provider's Fast is priority processing
  (`service_tier: "priority"`).
- A 400 that names the setting (OpenAI's `error.param`, or the message) gets its own plain
  sentence, on the BadRequest kind, so usage rows still say `bad_request`. The variables
  `PANNIER_AI_REASONING` and `PANNIER_AI_SPEED` lock the fields; a value that does not apply
  is not sent, and `pannier:doctor` warns. Columns `reasoning` and `speed` are added to
  `pannier_ai_settings` by a new migration.
