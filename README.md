# opencode-dashboard

> Local analytics for your AI coding-assistant usage — one binary, web or terminal, works offline by default.

See your usage across **OpenCode**, **Claude Code**, **Codex**, **Kimi Code**, **Qwen Code**, and **Antigravity** — sessions, outbound requests, costs, tokens, models, tools, projects, and transcript messages — through a web dashboard or a terminal UI. Source files are never modified, and normal dashboard views remain local. The optional web assistant is the explicit exception: when used, it sends the chat and requested aggregate metrics to the provider destination selected on the Config page.

## Overview

**opencode-dashboard** reads each tool's local usage data read-only, stores dashboard-owned aggregate metadata in a local SQLite cache, and renders it two ways:

- **Web dashboard** — browser SPA served at `http://127.0.0.1:7450`
- **TUI dashboard** — a lean monitoring view for the terminal, built with Bubble Tea

It supports six data sources, all read **read-only** and **local-only**:

| Source | ID | Storage | Default location |
|--------|----|---------|------------------|
| OpenCode | `opencode` | SQLite database | channel DBs under `~/.local/share/opencode/` |
| Claude Code | `claude_code` | JSONL transcripts | `~/.claude` |
| Codex | `codex` | JSONL transcripts | `~/.codex` |
| Kimi Code | `kimi_code` | Session state + agent wire JSONL | `~/.kimi-code` |
| Qwen Code | `qwen_code` | Chat transcripts + token-usage JSONL | `~/.qwen` |
| Antigravity | `antigravity` | SQLite metadata + JSONL transcripts | `~/.gemini/antigravity` |

Most views are scoped to one selected source. The **Overview** is the exception: it merges every enabled, available source into combined totals plus a per-source breakdown. You can switch the active source and time range live in both interfaces. No OpenCode (or other) server needs to be running, and at least one source's local data is all that's required. The dashboard creates `~/.local/share/opencode-dashboard/usage-cache.sqlite` by default. A background job builds an empty cache at startup. During the build, the web dashboard reads raw data and the TUI shows usage as each source finishes indexing. Once a source is cached, hours older than the finality cutoff (six hours behind now, truncated to the hour) are served from the cache, and the window after the cutoff is always read live from raw content and merged into the result — so recent activity is never missing, whether or not the source changed. Consolidation catches up on its own: a background sync runs every 30 minutes, and a read also starts one when the last successful sync is older than seven hours. The web UI additionally offers an explicit incremental resync and a clear-and-rebuild action.

## Data sources

Each source is detected automatically and exposed with its own capabilities, diagnostics, cost policy, and privacy posture. A source that is missing or unreadable is reported as *unavailable* rather than failing the whole dashboard.

| Source | Kind | Resolution order | Cost provenance |
|--------|------|------------------|-----------------|
| OpenCode | `sqlite` | `--db` → `--channel` → `OPENCODE_DASHBOARD_DB` → auto-detect (stable → latest → beta) | `reported` — real spend recorded by OpenCode |
| Claude Code | `jsonl` | `--claude-home` → `CLAUDE_CONFIG_DIR` → `~/.claude` | `mixed` — reported when present, else computed from a bundled pricing snapshot, else missing |
| Codex | `jsonl` | `--codex-home` → `OPENCODE_DASHBOARD_CODEX_HOME` → `~/.codex` | `estimated_api_equivalent` — estimated USD from official API per-token rates, **not** actual billed spend |
| Kimi Code | `jsonl` | `--kimi-home` → `KIMI_CODE_HOME` → `~/.kimi-code` | `estimated_api_equivalent` — estimated from official Kimi API prices, **not** actual membership or coding-plan spend |
| Qwen Code | `jsonl` | `--qwen-home` → `QWEN_CODE_HOME` → `~/.qwen` | `estimated_api_equivalent` — estimated from Alibaba Cloud Model Studio list prices, **not** actual coding-plan or Token Plan spend; unpriced models stay `missing` |
| Antigravity | `sqlite` | `--antigravity-home` → `OPENCODE_DASHBOARD_ANTIGRAVITY_HOME` → `~/.gemini/antigravity` | `estimated_api_equivalent` — dated Gemini standard token prices; unknown internal models stay `missing` |
| Pi | `jsonl` | `--pi-home` → `OPENCODE_DASHBOARD_PI_HOME` → `PI_CODING_AGENT_DIR` → `~/.pi/agent` (session dir: `--pi-session-dir` → `PI_CODING_AGENT_SESSION_DIR` → absolute/`~/` `settings.json#sessionDir` → `<piHome>/sessions`) | `mixed` — provider-reported (`reported`), Pi-computed (`computed`), or API-equivalent for subscription providers (`estimated_api_equivalent`), with bundled fallback and pricing aliases; 100% local log-based with zero auth/network access |

### Source activation

The web **Config → Data sources** card controls which sources participate. All seven known sources are listed, including unavailable ones. An absent preference means enabled; saved switches apply to the web dashboard and to TUI startup/refresh and survive usage-cache rebuilds in `dashboard-settings.sqlite`.

Disabling removes a source from selection, combined totals, assistant analytics tools, and sync scheduling. Its associated Codex, Claude Code, or Kimi Code quota collector also stops. Claude quota remains available through an enabled OpenCode source with Claude Agent rate-limit observations, even when Claude Code analytics is disabled. Cached history remains on disk, while MiniMax quota (shown only when a MiniMax key is configured) and assistant provider connections remain independent. Re-enabling rechecks availability and schedules incremental catch-up. All sources may be off; Config remains accessible. An explicit disabled `--source` fails with a clear error; implicit startup selects an enabled, available source.

`GET /api/v1/sources` includes `enabled` on every entry and a persistent `sources_revision`. `PUT /api/v1/sources/<id>` accepts `{"enabled":false}` or `{"enabled":true}` and returns the updated source list. Explicit queries against disabled sources return HTTP 409. Source-dependent API responses are not stored in the browser HTTP cache.

### Antigravity accounting

Antigravity reads `conversation_summaries.db` and `conversations/*.db` under its home. Private temporary SQLite snapshots include the WAL and are removed after reading, so no SQLite auxiliary files are written beside the original databases. Aggregate accounting reads bounded protobuf metadata; transcript text, reasoning, and tool payloads load only for detail views and never enter the usage cache. Full transcripts take precedence over regular transcripts; chunked logs are concatenated before parsing.

Child agents fold into their parent session with labeled messages. Originating trajectory/step identities suppress copied usage from replayed history. Recorded generations are counted once; persisted history does not expose every retry or failed outbound attempt, so request coverage is labeled incomplete. Uncached input, cache reads/writes, response output, and thinking output are kept separate.

The bundled snapshot uses dated Gemini API token rates to estimate Antigravity costs in USD for Gemini 4 Argon, Carbon, Hydrogen, and Neon, plus Gemini 3.8 Flash. Argon and Carbon use introductory rates through November 30, 2026, and standard rates from December 1. Google will route Argon API requests to Carbon starting December 15, 2026, at the same standard rates. The estimates exclude subscription charges, AI-credit usage, tool fees, and cache storage. [Gemini API pricing](https://ai.google.dev/gemini-api/docs/pricing), [Argon deprecation schedule](https://ai.google.dev/gemini-api/docs/deprecations#gemini-4-models).

Gemini 4 Live and Live Translate appear in the catalog for reference. Their prices require modality-specific token counts, which Antigravity history omits. Unknown internal names such as `gemini-3.8-flash-tiered` remain unpriced unless explicitly mapped with a pricing alias. Gemini CLI ingestion and live Antigravity quota collection are not included. [Google's Gemini 4 model list](https://ai.google.dev/gemini-api/docs/models#all-gemini-4-models).

### OpenCode 1.x and 2.x databases

Both OpenCode storage layouts are supported, and the dashboard picks one automatically. It checks again every 15 seconds, so an upgrade made while the dashboard is running is picked up without a restart.

- **OpenCode 1.x** stores its history in the `session`, `message`, and `part` tables.
- **OpenCode 2.x** replaces them with `session_v2` and `session_message`. Each `session_message` row is one transcript item, and assistant text, reasoning, and tool calls are embedded in that row. A database counts as 2.x when it has `session_v2`. OpenCode 1.18 already creates an empty `session_message` table, so that table alone does not count.

2.x rows map onto the dashboard like this:

- `user` rows are messages.
- Each `assistant` row is one model step, so it counts as one request with its own usage.
- Settled `compaction` rows also count as requests, so compaction spend is included.
- Bookkeeping rows are skipped: synthetic, system, skill, idle, agent/model/location switches, and `shell` rows (commands the user ran).
- A forked session copies its parent's history into itself. Those copies are excluded, as in OpenCode's own usage statistics, so history is not counted twice.
- A step that failed or was aborted before usage was recorded shows as *usage unavailable* rather than as zero.
- Tool names follow what OpenCode recorded. Imported 1.x history keeps names like `bash` and `task`; 2.x renamed them to `shell` and `subagent`.

OpenCode's `claude-agent` provider runs Claude Code, whose transcripts already record its usage. The dashboard counts that consumption only in the **Claude Code** source: Claude Agent requests, attributable prompts, tools, and compactions are excluded from OpenCode analytics and its cache. Other providers in the same conversation remain included, including Claude models accessed through the Anthropic API or OpenRouter. The dashboard rebuilds older aggregate caches automatically to remove previously counted copies; OpenCode's database and configuration remain read-only.

When OpenCode 2 upgrades a 1.x database in place, it keeps the 1.x tables as a frozen snapshot and copies their history into the 2.x tables. That copy runs in the background the first time an OpenCode 2 server starts.

- Until the copy finishes, the dashboard keeps reading the complete 1.x tables and warns that the import is still running.
- Once it finishes, the dashboard reads only the 2.x tables. Using both would double-count the copied history.
- Each switch between layouts rebuilds the OpenCode cache once from the new layout.
- OpenCode 2's import drops the cost of 1.x compaction summaries. After that rebuild, historical OpenCode totals therefore match OpenCode 2's own figures. They can be slightly lower than a cache built from the 1.x tables.

### Cross-source costs

The Overview deliberately does **not** present a single combined cost number. OpenCode reports real dollars, Codex, Kimi Code, Qwen Code, and Antigravity report estimated API-equivalent values, and Claude Code and Pi are mixed — summing them would be misleading. Costs are always shown per source with each source's own provenance, while additive metrics (sessions, requests, messages, tokens, days) are combined. A **request** is an outbound assistant/API attempt and excludes user prompts; **messages** remain the transcript/history count. Cross-source "top" signals (models, projects, tools) are ranked by a cost-neutral metric (tokens / invocations) so real and estimated dollars are never compared.

Two markers qualify a cost, in both front ends:

- **Estimate.** `≈` in the web dashboard and `~` in the terminal mean API-equivalent or approximate pricing, not billed spend. The column reads *Est. cost* in the web dashboard. A total keeps the marker when any of the money in it is an estimate.
- **Coverage.** Requests for a model without a published price, or without recorded usage, are left out of the total. When they are at least 1% of the requests, the web dashboard shows the share that does have a price (*88% priced*) and the terminal adds a `+` after the amount. The web tooltip has the exact counts.

In the API, `cost_provenance` carries the counts behind both: `computed_count`, `reported_count`, `missing_count`, and `estimated_count`, the part of `computed_count` that is an estimate. `estimated_count` is set on totals; a single request says the same through its `status`.

### Codex compressed rollouts

Roughly a week after a session goes idle, Codex compresses its rollout in place to `rollout-*.jsonl.zst`. The dashboard reads both the plain and compressed forms. While both copies exist mid-compression, it reads the plain file. A compressed file that cannot be decoded is skipped and reported in the source diagnostics. Earlier releases read only `.jsonl`, so the first sync after upgrading rebuilds the Codex cache once to recover the older history.

### Codex requested processing mode

For recent Codex CLI rollouts, the dashboard reads each persisted `thread_settings_applied.thread_settings.service_tier` event and attaches that setting to the assistant API requests that follow it. Message rows and session details show **Fast requested**, **Standard requested**, **Flex requested**, or **Tier unknown**. The Codex Daily view can group estimated USD cost and exact input, cache-read, output, and reasoning token totals by this requested mode; the equivalent API query is `GET /api/v1/daily?source=codex&period=all&dimension=processing_mode`.

The classification is deliberately conservative:

- Codex wire values `priority` and `fast` map to **Fast requested**; `default` and `standard` map to **Standard requested**; `flex` maps to **Flex requested**.
- Missing or unrecognized markers remain **Tier unknown**. Older Codex CLI histories usually have no persisted marker, so the dashboard does not backfill them from the current `config.toml` value.
- The marker records what the local client requested. Codex rollouts do not persist the service tier returned by the backend, so this is not proof of the tier actually served or billed.
- Processing-mode totals use the same per-request cumulative-delta and fork/replay deduplication as the rest of Codex accounting. They do not sum overlapping `last_token_usage` records or copied histories.

All Codex costs stay in USD and use the official [OpenAI API per-token pricing catalog](https://developers.openai.com/api/docs/pricing). For these API-equivalent estimates, **Fast requested** uses Priority processing rates, **Flex requested** uses Flex processing rates, and **Standard requested** uses Standard rates. **Tier unknown** remains unknown for classification and falls back to Standard rates for the estimate only; that fallback does not mean Standard was requested, served, or billed. The locally persisted marker is never treated as server confirmation, so these values are estimates rather than actual billed spend.

This distinction matters because OpenAI's [Priority processing guide](https://developers.openai.com/api/docs/guides/priority-processing) says the response `service_tier` identifies the tier actually used and that a Priority request can be downgraded to Standard. Codex's local rollouts do not retain that response field. OpenAI's [Flex processing guide](https://developers.openai.com/api/docs/guides/flex-processing) documents Flex as the lower-cost, slower processing tier; its token rates follow the Flex column in the official pricing catalog.

### Codex Astra pricing

The September 5, 2026 catalog includes `gpt-6-astra` in model cost estimates and pricing-alias targets. Published API prices are USD per million tokens:

| Context / processing tier | Input | Cached input | Cache writes | Output, including reasoning |
| --- | ---: | ---: | ---: | ---: |
| Up to 272K input / Standard | $10 | $1 | $12.50 | $50 |
| Up to 272K input / Fast | $20 | $2 | $25 | $100 |
| Up to 272K input / Flex | $5 | $0.50 | $6.25 | $25 |
| Above 272K input / Standard | $20 | $2 | $25 | $75 |
| Above 272K input / Fast | $40 | $4 | $50 | $150 |
| Above 272K input / Flex | $10 | $1 | $12.50 | $37.50 |

The threshold uses each request's raw input, including cached tokens. Above 272K, the higher rates apply to the whole request. Astra and GPT-5.6 support long-context Fast pricing; models without published long-context Fast rates remain unpriced above the existing ceiling. The snapshot retains the `priority` key for Fast rates. OpenAI renamed Priority processing to Fast mode and accepts both wire values.

The same refresh updates Sol (and the existing `gpt-5.6` catalog alias) to $4 input, $0.40 cached input, $5 cache writes, and $20 output at Standard short-context rates. OpenAI lists this promotion through at least November 21, 2026. Catalog rates apply to historical projections too; changing the snapshot ID triggers the existing historical cache repricing path after upgrading the binary.

These projections use API prices. ChatGPT/Codex subscription credit multipliers do not apply. The current rollout parser exposes no cache-write token counter, so local estimates include only the input, cache-read, output, and reasoning usage it can recover; catalog cache-write rates are available when pricing explicit write-token buckets or borrowing the catalog through aliases. Regional uplifts and tool fees are not included. Astra Fast mode is unavailable with EU data residency; rollout estimates do not establish regional eligibility.

Sources: [OpenAI API pricing](https://developers.openai.com/api/docs/pricing), [GPT-6 Astra model details](https://developers.openai.com/api/docs/models/gpt-6-astra), and [Fast mode](https://developers.openai.com/api/docs/guides/fast-mode). Historical test fixtures retain their pinned July prices; current-catalog tests load the actual embedded snapshot.

### Codex GPT-6 Sol and Luna pricing

The September 22, 2026 catalog adds `gpt-6-sol` and `gpt-6-luna`, which Codex now lists alongside Astra as its recommended models. OpenAI describes these as permanent prices, not a promotion. Standard short-context API prices are USD per million tokens:

| Model | Input | Cached input | Cache writes | Output, including reasoning |
| --- | ---: | ---: | ---: | ---: |
| `gpt-6-sol` | $2 | $0.20 | $2.50 | $10 |
| `gpt-6-luna` | $0.10 | $0.01 | $0.125 | $0.50 |

Both follow Astra's tier and context rules: Fast is 2x Standard, Flex is 0.5x Standard, and above 272K raw input the whole request bills at 2x input/cache rates and 1.5x output. Both publish long-context Fast rates, so Fast requests above 272K stay priced. The GPT-5.6 Sol, Terra, and Luna rows are unchanged and remain for existing rollouts.

The same refresh adds `gpt-5.2` at $1.75 input, $0.175 cached input, and $14 output (Fast $3.50/$0.35/$28, Flex $0.875/$0.0875/$7). Codex still lists it as a deprecated model for API-key use. `codex-auto-review` and `gpt-5.3-codex-spark` appear in Codex rollouts but have no published API price, so they stay `missing`. Map them with a [pricing alias](#pricing-aliases) if you want an estimate.

Sources: [OpenAI API pricing](https://developers.openai.com/api/docs/pricing), [GPT-6 Sol model details](https://developers.openai.com/api/docs/models/gpt-6-sol), [GPT-6 Luna model details](https://developers.openai.com/api/docs/models/gpt-6-luna), and [Codex models](https://learn.chatgpt.com/docs/models).

### Codex GPT-6.1 Sol pricing

The September 29, 2026 catalog adds `gpt-6.1-sol`, which replaces GPT-6 Sol among Codex's recommended models. Before this refresh it resolved as `missing`, because named releases never borrow a sibling's rates. Standard short-context API prices are USD per million tokens:

| Model | Input | Cached input | Cache writes | Output, including reasoning |
| --- | ---: | ---: | ---: | ---: |
| `gpt-6.1-sol` | $2 | $0.10 | $2.50 | $10 |

Only cached input changes from GPT-6 Sol: it bills at 5% of input instead of 10%. Tier and context rules match GPT-6 Sol. Fast is 2x Standard and Flex is 0.5x Standard. Above 272K raw input, the whole request bills at 2x input/cache rates and 1.5x output. OpenAI publishes long-context Fast rates, so Fast requests above 272K stay priced. The `gpt-6-sol` row is unchanged and remains available in Codex as an alternative model.

OpenAI publishes GPT-6.1 Sol Ultrafast rates. The catalog does not model Ultrafast for any model.

Sources: [OpenAI API pricing](https://developers.openai.com/api/docs/pricing), [GPT-6.1 Sol model details](https://developers.openai.com/api/docs/models/gpt-6.1-sol), and [Codex models](https://learn.chatgpt.com/docs/models).

### Codex GPT-6.1 Terra pricing

The October 26, 2026 catalog adds `gpt-6.1-terra` to Codex cost estimates and pricing-alias targets. Published API prices are USD per million tokens; output includes reasoning tokens:

| Context / processing tier | Input | Cached input | Cache writes, 30 minutes | Output |
| --- | ---: | ---: | ---: | ---: |
| Up to 272K input / Standard | $1 | $0.05 | $1.25 | $5 |
| Up to 272K input / Fast | $2 | $0.10 | $2.50 | $10 |
| Up to 272K input / Flex | $0.50 | $0.025 | $0.625 | $2.50 |
| Above 272K input / Standard | $2 | $0.10 | $2.50 | $7.50 |
| Above 272K input / Fast | $4 | $0.20 | $5 | $15 |
| Above 272K input / Flex | $1 | $0.05 | $1.25 | $3.75 |

Above 272K raw input tokens, the higher rates apply to the whole request. Fast and Flex use their published rates at both context sizes; an unknown requested tier remains unknown and uses Standard rates for the estimate. Saved pricing aliases still take precedence over a native catalog match. Changing the snapshot ID triggers historical repricing, so earlier Terra requests can acquire estimates after the cache rebuilds.

The catalog's cache-write prices represent 30-minute retention. OpenAI also publishes 12-hour retention rates, which this catalog does not model. Codex rollouts currently expose no cache-write counter or retention duration; estimates therefore include only the token buckets that the parser can recover. As with other Codex models, these are API-equivalent estimates, not ChatGPT credit usage or actual billed spend, and they exclude regional premiums and tool fees.

Sources: [OpenAI API pricing](https://developers.openai.com/api/docs/pricing), [GPT-6.1 Terra model details](https://developers.openai.com/api/docs/models/gpt-6.1-terra), [prompt caching](https://developers.openai.com/api/docs/guides/prompt-caching), and [Codex models](https://learn.chatgpt.com/docs/models).

### Codex GPT-6.2 Astra and Sol pricing

The November 17, 2026 catalog adds `gpt-6.2-astra` and `gpt-6.2-sol`, released the same day. They replace GPT-6 Astra and GPT-6.1 Sol among Codex's recommended models. Before this refresh they resolved as `missing`, because named releases never borrow a sibling's rates. Published API prices are USD per million tokens; output includes reasoning tokens:

| Model / context / processing tier | Input | Cached input | Cache writes, 30 minutes | Output |
| --- | ---: | ---: | ---: | ---: |
| `gpt-6.2-astra` up to 272K / Standard | $8 | $0.40 | $10 | $40 |
| `gpt-6.2-astra` up to 272K / Fast | $16 | $0.80 | $20 | $80 |
| `gpt-6.2-astra` above 272K / Standard | $16 | $0.80 | $20 | $60 |
| `gpt-6.2-astra` above 272K / Fast | $32 | $1.60 | $40 | $120 |
| `gpt-6.2-sol` up to 272K / Standard | $2 | $0.10 | $2.50 | $10 |
| `gpt-6.2-sol` up to 272K / Fast | $4 | $0.20 | $5 | $20 |
| `gpt-6.2-sol` above 272K / Standard | $4 | $0.20 | $5 | $15 |
| `gpt-6.2-sol` above 272K / Fast | $8 | $0.40 | $10 | $30 |

GPT-6.2 Astra costs 20% less than GPT-6 Astra on input, output, and cache writes, and its cached input drops from 10% to 5% of input. GPT-6.2 Sol keeps GPT-6.1 Sol's rates. Above 272K raw input, the whole request bills at 2x input/cache rates and 1.5x output. OpenAI publishes long-context Fast rates, so Fast requests above 272K stay priced. The `gpt-6-astra` and `gpt-6.1-sol` rows are unchanged and remain for existing rollouts.

OpenAI publishes no Flex rates for either GPT-6.2 model; Flex requests stay `missing` rather than being priced from a guessed 0.5x multiplier. The catalog also does not model Ultrafast (3x Standard through February 28, 2027, then 6x), Batch, the discounted background completion windows (30% or 40% below Standard), 12-hour cache-write retention, or the 10% data-residency uplift. As with other Codex models, these are API-equivalent estimates, not ChatGPT credit usage or actual billed spend. Changing the snapshot ID triggers historical repricing, so earlier GPT-6.2 requests acquire estimates after the cache rebuilds.

Sources: [OpenAI API pricing](https://developers.openai.com/api/docs/pricing), [GPT-6.2 Astra model details](https://developers.openai.com/api/docs/models/gpt-6.2-astra), [GPT-6.2 Sol model details](https://developers.openai.com/api/docs/models/gpt-6.2-sol), [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model), [API changelog](https://developers.openai.com/api/docs/changelog), and [Codex models](https://learn.chatgpt.com/docs/models).

### GPT-6.3 Astra pricing

OpenAI released `gpt-6.3-astra` on December 11, 2026 in Codex and the API. It adds direct audio input and beta persistent reasoning in the Responses API, while keeping GPT-6.2 Astra's token prices. The Codex catalog uses these rates in USD per million tokens:

| Raw input / processing tier | Input | Cached input | Cache writes, 30 minutes | Output (includes reasoning) |
| --- | ---: | ---: | ---: | ---: |
| Up to 272K / Standard | $8 | $0.40 | $10 | $40 |
| Up to 272K / Fast | $16 | $0.80 | $20 | $80 |
| Above 272K / Standard | $16 | $0.80 | $20 | $60 |
| Above 272K / Fast | $32 | $1.60 | $40 | $120 |

Above 272K raw input tokens, long-context rates apply to the entire request. GPT-6.3 Astra supports neither Flex nor Ultrafast; OpenAI's half-price rate is for Batch only. The dashboard does not apply Batch or background discounts, 12-hour cache-write rates, regional premiums, or tool fees. The Pi fallback and cross-source aliases use short-context Standard rates only; Pi still prefers costs recorded in the session log unless a user alias takes precedence. These are token-cost estimates, not subscription charges. The new snapshot IDs trigger historical repricing on the next sync, without changing GPT-6.2 Astra's rates.

Sources: [OpenAI API pricing](https://developers.openai.com/api/docs/pricing), [GPT-6.3 Astra model details](https://developers.openai.com/api/docs/models/gpt-6.3-astra), [API changelog](https://developers.openai.com/api/docs/changelog), and [launch announcement](https://openai.com/index/introducing-gpt-6-3-astra/).

### Claude model pricing catalog

The `anthropic-bundled-2026-12-21` catalog adds Claude Opus 5.6 (`claude-opus-5-6`) and Claude Sonnet 5.6 (`claude-sonnet-5-6`), at the same prices as Opus 5.5 and Sonnet 5.5. The refresh rechecked every other Claude rate that Anthropic's pricing page still lists and found no other changes. All models from earlier refreshes are retained. Prices are USD per million tokens:

| Model | Input | 5m cache writes | 1h cache writes | Cache reads | Output |
| --- | ---: | ---: | ---: | ---: | ---: |
| `claude-fable-5-2` / `claude-mythos-5-2` | $8 | $10 | $16 | $0.20 | $40 |
| `claude-fable-5-1` / `claude-mythos-5-1` | $10 | $12.50 | $20 | $0.25 | $50 |
| `claude-fable-5` / `claude-mythos-5` | $10 | $12.50 | $20 | $1 | $50 |
| `claude-opus-5-6` / `claude-opus-5-5` | $4 | $5 | $8 | $0.20 | $20 |
| `claude-sonnet-5-6` / `claude-sonnet-5-5` | $2 | $2.50 | $4 | $0.10 | $10 |
| `claude-haiku-5-5`, prompts up to 100K tokens | $0.10 | $0.125 | $0.20 | $0.01 | $0.50 |
| `claude-haiku-5-5`, prompts over 100K tokens | $0.50 | $0.625 | $1 | $0.05 | $2.50 |

Fable 5.2, Mythos 5.2, Fable 5.1, and Mythos 5.1 bill cache reads at 0.025x input. Opus 5.6, Opus 5.5, Sonnet 5.6, and Sonnet 5.5 bill them at 0.05x, and every other Claude model in this catalog uses 0.1x. The October 7 refresh corrected Sonnet 5.5 cache reads from Sonnet 5's $0.20 to $0.10, and that correction is retained. Claude Sonnet 5's $2/$10 launch price is now its standard price; the increase Anthropic had scheduled for September 1, 2026 was cancelled.

Before this refresh, `claude-opus-5-6` fell back to Opus 5's higher prices ($5 input, $25 output, and $0.50 cache reads), and `claude-sonnet-5-6` fell back to Sonnet 5, whose cache reads cost twice as much. Both were marked `approximate`. They now resolve exactly and are marked `computed`. The new snapshot ID triggers historical repricing, so existing Opus 5.6 estimates decrease after the cache rebuilds, as do Sonnet 5.6 estimates that include cache reads. Earlier refreshes made the same kind of correction for `claude-fable-5-2` (November 9) and `claude-mythos-5-2` (December 17). Rates for every other model are unchanged.

Haiku 5.5 is the only current Claude model priced by prompt length. A request's prompt is its fresh input plus cache reads and cache writes. Output does not count toward it. When the prompt exceeds 100,000 tokens, every token in the request, output included, bills at the long-context rates, 5x the short-prompt rates. Each Claude Code transcript entry is one API request, so the threshold applies per request. Before its October 7 addition, `claude-haiku-5-5` matched no catalog row and stayed `missing`. A pricing alias from another source that borrows Haiku 5.5 gets only the short-prompt rates, because shared rate summaries carry no threshold. Every other current Claude model bills its 1M context window at standard rates.

Estimates use global-routing first-party rates. The 1.1x US-only `inference_geo` multiplier, Fast mode ($16/$80 on Fable 5.2 and Mythos 5.2, $8/$40 on Opus 5.6 and Opus 5.5, and $10/$50 on Opus 5), and Batch discounts are not applied.

The Pi fallback snapshot (`pi-bundled-api-pricing-2026-12-21`) adds `claude-opus-5-6` and `claude-sonnet-5-6` at the rates above, each with its `anthropic/` alias. Before this refresh, Pi had no rate for either, so their usage without a logged cost stayed `missing`. Pi's catalog has no long-context tier, so Haiku 5.5 prompts over 100K tokens use the short-prompt rates there. These rates only apply when a Pi log records no cost of its own.

Sources: [Claude API pricing](https://platform.claude.com/docs/en/about-claude/pricing), [Claude Fable 5.2 model details](https://platform.claude.com/docs/en/models/fable-5-2/overview), [Claude Opus 5.6 model details](https://platform.claude.com/docs/en/models/opus-5-6/overview), [Claude Sonnet 5.6 model details](https://platform.claude.com/docs/en/models/sonnet-5-6/overview), [Claude Sonnet 5.5 model details](https://platform.claude.com/docs/en/models/sonnet-5-5/overview), and [Claude Haiku 5.5 model details](https://platform.claude.com/docs/en/models/haiku-5-5/overview).

### Kimi Code wire accounting

Kimi Code sessions are read from `sessions/<workspace>/<session>/state.json`. Both layouts are supported: v1 state documents with string or epoch timestamps and fields such as `workDir`, and the [v2 session metadata schema](https://github.com/MoonshotAI/kimi-code/blob/main/packages/agent-core-v2/src/session/sessionMetadata/sessionMetadata.ts) with `version`, `cwd`, title, fork, parent/swarm, labels, and agent metadata. When a state document lacks a usable directory, the adapter falls back through `cwd`, `workDir`, `custom.cwd`, and the workspace entry in `session_index.jsonl`.

`agents/main/wire.jsonl` is authoritative for the main conversation, and every other `agents/<agent>/wire.jsonl` is additive. Foreground, background, nested, and `independent` agents all contribute to one combined session/overview total; there is intentionally no main-versus-subagent split. A root `wire.jsonl` is used only when no main wire exists and it contains canonical agent records. Old UI-only root logs and root logs shadowed by a main wire are diagnosed but do not fabricate usage.

The adapter:

- counts visible user-origin prompts as transcript messages and every `llm.request` as its own outbound request, including normal calls, retries, resends, compaction calls, failures, and unfinished attempts;
- uses `usage.record` as canonical token evidence and can recover a missing record from `step.end.usage`; a later canonical record replaces the recovered value;
- treats consecutive standalone usage records as separate legacy successful requests instead of overwriting them;
- maps `inputOther`, `inputCacheRead`, `inputCacheCreation`, and `output` into the dashboard's disjoint token buckets;
- pairs `tool.call` and `tool.result` by `toolCallId`, preserves genuine user-slash skill/plugin prompts, and excludes system-triggered subagent tasks, background steering, injections, and model-triggered activation;
- attributes agent display metadata from the wire profile while rolling every agent type into the parent session; and
- starts accounting after the last durable `forked` marker, so copied parent history is not counted again in forked sessions.

Kimi Code releases before 0.23.1 can contain usage records without durable `llm.request` traces. For those logs the dashboard infers one successful request per standalone usage record and marks trace coverage `successful_only` or `mixed`; failed attempts that Kimi never persisted cannot be reconstructed. For traced requests without usage evidence, request count is known but tokens and cost are **unknown, never zero**. Aggregates expose `usage_recorded`, `usage_recovered`, `usage_unavailable`, the fixed `cancelled`/`interrupted`/`failed`/`unknown` reason partition, and trace coverage. Request detail exposes the same observed/inferred trace, recorded/recovered/unavailable usage provenance, and the strongest persisted reason for unavailable usage. “Interrupted” means the persisted log ended with the request open; it does not prove a crash, and none of the reasons is a billing verdict.

Kimi does not persist a separate reasoning-token counter. Its reported generated-token value remains in `tokens.output`; the dashboard does not synthesize a reasoning estimate.

### Kimi model pricing catalog

The bundled snapshot (`kimi-api-pricing-2026-07-16`) uses Kimi's official per-million-token API prices, in USD. Cache creation is priced as a cache miss because the public tables expose cache-hit and cache-miss input rates. These values are an API-equivalent estimate for requests with persisted usage evidence, including usage recovered from `step.end`; they are not actual membership/coding-plan spend. Requests without usage evidence have unknown cost and are never priced as zero.

| Canonical API model | Context | Cache hit | Input cache miss | Output |
|---------------------|---------|-----------|------------------|--------|
| `kimi-k2.5` | 256K | $0.10 | $0.60 | $3.00 |
| `kimi-k2.6` | 256K | $0.16 | $0.95 | $4.00 |
| `kimi-k2.7-code` | 256K | $0.19 | $0.95 | $4.00 |
| `kimi-k2.7-code-highspeed` | 256K | $0.38 | $1.90 | $8.00 |
| `kimi-k3` | 1M | $0.30 | $3.00 | $15.00 |

Managed Kimi Code aliases follow the current official model table: `kimi-code/k3` and `k3` → `kimi-k3`; `kimi-code/kimi-for-coding` → `kimi-k2.7-code`; and `kimi-code/kimi-for-coding-highspeed` → `kimi-k2.7-code-highspeed`. Historical K2.5 and K2.6 aliases are also retained so old transcripts remain priceable. Unknown or custom aliases stay `missing` rather than receiving a guessed price.

Sources: [Kimi Code model configuration](https://www.kimi.com/code/docs/en/kimi-code/models.html), [Kimi K2.5 pricing](https://platform.kimi.ai/docs/pricing/chat-k25), [Kimi K2.6 pricing](https://platform.kimi.ai/docs/pricing/chat-k26), [Kimi K2.7 Code pricing](https://platform.kimi.ai/docs/pricing/chat-k27-code), and [Kimi K3 pricing](https://platform.kimi.ai/docs/pricing/chat-k3).

### Qwen Code accounting

Qwen Code (the [qwen-code CLI](https://github.com/QwenLM/qwen-code)) records the same API request in up to three local stores, and the adapter reconciles them so every request is counted exactly once:

- **Chat transcripts** (`projects/<sanitized-cwd>/chats/<session>.jsonl`) are the backbone: user prompts, assistant messages with per-request `usageMetadata`, reasoning parts, and `functionCall`/`tool_result` pairs matched by call ID.
- **Telemetry echoes** (`system`/`ui_telemetry` `api_response` events in the same transcript) duplicate the assistant records' token counts; events that match an assistant record are folded away, and the remainder — auxiliary requests only telemetry saw, such as the managed memory-extractor subagent — become their own request rows with agent attribution.
- **The token-usage log** (`usage/token-usage-YYYY-MM.jsonl`, one line per successful API call since qwen-code v0.19.0) fills whatever the transcripts missed, including whole sessions with no transcript; `usage_record.jsonl` supplies the project path for those synthesized sessions.

Token counters overlap in the raw data (`cachedTokens ⊆ inputTokens` always; `thoughtsTokens ⊆ outputTokens` on the OpenAI-compatible `openai`/`qwen-oauth` auth paths, additive on Gemini-native auth). The adapter maps them into the dashboard's disjoint buckets — uncached input, cache reads, output excluding reasoning, and reasoning — using the auth type recorded next to each request. Failed API calls carry no token usage and are not counted as requests.

### Qwen model pricing catalog

The bundled snapshot (`qwen-modelstudio-pricing-2026-08-02`) uses Alibaba Cloud Model Studio international list prices, in USD per million tokens, with promotional discounts not applied. Tiered-context models use their base tier; longer contexts are billed higher upstream, so those estimates are conservative lower bounds.

| Model | Cache hit | Cache write | Input | Output | Base tier |
|-------|-----------|-------------|-------|--------|-----------|
| `qwen3.8-max` | $0.25 | $2.50 | $2.00 | $6.00 | 256K |
| `qwen3.8-max-preview` | $0.25 | $2.50 | $2.00 | $6.00 | 256K; priced identically to `qwen3.8-max` |
| `qwen3.7-max` | $0.25 | — | $2.50 | $7.50 | 256K |
| `qwen3.7-plus` | $0.04 | — | $0.40 | $1.60 | non-thinking 0–256K |
| `qwen3-coder-plus` | $0.10 | — | $1.00 | $5.00 | 0–32K; cache hit estimated at 10% of input |
| `qwen3-max` | $0.24 | — | $1.20 | $6.00 | 0–32K; cache hit estimated at 20% of input |

Two cache-hit rates are marked estimated because Model Studio does not publish a separate cache-hit price for those models; the input and output rates are published values.

A `—` in the cache-write column means the listing publishes no separate cache-write price, so writes bill at that model's input rate. Qwen's usage log reports no cache-write counter, so the rate only takes effect for a proxied model mapped into this catalog by a [pricing alias](#pricing-aliases), or when another source borrows a Qwen rate the same way.

A model outside this catalog — unknown or custom-endpoint — is reported as `missing` rather than guessed. Aliases map `coder-model` (qwen-oauth) to the current mainline coder model `qwen3.7-max`, `qwen-max` to `qwen3-max`, and `qwen-coder-plus` to `qwen3-coder-plus`.

Sources: [Model Studio pricing](https://www.alibabacloud.com/help/en/model-studio/model-pricing), [qwen-code token usage service](https://github.com/QwenLM/qwen-code/blob/main/packages/core/src/services/tokenUsageService.ts).

### Pi accounting

Pi (`@earendil-works/pi-coding-agent` and `@mariozechner/pi-coding-agent`) stores append-only, tree-structured JSONL transcripts under `~/.pi/agent/sessions/--<encoded-cwd>--/` (or a custom session directory via `--pi-session-dir`, `PI_CODING_AGENT_SESSION_DIR`, or an absolute/`~/` `sessionDir` in `settings.json`). The adapter is strictly passive, local-only, and read-only: it never modifies session files (v1/v2 transcripts are normalized in memory only), performs zero outbound network requests, has no quota monitor, and **never opens, reads, or reuses `auth.json` or any provider credentials**.

- **All five usage-bearing entry types** are counted: `assistant` messages, standalone `usage` entries (such as `cache_warm` and `pi.appendUsage()`), `compaction` summaries with `usage`, `branch_summary` entries with `usage`, and nested `toolResult.usage`.
- **In-file branches vs. forks/clones:** All branches inside one session file (`/tree`) executed real API calls and are counted. Cross-file forks and clones (`/fork`, `/clone`, `--fork`) copy ancestor entries verbatim with `parentSession`; lineage deduplication suppresses replayed ancestor entries across parent, child, sibling, and multi-generation chains (including deleted-parent recovery and bounded gap loads).
- **Disjoint tokens:** Pi includes `reasoning` inside `usage.output` and `cacheWrite1h` inside `usage.cacheWrite`. The adapter splits `output = raw.output - reasoning` and keeps `cache.write = raw.cacheWrite` so all five dashboard token buckets remain disjoint and additive.
- **Request accounting:** Aborted, errored, or deferred assistant messages with zero persisted tokens are recorded as outbound requests with `usage_status: unavailable` (`cancelled`, `failed`, or `interrupted`) rather than zero tokens or `$0.00`.
- **Cost precedence:** User pricing alias → upstream `totalFromProvider: true` (`reported`) → Pi-computed log cost (`estimated_api_equivalent` for subscription/token-plan providers like `openai-codex`, `google-ai-ultra`, `github-copilot`, `kimi-coding`, `qwen-token-plan*`, `xiaomi-token-plan*`, `opencode-go`, `zai*`, `meta`; `computed` for API providers) → bundled fallback snapshot (`pi-bundled-api-pricing-2026-12-21`) → `missing`.
- **Config explorer:** Merges strictly redacted `settings.json`, `models.json`, `mcp.json`, and `keybindings.json`, redacting API keys, headers, `env`, `oauth`, `auth`, `!command` interpolations, and URL credentials while hard-excluding `auth.json`, `models-store.json`, `trust.json`, and `pi-debug.log`.

### Bundled pricing snapshots

Computed and estimated costs come from pinned, dated catalogs compiled into the binary — never a live pricing lookup — so a given transcript prices identically on every machine running the same release. Each snapshot carries its ID and retrieval date, and the API reports them alongside the rates:

| Source | Snapshot ID | Retrieved | Models |
|--------|-------------|-----------|--------|
| Claude Code | `anthropic-bundled-2026-12-21` | 2026-12-21 | 31 |
| Codex | `openai-codex-api-pricing-2026-12-11` | 2026-12-11 | 23 |
| Kimi Code | `kimi-api-pricing-2026-07-16` | 2026-07-16 | 5 |
| Qwen Code | `qwen-modelstudio-pricing-2026-08-02` | 2026-08-02 | 6 |
| Antigravity | `gemini-standard-api-pricing-2026-12-03` | 2026-12-03 | 7 |
| Pi | `pi-bundled-api-pricing-2026-12-21` | 2026-12-21 | 20 |

OpenCode has no snapshot: it records real spend, which is read as reported. A model outside its source's snapshot stays `missing` rather than being priced by a guess — see [pricing aliases](#pricing-aliases) to map one by hand.

### Pricing aliases

A bundled catalog can only price models it knows. Proxied endpoints, renamed
deployments, and brand-new releases show up as `missing` rather than being
guessed. The web **Config** surface lets you resolve those by hand: every
provider/model pair a source has actually observed is listed with its current
pricing resolution, and you can point one at an exact catalog model.

- Aliases may target **any** source's bundled catalog, not just the selected
  source's own — a CLI often reports a model another vendor prices, and only
  that vendor's catalog has the right rates.
- A model that already prices natively is still aliasable. Name-based matching
  guesses; you are the authority on what a proxied model really is, so a user
  alias outranks native pricing.
- A target must be an exact catalog model with positive input and output rates,
  and both catalogs must price in the same currency — rates are per-million
  values in their own currency, so borrowing across currencies would silently
  mix units.
- An alias cannot point a model at itself, and a source whose own catalog failed
  to load is refused (a broken snapshot, not a mapping problem).

Aliases are user-authored, so they live in `dashboard-settings.sqlite` rather
than the rebuildable usage cache and survive a clear-and-rebuild. Changing one
changes the source's pricing identity, which starts (or queues, if a sync is
already running) a historical recollection so old and newly aliased costs are
never mixed in the same view. Each alias is reported back with its state:
`active`, `not_detected` (no matching observed model), `target_missing` (the
catalog entry is gone), or `ineffective`.

The equivalent API is `GET`/`POST`/`DELETE /api/v1/pricing/aliases`.

### Privacy

- **Read-only source history** — no transcript, session file, source database, or source configuration is ever written to or mutated. The Kimi quota monitor may refresh Kimi's OAuth credential file using the same atomic flow and cross-process lock as Kimi Code itself; it does not alter session history.
- **Local by default** — historical dashboard data is read from local paths and served on `127.0.0.1`. The quota monitor — in the web dashboard and on the TUI's Overview and Quotas tabs — makes authenticated requests only for providers whose quota is exposed through an official live API (Kimi Code and MiniMax), and the optional analytics assistant sends the disclosed chat and aggregate metrics only to the globally selected provider destination when used.
- **Dashboard-owned local state** — everything the dashboard writes lives under `~/.local/share/opencode-dashboard/` and is removed by `opencode-dashboard uninstall` (listed below).
- **Self-maintaining consolidation** — a background sync builds an empty cache at startup. The web dashboard can serve live raw data during the build. The TUI shows indexing progress and labels partial totals. Once ready, the cache covers only hours older than the finality cutoff; the window after it is read live from raw content on every read and merged, so cached views stay complete through now. A background sync also runs every 30 minutes, and a read starts one when the last successful sync is stale. The web top bar database action opens a sync panel with status, progress, last update, logs, incremental resync, and clear-and-rebuild.
- **No cached transcripts** — raw conversation text, reasoning text, tool input, tool output, and patches are not stored in the dashboard cache.
- **Plaintext transcripts** — Claude Code, Codex, Kimi Code, Qwen Code, and Antigravity JSONL data is local plaintext and may contain prompts, reasoning, tool output, file paths, patches, and secrets.
- **Redaction** — config previews (`/api/v1/config`) mask known credential fields and all values inside environment/header containers, including nested maps and arrays. Both tree and raw previews use the sanitized data; source files are unchanged.
- **Browser request boundaries** — browser mutations are restricted to the dashboard's own origin, with the checked-in loopback Vite development origin on port 7451 permitted against port 7450. Unrelated origins receive no CORS grant and cannot trigger mutations. Native clients without browser origin headers retain local API access; LAN mode still has no authentication.

#### Dashboard-owned files

| File | Contents | Rebuildable |
|------|----------|-------------|
| `usage-cache.sqlite` | Aggregate usage metadata; override with `--cache-db` or `OPENCODE_DASHBOARD_CACHE_DB` | Yes — from the sources |
| `dashboard-settings.sqlite` | Pricing aliases plus assistant provider/model settings and custom-provider API keys (plaintext, local file mode `0600`) | No — survives cache rebuilds |
| `assistant-chat.sqlite` | Saved analytics-assistant conversations (web assistant only) | No — and never migrated: a database from another schema version is rebuilt empty and the reset is logged |
| `claude-rate-limits.json` | Latest Claude Pro/Max quota snapshot from the statusline command | Yes — on the next Claude Code response |

## Quota tracking

Besides historical usage, the dashboard shows the **remaining subscription quota** for the provider accounts on the machine — a compact strip in the sidebar and detailed cards on the Overview page, served by `GET /api/v1/quotas`. The TUI reads the same quota service: a one-line strip on its Overview and a card per provider on its Quotas tab. Provider enforcement windows are normalized to used-percent with reset times; Kimi Code also exposes its optional Extra Usage balance and monthly spending cap. Collection uses **official surfaces only** — no reverse-engineered private endpoints:

| Provider | Setup | How the data is obtained |
|----------|-------|--------------------------|
| Codex | automatic | The Codex CLI records `rate_limits` snapshots in its own rollout files under `~/.codex/sessions`; the dashboard reads the newest one. No network, no credentials. |
| Claude Code / Claude Agent | automatic for OpenCode's `claude-agent`; optional statusline command for standalone Claude Code | Reads Claude Code's original `native.rateLimit` observations saved in OpenCode, or the snapshot from Claude Code's [documented statusline integration](https://code.claude.com/docs/en/statusline). Displays one account quota using the newest observation, without summing percentages or mixing older windows. No OpenCode configuration changes are needed. |
| Kimi Code | automatic after `kimi login` | The same managed `/usages` surface used by Kimi Code's official [`/usage` command](https://www.kimi.com/code/docs/en/kimi-code-cli/reference/slash-commands.html) is called with the OAuth credential under `$KIMI_CODE_HOME/credentials/`. Short-lived access tokens are refreshed through Kimi's official OAuth flow, using Kimi Code's `oauth/<credential>.lock` protocol to avoid refresh-token races with a running CLI. |
| MiniMax | API key (opt-in) | MiniMax's documented `token_plan/remains` endpoint, called with the key from `OPENCODE_DASHBOARD_MINIMAX_API_KEY` or, as a fallback, opencode's auth store (`~/.local/share/opencode/auth.json`, entry `minimax-coding-plan`). The MiniMax card appears only while one of these keys exists; remove both to hide it. |

The Kimi collector follows the official open-source [managed usage client](https://github.com/MoonshotAI/kimi-code/blob/main/packages/oauth/src/managed-usage.ts) and [OAuth refresh manager](https://github.com/MoonshotAI/kimi-code/blob/main/packages/oauth/src/oauth-manager.ts), including scoped credentials for custom `KIMI_CODE_BASE_URL` / OAuth environments. Usage calls use an 8-second request timeout; refresh and cross-process locking share a 30-second budget. Refresh retries transient transport, 429, and selected 5xx failures with bounded backoff, re-reads credentials after peer rotation, and atomically tombstones only a confirmed `invalid_grant` revocation. Redirects remain blocked and a stale last-good quota stays visible after transient failure.

### Claude setup on a new machine

With the binary on `PATH` and Claude Code signed in (Pro/Max), run once:

```bash
opencode-dashboard claude-statusline --install
```

This writes the statusline entry into `settings.json` inside your Claude Code
config directory (`~/.claude` unless `CLAUDE_CONFIG_DIR` says otherwise),
preserving your other settings:

```json
{ "statusLine": { "type": "command", "command": "opencode-dashboard claude-statusline" } }
```

If a different statusline is already configured, the command refuses; re-run with `--force` to replace it. Then use Claude Code once — after the first response of a session, Claude Code starts invoking the command, which records the quota snapshot for the dashboard **and** renders a useful statusline (e.g. `Fable 5 · 5h 33% · wk 31%`).

### Freshness

Codex and Claude quota only refresh while their CLI is running; the dashboard marks snapshots older than 15 minutes with a *stale* badge instead of hiding them. Kimi Code and MiniMax are fetched live and cached for 60 seconds; after a transient API failure, the last successful value remains visible with a *stale* badge. When a window has reset since it was last read, its old percentage no longer applies: the dashboard says so and shows no figure until a new reading arrives. The Claude snapshot lives at `~/.local/share/opencode-dashboard/claude-rate-limits.json` — dashboard-owned, removed by `opencode-dashboard uninstall`. `opencode-dashboard web` prints a one-line hint at startup if Claude quota tracking is not set up yet.

## Analytics assistant (web only)

The web dashboard has a report assistant that opens from the **Ask** button in the top bar, with a global provider/model selection. On a wide window it docks beside the page, which reflows next to it; it can also float as a draggable, resizable panel, and on a phone it takes the whole screen. Closing the panel does not cancel an answer in progress: the button shows that it is still working and when the answer is ready. Built-in Kimi and MiniMax appear after authenticated model discovery succeeds; MiniMax remains restricted to the exact `MiniMax-M3` model. The Config page can also add OpenAI Chat Completions-compatible endpoints, discover `/models`, or register an exact manual model ID and context limit when discovery is unavailable. There is no automatic provider failover, and the TUI does not initialize the agent.

The agent loop and every analytics tool run in the Go backend. Assistant prose streams into the chat while it is generated, and privacy-safe cards show each allowlisted analytics tool as it starts and finishes. A lead analyst answers the question and can delegate a focused investigation to a bounded specialist — trend, cost, tooling, workload, or integrity — whose task, finding, tool calls, and token usage are shown nested under the delegation. The browser never receives the MiniMax credential or provider reasoning, and never calls MiniMax directly. Valid tool arguments are strict-normalized before source execution; rejected proposals are redacted. Tools are read-only and aggregate-only: raw transcripts, coding prompts/reasoning, patches, coding-tool payloads, configs, secrets, paths, raw diagnostics/errors, raw event/per-session timestamps, and raw request/session identifiers are outside the allowlist; aggregate UTC day/hour labels are retained for trends. The disclosed current route, source, structured range, and browser timezone can accompany the question as navigation context. Reports name what they rank — model, provider, and tool identifiers are published product names and travel as recorded, and projects travel as their leaf name (`/home/you/work/alpha` → `alpha`) with a stable reference; anything shaped like a path, URL, or other local state is replaced with a process-scoped pseudonym instead. Cross-source costs remain separated by provenance. The assistant uses `requests` for outbound-attempt questions, keeps `messages` for transcript semantics, and must disclose Kimi trace/usage gaps and truncated evidence instead of interpreting unavailable values as zero.

Answers can carry figures. The lead analyst may write a ` ```chart ` block — a bar ranking, a column or stacked composition, a line or area trend, a donut share, or a heatmap — or a ` ```mermaid ` flowchart, sequence diagram, or pie, and the panel renders it as a titled figure with a hover tooltip, a data-table view, and a copy control. No charting or diagramming package is bundled: the specs are parsed, validated, and laid out by local pure modules and drawn as real SVG, so diagram text can never become markup and the dashboard still works offline. Every charted number has to come from a tool result in that turn, values the evidence does not establish are drawn as gaps rather than zeros, and a figure never replaces the prose disclosure of what is missing.

Completed conversations are saved locally with everything that produced them — tool inputs and outputs, specialist findings, per-turn provider token usage, timing, and the view the question was asked from — so a saved conversation restores exactly what was shown live. The conversation that was open comes back after a reload, and the panel's saved-conversations view searches them by name or model, groups them by when they were last used, and renames or deletes one or all of them. A question that fails or is stopped stays in the transcript with a retry. Assistant history lives in its own SQLite database and is never migrated: a database from a different schema version is rebuilt empty and the reset is logged.

Configure a provider in **Config → Assistant providers**, select a model — from the picker or by choosing any listed model on its provider card — and open the assistant from the top bar. The model can also be switched from the composer. Kimi prefers `OPENCODE_DASHBOARD_KIMI_API_KEY` (and optional `OPENCODE_DASHBOARD_KIMI_BASE_URL`) before reusing Kimi Code OAuth; MiniMax uses `OPENCODE_DASHBOARD_MINIMAX_API_KEY` before the existing OpenCode auth-store fallback. Custom keys are optional for unauthenticated local servers and are stored as plaintext in the hardened local settings DB; they are never returned by the API. A saved key follows a base URL edit only within the same scheme, host, and port: moving a provider to another host requires re-entering the key or clearing it, so a settings change cannot redirect the key to a different server. HTTP requires an explicit warning acknowledgement and is limited to loopback/private-LAN IP endpoints. The first-use disclosure is bound to the provider destination. A model switch at the same endpoint keeps consent; a provider or endpoint change renews it. A complete run is limited to 90 seconds by default; `OPENCODE_DASHBOARD_ASSISTANT_TIMEOUT` accepts `10s` through `5m`, with `OPENCODE_DASHBOARD_MINIMAX_TIMEOUT` retained as a deprecated fallback. See [the agent architecture, tool contracts, loop limits, and privacy model](docs/analytics-assistant.md).

## Prerequisites

| Requirement | Version | Notes |
|-------------|---------|-------|
| At least one source | — | OpenCode DB, Claude Code (`~/.claude`), Codex (`~/.codex`), Kimi Code (`~/.kimi-code`), Qwen Code (`~/.qwen`), or Antigravity (`~/.gemini/antigravity`) data on disk (the web app also starts with none) |
| Go | 1.26+ | Only required to build from source |
| Node.js | 22.12+ | Only required to build from source (frontend); CI pins 22.12.0 |

Released binaries need none of the build tooling — only source data on disk.

## Installation

### Quick install

Install the latest release binary:

```bash
curl -sSL https://raw.githubusercontent.com/Andres77872/opencode-dashboard/master/scripts/install.sh | bash
```

This fetches a **release binary** from GitHub Releases and installs it to `~/.local/bin`.

Verify:

```bash
opencode-dashboard version
```

### Installer environment overrides

These apply to `install.sh` only; see [Runtime environment
variables](#runtime-environment-variables) for the ones the dashboard itself
reads.

| Variable | Default | Purpose |
|----------|---------|---------|
| `VERSION` | `latest` | Pin to a specific release, e.g. `v0.1.12` |
| `NO_CHECKSUM` | `0` | Set to `1` to skip checksum verification |
| `CONFIGURE_PATH` | `0` | Set to `1` to append `~/.local/bin` to your shell rc (`.zshrc`/`.bashrc`/`.profile`) if it is not already on `PATH` |
| `NO_COLOR` | _unset_ | Set to disable colored output |

If `~/.local/bin` is not on your `PATH`, the installer prints the exact
`export` line and which shell rc file to add it to. It never edits your
dotfiles unless you opt in with `CONFIGURE_PATH=1`.

### Version comparison behavior

The installer compares the installed version with the target version:

- **Versions match** — skips install, exits cleanly
- **Versions differ** — installs the target version (including downgrades)

To install a specific version:

```bash
VERSION=v0.1.12 curl -sSL https://raw.githubusercontent.com/Andres77872/opencode-dashboard/master/scripts/install.sh | bash
```

### Updating

Once installed, upgrade in place with the built-in command — it runs the same
official installer for you:

```bash
opencode-dashboard update                 # update to the latest release
opencode-dashboard update --check         # report current vs latest, install nothing
opencode-dashboard update --version v0.1.20  # install a specific version
opencode-dashboard update --force         # reinstall even if already up to date
opencode-dashboard update --no-checksum   # skip release checksum verification
```

`update` prints the current and latest versions, then downloads and atomically
replaces the binary in `~/.local/bin` (safe to run even while another instance
is open). It is bash-only and supported on Linux and macOS.

### Build from source

```bash
git clone https://github.com/Andres77872/opencode-dashboard.git
cd opencode-dashboard
VERSION=v0.1.12 ./scripts/build.sh
cp build/opencode-dashboard ~/.local/bin/
```

## Usage

```
opencode-dashboard <command> [flags]

Commands:
  web        Run the local web dashboard and API server
  tui        Run the local terminal dashboard
  version    Print version and build metadata
  uninstall  Remove dashboard-owned local files
  update     Update to the latest release (or a specific version)
  claude-statusline  Claude Code statusline command that records Pro/Max
             rate limits for the dashboard quota view
```

### Web dashboard

```bash
opencode-dashboard web                          # Default port 7450, OpenCode source
opencode-dashboard web --port 9090              # Custom port
opencode-dashboard web --host 0.0.0.0 --no-open  # Access from other LAN devices
opencode-dashboard web --source codex           # Start on a different source
opencode-dashboard web --db /path/to/db         # Explicit OpenCode DB path
opencode-dashboard web --channel beta           # Channel-specific OpenCode DB
opencode-dashboard web --claude-home ~/.claude  # Explicit Claude Code home
opencode-dashboard web --codex-home ~/.codex    # Explicit Codex home
opencode-dashboard web --kimi-home ~/.kimi-code # Explicit Kimi Code home
opencode-dashboard web --antigravity-home ~/.gemini/antigravity # Explicit Antigravity home
opencode-dashboard web --qwen-home ~/.qwen      # Explicit Qwen Code home
opencode-dashboard web --pi-home ~/.pi/agent    # Explicit Pi agent directory
opencode-dashboard web --pi-session-dir ~/pi-sessions # Explicit Pi session directory
opencode-dashboard web --cache-db /tmp/usage.db # Explicit dashboard cache
opencode-dashboard web --rebuild-cache          # Remove dashboard cache before start
opencode-dashboard web --no-cache               # Start without dashboard cache
opencode-dashboard web --no-open                # Don't auto-open the browser
```

While the page is open and visible, usage and quotas refresh every 60 seconds.
The switch at the bottom of the sidebar turns that off, and the choice is kept
in the browser. The refresh also waits while a drawer or dialog is open, in a
session's detail, in Config, and while a source is being indexed.

Gaps in the usage records are summarized in one line above the figures, with the
detail per source behind **Details**. The line turns amber when a source has no
usage for 1% or more of its requests.

To access the dashboard from another device on the same network, run
`opencode-dashboard web --host 0.0.0.0 --no-open` and open one of the printed
`network:` URLs, for example `http://192.168.1.20:7450`. Use the server's LAN
address on the other device. `--host 192.168.1.20` binds only that interface;
`--host ::` enables an IPv6 wildcard listener. The default remains `127.0.0.1`.
If needed, allow the selected TCP port through your firewall for your local
network. The dashboard has no authentication: anyone who can reach it can read
dashboard data and use its settings and assistant, so use LAN mode on a trusted
network.

The server answers only requests addressed to an IP address, `localhost`, the
`--host` name, or (in `0.0.0.0`/`::` mode) the machine's own hostname and
`<hostname>.local`. Any other `Host` header gets `403`, which blocks DNS
rebinding: a web page that re-points its own domain at `127.0.0.1` can no
longer read or change the dashboard. To reach the dashboard through another
name, such as a reverse proxy, list it with `--allowed-hosts`, for example
`--allowed-hosts dash.example.com`.

### TUI dashboard

```bash
opencode-dashboard tui                       # Interactive terminal UI
opencode-dashboard tui --source claude_code  # Start on Claude Code
opencode-dashboard tui --source kimi_code    # Start on Kimi Code
opencode-dashboard tui --source qwen_code    # Start on Qwen Code
opencode-dashboard tui --source pi           # Start on Pi
opencode-dashboard tui --channel latest      # Channel-specific OpenCode DB
opencode-dashboard tui --rebuild-cache       # Remove dashboard cache before start
opencode-dashboard tui --no-cache            # Start without dashboard cache
```

The TUI refreshes usage, trends and quotas every 60 seconds. It sets the terminal's default text and background colors while it runs, so it reads the same on light and dark themes, and restores yours on exit. It has no drill-downs, transcripts, or configuration previews — those live in the web dashboard, and `Enter` on a row says so. Both front ends are built on the same data layer (the source registry behind `/api/v1` and the quota service behind `/api/v1/quotas`), opened by the same startup code, so the same flags, sources, cache, and source switches apply to both.

On first launch, the terminal displays indexing progress for pending sources. Overview labels totals as partial until all indexes are available. Each source appears automatically, even if you pause periodic refresh with `a`. With `--no-cache` the terminal reads directly from the sources. If you disable the selected source in the web dashboard, the next refresh selects an available source and resets the session list to page one.

| Tab | Shows |
|-----|-------|
| `1` Overview | All sources together: headline totals, a per-source table, the busiest quota window per provider, an activity sparkline, the token mix, and the leading models, projects, and tools |
| `2` Daily | One bar per day or hour for the chosen metric, with the selected bucket's totals |
| `3` Projects, `4` Tools, `5` Models | A filterable, sortable table with headline totals |
| `6` Sessions | The same table, one server-side page at a time |
| `7` Quotas | Each provider's plan, state, usage windows with reset times, and setup help when it is not configured |

Key bindings:

| Keys | Action |
|------|--------|
| `1`–`7` | Jump to tab |
| `←`/`→`, `h`/`l`, `[`/`]` | Previous / next tab |
| `S` | Switch data source |
| `T` | Open the time-range picker (presets or a custom range) |
| `r` | Refresh now |
| `a` | Turn the 60-second auto-refresh on or off |
| `↑`/`↓`, `k`/`j`, `g`/`G` | Move rows or days, scroll Quotas / jump to top or bottom |
| `/` | Filter the current table |
| `s` | Cycle the current table's sort |
| `n` / `p`, `PgDn` / `PgUp` | Next / previous page of Sessions |
| `t` | Cycle the Daily metric |
| `?` | Show the key reference |
| `q`, `Ctrl+C` | Quit |

The layout adapts to the terminal: columns appear as width allows, the tab bar collapses to one row on a terminal narrower than 80 columns or shorter than 30 rows, and anything under 60×14 shows a "terminal too small" message instead of a broken frame.

Every view honors a global time range. Presets:

- **Rolling hours** — `1h`, `6h`, `12h`, `24h`, `72h`
- **Calendar days** — `1d`, `7d` (default), `14d`, `30d`, `1y`
- **All** — `all`, from the earliest recorded activity
- **Custom** — an explicit `from`/`to` date range

Pick a range with `T` in the TUI or the period picker in the web UI; the web UI persists your source and range selections across views and reloads.

### Other commands

| Command | Description |
|---------|-------------|
| `opencode-dashboard version` | Print build info |
| `opencode-dashboard version --short` | Print just the version string |
| `opencode-dashboard update` | Update to the latest release |
| `opencode-dashboard update --check` | Report current vs latest, install nothing |
| `opencode-dashboard uninstall --dry-run` | Preview removal without deleting |
| `opencode-dashboard uninstall --force` | Skip the confirmation prompt |
| `opencode-dashboard claude-statusline --install` | Configure Claude Code's statusline to record Pro/Max rate limits for the [quota view](#quota-tracking) |

## Uninstall

opencode-dashboard has a built-in uninstall command that removes **dashboard-owned** files only:

```bash
opencode-dashboard uninstall --dry-run    # Preview what would be removed
opencode-dashboard uninstall --force      # Remove without confirmation
```

**Removed:**

| Target | Path | Condition |
|--------|------|-----------|
| Binary | `~/.local/bin/opencode-dashboard` | If not currently running |
| Data dir | `~/.local/share/opencode-dashboard` | If exists — the usage cache, pricing aliases, saved source switches, saved assistant conversations, and the Claude quota snapshot |
| Config dir | `~/.config/opencode-dashboard` | If exists |
| State dir | `~/.local/state/opencode-dashboard` | If exists |

Removing the data directory discards user-authored state that is **not**
rebuildable — pricing aliases, saved source switches, and saved assistant conversations. Use
`--dry-run` first if you want to keep them.

**Never removed:**

| Path | Reason |
|------|--------|
| `~/.local/share/opencode/`, `~/.config/opencode/` | OpenCode-owned data and config |
| `opencode*.db` | Channel databases |
| `~/.claude`, `~/.codex`, `~/.kimi-code`, `~/.qwen`, `~/.gemini/antigravity` | Provider-owned source data |

`uninstall` never edits `~/.claude/settings.json`, so a statusline entry
installed by `claude-statusline --install` stays behind. Remove that
`statusLine` block yourself if you uninstall the binary.

## API endpoints

The web command also serves a JSON API under `/api/v1`. Most endpoints accept a `?source=<id>` parameter (`opencode`, `claude_code`, `codex`, `kimi_code`, `qwen_code`, or `antigravity`; omitted values use the API compatibility default, `opencode`) and a time-range parameter — either `?period=<preset>` or an explicit `?from=YYYY-MM-DD&to=YYYY-MM-DD` (defaults to `7d`). The web client sends its startup-selected source explicitly.

| Endpoint | Description | Notable params |
|----------|-------------|----------------|
| `PUT /api/v1/sources/{id}` | Save source participation and return refreshed metadata | JSON body: `enabled` (boolean) |
| `GET /api/v1/sources` | Registered sources, availability, and capabilities | — |
| `GET /api/v1/overview` | Aggregate sessions, requests, transcript messages, tokens, cost, and optional Kimi request coverage for one source | `source`, period |
| `GET /api/v1/overview/all` | Cross-source merged additive totals (including requests); a lean all-model usage payload when `dimension=model` | period, `trend=true`, `top=<n>`, `dimension=source\|model` |
| `GET /api/v1/daily` | Time-series request/message/token/cost breakdown | `granularity=hour\|day`, `dimension=model\|tool\|project\|processing_mode` (last is Codex), period |
| `GET /api/v1/models` | Model usage statistics | `source`, period |
| `GET /api/v1/tools` | Tool invocation statistics | `source`, period |
| `GET /api/v1/projects` | Per-project aggregation | `source`, period |
| `GET /api/v1/projects/{id}` | Project detail | `page`, `limit`, period |
| `GET /api/v1/sessions` | Paginated session list | `page`, `limit` (≤100), `filter`, `project_id`, period |
| `GET /api/v1/sessions/{id}` | Session detail | `source` |
| `GET /api/v1/messages` | Paginated message list | `page`, `limit` (≤100), `sort`, period |
| `GET /api/v1/messages/{id}` | Message detail | `source` |
| `GET /api/v1/config` | Source configuration preview (redacted) | `source` |
| `GET /api/v1/cache` | Dashboard cache status: per-source readiness, freshness, and any running sync job | — |
| `POST /api/v1/cache/sync` | Start an incremental resync or a clear-and-rebuild | `source`, `mode=incremental\|rebuild` (default `incremental`); `rebuild` ignores `source` and always rebuilds every source |
| `GET /api/v1/pricing/aliases` | [Pricing aliases](#pricing-aliases) for one source, plus every source's catalog and the models this source has observed | `source` |
| `POST /api/v1/pricing/aliases` | Create or replace one alias | JSON body: `source_id`, `provider_id`, `model_id`, `target_model_id`, optional `target_source_id` |
| `DELETE /api/v1/pricing/aliases` | Remove one alias | `source`, `provider`, `model` |
| `GET /api/v1/quotas` | Provider quota (Codex / Claude Code / Kimi Code / MiniMax), including Kimi Extra Usage when available | — |
| `GET /api/v1/assistant/status` | Active provider/model/context, revision, destination consent metadata, and specialist roster | — |
| `GET`/`POST /api/v1/assistant/providers` | List providers or create a custom OpenAI-compatible provider | provider definition on create |
| `PATCH`/`DELETE /api/v1/assistant/providers/{id}` | Update or remove a custom provider | safe provider fields only |
| `POST /api/v1/assistant/providers/{id}/models/refresh` | Refresh authenticated model discovery without erasing a last-good catalog | — |
| `PUT /api/v1/assistant/providers/{id}/models` | Add/update an exact manual model and context limit | model ID and context limit |
| `PUT /api/v1/assistant/selection` | Change the global provider/model used by the next turn | provider and model IDs |
| `POST /api/v1/assistant/chat` | Run the backend report-agent loop | bounded user/assistant history |
| `POST /api/v1/assistant/chat/stream` | Stream assistant text plus privacy-safe round, tool, and specialist lifecycle events (NDJSON) | bounded user/assistant history |
| `GET /api/v1/assistant/sessions` | List saved conversations with their totals | — |
| `GET /api/v1/assistant/sessions/{id}` | Restore one conversation with its tool calls, specialist runs, and usage | — |
| `PATCH /api/v1/assistant/sessions/{id}` | Rename a saved conversation | `title` |
| `DELETE /api/v1/assistant/sessions/{id}` | Delete a saved conversation | — |
| `DELETE /api/v1/assistant/sessions` | Delete every saved conversation | — |
| `GET /api/v1/version` | Build info | — |
| `GET /health` | Health check | — |

The base `/overview/all?trend=true` response powers the source-grouped Usage
charts and deliberately leaves `top_models` empty, avoiding a model-ranking
scan during cold load. `/overview/all?dimension=model&trend=true` is
intentionally lean and returns only complete, source-tagged `model_usage`
totals plus `model_trend` rows and per-source errors. The web client requests
that payload lazily when Model is selected, reuses it for the Top Models card,
and does not repeat the overview, project, or tool scans.

## Analytics surfaces

The web dashboard has seven surfaces:

| Surface | Description |
|---------|-------------|
| Overview | Combined sessions, requests, transcript messages, and tokens plus cross-source Usage charts switchable between source and model |
| Daily | Request/message time series, auto hour/day granularity, with per-dimension breakdowns and transcript history |
| Models | Usage by model and provider |
| Tools | Tool invocation counts and patterns |
| Projects | Per-project aggregation, with project detail drill-down |
| Sessions | Paginated browser with session detail |
| Config | Data sources, a redacted configuration preview for the selected source, pricing aliases, and assistant providers |

Sessions and daily entries drill down into individual messages.

The TUI covers Overview, Daily, Projects, Tools, Models, and Sessions as summary tables, plus a Quotas tab, from the same data. Everything that audits rather than monitors is web-only by design: message and session drill-downs, project detail, request accounting, the Config surface with its [pricing-alias editor](#pricing-aliases), and the optional [analytics assistant](#analytics-assistant-web-only). The TUI never constructs an outbound LLM client; its only network use is the provider quota lookup (Kimi Code and MiniMax, when configured) that the web dashboard makes too.

## Building from source

### Production build

```bash
VERSION=v0.1.12 ./scripts/build.sh
```

Build flow:

1. `npm ci` — install frontend dependencies
2. `npm run build` — `tsc` type-check + Vite build into `web/dist/`
3. Copy `web/dist/` to `internal/web/dist/` for embedding
4. `go build -tags embedassets` — single binary with the embedded SPA

The `embedassets` build tag is required for production builds. Without it the binary serves a placeholder page (the API still works).

### Development build

```bash
./scripts/dev.sh                 # Build frontend + embed + run on port 7450
./scripts/dev.sh --port 9090     # Custom port
./scripts/dev.sh --no-cache      # Skip cache during local development
```

For a fast frontend-only loop, run the Vite dev server, which serves on `:7451` and proxies `/api` and `/health` to a running `web` instance:

```bash
opencode-dashboard web --no-open   # API on :7450 in one terminal
cd web && npm run dev              # Vite dev server on :7451 in another
```

## Frontend

The web UI is a Vite + React 19 + TypeScript SPA built on **Vael**, an in-house component system: inline-style components under `web/src/components/vael`, CSS design tokens (`web/src/styles/tokens`), self-hosted fonts (Hanken Grotesk, JetBrains Mono), SVG icons drawn from a local path table, and pure-SVG charts — no Radix, Recharts, or icon libraries. Tailwind CSS v4 is loaded for layout utilities alongside the tokens; the only other runtime UI dependencies are `react-router-dom` and `react-day-picker`/`date-fns`, used by the custom-range period picker. The compiled assets are embedded into the Go binary at build time.

See [`web/README.md`](web/README.md) for the frontend's layout, scripts, tests, and conventions.

## Project structure

```
opencode-dashboard/
├── cmd/opencode-dashboard/          # CLI entry point, source wiring, cache runtime
│   ├── main.go
│   └── claude_statusline.go         # claude-statusline subcommand
├── internal/
│   ├── config/                      # XDG paths, DB/channel + source-home resolution
│   ├── cache/                       # Dashboard-owned SQLite aggregate cache
│   ├── chatstore/                   # Saved analytics-assistant conversations
│   ├── pricingalias/                # Durable user-authored pricing aliases
│   ├── analyticsagent/              # Provider-neutral report agent, transports, tools, specialists
│   ├── quota/                       # Codex / Claude / Kimi / MiniMax quota collectors
│   ├── store/                       # SQLite read-only store (OpenCode)
│   ├── source/                      # Source registry + cross-source aggregate
│   │   ├── opencode/                # OpenCode (SQLite) source
│   │   ├── claudecode/              # Claude Code (JSONL) source
│   │   ├── codex/                   # Codex (JSONL) source
│   │   ├── kimicode/                # Kimi Code (state + wire JSONL) source
│   │   ├── antigravity/             # Antigravity SQLite/protobuf accounting + lazy transcripts
│   │   └── qwencode/                # Qwen Code (transcripts + token-usage JSONL) source
│   ├── stats/                       # Period, aggregation, and view domain types
│   ├── web/                         # HTTP server, API handlers, embedded SPA
│   ├── tui/                         # Bubble Tea terminal UI
│   ├── update/                      # Self-update via the official installer
│   ├── uninstall/                   # Self-cleanup
│   └── version/                     # Build metadata
├── web/                             # Vite + React + Vael frontend
├── docs/
│   └── analytics-assistant.md       # Assistant architecture and privacy model
├── scripts/
│   ├── build.sh                     # Production build (frontend + embed + binary)
│   ├── dev.sh                       # Dev build + run
│   └── install.sh                   # Curl-pipe installer
├── .goreleaser.yaml                 # Release configuration
├── go.mod                           # Go 1.26, pure-Go SQLite (CGO-free)
└── LICENSE                          # Apache 2.0
```

`web/` carries its own `go.mod` on purpose. It contains no Go code; the file
exists only to cut the subtree out of the root module, because an npm
dependency vendors a Go package that would otherwise be compiled by
`go build ./...` once `node_modules` exists.

## Development

```bash
go test ./...                        # Run all Go tests
go test -short -race ./...           # What CI runs
cd web && npm run lint               # Frontend lint
cd web && npm run build              # Type-check + frontend build
cd web && npm run test:source-state  # Frontend unit tests (node --test)
```

The frontend tests cover the pure logic in `web/src/lib` — source selection,
persisted preferences, formatting, request accounting, pricing aliases,
markdown/syntax rendering, chart-spec and diagram parsing with its layout
arithmetic, and assistant stream parsing. They run on Node's built-in test
runner, so no test framework is installed.

## Limitations

- **Read-only** — cannot modify any source database, transcript, or settings.
- **Cache refresh** — the window after the finality cutoff is read live from raw content on every read and merged, so recent activity is always current (one live pass is memoized for ~2s so the several aggregates behind a single page load share it). Hours older than the cutoff are treated as final and served from the cache; consolidation of newly finalized hours happens in the background every 30 minutes, or on a read once the last successful sync is over seven hours old, retried at most once a minute. Reads never block on it. To re-read full history — after correcting pricing, for example — use the rebuild action.
- **Release targets** — Linux and macOS on `amd64` and `arm64`, built CGO-free with embedded assets (see `.goreleaser.yaml`).

## License

Apache 2.0 — Copyright 2026 arz.ai
