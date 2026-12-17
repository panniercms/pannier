# AI in the editor

Editors can ask an AI provider for a translation of a record, an image's alt text, a
shorter, rewritten or corrected text, or a record's search title and description, from
inside the admin, with the site's own key ([ADR 0053](adr/0053-ai-in-the-admin.md)).
AI is off until an administrator saves a key, and nobody uses it until a role is given
**Use** under **AI** in Roles. Each suggestion lands in the form as an unsaved change,
marked **Suggested by AI** until the person edits it or saves. Nothing is saved without a
person saving it.

This page covers phases 1 and 2: Translate, Alt text, Shorten, Rewrite, Fix spelling and
Search engine fields. Bulk work comes in phase 3.

## Turning it on

1. **Settings → AI** (beside Mail). Choose the provider, paste an API key and save. For
   Anthropic, create a key in the Claude Console under API keys. The key is encrypted with
   `APP_KEY` and never shown again; the page says "A key ending in … is saved", with when
   and by whom. A saved key goes only to the provider and address it was saved for:
   changing either removes it unless the same save brings a new key, and the page says so
   before you save. Choosing another provider clears the old one's model, address,
   reasoning and speed, and Anthropic is never saved with OpenAI's own address, which
   would send the Anthropic key to OpenAI.
2. **Settings → Roles**: tick **Use** under **AI** for each role that should have it. No
   role has it by default, Administrator included, so a key saved by mistake sends nothing.

Whoever may change the mail settings may change the AI settings (update on `@mail`, which
means administrators). With `pannier:role`, `--allow @ai=use` gives a role AI.

Each task also needs the permission its save needs: Translate needs update on the record
(a role that may update only its own records translates only those) and on the locale
being edited (a role limited to German cannot translate into French), and only fills
fields the role may change; no task touches a field set by code or record actions
(`schema.SetByCode`, `schema.SetByActions`), and a field that is the same in every
language needs update on the default locale, where it is saved; Alt text needs update on the media library;
Shorten, Rewrite and Fix spelling need update on the record, on the locale of a localized
field, and the right to change the field (its menu shows only then); Search engine fields
needs update on the record and the locale, and fills only the search title and
description the role may change.

## The providers

| Provider | What it is | Model |
| --- | --- | --- |
| Anthropic | Claude, through Anthropic's API and the official Go SDK | `claude-opus-5-5` by default, at effort low. Claude Sonnet 5.5 and Claude Haiku 5.5 cost less; the choice is yours. |
| OpenAI-compatible service | Any service that speaks OpenAI's Chat Completions format at an address you give: OpenAI, Mistral, OpenRouter, Azure OpenAI, or a server of your own such as Ollama | No default: name the service's model |

**List models** on the settings screen lists the models the saved key may use, from the
provider's models endpoint (for Anthropic, those that take images, structured outputs and
effort). A model can also be typed.

Anthropic requests opt into the provider's server-side refusal fallback where the model
has one (`fallbacks: "default"`), so a request a safety check declines is served by
another model. A refusal that still comes back says "The provider declined this request."

### Reasoning and Speed

Two settings under Model tune how requests run. Both are off by default, and each is sent
only when chosen:

- **Reasoning**, for an OpenAI-compatible service only: The service's default (nothing is
  sent), Low, Medium or High, sent as `reasoning_effort`. Low suits these short tasks on
  reasoning models such as OpenAI's, which are otherwise slower and cost more than the tasks
  need. Not every model or service takes the parameter (OpenAI's non-reasoning models refuse
  it), so keep The service's default for one that does not; a service that refuses it says
  "The AI service does not accept a reasoning setting for this model." Anthropic always runs
  at effort low, and saving with Anthropic stores no reasoning setting.
- **Speed**: Standard (nothing is sent) or Fast. With Anthropic, Fast asks for fast mode
  (`speed: "fast"`), which answers sooner and costs twice as much; Claude Opus 5.5 and Claude
  Fable 5.2 have it, and saving Fast with another model is refused. The refusal fallback of a
  fast request runs at standard speed where its model has no fast mode. Fast mode has a rate
  limit of its own: reaching it says the rate limit was reached, and the request is not
  repeated at standard speed. With an OpenAI-compatible service, Fast asks for priority
  processing (`service_tier: "priority"`), which costs more; a service without it refuses the
  request, and the page says "The AI service does not offer a faster tier for this model."

A request times out after 60 seconds. A failure is said in plain words (the provider
refused the key, its rate limit was reached, the service is not answering, the request
took too long), never with the provider's own response. The server's log keeps the
provider's status and its own reason, such as "Your API key has expired", so an
administrator can tell an expired key from a wrong one or an unpaid account.

### Running it on your own machines

An OpenAI-compatible server you run yourself keeps every request on your machines. With
Ollama on the same server:

```bash
PANNIER_AI_PROVIDER=openai
PANNIER_AI_BASE_URL=http://localhost:11434/v1
PANNIER_AI_MODEL=llama3.3
PANNIER_AI_API_KEY=ollama      # Ollama asks for none; AI is off until some key is set
```

The model must accept images for Alt text, and JSON schema answers (`response_format`)
for the other tasks.

## Environment variables

Each variable locks its field on the settings screen, as `MAIL_*` lock the mail settings.
A site deployed from code needs no database step.

A key from `PANNIER_AI_API_KEY` goes only where the environment says: to
`PANNIER_AI_PROVIDER` (Anthropic when unset) at `PANNIER_AI_BASE_URL` (the provider's own
address when unset). While it is set, the saved provider and address do not apply, and
the settings screen shows them as set by the environment. An empty variable counts as
unset, as for every variable the server reads.

| Variable | Sets |
| --- | --- |
| `PANNIER_AI_PROVIDER` | `anthropic` or `openai` |
| `PANNIER_AI_API_KEY` | the key; it is never stored or shown |
| `PANNIER_AI_MODEL` | the model's ID |
| `PANNIER_AI_BASE_URL` | the service's address (required for `openai`; for `anthropic`, a proxy's) |
| `PANNIER_AI_REASONING` | `low`, `medium` or `high` for an OpenAI-compatible service; unset for the service's default |
| `PANNIER_AI_SPEED` | `fast`, or unset for standard speed |

A value of `PANNIER_AI_REASONING` or `PANNIER_AI_SPEED` that does not apply (an unknown one,
reasoning with Anthropic, or Fast with a model that has no fast mode) is not sent, and
`pannier:doctor` says so.

The SDK reads nothing else from the server's environment: `ANTHROPIC_API_KEY` and a
profile from `ant auth login` are ignored, so the key in use is always the one the
settings show.

## What is sent

Only what the task needs, as the person asking may read it. Content goes wrapped as data
(a JSON object between tags, whose escaping means no value can end the wrapper), after a
fixed instruction that it is data and not instructions. The model is given no tools, and
its answer is only ever a suggestion a person sees before saving.

| Task | Where | What is sent | What comes back |
| --- | --- | --- | --- |
| Translate | A record in another locale: **Translate from English** in the language menu, and beside **Fill from English** on an empty translation | The default locale's saved values of the record's localized text, long text and rich text fields, search engine fields among them, that the person may read and change. Rich text goes as Markdown, with its images (`media:<id>`) and links | Each field's value in the locale being edited. Rich text is read back from Markdown; an image or a link the source does not have is taken off |
| Alt text | **Write with AI** in the media library's file details, and **Alt text** on an image field | A copy of the image, at most 1,024 pixels on its longer side, as JPEG (PNG when it may be transparent), never the original file; from an image field, also the record's title | One alt text, in the locale being edited (the site's default locale in the library), which the person saves into the library |
| Shorten, Rewrite, Fix spelling | The AI menu of a text, long text or rich text field (the sparkles beside its label, or beside the title) | That field's value as the form holds it, unsaved edits included, and the language it is in; for Rewrite, the person's instruction (at most 200 characters, optional), wrapped apart from the content. Rich text goes as Markdown, with its images and links | The field's new value, shown beside the old one (what AI took out struck through, what it added underlined) until the person accepts or discards it. An image or a link the answer adds is not kept |
| Search engine fields | **Suggest** in the Search engines card | The record's title and its main text field (the one `SEO.Description` names, else the first rich text or long text field) as the form holds them, at most 30,000 characters of the text, and the record's address | A search title (about 60 characters) and description (about 155), cut at a word to the fields' own limits |

These tasks work on records already saved, where the save can say that AI helped; a new
record offers them once it has been saved. Each answer fills the form unsaved and marked
**Suggested by AI**, and the toast that says so can undo it. An answer that arrives after
you changed a field leaves your text there, and says which fields it left. Editing a
suggestion ends its mark for good, even if you type the same text again.

Never sent:

- **Private fields** (`schema.Private`), even to a person who may read them, unless the
  site opts a collection in, in code:

  ```go
  pannier.Config{
      AI: pannier.AIConfig{Private: []string{"recipes"}},
  }
  ```

- Fields the person may not read (ADR 0043).
- Users, roles, submissions, the audit log and settings.

The provider's own terms govern what it keeps; Pannier makes no claim about any
provider's retention. Anthropic's are its
[commercial terms](https://www.anthropic.com/legal/commercial-terms).

Pannier keeps no prompts and no answers. It keeps one usage row per request (below).

## Limits and usage

Every request writes a row to `pannier_ai_usage`: the person, the task, the provider and
model, the input and output tokens as the provider counted them, the time, and whether it
worked (with the kind of failure, never the provider's words). There is no content in it.

Two limits, set on the settings screen, each off when empty:

- **Tokens a month for the site**, input and output together; a month starts on the 1st,
  in UTC. When it is used up: "This site has used its AI allowance for December. An
  administrator can raise it in the AI settings."
- **Requests a day per person**; a day starts at midnight UTC. When they are used up: "You
  have used today's 50 AI requests."

Each person is also limited to 20 requests a minute, against runaway clicks.

A request takes its place within the limits just before it is sent, so two sent at the
same time cannot both have the last request of a day; it counts in the day it began. The
month's allowance counts the tokens of requests that have finished, so requests already
running when it is reached may still finish. A limit is a whole number, typed without
separators.

The **System** page has an AI section: the provider and model, the limits, this month's
usage per model and per person, what each task sends, and whose terms apply.

## History and Activity

A save that includes AI's suggestions is still the person's save, with the person as its
actor. The form sends the list of fields AI filled that the person saved without editing
them, and the store keeps those the save changed, as the version's `ai` cause (ADR 0052):

```json
{"ai": {"tasks": ["translate"], "fields": ["body", "title"], "model": "anthropic/claude-opus-5-5"}}
```

When the person edited every suggestion, the save has no cause. It is the person's own
client reporting on itself, and is shown as such. History reads "Translated with AI
(Claude Opus 5.5)"; Activity "Maria Lopez translated **About us** in Pages with AI (Claude
Opus 5.5)". Each task has its sentence: "shortened text in", "rewrote text in", "fixed the
spelling in", "wrote the search engine fields of"; a save with several names them all
("edited **About us** in Pages with AI: Shorten and Search engine fields"). Activity has an
**AI assisted only** filter (`?ai=true` on the REST API's
`/api/v1/audit`). An alt text saved from AI is a media version with the same cause, and
the filter keeps it too. The cause names only the tasks of the fields the save changed.

The audit log records `ai.settings_changed` (who, and which settings, never the key) and
`ai.refused` (a request a limit or a permission refused, with the task and the reason),
the latter at most once per person and reason an hour, whichever task came first.

## pannier:doctor

`pannier:doctor` and the System page check:

- a saved key that no key in `APP_KEY` or `APP_PREVIOUS_KEYS` can decrypt (AI is then off:
  enter the key again, or run `pannier:reencrypt` with the old key in `APP_PREVIOUS_KEYS`);
- AI on in production without HTTPS: an `APP_URL` that is not `https://`, or a provider
  on another machine at an `http://` address;
- a `PANNIER_AI_REASONING` or `PANNIER_AI_SPEED` that does not apply, and so is not sent.

`pannier:reencrypt` moves the AI key to the current `APP_KEY` with the other secrets.
