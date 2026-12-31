package stats

import (
	"strings"
	"time"
)

type CacheStats struct {
	Read  int64 `json:"read"`
	Write int64 `json:"write"`
}

type CostStatus string

const (
	CostReported               CostStatus = "reported"
	CostComputed               CostStatus = "computed"
	CostApproximate            CostStatus = "approximate"
	CostEstimatedAPIEquivalent CostStatus = "estimated_api_equivalent"
	CostMixed                  CostStatus = "mixed"
	CostMissing                CostStatus = "missing"
)

// ProcessingMode is the locally requested processing tier associated with an
// assistant request. It is not a server-confirmed billing or serving tier.
type ProcessingMode string

const (
	ProcessingModeFast     ProcessingMode = "fast"
	ProcessingModeStandard ProcessingMode = "standard"
	ProcessingModeFlex     ProcessingMode = "flex"
	ProcessingModeUnknown  ProcessingMode = "unknown"
)

// RequestTrace describes whether a native assistant/API-request row came from
// an explicit outbound-request event or had to be inferred from persisted
// usage evidence in an older source format.
type RequestTrace string

const (
	RequestTraceObserved RequestTrace = "observed"
	RequestTraceInferred RequestTrace = "inferred"
)

// UsageStatus describes the strongest persisted usage evidence associated
// with an outbound request. Unavailable is intentionally distinct from a
// recorded zero: the source did not persist enough evidence to know its token
// or cost totals.
type UsageStatus string

const (
	UsageStatusRecorded    UsageStatus = "recorded"
	UsageStatusRecovered   UsageStatus = "recovered"
	UsageStatusUnavailable UsageStatus = "unavailable"
)

// UsageUnavailableReason classifies the strongest persisted evidence for why
// an observed outbound request has no persisted usage. It never implies that
// the request was not billable.
type UsageUnavailableReason string

const (
	UsageUnavailableCancelled   UsageUnavailableReason = "cancelled"
	UsageUnavailableInterrupted UsageUnavailableReason = "interrupted"
	UsageUnavailableFailed      UsageUnavailableReason = "failed"
	UsageUnavailableUnknown     UsageUnavailableReason = "unknown"
)

// UsageUnavailableReasons is a fixed-shape partition of unavailable usage.
// Fixed fields keep API and assistant output deterministic and prevent absent
// categories from being mistaken for unsupported dynamic keys.
type UsageUnavailableReasons struct {
	Cancelled   int64 `json:"cancelled"`
	Interrupted int64 `json:"interrupted"`
	Failed      int64 `json:"failed"`
	Unknown     int64 `json:"unknown"`
}

func (r UsageUnavailableReasons) Total() int64 {
	return r.Cancelled + r.Interrupted + r.Failed + r.Unknown
}

// NormalizeUsageUnavailableReasons fails closed: invalid counters and any
// unattributed remainder are represented as unknown, while corrupt excess
// attribution is discarded rather than overstating evidence.
func NormalizeUsageUnavailableReasons(unavailable int64, reasons UsageUnavailableReasons) UsageUnavailableReasons {
	if unavailable <= 0 {
		return UsageUnavailableReasons{}
	}
	if reasons.Cancelled < 0 || reasons.Interrupted < 0 || reasons.Failed < 0 || reasons.Unknown < 0 ||
		reasons.Total() > unavailable {
		return UsageUnavailableReasons{Unknown: unavailable}
	}
	reasons.Unknown += unavailable - reasons.Total()
	return reasons
}

// TraceCoverage summarizes how completely a source's persisted events expose
// outbound attempts for a requested window.
type TraceCoverage string

const (
	TraceCoverageComplete       TraceCoverage = "complete"
	TraceCoverageMixed          TraceCoverage = "mixed"
	TraceCoverageSuccessfulOnly TraceCoverage = "successful_only"
	TraceCoverageUnknown        TraceCoverage = "unknown"
)

// RequestAccounting is optional because most sources do not expose the event
// provenance needed to distinguish persisted usage from unavailable usage.
// Kimi Code populates it for overview and daily request totals.
type RequestAccounting struct {
	UsageRecorded           int64                   `json:"usage_recorded"`
	UsageRecovered          int64                   `json:"usage_recovered"`
	UsageUnavailable        int64                   `json:"usage_unavailable"`
	UsageUnavailableReasons UsageUnavailableReasons `json:"usage_unavailable_reasons"`
	TraceCoverage           TraceCoverage           `json:"trace_coverage"`
}

// NewRequestAccounting constructs the public accounting summary from the
// counters retained by the cache rollups. A nil result means no row in the
// population carried request-accounting metadata, so callers can omit the
// source-specific contract rather than imply unsupported precision.
func NewRequestAccounting(recorded, recovered, unavailable, observed, inferred, unknown int64) *RequestAccounting {
	return NewRequestAccountingWithReasons(
		recorded, recovered, unavailable, observed, inferred, unknown,
		UsageUnavailableReasons{},
	)
}

// NewRequestAccountingWithReasons constructs accounting with the persisted
// unavailable-reason partition used by Kimi and cache rollups.
func NewRequestAccountingWithReasons(
	recorded, recovered, unavailable, observed, inferred, unknown int64,
	reasons UsageUnavailableReasons,
) *RequestAccounting {
	hasUsageMetadata := recorded+recovered+unavailable > 0
	hasTraceMetadata := observed+inferred > 0
	if !hasUsageMetadata && !hasTraceMetadata {
		return nil
	}
	coverage := TraceCoverageUnknown
	switch {
	case observed > 0 && inferred == 0 && unknown == 0:
		coverage = TraceCoverageComplete
	case inferred > 0 && observed == 0 && unknown == 0:
		coverage = TraceCoverageSuccessfulOnly
	case observed > 0 || inferred > 0:
		coverage = TraceCoverageMixed
	}
	return &RequestAccounting{
		UsageRecorded:           recorded,
		UsageRecovered:          recovered,
		UsageUnavailable:        unavailable,
		UsageUnavailableReasons: NormalizeUsageUnavailableReasons(unavailable, reasons),
		TraceCoverage:           coverage,
	}
}

// MergeRequestAccounting combines summaries from disjoint populations, such
// as daily buckets or the consolidated and live sides of a cache window.
func MergeRequestAccounting(values ...*RequestAccounting) *RequestAccounting {
	var result RequestAccounting
	seen := false
	coverage := TraceCoverage("")
	for _, value := range values {
		if value == nil {
			continue
		}
		seen = true
		result.UsageRecorded += value.UsageRecorded
		result.UsageRecovered += value.UsageRecovered
		result.UsageUnavailable += value.UsageUnavailable
		normalized := NormalizeUsageUnavailableReasons(value.UsageUnavailable, value.UsageUnavailableReasons)
		result.UsageUnavailableReasons.Cancelled += normalized.Cancelled
		result.UsageUnavailableReasons.Interrupted += normalized.Interrupted
		result.UsageUnavailableReasons.Failed += normalized.Failed
		result.UsageUnavailableReasons.Unknown += normalized.Unknown
		if coverage == "" {
			coverage = value.TraceCoverage
		} else if coverage != value.TraceCoverage {
			coverage = TraceCoverageMixed
		}
		if value.TraceCoverage == TraceCoverageMixed {
			coverage = TraceCoverageMixed
		}
	}
	if !seen {
		return nil
	}
	if coverage == "" {
		coverage = TraceCoverageUnknown
	}
	result.UsageUnavailableReasons = NormalizeUsageUnavailableReasons(
		result.UsageUnavailable,
		result.UsageUnavailableReasons,
	)
	result.TraceCoverage = coverage
	return &result
}

type CostProvenance struct {
	Status            CostStatus `json:"status"`
	Currency          string     `json:"currency,omitempty"`
	PricingSnapshotID string     `json:"pricing_snapshot_id,omitempty"`
	PricingSource     string     `json:"pricing_source,omitempty"`
	MissingCount      int64      `json:"missing_count,omitempty"`
	ComputedCount     int64      `json:"computed_count,omitempty"`
	ReportedCount     int64      `json:"reported_count,omitempty"`
	// EstimatedCount is the part of ComputedCount that is an estimate rather
	// than spend. A mixed aggregate loses each request's own status, so this is
	// what still tells "estimates, some unpriced" from "billed, some unpriced".
	EstimatedCount int64  `json:"estimated_count,omitempty"`
	Note           string `json:"note,omitempty"`
}

// IsEstimate reports whether a single status means "not billed spend".
func (s CostStatus) IsEstimate() bool {
	return s == CostApproximate || s == CostEstimatedAPIEquivalent
}

type TruncationInfo struct {
	Truncated     bool  `json:"truncated,omitempty"`
	OriginalBytes int64 `json:"original_bytes,omitempty"`
	DisplayBytes  int64 `json:"display_bytes,omitempty"`
}

// NOTE: TokenStats uses nested cache: {read, write} for daily/model aggregate tokens.
type TokenStats struct {
	Input     int64      `json:"input"`
	Output    int64      `json:"output"`
	Reasoning int64      `json:"reasoning"`
	Cache     CacheStats `json:"cache"`
}

type OverviewStats struct {
	SourceID          string             `json:"source_id,omitempty"`
	Sessions          int64              `json:"sessions"`
	Messages          int64              `json:"messages"`
	Requests          int64              `json:"requests"`
	Cost              float64            `json:"cost"`
	Tokens            TokenStats         `json:"tokens"`
	CostPerDay        float64            `json:"cost_per_day"`
	Days              int                `json:"days"`
	CostStatus        CostStatus         `json:"cost_status,omitempty"`
	CostProvenance    *CostProvenance    `json:"cost_provenance,omitempty"`
	RequestAccounting *RequestAccounting `json:"request_accounting,omitempty"`
}

type DayStats struct {
	SourceID          string             `json:"source_id,omitempty"`
	Date              string             `json:"date"`
	Sessions          int64              `json:"sessions"`
	Messages          int64              `json:"messages"`
	Requests          int64              `json:"requests"`
	Cost              float64            `json:"cost"`
	Tokens            TokenStats         `json:"tokens"`
	CostStatus        CostStatus         `json:"cost_status,omitempty"`
	CostProvenance    *CostProvenance    `json:"cost_provenance,omitempty"`
	RequestAccounting *RequestAccounting `json:"request_accounting,omitempty"`
}

type Granularity string

const (
	GranularityDay  Granularity = "day"
	GranularityHour Granularity = "hour"
)

type DailyStats struct {
	SourceID          string             `json:"source_id,omitempty"`
	Days              []DayStats         `json:"days"`
	Granularity       Granularity        `json:"granularity"`
	CostStatus        CostStatus         `json:"cost_status,omitempty"`
	CostProvenance    *CostProvenance    `json:"cost_provenance,omitempty"`
	RequestAccounting *RequestAccounting `json:"request_accounting,omitempty"`
}

// DimensionDayStats represents a single day's data for a specific dimension value.
type DimensionDayStats struct {
	SourceID       string          `json:"source_id,omitempty"`
	Date           string          `json:"date"`
	Dimension      string          `json:"dimension_key"`
	Sessions       int64           `json:"sessions"`
	Messages       int64           `json:"messages"`
	Cost           float64         `json:"cost"`
	Tokens         TokenStats      `json:"tokens"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

// DailyDimensionStats is the response type for the dimension-grouped daily endpoint.
type DailyDimensionStats struct {
	SourceID       string              `json:"source_id,omitempty"`
	Days           []DimensionDayStats `json:"days"`
	Dimension      string              `json:"dimension"`
	Period         string              `json:"period"`
	Granularity    Granularity         `json:"granularity"`
	CostStatus     CostStatus          `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance     `json:"cost_provenance,omitempty"`
}

// NOTE: AvgTokenStats uses flat cache_read, cache_write for per-unit averages.
type AvgTokenStats struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	Reasoning  float64 `json:"reasoning"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
}

type ModelEntry struct {
	SourceID       string          `json:"source_id,omitempty"`
	ModelID        string          `json:"model_id"`
	ProviderID     string          `json:"provider_id"`
	Sessions       int64           `json:"sessions"`
	Messages       int64           `json:"messages"`
	Cost           float64         `json:"cost"`
	Tokens         TokenStats      `json:"tokens"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`

	// Added: nullable pointers with omitempty for backward-compatible API expansion
	AvgTokensPerMessage *AvgTokenStats `json:"avg_tokens_per_message,omitempty"`
	AvgTokensPerSession *AvgTokenStats `json:"avg_tokens_per_session,omitempty"`
}

type ModelStats struct {
	SourceID       string          `json:"source_id,omitempty"`
	Models         []ModelEntry    `json:"models"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

type ToolEntry struct {
	SourceID    string `json:"source_id,omitempty"`
	Name        string `json:"name"`
	Invocations int64  `json:"invocations"`
	Successes   int64  `json:"successes"`
	Failures    int64  `json:"failures"`
	Sessions    int64  `json:"sessions"`
}

type ToolStats struct {
	SourceID string      `json:"source_id,omitempty"`
	Tools    []ToolEntry `json:"tools"`
}

type ProjectEntry struct {
	SourceID       string          `json:"source_id,omitempty"`
	ProjectID      string          `json:"project_id"`
	ProjectName    string          `json:"project_name"`
	Sessions       int64           `json:"sessions"`
	Messages       int64           `json:"messages"`
	Cost           float64         `json:"cost"`
	Tokens         TokenStats      `json:"tokens"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

type ProjectStats struct {
	SourceID       string          `json:"source_id,omitempty"`
	Projects       []ProjectEntry  `json:"projects"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

// ProjectDetail is the response type for the project drilldown endpoint.
type ProjectDetail struct {
	SourceID       string          `json:"source_id,omitempty"`
	ProjectID      string          `json:"project_id"`
	ProjectName    string          `json:"project_name"`
	Worktree       string          `json:"worktree,omitempty"`
	Sessions       int64           `json:"sessions"`
	Messages       int64           `json:"messages"`
	Cost           float64         `json:"cost"`
	Tokens         TokenStats      `json:"tokens"`
	RecentSessions []SessionEntry  `json:"recent_sessions,omitempty"`
	TotalSessions  int64           `json:"total_sessions"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

type SessionEntry struct {
	SourceID       string          `json:"source_id,omitempty"`
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	ProjectID      string          `json:"project_id"`
	ProjectName    string          `json:"project_name"`
	TimeCreated    time.Time       `json:"time_created"`
	TimeUpdated    time.Time       `json:"time_updated"`
	MessageCount   int64           `json:"message_count"`
	Cost           float64         `json:"cost"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

type SessionList struct {
	SourceID       string          `json:"source_id,omitempty"`
	Sessions       []SessionEntry  `json:"sessions"`
	Total          int64           `json:"total"`
	Page           int             `json:"page"`
	PageSize       int             `json:"page_size"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

type SessionSortMode string

const (
	SessionSortNewest   SessionSortMode = "newest"
	SessionSortOldest   SessionSortMode = "oldest"
	SessionSortCost     SessionSortMode = "cost"
	SessionSortMessages SessionSortMode = "messages"
)

// ParseSessionSort maps a `sort` query value onto a SessionSortMode, falling
// back to newest-first for empty or unrecognized input.
func ParseSessionSort(s string) SessionSortMode {
	switch SessionSortMode(strings.TrimSpace(s)) {
	case SessionSortOldest:
		return SessionSortOldest
	case SessionSortCost:
		return SessionSortCost
	case SessionSortMessages:
		return SessionSortMessages
	default:
		return SessionSortNewest
	}
}

type SessionQuery struct {
	Page     int
	PageSize int
	// Filter is a case-insensitive substring match on title, project name,
	// or session id. Cached rows carry synthesized titles ("Session <id>"),
	// so title text is only matched in the recent live window; older sessions
	// match by project name or session id.
	Filter    string
	ProjectID string // exact project ID filter, empty = no filter
	Sort      SessionSortMode
	Period    string // preset from SupportedPeriodPresets — filters by message activity time
	From      string // ISO 8601 date "2006-01-02" for custom range
	To        string // ISO 8601 date "2006-01-02" for custom range (optional)

	// FromTime/ToTime are internal time-precision window bounds used by the
	// cache consolidation and gap-merge layers. Zero = unset. A non-zero
	// FromTime takes precedence over From/Period; a non-zero ToTime caps the
	// window end instead of To/now. Never populated from HTTP requests.
	FromTime time.Time
	ToTime   time.Time
}

// PeriodQuery carries either a preset period string OR explicit from/to dates.
// Exactly one mode should be active:
//   - Period != ""  → preset mode (from/to ignored)
//   - From != ""    → explicit range mode (Period ignored)
type PeriodQuery struct {
	Period string // exact preset from SupportedPeriodPresets
	From   string // ISO 8601 date "2006-01-02". When From is set, Period is ignored.
	To     string // ISO 8601 date "2006-01-02". Optional — empty = now in UTC.

	// Model/Provider restrict Overview, Daily, and Messages to assistant
	// messages attributed to one model (and optionally one provider). Only the
	// cache-backed read path honors them — sources without a consolidated
	// cache reject filtered requests. Filtered token totals are the
	// model-attributed token sums (the same accounting the Models endpoint
	// reports), not the display totals unfiltered Overview uses.
	Model    string
	Provider string

	// FromTime/ToTime are internal time-precision window bounds used by the
	// cache consolidation and gap-merge layers. Zero = unset. A non-zero
	// FromTime takes precedence over From/Period; a non-zero ToTime caps the
	// window end instead of To/now. Never populated from HTTP requests.
	FromTime time.Time
	ToTime   time.Time
}

// TimeBounds resolves the internal time-precision window. ok is true when
// FromTime is set, meaning the caller should use [from, to) directly instead
// of resolving Period/From/To strings. A zero ToTime resolves to now.
func (pq PeriodQuery) TimeBounds() (from, to time.Time, ok bool) {
	if pq.FromTime.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	to = pq.ToTime
	if to.IsZero() {
		to = time.Now().UTC()
	}
	return pq.FromTime.UTC(), to.UTC(), true
}

type MessageSortField string

const (
	MessageSortTime   MessageSortField = "time"
	MessageSortCost   MessageSortField = "cost"
	MessageSortTokens MessageSortField = "tokens"
	MessageSortModel  MessageSortField = "model"
	MessageSortRole   MessageSortField = "role"
)

type MessageSortDirection string

const (
	MessageSortAsc  MessageSortDirection = "asc"
	MessageSortDesc MessageSortDirection = "desc"
)

type MessageSort struct {
	Field     MessageSortField
	Direction MessageSortDirection
}

func (ms MessageSort) OrderByClause() string {
	dir := "DESC"
	if ms.Direction == MessageSortAsc {
		dir = "ASC"
	}

	switch ms.Field {
	case MessageSortCost:
		return "cost " + dir
	case MessageSortTokens:
		return "(COALESCE(JSON_EXTRACT(m.data, '$.tokens.input'), 0) + COALESCE(JSON_EXTRACT(m.data, '$.tokens.output'), 0) + COALESCE(JSON_EXTRACT(m.data, '$.tokens.reasoning'), 0) + COALESCE(JSON_EXTRACT(m.data, '$.tokens.cache.read'), 0) + COALESCE(JSON_EXTRACT(m.data, '$.tokens.cache.write'), 0)) " + dir
	case MessageSortModel:
		return "model_id " + dir
	case MessageSortRole:
		return "role " + dir
	default:
		return "m.time_created " + dir
	}
}

func ParseMessageSort(s string) MessageSort {
	if s == "" {
		return DefaultMessageSort()
	}

	parts := strings.SplitN(s, ":", 2)
	field := parseMessageSortField(parts[0])

	if len(parts) == 2 {
		switch parts[1] {
		case "asc":
			return MessageSort{Field: field, Direction: MessageSortAsc}
		case "desc":
			return MessageSort{Field: field, Direction: MessageSortDesc}
		}
	}

	return MessageSort{Field: field, Direction: defaultMessageSortDirection(field)}
}

func DefaultMessageSort() MessageSort {
	return MessageSort{Field: MessageSortTime, Direction: MessageSortDesc}
}

func defaultMessageSortDirection(f MessageSortField) MessageSortDirection {
	switch f {
	case MessageSortModel, MessageSortRole:
		return MessageSortAsc
	default:
		return MessageSortDesc
	}
}

func parseMessageSortField(s string) MessageSortField {
	switch s {
	case "cost":
		return MessageSortCost
	case "tokens":
		return MessageSortTokens
	case "model":
		return MessageSortModel
	case "role":
		return MessageSortRole
	case "time":
		return MessageSortTime
	default:
		return MessageSortTime
	}
}

type SessionMessage struct {
	SourceID               string                 `json:"source_id,omitempty"`
	ID                     string                 `json:"id"`
	Role                   string                 `json:"role"`
	TimeCreated            time.Time              `json:"time_created"`
	Cost                   float64                `json:"cost,omitempty"`
	Tokens                 *TokenStats            `json:"tokens,omitempty"`
	ModelID                string                 `json:"model_id,omitempty"`
	ProviderID             string                 `json:"provider_id,omitempty"`
	ServiceTier            string                 `json:"service_tier,omitempty"`
	ProcessingMode         ProcessingMode         `json:"processing_mode,omitempty"`
	Agent                  string                 `json:"agent,omitempty"`
	IsSubagent             bool                   `json:"is_subagent,omitempty"`
	CostStatus             CostStatus             `json:"cost_status,omitempty"`
	CostProvenance         *CostProvenance        `json:"cost_provenance,omitempty"`
	RequestTrace           RequestTrace           `json:"request_trace,omitempty"`
	UsageStatus            UsageStatus            `json:"usage_status,omitempty"`
	UsageUnavailableReason UsageUnavailableReason `json:"usage_unavailable_reason,omitempty"`
}

type SessionDetail struct {
	SourceID       string           `json:"source_id,omitempty"`
	ID             string           `json:"id"`
	Title          string           `json:"title"`
	ProjectID      string           `json:"project_id"`
	ProjectName    string           `json:"project_name"`
	Directory      string           `json:"directory"`
	TimeCreated    time.Time        `json:"time_created"`
	TimeUpdated    time.Time        `json:"time_updated"`
	Messages       []SessionMessage `json:"messages"`
	TotalCost      float64          `json:"total_cost"`
	TotalTokens    TokenStats       `json:"total_tokens"`
	MessageCount   int64            `json:"message_count"`
	CostStatus     CostStatus       `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance  `json:"cost_provenance,omitempty"`
}

// Config format identifiers reported in ConfigView.Format.
const (
	ConfigFormatJSON = "json"
	ConfigFormatTOML = "toml"
	ConfigFormatYAML = "yaml"
)

type ConfigView struct {
	SourceID   string         `json:"source_id,omitempty"`
	Path       string         `json:"path"`
	Exists     bool           `json:"exists"`
	Format     string         `json:"format,omitempty"`
	Content    map[string]any `json:"content,omitempty"`
	Raw        string         `json:"raw,omitempty"`
	ParseError string         `json:"parse_error,omitempty"`
	Redacted   bool           `json:"redacted,omitempty"`
	// MergedPaths lists, lowest precedence first, the files merged into
	// Content when it combines more than one; Path is the last of them.
	MergedPaths []string `json:"merged_paths,omitempty"`
}

type DateRange struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type Pagination struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
}

func DefaultPagination() Pagination {
	return Pagination{Page: 1, PageSize: 20}
}

func (p Pagination) Offset() int {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 {
		return 0
	}
	return (p.Page - 1) * p.PageSize
}

// MessageEntry represents a single message row in the requests history list.
type MessageEntry struct {
	SourceID               string                 `json:"source_id,omitempty"`
	ID                     string                 `json:"id"`
	SessionID              string                 `json:"session_id"`
	SessionTitle           string                 `json:"session_title"`
	Role                   string                 `json:"role"`
	TimeCreated            time.Time              `json:"time_created"`
	Cost                   float64                `json:"cost,omitempty"`
	Tokens                 *TokenStats            `json:"tokens,omitempty"`
	ModelID                string                 `json:"model_id,omitempty"`
	ProviderID             string                 `json:"provider_id,omitempty"`
	ServiceTier            string                 `json:"service_tier,omitempty"`
	ProcessingMode         ProcessingMode         `json:"processing_mode,omitempty"`
	CostStatus             CostStatus             `json:"cost_status,omitempty"`
	CostProvenance         *CostProvenance        `json:"cost_provenance,omitempty"`
	RequestTrace           RequestTrace           `json:"request_trace,omitempty"`
	UsageStatus            UsageStatus            `json:"usage_status,omitempty"`
	UsageUnavailableReason UsageUnavailableReason `json:"usage_unavailable_reason,omitempty"`

	// Agent names the subagent type (e.g. "Explore", "Plan") when this row comes
	// from a Claude Code subagent (Task tool) transcript. IsSubagent marks such
	// rows so the UI can attribute them while they still roll up into the parent
	// session totals.
	Agent      string `json:"agent,omitempty"`
	IsSubagent bool   `json:"is_subagent,omitempty"`

	// Claude Code interactions may fold multiple raw assistant/tool events into
	// one user-facing row. These additive counts make that folding discoverable
	// without exposing raw transcript events as separate dashboard messages.
	FoldedAssistantCalls int64 `json:"folded_assistant_calls,omitempty"`
	FoldedToolCalls      int64 `json:"folded_tool_calls,omitempty"`
	FoldedTokenUpdates   int64 `json:"folded_token_updates,omitempty"`
}

// MessageList is a paginated list of messages for a date range.
type MessageList struct {
	SourceID       string          `json:"source_id,omitempty"`
	Messages       []MessageEntry  `json:"messages"`
	Total          int64           `json:"total"`
	Page           int             `json:"page"`
	PageSize       int             `json:"page_size"`
	CostStatus     CostStatus      `json:"cost_status,omitempty"`
	CostProvenance *CostProvenance `json:"cost_provenance,omitempty"`
}

// MessagePart represents a single text or reasoning part from the part table.
type MessagePart struct {
	Type       string          `json:"type"` // "text" or "reasoning"
	Text       string          `json:"text"` // Actual content
	Truncation *TruncationInfo `json:"truncation,omitempty"`
	Redacted   bool            `json:"redacted,omitempty"`
}

type ToolTime struct {
	Start     int64 `json:"start,omitempty"`
	End       int64 `json:"end,omitempty"`
	Compacted int64 `json:"compacted,omitempty"`
}

type ToolState struct {
	Status     string                 `json:"status"` // pending, running, completed, error
	Input      map[string]interface{} `json:"input,omitempty"`
	Output     string                 `json:"output,omitempty"`
	Title      string                 `json:"title,omitempty"`
	Error      string                 `json:"error,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
	Time       *ToolTime              `json:"time,omitempty"`
	Truncation *TruncationInfo        `json:"truncation,omitempty"`
	Redacted   bool                   `json:"redacted,omitempty"`
}

type ToolPart struct {
	SourceID string    `json:"source_id,omitempty"`
	Type     string    `json:"type"` // always "tool"
	CallID   string    `json:"call_id"`
	Tool     string    `json:"tool"`
	State    ToolState `json:"state"`
}

type MessageContent struct {
	TextParts      []MessagePart `json:"text_parts"`
	ReasoningParts []MessagePart `json:"reasoning_parts"`
	ToolParts      []ToolPart    `json:"tool_parts"`
}

type MessageDetail struct {
	MessageEntry
	Content MessageContent `json:"content"`
}
