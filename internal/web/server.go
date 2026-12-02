package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"vibecockpit/internal/audit"
	"vibecockpit/internal/config"
	"vibecockpit/internal/costs"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/launcher"
	mcpserver "vibecockpit/internal/mcp"
	"vibecockpit/internal/memory"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/scancache"
	"vibecockpit/internal/scanner"
	"vibecockpit/internal/stats"
)

//go:embed all:static
var staticFiles embed.FS

type server struct {
	cfg           *config.Config
	providers     []provider.Provider
	version       string
	cachedResult  []apiSession
	cachedAt      time.Time
	cacheTTL      time.Duration
	secretScanner *scanner.Scanner
	sessionCache  *scancache.Cache

	inventoryCache    *inventory.Inventory
	inventoryCachedAt time.Time
	inventoryTTL      time.Duration
	demoMode          bool

	auditLog *audit.Logger

	memIndex   *memory.Index // nil if init failed; search endpoints will return empty
	memIndexer *memory.Indexer

	mcpServer *mcpserver.Server // exposes MCP-over-HTTP at /mcp; nil when MCP is disabled in config

	bindAddr  string // "127.0.0.1" or whatever the user passed via --bind
	authToken string // bearer token; required for any non-loopback request

	versionMu      sync.Mutex
	cachedVersion  *versionResponse
	versionFetched time.Time
}

type apiSession struct {
	ID           string              `json:"id"`
	Provider     string              `json:"provider"`
	ProjectName  string              `json:"projectName"`
	ProjectPath  string              `json:"projectPath"`
	Summary      string              `json:"summary"`
	FirstPrompt  string              `json:"firstPrompt"`
	Model        string              `json:"model"`
	GitBranch    string              `json:"gitBranch"`
	MessageCount int                 `json:"messageCount"`
	Tokens       provider.TokenUsage `json:"tokens,omitempty"`
	EstCostUSD      float64             `json:"estCostUsd,omitempty"`
	Modified        string              `json:"modified,omitempty"`
	Created         string              `json:"created,omitempty"`
	IsActive        bool                `json:"isActive"`
	ActivePID       int                 `json:"activePID,omitempty"`
	ClientUserAgent string              `json:"clientUserAgent,omitempty"`
	ParentSessionID string              `json:"parentSessionId,omitempty"`
}

type apiConfig struct {
	Terminal           string            `json:"terminal"`
	NewProjectDir      string            `json:"newProjectDir"`
	CustomTermCmd      string            `json:"customTerminalCmd,omitempty"`
	Theme              string            `json:"theme"`
	SortBy             string            `json:"sortBy"`
	GroupBy            string            `json:"groupBy"`
	AvailableTerminals []string          `json:"availableTerminals,omitempty"`
	ProviderPaths      map[string]string `json:"providerPaths,omitempty"`
	RemoteSources      []map[string]any  `json:"remoteSources,omitempty"`
	EnableScanner      bool              `json:"enableScanner"`
	EnableMCP          bool              `json:"enableMcp"`
	ExtraPath          []string          `json:"extraPath,omitempty"`
	ScanSkipRules      []string          `json:"scanSkipRules,omitempty"`
	ScanExtraHints     []string          `json:"scanExtraHints,omitempty"`
	DisabledProviders  []string          `json:"disabledProviders"`
	AllProviders       []providerInfo    `json:"allProviders,omitempty"`
}

type providerInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// StartOpts is the configuration for the web server. Bundled into a
// struct so the call site doesn't keep growing positional args.
type StartOpts struct {
	Port    int
	Bind    string // "127.0.0.1" (default), "0.0.0.0", or a specific IP
	Token   string // bearer token; required when Bind is non-loopback
	Version string
}

func Start(cfg *config.Config, providers []provider.Provider, opts StartOpts) error {
	if opts.Bind == "" {
		opts.Bind = "127.0.0.1"
	}
	// Refuse to expose the UI on a non-loopback address without a token.
	// Better to fail loud at startup than to ship an unauthenticated
	// dashboard onto a LAN.
	if !isLoopbackBind(opts.Bind) && opts.Token == "" {
		return fmt.Errorf("--bind=%s requires --token (or VIBECOCKPIT_TOKEN env) — refusing to expose the web UI without auth", opts.Bind)
	}
	isDemo := len(providers) == 1 && providers[0].Name() == "demo"
	s := &server{
		cfg: cfg, providers: providers, version: opts.Version,
		cacheTTL:     10 * time.Second,
		inventoryTTL: 60 * time.Second,
		demoMode:     isDemo,
		bindAddr:     opts.Bind,
		authToken:    opts.Token,
		auditLog:     audit.NewLogger(),
		sessionCache: scancache.New(providers),
		secretScanner: func() *scanner.Scanner {
			if cfg.EnableScanner {
				return scanner.New(providers, scanner.Config{
					SkipRules:  cfg.ScanSkipRules,
					ExtraHints: cfg.ScanExtraHints,
				})
			}
			return nil
		}(),
	}

	if isDemo {
		s.sessionCache.SetCachePath("")
	}

	// Memory index — best-effort. If it can't open we log once and let
	// /api/memory/search return an empty result set; the rest of the
	// server keeps working.
	if !isDemo {
		if path, err := memory.DefaultPath(); err == nil {
			if mi, err := memory.Open(path); err == nil {
				s.memIndex = mi
				s.memIndexer = memory.NewIndexer(mi)
				// First indexing pass on boot, in the background so the
				// HTTP listener comes up immediately.
				go s.memIndexer.IndexAll(context.Background(), providers)
				// Re-index whenever a real rescan happens.
				s.sessionCache.SetOnRefresh(func(_ []provider.Session) {
					_ = s.memIndexer.IndexAll(context.Background(), providers)
				})
			} else {
				fmt.Fprintf(os.Stderr, "memory index disabled: %v\n", err)
			}
		}
	}

	// MCP-over-HTTP: when MCP is enabled in config, build a Server here
	// and expose it at /mcp behind the auth middleware. The same Server
	// implementation backs the stdio transport (vibecockpit --mcp), so
	// the toolset is identical across transports.
	if cfg.EnableMCP && !isDemo {
		s.mcpServer = mcpserver.NewServer(providers, opts.Version, cfg.NewProjectDir, s.memIndex)
	}

	if cfg.Terminal == "default" || cfg.Terminal == "" {
		cfg.Terminal = detectTerminal()
		_ = cfg.Save()
	}

	mux := s.routes()

	addr := fmt.Sprintf("%s:%d", opts.Bind, opts.Port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		if isAddrInUse(err) {
			killed, killErr := killStaleVibecockpit(opts.Port)
			if killErr != nil {
				return fmt.Errorf("port %d in use and could not free it: %w", opts.Port, killErr)
			}
			if killed {
				fmt.Printf("Stopped previous vibecockpit instance on port %d\n", opts.Port)
			}
			listener, err = net.Listen("tcp", addr)
			if err != nil {
				return err
			}
		} else {
			return err
		}
	}

	fmt.Printf("VibeCockpit web UI: http://%s\n", addr)
	if opts.Token != "" {
		fmt.Printf("Bearer token required for non-loopback requests (set in --token / VIBECOCKPIT_TOKEN)\n")
	}
	fmt.Println("Press Ctrl+C to stop")
	// Only auto-open the browser when bound to loopback — on a headless
	// server that's bound to 0.0.0.0 there is no browser to open.
	if isLoopbackBind(opts.Bind) {
		openBrowser(fmt.Sprintf("http://%s", addr))
	}

	handler := bearerAuthMiddleware(opts.Token, mux)
	return http.Serve(listener, handler)
}

// routes builds the same HTTP surface used by Start, without startup side effects.
func (s *server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("POST /api/launch", s.handleLaunch)
	mux.HandleFunc("DELETE /api/sessions", s.handleDelete)
	mux.HandleFunc("POST /api/new", s.handleNew)
	mux.HandleFunc("POST /api/test-ssh", s.handleTestSSH)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handlePutConfig)
	mux.HandleFunc("GET /api/costs", s.handleCosts)
	mux.HandleFunc("GET /api/inventory", s.handleInventory)
	mux.HandleFunc("GET /api/tools", s.handleTools)
	mux.HandleFunc("GET /api/stats", s.handleStats)
	mux.HandleFunc("GET /api/inventory/file", s.handleInventoryFile)
	mux.HandleFunc("GET /api/version", s.handleVersion)
	mux.HandleFunc("GET /api/memory/search", s.handleMemorySearch)
	mux.HandleFunc("GET /api/memory/stats", s.handleMemoryStats)
	mux.HandleFunc("GET /api/memory/context", s.handleMemoryContext)
	mux.HandleFunc("GET /api/memory/export", s.handleMemoryExport)
	mux.HandleFunc("POST /api/memory/import", s.handleMemoryImport)
	mux.HandleFunc("DELETE /api/memory/session", s.handleMemoryDelete)
	mux.HandleFunc("GET /api/memory/tombstones", s.handleMemoryTombstones)
	mux.HandleFunc("POST /api/memory/untombstone", s.handleMemoryUntombstone)
	mux.HandleFunc("GET /api/mcp-audit", s.handleMCPAudit)
	mux.HandleFunc("POST /mcp", s.handleMCPHTTP)
	if s.cfg.EnableScanner {
		mux.HandleFunc("POST /api/scan-secrets", s.handleStartScan)
		mux.HandleFunc("GET /api/scan-secrets", s.handleScanStatus)
	}

	// Unknown API paths must never fall through to the SPA. Removed execution
	// endpoints are deliberately unavailable, including requests from old clients.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		jsonError(w, "API endpoint not found", http.StatusNotFound)
	})
	sub, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", spaHandler(http.FS(sub)))

	return mux
}

func isAddrInUse(err error) bool {
	if err == nil {
		return false
	}
	// errors.Is(err, syscall.EADDRINUSE) is the principled check, but the
	// net package wraps the error in ways that can break the chain across
	// versions. The OS-level message is stable, so we accept either path.
	if errno, ok := errnoOf(err); ok && errno == syscall.EADDRINUSE {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "address in use") ||
		strings.Contains(msg, "Only one usage of each socket address")
}

func errnoOf(err error) (syscall.Errno, bool) {
	for ; err != nil; err = unwrap(err) {
		if e, ok := err.(syscall.Errno); ok {
			return e, true
		}
	}
	return 0, false
}

func unwrap(err error) error {
	type unwrapper interface{ Unwrap() error }
	if u, ok := err.(unwrapper); ok {
		return u.Unwrap()
	}
	return nil
}

// killStaleVibecockpit looks up whoever is bound to port and, if it's
// another vibecockpit process, signals it to shut down so a fresh
// instance can take over. Refuses to kill anything else; returns
// (killed, err). On platforms without lsof it's a no-op.
func killStaleVibecockpit(port int) (bool, error) {
	if _, err := exec.LookPath("lsof"); err != nil {
		return false, nil
	}
	out, err := exec.Command("lsof", "-t", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN").Output()
	if err != nil {
		// lsof exits non-zero when no match; that's fine.
		return false, nil
	}
	pids := strings.Fields(strings.TrimSpace(string(out)))
	if len(pids) == 0 {
		return false, nil
	}

	self := os.Getpid()
	var targets []int
	for _, p := range pids {
		pid, err := strconv.Atoi(p)
		if err != nil || pid == self {
			continue
		}
		comm, err := exec.Command("ps", "-p", p, "-o", "comm=").Output()
		if err != nil {
			continue
		}
		base := filepath.Base(strings.TrimSpace(string(comm)))
		if base != "vibecockpit" {
			return false, fmt.Errorf("port %d held by %s (pid %d); refusing to kill", port, base, pid)
		}
		targets = append(targets, pid)
	}
	if len(targets) == 0 {
		return false, nil
	}

	for _, pid := range targets {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
		}
	}
	// Wait up to 2s for the port to free; SIGKILL anything still holding it.
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for i := 0; i < 20; i++ {
		l, err := net.Listen("tcp", addr)
		if err == nil {
			_ = l.Close()
			return true, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range targets {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Signal(syscall.SIGKILL)
		}
	}
	time.Sleep(300 * time.Millisecond)
	return true, nil
}

func isWorktreeSession(path string) bool {
	return strings.Contains(path, ".vibecockpit/worktrees/")
}

func isChatSession(path string) bool {
	return strings.Contains(path, "vibecockpit/chats/")
}

func isInternalSession(path string) bool {
	return isWorktreeSession(path) || isChatSession(path)
}

func (s *server) handleSessions(w http.ResponseWriter, r *http.Request) {
	forceRefresh := r.URL.Query().Get("refresh") == "true"
	showWorktrees := r.URL.Query().Get("worktrees") == "true"

	if !forceRefresh && s.cachedResult != nil && time.Since(s.cachedAt) < s.cacheTTL {
		if showWorktrees {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(s.cachedResult)
		} else {
			filtered := make([]apiSession, 0)
			for _, sess := range s.cachedResult {
				if !isInternalSession(sess.ProjectPath) {
					filtered = append(filtered, sess)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(filtered)
		}
		return
	}

	all := s.sessionCache.GetSessions(forceRefresh)

	out := make([]apiSession, 0, len(all))
	for _, sess := range all {
		estCost := sess.EstCostUSD
		as := apiSession{
			ID:           sess.ID,
			Provider:     sess.Provider,
			ProjectName:  sess.ProjectName,
			ProjectPath:  sess.ProjectPath,
			Summary:      sess.Summary,
			FirstPrompt:  sess.FirstPrompt,
			Model:        sess.Model,
			GitBranch:    sess.GitBranch,
			MessageCount: sess.MessageCount,
			Tokens:       sess.Tokens,
			EstCostUSD:      estCost,
			IsActive:        sess.IsActive,
			ActivePID:       sess.ActivePID,
			ClientUserAgent: sess.ClientUserAgent,
			ParentSessionID: sess.ParentSessionID,
		}
		if !sess.Modified.IsZero() {
			as.Modified = sess.Modified.Format(time.RFC3339)
		}
		if !sess.Created.IsZero() {
			as.Created = sess.Created.Format(time.RFC3339)
		}
		out = append(out, as)
	}

	s.cachedResult = out
	s.cachedAt = time.Now()

	if !showWorktrees {
		filtered := make([]apiSession, 0)
		for _, sess := range out {
			if !isInternalSession(sess.ProjectPath) {
				filtered = append(filtered, sess)
			}
		}
		out = filtered
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
		Provider  string `json:"provider"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}

	prov := s.findProvider(req.Provider)
	if prov == nil {
		jsonError(w, "unknown provider: "+req.Provider, 400)
		return
	}

	sess, err := s.findSession(prov, req.SessionID)
	if err != nil {
		jsonError(w, "session not found", 404)
		return
	}

	if err := launcher.Launch(s.cfg, prov, *sess); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
		Provider  string `json:"provider"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}

	prov := s.findProvider(req.Provider)
	if prov == nil {
		jsonError(w, "unknown provider: "+req.Provider, 400)
		return
	}

	sess, err := s.findSession(prov, req.SessionID)
	if err != nil {
		jsonError(w, "session not found", 404)
		return
	}

	if sess.IsActive {
		jsonError(w, "cannot delete an active session — stop it first", 400)
		return
	}

	if err := prov.DeleteSession(req.SessionID); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleNew(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir  string `json:"dir"`
		Tool string `json:"tool"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || req.Dir == "" {
		jsonError(w, "directory path required", 400)
		return
	}

	if err := os.MkdirAll(req.Dir, 0755); err != nil {
		jsonError(w, "could not create directory: "+err.Error(), 500)
		return
	}

	var prov provider.Provider
	if req.Tool != "" {
		for _, p := range s.providers {
			if p.Name() == req.Tool {
				prov = p
				break
			}
		}
	}
	if prov == nil && len(s.providers) > 0 {
		prov = s.providers[0]
	}
	if prov == nil {
		jsonError(w, "no providers available", 500)
		return
	}

	if err := launcher.LaunchNew(s.cfg, prov, req.Dir); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleTestSSH(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host string `json:"host"`
		User string `json:"user"`
		Port int    `json:"port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if req.Host == "" || req.User == "" {
		jsonError(w, "host and user required", 400)
		return
	}
	if req.Port == 0 {
		req.Port = 22
	}

	args := []string{
		fmt.Sprintf("%s@%s", req.User, req.Host),
		"-p", fmt.Sprintf("%d", req.Port),
		"-o", "ConnectTimeout=5",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		"echo vibecockpit-ok",
	}

	out, err := exec.CommandContext(r.Context(), "ssh", args...).CombinedOutput()
	w.Header().Set("Content-Type", "application/json")

	if err != nil {
		json.NewEncoder(w).Encode(map[string]any{
			"ok":    false,
			"error": strings.TrimSpace(string(out)),
		})
		return
	}

	json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"message": strings.TrimSpace(string(out)),
	})
}

func (s *server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	allProviders := []providerInfo{
		{ID: "claude", Name: "Claude Code"},
		{ID: "claude-desktop", Name: "Claude Desktop"},
		{ID: "opencode", Name: "OpenCode"},
		{ID: "codex", Name: "Codex CLI"},
		{ID: "copilot", Name: "Copilot CLI"},
		{ID: "gemini", Name: "Gemini CLI"},
		{ID: "cursor", Name: "Cursor Agent"},
		{ID: "antigravity", Name: "Antigravity"},
		{ID: "dsh", Name: "DeepSeek Harness"},
	}
	disabled := s.cfg.DisabledProviders
	if disabled == nil {
		disabled = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(apiConfig{
		Terminal:           s.cfg.Terminal,
		NewProjectDir:      s.cfg.NewProjectDir,
		CustomTermCmd:      s.cfg.CustomTermCmd,
		Theme:              s.cfg.Theme,
		SortBy:             s.cfg.SortBy,
		GroupBy:            s.cfg.GroupBy,
		AvailableTerminals: config.AvailableTerminals(),
		ProviderPaths:      s.cfg.ProviderPaths,
		EnableScanner:      s.cfg.EnableScanner,
		EnableMCP:          s.cfg.EnableMCP,
		RemoteSources:      s.cfg.RemoteSources,
		ExtraPath:          s.cfg.ExtraPath,
		ScanSkipRules:      s.cfg.ScanSkipRules,
		ScanExtraHints:     s.cfg.ScanExtraHints,
		DisabledProviders:  disabled,
		AllProviders:       allProviders,
	})
}

func (s *server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var req apiConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid config", 400)
		return
	}

	s.cfg.Terminal = req.Terminal
	s.cfg.NewProjectDir = req.NewProjectDir
	s.cfg.CustomTermCmd = req.CustomTermCmd
	if req.Theme != "" {
		s.cfg.Theme = req.Theme
	}
	if req.SortBy != "" {
		s.cfg.SortBy = req.SortBy
	}
	if req.GroupBy != "" {
		s.cfg.GroupBy = req.GroupBy
	}
	if req.ProviderPaths != nil {
		s.cfg.ProviderPaths = req.ProviderPaths
	}
	if req.RemoteSources != nil {
		s.cfg.RemoteSources = req.RemoteSources
	}
	if req.ExtraPath != nil {
		s.cfg.ExtraPath = req.ExtraPath
	}
	if req.ScanSkipRules != nil {
		s.cfg.ScanSkipRules = req.ScanSkipRules
	}
	if req.ScanExtraHints != nil {
		s.cfg.ScanExtraHints = req.ScanExtraHints
	}
	if req.DisabledProviders != nil {
		s.cfg.DisabledProviders = req.DisabledProviders
	}
	s.cfg.EnableMCP = req.EnableMCP
	s.cfg.EnableScanner = req.EnableScanner
	if err := s.cfg.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) findProvider(name string) provider.Provider {
	for _, p := range s.providers {
		if p.Name() == name {
			return p
		}
	}
	return nil
}

func (s *server) findSession(prov provider.Provider, id string) (*provider.Session, error) {
	sessions, err := prov.ScanSessions(context.Background())
	if err != nil {
		return nil, err
	}
	for _, sess := range sessions {
		if sess.ID == id {
			return &sess, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func spaHandler(fsys http.FileSystem) http.Handler {
	fileServer := http.FileServer(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := filepath.Clean("/" + r.URL.Path)
		if clean != "/" {
			if f, err := fsys.Open(clean); err == nil {
				f.Close()
				r.URL.Path = clean
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		r.URL.Path = "/"
		fileServer.ServeHTTP(w, r)
	})
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		return
	}
	_ = cmd.Start()
}

func detectTerminal() string {
	if runtime.GOOS == "darwin" {
		for _, t := range []string{"iterm2", "kitty", "wezterm", "alacritty", "ghostty"} {
			if _, err := exec.LookPath(t); err == nil {
				return t
			}
		}
		return "terminal.app"
	}
	for _, t := range []string{"kitty", "wezterm", "alacritty", "ghostty", "gnome-terminal", "konsole", "xterm"} {
		if _, err := exec.LookPath(t); err == nil {
			return t
		}
	}
	return "xterm"
}

const (
	versionCheckURL    = "https://api.github.com/repos/NJannasch/vibecockpit/releases/latest"
	latestVersionTTL   = time.Hour
	latestFetchTimeout = 3 * time.Second
)

type versionResponse struct {
	Current         string `json:"current"`
	Latest          string `json:"latest,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	Message         string `json:"message,omitempty"`
	MessageForce    bool   `json:"messageForce,omitempty"`
}

func (s *server) handleCosts(w http.ResponseWriter, r *http.Request) {
	days := 30
	if d := r.URL.Query().Get("days"); d != "" {
		if n, err := strconv.Atoi(d); err == nil && n > 0 {
			days = n
		}
	}
	since := time.Now().AddDate(0, 0, -days)

	all := s.sessionCache.GetSessions(false)

	summary := costs.Aggregate(all, since)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(summary)
}

func (s *server) handleInventory(w http.ResponseWriter, r *http.Request) {
	forceRefresh := r.URL.Query().Get("refresh") == "true"

	if !forceRefresh && s.inventoryCache != nil && time.Since(s.inventoryCachedAt) < s.inventoryTTL {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.inventoryCache)
		return
	}

	var inv *inventory.Inventory
	if s.demoMode {
		inv = inventory.Demo()
	} else {
		all := s.sessionCache.GetSessions(false)
		inv = inventory.Scan(all, s.cfg.NewProjectDir)
	}

	s.inventoryCache = inv
	s.inventoryCachedAt = time.Now()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(inv)
}

func (s *server) handleTools(w http.ResponseWriter, _ *http.Request) {
	var inv *inventory.Inventory
	if s.inventoryCache != nil && time.Since(s.inventoryCachedAt) < s.inventoryTTL {
		inv = s.inventoryCache
	} else {
		all := s.sessionCache.GetSessions(false)
		inv = inventory.Scan(all, s.cfg.NewProjectDir)
		s.inventoryCache = inv
		s.inventoryCachedAt = time.Now()
	}

	type toolEntry struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Installed bool   `json:"installed"`
		Version   string `json:"version,omitempty"`
	}
	tools := make([]toolEntry, 0, len(inv.Tools))
	for _, t := range inv.Tools {
		tools = append(tools, toolEntry{
			ID:        t.ID,
			Name:      t.Name,
			Installed: t.Installed,
			Version:   t.Version,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(tools)
}

func (s *server) handleInventoryFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "missing path parameter", http.StatusBadRequest)
		return
	}

	path = filepath.Clean(path)

	allowed := false
	if inv := s.inventoryCache; inv != nil {
		for _, f := range inv.InstructionFiles {
			if filepath.Clean(f.Path) == path {
				allowed = true
				break
			}
		}
		if !allowed {
			for _, m := range inv.MCPServers {
				if filepath.Clean(m.SourcePath) == path {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			for _, sk := range inv.Skills {
				if filepath.Clean(sk.Path) == path {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			for _, mem := range inv.Memories {
				if filepath.Clean(mem.Path) == path {
					allowed = true
					break
				}
			}
		}
	}

	if !allowed {
		http.Error(w, "file not in inventory", http.StatusForbidden)
		return
	}

	data, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "could not read file", http.StatusNotFound)
		return
	}

	const maxSize = 512 * 1024
	if len(data) > maxSize {
		data = data[:maxSize]
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"path":    path,
		"content": string(data),
	})
}

func (s *server) handleStats(w http.ResponseWriter, r *http.Request) {
	all := s.sessionCache.GetSessions(false)

	var inv *inventory.Inventory
	if s.inventoryCache != nil && time.Since(s.inventoryCachedAt) < s.inventoryTTL {
		inv = s.inventoryCache
	} else if s.demoMode {
		inv = inventory.Demo()
	} else {
		inv = inventory.Scan(all, s.cfg.NewProjectDir)
		s.inventoryCache = inv
		s.inventoryCachedAt = time.Now()
	}

	result := stats.Compute(all, inv)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func (s *server) handleStartScan(w http.ResponseWriter, r *http.Request) {
	s.secretScanner.Start()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "started"})
}

func (s *server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.secretScanner.GetStatus())
}

func (s *server) handleVersion(w http.ResponseWriter, r *http.Request) {
	resp := s.getLatestVersion()
	resp.Current = s.version
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (s *server) handleMemorySearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []memory.Result{}, "available": false})
		return
	}
	q := r.URL.Query().Get("q")
	opts := memory.SearchOpts{}
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			opts.Limit = n
		}
	}
	if p := r.URL.Query().Get("provider"); p != "" {
		opts.Providers = strings.Split(p, ",")
	}
	if pl := r.URL.Query().Get("project"); pl != "" {
		opts.ProjectLike = "%" + pl + "%"
	}

	results, err := s.memIndex.Search(q, opts)
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	if results == nil {
		results = []memory.Result{}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "available": true, "query": q})
}

func (s *server) handleMemoryContext(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"available": false, "messages": []any{}})
		return
	}
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		jsonError(w, "session_id is required", 400)
		return
	}
	center := 0
	if c := r.URL.Query().Get("center"); c != "" {
		if n, err := strconv.Atoi(c); err == nil {
			center = n
		}
	}
	window := 3
	if v := r.URL.Query().Get("window"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			window = n
		}
	}
	msgs, err := s.memIndex.Context(sessionID, center, window)
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	if msgs == nil {
		msgs = []memory.ContextMessage{}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"available": true,
		"sessionId": sessionID,
		"center":    center,
		"window":    window,
		"messages":  msgs,
	})
}

func (s *server) handleMemoryStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"available": false})
		return
	}
	st, err := s.memIndex.Stats()
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	resp := map[string]any{
		"available":   true,
		"sessions":    st.Sessions,
		"messages":    st.Messages,
		"bytesOnDisk": st.BytesOnDisk,
		"path":        st.Path,
	}
	if s.memIndexer != nil {
		resp["lastRun"] = s.memIndexer.LastRun()
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// handleMemoryExport streams a VACUUM INTO snapshot of the index as a
// .db attachment. Cross-machine workflow: download here, USB/cloud, then
// POST to /api/memory/import on the other machine.
func (s *server) handleMemoryExport(w http.ResponseWriter, r *http.Request) {
	if s.memIndex == nil {
		jsonError(w, "memory index unavailable", 503)
		return
	}
	tmp, err := os.CreateTemp("", "memory-export-*.db")
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	// Export overwrites; we just made the file as a temp slot.
	if err := os.Remove(tmpPath); err != nil && !os.IsNotExist(err) {
		jsonError(w, err.Error(), 500)
		return
	}
	if err := s.memIndex.Export(tmpPath); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}

	host, _ := os.Hostname()
	if host == "" {
		host = "vibecockpit"
	}
	filename := fmt.Sprintf("vibecockpit-memory-%s-%s.db",
		host, time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	http.ServeFile(w, r, tmpPath)
}

// handleMemoryImport accepts a multipart upload of a memory.db and
// merges it via Index.Import (local-wins, tombstone-respecting,
// idempotent across repeated uploads of the same file).
func (s *server) handleMemoryImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		jsonError(w, "memory index unavailable", 503)
		return
	}
	// 200 MB cap is plenty for FTS5 transcripts; export of ~3000 sessions
	// is in the single-digit MB range.
	if err := r.ParseMultipartForm(200 << 20); err != nil {
		jsonError(w, "parse upload: "+err.Error(), 400)
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		jsonError(w, "missing 'file' field", 400)
		return
	}
	defer file.Close()

	tmp, err := os.CreateTemp("", "memory-import-*.db")
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := io.Copy(tmp, file); err != nil {
		_ = tmp.Close()
		jsonError(w, "save upload: "+err.Error(), 500)
		return
	}
	_ = tmp.Close()

	added, err := s.memIndex.Import(tmpPath)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"added":    added,
		"filename": hdr.Filename,
		"size":     hdr.Size,
	})
}

// handleMemoryDelete removes one session from the index AND writes a
// tombstone, so it stays gone across re-indexes and future imports.
// Restore via POST /api/memory/untombstone.
func (s *server) handleMemoryDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		jsonError(w, "memory index unavailable", 503)
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		jsonError(w, "id is required", 400)
		return
	}
	if err := s.memIndex.Delete(id); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"deleted": id})
}

// handleMemoryTombstones lists every excluded session — what the user
// deleted, with snapshotted metadata for labeling.
func (s *server) handleMemoryTombstones(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"available": false, "tombstones": []any{}})
		return
	}
	rows, err := s.memIndex.ListTombstones()
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	if rows == nil {
		rows = []memory.Tombstone{}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "tombstones": rows})
}

// handleMemoryUntombstone removes the tombstone for one session so it
// can be re-added by the next IndexAll or Import.
func (s *server) handleMemoryUntombstone(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.memIndex == nil {
		jsonError(w, "memory index unavailable", 503)
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		jsonError(w, "id is required", 400)
		return
	}
	if err := s.memIndex.Untombstone(id); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"restored": id})
}

// handleMCPHTTP terminates the MCP "Streamable HTTP" transport. Each
// POST is one JSON-RPC request; the response body is the JSON-RPC
// response, or 204 No Content when the request is a notification.
//
// Tool dispatch goes through the same Server the stdio transport uses,
// so the toolset and audit log are identical across transports.
func (s *server) handleMCPHTTP(w http.ResponseWriter, r *http.Request) {
	if s.mcpServer == nil {
		http.Error(w, "MCP is disabled — set enable_mcp: true in config.yaml", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body: "+err.Error(), http.StatusBadRequest)
		return
	}
	resp := s.mcpServer.HandleHTTPRequest(body)
	if len(resp) == 0 {
		w.WriteHeader(http.StatusNoContent) // JSON-RPC notification
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(resp)
}

func (s *server) handleMCPAudit(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	entries, err := s.auditLog.ReadLog(limit)
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	if entries == nil {
		entries = []audit.Entry{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(entries)
}

func (s *server) getLatestVersion() versionResponse {
	s.versionMu.Lock()
	if s.cachedVersion != nil && time.Since(s.versionFetched) < latestVersionTTL {
		v := *s.cachedVersion
		s.versionMu.Unlock()
		return v
	}
	s.versionMu.Unlock()

	v := fetchVersionCheck(s.version)
	s.versionMu.Lock()
	s.cachedVersion = &v
	s.versionFetched = time.Now()
	s.versionMu.Unlock()
	return v
}

func fetchVersionCheck(currentVersion string) versionResponse {
	ctx, cancel := context.WithTimeout(context.Background(), latestFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", versionCheckURL, nil)
	if err != nil {
		return versionResponse{}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "vibecockpit")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return versionResponse{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return versionResponse{}
	}
	var gh struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gh); err != nil || gh.TagName == "" {
		return versionResponse{}
	}
	return versionResponse{
		Current:         currentVersion,
		Latest:          gh.TagName,
		UpdateAvailable: compareSemver(currentVersion, gh.TagName) < 0,
		ReleaseURL:      gh.HTMLURL,
	}
}

// compareSemver returns negative if a < b, zero if equal, positive if a > b.
// Strips a "v" prefix and compares dotted numeric components. Non-numeric
// segments compare as zero. Treats "dev" / unknown versions as smaller than
// any real release, so a dev binary always shows "update available" when a
// release exists.
func compareSemver(a, b string) int {
	if a == "" || a == "dev" {
		if b == "" || b == "dev" {
			return 0
		}
		return -1
	}
	if b == "" || b == "dev" {
		return 1
	}
	a = strings.TrimPrefix(a, "v")
	b = strings.TrimPrefix(b, "v")
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := len(ap)
	if len(bp) > n {
		n = len(bp)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(ap) {
			ai, _ = strconv.Atoi(ap[i])
		}
		if i < len(bp) {
			bi, _ = strconv.Atoi(bp[i])
		}
		if ai != bi {
			return ai - bi
		}
	}
	return 0
}
