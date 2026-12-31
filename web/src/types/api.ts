export interface CacheStats {
  read: number
  write: number
}

export const SOURCE_ID_VALUES = ['opencode', 'claude_code', 'codex', 'kimi_code', 'qwen_code', 'antigravity', 'pi'] as const

export type SourceID = (typeof SOURCE_ID_VALUES)[number]

export const DEFAULT_SOURCE_ID: SourceID = 'opencode'

export function isSourceID(value: string | null): value is SourceID {
  return value !== null && SOURCE_ID_VALUES.includes(value as SourceID)
}

export interface SourceDiagnostics {
  status?: string
  reason?: string
  scanned_files?: number
  malformed_lines?: number
  unsupported_events?: number
}

export interface CostPolicy {
  status?: string
  currency?: string
  pricing_snapshot_id?: string
  pricing_source?: string
  note?: string
}

export interface PrivacyInfo {
  plaintext_transcripts?: boolean
  read_only?: boolean
  local_only?: boolean
  redaction?: boolean
  warnings?: string[]
}

export interface SourceInfo {
  enabled?: boolean
  id: SourceID
  label: string
  kind: 'sqlite' | 'jsonl' | string
  available: boolean
  default: boolean
  selected?: boolean
  path?: string
  path_source?: string
  read_only: boolean
  local_only: boolean
  capabilities: string[]
  /** Storage layout read when a source supports several (OpenCode 2: "opencode-v2"); absent for the original layout. */
  data_layout?: string
  warnings?: string[]
  diagnostics?: SourceDiagnostics
  cost_policy?: CostPolicy
  privacy?: PrivacyInfo
}

export interface SourceListResponse {
  sources_revision?: number
  default_source_id: SourceID
  startup_source_id?: SourceID
  sources: SourceInfo[]
}

export interface CacheSourceStatus {
  source_id: SourceID
  label: string
  available: boolean
  cached: boolean
  needs_sync: boolean
  status?: string
  reason?: string
  last_synced_ms?: number
  safe_cutoff_ms?: number
  fresh_through_ms?: number
  fill_attempt_ms?: number
  fill_error?: string
  recent_attempt_ms?: number
  recent_error?: string
}

export interface CacheStatusResponse {
  enabled: boolean
  path?: string
  source?: string
  active: boolean
  last_updated_ms?: number
  sources?: CacheSourceStatus[]
  sync?: CacheSyncStatus
}

export interface CacheSyncStatus {
  running: boolean
  status: string
  mode?: CacheSyncMode
  target?: string
  current_source_id?: string
  total: number
  completed: number
  current_phase?: string
  items_done?: number
  items_total?: number
  safe_cutoff_ms?: number
  started_at_ms?: number
  updated_at_ms?: number
  finished_at_ms?: number
  error?: string
  logs?: CacheLogEntry[]
}

export type CacheSyncMode = 'incremental' | 'rebuild'

export interface CacheLogEntry {
  time_ms: number
  level: 'info' | 'error' | string
  source_id?: SourceID | string
  message: string
}

export type CostStatus = 'reported' | 'computed' | 'approximate' | 'estimated_api_equivalent' | 'mixed' | 'missing'

export interface CostProvenance {
  status: CostStatus
  currency?: string
  pricing_snapshot_id?: string
  pricing_source?: string
  missing_count?: number
  computed_count?: number
  reported_count?: number
  /** The part of computed_count that is an estimate rather than billed spend. */
  estimated_count?: number
  note?: string
}

export interface TruncationInfo {
  truncated?: boolean
  original_bytes?: number
  display_bytes?: number
}

export interface SourceTagged {
  source_id?: SourceID
  cost_status?: CostStatus
  cost_provenance?: CostProvenance
}

export type RequestTrace = 'observed' | 'inferred'

export type UsageStatus = 'recorded' | 'recovered' | 'unavailable'

export type UsageUnavailableReason = 'cancelled' | 'interrupted' | 'failed' | 'unknown'

export type TraceCoverage = 'complete' | 'mixed' | 'successful_only' | 'unknown'

/** Kimi request/usage evidence. Missing usage means unknown tokens and cost, not zero. */
export interface RequestAccounting {
  usage_recorded: number
  usage_recovered: number
  usage_unavailable: number
  usage_unavailable_reasons: {
    cancelled: number
    interrupted: number
    failed: number
    unknown: number
  }
  trace_coverage: TraceCoverage
}

export interface TokenStats {
  input: number
  output: number
  reasoning: number
  cache: CacheStats
}

/** Codex processing mode requested by the local client and recorded in local telemetry. */
export type ProcessingMode = 'fast' | 'standard' | 'flex' | 'unknown'

export const DAILY_PERIOD_VALUES = ['1h', '6h', '12h', '24h', '72h', '1d', '7d', '14d', '30d', '1y', 'all'] as const

export type DailyPeriod = (typeof DAILY_PERIOD_VALUES)[number]

export type Granularity = 'day' | 'hour'

export type PeriodMode = 'preset' | 'custom'

export interface CustomPeriod {
  from: string // ISO 8601 "YYYY-MM-DD"
  to?: string // ISO 8601 "YYYY-MM-DD", optional — defaults to now
}

export function isDailyPeriod(value: string | null): value is DailyPeriod {
  return value !== null && DAILY_PERIOD_VALUES.includes(value as DailyPeriod)
}

// Validates that a string is a valid YYYY-MM-DD date.
// Uses regex + roundtrip to catch rollover dates (e.g., "2026-02-31" → "2026-03-03").
function isValidISODate(dateStr: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(dateStr)) return false
  const [y, m, d] = dateStr.split('-').map(Number)
  const parsed = new Date(Date.UTC(y, m - 1, d))
  if (isNaN(parsed.getTime())) return false
  const uy = parsed.getUTCFullYear()
  const um = String(parsed.getUTCMonth() + 1).padStart(2, '0')
  const ud = String(parsed.getUTCDate()).padStart(2, '0')
  return `${uy}-${um}-${ud}` === dateStr
}

export function isValidCustomRange(from: string, to?: string): boolean {
  if (!isValidISODate(from)) return false

  if (to !== undefined) {
    if (!isValidISODate(to)) return false
    return from <= to
  }

  return true
}

export interface DayStats extends SourceTagged {
  date: string
  sessions: number
  messages: number
  /** Outbound assistant/API attempts; excludes user prompts. */
  requests: number
  cost: number
  tokens: TokenStats
  /** Present for Kimi aggregates when the wire logs expose request coverage. */
  request_accounting?: RequestAccounting
}

export interface DailyStats extends SourceTagged {
  days: DayStats[]
  granularity: Granularity
  /** Present for Kimi aggregates when the wire logs expose request coverage. */
  request_accounting?: RequestAccounting
}

export interface AvgTokenStats {
  input: number
  output: number
  reasoning: number
  cache_read: number
  cache_write: number
}

export interface ModelEntry extends SourceTagged {
  model_id: string
  provider_id: string
  sessions: number
  messages: number
  cost: number
  tokens: TokenStats
  avg_tokens_per_message?: AvgTokenStats
  avg_tokens_per_session?: AvgTokenStats
}

export interface ModelStats extends SourceTagged {
  models: ModelEntry[]
}

export interface ToolEntry {
  source_id?: SourceID
  name: string
  invocations: number
  successes: number
  failures: number
  sessions: number
}

export interface ToolStats {
  source_id?: SourceID
  tools: ToolEntry[]
}

export interface ProjectEntry extends SourceTagged {
  project_id: string
  project_name: string
  sessions: number
  messages: number
  cost: number
  tokens: TokenStats
}

export interface ProjectStats extends SourceTagged {
  projects: ProjectEntry[]
}

export interface DimensionDayStats extends SourceTagged {
  date: string
  dimension_key: string
  /** Present when a dimension needs provider-level disambiguation. */
  provider_id?: string
  sessions: number
  messages: number
  cost: number
  tokens: TokenStats
}

export interface DailyDimensionStats extends SourceTagged {
  days: DimensionDayStats[]
  dimension: string
  period: string
  granularity: Granularity
}

export interface ProjectDetail extends SourceTagged {
  project_id: string
  project_name: string
  worktree?: string
  sessions: number
  messages: number
  cost: number
  tokens: TokenStats
  recent_sessions?: SessionEntry[]
  total_sessions: number
}

export type ConfigFormat = 'json' | 'toml' | 'yaml'

export interface ConfigStats {
  source_id?: SourceID
  path: string
  exists: boolean
  /** Detected on-disk format of the config file. Absent on legacy payloads. */
  format?: ConfigFormat
  content?: Record<string, unknown>
  /** Redacted original file text (preserves formatting/comments). */
  raw?: string
  /** Set when the file exists but structured parsing failed. */
  parse_error?: string
  redacted?: boolean
  /** Files merged into content, lowest precedence first; path is the last. Absent for a single file. */
  merged_paths?: string[]
}

export interface SessionEntry extends SourceTagged {
  id: string
  title: string
  project_id: string
  project_name: string
  time_created: string
  time_updated: string
  message_count: number
  cost: number
}

export interface SessionList extends SourceTagged {
  sessions: SessionEntry[]
  total: number
  page: number
  page_size: number
}

/**
 * Accepted values of `GET /api/v1/sessions?sort=`.
 * Mirrors stats.SessionSortMode (internal/stats/types.go).
 */
export type SessionSortMode = 'newest' | 'oldest' | 'cost' | 'messages'

export interface SessionMessage extends SourceTagged {
  id: string
  role: string
  time_created: string
  cost?: number
  tokens?: TokenStats
  model_id?: string
  provider_id?: string
  agent?: string
  is_subagent?: boolean
  /** Raw protocol tier requested by the local Codex client (for example, priority). */
  service_tier?: string
  /** User-facing normalization of the locally requested service_tier. */
  processing_mode?: ProcessingMode
  /** Whether the request was directly traced or inferred from legacy usage evidence. */
  request_trace?: RequestTrace
  /** Provenance of this request's token/cost evidence. */
  usage_status?: UsageStatus
  /** Persisted evidence for why usage is unavailable; never a billing verdict. */
  usage_unavailable_reason?: UsageUnavailableReason
}

export interface SessionDetail extends SourceTagged {
  id: string
  title: string
  project_id: string
  project_name: string
  directory: string
  time_created: string
  time_updated: string
  messages: SessionMessage[]
  total_cost: number
  total_tokens: TokenStats
  message_count: number
}

export interface MessageEntry extends SourceTagged {
  id: string
  session_id: string
  session_title: string
  role: string
  time_created: string
  cost: number
  tokens?: TokenStats
  model_id?: string
  provider_id?: string
  agent?: string
  is_subagent?: boolean
  /** Raw protocol tier requested by the local Codex client (for example, priority). */
  service_tier?: string
  /** User-facing normalization of the locally requested service_tier. */
  processing_mode?: ProcessingMode
  /** Whether the request was directly traced or inferred from legacy usage evidence. */
  request_trace?: RequestTrace
  /** Provenance of this request's token/cost evidence. */
  usage_status?: UsageStatus
  /** Persisted evidence for why usage is unavailable; never a billing verdict. */
  usage_unavailable_reason?: UsageUnavailableReason
  folded_assistant_calls?: number
  folded_tool_calls?: number
  folded_token_updates?: number
}

export interface MessageList extends SourceTagged {
  messages: MessageEntry[]
  total: number
  page: number
  page_size: number
}

export interface MessagePart {
  type: 'text' | 'reasoning'
  text: string
  truncation?: TruncationInfo
  redacted?: boolean
}

export interface ToolTime {
  start?: number
  end?: number
  compacted?: number
}

export interface ToolState {
  status: 'pending' | 'running' | 'completed' | 'error'
  input?: Record<string, unknown>
  output?: string
  title?: string
  error?: string
  metadata?: Record<string, unknown>
  time?: ToolTime
  truncation?: TruncationInfo
  redacted?: boolean
}

export interface ToolPart {
  source_id?: SourceID
  type: 'tool'
  call_id: string
  tool: string
  state: ToolState
}

export interface MessageContent {
  text_parts: MessagePart[]
  reasoning_parts: MessagePart[]
  tool_parts: ToolPart[]
}

export interface MessageDetail extends MessageEntry {
  content: MessageContent
}

export interface OverviewStats extends SourceTagged {
  sessions: number
  messages: number
  /** Outbound assistant/API attempts; excludes user prompts. */
  requests: number
  cost: number
  tokens: TokenStats
  cost_per_day: number
  days: number
  /** Present for Kimi aggregates when the wire logs expose request coverage. */
  request_accounting?: RequestAccounting
}

// ── All-sources Overview (cross-source aggregate) ──────────────────
// Returned by GET /api/v1/overview/all. The Overview view merges every source;
// cost is shown only per source (sources[].overview.cost), never combined.

export interface SourceOverview {
  source_id: SourceID
  label?: string
  overview: OverviewStats
  message_share: number // 0..1
  token_share: number // 0..1
  messages_per_session: number
  tokens_per_message: AvgTokenStats
  trend?: DayStats[]
}

export interface SourceLoadError {
  source_id: SourceID
  message: string
}

export interface SourceDimensionError {
  source_id: SourceID
  dimension: 'models' | 'tools' | 'projects' | 'trend' | 'model_trend'
}

export interface AllSourcesOverview {
  total: OverviewStats
  sources: SourceOverview[]
  messages_per_session: number
  tokens_per_message: AvgTokenStats
  token_distribution: TokenStats
  /** Empty on the web source-grouped cold path; populated by the lazy model payload. */
  top_models: ModelEntry[]
  top_projects: ProjectEntry[]
  top_tools: ToolEntry[]
  errors?: SourceLoadError[]
  partial_errors?: SourceDimensionError[]
  /** Sources whose recent (post-cutoff) window failed its live read: their
   *  newest hours are served cache-only and may show as zero. */
  warnings?: SourceRecentWarning[]
}

export interface SourceRecentWarning {
  source_id: SourceID
  message: string
}

/** Lean response returned by GET /api/v1/overview/all?dimension=model. */
export interface AllSourcesModelUsage {
  model_usage: ModelEntry[]
  model_trend: DimensionDayStats[]
  errors?: SourceLoadError[]
  partial_errors?: SourceDimensionError[]
}

export type PricingResolutionKind =
  | 'exact'
  | 'native_alias'
  | 'fallback'
  | 'user_alias'
  | 'unpriced'
  | 'unknown'
  | 'unavailable'

export interface PricingRateSummary {
  input_per_million: number
  cached_input_per_million: number
  /** Absent for catalogs that bill cache writes at the normal input rate. */
  cache_write_per_million?: number
  output_per_million: number
  note?: string
}

export interface PricingCatalogModel {
  model_id: string
  display_name?: string
  rate: PricingRateSummary
  targetable: boolean
}

export interface PricingAliasCatalog {
  source_id: SourceID
  /** Human-readable source name, used to group targets in the picker. */
  source_label?: string
  snapshot_id?: string
  currency?: string
  note?: string
  models: PricingCatalogModel[]
}

/**
 * Lifecycle of a saved alias relative to the current pricing catalogs. A user
 * alias outranks native pricing, so no state makes one read-only; only a target
 * that no longer exists stops it applying.
 */
export type PricingAliasState =
  | 'active'
  | 'not_detected'
  | 'target_missing'
  | 'ineffective'

export interface PricingAlias {
  source_id: SourceID
  provider_id: string
  model_id: string
  /** Catalog the rate is read from; differs from source_id for a cross-source alias. */
  target_source_id: SourceID
  target_model_id: string
  created_ms: number
  updated_ms: number
  detected: boolean
  sessions: number
  messages: number
  tokens: TokenStats
  state: PricingAliasState
  state_reason: string
  /** Whether this alias currently supplies the model's pricing. */
  active: boolean
  /** False when the server would reject a new target for this alias. */
  editable: boolean
  /** Whether the saved target is still an exact priced catalog model. */
  target_valid: boolean
  /** Whether this alias displaced pricing the source would have resolved natively. */
  overrides_native: boolean
  resolution_kind?: PricingResolutionKind
}

/**
 * One provider/model pair the source has seen. Every observed model is listed,
 * including already-priced ones, because a user alias can re-point any of them.
 */
export interface PricingObservedModel {
  source_id: SourceID
  provider_id: string
  model_id: string
  sessions: number
  messages: number
  tokens: TokenStats
  resolution_kind: PricingResolutionKind
  resolution_reason: string
  resolution_note?: string
  /** Whether the model already has usable pricing without a user alias. */
  resolved: boolean
  aliasable: boolean
}

export interface PricingAliasesResponse {
  source_id: SourceID
  supported: boolean
  /** False when alias persistence is unavailable, making the view read-only. */
  writable: boolean
  /** Set when observed models could not be read; aliases still render. */
  observation_error?: string
  /** The selected source's own catalog, whose snapshot id and note describe it. */
  catalog: PricingAliasCatalog
  /** Every source's catalog, including the selected one; any may be targeted. */
  catalogs: PricingAliasCatalog[]
  aliases: PricingAlias[]
  observed_models: PricingObservedModel[]
}

export type PricingRepriceStatus = 'started' | 'queued' | 'disabled' | 'unavailable'

export interface PricingAliasMutationResponse extends PricingAliasesResponse {
  reprice: PricingRepriceStatus
  /** The change was saved, but the refreshed view could not be rebuilt. */
  refresh_error?: string
}

export interface PricingAliasMutationInput {
  source_id: SourceID
  provider_id: string
  model_id: string
  /** Omitted or equal to source_id means "price from this source's own catalog". */
  target_source_id: SourceID
  target_model_id: string
}

export interface PricingAliasDeleteInput {
  source_id: SourceID
  provider_id: string
  model_id: string
}

export interface ApiErrorResponse {
  error: string
  message: string
  code: number
  /** Failure class the assistant endpoints add, such as "authentication". */
  reason?: string
}

export type QuotaProviderID = 'codex' | 'claude_code' | 'kimi_code' | 'minimax'

export type QuotaStatus = 'ok' | 'stale' | 'unavailable'

export interface QuotaWindow {
  id: '5h' | 'weekly' | string
  label?: string
  used_percent: number
  resets_at?: number // epoch seconds
  window_minutes?: number
}

export interface QuotaExtraUsage {
  balance_cents: number
  total_cents: number
  monthly_charge_limit_enabled: boolean
  monthly_charge_limit_cents: number
  monthly_used_cents: number
  currency: string
}

export interface ProviderQuota {
  provider: QuotaProviderID
  source_id?: SourceID
  source_provider_id?: string
  label: string
  plan?: string
  windows?: QuotaWindow[]
  extra_usage?: QuotaExtraUsage
  as_of_ms?: number
  status: QuotaStatus
  reason?: string
  help?: string
}

export interface QuotasResponse {
  providers: ProviderQuota[]
  fetched_at_ms: number
}
