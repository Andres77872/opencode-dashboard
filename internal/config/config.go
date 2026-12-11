package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	EnvDBPath           = "OPENCODE_DASHBOARD_DB"
	EnvCacheDBPath      = "OPENCODE_DASHBOARD_CACHE_DB"
	EnvClaudeConfigDir  = "CLAUDE_CONFIG_DIR"
	EnvCodexHome        = "OPENCODE_DASHBOARD_CODEX_HOME"
	EnvKimiCodeHome     = "KIMI_CODE_HOME"
	EnvQwenCodeHome     = "QWEN_CODE_HOME"
	EnvAntigravityHome  = "OPENCODE_DASHBOARD_ANTIGRAVITY_HOME"
	EnvPiHome           = "OPENCODE_DASHBOARD_PI_HOME"
	EnvPiCodingAgentDir = "PI_CODING_AGENT_DIR"
	EnvPiSessionDir     = "PI_CODING_AGENT_SESSION_DIR"
	EnvMiniMaxAPIKey    = "OPENCODE_DASHBOARD_MINIMAX_API_KEY"
	EnvKimiAPIKey       = "OPENCODE_DASHBOARD_KIMI_API_KEY"

	AppName          = "opencode"
	DashboardAppName = "opencode-dashboard"

	SourceOpenCode    = "opencode"
	SourceClaudeCode  = "claude_code"
	SourceCodex       = "codex"
	SourceKimiCode    = "kimi_code"
	SourceQwenCode    = "qwen_code"
	SourceAntigravity = "antigravity"
	SourcePi          = "pi"

	DefaultDBName       = "opencode.db"
	LatestChannelDBName = "opencode-latest.db"
	BetaChannelDBName   = "opencode-beta.db"
	StableChannelDBName = "opencode.db"
)

type Config struct {
	dbPath          string
	channel         string
	source          string
	claudeHome      string
	codexHome       string
	kimiHome        string
	qwenHome        string
	antigravityHome string
	piHome          string
	piSessionDir    string
}

func WithPiHome(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.piHome = path
		}
	}
}

func WithPiSessionDir(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.piSessionDir = path
		}
	}
}

func (c *Config) PiHome() string       { return ResolvePiHome(c.piHome).Path }
func (c *Config) PiHomeSource() string { return ResolvePiHome(c.piHome).Source }
func (c *Config) PiSessionDir() string {
	return ResolvePiSessionDir(c.PiHome(), c.piSessionDir).Path
}
func (c *Config) PiSessionDirSource() string {
	return ResolvePiSessionDir(c.PiHome(), c.piSessionDir).Source
}

func DefaultPiHomePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".pi", "agent")
}

func ResolvePiHome(flagHome string) PathSelection {
	if trimmed := strings.TrimSpace(flagHome); trimmed != "" {
		return PathSelection{Path: expandTildePath(trimmed), Source: "--pi-home"}
	}
	if envHome := strings.TrimSpace(os.Getenv(EnvPiHome)); envHome != "" {
		return PathSelection{Path: expandTildePath(envHome), Source: EnvPiHome}
	}
	if envDir := strings.TrimSpace(os.Getenv(EnvPiCodingAgentDir)); envDir != "" {
		return PathSelection{Path: expandTildePath(envDir), Source: EnvPiCodingAgentDir}
	}
	return PathSelection{Path: DefaultPiHomePath(), Source: "$HOME/.pi/agent"}
}

// ResolvePiSessionDir resolves Pi's session storage root in precedence order:
// explicit flag > PI_CODING_AGENT_SESSION_DIR > absolute/tilde sessionDir in
// <agentDir>/settings.json > default <agentDir>/sessions. Relative settings
// values depend on each launch cwd and are intentionally ignored here.
func ResolvePiSessionDir(agentDir, flagSessionDir string) PathSelection {
	if trimmed := strings.TrimSpace(flagSessionDir); trimmed != "" {
		return PathSelection{Path: expandTildePath(trimmed), Source: "--pi-session-dir"}
	}
	if envDir := strings.TrimSpace(os.Getenv(EnvPiSessionDir)); envDir != "" {
		return PathSelection{Path: expandTildePath(envDir), Source: EnvPiSessionDir}
	}
	if agentDir == "" {
		agentDir = DefaultPiHomePath()
	}
	if configured, ok := readPiSettingsSessionDir(agentDir); ok {
		return PathSelection{Path: configured, Source: "settings.json sessionDir"}
	}
	return PathSelection{Path: filepath.Join(agentDir, "sessions"), Source: "default Pi sessions"}
}

// ReadPiSettingsRelativeSessionDir returns a raw relative sessionDir configured
// in <agentDir>/settings.json when present, so discovery can surface a warning.
func ReadPiSettingsRelativeSessionDir(agentDir string) string {
	raw := readRawPiSettingsSessionDir(agentDir)
	if raw == "" || filepath.IsAbs(raw) || isTildePath(raw) {
		return ""
	}
	return raw
}

func readPiSettingsSessionDir(agentDir string) (string, bool) {
	raw := readRawPiSettingsSessionDir(agentDir)
	if raw == "" {
		return "", false
	}
	if !filepath.IsAbs(raw) && !isTildePath(raw) {
		return "", false
	}
	return expandTildePath(raw), true
}

func readRawPiSettingsSessionDir(agentDir string) string {
	if agentDir == "" {
		return ""
	}
	content, err := os.ReadFile(filepath.Join(agentDir, "settings.json"))
	if err != nil {
		return ""
	}
	var doc struct {
		SessionDir string `json:"sessionDir"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.SessionDir)
}

func isTildePath(path string) bool {
	return path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\")
}

func expandTildePath(path string) string {
	if !isTildePath(path) {
		return filepath.Clean(path)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Clean(path)
	}
	if path == "~" {
		return filepath.Clean(home)
	}
	return filepath.Clean(filepath.Join(home, path[2:]))
}

func WithAntigravityHome(path string) Option { return func(c *Config) { c.antigravityHome = path } }
func (c *Config) AntigravityHome() string    { return ResolveAntigravityHome(c.antigravityHome).Path }
func (c *Config) AntigravityHomeSource() string {
	return ResolveAntigravityHome(c.antigravityHome).Source
}
func ResolveAntigravityHome(path string) PathSelection {
	if path != "" {
		return PathSelection{Path: path, Source: "--antigravity-home"}
	}
	if path := os.Getenv(EnvAntigravityHome); path != "" {
		return PathSelection{Path: path, Source: EnvAntigravityHome}
	}
	home, _ := os.UserHomeDir()
	return PathSelection{Path: filepath.Join(home, ".gemini", "antigravity"), Source: "$HOME/.gemini/antigravity"}
}

type PathSelection struct {
	Path   string
	Source string
}

type Option func(*Config)

func WithDBPath(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.dbPath = path
		}
	}
}

func WithChannel(channel string) Option {
	return func(c *Config) {
		if channel != "" {
			c.channel = channel
		}
	}
}

func WithSource(source string) Option {
	return func(c *Config) {
		if source != "" {
			c.source = strings.TrimSpace(source)
		}
	}
}

func WithClaudeHome(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.claudeHome = path
		}
	}
}

func WithCodexHome(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.codexHome = path
		}
	}
}

func WithKimiHome(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.kimiHome = path
		}
	}
}

func WithQwenHome(path string) Option {
	return func(c *Config) {
		if path != "" {
			c.qwenHome = path
		}
	}
}

func New(opts ...Option) *Config {
	c := &Config{}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Config) DBPath() string {
	selection, _ := ResolveOpenCodeDB(c.dbPath, c.channel)
	return selection.Path
}

func (c *Config) DBPathSource() string {
	selection, _ := ResolveOpenCodeDB(c.dbPath, c.channel)
	return selection.Source
}

func (c *Config) Source() string {
	if c.source != "" {
		return c.source
	}
	return SourceOpenCode
}

func (c *Config) ClaudeHome() string {
	return ResolveClaudeHome(c.claudeHome).Path
}

func (c *Config) ClaudeHomeSource() string {
	return ResolveClaudeHome(c.claudeHome).Source
}

func (c *Config) CodexHome() string {
	return ResolveCodexHome(c.codexHome).Path
}

func (c *Config) CodexHomeSource() string {
	return ResolveCodexHome(c.codexHome).Source
}

func (c *Config) KimiHome() string {
	return ResolveKimiHome(c.kimiHome).Path
}

func (c *Config) KimiHomeSource() string {
	return ResolveKimiHome(c.kimiHome).Source
}

func (c *Config) QwenHome() string {
	return ResolveQwenHome(c.qwenHome).Path
}

func (c *Config) QwenHomeSource() string {
	return ResolveQwenHome(c.qwenHome).Source
}

func (c *Config) ConfigPath() string {
	return filepath.Join(XDGConfigHome(), AppName, AppName+".json")
}

func (c *Config) DataDir() string {
	return filepath.Join(XDGDataHome(), AppName)
}

func (c *Config) StateDir() string {
	return filepath.Join(XDGStateHome(), AppName)
}

func DefaultDBPath() string {
	return filepath.Join(XDGDataHome(), AppName, DefaultDBName)
}

func DefaultCacheDBPath() string {
	return filepath.Join(XDGDataHome(), DashboardAppName, "usage-cache.sqlite")
}

// DefaultSettingsDBPath is the durable dashboard settings database. Unlike the
// usage cache, settings stored here are user-authored and must survive rebuilds.
func DefaultSettingsDBPath() string {
	return filepath.Join(XDGDataHome(), DashboardAppName, "dashboard-settings.sqlite")
}

// DefaultClaudeRateLimitsPath is where the claude-statusline subcommand
// persists the latest Claude rate-limit snapshot for the dashboard to read.
// It lives next to the cache DB so `uninstall` removes it too.
func DefaultClaudeRateLimitsPath() string {
	return filepath.Join(XDGDataHome(), DashboardAppName, "claude-rate-limits.json")
}

// DefaultAssistantChatDBPath is the durable analytics-assistant chat history
// database. It lives next to the cache DB so `uninstall` removes it too, but
// unlike the cache it is never rebuilt from sources.
func DefaultAssistantChatDBPath() string {
	return filepath.Join(XDGDataHome(), DashboardAppName, "assistant-chat.sqlite")
}

// DefaultOpenCodeAuthPath is opencode's credential store, the fallback source
// for the MiniMax coding-plan API key when EnvMiniMaxAPIKey is unset.
func DefaultOpenCodeAuthPath() string {
	return filepath.Join(XDGDataHome(), AppName, "auth.json")
}

func ResolveCacheDB(flagDB string) PathSelection {
	if flagDB != "" {
		return PathSelection{Path: flagDB, Source: "--cache-db"}
	}
	if envPath := os.Getenv(EnvCacheDBPath); envPath != "" {
		return PathSelection{Path: envPath, Source: EnvCacheDBPath + " environment override"}
	}
	return PathSelection{Path: DefaultCacheDBPath(), Source: "default dashboard cache"}
}

func DefaultClaudeHomePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".claude")
}

func DefaultCodexHomePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".codex")
}

func DefaultKimiHomePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".kimi-code")
}

func DefaultQwenHomePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".qwen")
}

func ResolveOpenCodeDB(flagDB string, channel string) (PathSelection, error) {
	if flagDB != "" && channel != "" {
		return PathSelection{}, fmt.Errorf("use either --db or --channel, not both")
	}

	if flagDB != "" {
		return PathSelection{Path: flagDB, Source: "--db flag"}, nil
	}

	if channel != "" {
		return PathSelection{Path: ChannelDBPath(channel), Source: "channel " + channel}, nil
	}

	if envPath := os.Getenv(EnvDBPath); envPath != "" {
		return PathSelection{Path: envPath, Source: EnvDBPath + " environment override"}, nil
	}

	return PathSelection{Path: DetectChannelDB(""), Source: "auto-detected local OpenCode database"}, nil
}

func ResolveClaudeHome(flagHome string) PathSelection {
	if flagHome != "" {
		return PathSelection{Path: flagHome, Source: "--claude-home"}
	}

	if envHome := os.Getenv(EnvClaudeConfigDir); envHome != "" {
		return PathSelection{Path: envHome, Source: EnvClaudeConfigDir}
	}

	return PathSelection{Path: DefaultClaudeHomePath(), Source: "$HOME/.claude"}
}

func ResolveCodexHome(flagHome string) PathSelection {
	if flagHome != "" {
		return PathSelection{Path: flagHome, Source: "--codex-home"}
	}

	if envHome := os.Getenv(EnvCodexHome); envHome != "" {
		return PathSelection{Path: envHome, Source: EnvCodexHome}
	}

	return PathSelection{Path: DefaultCodexHomePath(), Source: "$HOME/.codex"}
}

func ResolveKimiHome(flagHome string) PathSelection {
	if flagHome != "" {
		return PathSelection{Path: flagHome, Source: "--kimi-home"}
	}

	if envHome := os.Getenv(EnvKimiCodeHome); envHome != "" {
		return PathSelection{Path: envHome, Source: EnvKimiCodeHome}
	}

	return PathSelection{Path: DefaultKimiHomePath(), Source: "$HOME/.kimi-code"}
}

func ResolveQwenHome(flagHome string) PathSelection {
	if flagHome != "" {
		return PathSelection{Path: flagHome, Source: "--qwen-home"}
	}

	if envHome := os.Getenv(EnvQwenCodeHome); envHome != "" {
		return PathSelection{Path: envHome, Source: EnvQwenCodeHome}
	}

	return PathSelection{Path: DefaultQwenHomePath(), Source: "$HOME/.qwen"}
}

func ChannelDBPath(channel string) string {
	if channel == "" || channel == "stable" {
		return filepath.Join(XDGDataHome(), AppName, StableChannelDBName)
	}

	safe := sanitizeChannel(channel)
	return filepath.Join(XDGDataHome(), AppName, "opencode-"+safe+".db")
}

func DetectChannelDB(channel string) string {
	if channel != "" {
		return ChannelDBPath(channel)
	}

	stablePath := ChannelDBPath("stable")
	if _, err := os.Stat(stablePath); err == nil {
		return stablePath
	}

	latestPath := ChannelDBPath("latest")
	if _, err := os.Stat(latestPath); err == nil {
		return latestPath
	}

	betaPath := ChannelDBPath("beta")
	if _, err := os.Stat(betaPath); err == nil {
		return betaPath
	}

	return stablePath
}

func XDGDataHome() string {
	if xdgData := os.Getenv("XDG_DATA_HOME"); xdgData != "" {
		return xdgData
	}

	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".local", "share")
}

func XDGConfigHome() string {
	if xdgConfig := os.Getenv("XDG_CONFIG_HOME"); xdgConfig != "" {
		return xdgConfig
	}

	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".config")
}

func XDGStateHome() string {
	if xdgState := os.Getenv("XDG_STATE_HOME"); xdgState != "" {
		return xdgState
	}

	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".local", "state")
}

func sanitizeChannel(channel string) string {
	var sb strings.Builder
	for _, r := range channel {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('-')
		}
	}
	return sb.String()
}

func DBExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func ValidateDBPath(path string) error {
	if path == "" {
		return nil
	}

	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("database file not found: %s", path)
		}
		return fmt.Errorf("failed to access database path: %w", err)
	}

	if info.IsDir() {
		return fmt.Errorf("database path is a directory, expected file: %s", path)
	}

	return nil
}
