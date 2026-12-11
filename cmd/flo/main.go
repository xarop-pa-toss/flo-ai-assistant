package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/hub"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/radioplaylist"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/soulbeet"
)

func main() {
	envFile := strings.TrimSpace(os.Getenv("FLO_ENV_FILE"))
	if envFile == "" {
		envFile = ".env"
	}
	if err := loadDotEnv(envFile); err != nil {
		log.Printf("warning: could not load %s: %v", envFile, err)
	}

	healthcheck := flag.Bool("healthcheck", false, "run HTTP healthcheck against FLO_ADDR and exit")
	configCheck := flag.Bool("config-check", false, "load config, print it with secrets redacted, and exit")
	probeModels := flag.Bool("probe-models", false, "probe the configured text and Live models (Gemini and the active OpenCode selection) and exit non-zero if any fails; add -probe-media to cover the image and TTS models too")
	probeMedia := flag.Bool("probe-media", false, "with -probe-models, also probe the image and TTS models (image generation is billable); ignored on its own")
	telemetryReport := flag.Bool("telemetry-report", false, "print the local telemetry summary and exit (optional day count follows, e.g. -telemetry-report 1)")
	probeLiveSearch := flag.Bool("probe-live-search", false, "ask the Live model one current-events question with google_search grounding and report whether grounding metadata came back, then exit")
	flag.Parse()

	if *probeLiveSearch {
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		grounded, err := gemini.ProbeLiveGrounding(ctx, cfg.GeminiAPIKey, cfg.LiveModel, cfg.TTSVoice, cfg.TTSLanguage)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "live search probe FAIL %s: %v\n", cfg.LiveModel, err)
			os.Exit(1)
		}
		if !grounded {
			fmt.Printf("live %-30s NO GROUNDING (the turn completed without grounding metadata)\n", cfg.LiveModel)
			os.Exit(1)
		}
		fmt.Printf("live %-30s GROUNDED (server-side google_search returned metadata)\n", cfg.LiveModel)
		os.Exit(0)
	}

	if *telemetryReport {
		days, err := telemetryReportDays(flag.Arg(0))
		if err != nil {
			fmt.Fprintf(os.Stderr, "telemetry report error: %v\n", err)
			os.Exit(1)
		}
		if err := printTelemetryReport(days); err != nil {
			fmt.Fprintf(os.Stderr, "telemetry report error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if *probeModels {
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		if !*probeMedia {
			fmt.Fprintln(os.Stderr, "note: skipping the image and TTS probes (billable); add -probe-media to include them")
		}
		okGemini := runModelProbes(cfg, *probeMedia)
		okOpenCode := runOpenCodeProbes(cfg)
		if !okGemini || !okOpenCode {
			os.Exit(1)
		}
		os.Exit(0)
	}

	if *configCheck {
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(cfg.String())
		os.Exit(0)
	}

	if *healthcheck {
		addr := strings.TrimSpace(os.Getenv("FLO_ADDR"))
		if addr == "" {
			addr = config.DefaultAddr
		}
		if err := runHealthcheck(addr); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}
	for _, warning := range securityWarnings(cfg) {
		log.Print(warning)
	}

	db, err := store.Open(context.Background(), cfg.DBPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()
	repo := store.New(db)

	userCount, err := repo.CountUsers(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "database error: %v\n", err)
		os.Exit(1)
	}
	if userCount == 0 && cfg.BootstrapOwnerPIN == "" && cfg.BootstrapWifePIN == "" {
		log.Printf("no users exist; set FLO_BOOTSTRAP_OWNER_PIN (and optionally FLO_BOOTSTRAP_WIFE_PIN) and restart to create the first household users")
	}
	if _, err := store.BootstrapUsers(context.Background(), repo, bootstrapUsers(cfg)); err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap error: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// The SomaFM catalogue is ready from the embedded snapshot before the
	// listener starts; its first network refresh runs in the background so a
	// slow or offline uplink can never delay startup.
	catalogue := somafm.New(somafm.Config{
		Enabled:      cfg.MusicSomaFMEnabled,
		Format:       cfg.MusicSomaFMFormat,
		Host:         cfg.MusicSomaFMHost,
		FallbackHost: cfg.MusicSomaFMFallbackHost,
		Refresh:      cfg.MusicSomaFMRefresh,
		CachePath:    somafm.CachePath(cfg.DBPath),
	})
	if cfg.MusicSomaFMEnabled {
		cfg.MusicSources = append(cfg.MusicSources, catalogue.Sources()...)
		catalogue.Start(ctx)
		log.Printf("somafm: serving %d channels as somafm-* sources (refresh %s)", catalogue.Len(), cfg.MusicSomaFMRefresh)
	}

	// The Portuguese catalogue mirrors SomaFM: cached allowlist first, one
	// background refresh, never a startup dependency. Live sources reach the
	// sources endpoint through RouterDeps while tools read the startup copy.
	radio := radioplaylist.New(radioplaylist.Config{
		Enabled:   cfg.MusicRadioPTEnabled,
		URL:       cfg.MusicRadioBrowserURL,
		Refresh:   cfg.MusicRadioPTRefresh,
		CachePath: radioplaylist.CachePath(cfg.DBPath),
		AllowHTTP: cfg.MusicAllowHTTP,
		Stations:  cfg.MusicRadioPTStations,
	})
	if cfg.MusicRadioPTEnabled {
		cfg.MusicSources = append(cfg.MusicSources, radio.Sources()...)
		radio.Start(ctx)
		log.Printf("radioplaylist: serving %d Portuguese stations as radio-pt-* sources (refresh %s)", radio.Len(), cfg.MusicRadioPTRefresh)
	}

	library := musiclib.NewIndex(cfg.MusicDir)

	// The hub list is the same shape: the published hostnames are cached next
	// to the database and refreshed in the background. An unreachable exporter
	// leaves the frontend's hand-written list in charge.
	hubServices := hub.New(hub.Config{
		URL:       cfg.HubServicesURL,
		CachePath: hub.CachePath(cfg.DBPath),
	})
	if hubServices.Enabled() {
		hubServices.Start(ctx)
		log.Printf("hub: reading the house's service list from %s", cfg.HubServicesURL)
	}
	soulbeet, err := mcp.NewService(cfg.SoulbeetMCPURL, repo, cfg.DataKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: Soulbeet integration: %v\n", err)
		os.Exit(1)
	}
	if soulbeet.Enabled() {
		log.Printf("soulbeet: linked household MCP endpoint %s", cfg.SoulbeetMCPURL)
	}
	var remoteMusic *navidrome.Client
	if cfg.NavidromeEnabled() {
		client, err := navidrome.New(navidrome.Config{URL: cfg.NavidromeURL, User: cfg.NavidromeUser, Password: cfg.NavidromePassword})
		if err != nil {
			fmt.Fprintf(os.Stderr, "config error: Navidrome: %v\n", err)
			os.Exit(1)
		}
		remoteMusic = client
		log.Printf("navidrome: streaming remote library from %s as %q", cfg.NavidromeURL, cfg.NavidromeUser)
	}
	registry := adapters.NewRegistry(adapters.Config{
		GeminiAPIKey:     cfg.GeminiAPIKey,
		SearchModel:      cfg.SearchModel,
		ImageModel:       cfg.ImageModel,
		MusicLibrary:     library,
		MusicSources:     cfg.MusicSources,
		MusicCatalogue:   catalogue,
		DefaultMusicGain: cfg.MusicDefaultGain,
		DataKey:          cfg.DataKey,
		Soulbeet:         soulbeetCaller(soulbeet),
		Navidrome:        remoteMusic,
	}, repo)
	recorder := telemetry.NewRecorder(db)
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{
		Store:            repo,
		Tools:            registry,
		Telemetry:        recorder,
		MusicLibrary:     library,
		MusicRadio:       radio,
		ProviderSettings: provider.NewSettings(repo, cfg.DataKey, cfg),
		Soulbeet:         soulbeet,
		Navidrome:        remoteMusic,
		Hub:              hubServices,
	})
	srv := newHTTPServer(cfg.Addr, router)

	// Recording happens on one background goroutine so a retention sweep or a
	// summary query can never delay a chat reply or a spoken turn. Stop drains
	// whatever is queued before the process exits.
	recorder.Start(ctx)
	defer recorder.Stop()

	retentionInterval, err := retentionIntervalFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}
	if retentionInterval > 0 {
		go runRetentionScheduler(ctx, telemetry.NewSweeper(db, store.DefaultRetentionDays), retentionInterval)
	} else {
		log.Printf("retention scheduler disabled: FLO_RETENTION_INTERVAL=0")
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("flo listening on %s (%s)", cfg.Addr, cfg.String())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "shutdown error: %v\n", err)
			os.Exit(1)
		}
		recorder.Stop()
	}
}

// modelProbe is one row of the -probe-models table.
type modelProbe struct {
	name  string
	model string
	kind  gemini.ProbeKind
	live  bool
}

// runModelProbes verifies each configured model accepts the call shape the app
// uses. It prints one row per model, never the API key, and reports false if
// any probe failed.
// runModelProbes checks every pinned model accepts the call shape the app
// sends. Text and Live probes are effectively free; image generation is not,
// so media probes are opt-in through -probe-media.
func runModelProbes(cfg config.Config, withMedia bool) bool {
	if strings.TrimSpace(cfg.GeminiAPIKey) == "" {
		fmt.Fprintln(os.Stderr, "probe error: GEMINI_API_KEY is not set")
		return false
	}

	probes := []modelProbe{
		{name: "chat", model: cfg.ChatModel, kind: gemini.ProbeText},
		{name: "guest", model: cfg.GuestModel, kind: gemini.ProbeText},
		{name: "search", model: cfg.SearchModel, kind: gemini.ProbeText},
	}
	if withMedia {
		probes = append(probes,
			modelProbe{name: "image", model: cfg.ImageModel, kind: gemini.ProbeImage},
			modelProbe{name: "tts", model: cfg.TTSModel, kind: gemini.ProbeTTS},
		)
	}
	probes = append(probes, modelProbe{name: "live", model: cfg.LiveModel, live: true})

	client := gemini.NewClient(cfg.GeminiAPIKey)
	ok := true
	for _, probe := range probes {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var err error
		if probe.live {
			err = probeLiveModel(ctx, cfg, probe.model)
		} else {
			err = client.Probe(ctx, probe.model, probe.kind)
		}
		cancel()
		elapsed := time.Since(start).Milliseconds()

		if err == nil {
			fmt.Printf("%-8s %-34s OK (%dms)\n", probe.name, probe.model, elapsed)
			continue
		}
		code, msg := gemini.ClassifyUpstreamError(err)
		fmt.Printf("%-8s %-34s FAIL %s: %s\n", probe.name, probe.model, code, msg)
		ok = false
	}
	return ok
}

// probeLiveModel performs a cheap Live handshake and closes it immediately.
func probeLiveModel(ctx context.Context, cfg config.Config, model string) error {
	dialer := gemini.NewFloLiveDialer(cfg.GeminiAPIKey)
	session, err := dialer.Dial(ctx, gemini.LiveConnectConfig{Model: model, Voice: cfg.TTSVoice, Language: cfg.TTSLanguage, Grounding: cfg.LiveGrounding})
	if err != nil {
		return err
	}
	return session.Close()
}

// loadDotEnv applies KEY=VALUE pairs from path to the process environment.
// Variables that are already set are never overwritten, so real container or
// shell environment values always win. A missing file is not an error.
// Malformed lines are skipped with a warning that never prints the value.
func loadDotEnv(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read %s: %w", path, err)
	}

	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "export ")

		key, value, ok := strings.Cut(trimmed, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			log.Printf("warning: %s:%d: ignoring malformed line", path, i+1)
			continue
		}

		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			first, last := value[0], value[len(value)-1]
			if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
				value = value[1 : len(value)-1]
			}
		}

		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("set %s: %w", key, err)
		}
	}
	return nil
}

func healthcheckURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "", fmt.Errorf("invalid FLO_ADDR %q: %w", addr, err)
	}
	if port == "" {
		return "", fmt.Errorf("invalid FLO_ADDR %q: missing port", addr)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func runHealthcheck(addr string) error {
	targetURL, err := healthcheckURL(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(targetURL)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}

func bootstrapUsers(cfg config.Config) []store.BootstrapUser {
	users := make([]store.BootstrapUser, 0, 2)
	if cfg.BootstrapOwnerPIN != "" {
		users = append(users, store.BootstrapUser{
			ID:          "u_owner",
			DisplayName: cfg.BootstrapOwnerName,
			Role:        auth.RoleOwner,
			PIN:         cfg.BootstrapOwnerPIN,
		})
	}
	if cfg.BootstrapWifePIN != "" {
		users = append(users, store.BootstrapUser{
			ID:          "u_wife",
			DisplayName: cfg.BootstrapWifeName,
			Role:        auth.RoleWife,
			PIN:         cfg.BootstrapWifePIN,
		})
	}
	return users
}

// telemetryReportDays parses the optional positional day count after
// -telemetry-report. An empty value defaults to the full 15-day window.
func telemetryReportDays(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return store.TelemetryWindowDays, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid day count %q", raw)
	}
	if days <= 0 || days > store.TelemetryWindowDays {
		return 0, fmt.Errorf("day count must be between 1 and %d", store.TelemetryWindowDays)
	}
	return days, nil
}

// printTelemetryReport reads the configured DB file directly, so it works
// without a running server, and prints the same aggregates as the API.
func printTelemetryReport(days int) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	db, err := store.Open(context.Background(), cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	summary, err := store.SummarizeTelemetry(context.Background(), db, store.TelemetryQuery{
		Days: days,
		Now:  time.Now(),
	})
	if err != nil {
		return err
	}
	return telemetry.WriteReport(os.Stdout, summary)
}

// retentionIntervalFromEnv reads FLO_RETENTION_INTERVAL. Empty means the 24h
// default, "0" disables the sweep entirely, and any other value must be a
// non-negative Go duration such as "6h". A negative or unparseable value is a
// startup error rather than a silent disable.
func retentionIntervalFromEnv() (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv("FLO_RETENTION_INTERVAL"))
	if raw == "" {
		return 24 * time.Hour, nil
	}
	interval, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid FLO_RETENTION_INTERVAL %q: want a Go duration such as \"24h\" or \"0\" to disable: %w", raw, err)
	}
	if interval < 0 {
		return 0, fmt.Errorf("invalid FLO_RETENTION_INTERVAL %q: must not be negative; use \"0\" to disable or a positive Go duration such as \"24h\"", raw)
	}
	return interval, nil
}

// runRetentionScheduler sweeps once at startup and then on every tick until ctx
// is canceled. The single-flight sweeper skips a tick if a sweep is still
// running, so overlapping runs cannot double-delete or double-audit.
func runRetentionScheduler(ctx context.Context, sweeper *telemetry.Sweeper, interval time.Duration) {
	if sweeper == nil || interval <= 0 {
		return
	}
	sweep := func() {
		result, ran, err := sweeper.RunOnce(ctx, time.Now())
		switch {
		case err != nil:
			log.Printf("retention sweep failed: %v", err)
		case !ran:
			log.Printf("retention sweep skipped: another sweep is already running")
		default:
			log.Printf("retention sweep cutoff=%s messages=%d conversations=%d tool_audit=%d usage_events=%d",
				result.CutoffAt.UTC().Format(time.RFC3339),
				result.MessagesDeleted,
				result.ConversationsDeleted,
				result.ToolAuditDeleted,
				result.UsageEventsDeleted,
			)
		}
	}

	sweep()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// soulbeetCaller keeps a disabled integration out of the registry: a typed nil
// inside the interface would count as a caller and register dead tools.
func soulbeetCaller(svc *mcp.Service) soulbeet.Caller {
	if svc == nil || !svc.Enabled() {
		return nil
	}
	return svc
}

// securityWarnings reports configuration that is safe for local development but
// unsafe for the household deployment.
func securityWarnings(cfg config.Config) []string {
	if cfg.SecureCookies {
		return nil
	}
	return []string{"security warning: FLO_SECURE_COOKIES=false; session cookies are sent without the Secure attribute. Enable it when the app is served over HTTPS through Caddy"}
}

// newHTTPServer builds the production server with every exposed timeout set.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}
