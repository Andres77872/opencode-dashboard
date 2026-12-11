package pi

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"opencode-dashboard/internal/stats"
)

type periodWindow struct {
	start time.Time
	end   time.Time
	all   bool
}

func (s *snapshot) overview(pq stats.PeriodQuery) (stats.OverviewStats, error) {
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.OverviewStats{}, err
	}
	cost, tokens, status, provenance := aggregateCostProvenance(messages)
	requests, accounting := aggregateRequestAccounting(messages)
	days := uniqueDays(messages)
	result := stats.OverviewStats{
		SourceID:          piSourceID,
		Sessions:          int64(len(uniqueSessions(messages))),
		Messages:          int64(len(messages)),
		Requests:          requests,
		Cost:              cost,
		Tokens:            tokens,
		Days:              len(days),
		CostStatus:        status,
		CostProvenance:    provenance,
		RequestAccounting: accounting,
	}
	if result.Days > 0 {
		result.CostPerDay = cost / float64(result.Days)
	}
	return result, nil
}

func (s *snapshot) daily(pq stats.PeriodQuery, granularity ...stats.Granularity) (stats.DailyStats, error) {
	gran := stats.ResolveGranularity(pq, granularity...)
	window, err := s.window(pq)
	if err != nil {
		return stats.DailyStats{}, err
	}
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.DailyStats{}, err
	}
	groups := make(map[string][]*messageRecord)
	for _, msg := range messages {
		key := stats.BucketKey(msg.Entry.TimeCreated, gran)
		groups[key] = append(groups[key], msg)
	}
	fillEmptyBuckets(groups, window, gran, messages)
	keys := sortedKeys(groups)
	days := make([]stats.DayStats, 0, len(keys))
	for _, key := range keys {
		group := groups[key]
		if len(group) == 0 {
			days = append(days, stats.DayStats{SourceID: piSourceID, Date: key})
			continue
		}
		cost, tokens, status, provenance := aggregateCostProvenance(group)
		requests, accounting := aggregateRequestAccounting(group)
		days = append(days, stats.DayStats{
			SourceID:          piSourceID,
			Date:              key,
			Sessions:          int64(len(uniqueSessions(group))),
			Messages:          int64(len(group)),
			Requests:          requests,
			Cost:              cost,
			Tokens:            tokens,
			CostStatus:        status,
			CostProvenance:    provenance,
			RequestAccounting: accounting,
		})
	}
	_, _, status, provenance := aggregateCostProvenance(messages)
	_, accounting := aggregateRequestAccounting(messages)
	return stats.DailyStats{
		SourceID:          piSourceID,
		Days:              days,
		Granularity:       gran,
		CostStatus:        status,
		CostProvenance:    provenance,
		RequestAccounting: accounting,
	}, nil
}

func (s *snapshot) dailyDimension(dimension string, pq stats.PeriodQuery, granularity ...stats.Granularity) (stats.DailyDimensionStats, error) {
	if dimension != "model" && dimension != "tool" && dimension != "project" {
		return stats.DailyDimensionStats{}, stats.InvalidDimensionError(dimension, "model, tool, project")
	}
	gran := stats.ResolveGranularity(pq, granularity...)
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.DailyDimensionStats{}, err
	}
	type key struct{ day, dim string }
	groups := make(map[key][]*messageRecord)
	for _, msg := range messages {
		if msg.Entry.Role != "assistant" {
			continue
		}
		day := stats.BucketKey(msg.Entry.TimeCreated, gran)
		switch dimension {
		case "model":
			if msg.Entry.ModelID != "" {
				groups[key{day: day, dim: msg.Entry.ModelID}] = append(groups[key{day: day, dim: msg.Entry.ModelID}], msg)
			}
		case "project":
			groups[key{day: day, dim: msg.projectID}] = append(groups[key{day: day, dim: msg.projectID}], msg)
		case "tool":
			seen := make(map[string]bool)
			for _, tool := range msg.ToolParts {
				if tool.Tool == "" || seen[tool.Tool] {
					continue
				}
				seen[tool.Tool] = true
				groups[key{day: day, dim: tool.Tool}] = append(groups[key{day: day, dim: tool.Tool}], msg)
			}
		}
	}
	days := make([]stats.DimensionDayStats, 0, len(groups))
	for groupKey, group := range groups {
		cost, tokens, status, provenance := aggregateCostProvenance(group)
		days = append(days, stats.DimensionDayStats{
			SourceID:       piSourceID,
			Date:           groupKey.day,
			Dimension:      groupKey.dim,
			Sessions:       int64(len(uniqueSessions(group))),
			Messages:       int64(len(group)),
			Cost:           cost,
			Tokens:         tokens,
			CostStatus:     status,
			CostProvenance: provenance,
		})
	}
	sort.Slice(days, func(i, j int) bool {
		if days[i].Date != days[j].Date {
			return days[i].Date < days[j].Date
		}
		if days[i].Messages != days[j].Messages {
			return days[i].Messages > days[j].Messages
		}
		return days[i].Dimension < days[j].Dimension
	})
	_, _, status, provenance := aggregateCostProvenance(messages)
	return stats.DailyDimensionStats{
		SourceID:       piSourceID,
		Days:           days,
		Dimension:      dimension,
		Period:         periodLabel(pq),
		Granularity:    gran,
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func (s *snapshot) models(pq stats.PeriodQuery) (stats.ModelStats, error) {
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.ModelStats{}, err
	}
	type modelKey struct{ provider, model string }
	groups := make(map[modelKey][]*messageRecord)
	for _, msg := range messages {
		if msg.Entry.Role != "assistant" || msg.Entry.ModelID == "" {
			continue
		}
		k := modelKey{provider: msg.Entry.ProviderID, model: msg.Entry.ModelID}
		groups[k] = append(groups[k], msg)
	}
	models := make([]stats.ModelEntry, 0, len(groups))
	for k, group := range groups {
		cost, tokens, status, provenance := aggregateCostProvenance(group)
		sessionCount := int64(len(uniqueSessions(group)))
		msgCount := int64(len(group))
		entry := stats.ModelEntry{
			SourceID:       piSourceID,
			ModelID:        k.model,
			ProviderID:     k.provider,
			Sessions:       sessionCount,
			Messages:       msgCount,
			Cost:           cost,
			Tokens:         tokens,
			CostStatus:     status,
			CostProvenance: provenance,
		}
		if msgCount > 0 {
			entry.AvgTokensPerMessage = avgTokens(tokens, msgCount)
		}
		if sessionCount > 0 {
			entry.AvgTokensPerSession = avgTokens(tokens, sessionCount)
		}
		models = append(models, entry)
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Cost != models[j].Cost {
			return models[i].Cost > models[j].Cost
		}
		leftTok := tokenSum(models[i].Tokens)
		rightTok := tokenSum(models[j].Tokens)
		if leftTok != rightTok {
			return leftTok > rightTok
		}
		if models[i].ProviderID != models[j].ProviderID {
			return models[i].ProviderID < models[j].ProviderID
		}
		return models[i].ModelID < models[j].ModelID
	})
	_, _, status, provenance := aggregateCostProvenance(messages)
	return stats.ModelStats{
		SourceID:       piSourceID,
		Models:         models,
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func (s *snapshot) tools(pq stats.PeriodQuery) (stats.ToolStats, error) {
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.ToolStats{}, err
	}
	type toolAgg struct {
		entry    stats.ToolEntry
		sessions map[string]bool
	}
	byName := make(map[string]*toolAgg)
	for _, msg := range messages {
		for _, tool := range msg.ToolParts {
			if tool.Tool == "" {
				continue
			}
			agg := byName[tool.Tool]
			if agg == nil {
				agg = &toolAgg{
					entry:    stats.ToolEntry{SourceID: piSourceID, Name: tool.Tool},
					sessions: make(map[string]bool),
				}
				byName[tool.Tool] = agg
			}
			agg.entry.Invocations++
			switch tool.State.Status {
			case "completed":
				agg.entry.Successes++
			case "error":
				agg.entry.Failures++
			}
			agg.sessions[msg.Entry.SessionID] = true
		}
	}
	tools := make([]stats.ToolEntry, 0, len(byName))
	for _, agg := range byName {
		agg.entry.Sessions = int64(len(agg.sessions))
		tools = append(tools, agg.entry)
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].Invocations != tools[j].Invocations {
			return tools[i].Invocations > tools[j].Invocations
		}
		return tools[i].Name < tools[j].Name
	})
	return stats.ToolStats{SourceID: piSourceID, Tools: tools}, nil
}

func (s *snapshot) projects(pq stats.PeriodQuery) (stats.ProjectStats, error) {
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.ProjectStats{}, err
	}
	groups := make(map[string][]*messageRecord)
	for _, msg := range messages {
		groups[msg.projectID] = append(groups[msg.projectID], msg)
	}
	projects := make([]stats.ProjectEntry, 0, len(groups))
	for id, group := range groups {
		project := s.projectMap[id]
		if project == nil {
			continue
		}
		cost, tokens, status, provenance := aggregateCostProvenance(group)
		projects = append(projects, stats.ProjectEntry{
			SourceID:       piSourceID,
			ProjectID:      id,
			ProjectName:    project.Name,
			Sessions:       int64(len(uniqueSessions(group))),
			Messages:       int64(len(group)),
			Cost:           cost,
			Tokens:         tokens,
			CostStatus:     status,
			CostProvenance: provenance,
		})
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].Cost != projects[j].Cost {
			return projects[i].Cost > projects[j].Cost
		}
		leftTok := tokenSum(projects[i].Tokens)
		rightTok := tokenSum(projects[j].Tokens)
		if leftTok != rightTok {
			return leftTok > rightTok
		}
		return projects[i].ProjectName < projects[j].ProjectName
	})
	_, _, status, provenance := aggregateCostProvenance(messages)
	return stats.ProjectStats{
		SourceID:       piSourceID,
		Projects:       projects,
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func (s *snapshot) projectByID(id string, pq stats.PeriodQuery, page, limit int) (*stats.ProjectDetail, error) {
	project := s.projectMap[id]
	if project == nil {
		return nil, nil
	}
	window, err := s.window(pq)
	if err != nil {
		return nil, err
	}
	messages := make([]*messageRecord, 0)
	for _, msg := range s.ordered {
		if msg.projectID != id {
			continue
		}
		if window.all || inWindow(msg.Entry.TimeCreated, window) {
			messages = append(messages, msg)
		}
	}
	sessions := make([]*sessionRecord, 0)
	for _, sess := range s.sessionMap {
		if sess.ProjectID != id {
			continue
		}
		if window.all || sessionHasMessageInWindow(sess, window) {
			sessions = append(sessions, sess)
		}
	}
	sortSessions(sessions, stats.SessionSortNewest)
	page, limit = normalizePage(page, limit, 10)
	paged := paginateSessions(sessions, page, limit)
	recent := make([]stats.SessionEntry, 0, len(paged))
	for _, sess := range paged {
		recent = append(recent, sess.entry())
	}
	cost, tokens, status, provenance := aggregateCostProvenance(messages)
	return &stats.ProjectDetail{
		SourceID:       piSourceID,
		ProjectID:      project.ID,
		ProjectName:    project.Name,
		Worktree:       project.Worktree,
		Sessions:       int64(len(sessions)),
		Messages:       int64(len(messages)),
		Cost:           cost,
		Tokens:         tokens,
		RecentSessions: recent,
		TotalSessions:  int64(len(sessions)),
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func (s *snapshot) sessions(query stats.SessionQuery) (stats.SessionList, error) {
	pq := stats.PeriodQuery{
		Period:   query.Period,
		From:     query.From,
		To:       query.To,
		FromTime: query.FromTime,
		ToTime:   query.ToTime,
	}
	if pq.Period == "" && pq.From == "" && pq.FromTime.IsZero() {
		pq.Period = "all"
	}
	window, err := s.window(pq)
	if err != nil {
		return stats.SessionList{}, err
	}
	filter := strings.ToLower(strings.TrimSpace(query.Filter))
	matched := make([]*sessionRecord, 0, len(s.sessionMap))
	for _, sess := range s.sessionMap {
		if query.ProjectID != "" && sess.ProjectID != query.ProjectID {
			continue
		}
		if !window.all && !sessionHasMessageInWindow(sess, window) {
			continue
		}
		if filter != "" &&
			!strings.Contains(strings.ToLower(sess.Title), filter) &&
			!strings.Contains(strings.ToLower(sess.ProjectName), filter) &&
			!strings.Contains(strings.ToLower(sess.ID), filter) {
			continue
		}
		matched = append(matched, sess)
	}
	sortSessions(matched, query.Sort)
	page, limit := normalizePage(query.Page, query.PageSize, 20)
	if limit > stats.MaxPageSize {
		limit = stats.MaxPageSize
	}
	paged := paginateSessions(matched, page, limit)
	entries := make([]stats.SessionEntry, 0, len(paged))
	for _, sess := range paged {
		entries = append(entries, sess.entry())
	}
	_, _, status, provenance := aggregateCostProvenance(messagesForSessions(matched))
	return stats.SessionList{
		SourceID:       piSourceID,
		Sessions:       entries,
		Total:          int64(len(matched)),
		Page:           page,
		PageSize:       limit,
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func (s *snapshot) sessionByID(id string) *stats.SessionDetail {
	sess := s.sessionMap[id]
	if sess == nil {
		return nil
	}
	msgs := make([]stats.SessionMessage, 0, len(sess.Messages))
	for _, msg := range sess.Messages {
		msgs = append(msgs, stats.SessionMessage{
			SourceID:               piSourceID,
			ID:                     msg.Entry.ID,
			Role:                   msg.Entry.Role,
			TimeCreated:            msg.Entry.TimeCreated,
			Cost:                   msg.Entry.Cost,
			Tokens:                 cloneTokens(msg.Entry.Tokens),
			ModelID:                msg.Entry.ModelID,
			ProviderID:             msg.Entry.ProviderID,
			Agent:                  msg.Entry.Agent,
			IsSubagent:             msg.Entry.IsSubagent,
			CostStatus:             msg.Entry.CostStatus,
			CostProvenance:         cloneProvenance(msg.Entry.CostProvenance),
			RequestTrace:           msg.Entry.RequestTrace,
			UsageStatus:            msg.Entry.UsageStatus,
			UsageUnavailableReason: msg.Entry.UsageUnavailableReason,
		})
	}
	cost, tokens, status, provenance := aggregateCostProvenance(sess.Messages)
	return &stats.SessionDetail{
		SourceID:       piSourceID,
		ID:             sess.ID,
		Title:          sess.Title,
		ProjectID:      sess.ProjectID,
		ProjectName:    sess.ProjectName,
		Directory:      sess.Directory,
		TimeCreated:    sess.Created,
		TimeUpdated:    sess.Updated,
		Messages:       msgs,
		TotalCost:      cost,
		TotalTokens:    tokens,
		MessageCount:   int64(len(sess.Messages)),
		CostStatus:     status,
		CostProvenance: provenance,
	}
}

func (s *snapshot) messages(pq stats.PeriodQuery, page, limit int, sortSpec stats.MessageSort) (stats.MessageList, error) {
	messages, err := s.filteredMessages(pq)
	if err != nil {
		return stats.MessageList{}, err
	}
	sortMessages(messages, sortSpec)
	page, limit = normalizePage(page, limit, 50)
	if limit > stats.MaxPageSize {
		limit = stats.MaxPageSize
	}
	start := (page - 1) * limit
	end := start + limit
	if start > len(messages) {
		start = len(messages)
	}
	if end > len(messages) {
		end = len(messages)
	}
	entries := make([]stats.MessageEntry, 0, end-start)
	for _, msg := range messages[start:end] {
		entry := msg.Entry
		entry.Tokens = cloneTokens(entry.Tokens)
		entry.CostProvenance = cloneProvenance(entry.CostProvenance)
		entries = append(entries, entry)
	}
	_, _, status, provenance := aggregateCostProvenance(messages)
	return stats.MessageList{
		SourceID:       piSourceID,
		Messages:       entries,
		Total:          int64(len(messages)),
		Page:           page,
		PageSize:       limit,
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func (s *snapshot) messageByID(id string) *stats.MessageDetail {
	return s.messageMap[id].detail()
}

func (m *messageRecord) detail() *stats.MessageDetail {
	if m == nil {
		return nil
	}
	entry := m.Entry
	entry.Tokens = cloneTokens(entry.Tokens)
	entry.CostProvenance = cloneProvenance(entry.CostProvenance)
	textParts := append([]stats.MessagePart(nil), m.TextParts...)
	reasoningParts := append([]stats.MessagePart(nil), m.ReasoningParts...)
	toolParts := append([]stats.ToolPart(nil), m.ToolParts...)
	if textParts == nil {
		textParts = []stats.MessagePart{}
	}
	if reasoningParts == nil {
		reasoningParts = []stats.MessagePart{}
	}
	if toolParts == nil {
		toolParts = []stats.ToolPart{}
	}
	return &stats.MessageDetail{
		MessageEntry: entry,
		Content: stats.MessageContent{
			TextParts:      textParts,
			ReasoningParts: reasoningParts,
			ToolParts:      toolParts,
		},
	}
}

func aggregateRequestAccounting(messages []*messageRecord) (int64, *stats.RequestAccounting) {
	var requests, recorded, recovered, unavailable, observed, inferred, unknown int64
	var reasons stats.UsageUnavailableReasons
	for _, message := range messages {
		if message.Entry.Role != "assistant" {
			continue
		}
		requests++
		switch message.Entry.UsageStatus {
		case stats.UsageStatusRecorded:
			recorded++
		case stats.UsageStatusRecovered:
			recovered++
		case stats.UsageStatusUnavailable:
			unavailable++
			switch message.Entry.UsageUnavailableReason {
			case stats.UsageUnavailableCancelled:
				reasons.Cancelled++
			case stats.UsageUnavailableInterrupted:
				reasons.Interrupted++
			case stats.UsageUnavailableFailed:
				reasons.Failed++
			default:
				reasons.Unknown++
			}
		}
		switch message.Entry.RequestTrace {
		case stats.RequestTraceObserved:
			observed++
		case stats.RequestTraceInferred:
			inferred++
		default:
			unknown++
		}
	}
	return requests, stats.NewRequestAccountingWithReasons(recorded, recovered, unavailable, observed, inferred, unknown, reasons)
}

func (s *snapshot) filteredMessages(pq stats.PeriodQuery) ([]*messageRecord, error) {
	window, err := s.window(pq)
	if err != nil {
		return nil, err
	}
	result := make([]*messageRecord, 0, len(s.ordered))
	for _, msg := range s.ordered {
		if window.all || inWindow(msg.Entry.TimeCreated, window) {
			result = append(result, msg)
		}
	}
	return result, nil
}

func (s *snapshot) window(pq stats.PeriodQuery) (periodWindow, error) {
	if from, to, ok := pq.TimeBounds(); ok {
		return periodWindow{start: from, end: to}, nil
	}
	window, err := s.presetWindow(pq)
	if err != nil {
		return periodWindow{}, err
	}
	if !pq.ToTime.IsZero() {
		capped := pq.ToTime.UTC()
		if window.all {
			start := capped
			if len(s.ordered) > 0 && s.ordered[0].Entry.TimeCreated.Before(capped) {
				start = s.ordered[0].Entry.TimeCreated
			}
			return periodWindow{start: start, end: capped}, nil
		}
		if capped.Before(window.end) {
			window.end = capped
		}
	}
	return window, nil
}

func (s *snapshot) presetWindow(pq stats.PeriodQuery) (periodWindow, error) {
	if pq.From != "" {
		start, err := time.ParseInLocation("2006-01-02", pq.From, time.UTC)
		if err != nil {
			return periodWindow{}, fmt.Errorf("invalid from date %q: expected YYYY-MM-DD format", pq.From)
		}
		end := time.Now().UTC()
		if pq.To != "" {
			parsedTo, err := time.ParseInLocation("2006-01-02", pq.To, time.UTC)
			if err != nil {
				return periodWindow{}, fmt.Errorf("invalid to date %q: expected YYYY-MM-DD format", pq.To)
			}
			if parsedTo.Before(start) {
				return periodWindow{}, fmt.Errorf("invalid date range: to date %q precedes from date %q", pq.To, pq.From)
			}
			end = parsedTo.UTC().AddDate(0, 0, 1)
		} else {
			end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
		}
		return periodWindow{start: start.UTC(), end: end}, nil
	}

	period := pq.Period
	if period == "" {
		period = stats.DefaultPeriodPreset
	}
	if period == "all" {
		return periodWindow{all: true}, nil
	}
	if hours, ok := stats.HourPresetHours(period); ok {
		now := time.Now().UTC()
		return periodWindow{start: now.Add(-time.Duration(hours) * time.Hour), end: now}, nil
	}
	days, ok := map[string]int{"1d": 1, "7d": 7, "14d": 14, "30d": 30, "1y": 365}[period]
	if !ok {
		return periodWindow{}, stats.InvalidPeriodError(period)
	}
	now := time.Now().UTC()
	endDate := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	return periodWindow{start: endDate.AddDate(0, 0, -days), end: endDate}, nil
}

func periodLabel(pq stats.PeriodQuery) string {
	if pq.From != "" {
		if pq.To != "" {
			return pq.From + " to " + pq.To
		}
		return pq.From
	}
	if pq.Period != "" {
		return pq.Period
	}
	return stats.DefaultPeriodPreset
}

func inWindow(value time.Time, window periodWindow) bool {
	return !value.Before(window.start) && value.Before(window.end)
}

func fillEmptyBuckets(groups map[string][]*messageRecord, window periodWindow, gran stats.Granularity, messages []*messageRecord) {
	start, end := window.start, window.end
	if window.all {
		if len(messages) == 0 {
			return
		}
		start, end = messages[0].Entry.TimeCreated, messages[0].Entry.TimeCreated
		for _, msg := range messages {
			if msg.Entry.TimeCreated.Before(start) {
				start = msg.Entry.TimeCreated
			}
			if msg.Entry.TimeCreated.After(end) {
				end = msg.Entry.TimeCreated
			}
		}
		end = end.Add(time.Nanosecond)
	}
	if gran == stats.GranularityHour {
		for cursor := start.UTC().Truncate(time.Hour); cursor.Before(end); cursor = cursor.Add(time.Hour) {
			key := cursor.Format("2006-01-02T15:04:05Z")
			if _, ok := groups[key]; !ok {
				groups[key] = nil
			}
		}
		return
	}
	first := start.UTC()
	first = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, time.UTC)
	for cursor := first; cursor.Before(end); cursor = cursor.AddDate(0, 0, 1) {
		key := cursor.Format("2006-01-02")
		if _, ok := groups[key]; !ok {
			groups[key] = nil
		}
	}
}

func uniqueSessions(messages []*messageRecord) map[string]bool {
	result := make(map[string]bool)
	for _, msg := range messages {
		result[msg.Entry.SessionID] = true
	}
	return result
}

func uniqueDays(messages []*messageRecord) map[string]bool {
	result := make(map[string]bool)
	for _, msg := range messages {
		result[msg.Entry.TimeCreated.UTC().Format("2006-01-02")] = true
	}
	return result
}

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func normalizePage(page, limit, defaultLimit int) (int, int) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = defaultLimit
	}
	return page, limit
}

func sessionHasMessageInWindow(session *sessionRecord, window periodWindow) bool {
	for _, msg := range session.Messages {
		if inWindow(msg.Entry.TimeCreated, window) {
			return true
		}
	}
	return false
}

func sortSessions(sessions []*sessionRecord, mode stats.SessionSortMode) {
	sort.Slice(sessions, func(i, j int) bool {
		switch mode {
		case stats.SessionSortOldest:
			if !sessions[i].Created.Equal(sessions[j].Created) {
				return sessions[i].Created.Before(sessions[j].Created)
			}
		case stats.SessionSortCost:
			left, _, _, _ := aggregateCostProvenance(sessions[i].Messages)
			right, _, _, _ := aggregateCostProvenance(sessions[j].Messages)
			if left != right {
				return left > right
			}
		case stats.SessionSortMessages:
			if len(sessions[i].Messages) != len(sessions[j].Messages) {
				return len(sessions[i].Messages) > len(sessions[j].Messages)
			}
		}
		if !sessions[i].Created.Equal(sessions[j].Created) {
			return sessions[i].Created.After(sessions[j].Created)
		}
		return sessions[i].ID < sessions[j].ID
	})
}

func paginateSessions(sessions []*sessionRecord, page, limit int) []*sessionRecord {
	start := (page - 1) * limit
	end := start + limit
	if start > len(sessions) {
		start = len(sessions)
	}
	if end > len(sessions) {
		end = len(sessions)
	}
	return sessions[start:end]
}

func (s *sessionRecord) entry() stats.SessionEntry {
	cost, _, status, provenance := aggregateCostProvenance(s.Messages)
	return stats.SessionEntry{
		SourceID:       piSourceID,
		ID:             s.ID,
		Title:          s.Title,
		ProjectID:      s.ProjectID,
		ProjectName:    s.ProjectName,
		TimeCreated:    s.Created,
		TimeUpdated:    s.Updated,
		MessageCount:   int64(len(s.Messages)),
		Cost:           cost,
		CostStatus:     status,
		CostProvenance: provenance,
	}
}

func messagesForSessions(sessions []*sessionRecord) []*messageRecord {
	var messages []*messageRecord
	for _, session := range sessions {
		messages = append(messages, session.Messages...)
	}
	return messages
}

func sortMessages(messages []*messageRecord, sortSpec stats.MessageSort) {
	if sortSpec.Field == "" {
		sortSpec = stats.DefaultMessageSort()
	}
	sort.SliceStable(messages, func(i, j int) bool {
		comparison := 0
		switch sortSpec.Field {
		case stats.MessageSortCost:
			comparison = compareFloat(messages[i].Entry.Cost, messages[j].Entry.Cost)
		case stats.MessageSortTokens:
			comparison = compareInt(messageTokenTotal(messages[i]), messageTokenTotal(messages[j]))
		case stats.MessageSortModel:
			comparison = strings.Compare(messages[i].Entry.ModelID, messages[j].Entry.ModelID)
		case stats.MessageSortRole:
			comparison = strings.Compare(messages[i].Entry.Role, messages[j].Entry.Role)
		default:
			if messages[i].Entry.TimeCreated.Before(messages[j].Entry.TimeCreated) {
				comparison = -1
			} else if messages[i].Entry.TimeCreated.After(messages[j].Entry.TimeCreated) {
				comparison = 1
			}
		}
		if comparison == 0 {
			return messages[i].Entry.ID < messages[j].Entry.ID
		}
		if sortSpec.Direction == stats.MessageSortDesc {
			return comparison > 0
		}
		return comparison < 0
	})
}

func compareFloat(a, b float64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func compareInt(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func messageTokenTotal(m *messageRecord) int64 {
	if m == nil || m.Entry.Tokens == nil {
		return 0
	}
	return tokenSum(*m.Entry.Tokens)
}

func tokenSum(t stats.TokenStats) int64 {
	return t.Input + t.Output + t.Reasoning + t.Cache.Read + t.Cache.Write
}

func avgTokens(tokens stats.TokenStats, divisor int64) *stats.AvgTokenStats {
	d := float64(divisor)
	return &stats.AvgTokenStats{
		Input:      float64(tokens.Input) / d,
		Output:     float64(tokens.Output) / d,
		Reasoning:  float64(tokens.Reasoning) / d,
		CacheRead:  float64(tokens.Cache.Read) / d,
		CacheWrite: float64(tokens.Cache.Write) / d,
	}
}
