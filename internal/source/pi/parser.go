package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"opencode-dashboard/internal/source"
)

const (
	// maxSessionLineBytes bounds a single JSONL line to tolerate inline base64
	// images without risking unbounded memory allocation on corrupt files.
	maxSessionLineBytes = 32 << 20 // 32 MiB
	maxHeaderScanBytes  = 1 << 20  // 1 MiB
	readBufferBytes     = 256 << 10
)

type parsedSession struct {
	File      sessionFile
	Header    parsedHeader
	Entries   []parsedEntry
	HasHeader bool
}

type parsedHeader struct {
	Version       int
	ID            string
	Timestamp     time.Time
	RawTimestamp  string
	CWD           string
	ParentSession string
}

type parsedEntry struct {
	LineIndex    int
	Type         string
	ID           string
	ParentID     string
	Timestamp    time.Time
	RawTimestamp string

	// type == "message"
	Message *parsedMessage

	// type == "usage"
	UsageKind     string
	UsageProvider string
	UsageModel    string
	UsageNote     string

	// type == "model_change"
	ModelProvider string
	ModelID       string

	// type == "thinking_level_change"
	ThinkingLevel string

	// type == "session_info"
	SessionName string

	// type == "compaction" or "branch_summary"
	Summary             string
	TokensBefore        int64
	FirstKeptEntryID    string
	FirstKeptEntryIndex *int
	FromID              string
	FromHook            bool

	// Usage attached to "usage", "compaction", or "branch_summary".
	EntryUsage *parsedUsage
}

type parsedMessage struct {
	Role          string
	TextParts     []string
	ThinkingParts []string
	ToolCalls     []parsedToolCall

	API           string
	Provider      string
	Model         string
	ResponseModel string
	ResponseID    string
	ThinkingLevel string
	StopReason    string
	ErrorMessage  string
	DurationMS    int64
	Timestamp     time.Time

	Usage       *parsedUsage
	ToolCallID  string
	ToolName    string
	IsError     bool
	Details     map[string]any
	NestedCalls *parsedNestedCalls
}

type parsedToolCall struct {
	ID        string
	Name      string
	Arguments any
	Namespace string
}

type parsedNestedCalls struct {
	Calls    []parsedNestedCallRecord
	Complete bool
}

type parsedNestedCallRecord struct {
	ID         string
	Name       string
	Status     string
	DurationMS int64
	Error      string
}

type parsedUsage struct {
	Input             int64
	Output            int64
	CacheRead         int64
	CacheWrite        int64
	CacheWrite1h      int64
	Reasoning         int64
	ImageOutput       int64
	TotalTokens       int64
	CostTotal         float64
	HasCostTotal      bool
	TotalFromProvider bool
	HasTotalFromProv  bool
}

type rawEnvelope struct {
	Type                string          `json:"type"`
	Version             *int            `json:"version"`
	ID                  string          `json:"id"`
	ParentID            *string         `json:"parentId"`
	Timestamp           string          `json:"timestamp"`
	CWD                 string          `json:"cwd"`
	ParentSession       string          `json:"parentSession"`
	Message             json.RawMessage `json:"message"`
	Kind                string          `json:"kind"`
	Provider            string          `json:"provider"`
	Model               string          `json:"model"`
	ModelID             string          `json:"modelId"`
	Note                string          `json:"note"`
	ThinkingLevel       string          `json:"thinkingLevel"`
	Name                string          `json:"name"`
	Summary             string          `json:"summary"`
	TokensBefore        int64           `json:"tokensBefore"`
	FirstKeptEntryID    string          `json:"firstKeptEntryId"`
	FirstKeptEntryIndex *int            `json:"firstKeptEntryIndex"`
	FromID              string          `json:"fromId"`
	FromHook            bool            `json:"fromHook"`
	Usage               *rawUsage       `json:"usage"`
}

type rawUsage struct {
	Input        int64         `json:"input"`
	Output       int64         `json:"output"`
	CacheRead    int64         `json:"cacheRead"`
	CacheWrite   int64         `json:"cacheWrite"`
	CacheWrite1h int64         `json:"cacheWrite1h"`
	Reasoning    int64         `json:"reasoning"`
	ImageOutput  int64         `json:"imageOutput"`
	TotalTokens  int64         `json:"totalTokens"`
	Cost         *rawUsageCost `json:"cost"`
}

type rawUsageCost struct {
	Input             float64  `json:"input"`
	Output            float64  `json:"output"`
	CacheRead         float64  `json:"cacheRead"`
	CacheWrite        float64  `json:"cacheWrite"`
	Total             *float64 `json:"total"`
	TotalFromProvider *bool    `json:"totalFromProvider"`
}

type rawMessage struct {
	Role                  string          `json:"role"`
	Content               json.RawMessage `json:"content"`
	API                   string          `json:"api"`
	Provider              string          `json:"provider"`
	Model                 string          `json:"model"`
	ResponseModel         string          `json:"responseModel"`
	ResponseID            string          `json:"responseId"`
	ThinkingLevel         string          `json:"thinkingLevel"`
	ProviderThinkingLevel string          `json:"providerThinkingLevel"`
	StopReason            string          `json:"stopReason"`
	ErrorMessage          string          `json:"errorMessage"`
	DurationMS            int64           `json:"durationMs"`
	Timestamp             int64           `json:"timestamp"`
	Usage                 *rawUsage       `json:"usage"`
	ToolCallID            string          `json:"toolCallId"`
	ToolName              string          `json:"toolName"`
	IsError               bool            `json:"isError"`
	Details               json.RawMessage `json:"details"`
	NestedCalls           *rawNestedCalls `json:"nestedCalls"`
}

type rawNestedCalls struct {
	Calls    []rawNestedCallRecord `json:"calls"`
	Complete bool                  `json:"complete"`
}

type rawNestedCallRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"durationMs"`
	Error      string `json:"error"`
}

type rawContentBlock struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	Thinking  string `json:"thinking"`
	Redacted  bool   `json:"redacted"`
	MimeType  string `json:"mimeType"`
	Data      string `json:"data"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments any    `json:"arguments"`
	Namespace string `json:"namespace"`
}

func parseSessionFile(ctx context.Context, file sessionFile, diag *source.SourceDiagnostics) (parsedSession, error) {
	result := parsedSession{File: file}
	f, err := os.Open(file.Path)
	if err != nil {
		return result, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, readBufferBytes)
	lineIndex := 0
	for {
		if lineIndex%128 == 0 {
			if err := ctx.Err(); err != nil {
				return result, err
			}
		}
		line, oversized, readErr := readBoundedLine(reader, maxSessionLineBytes)
		if oversized {
			diag.MalformedLines++
			lineIndex++
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}
		if len(bytes.TrimSpace(line)) > 0 {
			if lineIndex == 0 {
				line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
			}
			parseSessionLine(line, lineIndex, &result, diag)
		}
		lineIndex++
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return result, readErr
		}
	}

	migrateParsedSession(&result)
	if result.Header.ID == "" {
		result.Header.ID = fallbackSessionID(file.Path)
	}
	return result, nil
}

// readHeaderOnly inspects only the first line of a session file so bounded
// loads can follow parentSession chains without parsing pruned bodies twice.
func readHeaderOnly(path string) (parsedHeader, bool) {
	f, err := os.Open(path)
	if err != nil {
		return parsedHeader{}, false
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 8192)
	for attempts := 0; attempts < 4; attempts++ {
		line, oversized, readErr := readBoundedLine(reader, maxHeaderScanBytes)
		if oversized {
			return parsedHeader{}, false
		}
		trimmed := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("\xef\xbb\xbf")))
		if len(trimmed) > 0 {
			var env rawEnvelope
			if err := json.Unmarshal(trimmed, &env); err == nil && env.Type == "session" {
				return envelopeToHeader(env), true
			}
			return parsedHeader{}, false
		}
		if errors.Is(readErr, io.EOF) || readErr != nil {
			return parsedHeader{}, false
		}
	}
	return parsedHeader{}, false
}

func readBoundedLine(reader *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	var buf []byte
	oversized := false
	for {
		frag, err := reader.ReadSlice('\n')
		if !oversized {
			if len(buf)+len(frag) > maxBytes {
				oversized = true
				buf = nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if err == nil {
			return buf, oversized, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, oversized, err
	}
}

func parseSessionLine(line []byte, lineIndex int, sess *parsedSession, diag *source.SourceDiagnostics) {
	var env rawEnvelope
	if err := json.Unmarshal(line, &env); err != nil {
		diag.MalformedLines++
		return
	}
	switch env.Type {
	case "session":
		if !sess.HasHeader {
			sess.Header = envelopeToHeader(env)
			sess.HasHeader = true
		}
	case "message":
		if len(bytes.TrimSpace(env.Message)) == 0 {
			diag.MalformedLines++
			return
		}
		msg, ok := decodeMessage(env.Message)
		if !ok {
			diag.MalformedLines++
			return
		}
		entry := baseEntry(env, lineIndex)
		entry.Message = msg
		sess.Entries = append(sess.Entries, entry)
	case "usage":
		entry := baseEntry(env, lineIndex)
		entry.UsageKind = strings.TrimSpace(env.Kind)
		entry.UsageProvider = strings.TrimSpace(env.Provider)
		entry.UsageModel = strings.TrimSpace(env.Model)
		if entry.UsageModel == "" {
			entry.UsageModel = strings.TrimSpace(env.ModelID)
		}
		entry.UsageNote = strings.TrimSpace(env.Note)
		entry.EntryUsage = convertUsage(env.Usage)
		sess.Entries = append(sess.Entries, entry)
	case "compaction":
		entry := baseEntry(env, lineIndex)
		entry.Summary = env.Summary
		entry.TokensBefore = env.TokensBefore
		entry.FirstKeptEntryID = strings.TrimSpace(env.FirstKeptEntryID)
		entry.FirstKeptEntryIndex = env.FirstKeptEntryIndex
		entry.FromHook = env.FromHook
		entry.EntryUsage = convertUsage(env.Usage)
		sess.Entries = append(sess.Entries, entry)
	case "branch_summary":
		entry := baseEntry(env, lineIndex)
		entry.FromID = strings.TrimSpace(env.FromID)
		entry.Summary = env.Summary
		entry.FromHook = env.FromHook
		entry.EntryUsage = convertUsage(env.Usage)
		sess.Entries = append(sess.Entries, entry)
	case "model_change":
		entry := baseEntry(env, lineIndex)
		entry.ModelProvider = strings.TrimSpace(env.Provider)
		entry.ModelID = strings.TrimSpace(env.ModelID)
		if entry.ModelID == "" {
			entry.ModelID = strings.TrimSpace(env.Model)
		}
		sess.Entries = append(sess.Entries, entry)
	case "thinking_level_change":
		entry := baseEntry(env, lineIndex)
		entry.ThinkingLevel = strings.TrimSpace(env.ThinkingLevel)
		sess.Entries = append(sess.Entries, entry)
	case "session_info":
		entry := baseEntry(env, lineIndex)
		entry.SessionName = strings.TrimSpace(env.Name)
		sess.Entries = append(sess.Entries, entry)
	case "label", "context_edit", "custom", "custom_message":
		// Known non-usage session entries; retain in tree index without counting
		// as unsupported events.
		sess.Entries = append(sess.Entries, baseEntry(env, lineIndex))
	default:
		if strings.TrimSpace(env.Type) == "" {
			diag.MalformedLines++
			return
		}
		diag.UnsupportedEvents++
	}
}

func envelopeToHeader(env rawEnvelope) parsedHeader {
	version := 1
	if env.Version != nil && *env.Version > 0 {
		version = *env.Version
	}
	return parsedHeader{
		Version:       version,
		ID:            strings.TrimSpace(env.ID),
		Timestamp:     parseISO8601(env.Timestamp),
		RawTimestamp:  strings.TrimSpace(env.Timestamp),
		CWD:           strings.TrimSpace(env.CWD),
		ParentSession: strings.TrimSpace(env.ParentSession),
	}
}

func baseEntry(env rawEnvelope, lineIndex int) parsedEntry {
	parentID := ""
	if env.ParentID != nil {
		parentID = strings.TrimSpace(*env.ParentID)
	}
	return parsedEntry{
		LineIndex:    lineIndex,
		Type:         env.Type,
		ID:           strings.TrimSpace(env.ID),
		ParentID:     parentID,
		Timestamp:    parseISO8601(env.Timestamp),
		RawTimestamp: strings.TrimSpace(env.Timestamp),
	}
}

func decodeMessage(raw json.RawMessage) (*parsedMessage, bool) {
	var rm rawMessage
	if err := json.Unmarshal(raw, &rm); err != nil {
		return nil, false
	}
	role := strings.TrimSpace(rm.Role)
	if role == "" {
		return nil, false
	}
	msg := &parsedMessage{
		Role:          role,
		API:           strings.TrimSpace(rm.API),
		Provider:      strings.TrimSpace(rm.Provider),
		Model:         strings.TrimSpace(rm.Model),
		ResponseModel: strings.TrimSpace(rm.ResponseModel),
		ResponseID:    strings.TrimSpace(rm.ResponseID),
		ThinkingLevel: strings.TrimSpace(rm.ThinkingLevel),
		StopReason:    strings.TrimSpace(rm.StopReason),
		ErrorMessage:  rm.ErrorMessage,
		DurationMS:    rm.DurationMS,
		Usage:         convertUsage(rm.Usage),
		ToolCallID:    strings.TrimSpace(rm.ToolCallID),
		ToolName:      strings.TrimSpace(rm.ToolName),
		IsError:       rm.IsError,
	}
	if rm.Timestamp > 0 {
		msg.Timestamp = time.UnixMilli(rm.Timestamp).UTC()
	}
	if len(bytes.TrimSpace(rm.Details)) > 0 {
		var details map[string]any
		if err := json.Unmarshal(rm.Details, &details); err == nil {
			msg.Details = details
		}
	}
	if rm.NestedCalls != nil {
		nc := &parsedNestedCalls{Complete: rm.NestedCalls.Complete}
		for _, call := range rm.NestedCalls.Calls {
			nc.Calls = append(nc.Calls, parsedNestedCallRecord{
				ID:         call.ID,
				Name:       call.Name,
				Status:     call.Status,
				DurationMS: call.DurationMS,
				Error:      call.Error,
			})
		}
		msg.NestedCalls = nc
	}
	decodeContent(rm.Content, msg)
	return msg, true
}

func decodeContent(raw json.RawMessage, msg *parsedMessage) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil && text != "" {
			msg.TextParts = append(msg.TextParts, text)
		}
		return
	}
	if trimmed[0] != '[' {
		return
	}
	var blocks []rawContentBlock
	if err := json.Unmarshal(trimmed, &blocks); err != nil {
		return
	}
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				msg.TextParts = append(msg.TextParts, block.Text)
			}
		case "image":
			// Never retain raw base64 image blobs in memory or API responses.
			msg.TextParts = append(msg.TextParts, imagePlaceholder(block.MimeType, len(block.Data)))
		case "thinking":
			if block.Thinking != "" {
				msg.ThinkingParts = append(msg.ThinkingParts, block.Thinking)
			} else if block.Redacted {
				msg.ThinkingParts = append(msg.ThinkingParts, "[thinking redacted by provider]")
			}
		case "toolCall":
			if strings.TrimSpace(block.Name) != "" {
				msg.ToolCalls = append(msg.ToolCalls, parsedToolCall{
					ID:        strings.TrimSpace(block.ID),
					Name:      strings.TrimSpace(block.Name),
					Arguments: block.Arguments,
					Namespace: strings.TrimSpace(block.Namespace),
				})
			}
		}
	}
}

func convertUsage(raw *rawUsage) *parsedUsage {
	if raw == nil {
		return nil
	}
	u := &parsedUsage{
		Input:        raw.Input,
		Output:       raw.Output,
		CacheRead:    raw.CacheRead,
		CacheWrite:   raw.CacheWrite,
		CacheWrite1h: raw.CacheWrite1h,
		Reasoning:    raw.Reasoning,
		ImageOutput:  raw.ImageOutput,
		TotalTokens:  raw.TotalTokens,
	}
	if raw.Cost != nil {
		if raw.Cost.Total != nil {
			u.CostTotal = *raw.Cost.Total
			u.HasCostTotal = true
		}
		if raw.Cost.TotalFromProvider != nil {
			u.TotalFromProvider = *raw.Cost.TotalFromProvider
			u.HasTotalFromProv = true
		}
	}
	return u
}

// migrateParsedSession brings v1 and v2 transcripts to v3 semantics strictly in
// memory without ever modifying files on disk.
func migrateParsedSession(sess *parsedSession) {
	version := sess.Header.Version
	if version == 0 {
		version = 1
	}
	if version < 2 {
		prevID := ""
		idByLine := make(map[int]string, len(sess.Entries))
		for i := range sess.Entries {
			if sess.Entries[i].ID == "" {
				sess.Entries[i].ID = fmt.Sprintf("v1-%d", sess.Entries[i].LineIndex)
			}
			if sess.Entries[i].ParentID == "" {
				sess.Entries[i].ParentID = prevID
			}
			prevID = sess.Entries[i].ID
			idByLine[sess.Entries[i].LineIndex] = sess.Entries[i].ID
		}
		for i := range sess.Entries {
			if sess.Entries[i].Type == "compaction" && sess.Entries[i].FirstKeptEntryID == "" && sess.Entries[i].FirstKeptEntryIndex != nil {
				if targetID, ok := idByLine[*sess.Entries[i].FirstKeptEntryIndex]; ok {
					sess.Entries[i].FirstKeptEntryID = targetID
				}
			}
		}
	}
	for i := range sess.Entries {
		if sess.Entries[i].Message != nil && sess.Entries[i].Message.Role == "hookMessage" {
			sess.Entries[i].Message.Role = "custom"
		}
	}
}

func parseISO8601(raw string) time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed.UTC()
	}
	if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return parsed.UTC()
	}
	return time.Time{}
}

func fallbackSessionID(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if idx := strings.IndexByte(base, '_'); idx >= 0 && idx < len(base)-1 {
		return base[idx+1:]
	}
	return base
}
