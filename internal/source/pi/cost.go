package pi

import (
	"context"
	"embed"
	"encoding/json"
	"math"
	"os"
	"sort"
	"strings"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

//go:embed pricing_snapshot.json
var defaultPricingFS embed.FS

const (
	piCostPolicyNote       = "Pi usage and costs are computed strictly from local session logs (provider-reported or Pi-computed USD token costs, with bundled snapshot and pricing-alias fallbacks). Subscription providers (such as openai-codex and google-ai-ultra) are labeled as API-equivalent estimates, not billed subscription spend; openai and xai OAuth logins may also draw from subscriptions."
	piSubscriptionCostNote = "API-equivalent estimate calculated from Pi log token pricing; subscription or token-plan usage is not billed per token."
	piComputedCostNote     = "USD token cost calculated by Pi at request time and recorded in the session log."
	piReportedCostNote     = "Cost reported by the upstream provider and recorded in the Pi session log."
)

// subscriptionProviders enumerates built-in Pi providers whose usage draws from
// a subscription, coding plan, or token plan rather than pay-per-token billing.
var subscriptionProviders = map[string]bool{
	"openai-codex":                  true,
	"google-ai-ultra":               true,
	"github-copilot":                true,
	"kimi-coding":                   true,
	"meta":                          true,
	"opencode-go":                   true,
	"zai":                           true,
	"zai-coding-cn":                 true,
	"qwen-token-plan":               true,
	"qwen-token-plan-cn":            true,
	"qwen-token-plan-individual":    true,
	"qwen-token-plan-individual-cn": true,
	"xiaomi-token-plan-ams":         true,
	"xiaomi-token-plan-sgp":         true,
	"xiaomi-token-plan-cn":          true,
}

func isSubscriptionProvider(providerID string) bool {
	return subscriptionProviders[strings.ToLower(strings.TrimSpace(providerID))]
}

type pricingSnapshot struct {
	ID             string                 `json:"id"`
	RetrievedAt    string                 `json:"retrieved_at"`
	Source         string                 `json:"source"`
	Currency       string                 `json:"currency"`
	Models         map[string]pricingRate `json:"models"`
	Aliases        map[string]string      `json:"aliases"`
	pricingAliases source.PricingAliasSnapshot
	pricingRates   source.PricingRateIndex
}

type pricingRate struct {
	DisplayName            string  `json:"display_name"`
	InputPerMillion        float64 `json:"input_per_million"`
	CachedInputPerMillion  float64 `json:"cached_input_per_million"`
	CacheWritePerMillion   float64 `json:"cache_write_per_million,omitempty"`
	CacheWrite1hPerMillion float64 `json:"cache_write_1h_per_million,omitempty"`
	OutputPerMillion       float64 `json:"output_per_million"`
	Note                   string  `json:"note,omitempty"`
}

func (r pricingRate) cacheWritePerMillion() float64 {
	if r.CacheWritePerMillion > 0 {
		return r.CacheWritePerMillion
	}
	return r.InputPerMillion
}

func (r pricingRate) cacheWrite1hPerMillion() float64 {
	if r.CacheWrite1hPerMillion > 0 {
		return r.CacheWrite1hPerMillion
	}
	if r.CacheWritePerMillion > 0 {
		return r.CacheWritePerMillion
	}
	return r.InputPerMillion
}

type pricingMatch struct {
	Rate             pricingRate
	CanonicalModelID string
	Kind             source.PricingResolutionKind
	TargetSourceID   source.SourceID
	OverridesNative  bool
}

func (m pricingMatch) foreign() bool {
	return m.TargetSourceID != "" && m.TargetSourceID != source.SourcePi
}

type costResult struct {
	Cost       float64
	Status     stats.CostStatus
	Provenance *stats.CostProvenance
}

type embeddedCost struct {
	Total             float64
	HasTotal          bool
	TotalFromProvider bool
	CacheWrite1h      int64
}

func defaultCurrency(p pricingSnapshot) string {
	if p.Currency != "" {
		return p.Currency
	}
	return "USD"
}

func (s *Source) loadPricing(ctx context.Context) pricingSnapshot {
	return s.bindPricingAliases(s.loadBasePricing(ctx))
}

// loadBasePricing returns the bundled snapshot with no alias state attached. It
// is the leaf that BasePricingCatalog and cross-source lookups read, so it must
// never touch the alias store or the catalog index.
func (s *Source) loadBasePricing(ctx context.Context) pricingSnapshot {
	s.mu.Lock()
	if s.pricing.ID != "" || s.pricingErr != nil {
		pricing := s.pricing
		s.mu.Unlock()
		return pricing
	}
	s.mu.Unlock()

	var content []byte
	var err error
	if s.opts.PricingSnapshotPath != "" {
		content, err = os.ReadFile(s.opts.PricingSnapshotPath)
	} else {
		content, err = defaultPricingFS.ReadFile("pricing_snapshot.json")
	}
	if err == nil && ctx != nil {
		err = ctx.Err()
	}
	var pricing pricingSnapshot
	if err == nil {
		err = json.Unmarshal(content, &pricing)
	}
	if pricing.Currency == "" {
		pricing.Currency = "USD"
	}

	s.mu.Lock()
	if err != nil {
		s.pricingErr = err
	} else {
		s.pricing = pricing
	}
	result := s.pricing
	s.mu.Unlock()
	return result
}

// bindPricingAliases attaches alias state outside s.mu to maintain a deadlock-
// free lock order across cross-source CatalogIndex lookups.
func (s *Source) bindPricingAliases(pricing pricingSnapshot) pricingSnapshot {
	aliases := source.CapturePricingAliases(s.pricingAliases, s.pricingRates, source.SourcePi)
	pricing.pricingAliases = aliases
	pricing.pricingRates = s.pricingRates
	pricing.ID = source.EffectivePricingSnapshotIDForAliases(pricing.ID, aliases)
	return pricing
}

func (s *Source) pricingSnapshotID(ctx context.Context) string {
	return s.loadPricing(ctx).ID
}

func usablePricingRate(rate pricingRate) bool {
	return rate.InputPerMillion > 0 && rate.OutputPerMillion > 0
}

func (p pricingSnapshot) nativePricing(model string) (pricingMatch, bool) {
	normalized := strings.TrimSpace(model)
	if normalized == "" {
		return pricingMatch{}, false
	}
	if rate, ok := p.Models[normalized]; ok {
		return pricingMatch{Rate: rate, CanonicalModelID: normalized, Kind: source.PricingResolutionExact}, true
	}
	if canonical, ok := p.Aliases[normalized]; ok {
		if rate, exists := p.Models[canonical]; exists {
			return pricingMatch{Rate: rate, CanonicalModelID: canonical, Kind: source.PricingResolutionNativeAlias}, true
		}
	}
	// Strip a single "provider/" prefix (e.g. OpenRouter's "anthropic/claude-sonnet-4-5").
	if idx := strings.IndexByte(normalized, '/'); idx > 0 && idx < len(normalized)-1 {
		leaf := normalized[idx+1:]
		if rate, ok := p.Models[leaf]; ok {
			return pricingMatch{Rate: rate, CanonicalModelID: leaf, Kind: source.PricingResolutionNativeAlias}, true
		}
		if canonical, ok := p.Aliases[leaf]; ok {
			if rate, exists := p.Models[canonical]; exists {
				return pricingMatch{Rate: rate, CanonicalModelID: canonical, Kind: source.PricingResolutionNativeAlias}, true
			}
		}
	}
	return pricingMatch{}, false
}

func (p pricingSnapshot) aliasPricing(providerID, model string) (pricingMatch, bool) {
	if p.pricingAliases == nil {
		return pricingMatch{}, false
	}
	target, ok := p.pricingAliases.ResolvePricingAlias(providerID, model)
	if !ok || target.ModelID == "" {
		return pricingMatch{}, false
	}
	if target.SourceID == "" || target.SourceID == source.SourcePi {
		rate, exact := p.Models[target.ModelID]
		if !exact || !usablePricingRate(rate) {
			return pricingMatch{}, false
		}
		return pricingMatch{
			Rate:             rate,
			CanonicalModelID: target.ModelID,
			Kind:             source.PricingResolutionUserAlias,
			TargetSourceID:   source.SourcePi,
		}, true
	}
	if p.pricingRates == nil {
		return pricingMatch{}, false
	}
	foreign, meta, found := p.pricingRates.LookupPricingRate(target.SourceID, target.ModelID)
	if !found || !source.UsablePricingRate(foreign.Rate) {
		return pricingMatch{}, false
	}
	if meta.Currency != defaultCurrency(p) {
		return pricingMatch{}, false
	}
	return pricingMatch{
		Rate:             foreignRate(foreign.Rate),
		CanonicalModelID: target.ModelID,
		Kind:             source.PricingResolutionUserAlias,
		TargetSourceID:   target.SourceID,
	}, true
}

func (p pricingSnapshot) resolve(providerID, model string) pricingMatch {
	native, nativeFound := p.nativePricing(model)
	nativeUsable := nativeFound && usablePricingRate(native.Rate)
	if alias, ok := p.aliasPricing(providerID, model); ok {
		alias.OverridesNative = nativeUsable
		return alias
	}
	if nativeUsable {
		return native
	}
	if len(p.Models) == 0 {
		return pricingMatch{Kind: source.PricingResolutionUnavailable}
	}
	if nativeFound {
		native.Kind = source.PricingResolutionUnpriced
		return native
	}
	return pricingMatch{Kind: source.PricingResolutionUnknown}
}

func foreignRate(summary source.PricingRateSummary) pricingRate {
	return pricingRate{
		InputPerMillion:       summary.InputPerMillion,
		CachedInputPerMillion: summary.CachedInputPerMillion,
		CacheWritePerMillion:  summary.CacheWritePerMillion,
		OutputPerMillion:      summary.OutputPerMillion,
	}
}

func crossSourceNote(match pricingMatch) string {
	return "priced from the " + string(match.TargetSourceID) + " catalog model " + match.CanonicalModelID +
		" by a user pricing alias; only input, cached input, cache write and output rates carry across catalogs"
}

func rateSummary(rate pricingRate) source.PricingRateSummary {
	return source.PricingRateSummary{
		InputPerMillion:       rate.InputPerMillion,
		CachedInputPerMillion: rate.CachedInputPerMillion,
		CacheWritePerMillion:  rate.CacheWritePerMillion,
		OutputPerMillion:      rate.OutputPerMillion,
		Note:                  rate.Note,
	}
}

func costFromRate(tokens stats.TokenStats, cacheWrite1h int64, rate pricingRate) float64 {
	longWrite := clamp64(cacheWrite1h, 0, tokens.Cache.Write)
	shortWrite := tokens.Cache.Write - longWrite
	return (float64(tokens.Input)*rate.InputPerMillion +
		float64(shortWrite)*rate.cacheWritePerMillion() +
		float64(longWrite)*rate.cacheWrite1hPerMillion() +
		float64(tokens.Cache.Read)*rate.CachedInputPerMillion +
		float64(tokens.Output+tokens.Reasoning)*rate.OutputPerMillion) / 1_000_000
}

// computeCost resolves per-request USD cost in finalized precedence order:
// 1. User pricing alias (own catalog or cross-source CatalogIndex)
// 2. Upstream provider-reported billed spend (usage.cost.totalFromProvider == true)
// 3. Embedded Pi-computed cost (usage.cost.total > 0)
// 4. Bundled static pricing_snapshot.json fallback (when embedded cost is 0)
// 5. Missing cost
func computeCost(providerID, modelID string, tokens stats.TokenStats, embedded embeddedCost, pricing pricingSnapshot) costResult {
	currency := defaultCurrency(pricing)
	subscription := isSubscriptionProvider(providerID)

	// 1. Explicit user pricing alias always wins.
	if alias, ok := pricing.aliasPricing(providerID, modelID); ok && usablePricingRate(alias.Rate) {
		status := stats.CostComputed
		note := "computed via user pricing alias"
		if subscription {
			status = stats.CostEstimatedAPIEquivalent
			note = piSubscriptionCostNote
		}
		if alias.foreign() {
			note += " (" + crossSourceNote(alias) + ")"
		}
		return costResult{
			Cost:   costFromRate(tokens, embedded.CacheWrite1h, alias.Rate),
			Status: status,
			Provenance: &stats.CostProvenance{
				Status:            status,
				Currency:          currency,
				PricingSnapshotID: pricing.ID,
				PricingSource:     pricing.Source,
				ComputedCount:     1,
				Note:              note,
			},
		}
	}

	// 2. Provider-reported billed amount recorded in the Pi log.
	if embedded.HasTotal && embedded.TotalFromProvider && !math.IsNaN(embedded.Total) && !math.IsInf(embedded.Total, 0) && embedded.Total >= 0 {
		return costResult{
			Cost:   embedded.Total,
			Status: stats.CostReported,
			Provenance: &stats.CostProvenance{
				Status:        stats.CostReported,
				Currency:      currency,
				ReportedCount: 1,
				Note:          piReportedCostNote,
			},
		}
	}

	// 3. Pi-computed cost recorded in the Pi log.
	if embedded.HasTotal && !math.IsNaN(embedded.Total) && !math.IsInf(embedded.Total, 0) && embedded.Total > 0 {
		status := stats.CostComputed
		note := piComputedCostNote
		if subscription {
			status = stats.CostEstimatedAPIEquivalent
			note = piSubscriptionCostNote
		}
		return costResult{
			Cost:   embedded.Total,
			Status: status,
			Provenance: &stats.CostProvenance{
				Status:        status,
				Currency:      currency,
				ComputedCount: 1,
				Note:          note,
			},
		}
	}

	// 4. Fallback to bundled static snapshot when embedded cost is 0 or absent.
	if match, found := pricing.nativePricing(modelID); found && usablePricingRate(match.Rate) {
		status := stats.CostComputed
		note := "computed from bundled Pi pricing snapshot fallback"
		if subscription {
			status = stats.CostEstimatedAPIEquivalent
			note = piSubscriptionCostNote
		}
		return costResult{
			Cost:   costFromRate(tokens, embedded.CacheWrite1h, match.Rate),
			Status: status,
			Provenance: &stats.CostProvenance{
				Status:            status,
				Currency:          currency,
				PricingSnapshotID: pricing.ID,
				PricingSource:     pricing.Source,
				ComputedCount:     1,
				Note:              note,
			},
		}
	}

	// 5. Missing cost.
	return missingCost(currency)
}

func missingCost(currency string) costResult {
	return costResult{
		Status: stats.CostMissing,
		Provenance: &stats.CostProvenance{
			Status:       stats.CostMissing,
			Currency:     currency,
			MissingCount: 1,
			Note:         "Pi cost is unknown because neither embedded log cost nor supported model pricing is available",
		},
	}
}

func (s *Source) PricingCatalog(ctx context.Context) source.PricingCatalog {
	return catalogFrom(s.loadPricing(ctx))
}

func (s *Source) BasePricingCatalog(ctx context.Context) source.PricingCatalog {
	return catalogFrom(s.loadBasePricing(ctx))
}

func catalogFrom(pricing pricingSnapshot) source.PricingCatalog {
	catalog := source.PricingCatalog{
		SourceID:   source.SourcePi,
		SnapshotID: pricing.ID,
		Currency:   defaultCurrency(pricing),
		Models:     []source.PricingCatalogModel{},
		Note:       piCostPolicyNote,
	}
	keys := make([]string, 0, len(pricing.Models))
	for modelID := range pricing.Models {
		keys = append(keys, modelID)
	}
	sort.Strings(keys)
	for _, modelID := range keys {
		rate := pricing.Models[modelID]
		catalog.Models = append(catalog.Models, source.PricingCatalogModel{
			ModelID:     modelID,
			DisplayName: rate.DisplayName,
			Rate:        rateSummary(rate),
		})
	}
	return catalog
}

func (s *Source) ResolvePricing(ctx context.Context, providerID, modelID string) source.PricingResolution {
	pricing := s.loadPricing(ctx)
	normalizedProvider := strings.TrimSpace(providerID)
	match := pricing.resolve(normalizedProvider, modelID)
	resolution := source.PricingResolution{
		SourceID:        source.SourcePi,
		TargetSourceID:  match.TargetSourceID,
		ProviderID:      normalizedProvider,
		ModelID:         modelID,
		TargetModelID:   match.CanonicalModelID,
		Kind:            match.Kind,
		OverridesNative: match.OverridesNative,
	}
	if usablePricingRate(match.Rate) {
		rate := rateSummary(match.Rate)
		resolution.Rate = &rate
	}
	if match.foreign() {
		resolution.Note = crossSourceNote(match)
	}
	return resolution
}

func aggregateCostProvenance(messages []*messageRecord) (float64, stats.TokenStats, stats.CostStatus, *stats.CostProvenance) {
	var totalCost float64
	var tokens stats.TokenStats
	prov := &stats.CostProvenance{Currency: "USD"}
	statuses := make(map[stats.CostStatus]bool)
	for _, msg := range messages {
		if msg.Entry.Role != "assistant" {
			continue
		}
		totalCost += msg.Entry.Cost
		if msg.Entry.Tokens != nil {
			tokens.Input += msg.Entry.Tokens.Input
			tokens.Output += msg.Entry.Tokens.Output
			tokens.Reasoning += msg.Entry.Tokens.Reasoning
			tokens.Cache.Read += msg.Entry.Tokens.Cache.Read
			tokens.Cache.Write += msg.Entry.Tokens.Cache.Write
		}
		status := msg.Entry.CostStatus
		if status == "" {
			status = stats.CostMissing
		}
		statuses[status] = true
		if status.IsEstimate() {
			prov.EstimatedCount++
		}
		if cp := msg.Entry.CostProvenance; cp != nil {
			prov.MissingCount += cp.MissingCount
			prov.ComputedCount += cp.ComputedCount
			prov.ReportedCount += cp.ReportedCount
			if prov.PricingSnapshotID == "" {
				prov.PricingSnapshotID = cp.PricingSnapshotID
			}
			if prov.PricingSource == "" {
				prov.PricingSource = cp.PricingSource
			}
			if cp.Currency != "" {
				prov.Currency = cp.Currency
			}
		} else {
			switch status {
			case stats.CostReported:
				prov.ReportedCount++
			case stats.CostMissing:
				prov.MissingCount++
			default:
				prov.ComputedCount++
			}
		}
	}
	if len(statuses) == 0 {
		return 0, tokens, "", nil
	}
	status := stats.CostMixed
	if len(statuses) == 1 {
		for only := range statuses {
			status = only
		}
	}
	prov.Status = status
	switch status {
	case stats.CostReported:
		prov.Note = piReportedCostNote
	case stats.CostComputed:
		prov.Note = piComputedCostNote
	case stats.CostEstimatedAPIEquivalent:
		prov.Note = piSubscriptionCostNote
	case stats.CostMissing:
		prov.Note = "Pi cost is unknown because neither embedded log cost nor supported model pricing is available"
	case stats.CostMixed:
		prov.Note = "aggregate mixes Pi provider-reported, Pi-computed, API-equivalent subscription, or missing costs"
	}
	return totalCost, tokens, status, prov
}

func cloneTokens(tokens *stats.TokenStats) *stats.TokenStats {
	if tokens == nil {
		return nil
	}
	copied := *tokens
	return &copied
}

func cloneProvenance(prov *stats.CostProvenance) *stats.CostProvenance {
	if prov == nil {
		return nil
	}
	copied := *prov
	return &copied
}
