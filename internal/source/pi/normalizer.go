package pi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

type snapshot struct {
	home        string
	sessionDir  string
	warnings    []string
	diagnostics source.SourceDiagnostics
	projectMap  map[string]*projectRecord
	sessionMap  map[string]*sessionRecord
	messageMap  map[string]*messageRecord
	ordered     []*messageRecord
}

type projectRecord struct {
	ID       string
	Name     string
	Worktree string
}

type sessionRecord struct {
	ID          string
	Title       string
	ProjectID   string
	ProjectName string
	Directory   string
	Created     time.Time
	Updated     time.Time
	Messages    []*messageRecord
}

type messageRecord struct {
	Entry          stats.MessageEntry
	TextParts      []stats.MessagePart
	ReasoningParts []stats.MessagePart
	ToolParts      []stats.ToolPart
	projectID      string
}

type toolRef struct {
	message *messageRecord
	index   int
}

type lineageInfo struct {
	root  string
	depth int
}

func normalizeSessions(home, sessionDir string, parsed []parsedSession, pricing pricingSnapshot, warnings []string, diag source.SourceDiagnostics) *snapshot {
	snap := &snapshot{
		home:        home,
		sessionDir:  sessionDir,
		warnings:    warnings,
		diagnostics: diag,
		projectMap:  make(map[string]*projectRecord),
		sessionMap:  make(map[string]*sessionRecord),
		messageMap:  make(map[string]*messageRecord),
		ordered:     make([]*messageRecord, 0),
	}
	if len(parsed) == 0 {
		return snap
	}

	// Build path index so parentSession references resolve cleanly across forks.
	byPath := make(map[string]int, len(parsed)*2)
	for i := range parsed {
		byPath[canonicalPathKey(parsed[i].File.Path)] = i
		if parsed[i].File.RealPath != "" {
			byPath[canonicalPathKey(parsed[i].File.RealPath)] = i
		}
	}

	lineages := make([]lineageInfo, len(parsed))
	for i := range parsed {
		lineages[i] = resolveLineage(i, parsed, byPath)
	}

	// Process parents before forks, and older sibling forks before younger ones.
	order := make([]int, len(parsed))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		la, lb := lineages[ia], lineages[ib]
		if la.root != lb.root {
			return la.root < lb.root
		}
		if la.depth != lb.depth {
			return la.depth < lb.depth
		}
		ta, tb := sessionHeaderTime(parsed[ia]), sessionHeaderTime(parsed[ib])
		if !ta.Equal(tb) {
			return ta.Before(tb)
		}
		if parsed[ia].Header.ID != parsed[ib].Header.ID {
			return parsed[ia].Header.ID < parsed[ib].Header.ID
		}
		return parsed[ia].File.Path < parsed[ib].File.Path
	})

	claimedEntries := make(map[string]map[string]bool)
	claimedResponses := make(map[string]map[string]bool)

	for _, idx := range order {
		ps := parsed[idx]
		lineage := lineages[idx]
		if claimedEntries[lineage.root] == nil {
			claimedEntries[lineage.root] = make(map[string]bool)
			claimedResponses[lineage.root] = make(map[string]bool)
		}
		normalizeOneSession(snap, ps, pricing, claimedEntries[lineage.root], claimedResponses[lineage.root])
	}

	// Sort each session's messages and the global ordered slice chronologically.
	for _, sess := range snap.sessionMap {
		sortMessageRecords(sess.Messages)
		if len(sess.Messages) > 0 {
			first := sess.Messages[0].Entry.TimeCreated
			last := sess.Messages[len(sess.Messages)-1].Entry.TimeCreated
			if sess.Created.IsZero() || first.Before(sess.Created) {
				sess.Created = first
			}
			if last.After(sess.Updated) {
				sess.Updated = last
			}
		}
		for _, msg := range sess.Messages {
			msg.Entry.SessionTitle = sess.Title
		}
	}
	sortMessageRecords(snap.ordered)
	return snap
}

func resolveLineage(idx int, parsed []parsedSession, byPath map[string]int) lineageInfo {
	curr := idx
	depth := 0
	visited := map[int]bool{idx: true}
	for {
		parent := strings.TrimSpace(parsed[curr].Header.ParentSession)
		if parent == "" {
			return lineageInfo{root: canonicalPathKey(parsed[curr].File.Path), depth: depth}
		}
		parentKey := canonicalPathKey(parent)
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			if next, ok := byPath[canonicalPathKey(resolved)]; ok {
				if visited[next] {
					return lineageInfo{root: canonicalPathKey(parsed[curr].File.Path), depth: depth}
				}
				visited[next] = true
				curr = next
				depth++
				continue
			}
		}
		if next, ok := byPath[parentKey]; ok {
			if visited[next] {
				return lineageInfo{root: canonicalPathKey(parsed[curr].File.Path), depth: depth}
			}
			visited[next] = true
			curr = next
			depth++
			continue
		}
		// Parent session file no longer exists on disk; all sibling forks of
		// this deleted parent share the same parentKey as their root lineage.
		return lineageInfo{root: parentKey, depth: depth + 1}
	}
}

func normalizeOneSession(
	snap *snapshot,
	ps parsedSession,
	pricing pricingSnapshot,
	claimedEntries map[string]bool,
	claimedResponses map[string]bool,
) {
	sessionID := ps.Header.ID
	if sessionID == "" {
		sessionID = fallbackSessionID(ps.File.Path)
	}
	isFork := strings.TrimSpace(ps.Header.ParentSession) != ""

	// Build tree index across ALL entries (including replayed ancestors) so
	// compaction / branch_summary can walk parentId to resolve active model.
	byID := make(map[string]int, len(ps.Entries))
	for i := range ps.Entries {
		if ps.Entries[i].ID != "" {
			byID[ps.Entries[i].ID] = i
		}
	}

	var explicitTitle string
	var fallbackPromptTitle string
	var emitted []*messageRecord
	toolRefs := make(map[string]toolRef)
	usedIDs := make(map[string]int)

	uniqueRowID := func(base string) string {
		if n := usedIDs[base]; n > 0 {
			usedIDs[base] = n + 1
			return fmt.Sprintf("%s#%d", base, n)
		}
		usedIDs[base] = 1
		return base
	}

	projectID, projectName, worktree := projectFromSession(ps)
	sessionCreated := sessionHeaderTime(ps)
	sessionUpdated := sessionCreated

	for i := range ps.Entries {
		entry := ps.Entries[i]
		if entry.Type == "session_info" && entry.SessionName != "" {
			explicitTitle = sanitizeTitle(entry.SessionName)
		}

		entryKey := replayEntryKey(entry)
		respKey := replayResponseKey(entry)
		replayed := isFork && ((entryKey != "" && claimedEntries[entryKey]) || (respKey != "" && claimedResponses[respKey]))
		if !replayed {
			if entryKey != "" {
				claimedEntries[entryKey] = true
			}
			if respKey != "" {
				claimedResponses[respKey] = true
			}
		}

		// Replayed ancestor entries are suppressed from totals, message lists,
		// and tool invocations so forks/clones never double-count parent work.
		if replayed {
			continue
		}

		entryTime := effectiveEntryTime(entry, sessionCreated, ps.File.ModTime)
		if entryTime.After(sessionUpdated) {
			sessionUpdated = entryTime
		}

		switch entry.Type {
		case "message":
			msg := entry.Message
			if msg == nil {
				continue
			}
			switch msg.Role {
			case "user":
				rec := normalizeUserMessage(sessionID, projectID, entry, msg, entryTime, uniqueRowID)
				if fallbackPromptTitle == "" {
					for _, part := range msg.TextParts {
						if t := sanitizeTitle(part); t != "" {
							fallbackPromptTitle = t
							break
						}
					}
				}
				emitted = append(emitted, rec)

			case "assistant":
				rec := normalizeAssistantMessage(sessionID, projectID, entry, msg, entryTime, pricing, uniqueRowID)
				for idx, part := range rec.ToolParts {
					if part.CallID != "" {
						toolRefs[part.CallID] = toolRef{message: rec, index: idx}
					}
				}
				emitted = append(emitted, rec)

			case "toolResult":
				applyToolResult(toolRefs, msg, entryTime)
				if msg.Usage != nil && hasPositiveUsageOrCost(msg.Usage) {
					parentProvider, _ := resolveAncestorModel(entry.ParentID, ps.Entries, byID)
					rec := normalizeToolResultUsage(sessionID, projectID, entry, msg, parentProvider, entryTime, pricing, uniqueRowID)
					emitted = append(emitted, rec)
				}

			case "system", "bashExecution", "custom":
				// System prompt deltas, direct user !cmd shell escapes, and
				// extension-injected context messages are omitted from LLM
				// request/message/tool metrics.
			}

		case "usage":
			if entry.EntryUsage == nil {
				continue
			}
			rec := normalizeUsageEntry(sessionID, projectID, entry, entryTime, pricing, uniqueRowID)
			emitted = append(emitted, rec)

		case "compaction", "branch_summary":
			if entry.EntryUsage == nil {
				continue
			}
			provider, model := resolveAncestorModel(entry.ParentID, ps.Entries, byID)
			rec := normalizeSummaryEntry(sessionID, projectID, entry, provider, model, entryTime, pricing, uniqueRowID)
			emitted = append(emitted, rec)
		}
	}

	// Omit empty fork/clone stubs (0 own non-replayed messages) so unused clones
	// never inflate session counts.
	if isFork && len(emitted) == 0 {
		return
	}

	title := explicitTitle
	if title == "" {
		title = fallbackPromptTitle
	}
	if title == "" {
		title = "Pi session"
	}

	project := snap.ensureProject(projectID, projectName, worktree)
	session := snap.ensureSession(sessionID, project, worktree, title, sessionCreated, sessionUpdated)
	for _, rec := range emitted {
		rec.Entry.SessionTitle = session.Title
		session.Messages = append(session.Messages, rec)
		snap.messageMap[rec.Entry.ID] = rec
		snap.ordered = append(snap.ordered, rec)
	}
}

func normalizeUserMessage(
	sessionID, projectID string,
	entry parsedEntry,
	msg *parsedMessage,
	ts time.Time,
	uniqueRowID func(string) string,
) *messageRecord {
	id := uniqueRowID(fmt.Sprintf("pi:%s:u:%s", sessionID, entryIDOrLine(entry)))
	parts := make([]stats.MessagePart, 0, len(msg.TextParts))
	for _, text := range msg.TextParts {
		parts = append(parts, redactAndTruncateMessagePart("text", text))
	}
	return &messageRecord{
		Entry: stats.MessageEntry{
			SourceID:    piSourceID,
			ID:          id,
			SessionID:   sessionID,
			Role:        "user",
			TimeCreated: ts,
		},
		TextParts: parts,
		projectID: projectID,
	}
}

func normalizeAssistantMessage(
	sessionID, projectID string,
	entry parsedEntry,
	msg *parsedMessage,
	ts time.Time,
	pricing pricingSnapshot,
	uniqueRowID func(string) string,
) *messageRecord {
	id := uniqueRowID(fmt.Sprintf("pi:%s:a:%s", sessionID, entryIDOrLine(entry)))
	providerID := msg.Provider
	modelID := msg.ResponseModel
	if modelID == "" {
		modelID = msg.Model
	}

	entryRow := stats.MessageEntry{
		SourceID:     piSourceID,
		ID:           id,
		SessionID:    sessionID,
		Role:         "assistant",
		TimeCreated:  ts,
		ModelID:      modelID,
		ProviderID:   providerID,
		RequestTrace: stats.RequestTraceObserved,
	}

	applyUsageAndCost(&entryRow, providerID, modelID, msg.Usage, msg.StopReason, pricing)

	textParts := make([]stats.MessagePart, 0, len(msg.TextParts)+1)
	for _, text := range msg.TextParts {
		textParts = append(textParts, redactAndTruncateMessagePart("text", text))
	}
	if len(textParts) == 0 && msg.ErrorMessage != "" {
		textParts = append(textParts, redactAndTruncateMessagePart("text", "Error: "+msg.ErrorMessage))
	}

	reasoningParts := make([]stats.MessagePart, 0, len(msg.ThinkingParts))
	for _, thinking := range msg.ThinkingParts {
		reasoningParts = append(reasoningParts, redactAndTruncateMessagePart("reasoning", thinking))
	}

	toolParts := make([]stats.ToolPart, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		input, trunc, redacted := redactToolInput(tc.Arguments)
		state := stats.ToolState{
			Status:     "pending",
			Title:      tc.Name,
			Input:      input,
			Truncation: trunc,
			Redacted:   redacted,
		}
		if tc.Namespace != "" {
			state.Metadata = map[string]any{"namespace": tc.Namespace}
		}
		toolParts = append(toolParts, stats.ToolPart{
			SourceID: piSourceID,
			Type:     "tool",
			CallID:   tc.ID,
			Tool:     tc.Name,
			State:    state,
		})
	}

	return &messageRecord{
		Entry:          entryRow,
		TextParts:      textParts,
		ReasoningParts: reasoningParts,
		ToolParts:      toolParts,
		projectID:      projectID,
	}
}

func normalizeUsageEntry(
	sessionID, projectID string,
	entry parsedEntry,
	ts time.Time,
	pricing pricingSnapshot,
	uniqueRowID func(string) string,
) *messageRecord {
	id := uniqueRowID(fmt.Sprintf("pi:%s:usage:%s", sessionID, entryIDOrLine(entry)))
	providerID := entry.UsageProvider
	modelID := entry.UsageModel
	isSubagent := entry.UsageKind != "" && entry.UsageKind != "cache_warm"
	entryRow := stats.MessageEntry{
		SourceID:     piSourceID,
		ID:           id,
		SessionID:    sessionID,
		Role:         "assistant",
		TimeCreated:  ts,
		ModelID:      modelID,
		ProviderID:   providerID,
		Agent:        entry.UsageKind,
		IsSubagent:   isSubagent,
		RequestTrace: stats.RequestTraceObserved,
	}
	applyUsageAndCost(&entryRow, providerID, modelID, entry.EntryUsage, "stop", pricing)

	var textParts []stats.MessagePart
	summary := "Usage entry"
	if entry.UsageKind != "" {
		summary = "Usage entry (" + entry.UsageKind + ")"
	}
	if entry.UsageNote != "" {
		summary += ": " + entry.UsageNote
	}
	textParts = append(textParts, redactAndTruncateMessagePart("text", summary))

	return &messageRecord{
		Entry:     entryRow,
		TextParts: textParts,
		projectID: projectID,
	}
}

func normalizeSummaryEntry(
	sessionID, projectID string,
	entry parsedEntry,
	providerID, modelID string,
	ts time.Time,
	pricing pricingSnapshot,
	uniqueRowID func(string) string,
) *messageRecord {
	prefix := "compact"
	agentLabel := "compaction"
	if entry.Type == "branch_summary" {
		prefix = "branch"
		agentLabel = "branch_summary"
	}
	if providerID == "" {
		providerID = "pi"
	}
	if modelID == "" {
		modelID = "unknown"
	}
	id := uniqueRowID(fmt.Sprintf("pi:%s:%s:%s", sessionID, prefix, entryIDOrLine(entry)))
	entryRow := stats.MessageEntry{
		SourceID:     piSourceID,
		ID:           id,
		SessionID:    sessionID,
		Role:         "assistant",
		TimeCreated:  ts,
		ModelID:      modelID,
		ProviderID:   providerID,
		Agent:        agentLabel,
		RequestTrace: stats.RequestTraceObserved,
	}
	applyUsageAndCost(&entryRow, providerID, modelID, entry.EntryUsage, "stop", pricing)

	var textParts []stats.MessagePart
	if entry.Summary != "" {
		textParts = append(textParts, redactAndTruncateMessagePart("text", entry.Summary))
	}

	return &messageRecord{
		Entry:     entryRow,
		TextParts: textParts,
		projectID: projectID,
	}
}

func normalizeToolResultUsage(
	sessionID, projectID string,
	entry parsedEntry,
	msg *parsedMessage,
	parentProvider string,
	ts time.Time,
	pricing pricingSnapshot,
	uniqueRowID func(string) string,
) *messageRecord {
	id := uniqueRowID(fmt.Sprintf("pi:%s:toolusage:%s", sessionID, entryIDOrLine(entry)))
	providerID, modelID := toolUsageModel(msg, parentProvider)
	entryRow := stats.MessageEntry{
		SourceID:     piSourceID,
		ID:           id,
		SessionID:    sessionID,
		Role:         "assistant",
		TimeCreated:  ts,
		ModelID:      modelID,
		ProviderID:   providerID,
		Agent:        msg.ToolName,
		IsSubagent:   true,
		RequestTrace: stats.RequestTraceObserved,
	}
	applyUsageAndCost(&entryRow, providerID, modelID, msg.Usage, "stop", pricing)

	return &messageRecord{
		Entry:     entryRow,
		TextParts: []stats.MessagePart{redactAndTruncateMessagePart("text", "Nested model usage from tool "+msg.ToolName)},
		projectID: projectID,
	}
}

func toolUsageModel(msg *parsedMessage, parentProvider string) (string, string) {
	providerID := ""
	modelID := ""
	if msg.Details != nil {
		if p, ok := msg.Details["provider"].(string); ok {
			providerID = strings.TrimSpace(p)
		}
		if m, ok := msg.Details["responseModel"].(string); ok && strings.TrimSpace(m) != "" {
			modelID = strings.TrimSpace(m)
		} else if m, ok := msg.Details["model"].(string); ok {
			modelID = strings.TrimSpace(m)
		}
	}
	if providerID == "" {
		providerID = parentProvider
	}
	if providerID == "" {
		providerID = "pi"
	}
	if modelID == "" {
		toolName := strings.TrimSpace(msg.ToolName)
		if toolName == "" {
			toolName = "nested"
		}
		modelID = "pi-tool/" + toolName
	}
	return providerID, modelID
}

func applyToolResult(toolRefs map[string]toolRef, msg *parsedMessage, entryTime time.Time) {
	ref, ok := toolRefs[msg.ToolCallID]
	if !ok || ref.message == nil || ref.index < 0 || ref.index >= len(ref.message.ToolParts) {
		return
	}
	part := &ref.message.ToolParts[ref.index]
	if msg.IsError {
		part.State.Status = "error"
	} else {
		part.State.Status = "completed"
	}
	combined := strings.Join(msg.TextParts, "\n")
	if combined != "" {
		outText, trunc, redacted := redactToolText(combined)
		if msg.IsError {
			part.State.Error = outText
		} else {
			part.State.Output = outText
		}
		part.State.Truncation = mergeTruncation(part.State.Truncation, trunc)
		part.State.Redacted = part.State.Redacted || redacted
	}
	endMS := entryTime.UnixMilli()
	if !msg.Timestamp.IsZero() {
		endMS = msg.Timestamp.UnixMilli()
	}
	if endMS > 0 && msg.DurationMS > 0 {
		startMS := endMS - msg.DurationMS
		if startMS < 0 {
			startMS = 0
		}
		part.State.Time = &stats.ToolTime{Start: startMS, End: endMS}
	}
	if msg.NestedCalls != nil {
		if part.State.Metadata == nil {
			part.State.Metadata = make(map[string]any)
		}
		part.State.Metadata["nested_call_count"] = len(msg.NestedCalls.Calls)
		part.State.Metadata["nested_complete"] = msg.NestedCalls.Complete
		if len(msg.NestedCalls.Calls) > 0 {
			names := make([]string, 0, len(msg.NestedCalls.Calls))
			for _, c := range msg.NestedCalls.Calls {
				label := c.Name
				if c.Status != "" {
					label += ":" + c.Status
				}
				names = append(names, label)
			}
			part.State.Metadata["nested_calls"] = names
		}
	}
}

func applyUsageAndCost(entry *stats.MessageEntry, providerID, modelID string, raw *parsedUsage, stopReason string, pricing pricingSnapshot) {
	if raw == nil {
		entry.UsageStatus = stats.UsageStatusUnavailable
		entry.UsageUnavailableReason = unavailableReasonForStop(stopReason)
		missing := missingCost(defaultCurrency(pricing))
		entry.CostStatus = missing.Status
		entry.CostProvenance = missing.Provenance
		return
	}

	input := max64(0, raw.Input)
	rawOutput := max64(0, raw.Output)
	// Pi includes reasoning tokens inside usage.output. Split them into
	// opencode-dashboard's strictly disjoint Output and Reasoning buckets.
	reasoning := clamp64(raw.Reasoning, 0, rawOutput)
	output := rawOutput - reasoning
	cacheRead := max64(0, raw.CacheRead)
	// Pi's cacheWrite1h is a subset of cacheWrite; never add it again.
	cacheWrite := max64(0, raw.CacheWrite)

	hasTokens := input > 0 || output > 0 || reasoning > 0 || cacheRead > 0 || cacheWrite > 0 || raw.TotalTokens > 0
	hasPositiveCost := raw.HasCostTotal && raw.CostTotal > 0

	if !hasTokens && !hasPositiveCost {
		entry.UsageStatus = stats.UsageStatusUnavailable
		entry.UsageUnavailableReason = unavailableReasonForStop(stopReason)
		missing := missingCost(defaultCurrency(pricing))
		entry.CostStatus = missing.Status
		entry.CostProvenance = missing.Provenance
		return
	}

	tokens := stats.TokenStats{
		Input:     input,
		Output:    output,
		Reasoning: reasoning,
		Cache: stats.CacheStats{
			Read:  cacheRead,
			Write: cacheWrite,
		},
	}
	entry.Tokens = &tokens
	entry.UsageStatus = stats.UsageStatusRecorded

	res := computeCost(providerID, modelID, tokens, embeddedCost{
		Total:             raw.CostTotal,
		HasTotal:          raw.HasCostTotal,
		TotalFromProvider: raw.HasTotalFromProv && raw.TotalFromProvider,
		CacheWrite1h:      raw.CacheWrite1h,
	}, pricing)
	entry.Cost = res.Cost
	entry.CostStatus = res.Status
	entry.CostProvenance = res.Provenance
}

func unavailableReasonForStop(stopReason string) stats.UsageUnavailableReason {
	switch strings.ToLower(strings.TrimSpace(stopReason)) {
	case "aborted":
		return stats.UsageUnavailableCancelled
	case "error":
		return stats.UsageUnavailableFailed
	case "deferred":
		return stats.UsageUnavailableInterrupted
	default:
		return stats.UsageUnavailableUnknown
	}
}

func hasPositiveUsageOrCost(raw *parsedUsage) bool {
	if raw == nil {
		return false
	}
	return raw.Input > 0 || raw.Output > 0 || raw.CacheRead > 0 || raw.CacheWrite > 0 ||
		raw.TotalTokens > 0 || (raw.HasCostTotal && raw.CostTotal > 0)
}

func resolveAncestorModel(startParentID string, entries []parsedEntry, byID map[string]int) (string, string) {
	curr := startParentID
	visited := make(map[string]bool)
	for curr != "" && !visited[curr] {
		visited[curr] = true
		idx, ok := byID[curr]
		if !ok {
			break
		}
		e := entries[idx]
		if e.Type == "model_change" && e.ModelID != "" {
			return e.ModelProvider, e.ModelID
		}
		if e.Type == "message" && e.Message != nil && e.Message.Role == "assistant" {
			model := e.Message.ResponseModel
			if model == "" {
				model = e.Message.Model
			}
			if model != "" {
				return e.Message.Provider, model
			}
		}
		curr = e.ParentID
	}
	return "", ""
}

func replayEntryKey(entry parsedEntry) string {
	if entry.ID == "" {
		return ""
	}
	return entry.Type + "|" + entry.ID + "|" + entry.RawTimestamp
}

func replayResponseKey(entry parsedEntry) string {
	if entry.Type != "message" || entry.Message == nil || entry.Message.Role != "assistant" || entry.Message.ResponseID == "" {
		return ""
	}
	return entry.Message.ResponseID
}

func projectFromSession(ps parsedSession) (string, string, string) {
	cwd := strings.TrimSpace(ps.Header.CWD)
	if cwd != "" {
		cleaned := filepath.Clean(cwd)
		sum := sha256.Sum256([]byte(cleaned))
		id := "pi-proj-" + hex.EncodeToString(sum[:6])
		name := filepath.Base(cleaned)
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = "root"
		}
		return id, name, redactDisplayPath(cleaned)
	}
	if ps.File.EncodedDirName != "" {
		sum := sha256.Sum256([]byte(ps.File.EncodedDirName))
		trimmed := strings.Trim(ps.File.EncodedDirName, "-")
		if trimmed == "" {
			trimmed = "unknown"
		}
		return "pi-proj-" + hex.EncodeToString(sum[:6]), trimmed, ""
	}
	return "pi-proj-unknown", "Unknown Project", ""
}

func sessionHeaderTime(ps parsedSession) time.Time {
	if !ps.Header.Timestamp.IsZero() {
		return ps.Header.Timestamp
	}
	return ps.File.ModTime
}

func effectiveEntryTime(entry parsedEntry, headerTime, fileModTime time.Time) time.Time {
	if !entry.Timestamp.IsZero() {
		return entry.Timestamp
	}
	if entry.Message != nil && !entry.Message.Timestamp.IsZero() {
		return entry.Message.Timestamp
	}
	if !headerTime.IsZero() {
		return headerTime
	}
	return fileModTime
}

func entryIDOrLine(entry parsedEntry) string {
	if entry.ID != "" {
		return entry.ID
	}
	return fmt.Sprintf("L%d", entry.LineIndex)
}

func canonicalPathKey(path string) string {
	return filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
}

func (s *snapshot) ensureProject(id, name, worktree string) *projectRecord {
	if existing, ok := s.projectMap[id]; ok {
		if existing.Worktree == "" && worktree != "" {
			existing.Worktree = worktree
		}
		return existing
	}
	rec := &projectRecord{ID: id, Name: name, Worktree: worktree}
	s.projectMap[id] = rec
	return rec
}

func (s *snapshot) ensureSession(id string, project *projectRecord, directory, title string, created, updated time.Time) *sessionRecord {
	if existing, ok := s.sessionMap[id]; ok {
		if created.Before(existing.Created) && !created.IsZero() {
			existing.Created = created
		}
		if updated.After(existing.Updated) {
			existing.Updated = updated
		}
		return existing
	}
	rec := &sessionRecord{
		ID:          id,
		Title:       title,
		ProjectID:   project.ID,
		ProjectName: project.Name,
		Directory:   directory,
		Created:     created,
		Updated:     updated,
		Messages:    make([]*messageRecord, 0),
	}
	s.sessionMap[id] = rec
	return rec
}

func sortMessageRecords(records []*messageRecord) {
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Entry.TimeCreated.Equal(records[j].Entry.TimeCreated) {
			return records[i].Entry.ID < records[j].Entry.ID
		}
		return records[i].Entry.TimeCreated.Before(records[j].Entry.TimeCreated)
	})
}

func mergeTruncation(current, next *stats.TruncationInfo) *stats.TruncationInfo {
	if next == nil {
		return current
	}
	if current == nil {
		copied := *next
		return &copied
	}
	current.Truncated = current.Truncated || next.Truncated
	current.OriginalBytes += next.OriginalBytes
	current.DisplayBytes += next.DisplayBytes
	return current
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func clamp64(v, low, high int64) int64 {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
