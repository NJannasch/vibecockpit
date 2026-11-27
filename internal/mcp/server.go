package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/audit"
	"vibecockpit/internal/costs"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/memory"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/sanitize"
	"vibecockpit/internal/scancache"
	"vibecockpit/internal/scanner"
	"vibecockpit/internal/search"
	"vibecockpit/internal/stats"
)

type cachedProviderSessions struct {
	sessions  []provider.Session
	scannedAt time.Time
}

type Server struct {
	providers     []provider.Provider
	version       string
	workspaceDir  string
	audit         *audit.Logger
	mem           *memory.Index // nil if init failed; search_memory still responds, just with no hits
	memIndexer    *memory.Indexer
	cacheMu       sync.Mutex
	providerCache map[string]cachedProviderSessions
	cacheTTL      time.Duration
	diskCache     *scancache.Cache
}

// SetDiskCache attaches a shared disk-backed scan cache used for unfiltered
// multi-provider scans so MCP cold starts reuse recent Web/CLI scans.
func (s *Server) SetDiskCache(c *scancache.Cache) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	s.diskCache = c
}

// NewServer wires up the MCP handlers. Pass mem=nil when the memory
// index is unavailable; the server still serves the rest of the API.
func NewServer(providers []provider.Provider, version, workspaceDir string, mem *memory.Index) *Server {
	s := &Server{
		providers:     providers,
		version:       version,
		workspaceDir:  workspaceDir,
		audit:         audit.NewLogger(),
		mem:           mem,
		providerCache: make(map[string]cachedProviderSessions),
		cacheTTL:      10 * time.Second,
	}
	if mem != nil {
		s.memIndexer = memory.NewIndexer(mem)
	}
	return s
}

// HandleHTTPRequest is the entry point for MCP-over-HTTP transport.
// It parses one JSON-RPC request, dispatches it through the same
// handle() the stdio path uses, and returns the JSON-encoded response
// (with the trailing newline from writeResult/writeError stripped).
//
// Returns nil bytes when the request is a JSON-RPC notification (no
// id field, or a notifications/* method) so the HTTP caller can reply
// with 204 No Content. Always returns nil error — protocol-level
// failures are encoded as JSON-RPC error responses.
func (s *Server) HandleHTTPRequest(body []byte) []byte {
	var req jsonRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		var buf bytes.Buffer
		writeError(&buf, nil, -32700, "Parse error")
		return bytes.TrimRight(buf.Bytes(), "\n")
	}
	var buf bytes.Buffer
	s.handle(&buf, &req)
	out := bytes.TrimRight(buf.Bytes(), "\n")
	if len(out) == 0 {
		// notification — no response per JSON-RPC 2.0
		return nil
	}
	return out
}

// Run starts the MCP server, reading JSON-RPC from stdin and writing to stdout.
func (s *Server) Run() error {
	if s.memIndexer != nil {
		go s.memIndexer.IndexAll(context.Background(), s.providers)
	}
	reader := bufio.NewReader(os.Stdin)
	writer := os.Stdout

	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}

		var req jsonRPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			writeError(writer, nil, -32700, "Parse error")
			continue
		}

		s.handle(writer, &req)
	}
}

func (s *Server) handle(w io.Writer, req *jsonRPCRequest) {
	switch req.Method {
	case "initialize":
		writeResult(w, req.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "vibecockpit",
				"version": s.version,
			},
		})

	case "notifications/initialized":
		// no response needed

	case "tools/list":
		writeResult(w, req.ID, map[string]any{
			"tools": s.toolDefinitions(),
		})

	case "tools/call":
		s.handleToolCall(w, req)

	default:
		writeError(w, req.ID, -32601, fmt.Sprintf("Method not found: %s", req.Method))
	}
}

func (s *Server) toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_sessions",
			"description": "List all AI coding sessions across all detected tools (Claude Code, Codex, Copilot, Gemini, OpenCode, Agy, DSH, Pi, remote). Returns sanitized session metadata sorted by most recently modified.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": map[string]any{
						"type":        "string",
						"description": "Filter by provider name (e.g. 'claude', 'codex', 'agy'). Omit for all.",
					},
					"project": map[string]any{
						"type":        "string",
						"description": "Filter by case-insensitive substring match against project name or path.",
					},
					"days": map[string]any{
						"type":        "integer",
						"description": "Only include sessions modified within the last N days. Omit or 0 for all.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of sessions to return. Default 20.",
					},
					"include_subagents": map[string]any{
						"type":        "boolean",
						"description": "Include child/subagent sessions (e.g. Agy subagents). Default false.",
					},
				},
			},
		},
		{
			"name":        "search_sessions",
			"description": "Fuzzy search across all coding sessions. Supports structured filters like 'model:opus', 'branch:main', 'active'. Returns sanitized results ranked by relevance.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search query. Supports fuzzy text and filters (model:X, branch:X, provider:X, active).",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "search_memory",
			"description": "Full-text search across the *content* of every transcript across every tool — Claude Code, Claude Desktop, Codex, Cursor, etc. Use this to recall what you (or a past agent) actually said about a topic. Returns sanitized snippets with the matched terms highlighted via <mark> tags, plus the session_id you can pass to get_session_detail to read the full conversation.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "FTS5 search query. Examples: 'auth bug', '\"jwt validation\"', 'auth NOT okta', 'migrat*'. Porter-stemmed (auth matches authenticate). Tokens with punctuation ('example.com', 'v1.2.3', 'feat/login') are auto-quoted on retry, so they Just Work without manual escaping. Required.",
					},
					"provider": map[string]any{
						"type":        "string",
						"description": "Optional comma-separated providers to limit the search ('claude,cursor'). Omit to search everything.",
					},
					"project": map[string]any{
						"type":        "string",
						"description": "Optional project name substring to narrow results.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum results to return. Default 10.",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "get_session_context",
			"description": "Read a window of messages around a specific point in a session — typically called after search_memory hits a session at a particular message_idx, to see what was said immediately before/after. Returns up to (2*window+1) sanitized messages with role, timestamp, and content; the result whose isCenter is true is the anchor message.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{
						"type":        "string",
						"description": "Session id (from list_sessions or search_memory).",
					},
					"center": map[string]any{
						"type":        "integer",
						"description": "Anchor message index (0-based; from search_memory's messageIdx).",
					},
					"window": map[string]any{
						"type":        "integer",
						"description": "How many messages on each side to include. Default 3 (so 7 total). Capped at 50.",
					},
				},
				"required": []string{"session_id", "center"},
			},
		},
		{
			"name":        "get_session_detail",
			"description": "Get detailed information about a specific coding session. Returns sanitized metadata including project path, model, branch, message count, and timestamps.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{
						"type":        "string",
						"description": "The session ID to look up.",
					},
				},
				"required": []string{"session_id"},
			},
		},
		{
			"name":        "scan_secrets",
			"description": "Scan all AI coding session files for leaked secrets (API keys, tokens, passwords, private keys). Uses 200+ gitleaks detection rules. Returns findings with redacted matches — never exposes the actual secret values.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": map[string]any{
						"type":        "string",
						"description": "Scan only sessions from this provider. Omit for all.",
					},
				},
			},
		},
		{
			"name":        "get_costs",
			"description": "Get cost breakdown for AI coding sessions. Returns total spend, per-provider costs, per-project costs, and daily cost history.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"days": map[string]any{
						"type":        "integer",
						"description": "Number of days to look back. Default 30.",
					},
				},
			},
		},
		{
			"name":        "get_stats",
			"description": "Get adoption statistics and timeline. Returns tool usage stats, adoption timeline events, artifact inventory, and summary metrics like first activity date, most active tool/project, and total counts.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "get_inventory",
			"description": "Get tool inventory. Filter by type and/or search query to avoid large responses.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type": map[string]any{
						"type":        "string",
						"description": "Filter by category: tools, models, mcpServers, instructionFiles, skills, memories, sensitiveFiles, ideExtensions, scanLog.",
						"enum":        []string{"tools", "models", "mcpServers", "instructionFiles", "skills", "memories", "sensitiveFiles", "ideExtensions", "scanLog"},
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Fuzzy search across names, paths, sources. Case-insensitive.",
					},
				},
			},
		},
		{
			"name":        "rescan",
			"description": "Trigger a fresh scan. Returns updated data for the requested scope. Use after making changes that should be reflected in VibeCockpit.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope": map[string]any{
						"type":        "string",
						"description": "What to rescan: 'all' (default), 'sessions', 'inventory', 'stats', or 'costs'.",
						"enum":        []string{"all", "sessions", "inventory", "stats", "costs"},
					},
					"provider": map[string]any{
						"type":        "string",
						"description": "Filter by provider (only applies to sessions/costs scope). Omit for all.",
					},
				},
			},
		},
	}
}

func (s *Server) handleToolCall(w io.Writer, req *jsonRPCRequest) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &call); err != nil {
		writeError(w, req.ID, -32602, "Invalid params")
		return
	}

	var result any
	var resultJSON []byte
	var count int

	switch call.Name {
	case "list_sessions":
		var args struct {
			Provider         string `json:"provider"`
			Project          string `json:"project"`
			Days             int    `json:"days"`
			Limit            int    `json:"limit"`
			IncludeSubagents bool   `json:"include_subagents"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		if args.Limit <= 0 {
			args.Limit = 20
		}
		result, count = s.listSessions(args.Provider, args.Project, args.Days, args.Limit, args.IncludeSubagents)

	case "search_sessions":
		var args struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		result, count = s.searchSessions(args.Query)

	case "search_memory":
		var args struct {
			Query    string `json:"query"`
			Provider string `json:"provider"`
			Project  string `json:"project"`
			Limit    int    `json:"limit"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		result, count = s.searchMemory(args.Query, args.Provider, args.Project, args.Limit)

	case "get_session_context":
		var args struct {
			SessionID string `json:"session_id"`
			Center    int    `json:"center"`
			Window    int    `json:"window"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		if args.Window == 0 {
			args.Window = 3
		}
		result, count = s.getSessionContext(args.SessionID, args.Center, args.Window)

	case "get_session_detail":
		var args struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		result, count = s.getSessionDetail(args.SessionID)

	case "scan_secrets":
		sc := scanner.New(s.providers)
		sc.Start()
		// Poll until done (max 120s)
		deadline := time.Now().Add(120 * time.Second)
		var status scanner.Status
		for time.Now().Before(deadline) {
			status = sc.GetStatus()
			if status.State == "done" {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		result = status
		count = status.FindingCount

	case "get_costs":
		var args struct {
			Days int `json:"days"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		if args.Days == 0 {
			args.Days = 30
		}
		all := s.allSessions()
		for i := range all {
			all[i].EstCostUSD = costs.EstimateCost(all[i].Model, all[i].Tokens)
		}
		since := time.Now().AddDate(0, 0, -args.Days)
		result = costs.Aggregate(all, since)
		count = len(all)

	case "get_stats":
		all := s.inventorySessions()
		inv := inventory.Scan(all, s.workspaceDir)
		result = stats.Compute(all, inv)
		count = len(all)

	case "get_inventory":
		var args struct {
			Type  string `json:"type"`
			Query string `json:"query"`
		}
		if len(call.Arguments) > 0 {
			_ = json.Unmarshal(call.Arguments, &args)
		}
		all := s.inventorySessions()
		inv := inventory.Scan(all, s.workspaceDir)
		q := strings.ToLower(args.Query)
		matchStr := func(fields ...string) bool {
			if q == "" {
				return true
			}
			for _, f := range fields {
				if strings.Contains(strings.ToLower(f), q) {
					return true
				}
			}
			return false
		}
		if args.Type != "" || args.Query != "" {
			filtered := &inventory.Inventory{ScanDurationMs: inv.ScanDurationMs, ScannedAt: inv.ScannedAt}
			if args.Type == "" || args.Type == "tools" {
				for _, t := range inv.Tools {
					if matchStr(t.Name, t.ID, t.BinaryPath) {
						filtered.Tools = append(filtered.Tools, t)
					}
				}
			}
			if args.Type == "" || args.Type == "models" {
				for _, m := range inv.Models {
					if matchStr(m.Model, m.Provider) {
						filtered.Models = append(filtered.Models, m)
					}
				}
			}
			if args.Type == "" || args.Type == "mcpServers" {
				for _, m := range inv.MCPServers {
					if matchStr(m.Name, m.Command, m.Source, m.SourcePath, m.Scope) {
						filtered.MCPServers = append(filtered.MCPServers, m)
					}
				}
			}
			if args.Type == "" || args.Type == "instructionFiles" {
				for _, f := range inv.InstructionFiles {
					if matchStr(f.Type, f.Path, f.ProjectName) {
						filtered.InstructionFiles = append(filtered.InstructionFiles, f)
					}
				}
			}
			if args.Type == "" || args.Type == "skills" {
				for _, sk := range inv.Skills {
					if matchStr(sk.Name, sk.Description, sk.Source, sk.Path) {
						filtered.Skills = append(filtered.Skills, sk)
					}
				}
			}
			if args.Type == "" || args.Type == "memories" {
				for _, m := range inv.Memories {
					if matchStr(m.Name, m.Description, m.Path, m.ProjectName) {
						filtered.Memories = append(filtered.Memories, m)
					}
				}
			}
			if args.Type == "" || args.Type == "sensitiveFiles" {
				for _, sf := range inv.SensitiveFiles {
					if matchStr(sf.Name, sf.Path, sf.ProjectName, sf.Risk) {
						filtered.SensitiveFiles = append(filtered.SensitiveFiles, sf)
					}
				}
			}
			if args.Type == "" || args.Type == "ideExtensions" {
				for _, e := range inv.IDEExtensions {
					if matchStr(e.Name, e.ID, e.Publisher, e.IDE) {
						filtered.IDEExtensions = append(filtered.IDEExtensions, e)
					}
				}
			}
			if args.Type == "scanLog" {
				for _, e := range inv.ScanLog {
					if matchStr(e.Path, e.Type) {
						filtered.ScanLog = append(filtered.ScanLog, e)
					}
				}
			}
			result = filtered
			count = len(filtered.Tools) + len(filtered.Models) + len(filtered.MCPServers) +
				len(filtered.InstructionFiles) + len(filtered.Skills) + len(filtered.Memories) +
				len(filtered.SensitiveFiles) + len(filtered.IDEExtensions)
		} else {
			result = inv
			count = 1
		}

	case "rescan":
		var args struct {
			Scope    string `json:"scope"`
			Provider string `json:"provider"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			writeError(w, req.ID, -32602, "Invalid arguments: "+err.Error())
			return
		}
		if args.Scope == "" {
			args.Scope = "all"
		}

		out := map[string]any{"scope": args.Scope}
		var all []provider.Session
		if args.Scope == "sessions" && args.Provider != "" {
			all = s.scanProviders(args.Provider, true)
		} else {
			all = s.scanProviders("", true)
		}
		if s.memIndexer != nil {
			go s.memIndexer.IndexAll(context.Background(), s.providers)
		}

		switch args.Scope {
		case "sessions":
			sessions, _ := s.listSessions(args.Provider, "", 0, 1000, false)
			out["sessions"] = sessions
			count = len(all)
		case "inventory":
			out["inventory"] = inventory.Scan(all, s.workspaceDir)
			count = 1
		case "stats":
			inv := inventory.Scan(all, s.workspaceDir)
			out["stats"] = stats.Compute(all, inv)
			count = len(all)
		case "costs":
			for i := range all {
				all[i].EstCostUSD = costs.EstimateCost(all[i].Model, all[i].Tokens)
			}
			since := time.Now().AddDate(0, 0, -30)
			out["costs"] = costs.Aggregate(all, since)
			count = len(all)
		default: // "all"
			sessions, _ := s.listSessions(args.Provider, "", 0, 1000, false)
			for i := range all {
				all[i].EstCostUSD = costs.EstimateCost(all[i].Model, all[i].Tokens)
			}
			inv := inventory.Scan(all, s.workspaceDir)
			since := time.Now().AddDate(0, 0, -30)
			out["sessions"] = sessions
			out["inventory"] = inv
			out["stats"] = stats.Compute(all, inv)
			out["costs"] = costs.Aggregate(all, since)
			count = len(all)
		}

		result = out

	default:
		writeError(w, req.ID, -32602, fmt.Sprintf("Unknown tool: %s", call.Name))
		return
	}

	resultJSON, _ = json.Marshal(result)
	s.audit.Log(call.Name, call.Arguments, resultJSON, count)

	writeResult(w, req.ID, map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(resultJSON)},
		},
	})
}

func (s *Server) allSessions() []provider.Session {
	return s.scanProviders("", false)
}

// scanProviders scans matching providers concurrently and caches each
// provider's results for cacheTTL. When providerFilter is non-empty, only
// providers with a matching Name() are scanned.
func (s *Server) scanProviders(providerFilter string, forceRefresh bool) []provider.Session {
	if providerFilter == "" {
		s.cacheMu.Lock()
		dc := s.diskCache
		s.cacheMu.Unlock()
		if dc != nil {
			sessions := dc.GetSessions(forceRefresh)
			cp := append([]provider.Session(nil), sessions...)
			sort.Slice(cp, func(i, j int) bool {
				return cp[i].Modified.After(cp[j].Modified)
			})
			return cp
		}
	}

	var targets []provider.Provider
	for _, p := range s.providers {
		if providerFilter != "" && p.Name() != providerFilter {
			continue
		}
		targets = append(targets, p)
	}
	if len(targets) == 0 {
		return nil
	}

	now := time.Now()
	var (
		all    []provider.Session
		toScan []provider.Provider
	)

	s.cacheMu.Lock()
	if s.providerCache == nil {
		s.providerCache = make(map[string]cachedProviderSessions)
	}
	ttl := s.cacheTTL
	if ttl <= 0 {
		ttl = 10 * time.Second
	}
	for _, p := range targets {
		if !forceRefresh {
			if entry, ok := s.providerCache[p.Name()]; ok && now.Sub(entry.scannedAt) < ttl {
				all = append(all, entry.sessions...)
				continue
			}
		}
		toScan = append(toScan, p)
	}
	s.cacheMu.Unlock()

	if len(toScan) > 0 {
		var (
			wg      sync.WaitGroup
			resMu   sync.Mutex
			scanned = make(map[string][]provider.Session, len(toScan))
		)
		for _, p := range toScan {
			wg.Add(1)
			go func(prov provider.Provider) {
				defer wg.Done()
				sessions, err := prov.ScanSessions(context.Background())
				if err != nil {
					return
				}
				resMu.Lock()
				scanned[prov.Name()] = sessions
				resMu.Unlock()
			}(p)
		}
		wg.Wait()

		scannedAt := time.Now()
		s.cacheMu.Lock()
		for name, sessions := range scanned {
			cp := append([]provider.Session(nil), sessions...)
			s.providerCache[name] = cachedProviderSessions{
				sessions:  cp,
				scannedAt: scannedAt,
			}
			all = append(all, cp...)
		}
		s.cacheMu.Unlock()
	}

	sort.Slice(all, func(i, j int) bool {
		return all[i].Modified.After(all[j].Modified)
	})
	return all
}

// inventorySessions returns sessions for inventory discovery without blocking
// on slow or unreachable remote SSH providers. It prefers the on-disk/in-memory
// cache and falls back to scanning local providers concurrently.
func (s *Server) inventorySessions() []provider.Session {
	s.cacheMu.Lock()
	dc := s.diskCache
	s.cacheMu.Unlock()
	if dc != nil {
		if cached := dc.LoadCachedOnly(); len(cached) > 0 {
			return cached
		}
	}
	var local []provider.Provider
	for _, p := range s.providers {
		if strings.HasPrefix(p.Name(), "remote-") {
			continue
		}
		local = append(local, p)
	}
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		all []provider.Session
	)
	for _, p := range local {
		wg.Add(1)
		go func(prov provider.Provider) {
			defer wg.Done()
			sessions, err := prov.ScanSessions(context.Background())
			if err != nil {
				return
			}
			mu.Lock()
			all = append(all, sessions...)
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	return all
}

type sessionSummary struct {
	ID              string `json:"id"`
	Provider        string `json:"provider"`
	ProjectName     string `json:"projectName"`
	ProjectPath     string `json:"projectPath,omitempty"`
	Summary         string `json:"summary,omitempty"`
	Model           string `json:"model,omitempty"`
	GitBranch       string `json:"gitBranch,omitempty"`
	MessageCount    int    `json:"messageCount"`
	Modified        string `json:"modified,omitempty"`
	IsActive        bool   `json:"isActive,omitempty"`
	ClientUserAgent string `json:"clientUserAgent,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
}

func sanitizeSession(sess provider.Session) sessionSummary {
	path := sess.ProjectPath
	if sanitize.SensitivePath(path) {
		path = "[redacted path]"
	}

	summary := sanitize.Text(sess.Summary)
	if summary == "" {
		summary = sanitize.Text(sess.FirstPrompt)
		if len(summary) > 100 {
			summary = summary[:100] + "..."
		}
	}

	return sessionSummary{
		ID:              sess.ID,
		Provider:        sess.Provider,
		ProjectName:     sess.ProjectName,
		ProjectPath:     path,
		Summary:         summary,
		Model:           sess.Model,
		GitBranch:       sess.GitBranch,
		MessageCount:    sess.MessageCount,
		Modified:        sess.Modified.Format("2006-01-02T15:04:05Z"),
		IsActive:        sess.IsActive,
		ClientUserAgent: sanitize.Text(sess.ClientUserAgent),
		ParentSessionID: sess.ParentSessionID,
	}
}

func (s *Server) listSessions(providerFilter, projectFilter string, days, limit int, includeSubagents bool) (any, int) {
	all := s.scanProviders(providerFilter, false)
	projectLower := strings.ToLower(strings.TrimSpace(projectFilter))
	var cutoff time.Time
	if days > 0 {
		cutoff = time.Now().AddDate(0, 0, -days)
	}

	filtered := make([]sessionSummary, 0)
	for _, sess := range all {
		if providerFilter != "" && sess.Provider != providerFilter {
			continue
		}
		if !includeSubagents && sess.ParentSessionID != "" {
			continue
		}
		if !cutoff.IsZero() && sess.Modified.Before(cutoff) {
			continue
		}
		if projectLower != "" {
			if !strings.Contains(strings.ToLower(sess.ProjectName), projectLower) &&
				!strings.Contains(strings.ToLower(sess.ProjectPath), projectLower) {
				continue
			}
		}
		filtered = append(filtered, sanitizeSession(sess))
		if len(filtered) >= limit {
			break
		}
	}
	return filtered, len(filtered)
}

// searchMemory runs an FTS5 query against the cross-tool transcript
// index. Returns a "memory unavailable" placeholder when the index
// failed to open at startup so MCP clients still get a useful response.
func (s *Server) searchMemory(query, providerCSV, project string, limit int) (any, int) {
	if s.mem == nil {
		return map[string]any{
			"available": false,
			"hint":      "Memory index is not initialized. Try running `vibecockpit memory reindex` or check ~/.config/vibecockpit/cache/memory.db.",
			"results":   []any{},
		}, 0
	}
	// First call after MCP startup is the worst-case latency since we
	// haven't indexed yet. Kick off an async pass on first use; subsequent
	// queries get the warm cache. Cheap because IndexAll uses single-flight.
	if s.memIndexer != nil {
		go s.memIndexer.IndexAll(context.Background(), s.providers)
	}

	opts := memory.SearchOpts{Limit: limit}
	if providerCSV != "" {
		opts.Providers = strings.Split(providerCSV, ",")
	}
	if project != "" {
		opts.ProjectLike = "%" + project + "%"
	}
	results, err := s.mem.Search(query, opts)
	if err != nil {
		return map[string]any{"available": true, "error": err.Error(), "results": []any{}}, 0
	}
	if results == nil {
		results = []memory.Result{}
	}
	resp := map[string]any{
		"available": true,
		"query":     query,
		"results":   results,
	}
	indexMeta := map[string]any{}
	if st, err := s.mem.Stats(); err == nil {
		indexMeta["sessions"] = st.Sessions
		indexMeta["messages"] = st.Messages
	}
	if s.memIndexer != nil {
		indexMeta["indexing"] = s.memIndexer.InFlight()
		if lr := s.memIndexer.LastRun(); !lr.StartedAt.IsZero() {
			indexMeta["lastRunAt"] = lr.StartedAt.UTC().Format(time.RFC3339)
		}
	}
	if len(indexMeta) > 0 {
		resp["index"] = indexMeta
	}
	return resp, len(results)
}

// getSessionContext fetches a ±window message window from a session.
func (s *Server) getSessionContext(sessionID string, center, window int) (any, int) {
	if s.mem == nil {
		return map[string]any{"available": false, "messages": []any{}}, 0
	}
	msgs, err := s.mem.Context(sessionID, center, window)
	if err != nil {
		return map[string]any{"available": true, "error": err.Error(), "messages": []any{}}, 0
	}
	return map[string]any{
		"available": true,
		"sessionId": sessionID,
		"center":    center,
		"window":    window,
		"messages":  msgs,
	}, len(msgs)
}

func (s *Server) searchSessions(query string) (any, int) {
	q := search.ParseQuery(query)
	providerFilter := ""
	if pf, ok := q.Filters["provider"]; ok {
		for _, p := range s.providers {
			if strings.EqualFold(p.Name(), pf) {
				providerFilter = p.Name()
				break
			}
		}
	}
	all := s.scanProviders(providerFilter, false)

	type scored struct {
		session sessionSummary
		score   int
	}
	var results []scored

	for _, sess := range all {
		if q.ActiveOnly && !sess.IsActive {
			continue
		}

		filterOk := true
		for key, val := range q.Filters {
			var field string
			switch key {
			case "model":
				field = sess.Model
			case "branch":
				field = sess.GitBranch
			case "project":
				field = sess.ProjectName
			case "provider":
				field = sess.Provider
			}
			if !strings.Contains(strings.ToLower(field), val) {
				filterOk = false
				break
			}
		}
		if !filterOk {
			continue
		}

		if len(q.FuzzyTerms) == 0 {
			results = append(results, scored{sanitizeSession(sess), 0})
			continue
		}

		summary := sess.Summary
		if summary == "" {
			summary = sess.FirstPrompt
		}

		ok, score := search.FuzzyMatchMulti(q.FuzzyTerms,
			sess.ProjectName, summary, sess.GitBranch, sess.Model)
		if ok {
			results = append(results, scored{sanitizeSession(sess), score})
		}
	}

	// Sort by score desc
	for i := 0; i < len(results); i++ {
		for j := i + 1; j < len(results); j++ {
			if results[j].score > results[i].score {
				results[i], results[j] = results[j], results[i]
			}
		}
	}

	limit := 20
	if len(results) > limit {
		results = results[:limit]
	}

	out := make([]sessionSummary, len(results))
	for i, r := range results {
		out[i] = r.session
	}
	return out, len(out)
}

func (s *Server) getSessionDetail(sessionID string) (any, int) {
	all := s.allSessions()
	for _, sess := range all {
		if sess.ID == sessionID {
			return sanitizeSession(sess), 1
		}
	}
	return map[string]string{"error": "session not found"}, 0
}

// JSON-RPC types

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func writeResult(w io.Writer, id any, result any) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}
	data, _ := json.Marshal(resp)
	fmt.Fprintf(w, "%s\n", data)
}

func writeError(w io.Writer, id any, code int, msg string) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	}
	data, _ := json.Marshal(resp)
	fmt.Fprintf(w, "%s\n", data)
}
