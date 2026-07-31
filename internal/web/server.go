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
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"vibecockpit/internal/audit"
	"vibecockpit/internal/behavior"
	"vibecockpit/internal/board"
	"vibecockpit/internal/chat"
	"vibecockpit/internal/config"
	"vibecockpit/internal/costs"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/launcher"
	mcpserver "vibecockpit/internal/mcp"
	"vibecockpit/internal/memory"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/runner"
	"vibecockpit/internal/scanner"
	"vibecockpit/internal/scheduler"
	"vibecockpit/internal/stats"
	"vibecockpit/internal/terminal"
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
	sessionCache  *scanCache

	inventoryCache    *inventory.Inventory
	inventoryCachedAt time.Time
	inventoryTTL      time.Duration
	demoMode          bool

	auditLog       *audit.Logger
	behavior       *behavior.Service
	scheduler      *scheduler.Scheduler
	chatMgr        *chat.Manager
	ghSync         *harness.GitHubSync
	dispatcher     *harness.Dispatcher
	webhooks       *harness.WebhookReceiver
	terminals      *terminal.Manager
	lastSeenAgents map[string]string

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
	EstCostUSD   float64             `json:"estCostUsd,omitempty"`
	Modified     string              `json:"modified,omitempty"`
	Created      string              `json:"created,omitempty"`
	IsActive     bool                `json:"isActive"`
	ActivePID    int                 `json:"activePID,omitempty"`
}

type apiConfig struct {
	Terminal           string            `json:"terminal"`
	NewProjectDir      string            `json:"newProjectDir"`
	CustomTermCmd      string            `json:"customTerminalCmd,omitempty"`
	Theme              string            `json:"theme"`
	SortBy             string            `json:"sortBy"`
	GroupBy            string            `json:"groupBy"`
	AvailableTerminals []string          `json:"availableTerminals,omitempty"`
	Models             []string          `json:"models,omitempty"`
	ProviderPaths      map[string]string `json:"providerPaths,omitempty"`
	RemoteSources      []map[string]any  `json:"remoteSources,omitempty"`
	EnableScanner      bool              `json:"enableScanner"`
	EnableMCP          bool              `json:"enableMcp"`
	AgentPrompt        string            `json:"agentPrompt,omitempty"`
	ToolConfigFiles    map[string]string `json:"toolConfigFiles,omitempty"`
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
	sched := scheduler.New(cfg)
	s := &server{
		cfg: cfg, providers: providers, version: opts.Version,
		cacheTTL:       10 * time.Second,
		inventoryTTL:   60 * time.Second,
		demoMode:       isDemo,
		bindAddr:       opts.Bind,
		authToken:      opts.Token,
		auditLog:       audit.NewLogger(),
		sessionCache:   newScanCache(providers),
		scheduler:      sched,
		chatMgr:        chat.NewManager(cfg),
		ghSync:         harness.NewGitHubSync(cfg),
		dispatcher:     harness.NewDispatcher(cfg),
		webhooks:       harness.NewWebhookReceiver(cfg),
		terminals:      terminal.New(8),
		lastSeenAgents: make(map[string]string),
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

	if !isDemo {
		if behaviorSvc, err := behavior.Open("", providers); err == nil {
			s.behavior = behaviorSvc
			go s.behavior.Reindex(context.Background())
		} else {
			fmt.Fprintf(os.Stderr, "behavior index disabled: %v\n", err)
		}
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
				s.sessionCache.onRefresh = func(_ []provider.Session) {
					_ = s.memIndexer.IndexAll(context.Background(), providers)
					if s.behavior != nil {
						go s.behavior.Reindex(context.Background())
					}
				}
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
		s.mcpServer = mcpserver.NewServer(providers, opts.Version, cfg.NewProjectDir, cfg, s.memIndex)
	}

	if cfg.Terminal == "default" || cfg.Terminal == "" {
		cfg.Terminal = detectTerminal()
		_ = cfg.Save()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("POST /api/launch", s.handleLaunch)
	mux.HandleFunc("DELETE /api/sessions", s.handleDelete)
	mux.HandleFunc("GET /api/terminals", s.handleTerminalList)
	mux.HandleFunc("POST /api/terminals", s.handleTerminalCreate)
	mux.HandleFunc("GET /api/terminals/{id}", s.handleTerminalInfo)
	mux.HandleFunc("PATCH /api/terminals/{id}", s.handleTerminalUpdate)
	mux.HandleFunc("DELETE /api/terminals/{id}", s.handleTerminalClose)
	mux.HandleFunc("GET /api/terminals/{id}/ws", s.handleTerminalWebSocket)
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
	mux.HandleFunc("GET /api/behavior/status", s.handleBehaviorStatus)
	mux.HandleFunc("POST /api/behavior/reindex", s.handleBehaviorReindex)
	mux.HandleFunc("GET /api/behavior/summary", s.handleBehaviorSummary)
	mux.HandleFunc("GET /api/behavior/traces", s.handleBehaviorTraces)
	mux.HandleFunc("GET /api/behavior/traces/{provider}/{sessionID}", s.handleBehaviorTrace)
	mux.HandleFunc("GET /api/behavior/findings", s.handleBehaviorFindings)
	mux.HandleFunc("GET /api/behavior/transitions", s.handleBehaviorTransitions)
	mux.HandleFunc("GET /api/behavior/activity", s.handleBehaviorActivity)
	mux.HandleFunc("POST /mcp", s.handleMCPHTTP)
	mux.HandleFunc("GET /api/boards", s.handleGetBoards)
	mux.HandleFunc("GET /api/boards/{name}", s.handleGetBoard)
	mux.HandleFunc("POST /api/boards", s.handleCreateBoard)
	mux.HandleFunc("POST /api/boards/{name}/tasks", s.handleAddTask)
	mux.HandleFunc("POST /api/boards/{name}/tasks/bulk", s.handleBulkAddTasks)
	mux.HandleFunc("GET /api/templates", s.handleTemplates)
	mux.HandleFunc("PUT /api/boards/{name}/tasks/{id}", s.handleUpdateTask)
	mux.HandleFunc("POST /api/boards/{name}/tasks/{id}/move", s.handleMoveTaskToBoard)
	mux.HandleFunc("DELETE /api/boards/{name}", s.handleDeleteBoard)
	mux.HandleFunc("DELETE /api/boards/{name}/tasks/{id}", s.handleDeleteTask)
	mux.HandleFunc("POST /api/boards/{name}/tasks/{id}/run", s.handleRunTask)
	mux.HandleFunc("GET /api/agents", s.handleGetAgents)
	mux.HandleFunc("POST /api/agents/{taskId}/stop", s.handleStopAgent)
	mux.HandleFunc("GET /api/agents/{taskId}/log", s.handleAgentLog)
	mux.HandleFunc("DELETE /api/agents/{taskId}", s.handleDeleteAgentRun)
	mux.HandleFunc("GET /api/agents/{taskId}/diff", s.handleAgentDiff)
	mux.HandleFunc("POST /api/agents/{taskId}/merge", s.handleAgentMerge)
	mux.HandleFunc("POST /api/agents/run", s.handleQuickRun)
	mux.HandleFunc("POST /api/webhooks/{name}", s.handleWebhook)
	mux.HandleFunc("GET /api/webhooks", s.handleWebhookDeliveries)
	mux.HandleFunc("GET /api/webhooks/config", s.handleWebhookConfigs)
	mux.HandleFunc("POST /api/demo/board", s.handleDemoBoard)
	mux.HandleFunc("GET /api/harness/status", s.handleHarnessStatus)
	mux.HandleFunc("PUT /api/harness/dispatcher", s.handleUpdateDispatcher)
	mux.HandleFunc("GET /api/github-sync", s.handleGitHubSyncStatus)
	mux.HandleFunc("POST /api/github-sync", s.handleGitHubSyncStatus)
	mux.HandleFunc("POST /api/github-sync/repos", s.handleAddGitHubRepo)
	mux.HandleFunc("PUT /api/github-sync/repos/{repo...}", s.handleUpdateGitHubRepo)
	mux.HandleFunc("DELETE /api/github-sync/repos/{repo...}", s.handleDeleteGitHubRepo)
	mux.HandleFunc("POST /api/webhooks/configs", s.handleAddWebhook)
	mux.HandleFunc("DELETE /api/webhooks/configs/{name}", s.handleDeleteWebhook)
	mux.HandleFunc("PUT /api/templates/{name}", s.handleSaveTemplate)
	mux.HandleFunc("DELETE /api/templates/{name}", s.handleDeleteTemplate)
	mux.HandleFunc("PUT /api/roles/{name}", s.handleSaveRole)
	mux.HandleFunc("DELETE /api/roles/{name}", s.handleDeleteRole)
	mux.HandleFunc("PUT /api/mcp-servers/{name}", s.handleSaveMCPServer)
	mux.HandleFunc("DELETE /api/mcp-servers/{name}", s.handleDeleteMCPServer)
	mux.HandleFunc("PUT /api/boards/{name}/settings", s.handleBoardSettings)
	mux.HandleFunc("GET /api/notifications", s.handleNotifications)
	mux.HandleFunc("GET /api/chats", s.handleListChats)
	mux.HandleFunc("POST /api/chats", s.handleCreateChat)
	mux.HandleFunc("GET /api/chats/{id}", s.handleGetChat)
	mux.HandleFunc("DELETE /api/chats/{id}", s.handleDeleteChat)
	mux.HandleFunc("POST /api/chats/{id}/message", s.handleChatMessage)
	mux.HandleFunc("GET /api/chats/{id}/files", s.handleChatFiles)
	mux.HandleFunc("GET /api/chats/{id}/files/{name}", s.handleChatFileContent)
	mux.HandleFunc("GET /api/jobs", s.handleGetJobs)
	mux.HandleFunc("POST /api/jobs", s.handleCreateJob)
	mux.HandleFunc("GET /api/jobs/{id}", s.handleGetJob)
	mux.HandleFunc("PUT /api/jobs/{id}", s.handleUpdateJob)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.handleDeleteJob)
	mux.HandleFunc("POST /api/jobs/{id}/trigger", s.handleTriggerJob)
	mux.HandleFunc("POST /api/jobs/{id}/pause", s.handlePauseJob)
	mux.HandleFunc("POST /api/jobs/{id}/resume", s.handleResumeJob)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.handleCancelJob)
	mux.HandleFunc("GET /api/jobs/{id}/runs", s.handleJobRuns)
	if cfg.EnableScanner {
		mux.HandleFunc("POST /api/scan-secrets", s.handleStartScan)
		mux.HandleFunc("GET /api/scan-secrets", s.handleScanStatus)
	}

	sub, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", spaHandler(http.FS(sub)))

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

	sched.Start()
	s.ghSync.Start()
	s.dispatcher.Start()
	harness.RegisterHooks(s.cfg)
	if err := harness.EnsureRoleFiles(); err != nil {
		fmt.Fprintf(os.Stderr, "harness: could not write role prompt files: %v\n", err)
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
	defer s.terminals.CloseAll()
	return http.Serve(listener, handler)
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

	all := s.sessionCache.getSessions(forceRefresh)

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
			EstCostUSD:   estCost,
			IsActive:     sess.IsActive,
			ActivePID:    sess.ActivePID,
		}
		if !sess.Modified.IsZero() {
			as.Modified = sess.Modified.Format("2006-01-02T15:04:05Z")
		}
		if !sess.Created.IsZero() {
			as.Created = sess.Created.Format("2006-01-02T15:04:05Z")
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
		SessionID     string `json:"sessionId"`
		Provider      string `json:"provider"`
		ModelOverride string `json:"model,omitempty"`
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

	if req.ModelOverride != "" {
		sess.Model = req.ModelOverride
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
		Dir   string `json:"dir"`
		Tool  string `json:"tool"`
		Model string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Dir == "" {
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
		Models:             config.Models,
		ProviderPaths:      s.cfg.ProviderPaths,
		EnableScanner:      s.cfg.EnableScanner,
		EnableMCP:          s.cfg.EnableMCP,
		AgentPrompt:        s.cfg.AgentPrompt,
		ToolConfigFiles:    s.cfg.ToolConfigFiles,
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
	s.cfg.AgentPrompt = req.AgentPrompt
	if req.ToolConfigFiles != nil {
		s.cfg.ToolConfigFiles = req.ToolConfigFiles
	}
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
	versionCheckURL    = "https://vibecockpit.njannasch.workers.dev/api/version"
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

	all := s.sessionCache.getSessions(false)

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
		all := s.sessionCache.getSessions(false)
		inv = inventory.Scan(all, s.cfg.NewProjectDir)
	}

	s.inventoryCache = inv
	s.inventoryCachedAt = time.Now()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(inv)
}

func (s *server) handleTools(w http.ResponseWriter, _ *http.Request) {
	supported := make(map[string]bool)
	for _, id := range runner.SupportedTools() {
		supported[id] = true
	}

	var inv *inventory.Inventory
	if s.inventoryCache != nil && time.Since(s.inventoryCachedAt) < s.inventoryTTL {
		inv = s.inventoryCache
	} else {
		all := s.sessionCache.getSessions(false)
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
	var tools []toolEntry
	for _, t := range inv.Tools {
		if !supported[t.ID] {
			continue
		}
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
	all := s.sessionCache.getSessions(false)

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

func (s *server) discoverBoards() ([]*board.Board, error) {
	if s.demoMode {
		return board.DemoBoards(), nil
	}
	return board.Discover(s.cfg.NewProjectDir)
}

func (s *server) getSessionCostMap() map[string]float64 {
	all := s.sessionCache.getSessions(false)
	m := make(map[string]float64, len(all))
	for _, sess := range all {
		if sess.EstCostUSD > 0 {
			m[sess.ID] = sess.EstCostUSD
		}
	}
	return m
}

func (s *server) computeTaskSessionCost(sessionIDs []string) float64 {
	all := s.sessionCache.getSessions(false)
	var total float64
	for _, sess := range all {
		for _, sid := range sessionIDs {
			if sess.ID == sid {
				total += sess.EstCostUSD
			}
		}
	}
	return total
}

func (s *server) enrichBoardCosts(boards []*board.Board) {
	sessionCosts := s.getSessionCostMap()
	for _, b := range boards {
		for i := range b.Tasks {
			t := &b.Tasks[i]
			if len(t.Sessions) == 0 {
				continue
			}
			if t.CostAtEnd > 0 && t.CostAtStart > 0 {
				t.Cost = t.CostAtEnd - t.CostAtStart
				if t.Cost < 0 {
					t.Cost = 0
				}
				continue
			} else if t.CostAtEnd > 0 {
				continue
			}
			var currentTotal float64
			for _, sid := range t.Sessions {
				currentTotal += sessionCosts[sid]
			}
			isActive := t.Status == "in-progress" || t.Status == "claimed"
			if t.CostAtStart > 0 && isActive {
				t.Cost = currentTotal - t.CostAtStart
				if t.Cost < 0 {
					t.Cost = 0
				}
			} else if t.Cost == 0 && isActive {
				t.Cost = currentTotal
			}
		}
	}
}

func (s *server) handleGetBoards(w http.ResponseWriter, _ *http.Request) {
	boards, err := s.discoverBoards()
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	s.enrichBoardCosts(boards)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(boards)
}

func (s *server) handleGetBoard(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	boards, _ := s.discoverBoards()
	s.enrichBoardCosts(boards)
	b := board.FindBoard(boards, name)
	if b == nil {
		jsonError(w, "board not found", 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(b)
}

func (s *server) handleCreateBoard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Project string `json:"project"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		jsonError(w, "name required", 400)
		return
	}
	if req.Project == "" {
		req.Project = "."
	}
	b, err := board.CreateBoard(req.Name, req.Project)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(b)
}

func (s *server) handleAddTask(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Title       string   `json:"title"`
		Priority    string   `json:"priority"`
		Description string   `json:"description"`
		Tool        string   `json:"tool"`
		Model       string   `json:"model"`
		Role        string   `json:"role"`
		Template    string   `json:"template"`
		Acceptance  []string `json:"acceptance"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Title == "" {
		jsonError(w, "title required", 400)
		return
	}
	boards, _ := s.discoverBoards()
	b := board.FindBoard(boards, name)
	if b == nil {
		jsonError(w, "board not found", 404)
		return
	}
	tmpl, err := s.templateByName(req.Template)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	b.AddTask(req.Title, req.Priority, req.Description)
	task := &b.Tasks[len(b.Tasks)-1]
	task.Tool = req.Tool
	task.Model = req.Model
	task.Role = req.Role
	task.Acceptance = req.Acceptance
	if tmpl != nil {
		harness.ApplyTemplate(task, *tmpl)
	}
	task.CreatedBy = "human"
	if err := b.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(task)
}

// templateByName resolves a playbook name from config. An empty name is
// valid (no template); an unknown one is a client error.
func (s *server) templateByName(name string) (*config.TaskTemplate, error) {
	if name == "" {
		return nil, nil
	}
	tmpl, ok := s.cfg.Templates[name]
	if !ok {
		return nil, fmt.Errorf("unknown template %q", name)
	}
	return &tmpl, nil
}

// handleBulkAddTasks creates many tasks at once — e.g. one per module
// for an overnight test-coverage run. All tasks share the request's
// role/tool/model/priority/template and are optionally claimed right
// away so the dispatcher picks them up.
func (s *server) handleBulkAddTasks(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Titles   []string `json:"titles"`
		Template string   `json:"template"`
		Role     string   `json:"role"`
		Tool     string   `json:"tool"`
		Model    string   `json:"model"`
		Priority string   `json:"priority"`
		Claim    bool     `json:"claim"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Titles) == 0 {
		jsonError(w, "titles required", 400)
		return
	}
	if len(req.Titles) > 100 {
		jsonError(w, "too many titles (max 100)", 400)
		return
	}
	boards, _ := s.discoverBoards()
	b := board.FindBoard(boards, name)
	if b == nil {
		jsonError(w, "board not found", 404)
		return
	}
	tmpl, err := s.templateByName(req.Template)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}

	created := make([]*board.Task, 0, len(req.Titles))
	for _, title := range req.Titles {
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		b.AddTask(title, req.Priority, "")
		task := &b.Tasks[len(b.Tasks)-1]
		task.Tool = req.Tool
		task.Model = req.Model
		task.Role = req.Role
		if tmpl != nil {
			harness.ApplyTemplate(task, *tmpl)
		}
		task.CreatedBy = "human"
		if req.Claim {
			_ = b.MoveTaskBy(task.ID, "claimed", "human")
		}
		created = append(created, task)
	}
	if err := b.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(created)
}

// handleTemplates exposes the configured playbooks and role names so
// the UI can offer them when creating tasks.
func (s *server) handleTemplates(w http.ResponseWriter, _ *http.Request) {
	roles := make([]string, 0, len(s.cfg.Roles)+4)
	seen := map[string]bool{}
	for name := range s.cfg.Roles {
		seen[name] = true
		roles = append(roles, name)
	}
	for _, name := range []string{"triage", "implement", "critic", "fixer"} {
		if !seen[name] {
			roles = append(roles, name)
		}
	}
	sort.Strings(roles)
	if s.cfg.Templates == nil {
		s.cfg.Templates = map[string]config.TaskTemplate{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"templates": s.cfg.Templates,
		"roles":     roles,
	})
}

func (s *server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	boardName := r.PathValue("name")
	taskID := r.PathValue("id")
	var req map[string]any
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	boards, _ := s.discoverBoards()
	b := board.FindBoard(boards, boardName)
	if b == nil {
		jsonError(w, "board not found", 404)
		return
	}
	t, _ := b.FindTask(taskID)
	if t == nil {
		jsonError(w, "task not found", 404)
		return
	}
	by := "human"
	if v, ok := req["status"].(string); ok && v != "" {
		if v == "archived" {
			if err := b.ArchiveTask(taskID, by); err != nil {
				jsonError(w, err.Error(), 400)
				return
			}
		} else if err := b.MoveTaskBy(taskID, v, by); err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		if len(t.Sessions) > 0 {
			sessionCost := s.computeTaskSessionCost(t.Sessions)
			switch v {
			case "in-progress":
				if t.CostAtEnd > 0 {
					t.CostAtStart = sessionCost
					t.CostAtEnd = 0
					t.Cost = 0
				} else if t.CostAtStart == 0 {
					t.CostAtStart = sessionCost
				}
			case "done", "review":
				t.CostAtEnd = sessionCost
				t.Cost = t.CostAtEnd - t.CostAtStart
				if t.Cost < 0 {
					t.Cost = 0
				}
			}
		}
	}
	if v, ok := req["title"].(string); ok && v != t.Title {
		t.RecordHistory("title", by, t.Title+" → "+v)
		t.Title = v
	}
	if v, ok := req["priority"].(string); ok && v != t.Priority {
		t.RecordHistory("priority", by, t.Priority+" → "+v)
		t.Priority = v
	}
	if v, ok := req["description"].(string); ok {
		t.Description = v
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if v, ok := req["tool"].(string); ok && v != t.Tool {
		t.RecordHistory("tool", by, t.Tool+" → "+v)
		t.Tool = v
	}
	if v, ok := req["model"].(string); ok && v != t.Model {
		t.RecordHistory("model", by, t.Model+" → "+v)
		t.Model = v
	}
	if v, ok := req["role"].(string); ok && v != t.Role {
		t.RecordHistory("role", by, t.Role+" → "+v)
		t.Role = v
	}
	if v, ok := req["summary"].(string); ok {
		t.Summary = v
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if v, ok := req["session_id"].(string); ok && v != "" {
		t.LinkSession(v, by)
	}
	if v, ok := req["acceptance"].([]any); ok {
		var acc []string
		for _, a := range v {
			if s, ok := a.(string); ok {
				acc = append(acc, s)
			}
		}
		t.Acceptance = acc
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if v, ok := req["mcp"].([]any); ok {
		var mcp []string
		for _, a := range v {
			if s, ok := a.(string); ok {
				mcp = append(mcp, s)
			}
		}
		t.MCP = mcp
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if v, ok := req["maxIterations"].(float64); ok {
		t.MaxIterations = int(v)
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := b.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(t)
}

func (s *server) handleMoveTaskToBoard(w http.ResponseWriter, r *http.Request) {
	fromName := r.PathValue("name")
	taskID := r.PathValue("id")
	var req struct {
		ToBoard string `json:"toBoard"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ToBoard == "" {
		jsonError(w, "toBoard required", 400)
		return
	}
	boards, _ := s.discoverBoards()
	from := board.FindBoard(boards, fromName)
	if from == nil {
		jsonError(w, "source board not found", 404)
		return
	}
	to := board.FindBoard(boards, req.ToBoard)
	if to == nil {
		jsonError(w, "target board not found", 404)
		return
	}
	if err := board.MoveTaskToBoard(from, to, taskID); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	if err := from.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	if err := to.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleDeleteBoard(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := board.DeleteBoard(name, s.cfg.NewProjectDir); err != nil {
		jsonError(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleRunTask(w http.ResponseWriter, r *http.Request) {
	boardName := r.PathValue("name")
	taskID := r.PathValue("id")

	go func() {
		opts := runner.RunOpts{TaskID: taskID, BoardName: boardName, Headless: true}
		if err := runner.Run(s.cfg, opts); err != nil {
			fmt.Fprintf(os.Stderr, "Agent run error: %v\n", err)
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "spawned", "task": taskID})
}

func (s *server) handleGetAgents(w http.ResponseWriter, _ *http.Request) {
	runs := runner.GetActiveRuns()
	if runs == nil {
		runs = []runner.AgentRun{}
	}
	s.enrichAgentCosts(runs)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(runs)
}

func (s *server) enrichAgentCosts(runs []runner.AgentRun) {
	all := s.sessionCache.getSessions(false)
	for i := range runs {
		if runs[i].Cost > 0 || runs[i].Status == "running" {
			continue
		}
		for _, sess := range all {
			if sess.ProjectPath == runs[i].WorkDir && !sess.Modified.IsZero() &&
				!sess.Modified.Before(runs[i].StartedAt) && sess.EstCostUSD > 0 {
				runs[i].Cost = sess.EstCostUSD
				runner.SetRunCost(runs[i].TaskID, sess.EstCostUSD)
				break
			}
		}
	}
}

func (s *server) handleStopAgent(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	if err := runner.StopAgent(taskID); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleAgentLog(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	logResp, err := runner.GetAgentLog(taskID)
	if err != nil {
		jsonError(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logResp)
}

func (s *server) handleDeleteAgentRun(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	cleanupBranch := r.URL.Query().Get("branch") == "true"
	if err := runner.DeleteRun(taskID, cleanupBranch); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleAgentDiff(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	diff, err := runner.GetAgentDiff(taskID)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"diff": diff})
}

func (s *server) handleAgentMerge(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	if err := runner.MergeAgentBranch(taskID); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	boardName := r.PathValue("name")
	taskID := r.PathValue("id")
	boards, _ := s.discoverBoards()
	b := board.FindBoard(boards, boardName)
	if b == nil {
		jsonError(w, "board not found", 404)
		return
	}
	if err := b.DeleteTask(taskID); err != nil {
		jsonError(w, err.Error(), 404)
		return
	}
	if err := b.Save(); err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

// -- Chat handlers --

func (s *server) handleListChats(w http.ResponseWriter, _ *http.Request) {
	chats, err := s.chatMgr.ListChats()
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(chats)
}

func (s *server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c, err := s.chatMgr.GetChat(id)
	if err != nil {
		jsonError(w, "chat not found", 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c)
}

func (s *server) handleCreateChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string   `json:"name"`
		Tool       string   `json:"tool"`
		Model      string   `json:"model"`
		Project    string   `json:"project"`
		MCPServers []string `json:"mcpServers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		jsonError(w, "name is required", 400)
		return
	}
	c, err := s.chatMgr.CreateChat(req.Name, req.Tool, req.Model, req.Project, req.MCPServers)
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c)
}

func (s *server) handleDeleteChat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.chatMgr.DeleteChat(id); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleChatMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req chat.SendOpts
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Content == "" {
		jsonError(w, "content is required", 400)
		return
	}
	msg, err := s.chatMgr.SendMessage(id, req)
	if err != nil {
		jsonError(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(msg)
}

func (s *server) handleChatFiles(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	files, err := s.chatMgr.ListFiles(id)
	if err != nil {
		jsonError(w, err.Error(), 404)
		return
	}
	if files == nil {
		files = []chat.ChatFile{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(files)
}

func (s *server) handleChatFileContent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := r.PathValue("name")
	content, err := s.chatMgr.ReadFile(id, name)
	if err != nil {
		jsonError(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"name": name, "content": content})
}

// -- Notifications handler --

type notification struct {
	Type    string `json:"type"`
	Title   string `json:"title"`
	Message string `json:"message"`
	TaskID  string `json:"taskId"`
}

func (s *server) handleNotifications(w http.ResponseWriter, _ *http.Request) {
	runs := runner.GetActiveRuns()
	var notifs []notification

	for _, r := range runs {
		prev, seen := s.lastSeenAgents[r.TaskID]
		if !seen {
			s.lastSeenAgents[r.TaskID] = r.Status
			continue
		}
		if prev == "running" && r.Status != "running" {
			msg := fmt.Sprintf("%s finished (%s)", r.TaskTitle, r.Status)
			if r.Cost > 0 {
				msg += fmt.Sprintf(" — ~$%.2f", r.Cost)
			}
			notifs = append(notifs, notification{
				Type:    r.Status,
				Title:   "Agent " + r.Status,
				Message: msg,
				TaskID:  r.TaskID,
			})
		}
		s.lastSeenAgents[r.TaskID] = r.Status
	}

	if notifs == nil {
		notifs = []notification{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(notifs)
}

// -- Quick Run handler --

func (s *server) handleQuickRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prompt  string `json:"prompt"`
		Project string `json:"project"`
		Tool    string `json:"tool"`
		Model   string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Prompt == "" {
		jsonError(w, "prompt is required", 400)
		return
	}
	if req.Tool == "" {
		req.Tool = "claude"
	}

	taskID := fmt.Sprintf("quick-%d", time.Now().UnixMilli())

	go func() {
		opts := runner.RunOpts{TaskID: taskID, Headless: true}
		dt := runner.DirectTask{
			Title:   "Quick run",
			Prompt:  req.Prompt,
			Tool:    req.Tool,
			Model:   req.Model,
			Project: req.Project,
		}
		if err := runner.RunDirect(s.cfg, opts, dt); err != nil {
			fmt.Fprintf(os.Stderr, "Quick run error: %v\n", err)
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "spawned", "taskId": taskID})
}

// -- Webhook handlers --

// handleWebhook receives inbound webhooks (POST /api/webhooks/{name})
// declared in config. This path is exempt from bearer auth — senders
// authenticate via the per-endpoint HMAC signature instead.
func (s *server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	status, detail := s.webhooks.Handle(r.PathValue("name"), r)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"detail": detail})
}

// handleWebhookDeliveries lists recent webhook deliveries (newest first)
// so users can debug their GitHub webhook configuration.
func (s *server) handleWebhookDeliveries(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.webhooks.Deliveries())
}

// handleWebhookConfigs describes the configured webhook endpoints so the
// UI can render setup instructions. Secrets are never exposed — only
// which env var should hold them and whether it is currently set.
func (s *server) handleWebhookConfigs(w http.ResponseWriter, _ *http.Request) {
	type webhookInfo struct {
		Name      string `json:"name"`
		Source    string `json:"source"`
		Board     string `json:"board"`
		Path      string `json:"path"` // URL path to register at the source
		SecretEnv string `json:"secretEnv,omitempty"`
		SecretSet bool   `json:"secretSet"`
	}
	infos := make([]webhookInfo, 0, len(s.cfg.Webhooks))
	for _, wc := range s.cfg.Webhooks {
		infos = append(infos, webhookInfo{
			Name:      wc.Name,
			Source:    wc.Source,
			Board:     wc.Board,
			Path:      "/api/webhooks/" + wc.Name,
			SecretEnv: wc.SecretEnv,
			SecretSet: wc.SecretEnv != "" && os.Getenv(wc.SecretEnv) != "",
		})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(infos)
}

// handleDemoBoard seeds a "demo" board that showcases the harness:
// roles, rules, external refs and summaries pre-filled. Refuses to
// overwrite an existing demo board.
func (s *server) handleDemoBoard(w http.ResponseWriter, _ *http.Request) {
	b, err := board.CreateBoard("demo", ".")
	if err != nil {
		jsonError(w, err.Error(), 409)
		return
	}

	seed := []struct {
		title, status, role, summary string
	}{
		{"Triage: login page crash reports", "backlog", "triage", ""},
		{"Implement rate limiting on /api/login", "claimed", "implement", ""},
		{"Fix flaky checkout test", "in-progress", "fixer", ""},
		{"Review: refactor session store", "review", "critic", "VERDICT: PASS — 2 minor nits"},
		{"Update all dependencies", "done", "", "✔ All 42 tests passed"},
	}
	for _, st := range seed {
		t := b.AddTask(st.title, "medium", "Demo task — safe to delete.")
		got, _ := b.FindTask(t.ID)
		got.Role = st.role
		got.Summary = st.summary
		_ = b.MoveTaskBy(t.ID, st.status, "demo-seed")
	}
	// Mirror one task to a fake GitHub issue so external sync is visible.
	ext, _ := b.FindTask(b.Tasks[0].ID)
	ext.ExternalRef = "github:demo/shop#12"
	ext.ExternalURL = "https://github.com/demo/shop/issues/12"

	// A working rule example: implementation work that lands in review
	// is handed to the critic role automatically.
	b.Rules = []board.Rule{{
		On:   "task.review",
		If:   `task.role == "implement"`,
		Then: board.RuleAction{SetRole: "critic", Move: "claimed"},
	}}

	// Showcase GitHub status comments on the mirrored demo issue.
	b.StatusComments = true

	if err := b.Save(); err != nil {
		jsonError(w, "save demo board: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(b)
}

// -- Scheduled Jobs handlers --

type jobWithStats struct {
	scheduler.Job
	RunCount   int     `json:"runCount"`
	AvgCost    float64 `json:"avgCost,omitempty"`
	TotalCost  float64 `json:"totalCost,omitempty"`
	LastOutput string  `json:"lastOutput,omitempty"`
}

func (s *server) handleGetJobs(w http.ResponseWriter, _ *http.Request) {
	jobs := s.scheduler.GetJobs()
	out := make([]jobWithStats, len(jobs))
	allRuns := runner.GetActiveRuns()
	for i, j := range jobs {
		out[i] = jobWithStats{Job: j}
		prefix := "job-" + j.ID
		var total float64
		var count int
		var latestRun *runner.AgentRun
		for ri := range allRuns {
			r := &allRuns[ri]
			if strings.HasPrefix(r.TaskID, prefix) {
				count++
				total += r.Cost
				if latestRun == nil || r.StartedAt.After(latestRun.StartedAt) {
					latestRun = r
				}
			}
		}
		if latestRun != nil && latestRun.Status != "running" {
			if logResp, err := runner.GetAgentLog(latestRun.TaskID); err == nil && logResp.Status != "" {
				preview := logResp.Status
				if len(preview) > 200 {
					preview = preview[:200] + "..."
				}
				out[i].LastOutput = preview
			}
		}
		out[i].RunCount = count
		out[i].TotalCost = total
		if count > 0 {
			out[i].AvgCost = total / float64(count)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j := s.scheduler.GetJob(id)
	if j == nil {
		jsonError(w, "job not found", 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(j)
}

func (s *server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	var j scheduler.Job
	if err := json.NewDecoder(r.Body).Decode(&j); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if j.Name == "" || j.Cron == "" || j.Prompt == "" {
		jsonError(w, "name, cron, and prompt are required", 400)
		return
	}
	created, err := s.scheduler.CreateJob(j)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(created)
}

func (s *server) handleUpdateJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var updates map[string]any
	if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	updated, err := s.scheduler.UpdateJob(id, updates)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(updated)
}

func (s *server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.scheduler.DeleteJob(id); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleTriggerJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.scheduler.TriggerJob(id); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "triggered"})
}

func (s *server) handlePauseJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.scheduler.PauseJob(id); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleResumeJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.scheduler.ResumeJob(id); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.scheduler.CancelJob(id); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleJobRuns(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	runs := s.scheduler.GetJobRuns(id)
	if runs == nil {
		runs = []runner.AgentRun{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(runs)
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
	u := fmt.Sprintf("%s?v=%s&os=%s&arch=%s",
		versionCheckURL, currentVersion, runtime.GOOS, runtime.GOARCH)
	ctx, cancel := context.WithTimeout(context.Background(), latestFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return versionResponse{}
	}
	req.Header.Set("User-Agent", "vibecockpit/"+currentVersion)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return versionResponse{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return versionResponse{}
	}
	var v versionResponse
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return versionResponse{}
	}
	return v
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
