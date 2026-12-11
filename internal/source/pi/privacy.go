package pi

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"opencode-dashboard/internal/stats"
)

const (
	messageTextMaxBytes = 2000
	toolTextMaxBytes    = 2000
	titleMaxBytes       = 120
	redactedValue       = "[REDACTED]"
)

var (
	absolutePathPattern = regexp.MustCompile(`(?i)(/[A-Za-z0-9._@%+\-=]+){2,}`)
	windowsPathPattern  = regexp.MustCompile(`(?i)\b[A-Za-z]:\\(?:[^\\\s"']+\\)+[^\\\s"']+`)
	inlineSecretPattern = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|password|secret|dpop[_-]?key)\b(\s*[:=]\s*)([^\s,;"']+)`)
	bearerPattern       = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{12,}`)
	skTokenPattern      = regexp.MustCompile(`\b(?:sk|pk|tp|ttp)-[A-Za-z0-9._-]{12,}\b`)
	urlUserinfoPattern  = regexp.MustCompile(`(?i)\b(https?://)([^/\s:@]+):([^/\s@]+)@`)
)

func redactText(text string) (string, bool) {
	if text == "" {
		return "", false
	}
	redacted := text
	changed := false
	if strings.Contains(redacted, "MUST_NOT_LEAK") || (strings.Contains(redacted, "SYNTHETIC_") && !strings.Contains(redacted, "[REDACTED_")) {
		return redactedValue, true
	}
	if next := urlUserinfoPattern.ReplaceAllString(redacted, `${1}[REDACTED]:[REDACTED]@`); next != redacted {
		redacted = next
		changed = true
	}
	if next := inlineSecretPattern.ReplaceAllString(redacted, `$1$2[REDACTED]`); next != redacted {
		redacted = next
		changed = true
	}
	if next := bearerPattern.ReplaceAllString(redacted, "Bearer [REDACTED]"); next != redacted {
		redacted = next
		changed = true
	}
	if next := skTokenPattern.ReplaceAllString(redacted, "[REDACTED]"); next != redacted {
		redacted = next
		changed = true
	}
	if next := absolutePathPattern.ReplaceAllStringFunc(redacted, redactSinglePath); next != redacted {
		redacted = next
		changed = true
	}
	if next := windowsPathPattern.ReplaceAllStringFunc(redacted, func(path string) string {
		parts := strings.Split(path, `\`)
		base := parts[len(parts)-1]
		if base == "" {
			return "[REDACTED_PATH]"
		}
		return "[REDACTED_PATH]/" + base
	}); next != redacted {
		redacted = next
		changed = true
	}
	return redacted, changed
}

func redactSinglePath(path string) string {
	// Leave URLs (already scanned for userinfo) intact so scheme/host aren't mangled.
	if strings.HasPrefix(path, "//") {
		return path
	}
	base := filepath.Base(path)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return "[REDACTED_PATH]"
	}
	return "[REDACTED_PATH]/" + base
}

func redactDisplayPath(path string) string {
	redacted, _ := redactText(path)
	return redacted
}

func redactAndTruncateMessagePart(kind, text string) stats.MessagePart {
	redactedText, redacted := redactText(text)
	truncated, truncation := truncateText(redactedText, messageTextMaxBytes)
	return stats.MessagePart{
		Type:       kind,
		Text:       truncated,
		Truncation: truncation,
		Redacted:   redacted || truncation != nil,
	}
}

func redactToolText(text string) (string, *stats.TruncationInfo, bool) {
	redactedText, redacted := redactText(text)
	truncated, truncation := truncateText(redactedText, toolTextMaxBytes)
	return truncated, truncation, redacted || truncation != nil
}

func redactToolInput(value any) (map[string]any, *stats.TruncationInfo, bool) {
	if value == nil {
		return nil, nil, false
	}
	encoded := valueToText(value)
	if encoded == "" {
		return nil, nil, false
	}
	redacted, truncation, changed := redactToolText(encoded)
	return map[string]any{"redacted": redacted}, truncation, changed
}

func truncateText(content string, maxBytes int) (string, *stats.TruncationInfo) {
	if maxBytes <= 0 || len(content) <= maxBytes {
		return content, nil
	}
	end := maxBytes
	for end > 0 && !utf8.ValidString(content[:end]) {
		end--
	}
	truncated := content[:end] + "..."
	return truncated, &stats.TruncationInfo{
		Truncated:     true,
		OriginalBytes: int64(len(content)),
		DisplayBytes:  int64(len(truncated)),
	}
}

func sanitizeTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		redacted, _ := redactText(line)
		truncated, _ := truncateText(redacted, titleMaxBytes)
		return truncated
	}
	return ""
}

func imagePlaceholder(mimeType string, dataLen int) string {
	mime := strings.TrimSpace(mimeType)
	if mime == "" {
		mime = "application/octet-stream"
	}
	return fmt.Sprintf("[image: %s, %d bytes omitted]", mime, dataLen)
}

func redactConfigMap(input map[string]any) (map[string]any, bool) {
	return redactConfigMapWithParent(input, "")
}

func redactConfigMapWithParent(input map[string]any, parent string) (map[string]any, bool) {
	out := make(map[string]any, len(input))
	changed := false
	for key, value := range input {
		if shouldRedactConfigKey(key) || sensitiveConfigContainer(parent) {
			out[key] = redactWholeConfigValue(value)
			changed = true
			continue
		}
		redacted, itemChanged := redactConfigValue(key, value)
		out[key] = redacted
		changed = changed || itemChanged
	}
	return out, changed
}

func redactConfigValue(key string, value any) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return redactConfigMapWithParent(typed, key)
	case []any:
		out := make([]any, len(typed))
		changed := false
		for i, item := range typed {
			redacted, itemChanged := redactConfigValue(key, item)
			out[i] = redacted
			changed = changed || itemChanged
		}
		return out, changed
	case string:
		return redactConfigString(key, typed)
	default:
		return value, false
	}
}

func redactConfigString(key, value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return value, false
	}
	// Pi supports "!command" secret interpolation in apiKey/header-like fields.
	if strings.HasPrefix(trimmed, "!") {
		return redactedValue, true
	}
	if parsedURL, err := url.Parse(trimmed); err == nil && (parsedURL.Scheme == "http" || parsedURL.Scheme == "https") && parsedURL.Host != "" {
		if parsedURL.User != nil {
			parsedURL.User = url.UserPassword(redactedValue, redactedValue)
			return parsedURL.String(), true
		}
		return value, false
	}
	_ = key
	return redactText(value)
}

func redactWholeConfigValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[k] = redactWholeConfigValue(v)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, v := range typed {
			out[i] = redactWholeConfigValue(v)
		}
		return out
	default:
		return redactedValue
	}
}

var sensitiveKeyReplacer = strings.NewReplacer("_", "", "-", "")

func normalizeConfigKey(key string) string {
	return strings.ToLower(sensitiveKeyReplacer.Replace(strings.TrimSpace(key)))
}

func shouldRedactConfigKey(key string) bool {
	norm := normalizeConfigKey(key)
	switch norm {
	case "apikey", "xapikey", "key", "token", "accesstoken", "refreshtoken",
		"authtoken", "bearertoken", "secret", "secretkey", "clientsecret",
		"privatekey", "password", "credential", "credentials", "auth",
		"oauth", "authorization", "proxyauthorization", "dpopkey", "access", "refresh":
		return true
	}
	for _, needle := range []string{"apikey", "secret", "password", "token", "credential", "authorization", "privatekey", "dpop"} {
		if strings.Contains(norm, needle) {
			// Avoid redacting benign token-count / cache / context limit settings.
			if strings.Contains(norm, "maxtokens") ||
				strings.Contains(norm, "reservetokens") ||
				strings.Contains(norm, "keeprecenttokens") ||
				strings.Contains(norm, "inputtokens") ||
				strings.Contains(norm, "contextwindow") ||
				strings.Contains(norm, "tokenbudget") {
				return false
			}
			return true
		}
	}
	return false
}

func sensitiveConfigContainer(parent string) bool {
	switch normalizeConfigKey(parent) {
	case "headers", "header", "httpheaders", "env", "environment", "oauth", "auth":
		return true
	default:
		return false
	}
}

func encodeRedactedJSON(value map[string]any) (string, error) {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func sanitizeParseError(err error) string {
	if err == nil {
		return ""
	}
	redacted, _ := redactText(err.Error())
	return redacted
}

func valueToText(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}
