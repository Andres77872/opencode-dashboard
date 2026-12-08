# Provider-selectable analytics assistant

The analytics assistant is an optional, web-only report agent. It answers
questions about normalized usage from every source registered with the
dashboard, including OpenCode, Claude Code, Codex, Kimi Code, Qwen Code, and
sources added later.

It is intentionally not a coding agent. It cannot edit files, run commands,
query arbitrary SQL, call arbitrary URLs, read source configuration, or inspect
raw conversation transcripts.

## Availability and configuration

The assistant uses OpenAI-compatible HTTP APIs directly. No provider SDK is
linked into the dashboard. One provider/model selection is persisted globally;
it applies to the next turn in every tab and existing conversation, while an
in-flight turn keeps the client/model snapshot it started with. Providers never
fail over automatically.

Built-in MiniMax can be configured before starting the web dashboard:

```bash
export OPENCODE_DASHBOARD_MINIMAX_API_KEY='...'
opencode-dashboard web
```

As with quota reporting, the MiniMax coding-plan credential in OpenCode's local
auth store is used as a fallback when the environment variable is absent. The
credential remains in the Go backend and is never returned to the browser.

Built-in Kimi first uses `OPENCODE_DASHBOARD_KIMI_API_KEY` and
`OPENCODE_DASHBOARD_KIMI_BASE_URL`, then reuses the existing Kimi Code OAuth
login and refresh flow. Built-ins are read-only in the UI and their credentials
are never copied into dashboard settings.

The MiniMax international API base is `https://api.minimax.io/v1`. A server-side base
URL override, `OPENCODE_DASHBOARD_MINIMAX_BASE_URL`, is available for the
official China region and integration tests; it is never accepted from a
browser request.

The Config page can add user-managed OpenAI Chat Completions-compatible
providers. Creation and URL/key changes trigger bounded `GET /models`
discovery. Failed discovery retains the last successful catalog; without one,
an exact manual model ID and required context limit may be registered as
unverified. Custom keys are optional and stored as plaintext in
`dashboard-settings.sqlite`; the dashboard data directory is `0700`, the DB is
`0600`, keys are never serialized/logged, and key rotation/deletion attempts a
WAL truncate checkpoint. HTTPS is required except for explicitly acknowledged
loopback/private-LAN HTTP IP endpoints. URL credentials, queries, fragments,
redirects, and cookie jars are rejected.

One complete agent run — including every delegated specialist — is bounded to
90 seconds by default. Set `OPENCODE_DASHBOARD_ASSISTANT_TIMEOUT` to a Go
duration from `10s` through `5m`; the older
`OPENCODE_DASHBOARD_MINIMAX_TIMEOUT` is a deprecated fallback.

Authenticated discovery is required before Kimi or MiniMax models are offered;
MiniMax accepts only the exact, case-sensitive `MiniMax-M3` ID. The launcher is
always rendered, in the top bar. Without a valid selection it says **Set up
assistant** and links to Config. Readiness is revision-keyed and invalidated by configuration
changes; chat requests echo `selection_revision`, so stale tabs are rejected
before provider work and refresh status rather than silently changing models.

## Data that leaves the machine

Using the assistant changes the dashboard's otherwise local-only privacy model.
Each chat request can send the following to the selected provider destination:

- the messages typed into the assistant and its prior replies in that browser
  conversation;
- a short system policy defining the report-only role;
- tool schemas;
- the allowlist-validated dashboard route, selected source, structured preset or
  custom range, and browser timezone used as navigation context;
- the task text the lead agent writes when it delegates an investigation;
- the model, provider, tool, and pricing-snapshot names those metrics belong to,
  and each project's own name without its directories; and
- only the aggregate usage metrics requested by the model, such as distinct
  request/message counts, tokens, UTC day/hour bucket labels, model totals, tool totals,
  request-coverage metadata, cost provenance, normalized source scan counts,
  and sanitized cache-health flags.

The assistant tools do **not** send raw prompts, assistant text, reasoning,
patches, coding-tool inputs or outputs, configuration contents, secrets,
filesystem paths, session titles, raw diagnostics/errors, raw event or
per-session activity timestamps, raw request/session identifiers, or
message/session detail. Aggregate UTC bucket labels are the deliberate exception
needed to report trends.

### Naming policy

A report that ranks `model-7f3a9b…` answers nothing, so identifiers that are
published product names travel exactly as recorded: model IDs, provider IDs,
coding-assistant tool names, and pricing snapshot IDs. There is deliberately no
fixed allowlist of known models — catalogs change weekly, and an unrecognized
new release would otherwise be reported as an unreadable pseudonym.

What is checked instead is *shape*. A value is reported verbatim only when it
looks like an identifier: at most 96 characters of letters, digits, and
`. _ : @ + - /`, with at most two slashes. Anything shaped like local state —
an absolute path, a home directory, a relative path, a URL, or a value
containing whitespace or control characters — is replaced with a 96-bit
process-scoped HMAC pseudonym instead.

Projects are reported by their leaf name only: `/home/you/work/alpha` is sent as
`alpha`, alongside a stable `project_ref` for correlation. A name that does not
survive that reduction is omitted entirely, leaving only the reference. Session
identities stay opaque in every case, because a session's title is the user's
own prompt text. Registered source IDs must use the server's restricted ID
syntax so future adapters remain selectable without exposing source labels.

## Agents

One question is answered by a lead analyst that may delegate bounded
investigations to specialists:

| Agent | Role | Tools |
|-------|------|-------|
| `analyst` (lead) | Answers the user and coordinates specialists | every analytics tool plus `delegate_to_specialist` |
| `trend_analyst` | How usage changed over time | `list_sources`, `get_overview`, `get_daily_usage`, `get_usage_trend_by_dimension` |
| `cost_auditor` | Spend, token efficiency, cost provenance | `list_sources`, `get_overview`, `get_model_usage`, `get_session_usage`, `get_cross_source_overview` |
| `tooling_analyst` | Tool adoption and failure patterns | `list_sources`, `get_tool_usage`, `get_usage_trend_by_dimension`, `get_overview` |
| `workload_analyst` | Project and session concentration | `list_sources`, `get_project_usage`, `get_session_usage`, `get_usage_trend_by_dimension`, `get_overview` |
| `integrity_auditor` | Source ingestion, accounting evidence, and cache freshness | `list_sources`, `get_source_integrity`, `get_overview` |

Specialist runs are deliberately isolated:

- a specialist receives only the task the lead wrote — never the conversation,
  the user's wording, or another specialist's work;
- a specialist cannot delegate, and its tool allowlist is enforced by the
  runner, not only by its prompt;
- each specialist has its own round and tool-call budget inside the shared
  per-question budget; and
- its finding returns to the lead as ordinary tool evidence, so the lead must
  reconcile it against the numbers it already holds.

At most three specialists may run for one question. Independent specialists run
concurrently, and their progress is streamed under the delegation that started
them.

## Backend agent loop

The browser makes one request to the local dashboard. All reasoning/tool rounds
run in the Go backend:

```text
web chat
   |
   | POST /api/v1/assistant/chat/stream (flushed NDJSON)
   v
lead agent loop ---- POST /v1/chat/completions -------------> selected model
   ^          |                                   |
   |          | delegate_to_specialist            | tool_calls
   |          v                                   v
   |   specialist loop (own budget) ----> allowlisted analytics tools
   |                                              |
   +----------------------------------------------+---- source.Registry
```

For every model round the backend:

1. Sends the agent's system policy, its bounded history, and only the tool
   schemas that agent may call. Allowlist-validated navigation hints are
   attached to the current user turn as explicitly untrusted data; they never
   enter the system message.
2. If the model returns tool calls, appends its replayable assistant message to
   server-side request history. The MiniMax profile preserves its private
   interleaved-reasoning fields; generic and Kimi profiles use the minimal
   OpenAI Chat Completions shape.
3. Strictly validates and normalizes every function name and JSON argument
   against the advertised schema, the agent's allowlist, and the shared budget
   before a source is queried. Executable calls are streamed/persisted with
   canonical arguments; rejected calls carry `{}` and a public error. Rejected
   proposals consume the tool budget, and one provider round may propose at
   most four calls.
4. Executes the round's read-only analytics tools concurrently through
   `source.Registry`, and starts any delegated specialist run.
5. Appends bounded JSON tool results, in the order the model asked for them, and
   asks M3 to continue.
6. Streams privacy-safe answer deltas, round boundaries, tool lifecycle, and
   specialist lifecycle to the web client as they happen. Provider reasoning has
   no browser event shape and is never returned or logged.
7. Finishes with the canonical assistant prose and backend HMAC signature, so
   a later stateless request cannot forge prior assistant-role content. The UI
   commits that signed message to history only after the terminal event.

### Recovering instead of failing

A model mistake the model can correct is returned to it as a failed tool
result rather than ending the run: an unsupported period, a wrong field/type,
an unavailable tool name, a repeated identical call, an invalid delegation, a
result too large for the remaining budget, and an exhausted budget all produce
`ok:false` envelopes with a code and actionable correction. The policy permits
one corrected `invalid_arguments` call and forbids treating failure as zero.
Provider-supplied names outside the allowlist are never echoed to the browser
or chat log.

When the round budget or the evidence budget is spent, the last round is sent
with **no tools at all** plus a notice telling the model to answer from the
evidence it already has and disclose what it could not verify. A bounded report
with stated limits is better than a loop-limit error.

Transient provider failures (HTTP 429, 5xx, and transport faults) are retried
once with jittered backoff, and anything already streamed for that round is
withdrawn from the browser first so a retry cannot show two interleaved
attempts. Authentication and model-availability failures are never retried.

The loop has hard limits for rounds per agent, total tool calls, delegations,
repeated identical calls, tool-result bytes, concurrent chats, request size, and
elapsed time. Browser cancellation propagates through the model call, the
specialist runs, and the source queries.

Before every provider call, the runner estimates the complete serialized input
conservatively, reserves dynamically clamped output capacity, removes only
complete oldest browser turns, and clamps the retained evidence budget to the
selected model's configured context limit. System policy, tool schemas, the
latest question, and current-turn evidence are never partially trimmed. A model
that cannot fit those required inputs is rejected before network I/O.

## Usage accounting

Every provider round is counted, and provider token counters are recorded when
it reports them: input, output, cached input, reasoning, and total tokens. A
turn's usage covers the lead agent and every specialist it started; a session's
usage is the sum of its turns. Counters are local telemetry about this
dashboard's own assistant — they never contain prompt or completion text.

A zero counter means the provider reported nothing, never that the work was
free: the UI shows "N model requests" instead of inventing a token total, in the
same spirit as the dashboard's treatment of usage-unavailable source requests.

## Available tools

| Tool | Intended use | Important behavior |
|------|--------------|--------------------|
| `list_sources` | Discover sources before selecting one | Dynamic registry metadata only; no source paths |
| `get_overview` | Totals for one explicit source and range | Sessions, outbound requests, transcript messages, days, tokens, source cost/provenance, and Kimi coverage when available |
| `get_source_integrity` | Audit one or all registered sources | Aggregate availability, source-wide ingestion, period accounting/cost evidence, and sanitized cache-window findings; no local identifiers or raw errors |
| `get_cross_source_overview` | Compare all available sources | Additive request/message/token totals are combined; dollar costs remain per source; omitted source dimensions are explicit |
| `get_daily_usage` | Find trends and spikes | Distinct request/message counts in at most 1,000 daily/hourly buckets; defaults to the latest 120 and marks truncation |
| `get_usage_trend_by_dimension` | Attribute associated activity to a model, tool, or project | Bounded request/token series; tool rows are not invocation or outcome counts |
| `get_model_usage` | Compare models for one source | Bounded rows with outbound requests, tokens, sessions, and cost provenance; legacy `messages` remains additive compatibility data |
| `get_tool_usage` | Analyze tool adoption and failures | Bounded invocation/success/failure/session counts; call explicit comparison windows for reliability changes |
| `get_project_usage` | Analyze project concentration | Ranked projects with a stable reference and the project's leaf name; local IDs and paths omitted |
| `get_session_usage` | Rank coding sessions | Opaque references, relative rank, aggregate metrics, and owning project; no exact activity timestamps |
| `delegate_to_specialist` | Hand off a focused investigation | Lead agent only; bounded specialist run returning a written finding |

Tools accept only the exact presets `1h`, `6h`, `12h`, `24h`, `72h`, `1d`,
`7d`, `14d`, `30d`, `1y`, and `all`; omission defaults to `7d`. Custom ranges
must omit `period` and send inclusive `from` plus optional inclusive `to` as
separate `YYYY-MM-DD` fields. Omitted `to` means through now. Hour presets are
rolling UTC windows; day presets are UTC calendar-aligned, so `1d` (today UTC)
differs from rolling `24h`. Browser timezone never changes query bounds.
Every range-bearing tool advertises three mutually exclusive schema modes:
PRESET (`period` only), CUSTOM (`from` and optional `to`, with no `period`), and
DEFAULT (all three keys omitted). The runtime applies the default only after
validation, so the model-facing `period` property deliberately has no default
annotation. A mixed call is rejected with instructions for preserving either
the PRESET or CUSTOM intent.

For a single-range question, an explicit range in the latest user question
overrides the navigation range; otherwise the assistant copies the navigation
mode exactly. It never merges the two sources of time intent. If the user asks
to compare a stated range with the current view, the assistant uses both as
separate valid tool calls, one range mode per call.
For one compatibility release, the browser request decoder normalizes the old
`YYYY-MM-DD to YYYY-MM-DD|now` navigation label into structured fields; that
display label is never valid analytics-tool input.

A source must be explicit for single-source tools. Time-series tools reject
`all`, hourly `1y`, and any custom/granularity combination above 1,000 buckets
before source execution. All-time totals and rankings remain available through
non-bucketed tools. Time-series and ranking outputs expose `truncated` or
dimension-specific `*_truncated` flags; dimension-trend limits retain complete
time buckets. A bounded specialist finding is marked `[finding truncated]`.
The assistant must request a sufficient explicit limit when complete coverage
is required or disclose the partial result. The backend also appends a
deterministic truncation notice when retained evidence is incomplete.

## Request and usage completeness

The assistant treats `requests` and `messages` as different contracts:

- `requests` counts outbound assistant/API attempts and excludes user prompts;
  it is authoritative for questions about API calls, retries, resends,
  compaction calls, failed attempts, or request volume;
- `messages` is retained for transcript/history semantics and can include user
  prompts; and
- model aggregates expose `requests` as the authoritative count and also
  retain a backward-compatible `messages` field for the same native
  assistant/API rows. The system policy tells the assistant to describe those
  rows as requests, not transcript messages.

Kimi aggregates can include `request_accounting`: `usage_recorded`,
`usage_recovered`, `usage_unavailable`, its fixed
`cancelled`/`interrupted`/`failed`/`unknown` reason partition, and
`trace_coverage`. Coverage values mean:

- `complete` — durable request traces cover the attempts in the selected data;
- `mixed` — observed request traces and requests inferred from legacy usage
  evidence are both present;
- `successful_only` — older usage-only logs reveal successful requests but
  cannot reveal failed attempts that were never persisted; and
- `unknown` — the available evidence cannot establish trace completeness.

The assistant must report usage-unavailable requests when material. Their
request count is known, but their tokens and cost are unknown, never zero.
The reason partition classifies persisted evidence only: cancelled requests
have a durable cancellation, failed requests were superseded by a same-step
retry, interrupted requests were still open when the persisted log ended, and
unknown requests have no stronger evidence. These categories may still be
billable. Complete trace coverage only means attempts were traced; it does not
mean usage or cost evidence is complete.
Kimi Code versions before 0.23.1 can lack durable `llm.request` traces, so one
successful request is inferred per standalone usage record without inventing
missing failures. `step.end.usage` can recover token evidence when the canonical
`usage.record` is absent; that provenance remains explicit.

Kimi does not report a separate reasoning-token counter. Its generated-token
value remains in `tokens.output`, and neither the dashboard nor the assistant
creates a synthetic reasoning estimate.

## Cost semantics

Cross-source cost must never be presented as one spend total:

- OpenCode records reported spend.
- Codex is an estimated API-equivalent value, not subscription spend.
- Claude Code can mix reported and snapshot-computed values.
- Kimi Code is estimated from the dashboard's pinned official Kimi API pricing
  snapshot for requests with usage evidence; it is not membership or coding-plan
  spend.
- Qwen Code is estimated from the pinned Alibaba Cloud API list-price snapshot;
  it is not coding-plan or Token Plan spend.

The agents receive and must retain each source's `cost_status` and
`cost_provenance`, and must name the model, provider, tool, or project a figure
belongs to rather than describing it in the abstract. Cross-source rankings use cost-neutral signals such as tokens
or invocation counts. Reports state the requested period, included/unavailable
sources, and material data limitations. When a run uses cross-source cost
context — including through a specialist — the backend appends a deterministic
source-scope notice even if model prose omits it.

Kimi subscription quota is a separate live signal. The dashboard obtains it
from the same managed `/usages` surface used by Kimi Code's official `/usage`
command and follows the official OAuth refresh/lock flow; it is not inferred
from estimated transcript cost. A transient failure can leave a stale
last-good quota visible, clearly marked stale.

## Visual artifacts

A ranking of eight models reads better as eight bars than as eight sentences, so
the lead analyst may answer with figures. Two fenced block types are rendered as
figures; every other fence stays a code block.

### Charts

A ` ```chart ` fence (` ```plot ` is an alias) holds one JSON object. A type may
be given as a fence argument (` ```chart bar `) or in the object, where an
explicit `type` wins:

```chart
{"type":"bar","title":"Tokens by model","unit":"tokens","source":"kimi-code",
 "period":"7d","data":[{"label":"kimi-k2-turbo","value":1240000}]}
```

| Form | Job |
|------|-----|
| `bar` | Ranking. The default for models, tools, projects, and sessions, because horizontal bars keep long identifiers readable in a 420px panel |
| `column`, `stacked-column` | Values, or their composition, across ordered buckets |
| `line`, `area` | Change over time |
| `donut` | Share of one total, at most eight slices |
| `heatmap` | Rows against buckets |

Units are `tokens`, `usd`, `count`, `percent`, `ms`, and `seconds`, and they
drive every formatted value. Several measures share an axis through `labels`
plus `series`; each series carries exactly one value per label, bounded at eight
series and 200 points. `source`, `period`, and `note` render as the figure's
provenance line and footnote.

Two rules are structural rather than stylistic:

- **`null` is unknown, never zero.** Missing evidence stays a gap in the marks,
  reads as "unknown" in the tooltip and the table view, and adds a footnote. It
  is the same refusal to invent zeros that governs usage-unavailable requests.
- **A spec cannot choose colors.** One series is drawn in a single hue because
  magnitude is a sequential job; several series take the categorical token order.
  Any `color` key is ignored, so no model output can produce an inaccessible
  chart.

Every chart has a data-table view behind one toggle, a legend whenever two or
more series share it, and a copy control that yields the original fence text.

### Diagrams

A ` ```mermaid ` fence (` ```diagram ` is an alias) covers a deliberate subset:
`flowchart`/`graph` in TD, TB, BT, LR, and RL; `sequenceDiagram` with
participants, `->>`/`-->>` messages, and notes; and `pie`, which is rendered
through the donut so it gets the same tooltips and table view. Node ids are
letters, digits, and underscores. `style`, `classDef`, `click`, and `subgraph`
are ignored and reported as a warning under the figure; `%%{init}%%` directives
are dropped entirely.

### Why the dashboard draws them itself

Neither a charting library nor `mermaid` is linked into the bundle. Mermaid
renders by producing an HTML/SVG string that the host must inject with
`dangerouslySetInnerHTML`, and its per-diagram `%%{init}%%` directive can
re-enable `htmlLabels` and lower the security level from inside the diagram
text — a poor fit for text a model wrote from untrusted tool results, and a
contradiction of the panel's rule that assistant output only ever becomes real
DOM nodes. It is also megabytes for a dashboard that self-hosts everything so it
works offline.

So parsing, validation, and layout are local pure modules
(`web/src/lib/chart-spec.ts`, `web/src/lib/mermaid.ts`) that a React component
projects onto `<rect>`, `<path>`, and `<text>`. Text can never become markup,
and both modules are unit-tested under `node --test` without a DOM.

Parsing is liberal and validation is strict. The shapes a model actually writes
— row objects, tuples, point lists, `"1,234"`, a trailing comma — are accepted
and normalized, and then anything that survives is a fully checked spec. A block
that fails validation is never discarded: the panel shows the diagnostic, the
correction, and the original source, because the numbers the model computed are
the valuable part. A fence whose closing marker has not streamed yet shows a
placeholder rather than a parse error flashing on every delta.

### What the prompt requires

The lead analyst is the only agent allowed to emit a figure; a specialist writes
prose evidence, and the lead composes the report. Its policy requires that every
charted number come from a tool result in that turn, caps an answer at two
figures, forbids charting fewer than three comparable points, keeps a cost chart
inside one source, and requires that truncation, unavailable sources, and
unknown values also appear in prose. A figure never carries a disclosure alone.

## Saved conversations

Completed turns are persisted to a dedicated SQLite database
(`$XDG_DATA_HOME/opencode-dashboard/assistant-chat.sqlite`), separate from the
rebuildable usage cache. Each turn stores the prompt and the signed answer plus
everything that produced it: every analytics tool call with normalized accepted
arguments (or `{}` when rejected) and its result envelope, every specialist run with its task, finding,
status, rounds and usage, the turn's provider token accounting and duration, the
dashboard view the question was asked from, and any deterministic notice the
backend appended.

Restoring a conversation therefore reproduces exactly what was shown live,
including the specialist cards, the nested tool calls a specialist made, the
per-turn cost line, and any charts or diagrams the answer contained — a figure
is Markdown inside the signed answer, so it replays without being stored
separately. Persisting the assistant-history signing key alongside the
conversations keeps restored answers replayable as signed history after a
restart.

A conversation's title starts as its first question and can be renamed; the
title is the only editable field, because everything else in a session is the
record of what was asked and answered. Titles are whitespace-normalized and
capped at 80 characters by the store, and the response carries the stored form.
One conversation or all of them can be deleted.

The panel remembers which conversation was open (its ID only, in the browser's
local storage) and restores it after a reload; an ID the store no longer has is
forgotten. A turn that fails or is stopped is never saved. It stays in the open
transcript with its reason and a retry, and it is left out of the history sent
with the next question.

Assistant history is **not migrated**. The store is a local convenience rather
than a system of record, so a database written by a different schema version is
rebuilt empty and the reset is logged at startup. A database that is not an
assistant chat store is never modified.

## HTTP surface and security

The web server exposes:

- `GET /api/v1/assistant/status` — active provider/model/context, selection
  revision, verification state, safe destination label, destination-bound
  consent token, capabilities, specialist roster, and persistence state.
- `GET`/`POST /api/v1/assistant/providers` and
  `PATCH`/`DELETE /api/v1/assistant/providers/{id}` — safe provider management;
  responses expose `api_key_configured`, never the key. A `PATCH` that moves
  `base_url` to another scheme, host, or port must also send `api_key` or
  `clear_api_key`; otherwise it is rejected with `400` and the stored key never
  reaches the new host.
- `POST /api/v1/assistant/providers/{id}/models/refresh` — explicit bounded
  discovery without erasing a last-good catalog.
- `PUT /api/v1/assistant/providers/{id}/models` — exact manual model/context
  metadata for a custom provider.
- `PUT /api/v1/assistant/selection` — update the singleton global selection and
  its revision.
- `POST /api/v1/assistant/chat` — a bounded, stateless user/assistant history and
  optional UI context hints. It must echo the currently accepted consent
  version/token and selection revision, and prior assistant turns must carry
  valid backend signatures.
  Analytics tools remain authoritative.
- `POST /api/v1/assistant/chat/stream` — the same signed agent loop as a flushed
  `application/x-ndjson` response. Events are `start`, `round_start`,
  `content_delta`, `content_reset`, `tool_start`, `tool_finish`,
  `subagent_start`, `subagent_finish`, and terminal `complete` or `error`. Tool
  events expose a stream-local call ID, the allowlisted name, the validated
  arguments, the safe result envelope, the agent that ran it, and the delegation
  it belongs to. The terminal `complete` event carries the signed message, the
  turn's usage and timing, the canonical tool and specialist records, and the
  session the turn was appended to. The terminal `error` event, like a JSON error
  returned before the stream starts, carries a safe `message` and a `reason`:
  the failure class the server logs (`authentication`, `rate_limited`,
  `model_unavailable`, …). The panel uses it to offer the fix: when the
  provider rejects the saved API key, the failed turn says so and links to the
  provider settings instead of only offering a retry.
- `GET /api/v1/assistant/sessions`, `GET /api/v1/assistant/sessions/{id}`, and
  `DELETE /api/v1/assistant/sessions/{id}` — list, restore, and delete saved
  conversations. Deleting a session removes its turns, messages, tool calls, and
  specialist runs.
- `PATCH /api/v1/assistant/sessions/{id}` — rename a saved conversation. The
  body is exactly `{"title": "…"}`; unknown fields, an empty title, and a
  non-JSON content type are rejected, and the response is the stored
  `{id, title}`.
- `DELETE /api/v1/assistant/sessions` — delete every saved conversation and
  return `{"deleted": n}`.

All assistant responses use `Cache-Control: no-store`. Assistant requests
accept the exact dashboard origin (including LAN addresses when `web --host`
is used), plus the checked-in loopback Vite development origin
on port 7451; unrelated loopback origins and cross-site Fetch Metadata are
rejected.
Chat accepts JSON only and never accepts a provider URL, API key, tool
definition, agent definition, or executable operation from the client. The
server continues to bind to loopback by default. LAN mode has no authentication;
devices that can reach the server can also use the assistant and its settings.
