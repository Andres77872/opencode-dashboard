// Package main is the entry point for opencode-dashboard CLI.
// The dashboard provides visibility into OpenCode AI assistant usage patterns
// via both a terminal UI (TUI) and web interface from a single binary.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"opencode-dashboard/internal/analyticsagent"
	usagecache "opencode-dashboard/internal/cache"
	"opencode-dashboard/internal/chatstore"
	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/pricingalias"
	"opencode-dashboard/internal/quota"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/claudecode"
	"opencode-dashboard/internal/source/codex"
	"opencode-dashboard/internal/source/kimicode"
	opencodesource "opencode-dashboard/internal/source/opencode"
	pisource "opencode-dashboard/internal/source/pi"
	"opencode-dashboard/internal/source/qwencode"
	"opencode-dashboard/internal/stats"
	"opencode-dashboard/internal/store"
	"opencode-dashboard/internal/tui"
	"opencode-dashboard/internal/uninstall"
	"opencode-dashboard/internal/update"
	"opencode-dashboard/internal/version"
	"opencode-dashboard/internal/web"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}

	switch args[0] {
	case "web":
		return cmdWeb(args[1:])
	case "tui":
		return cmdTUI(args[1:])
	case "version":
		return cmdVersion(args[1:])
	case "uninstall":
		return cmdUninstall(args[1:])
	case "update":
		return cmdUpdate(args[1:])
	case "claude-statusline":
		return cmdClaudeStatusline(args[1:])
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", args[0])
		printUsage()
		return fmt.Errorf("unknown command")
	}
}

func printUsage() {
	fmt.Println(`opencode-dashboard - Analytics dashboard for OpenCode

Usage:
  opencode-dashboard <command> [flags]

Commands:
  web        Run the local web dashboard and API server
  tui        Run the local terminal dashboard
  version    Print version and build metadata
  uninstall  Remove dashboard-owned local files
  update     Update to the latest release (or a specific version)
  claude-statusline  Claude Code statusline command that records Pro/Max
             rate limits for the dashboard quota view

Global help:
  opencode-dashboard help
  opencode-dashboard <command> --help

Examples:
  opencode-dashboard web
  opencode-dashboard web --host 0.0.0.0 --no-open
  opencode-dashboard web --port 9090 --channel latest
  opencode-dashboard web --db ~/.local/share/opencode/opencode-beta.db --no-open
  opencode-dashboard web --source opencode
  opencode-dashboard tui --channel stable
  opencode-dashboard version
  opencode-dashboard uninstall --dry-run
  opencode-dashboard update
  opencode-dashboard update --check
  opencode-dashboard update --version v0.1.20

Web flags:
  --host <addr>  Bind address (default: 127.0.0.1; use 0.0.0.0 for LAN access)
  --port <n>     Bind port (default: 7450)
  --allowed-hosts <names>  Comma-separated hostnames to serve, e.g. a reverse
                 proxy name (IP addresses and localhost are always allowed)
  --db <path>    Use an explicit OpenCode SQLite database path
  --cache-db <path>  Use an explicit dashboard cache SQLite database path
  --rebuild-cache    Remove the dashboard usage cache before starting
  --no-cache     Run without the dashboard cache
  --channel <c>  Resolve a channel-specific OpenCode DB (stable/latest/beta/custom)
  --source <id>  Initial data source (opencode, claude_code, codex, kimi_code, qwen_code, antigravity, or pi; default: opencode)
  --claude-home <dir>  Claude Code config directory for claude_code registration
  --codex-home <dir>   Codex config directory for codex registration
  --kimi-home <dir>    Kimi Code home directory for kimi_code registration
  --qwen-home <dir>    Qwen Code home directory for qwen_code registration
  --antigravity-home <dir>  Antigravity data directory
  --pi-home <dir>      Pi agent directory (default ~/.pi/agent)
  --pi-session-dir <dir>  Explicit Pi session directory override
  --no-open      Do not launch the browser automatically

TUI flags:
  --db <path>    Use an explicit OpenCode SQLite database path
  --cache-db <path>  Use an explicit dashboard cache SQLite database path
  --rebuild-cache    Remove the dashboard usage cache before starting
  --no-cache     Run without the dashboard cache
  --channel <c>  Resolve a channel-specific OpenCode DB
  --source <id>  Initial data source (opencode, claude_code, codex, kimi_code, qwen_code, antigravity, or pi)
  --claude-home <dir>  Claude Code config directory
  --codex-home <dir>   Codex config directory
  --kimi-home <dir>    Kimi Code home directory
  --qwen-home <dir>    Qwen Code home directory
  --antigravity-home <dir>  Antigravity data directory
  --pi-home <dir>      Pi agent directory
  --pi-session-dir <dir>  Explicit Pi session directory override

Uninstall flags:
  --dry-run      Show the removal plan only
  --force        Skip the confirmation prompt

Update flags:
  --check        Report current and latest versions, then exit (no install)
  --version <v>  Install a specific version instead of the latest
  --no-checksum  Skip release checksum verification in the installer
  --force        Reinstall even if already up to date

Claude statusline flags:
  --install      Write the statusLine entry into ~/.claude/settings.json
  --force        With --install, replace an existing statusLine config
  --file <path>  Rate-limit snapshot output path (default: dashboard data dir)`)
}

func cmdWeb(args []string) error {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	host := fs.String("host", web.DefaultHost, "address to bind (0.0.0.0 for LAN access)")
	port := fs.Int("port", web.DefaultPort, "port to bind")
	allowedHostsFlag := fs.String("allowed-hosts", "", "comma-separated hostnames the dashboard may be reached by (IP addresses and localhost are always allowed)")
	noOpen := fs.Bool("no-open", false, "do not open a browser")
	flags := registerDashboardFlags(fs, "remove the dashboard usage cache before serving")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: opencode-dashboard web [--host <addr>] [--port <n>] [--allowed-hosts <names>] [--db <path>] [--cache-db <path>] [--rebuild-cache] [--no-cache] [--channel <name>] [--source <id>] [--claude-home <dir>] [--codex-home <dir>] [--kimi-home <dir>] [--qwen-home <dir>] [--antigravity-home <dir>] [--pi-home <dir>] [--pi-session-dir <dir>] [--no-open]\n\n")
		fmt.Fprintf(fs.Output(), "Starts the web dashboard and API (default: http://%s:%d).\nUse --host 0.0.0.0 to allow access from your local network.\n\n", web.DefaultHost, web.DefaultPort)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return fmt.Errorf("web does not accept positional arguments")
	}
	addr, err := webListenAddress(*host, *port)
	if err != nil {
		return err
	}
	allowedHosts, err := webAllowedHosts(*allowedHostsFlag)
	if err != nil {
		return err
	}

	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	rt, err := openDashboardRuntime(ctx, fs, flags, logger)
	if err != nil {
		return err
	}
	defer rt.Close()
	registry, cacheRuntime, pricingAliases := rt.registry, rt.cache, rt.settings
	selectedSource := rt.startupSource
	selection, cacheSelection := rt.db, rt.cacheSelection
	claudeSelection, codexSelection, kimiSelection, qwenSelection := rt.claude, rt.codex, rt.kimi, rt.qwen

	chatLog := openAssistantChatStore(ctx, logger)
	if chatLog != nil {
		defer chatLog.Close()
	}
	assistantProviders := newWebAssistantProviderRegistry(pricingAliases, kimiSelection.Path)
	assistantService := newWebAnalyticsAgent(registry, cacheRuntime, logger, chatLog, assistantProviders)
	go func() {
		refreshCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		assistantProviders.RefreshAll(refreshCtx)
	}()

	var chatLogService web.AssistantChatStore
	if chatLog != nil {
		chatLogService = chatLog
	}
	server := web.NewServer(web.ServerOptions{
		Addr:               addr,
		AllowedHosts:       allowedHosts,
		Registry:           registry,
		Logger:             logger,
		Cache:              cacheRuntime,
		Quotas:             rt.quotas,
		Assistant:          assistantService,
		AssistantProviders: assistantProviders,
		ChatLog:            chatLogService,
		PricingAliases:     pricingAliases,
		PricingRates:       rt.pricingRates,
		SourceSettings:     pricingAliases,
	})
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	serverErr := make(chan error, 1)

	go func() {
		err := server.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	serverURL := webBrowserURL(*host, *port)
	fmt.Printf("opencode-dashboard %s\n", version.BuildInfo())
	fmt.Printf("listening:  %s\n", listener.Addr())
	fmt.Printf("web server: %s\n", serverURL)
	fmt.Printf("api base:   %s/api/v1\n", serverURL)
	if ip := net.ParseIP(*host); ip != nil && ip.IsUnspecified() {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			logger.Warn("could not discover network URLs", "error", err)
		}
		for _, networkURL := range webNetworkURLs(*host, *port, addrs) {
			fmt.Printf("network:    %s\n", networkURL)
		}
	}
	fmt.Printf("database:   %s\n", selection.Path)
	fmt.Printf("db source:  %s\n", selection.Source)
	printCacheStartup(cacheRuntime, cacheSelection)
	if pricingAliases != nil {
		fmt.Printf("settings:   %s (pricing aliases, assistant providers)\n", pricingAliases.Path())
	}
	fmt.Printf("source:     %s\n", selectedSource)
	if selectedSource == source.SourceClaudeCode || *flags.claudeHome != "" || os.Getenv(config.EnvClaudeConfigDir) != "" {
		fmt.Printf("claude:    %s (%s)\n", claudeSelection.Path, claudeSelection.Source)
	}
	if selectedSource == source.SourceCodex || *flags.codexHome != "" || os.Getenv(config.EnvCodexHome) != "" {
		fmt.Printf("codex:     %s (%s)\n", codexSelection.Path, codexSelection.Source)
	}
	if selectedSource == source.SourceKimiCode || *flags.kimiHome != "" || os.Getenv(config.EnvKimiCodeHome) != "" {
		fmt.Printf("kimi:      %s (%s)\n", kimiSelection.Path, kimiSelection.Source)
	}
	if selectedSource == source.SourceQwenCode || *flags.qwenHome != "" || os.Getenv(config.EnvQwenCodeHome) != "" {
		fmt.Printf("qwen:      %s (%s)\n", qwenSelection.Path, qwenSelection.Source)
	}
	if selectedSource == source.SourcePi || *flags.piHome != "" || *flags.piSessionDir != "" || os.Getenv(config.EnvPiHome) != "" || os.Getenv(config.EnvPiCodingAgentDir) != "" || os.Getenv(config.EnvPiSessionDir) != "" {
		fmt.Printf("pi:        %s (%s)\n", rt.pi.Path, rt.pi.Source)
		if *flags.piSessionDir != "" || os.Getenv(config.EnvPiSessionDir) != "" {
			fmt.Printf("pi logs:   %s (%s)\n", rt.piSessionDir.Path, rt.piSessionDir.Source)
		}
	}
	if _, err := os.Stat(config.DefaultClaudeRateLimitsPath()); os.IsNotExist(err) {
		if claudeStatuslineInstalled(claudeSelection.Path) {
			fmt.Println("claude quota: statusline configured — data appears after the next Claude Code response")
		} else {
			fmt.Println(`claude quota: automatic for OpenCode Claude Agent; standalone Claude Code: "opencode-dashboard claude-statusline --install" (Pro/Max)`)
		}
	}
	if web.HasAssets() {
		fmt.Println("frontend:   embedded assets")
	} else {
		fmt.Println("frontend:   placeholder page only (web assets not built yet)")
	}

	if !*noOpen {
		if err := web.OpenBrowser(serverURL); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to open browser: %v\n", err)
		} else {
			fmt.Printf("browser:    opened %s\n", serverURL)
		}
	}
	fmt.Println("ready:      press Ctrl+C to stop")

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serverErr:
		return fmt.Errorf("web server failed: %w", err)
	case <-signalCtx.Done():
		fmt.Fprintln(os.Stderr, "shutting down web server...")
	}

	if err := web.GracefulShutdown(context.Background(), server); err != nil {
		return err
	}

	return nil
}

// openPricingAliasStore opens the durable dashboard settings database. Alias
// state is part of pricing identity, so startup fails rather than silently
// treating an unreadable store as an intentionally empty alias set.
func openPricingAliasStore(ctx context.Context) (*pricingalias.Store, error) {
	store, err := pricingalias.Open(ctx, config.DefaultSettingsDBPath())
	if err != nil {
		return nil, fmt.Errorf("open dashboard settings: %w", err)
	}
	return store, nil
}

// openAssistantChatStore opens the durable assistant chat history database.
// Failures are logged and disable persistence without breaking the assistant.
func openAssistantChatStore(ctx context.Context, logger *slog.Logger) *chatstore.Store {
	store, err := chatstore.Open(ctx, config.DefaultAssistantChatDBPath())
	if err != nil {
		logger.Warn("analytics assistant: chat history persistence is disabled", "error", err)
		return nil
	}
	if store.Recreated() {
		// Assistant history is never migrated; say so rather than letting saved
		// conversations disappear silently.
		logger.Info("analytics assistant: saved conversations were reset for a new chat schema", "path", store.Path())
	}
	return store
}

// newWebAnalyticsAgent intentionally appears only in cmdWeb wiring. The TUI
// never constructs an outbound LLM client; its only network use is the
// provider quota lookups (Kimi, MiniMax) it shares with the web dashboard
// through dashboardRuntime.quotas.
func newWebAnalyticsAgent(registry *source.Registry, cacheIntegrity analyticsagent.CacheIntegrityProvider, logger *slog.Logger, chatLog *chatstore.Store, providers ...*analyticsagent.AssistantProviderRegistry) *analyticsagent.Service {
	if logger == nil {
		logger = slog.Default()
	}
	runTimeout, timeoutErr := config.AssistantRunTimeoutOverride()
	if timeoutErr != nil {
		logger.Warn("analytics assistant: invalid timeout override; using the default", "error", timeoutErr)
		runTimeout = 0
	}
	// A persisted signing key keeps saved conversation history replayable
	// across restarts; without it, signatures rotate with the process.
	var historyKey []byte
	if chatLog != nil {
		var keyErr error
		historyKey, keyErr = chatLog.HistoryKey(context.Background())
		if keyErr != nil {
			logger.Warn("analytics assistant: persisted history key unavailable; conversations will not survive restarts", "error", keyErr)
			historyKey = nil
		}
	}
	serviceWithoutClient := func() *analyticsagent.Service {
		options := analyticsagent.ServiceOptions{Registry: registry, CacheIntegrity: cacheIntegrity, RunTimeout: runTimeout, HistoryKey: historyKey}
		if len(providers) > 0 {
			options.ProviderRegistry = providers[0]
		}
		return analyticsagent.NewService(options)
	}
	if len(providers) > 0 && providers[0] != nil {
		return serviceWithoutClient()
	}
	key, err := config.ResolveMiniMaxAPIKey(config.DefaultOpenCodeAuthPath())
	if err != nil {
		logger.Warn("analytics assistant: MiniMax credential could not be resolved", "error", err)
		return serviceWithoutClient()
	}
	if key == "" {
		return serviceWithoutClient()
	}
	client, err := analyticsagent.NewMiniMaxClient(analyticsagent.MiniMaxClientConfig{
		APIKey:  key,
		BaseURL: config.MiniMaxBaseURLOverride(),
	})
	if err != nil {
		// The configuration error can contain the server-provided base URL. Keep
		// credentials or userinfo accidentally placed there out of logs.
		logger.Warn("analytics assistant: MiniMax client configuration is invalid")
		return serviceWithoutClient()
	}
	return analyticsagent.NewService(analyticsagent.ServiceOptions{Client: client, Registry: registry, CacheIntegrity: cacheIntegrity, RunTimeout: runTimeout, HistoryKey: historyKey})
}

func newWebAssistantProviderRegistry(settings *pricingalias.Store, kimiHome string) *analyticsagent.AssistantProviderRegistry {
	miniMax := func(context.Context) (string, string, error) {
		key, err := config.ResolveMiniMaxAPIKey(config.DefaultOpenCodeAuthPath())
		return config.MiniMaxBaseURLOverride(), key, err
	}
	kimi := func(ctx context.Context) (string, string, error) {
		if baseURL, key := config.KimiAPIConfiguration(); key != "" {
			return baseURL, key, nil
		}
		return quota.ResolveKimiAssistantCredential(ctx, kimiHome)
	}
	return analyticsagent.NewAssistantProviderRegistry(settings, miniMax, kimi, nil)
}

func cmdTUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	flags := registerDashboardFlags(fs, "remove the dashboard usage cache before running")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: opencode-dashboard tui [--db <path>] [--cache-db <path>] [--rebuild-cache] [--no-cache] [--channel <name>] [--source <id>] [--claude-home <dir>] [--codex-home <dir>] [--kimi-home <dir>] [--qwen-home <dir>] [--antigravity-home <dir>] [--pi-home <dir>] [--pi-session-dir <dir>]\n\n")
		fmt.Fprintln(fs.Output(), "Starts the local terminal dashboard. Switch source (S) and time range (T) live.")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return fmt.Errorf("tui does not accept positional arguments")
	}
	rt, err := openDashboardRuntime(context.Background(), fs, flags, nil)
	if err != nil {
		return err
	}
	defer rt.Close()

	return tui.Run(rt.registry, tui.Options{
		Version: version.BuildInfo(), Quotas: rt.quotas, IndexProgress: rt.cache.tuiIndexProgress,
	})
}

// dashboardFlags are the data-source and cache flags the web and tui commands
// share verbatim, so both front ends resolve the same databases and homes.
type dashboardFlags struct {
	dbPath          *string
	cacheDBPath     *string
	rebuildCache    *bool
	noCache         *bool
	channel         *string
	source          *string
	claudeHome      *string
	codexHome       *string
	kimiHome        *string
	qwenHome        *string
	antigravityHome *string
	piHome          *string
	piSessionDir    *string
}

// registerDashboardFlags declares the shared flags on fs. rebuildCacheUsage is
// the one help string that differs per command ("before serving"/"running").
func registerDashboardFlags(fs *flag.FlagSet, rebuildCacheUsage string) *dashboardFlags {
	return &dashboardFlags{
		dbPath:          fs.String("db", "", "explicit OpenCode SQLite database path"),
		cacheDBPath:     fs.String("cache-db", "", "explicit dashboard cache SQLite database path"),
		rebuildCache:    fs.Bool("rebuild-cache", false, rebuildCacheUsage),
		noCache:         fs.Bool("no-cache", false, "run without the dashboard usage cache"),
		channel:         fs.String("channel", "", "channel-specific OpenCode database to use"),
		source:          fs.String("source", string(source.SourceOpenCode), "initial data source: opencode, claude_code, codex, kimi_code, qwen_code, antigravity, or pi"),
		claudeHome:      fs.String("claude-home", "", "explicit Claude Code config directory"),
		codexHome:       fs.String("codex-home", "", "explicit Codex config directory"),
		kimiHome:        fs.String("kimi-home", "", "explicit Kimi Code home directory"),
		qwenHome:        fs.String("qwen-home", "", "explicit Qwen Code home directory"),
		antigravityHome: fs.String("antigravity-home", "", "Antigravity data directory (default ~/.gemini/antigravity)"),
		piHome:          fs.String("pi-home", "", "explicit Pi agent directory (default ~/.pi/agent)"),
		piSessionDir:    fs.String("pi-session-dir", "", "explicit Pi session directory override"),
	}
}

// dashboardRuntime is the one data layer behind both front ends: the source
// registry that serves /api/v1 and the quota service that serves
// /api/v1/quotas. cmdWeb exposes it over HTTP; cmdTUI reads it in-process, so
// the terminal dashboard can never drift onto a data path of its own.
type dashboardRuntime struct {
	registry       *source.Registry
	cache          *cacheRuntime
	cacheSelection config.PathSelection
	quotas         *quota.Service
	settings       *pricingalias.Store
	pricingRates   *source.CatalogIndex
	db             dbSelection
	// startupSource is the source both front ends open on: the --source flag
	// when given, otherwise the first enabled source with data.
	startupSource source.SourceID

	claude       config.PathSelection
	codex        config.PathSelection
	kimi         config.PathSelection
	qwen         config.PathSelection
	antigravity  config.PathSelection
	pi           config.PathSelection
	piSessionDir config.PathSelection
}

// Close releases the runtime in dependency order: sources, then the cache
// they read through, then the settings store both consult.
func (rt *dashboardRuntime) Close() {
	if rt == nil {
		return
	}
	if rt.registry != nil {
		_ = rt.registry.Close()
	}
	if rt.cache != nil {
		_ = rt.cache.Close()
	}
	if rt.settings != nil {
		_ = rt.settings.Close()
	}
}

// openDashboardRuntime is the shared bootstrap for cmdWeb and cmdTUI. From the
// parsed flags it resolves every source home and database, opens the settings
// store, the OpenCode store and the usage cache, registers the sources, picks
// the startup source, and builds the quota service. logger receives cache
// activity; nil keeps it silent (the TUI owns the terminal).
func openDashboardRuntime(ctx context.Context, fs *flag.FlagSet, flags *dashboardFlags, logger *slog.Logger) (*dashboardRuntime, error) {
	if err := validateCacheFlags(*flags.noCache, *flags.rebuildCache); err != nil {
		return nil, err
	}
	selectedSource, err := parseSourceSelection(*flags.source)
	if err != nil {
		return nil, err
	}
	piHomeSel := config.ResolvePiHome(*flags.piHome)
	rt := &dashboardRuntime{
		claude:       config.ResolveClaudeHome(*flags.claudeHome),
		codex:        config.ResolveCodexHome(*flags.codexHome),
		kimi:         config.ResolveKimiHome(*flags.kimiHome),
		qwen:         config.ResolveQwenHome(*flags.qwenHome),
		antigravity:  config.ResolveAntigravityHome(*flags.antigravityHome),
		pi:           piHomeSel,
		piSessionDir: config.ResolvePiSessionDir(piHomeSel.Path, *flags.piSessionDir),
	}
	rt.db, err = resolveDBSelection(*flags.dbPath, *flags.channel)
	if err != nil {
		return nil, err
	}

	rt.settings, err = openPricingAliasStore(ctx)
	if err != nil {
		return nil, err
	}
	settings, _, err := rt.settings.SourceSettings(ctx)
	if err != nil {
		_ = rt.settings.Close()
		return nil, err
	}
	explicitSource := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "source" {
			explicitSource = true
		}
	})
	if enabled, exists := settings[selectedSource]; exists && !enabled && explicitSource {
		_ = rt.settings.Close()
		return nil, source.DisabledSourceError{ID: selectedSource}
	}
	var st *store.Store
	if enabled, exists := settings[source.SourceOpenCode]; !exists || enabled {
		var openErr error
		st, openErr = openValidatedStore(ctx, rt.db.Path)
		if openErr != nil && explicitSource && selectedSource == source.SourceOpenCode {
			_ = rt.settings.Close()
			return nil, openErr
		}
	}
	closeEarly := func() {
		if st != nil {
			_ = st.Close()
		}
		_ = rt.settings.Close()
	}

	rt.cacheSelection = config.ResolveCacheDB(*flags.cacheDBPath)
	rt.cache, err = openCacheRuntime(ctx, rt.cacheSelection, *flags.rebuildCache, *flags.noCache)
	if err != nil {
		closeEarly()
		return nil, err
	}
	rt.cache.SetLogger(logger)
	rt.pricingRates = source.NewCatalogIndex()
	rt.registry, err = buildWebRegistry(
		rt.cache, st, rt.db, selectedSource,
		rt.claude, *flags.claudeHome, rt.codex, *flags.codexHome,
		extraRegistrySelection{
			kimi:           &homeRegistrySelection{selection: rt.kimi, explicitHome: *flags.kimiHome},
			qwen:           &homeRegistrySelection{selection: rt.qwen, explicitHome: *flags.qwenHome},
			antigravity:    &homeRegistrySelection{selection: rt.antigravity, explicitHome: *flags.antigravityHome},
			pi:             &piRegistrySelection{selection: rt.pi, explicitHome: *flags.piHome, explicitSessionDir: *flags.piSessionDir},
			preferences:    rt.settings,
			pricingAliases: rt.settings,
			pricingRates:   rt.pricingRates,
		},
	)
	if err != nil {
		_ = rt.cache.Close()
		closeEarly()
		return nil, err
	}
	if !explicitSource {
		for _, info := range rt.registry.List(ctx) {
			if info.Enabled && info.Available {
				rt.registry.SetStartupID(info.ID)
				selectedSource = info.ID
				break
			}
		}
	}
	rt.startupSource = selectedSource

	rt.quotas = quota.NewService(quota.Options{
		CodexHome:          rt.codex.Path,
		ClaudeSnapshotPath: config.DefaultClaudeRateLimitsPath(),
		OpenCodeDBPath:     rt.db.Path,
		KimiHome:           rt.kimi.Path,
		MiniMaxAuthPath:    config.DefaultOpenCodeAuthPath(),
		SourceEnabled:      rt.registry.Enabled,
	})
	return rt, nil
}

func cmdVersion(args []string) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	short := fs.Bool("short", false, "print only the version string")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: opencode-dashboard version [--short]\n")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("version does not accept positional arguments")
	}

	if *short {
		fmt.Println(version.Version)
		return nil
	}

	fmt.Printf("opencode-dashboard %s\n", version.BuildInfo())
	return nil
}

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	dryRun := fs.Bool("dry-run", false, "show the removal plan only")
	force := fs.Bool("force", false, "skip confirmation")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: opencode-dashboard uninstall [--dry-run] [--force]\n\n")
		fmt.Fprintln(fs.Output(), "Removes dashboard-owned local files only. OpenCode databases and config are never touched.")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return fmt.Errorf("uninstall does not accept positional arguments")
	}

	plan, err := uninstall.Plan()
	if err != nil {
		return err
	}

	printUninstallPlan(plan)
	if *dryRun {
		fmt.Println("dry-run: no files were removed")
		return nil
	}
	if !plan.HasRemovals() {
		fmt.Println("nothing to remove")
		return nil
	}

	if !*force {
		confirmed, err := confirmRemoval(os.Stdin)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Println("uninstall cancelled")
			return nil
		}
	}

	result, err := uninstall.Execute(plan)
	for _, target := range result.Removed {
		fmt.Printf("removed: %s (%s)\n", target.Path, target.Kind)
	}
	for _, target := range result.Skipped {
		if target.Reason == "" {
			continue
		}
		fmt.Printf("kept:    %s (%s: %s)\n", target.Path, target.Kind, target.Reason)
	}
	if err != nil {
		return err
	}

	if len(result.Removed) == 0 {
		fmt.Println("nothing was removed")
		return nil
	}

	fmt.Println("uninstall complete")
	return nil
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	check := fs.Bool("check", false, "report versions only; do not install")
	targetVersion := fs.String("version", "", "install a specific version instead of latest")
	noChecksum := fs.Bool("no-checksum", false, "skip checksum verification in the installer")
	force := fs.Bool("force", false, "reinstall even if already up to date")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: opencode-dashboard update [--check] [--version <v>] [--no-checksum] [--force]\n\n")
		fmt.Fprintln(fs.Output(), "Updates opencode-dashboard by running the official installer into ~/.local/bin.")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return fmt.Errorf("update does not accept positional arguments")
	}

	// The installer is bash-only and releases target linux/darwin.
	if runtime.GOOS == "windows" {
		return fmt.Errorf("update is not supported on windows; download a release from https://github.com/%s/releases", update.Repo)
	}

	current := version.Version
	fmt.Printf("Current version: %s\n", current)

	ctx := context.Background()
	var latest string
	if *targetVersion != "" {
		latest = update.NormalizeTag(*targetVersion)
		fmt.Printf("Target version:  %s\n", latest)
	} else {
		resolved, err := update.LatestRelease(ctx, http.DefaultClient)
		if err != nil {
			return fmt.Errorf("look up latest release: %w", err)
		}
		latest = resolved
		fmt.Printf("Latest version:  %s\n", latest)
	}

	cmp, comparable := update.CompareVersions(current, latest)
	upToDate := comparable && cmp >= 0

	if *check {
		switch {
		case !comparable:
			fmt.Printf("Cannot compare %q to %q; run update to (re)install.\n", current, latest)
		case upToDate:
			fmt.Println("Already up to date.")
		default:
			fmt.Printf("Update available: %s -> %s\n", current, latest)
		}
		return nil
	}

	if upToDate && !*force {
		fmt.Println("Already up to date.")
		return nil
	}

	// Warn if the running binary is not the one the installer will replace.
	if exe, err := os.Executable(); err == nil {
		if installed, derr := update.DefaultInstallPath(); derr == nil {
			if resolved := update.ResolveExecutable(exe); resolved != installed {
				fmt.Printf("note: running binary is %s\n", resolved)
				fmt.Printf("      the installer updates %s and will not replace this binary.\n", installed)
			}
		}
	}

	fmt.Printf("Updating to %s...\n", latest)
	if err := update.RunInstaller(ctx, http.DefaultClient, update.RunOptions{
		Version:    latest,
		NoChecksum: *noChecksum,
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
	}); err != nil {
		return fmt.Errorf("run installer: %w", err)
	}

	if comparable && !upToDate {
		fmt.Printf("Updated %s -> %s\n", current, latest)
	} else {
		fmt.Printf("Installed %s\n", latest)
	}
	return nil
}

type dbSelection struct {
	Path   string
	Source string
}

// autoSyncInterval paces the periodic background consolidation. The finality
// cutoff only advances once per clock hour, so roughly every other tick
// short-circuits into a cheap watermark verification and one tick per hour
// does a real one-hour incremental collect. It also retries sources whose
// startup sync failed well inside the read-staleness window.
const autoSyncInterval = 30 * time.Minute

type cacheRuntime struct {
	mu             sync.Mutex
	store          *usagecache.Store
	path           string
	source         string
	registry       *source.Registry
	order          []source.SourceID
	live           map[source.SourceID]source.Source
	cached         map[source.SourceID]bool
	pendingInitial []source.SourceID
	pendingPricing map[source.SourceID]struct{}
	job            cacheJobState
	wrappers       map[source.SourceID]*usagecache.CachedSource
	sourceCancel   context.CancelFunc
	disabled       bool
	logger         *slog.Logger

	// lifeCtx cancels in-flight sync jobs and stops the auto-sync loop at
	// shutdown; autoDone (guarded by mu) is closed when the loop exits.
	lifeCtx    context.Context
	lifeCancel context.CancelFunc
	autoDone   chan struct{}
	jobWG      sync.WaitGroup
}

// lifecycleCtx is the context sync jobs run under; falls back to Background
// for runtimes constructed without openCacheRuntime (tests).
func (c *cacheRuntime) lifecycleCtx() context.Context {
	if c != nil && c.lifeCtx != nil {
		return c.lifeCtx
	}
	return context.Background()
}

// SetLogger directs cache runtime and store activity logs to l.
func (c *cacheRuntime) SetLogger(l *slog.Logger) {
	if c == nil || l == nil {
		return
	}
	c.logger = l
	if c.store != nil {
		c.store.SetLogger(l)
	}
}

func (c *cacheRuntime) log() *slog.Logger {
	if c == nil || c.logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return c.logger
}

type cacheJobState struct {
	// Keep the initial targets after they leave the queue. A source becomes
	// usable by the terminal as soon as its cached wrapper is registered.
	initial         []source.SourceID
	Running         bool
	Status          string
	Mode            usagecache.SyncMode
	Target          string
	CurrentSourceID source.SourceID
	Total           int
	Completed       int
	Phase           string
	ItemsDone       int64
	ItemsTotal      int64
	SafeCutoffMS    int64
	StartedAtMS     int64
	UpdatedAtMS     int64
	FinishedAtMS    int64
	Error           string
	Logs            []web.CacheLogEntry
}

func resolveDBSelection(flagDB string, channel string) (dbSelection, error) {
	selection, err := config.ResolveOpenCodeDB(flagDB, channel)
	if err != nil {
		return dbSelection{}, err
	}
	return dbSelection{Path: selection.Path, Source: selection.Source}, nil
}

func parseSourceSelection(value string) (source.SourceID, error) {
	selected := strings.TrimSpace(value)
	if selected == "" {
		return source.SourceOpenCode, nil
	}
	switch source.SourceID(selected) {
	case source.SourceOpenCode, source.SourceClaudeCode, source.SourceCodex, source.SourceKimiCode, source.SourceQwenCode, source.SourceAntigravity, source.SourcePi:
		return source.SourceID(selected), nil
	case source.SourceID("both"):
		return "", fmt.Errorf("--source=both is unsupported in v1; select one source at a time")
	default:
		return "", fmt.Errorf("invalid --source %q (supported: opencode, claude_code, codex, kimi_code, qwen_code, antigravity, pi)", selected)
	}
}

func validateCacheFlags(noCache, rebuildCache bool) error {
	if noCache && rebuildCache {
		return fmt.Errorf("--no-cache cannot be combined with --rebuild-cache")
	}
	return nil
}

func (c *cacheRuntime) journalStore() source.JournalStore {
	if c == nil || c.disabled || c.store == nil {
		return nil
	}
	return c.store
}

func openCacheRuntime(ctx context.Context, selection config.PathSelection, rebuild bool, disabled bool) (*cacheRuntime, error) {
	runtime := &cacheRuntime{
		path:           selection.Path,
		source:         selection.Source,
		live:           make(map[source.SourceID]source.Source),
		cached:         make(map[source.SourceID]bool),
		pendingPricing: make(map[source.SourceID]struct{}),
		disabled:       disabled,
	}
	if disabled {
		return runtime, nil
	}
	if rebuild {
		if err := removeCacheDB(selection.Path); err != nil {
			return nil, err
		}
	}
	cacheStore, err := usagecache.Open(ctx, selection.Path)
	if err != nil {
		return nil, err
	}
	runtime.store = cacheStore
	runtime.lifeCtx, runtime.lifeCancel = context.WithCancel(context.Background())
	return runtime, nil
}

func printCacheStartup(cache *cacheRuntime, selection config.PathSelection) {
	switch {
	case cache == nil || cache.disabled:
		fmt.Println("cache:      disabled")
	case cache.hasCachedSources():
		fmt.Printf("cache:      %s (%s, active for ready sources)\n", selection.Path, selection.Source)
	default:
		fmt.Printf("cache:      %s (%s, sync available in web UI)\n", selection.Path, selection.Source)
	}
}

func (c *cacheRuntime) hasCachedSources() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cached := range c.cached {
		if cached {
			return true
		}
	}
	return false
}

func (c *cacheRuntime) Close() error {
	if c == nil {
		return nil
	}
	if c.lifeCancel != nil {
		c.lifeCancel() // aborts in-flight jobs and stops the auto-sync loop
	}
	c.mu.Lock()
	done := c.autoDone
	c.mu.Unlock()
	if done != nil {
		<-done
	}
	c.jobWG.Wait()
	if c.store == nil {
		return nil
	}
	return c.store.Close()
}

type homeRegistrySelection struct {
	selection    config.PathSelection
	explicitHome string
}

type piRegistrySelection struct {
	selection          config.PathSelection
	explicitHome       string
	explicitSessionDir string
}

// extraRegistrySelection carries the optional home-directory sources. A nil
// entry means the caller did not configure that source, so its default home
// is never probed (tests rely on this isolation).
type extraRegistrySelection struct {
	kimi           *homeRegistrySelection
	qwen           *homeRegistrySelection
	antigravity    *homeRegistrySelection
	pi             *piRegistrySelection
	preferences    source.Preferences
	pricingAliases source.PricingAliasResolver
	// pricingRates lets one source price a model from another source's bundled
	// catalog. It is bound to the registry once every source is registered,
	// because the sources it indexes are constructed before the registry exists.
	pricingRates *source.CatalogIndex
}

func buildWebRegistry(cache *cacheRuntime, st *store.Store, selection dbSelection, startup source.SourceID, claudeSelection config.PathSelection, explicitClaudeHome string, codexSelection config.PathSelection, explicitCodexHome string, extraOptions ...extraRegistrySelection) (*source.Registry, error) {
	registry := source.NewRegistry(source.SourceOpenCode)
	registry.SetStartupID(startup)
	var extra extraRegistrySelection
	if len(extraOptions) > 0 {
		extra = extraOptions[0]
	}
	if extra.preferences != nil {
		return buildConfiguredRegistry(cache, st, selection, startup, claudeSelection, codexSelection, extra)
	}
	// A typed nil would satisfy the interface and hide the "no index" case from
	// the sources, so an absent index stays a nil interface.
	var pricingRates source.PricingRateIndex
	if extra.pricingRates != nil {
		pricingRates = extra.pricingRates
	}
	if cache != nil {
		cache.registry = registry
	}
	if st != nil {
		openSrc := opencodesource.New(st, opencodesource.WithPath(selection.Path, selection.Source))
		if err := registerCachedSource(context.Background(), registry, cache, openSrc); err != nil {
			return nil, err
		}
	} else if err := registry.RegisterUnavailable(source.SourceInfo{
		ID:         source.SourceOpenCode,
		Label:      "OpenCode",
		Kind:       "sqlite",
		Path:       selection.Path,
		PathSource: selection.Source,
		ReadOnly:   true,
		LocalOnly:  true,
		Capabilities: []string{
			"overview", "daily", "models", "tools", "projects", "sessions", "messages", "config",
		},
		Diagnostics: source.SourceDiagnostics{
			Status: "unavailable",
			Reason: "OpenCode database is not available or schema is invalid",
		},
		CostPolicy: source.CostPolicy{Status: string(stats.CostMissing), Currency: "USD", Note: "OpenCode database is unavailable"},
		Privacy:    source.PrivacyInfo{ReadOnly: true, LocalOnly: true, Redaction: true},
	}); err != nil {
		return nil, err
	}

	claude := claudecode.New(claudecode.Options{Journal: cache.journalStore(), ClaudeHome: claudeSelection.Path, PathSource: claudeSelection.Source, PricingAliases: extra.pricingAliases, PricingRates: pricingRates})
	claudeInfo := claude.Info(context.Background())
	claudeConfigured := startup == source.SourceClaudeCode || explicitClaudeHome != "" || os.Getenv(config.EnvClaudeConfigDir) != ""
	if claudeInfo.Available {
		if err := registerCachedSource(context.Background(), registry, cache, claude); err != nil {
			return nil, err
		}
	} else if claudeConfigured {
		if err := registry.RegisterUnavailable(claudeInfo); err != nil {
			return nil, err
		}
	}

	codexSrc := codex.New(codex.Options{Journal: cache.journalStore(), CodexHome: codexSelection.Path, PathSource: codexSelection.Source, PricingAliases: extra.pricingAliases, PricingRates: pricingRates})
	codexInfo := codexSrc.Info(context.Background())
	codexConfigured := startup == source.SourceCodex || explicitCodexHome != "" || os.Getenv(config.EnvCodexHome) != ""
	if codexInfo.Available {
		if err := registerCachedSource(context.Background(), registry, cache, codexSrc); err != nil {
			return nil, err
		}
	} else if codexConfigured {
		if err := registry.RegisterUnavailable(codexInfo); err != nil {
			return nil, err
		}
	}

	if extra.kimi != nil {
		kimiSelection := extra.kimi.selection
		if kimiSelection.Path == "" {
			kimiSelection = config.ResolveKimiHome("")
		}
		explicitKimiHome := extra.kimi.explicitHome
		kimiSrc := kimicode.New(kimicode.Options{KimiHome: kimiSelection.Path, PathSource: kimiSelection.Source, PricingAliases: extra.pricingAliases, PricingRates: pricingRates})
		kimiInfo := kimiSrc.Info(context.Background())
		kimiConfigured := startup == source.SourceKimiCode || explicitKimiHome != "" || os.Getenv(config.EnvKimiCodeHome) != ""
		if kimiInfo.Available {
			if err := registerCachedSource(context.Background(), registry, cache, kimiSrc); err != nil {
				return nil, err
			}
		} else if kimiConfigured {
			if err := registry.RegisterUnavailable(kimiInfo); err != nil {
				return nil, err
			}
		}
	}

	if extra.qwen != nil {
		qwenSelection := extra.qwen.selection
		if qwenSelection.Path == "" {
			qwenSelection = config.ResolveQwenHome("")
		}
		explicitQwenHome := extra.qwen.explicitHome
		qwenSrc := qwencode.New(qwencode.Options{QwenHome: qwenSelection.Path, PathSource: qwenSelection.Source, PricingAliases: extra.pricingAliases, PricingRates: pricingRates})
		qwenInfo := qwenSrc.Info(context.Background())
		qwenConfigured := startup == source.SourceQwenCode || explicitQwenHome != "" || os.Getenv(config.EnvQwenCodeHome) != ""
		if qwenInfo.Available {
			if err := registerCachedSource(context.Background(), registry, cache, qwenSrc); err != nil {
				return nil, err
			}
		} else if qwenConfigured {
			if err := registry.RegisterUnavailable(qwenInfo); err != nil {
				return nil, err
			}
		}
	}

	if extra.pi != nil {
		piSelection := extra.pi.selection
		if piSelection.Path == "" {
			piSelection = config.ResolvePiHome("")
		}
		explicitPiHome := extra.pi.explicitHome
		explicitPiSessionDir := extra.pi.explicitSessionDir
		piSrc := pisource.New(pisource.Options{
			PiHome:         piSelection.Path,
			PathSource:     piSelection.Source,
			SessionDir:     explicitPiSessionDir,
			PricingAliases: extra.pricingAliases,
			PricingRates:   pricingRates,
		})
		piInfo := piSrc.Info(context.Background())
		piConfigured := startup == source.SourcePi || explicitPiHome != "" || explicitPiSessionDir != "" ||
			os.Getenv(config.EnvPiHome) != "" || os.Getenv(config.EnvPiCodingAgentDir) != "" || os.Getenv(config.EnvPiSessionDir) != ""
		if piInfo.Available {
			if err := registerCachedSource(context.Background(), registry, cache, piSrc); err != nil {
				return nil, err
			}
		} else if piConfigured {
			if err := registry.RegisterUnavailable(piInfo); err != nil {
				return nil, err
			}
		}
	}

	// The index reads bundled catalogs off the registry, so it can only be bound
	// once every source is registered.
	extra.pricingRates.Bind(registry)

	cache.startPendingInitialSync()
	cache.startAutoSync()
	return registry, nil
}

// startAutoSync launches the periodic background consolidation loop (idempotent).
func (c *cacheRuntime) startAutoSync() {
	if c == nil || c.disabled || c.store == nil {
		return
	}
	c.mu.Lock()
	if c.autoDone != nil {
		c.mu.Unlock()
		return
	}
	done := make(chan struct{})
	c.autoDone = done
	c.mu.Unlock()
	go c.autoSyncLoop(done)
}

func (c *cacheRuntime) autoSyncLoop(done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(autoSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.lifecycleCtx().Done():
			return
		case <-ticker.C:
			c.runAutoSyncTick()
		}
	}
}

// runAutoSyncTick runs one periodic incremental consolidation of every
// currently-available source, so the cache stays warm without reads or manual
// syncs and sources that failed their startup sync get retried. It runs
// synchronously in the loop goroutine so ticks never overlap; a running
// manual/startup job wins and the tick is skipped. The tick reuses the normal
// job state, so it is visible in the cache status API like any other sync.
func (c *cacheRuntime) runAutoSyncTick() {
	if c != nil && c.registry != nil {
		if err := c.registry.RefreshPreferences(c.lifecycleCtx()); err != nil {
			return
		}
	}
	if c == nil || c.disabled || c.store == nil {
		return
	}
	available := make([]source.Source, 0)
	for _, src := range c.sourceSnapshot() { // no locks held during Info discovery scans
		if src.Info(c.lifecycleCtx()).Available {
			available = append(available, src)
		}
	}
	if len(available) == 0 {
		return
	}
	cutoff := usagecache.DefaultSafeCutoff(time.Now().UTC())
	c.mu.Lock()
	if c.job.Running {
		c.mu.Unlock()
		return
	}
	// The tick targets every remembered source, superseding any initial-sync
	// queue that never got to run (startPendingInitialSync skips while a job
	// is running and is never re-invoked).
	c.pendingInitial = nil
	c.startJobLocked("auto", available, usagecache.SyncModeIncremental, cutoff)
	c.mu.Unlock()
	c.log().Debug("cache: periodic auto-sync tick", "sources", len(available))
	c.runSyncJob(c.lifecycleCtx(), available, usagecache.SyncModeIncremental, cutoff)
}

// knownSourceIDs snapshots every remembered source id — including currently
// unavailable ones, which must never be treated as prunable.
func (c *cacheRuntime) knownSourceIDs() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, string(id))
	}
	return out
}

func registerCachedSource(ctx context.Context, registry *source.Registry, cache *cacheRuntime, src source.Source) error {
	if cache != nil {
		cache.rememberSource(src)
	}
	if cache == nil || cache.store == nil || cache.disabled {
		return registry.Register(src)
	}
	need, err := cache.store.Readiness(ctx, src.Info(ctx))
	if err != nil {
		return err
	}
	if need.Needed && (need.PricingChange || need.Status.Status != "ready") {
		// Empty/unhealthy caches and pricing-identity mismatches serve live raw
		// reads until startup sync completes. Serving a ready-but-stale pricing
		// cache would mix old historical costs with newly aliased recent data.
		cache.queueInitialSync(sourceIDOf(src))
		return registry.Register(src)
	}
	// A ready cache is served even when the source fingerprint changed: reads
	// gap-fill the window since the finality cutoff from raw data on demand.
	cache.markCached(sourceIDOf(src))
	return registry.Register(cache.wrapSource(src, sourceIDOf(src)))
}

func (c *cacheRuntime) queueInitialSync(id source.SourceID) {
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.sourceEnabled(id) {
		return
	}
	for _, queued := range c.pendingInitial {
		if queued == id {
			return
		}
	}
	c.pendingInitial = append(c.pendingInitial, id)
}

// startPendingInitialSync launches a background sync for sources that had no
// usable cache at startup, so the dashboard becomes cache-backed without a
// manual resync.
func (c *cacheRuntime) startPendingInitialSync() {
	if c == nil || c.disabled || c.store == nil || c.lifecycleCtx().Err() != nil {
		return
	}
	cutoff := usagecache.DefaultSafeCutoff(time.Now().UTC())
	c.mu.Lock()
	if c.job.Running || len(c.pendingInitial) == 0 {
		// The queue is deliberately kept when a job is already running: the
		// periodic auto-sync tick clears it while targeting every remembered
		// source, so queued sources still get consolidated.
		c.mu.Unlock()
		return
	}
	initial := c.pendingInitial
	targets := make([]source.Source, 0, len(initial))
	for _, id := range initial {
		if src := c.live[id]; src != nil && c.sourceEnabled(id) {
			targets = append(targets, src)
		}
	}
	c.pendingInitial = nil
	if len(targets) == 0 {
		c.mu.Unlock()
		return
	}
	c.startJobLocked("startup", targets, usagecache.SyncModeIncremental, cutoff)
	c.job.initial = initial
	c.mu.Unlock()
	ids := make([]string, 0, len(targets))
	for _, src := range targets {
		ids = append(ids, string(sourceIDOf(src)))
	}
	c.log().Info("cache: starting initial background consolidation; views serve live data until it finishes",
		"sources", strings.Join(ids, ","))
	c.launchSyncJob(targets, usagecache.SyncModeIncremental, cutoff)
}

// tuiIndexProgress only inspects in-memory job state. Polling the terminal
// must not trigger discovery, read the database, or block the sync worker.
func (c *cacheRuntime) tuiIndexProgress() tui.IndexProgress {
	var progress tui.IndexProgress
	if c == nil || c.disabled || c.store == nil {
		return progress
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	include := func(ids []source.SourceID) {
		for _, id := range ids {
			if !c.cached[id] && c.sourceEnabled(id) {
				progress.Pending = append(progress.Pending, id)
				if id == c.job.CurrentSourceID {
					progress.Current = id
					progress.Done, progress.Total = c.job.ItemsDone, c.job.ItemsTotal
				}
			}
		}
	}
	if c.job.Running {
		include(c.job.initial)
	}
	include(c.pendingInitial)
	return progress
}

func (c *cacheRuntime) rememberSource(src source.Source) {
	id := sourceIDOf(src)
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live == nil {
		c.live = make(map[source.SourceID]source.Source)
	}
	if c.cached == nil {
		c.cached = make(map[source.SourceID]bool)
	}
	if _, ok := c.live[id]; !ok {
		c.order = append(c.order, id)
	}
	c.live[id] = src
}

func (c *cacheRuntime) markCached(id source.SourceID) {
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached == nil {
		c.cached = make(map[source.SourceID]bool)
	}
	c.cached[id] = true
}

func sourceIDOf(src source.Source) source.SourceID {
	if src == nil {
		return ""
	}
	return src.Info(context.Background()).ID
}

func (c *cacheRuntime) Status(ctx context.Context) (web.CacheStatusResponse, error) {
	if c == nil {
		return web.CacheStatusResponse{Enabled: false}, nil
	}
	resp := web.CacheStatusResponse{
		Enabled: !c.disabled && c.store != nil,
		Path:    c.path,
		Source:  c.source,
	}
	if !resp.Enabled {
		return resp, nil
	}
	// Snapshot the job before reading per-source flags: the job marks sources
	// cached before it finishes, so a "complete" snapshot can never be paired
	// with stale cached=false flags read afterwards.
	resp.Sync = c.jobSnapshot()
	for _, src := range c.sourceSnapshot() {
		info := src.Info(ctx)
		item := web.CacheSourceStatus{
			SourceID:  string(info.ID),
			Label:     info.Label,
			Available: info.Available,
			Cached:    c.isCached(info.ID),
		}
		if item.Cached {
			resp.Active = true
		}
		if info.Available {
			need, err := c.store.Readiness(ctx, info)
			if err != nil {
				item.NeedsSync = true
				item.Status = "error"
				item.Reason = err.Error()
			} else {
				// Ordinary content drift self-heals through gap-fill, but a pricing
				// identity mismatch requires immediate historical repricing even when
				// the previously persisted cache status was ready.
				item.NeedsSync = need.PricingChange || (need.Needed && need.Status.Status != "ready")
				if item.NeedsSync {
					item.Reason = need.Reason
				}
				item.Status = need.Status.Status
				item.LastSyncedMS = need.Status.LastSynced
				item.SafeCutoffMS = need.Status.LastSafeCutoff
				item.FreshThroughMS = need.Status.FreshThrough
				if fill, ok := c.store.FillState(item.SourceID); ok {
					item.FillAttemptMS = fill.AttemptMS
					item.FillError = fill.ErrMsg
				}
				if gap, ok := c.store.GapState(item.SourceID); ok {
					item.RecentAttemptMS = gap.AttemptMS
					item.RecentError = gap.ErrMsg
				}
				if item.LastSyncedMS > resp.LastUpdatedMS {
					resp.LastUpdatedMS = item.LastSyncedMS
				}
			}
		} else {
			item.Status = "unavailable"
			item.Reason = info.Diagnostics.Reason
		}
		resp.Sources = append(resp.Sources, item)
	}
	if resp.Sync != nil && resp.Sync.UpdatedAtMS > resp.LastUpdatedMS {
		resp.LastUpdatedMS = resp.Sync.UpdatedAtMS
	}
	return resp, nil
}

// AnalyticsCacheIntegrity exposes only normalized aggregate cache flags. Raw
// paths, timestamps, labels, reasons, and errors remain inside the dashboard.
func (c *cacheRuntime) AnalyticsCacheIntegrity(ctx context.Context) (analyticsagent.CacheIntegritySnapshot, error) {
	status, err := c.Status(ctx)
	if err != nil {
		return analyticsagent.CacheIntegritySnapshot{}, err
	}
	result := analyticsagent.CacheIntegritySnapshot{Enabled: status.Enabled}
	if status.Sync != nil {
		result.SyncRunning = status.Sync.Running
	}
	result.Sources = make([]analyticsagent.CacheIntegritySource, 0, len(status.Sources))
	for _, item := range status.Sources {
		normalizedStatus := strings.ToLower(strings.TrimSpace(item.Status))
		switch normalizedStatus {
		case "ready", "syncing", "pending", "error", "unavailable":
		default:
			normalizedStatus = "unknown"
		}
		result.Sources = append(result.Sources, analyticsagent.CacheIntegritySource{
			SourceID:               item.SourceID,
			Cached:                 item.Cached,
			NeedsSync:              item.NeedsSync,
			Status:                 normalizedStatus,
			FillFailed:             item.FillError != "",
			RecentWindowIncomplete: item.RecentError != "",
		})
	}
	return result, nil
}

// RecentWarnings reports sources whose latest live read of the recent
// (post-cutoff) window failed, so their newest hours are currently served
// cache-only. In-memory only — safe on every request.
func (c *cacheRuntime) RecentWarnings(context.Context) []web.SourceWarning {
	if c == nil || c.disabled || c.store == nil {
		return nil
	}
	var warnings []web.SourceWarning
	c.mu.Lock()
	ids := append([]source.SourceID(nil), c.order...)
	c.mu.Unlock()
	for _, id := range ids {
		if gap, ok := c.store.GapState(string(id)); c.sourceEnabled(id) && ok && gap.ErrMsg != "" {
			warnings = append(warnings, web.SourceWarning{
				SourceID: string(id),
				Message:  "recent activity is temporarily incomplete: " + gap.ErrMsg,
			})
		}
	}
	return warnings
}

// NotifyPricingChange starts or queues a targeted incremental sync. The cache
// store compares the source's effective pricing identity and promotes this to a
// full historical recollection when an alias revision changed.
func (c *cacheRuntime) NotifyPricingChange(_ context.Context, sourceID source.SourceID) web.PricingChangeStatus {
	if c == nil || c.disabled || c.store == nil || !c.sourceEnabled(sourceID) {
		return web.PricingChangeStatusDisabled
	}
	c.mu.Lock()
	src := c.live[sourceID]
	if src == nil {
		c.mu.Unlock()
		return web.PricingChangeStatusUnavailable
	}
	if c.pendingPricing == nil {
		c.pendingPricing = make(map[source.SourceID]struct{})
	}
	if c.job.Running {
		c.pendingPricing[sourceID] = struct{}{}
		c.appendLogLocked("info", sourceID, "Queued historical repricing after the current database sync")
		c.mu.Unlock()
		return web.PricingChangeStatusQueued
	}
	delete(c.pendingPricing, sourceID)
	cutoff := usagecache.DefaultSafeCutoff(time.Now().UTC())
	c.startJobLocked(string(sourceID), []source.Source{src}, usagecache.SyncModeIncremental, cutoff)
	c.mu.Unlock()
	c.log().Info("cache: starting pricing-change sync", "source", sourceID)
	c.launchSyncJob([]source.Source{src}, usagecache.SyncModeIncremental, cutoff)
	return web.PricingChangeStatusStarted
}

// startPendingPricingSync drains alias changes that arrived while another cache
// job was running. IDs are emitted in registry order for stable progress output.
func (c *cacheRuntime) startPendingPricingSync() {
	if c == nil || c.disabled || c.store == nil || c.lifecycleCtx().Err() != nil {
		return
	}
	c.mu.Lock()
	if c.job.Running || len(c.pendingPricing) == 0 {
		c.mu.Unlock()
		return
	}
	targets := make([]source.Source, 0, len(c.pendingPricing))
	ids := make([]string, 0, len(c.pendingPricing))
	for _, sourceID := range c.order {
		if _, pending := c.pendingPricing[sourceID]; !pending {
			continue
		}
		delete(c.pendingPricing, sourceID)
		if src := c.live[sourceID]; src != nil && c.sourceEnabled(sourceID) {
			targets = append(targets, src)
			ids = append(ids, string(sourceID))
		}
	}
	if len(targets) == 0 {
		c.mu.Unlock()
		return
	}
	cutoff := usagecache.DefaultSafeCutoff(time.Now().UTC())
	target := strings.Join(ids, ",")
	c.startJobLocked(target, targets, usagecache.SyncModeIncremental, cutoff)
	c.mu.Unlock()
	c.log().Info("cache: starting queued pricing-change sync", "sources", target)
	c.launchSyncJob(targets, usagecache.SyncModeIncremental, cutoff)
}

func (c *cacheRuntime) Sync(ctx context.Context, selected string, modeValue string) (web.CacheStatusResponse, error) {
	if c != nil && c.registry != nil {
		if err := c.registry.RefreshPreferences(ctx); err != nil {
			return web.CacheStatusResponse{}, err
		}
	}
	if c == nil || c.disabled || c.store == nil {
		return web.CacheStatusResponse{Enabled: false}, web.ErrCacheDisabled
	}
	mode, err := parseCacheSyncMode(modeValue)
	if err != nil {
		return web.CacheStatusResponse{}, err
	}
	if id := source.SourceID(strings.TrimSpace(selected)); id != "" && id != "all" && !c.sourceEnabled(id) {
		return web.CacheStatusResponse{}, source.DisabledSourceError{ID: id}
	}
	// Rebuild is a whole-database operation: it always clears and rebuilds
	// every source, regardless of any source filter the caller sent.
	if mode == usagecache.SyncModeRebuild {
		selected = ""
	}
	cutoff := usagecache.DefaultSafeCutoff(time.Now().UTC())
	c.mu.Lock()
	if c.job.Running {
		c.mu.Unlock()
		return c.Status(ctx)
	}
	targets, err := c.syncTargetsLocked(selected)
	if err != nil {
		c.mu.Unlock()
		return web.CacheStatusResponse{}, err
	}
	c.startJobLocked(selected, targets, mode, cutoff)
	c.mu.Unlock()

	status, err := c.Status(ctx)
	if err != nil {
		return web.CacheStatusResponse{}, err
	}
	c.launchSyncJob(targets, mode, cutoff)
	return status, nil
}

func parseCacheSyncMode(value string) (usagecache.SyncMode, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	switch usagecache.SyncMode(value) {
	case "", usagecache.SyncModeIncremental:
		return usagecache.SyncModeIncremental, nil
	case usagecache.SyncModeRebuild:
		return usagecache.SyncModeRebuild, nil
	default:
		return "", fmt.Errorf("%w %q", web.ErrInvalidSyncMode, value)
	}
}

func (c *cacheRuntime) launchSyncJob(targets []source.Source, mode usagecache.SyncMode, cutoff time.Time) {
	c.jobWG.Add(1)
	go func() {
		defer c.jobWG.Done()
		c.runSyncJob(c.lifecycleCtx(), targets, mode, cutoff)
	}()
}

// runSyncJob consolidates each target in turn. One failing or unavailable
// source no longer aborts the rest: its error is logged and collected, the
// remaining sources still sync, and the job finishes with the combined error.
// ctx is the runtime's lifecycle context, so shutdown aborts in-flight jobs.
func (c *cacheRuntime) runSyncJob(ctx context.Context, targets []source.Source, mode usagecache.SyncMode, cutoff time.Time) {
	start := time.Now()
	var errs []error
	if mode == usagecache.SyncModeRebuild {
		// Rebuild means "the entire database": also sweep rows belonging to
		// sources that are no longer registered (renamed ids, de-configured
		// homes) — per-source re-collection alone would keep them forever.
		if pruned, err := c.store.PruneUnknownSources(ctx, c.knownSourceIDs()); err != nil {
			c.log().Warn("cache job: pruning unknown sources failed", "error", err)
			c.mu.Lock()
			c.appendLogLocked("warn", "", fmt.Sprintf("Failed to remove cached data for unknown sources: %v", err))
			c.mu.Unlock()
			errs = append(errs, fmt.Errorf("prune unknown sources: %w", err))
		} else if len(pruned) > 0 {
			c.log().Info("cache job: removed cached data for unknown sources", "sources", strings.Join(pruned, ","))
			c.mu.Lock()
			c.appendLogLocked("info", "", "Removed cached data for sources no longer configured: "+strings.Join(pruned, ", "))
			c.mu.Unlock()
		}
	}
	for _, src := range targets {
		id := c.sourceIdentity(src)
		if !c.sourceEnabled(id) {
			continue
		}
		sourceCtx, cancel := context.WithCancel(ctx)
		c.mu.Lock()
		c.job.CurrentSourceID = id
		c.sourceCancel = cancel
		c.mu.Unlock()
		if !c.sourceEnabled(id) {
			cancel()
		}
		info := src.Info(sourceCtx)
		if sourceCtx.Err() != nil {
			cancel()
			c.mu.Lock()
			c.sourceCancel = nil
			c.job.Completed++
			c.mu.Unlock()
			continue
		}
		if !info.Available {
			cancel()
			c.log().Warn("cache job: skipping unavailable source", "source", info.ID, "reason", info.Diagnostics.Reason)
			c.mu.Lock()
			c.sourceCancel = nil
			c.job.Completed++
			c.job.UpdatedAtMS = nowMilli()
			c.appendLogLocked("warn", info.ID, fmt.Sprintf("Skipped %s: unavailable (%s)", info.Label, info.Diagnostics.Reason))
			c.mu.Unlock()
			errs = append(errs, fmt.Errorf("%s is unavailable: %s", info.Label, info.Diagnostics.Reason))
			continue
		}
		c.setCurrentSource(info.ID, syncStartMessage(info.Label, mode))
		c.log().Info("cache job: syncing source", "source", info.ID, "mode", mode)
		if !c.sourceEnabled(info.ID) {
			cancel()
		}
		report, err := c.store.SyncSourceWithOptions(sourceCtx, src, usagecache.SyncOptions{
			Mode:     mode,
			Cutoff:   cutoff,
			Progress: c.updateJobProgress,
		})
		cancel()
		c.mu.Lock()
		c.sourceCancel = nil
		c.mu.Unlock()
		if !c.sourceEnabled(info.ID) {
			c.mu.Lock()
			c.job.Completed++
			c.mu.Unlock()
			continue
		}
		if err != nil {
			c.log().Error("cache job: source sync failed", "source", info.ID, "error", err)
			c.mu.Lock()
			c.job.Completed++
			c.job.UpdatedAtMS = nowMilli()
			c.appendLogLocked("error", info.ID, fmt.Sprintf("Failed %s: %v", info.Label, err))
			c.mu.Unlock()
			errs = append(errs, fmt.Errorf("%s: %w", info.Label, err))
			continue
		}
		c.logSyncReport(info.ID, info.Label, report)
		// Only swap in a cached wrapper on the live->cached transition: an
		// already-cached source's registry entry wraps this same live source
		// and store, and re-wrapping would orphan the old wrapper's fill
		// context and reset its staleness backoff for no benefit.
		if c.registry != nil && !c.isCached(info.ID) {
			if err := c.registry.Register(c.wrapSource(src, info.ID)); err != nil {
				c.log().Error("cache job: registering cached source failed", "source", info.ID, "error", err)
				c.mu.Lock()
				c.job.Completed++
				c.job.UpdatedAtMS = nowMilli()
				c.appendLogLocked("error", info.ID, fmt.Sprintf("Failed to activate cache for %s: %v", info.Label, err))
				c.mu.Unlock()
				errs = append(errs, fmt.Errorf("%s: %w", info.Label, err))
				continue
			}
		}
		c.mu.Lock()
		c.cached[info.ID] = true
		c.job.Completed++
		c.job.UpdatedAtMS = nowMilli()
		c.appendLogLocked("info", info.ID, fmt.Sprintf("Finished %s", info.Label))
		c.mu.Unlock()
		c.log().Info("cache job: source done", "source", info.ID, "messages", report.Messages, "tools", report.Tools)
	}
	err := errors.Join(errs...)
	if err != nil {
		c.log().Error("cache job finished with errors", "targets", len(targets), "failed", len(errs), "duration", time.Since(start).Round(time.Millisecond), "error", err)
	} else {
		c.log().Info("cache job complete", "targets", len(targets), "duration", time.Since(start).Round(time.Millisecond))
	}
	c.finishJob(err)
	c.startPendingPricingSync()
	c.startPendingInitialSync()
}

// updateJobProgress records page-level progress for the source currently being
// consolidated. It only touches the numeric fields — progress never spams the
// job log list.
func (c *cacheRuntime) updateJobProgress(p usagecache.SyncProgress) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.job.Phase = p.Phase
	c.job.ItemsDone = p.Done
	c.job.ItemsTotal = p.Total
	c.job.UpdatedAtMS = nowMilli()
}

func syncStartMessage(label string, mode usagecache.SyncMode) string {
	if mode == usagecache.SyncModeRebuild {
		return fmt.Sprintf("Clearing and rebuilding %s cache", label)
	}
	return fmt.Sprintf("Resyncing %s cache", label)
}

func (c *cacheRuntime) logSyncReport(sourceID source.SourceID, label string, report usagecache.SyncReport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	window := "from the beginning"
	if !report.Since.IsZero() {
		window = "after " + formatCacheLogTime(report.Since)
	}
	if !report.FreshThrough.IsZero() {
		window += " through " + formatCacheLogTime(report.FreshThrough)
	}
	if report.Mode == usagecache.SyncModeRebuild {
		c.appendLogLocked("info", sourceID, fmt.Sprintf("Rebuilt %s cache %s", label, window))
	} else {
		c.appendLogLocked("info", sourceID, fmt.Sprintf("Resynced %s cache %s", label, window))
	}
	if report.Messages == 0 {
		c.appendLogLocked("info", sourceID, "No eligible messages found in the sync window")
	} else {
		c.appendLogLocked("info", sourceID, fmt.Sprintf("Consolidated %d messages and %d tool events", report.Messages, report.Tools))
	}
	if !report.FreshThrough.IsZero() {
		c.appendLogLocked("info", sourceID, fmt.Sprintf("Consolidated through %s; newer activity loads live from the source", formatCacheLogTime(report.FreshThrough)))
	}
}

func formatCacheLogTime(value time.Time) string {
	if value.IsZero() {
		return "unknown"
	}
	return value.UTC().Format("2006-01-02 15:04 UTC")
}

func (c *cacheRuntime) sourceSnapshot() []source.Source {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]source.Source, 0, len(c.order))
	for _, id := range c.order {
		if src := c.live[id]; src != nil && c.sourceEnabled(id) {
			out = append(out, src)
		}
	}
	return out
}

func (c *cacheRuntime) isCached(id source.SourceID) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cached[id]
}

func (c *cacheRuntime) syncTargetsLocked(selected string) ([]source.Source, error) {
	id := strings.TrimSpace(selected)
	if id == "" || id == "all" {
		targets := make([]source.Source, 0, len(c.order))
		for _, sourceID := range c.order {
			if src := c.live[sourceID]; src != nil && c.sourceEnabled(sourceID) {
				targets = append(targets, src)
			}
		}
		return targets, nil
	}
	sourceID := source.SourceID(id)
	if !c.sourceEnabled(sourceID) {
		return nil, source.DisabledSourceError{ID: sourceID}
	}
	src := c.live[sourceID]
	if src == nil {
		return nil, fmt.Errorf("%w %q", source.ErrInvalidSource, id)
	}
	return []source.Source{src}, nil
}

func (c *cacheRuntime) startJobLocked(selected string, targets []source.Source, mode usagecache.SyncMode, cutoff time.Time) {
	now := nowMilli()
	target := strings.TrimSpace(selected)
	if target == "" {
		target = "all"
	}
	message := fmt.Sprintf("Started incremental database resync for %s", target)
	if mode == usagecache.SyncModeRebuild {
		message = fmt.Sprintf("Started clear-and-rebuild database sync for %s", target)
	}
	c.job = cacheJobState{
		Running:      true,
		Status:       "running",
		Mode:         mode,
		Target:       target,
		Total:        len(targets),
		SafeCutoffMS: cutoff.UTC().UnixMilli(),
		StartedAtMS:  now,
		UpdatedAtMS:  now,
		Logs: []web.CacheLogEntry{{
			TimeMS:  now,
			Level:   "info",
			Message: message,
		}, {
			TimeMS:  now,
			Level:   "info",
			Message: fmt.Sprintf("Finalizing content through %s; newer activity stays mirrored from raw data", formatCacheLogTime(cutoff)),
		}},
	}
}

func (c *cacheRuntime) setCurrentSource(id source.SourceID, message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.job.CurrentSourceID = id
	c.job.Phase = ""
	c.job.ItemsDone = 0
	c.job.ItemsTotal = 0
	c.job.UpdatedAtMS = nowMilli()
	c.appendLogLocked("info", id, message)
}

func (c *cacheRuntime) finishJob(syncErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := nowMilli()
	c.job.Running = false
	c.job.FinishedAtMS = now
	c.job.UpdatedAtMS = now
	c.job.CurrentSourceID = ""
	c.job.Phase = ""
	c.job.ItemsDone = 0
	c.job.ItemsTotal = 0
	if syncErr != nil {
		c.job.Status = "error"
		c.job.Error = syncErr.Error()
		c.appendLogLocked("error", "", syncErr.Error())
		return
	}
	c.job.Status = "complete"
	c.appendLogLocked("info", "", "Database sync complete")
}

func (c *cacheRuntime) appendLogLocked(level string, sourceID source.SourceID, message string) {
	entry := web.CacheLogEntry{
		TimeMS:   nowMilli(),
		Level:    level,
		SourceID: string(sourceID),
		Message:  message,
	}
	c.job.Logs = append(c.job.Logs, entry)
	const maxCacheLogs = 100
	if len(c.job.Logs) > maxCacheLogs {
		c.job.Logs = c.job.Logs[len(c.job.Logs)-maxCacheLogs:]
	}
}

func (c *cacheRuntime) jobSnapshot() *web.CacheSyncStatus {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.jobResponseLocked()
}

func (c *cacheRuntime) jobResponseLocked() *web.CacheSyncStatus {
	if c.job.Status == "" && len(c.job.Logs) == 0 {
		return nil
	}
	logs := append([]web.CacheLogEntry(nil), c.job.Logs...)
	return &web.CacheSyncStatus{
		Running:         c.job.Running,
		Status:          c.job.Status,
		Mode:            string(c.job.Mode),
		Target:          c.job.Target,
		CurrentSourceID: string(c.job.CurrentSourceID),
		Total:           c.job.Total,
		Completed:       c.job.Completed,
		CurrentPhase:    c.job.Phase,
		ItemsDone:       c.job.ItemsDone,
		ItemsTotal:      c.job.ItemsTotal,
		SafeCutoffMS:    c.job.SafeCutoffMS,
		StartedAtMS:     c.job.StartedAtMS,
		UpdatedAtMS:     c.job.UpdatedAtMS,
		FinishedAtMS:    c.job.FinishedAtMS,
		Error:           c.job.Error,
		Logs:            logs,
	}
}

func nowMilli() int64 {
	return time.Now().UTC().UnixMilli()
}

func removeCacheDB(path string) error {
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(candidate); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove cache database %q: %w", candidate, err)
		}
	}
	return nil
}

func openValidatedStore(ctx context.Context, dbPath string) (*store.Store, error) {
	if err := config.ValidateDBPath(dbPath); err != nil {
		return nil, err
	}

	st, err := store.Connect(ctx, dbPath)
	if err != nil {
		return nil, err
	}

	if st.IsValidSchema() {
		return st, nil
	}

	schema := st.Schema()
	_ = st.Close()
	return nil, fmt.Errorf("%w: missing required tables: %s (supported layouts: OpenCode 1.x session/message/part, OpenCode 2.x session_v2/session_message)", store.ErrInvalidSchema, missingTables(schema))
}

func missingTables(schema store.SchemaInfo) string {
	missing := schema.MissingTables()
	if len(missing) == 0 {
		return "unknown"
	}
	return strings.Join(missing, ", ")
}

func printUninstallPlan(plan *uninstall.RemovalPlan) {
	if plan == nil {
		return
	}

	fmt.Println("Removal plan:")
	for _, target := range plan.Targets {
		status := "keep"
		if target.Exists && target.Remove {
			status = "remove"
		} else if !target.Exists {
			status = "missing"
		}

		fmt.Printf("- [%s] %s: %s\n", status, target.Kind, target.Path)
		if target.Reason != "" {
			fmt.Printf("    reason: %s\n", target.Reason)
		}
	}
	for _, note := range plan.Notes {
		fmt.Printf("- note: %s\n", note)
	}
}

func confirmRemoval(input *os.File) (bool, error) {
	fmt.Print("Proceed with removal? [y/N]: ")

	reader := bufio.NewReader(input)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, os.ErrClosed) && !errors.Is(err, syscall.EINTR) {
		if !errors.Is(err, io.EOF) {
			return false, err
		}
	}

	answer := strings.TrimSpace(strings.ToLower(line))
	return answer == "y" || answer == "yes", nil
}
