package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/behavior"
	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/memory"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/runner"
)

type collaborationContextCandidate struct {
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	EntityID     string `json:"entityId,omitempty"`
	Label        string `json:"label"`
	Route        string `json:"route,omitempty"`
	Snapshot     string `json:"snapshot,omitempty"`
	Source       string `json:"source"`
	Sensitive    bool   `json:"sensitive,omitempty"`
	Availability string `json:"availability,omitempty"`
}

// handleCollaborationContextSearch is intentionally a read-only aggregator.
// Domain services remain the owners of their data; Chat receives only bounded,
// redacted display metadata and a backlink, never credentials or raw config.
func (s *server) handleCollaborationContextSearch(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := queryLimit(r, 24)
	if limit > 60 {
		limit = 60
	}
	items := make([]collaborationContextCandidate, 0, limit*2)
	seen := make(map[string]struct{})
	add := func(item collaborationContextCandidate) {
		item.Kind = strings.TrimSpace(item.Kind)
		item.ID = strings.TrimSpace(item.ID)
		item.Label = strings.TrimSpace(item.Label)
		if item.Kind == "" || item.ID == "" || item.Label == "" {
			return
		}
		if item.EntityID == "" {
			item.EntityID = item.ID
		}
		if len(item.Label) > 180 {
			item.Label = item.Label[:180] + "..."
		}
		if len(item.Snapshot) > 1200 {
			item.Snapshot = item.Snapshot[:1200] + "..."
		}
		if !contextCandidateMatches(query, item) {
			return
		}
		key := item.Kind + ":" + item.ID
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		items = append(items, item)
	}

	if s.sessionCache != nil {
		for _, session := range s.sessionCache.getSessions(false) {
			add(collaborationContextCandidate{
				Kind: "session", ID: session.ID,
				Label: strings.TrimSpace(session.ProjectName + " · " + session.Provider),
				Route: "/sessions?session=" + session.ID, Source: "sessions",
				Snapshot: firstNonEmpty(session.Summary, session.FirstPrompt, session.ProjectPath),
			})
		}
	}
	if s.memIndex != nil && query != "" {
		if results, err := s.memIndex.Search(query, memory.SearchOpts{Limit: limit}); err == nil {
			for _, hit := range results {
				add(collaborationContextCandidate{
					Kind: "memory", ID: hit.SessionID + ":" + itoa(hit.MessageIdx),
					Label: firstNonEmpty(hit.ProjectName, hit.Provider, "Memory excerpt"),
					Route: "/memory?session=" + hit.SessionID + "&message=" + itoa(hit.MessageIdx), Source: "memory",
					Snapshot: stripMarkup(hit.Snippet),
				})
			}
		}
	}
	if inv := s.contextInventory(); inv != nil {
		for _, tool := range inv.Tools {
			add(collaborationContextCandidate{Kind: "tool", ID: tool.ID, Label: tool.Name, Route: "/inventory", Source: "inventory", Snapshot: firstNonEmpty(tool.Version, "available capability"), Availability: boolLabel(tool.Installed)})
		}
		for _, model := range inv.Models {
			add(collaborationContextCandidate{Kind: "model", ID: model.Provider + ":" + model.Model, Label: model.Model, Route: "/inventory", Source: "inventory", Snapshot: model.Provider + " · " + itoa(model.SessionCount) + " sessions", Availability: "observed"})
		}
		for _, server := range inv.MCPServers {
			add(collaborationContextCandidate{Kind: "mcp", ID: server.Name, Label: server.Name, Route: "/settings", Source: "inventory", Snapshot: firstNonEmpty(server.URL, server.Command, server.Source), Availability: "configured"})
		}
		for _, file := range inv.SensitiveFiles {
			add(collaborationContextCandidate{Kind: "sensitive_resource", ID: file.Path, Label: file.Name, Route: "/inventory", Source: "inventory", Snapshot: "Sensitive file detected · " + file.Risk, Sensitive: true, Availability: "approval required"})
		}
	}
	if profiles, err := s.collab.ListAgentProfiles(); err == nil {
		for _, profile := range profiles {
			add(collaborationContextCandidate{Kind: "agent", ID: profile.ID, Label: profile.ID, Route: "/chat", Source: "agents", Snapshot: firstNonEmpty(profile.Role, profile.Provider), Availability: boolLabel(profile.Available)})
		}
	}
	if s.behavior != nil {
		if findings, err := s.behavior.Findings(limit); err == nil {
			for _, finding := range findings {
				add(collaborationContextCandidate{Kind: "finding", ID: finding.ID, Label: finding.Title, Route: "/behavior?finding=" + finding.ID, Source: "behavior", Snapshot: finding.Severity + " · " + finding.Detail, Sensitive: strings.Contains(strings.ToLower(finding.Type), "sensitive")})
			}
		}
	}
	if boards, err := s.discoverBoards(); err == nil {
		for _, b := range boards {
			for _, task := range b.Tasks {
				add(collaborationContextCandidate{Kind: "board_task", ID: b.Name + ":" + task.ID, Label: task.Title, Route: "/boards?board=" + b.Name + "&task=" + task.ID, Source: "board", Snapshot: firstNonEmpty(task.Status, task.Description), Availability: firstNonEmpty(task.Tool, b.Defaults.Tool)})
			}
		}
	}
	for _, run := range runner.GetActiveRuns() {
		add(collaborationContextCandidate{
			Kind: "agent_run", ID: run.TaskID,
			Label: firstNonEmpty(run.TaskTitle, run.TaskID),
			Route: "/agents/" + url.PathEscape(run.TaskID), Source: "agents",
			Snapshot:     strings.TrimSpace(strings.Join([]string{run.Status, run.Tool, run.Model, run.Project, run.WorkDir}, " · ")),
			Availability: run.Status,
		})
	}
	if s.scheduler != nil {
		for _, job := range s.scheduler.GetJobs() {
			add(collaborationContextCandidate{
				Kind: "scheduled_job", ID: job.ID,
				Label: firstNonEmpty(job.Name, job.ID),
				Route: "/scheduler?job=" + url.QueryEscape(job.ID), Source: "scheduler",
				Snapshot:     strings.TrimSpace(strings.Join([]string{boolLabel(job.Enabled), job.Cron, job.Tool, job.Model, job.Project}, " · ")),
				Availability: boolLabel(job.Enabled),
			})
		}
	}
	if s.terminals != nil {
		for _, terminal := range s.terminals.List() {
			add(collaborationContextCandidate{
				Kind: "terminal", ID: terminal.ID,
				Label: firstNonEmpty(terminal.Name, terminal.ProjectName, terminal.SessionID, terminal.ID),
				Route: "/terminal?session=" + url.QueryEscape(terminal.SessionID), Source: "terminals",
				Snapshot:     strings.TrimSpace(strings.Join([]string{terminal.Provider, terminal.ProjectName, terminal.Host, terminal.State}, " · ")),
				Availability: terminal.State,
			})
		}
	}
	if query != "" {
		if messages, err := s.collab.Search(localActorID, query, limit); err == nil {
			for _, message := range messages {
				add(collaborationContextCandidate{Kind: "conversation", ID: message.ID, Label: "Conversation message", Route: "/chat?conversation=" + message.ConversationID, Source: "collaboration", Snapshot: message.Content})
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		iPrefix := strings.HasPrefix(strings.ToLower(items[i].Label), strings.ToLower(query))
		jPrefix := strings.HasPrefix(strings.ToLower(items[j].Label), strings.ToLower(query))
		if iPrefix != jPrefix {
			return iPrefix
		}
		return items[i].Label < items[j].Label
	})
	if len(items) > limit {
		items = items[:limit]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"results": items, "query": query})
}

// resolveCollaborationContext canonicalizes references against the server's
// current read models. Unknown or stale pointers remain inspectable to the
// human, but are not forwarded to an agent executor.
func (s *server) resolveCollaborationContext(refs []collaboration.ContextRef) []collaboration.ContextRef {
	if len(refs) == 0 {
		return refs
	}
	sessions := make(map[string]provider.Session)
	if s.sessionCache != nil {
		for _, session := range s.sessionCache.getSessions(false) {
			sessions[session.ID] = session
		}
	}
	inv := s.contextInventory()
	profiles, _ := s.collab.ListAgentProfiles()
	agents := make(map[string]collaboration.AgentProfile, len(profiles))
	for _, profile := range profiles {
		agents[profile.ID] = profile
	}
	findings := make(map[string]behavior.Finding)
	if s.behavior != nil {
		if values, err := s.behavior.Findings(500); err == nil {
			for _, finding := range values {
				findings[finding.ID] = finding
			}
		}
	}
	boards, _ := s.discoverBoards()
	resolved := make([]collaboration.ContextRef, 0, len(refs))
	for _, input := range refs {
		ref := input
		ref.Resolved = true
		ref.Authorized = false
		ref.Reason = "reference is no longer available or authorized"
		kind := strings.ToLower(strings.TrimSpace(ref.Kind))
		id := strings.TrimSpace(ref.EntityID)
		switch kind {
		case "session":
			if session, ok := sessions[id]; ok {
				ref.Authorized = true
				ref.Source = "sessions"
				ref.Label = firstNonEmpty(session.Summary, session.FirstPrompt, session.ProjectName, session.ID)
				ref.Route = "/sessions?session=" + url.QueryEscape(session.ID)
				ref.Snapshot = firstNonEmpty(session.Provider+" · "+session.Model, session.ProjectPath)
				ref.Availability = "available"
			}
		case "memory":
			sessionID := id
			if idx := strings.LastIndex(sessionID, ":"); idx > 0 {
				sessionID = sessionID[:idx]
			}
			if session, ok := sessions[sessionID]; ok {
				ref.Authorized = true
				ref.Source = "memory"
				ref.Label = firstNonEmpty(session.ProjectName, session.Provider, "Memory excerpt")
				ref.Route = "/memory?session=" + url.QueryEscape(session.ID)
				ref.Availability = "available"
			}
		case "tool":
			if inv != nil {
				for _, tool := range inv.Tools {
					if tool.ID != id {
						continue
					}
					ref.Authorized = true
					ref.Source = "inventory"
					ref.Label = tool.Name
					ref.Route = "/inventory"
					ref.Snapshot = firstNonEmpty(tool.Version, "available capability")
					ref.Availability = boolLabel(tool.Installed)
					break
				}
			}
		case "model":
			if inv != nil {
				for _, model := range inv.Models {
					if model.Provider+":"+model.Model != id {
						continue
					}
					ref.Authorized = true
					ref.Source = "inventory"
					ref.Label = model.Model
					ref.Route = "/inventory"
					ref.Snapshot = model.Provider + " · " + itoa(model.SessionCount) + " sessions"
					ref.Availability = "observed"
					break
				}
			}
		case "mcp":
			if inv != nil {
				for _, server := range inv.MCPServers {
					if server.Name != id {
						continue
					}
					ref.Authorized = true
					ref.Source = "inventory"
					ref.Label = server.Name
					ref.Route = "/settings"
					ref.Snapshot = firstNonEmpty(server.URL, server.Command, server.Source)
					ref.Availability = "configured"
					break
				}
			}
		case "sensitive_resource":
			if inv != nil {
				for _, file := range inv.SensitiveFiles {
					if file.Path != id {
						continue
					}
					ref.Authorized = true
					ref.Source = "inventory"
					ref.Sensitive = true
					ref.Label = file.Name
					ref.Route = "/inventory"
					ref.Snapshot = "Sensitive file detected · " + file.Risk
					ref.Availability = "approval required"
					break
				}
			}
		case "agent":
			if profile, ok := agents[id]; ok {
				ref.Authorized = true
				ref.Source = "agents"
				ref.Label = profile.ID
				ref.Route = "/chat"
				ref.Snapshot = firstNonEmpty(profile.Role, profile.Provider)
				ref.Availability = boolLabel(profile.Available)
			}
		case "finding":
			if finding, ok := findings[id]; ok {
				ref.Authorized = true
				ref.Source = "behavior"
				ref.Label = finding.Title
				ref.Route = "/behavior?finding=" + url.QueryEscape(finding.ID)
				ref.Snapshot = finding.Severity + " · " + finding.Detail
				ref.Sensitive = strings.Contains(strings.ToLower(finding.Type), "sensitive")
				ref.Availability = "available"
			}
		case "board_task":
			parts := strings.SplitN(id, ":", 2)
			if len(parts) == 2 {
				for _, current := range boards {
					if current.Name != parts[0] {
						continue
					}
					for _, task := range current.Tasks {
						if task.ID != parts[1] {
							continue
						}
						ref.Authorized = true
						ref.Source = "board"
						ref.Label = task.Title
						ref.Route = "/planner/" + url.PathEscape(current.Name) + "?task=" + url.QueryEscape(task.ID)
						ref.Snapshot = firstNonEmpty(task.Status, task.Description)
						ref.Availability = firstNonEmpty(task.Tool, current.Defaults.Tool, "available")
					}
				}
			}
		case "conversation":
			if message, err := s.collab.GetMessage(id, localActorID); err == nil {
				ref.Authorized = true
				ref.Source = "collaboration"
				ref.Label = "Conversation message"
				ref.Route = "/chat?conversation=" + url.QueryEscape(message.ConversationID)
				ref.Snapshot = message.Content
				ref.Availability = "available"
			}
		case "terminal":
			if s.terminals != nil {
				if terminal, ok := s.terminals.Get(id); ok {
					ref.Authorized = true
					ref.Source = "terminals"
					ref.Label = firstNonEmpty(terminal.Name, terminal.ProjectName, terminal.SessionID, terminal.ID)
					ref.Route = "/terminal?session=" + url.QueryEscape(terminal.SessionID)
					ref.Snapshot = strings.TrimSpace(strings.Join([]string{terminal.Provider, terminal.ProjectName, terminal.Host, terminal.State}, " · "))
					ref.Availability = terminal.State
				}
			}
		case "inventory":
			if inv != nil && (id == "current" || id == "overview") {
				ref.Authorized = true
				ref.Source = "inventory"
				ref.Label = firstNonEmpty(ref.Label, "Tool inventory")
				ref.Route = "/inventory"
				ref.Snapshot = fmt.Sprintf("%d tools, %d models, %d MCP servers, %d sensitive files detected.", len(inv.Tools), len(inv.Models), len(inv.MCPServers), len(inv.SensitiveFiles))
				ref.Availability = "available"
			}
		case "behavior":
			if s.behavior != nil && id == "summary" {
				ref.Authorized = true
				ref.Source = "behavior"
				ref.Label = "Behavior analysis"
				ref.Route = "/behavior"
				ref.Availability = "available"
			}
		case "costs", "harness":
			ref.Authorized = true
			ref.Source = kind
			ref.Route = "/" + kind
			ref.Availability = "available"
		case "agent_run":
			if run := runner.GetRun(id); run != nil {
				ref.Authorized = true
				ref.Source = "agents"
				ref.Route = "/agents/" + url.PathEscape(id)
				details := []string{run.Status, run.Tool, run.Model, run.Project, run.WorkDir}
				if run.Cost > 0 {
					details = append(details, "$"+fmt.Sprintf("%.2f", run.Cost))
				}
				if run.Duration > 0 {
					details = append(details, fmt.Sprintf("%.1fs", run.Duration))
				}
				ref.Snapshot = strings.TrimSpace(strings.Join(details, " · "))
				ref.Availability = run.Status
			}
		case "scheduled_job":
			if s.scheduler != nil {
				for _, job := range s.scheduler.GetJobs() {
					if job.ID != id {
						continue
					}
					ref.Authorized = true
					ref.Source = "scheduler"
					ref.Label = job.Name
					ref.Route = "/scheduler?job=" + url.QueryEscape(job.ID)
					ref.Snapshot = strings.TrimSpace(strings.Join([]string{boolLabel(job.Enabled), job.Cron, job.Tool, job.Project}, " · "))
					ref.Availability = boolLabel(job.Enabled)
					break
				}
			}
		}
		if !ref.Authorized {
			ref.Snapshot = ""
			ref.Route = ""
		}
		resolved = append(resolved, ref)
	}
	return resolved
}

func (s *server) handleCollaborationBacklinks(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	entityID := strings.TrimSpace(r.URL.Query().Get("id"))
	backlinks, err := s.collab.ListContextBacklinks(kind, entityID, localActorID, queryLimit(r, 50))
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "no rows") {
			status = http.StatusNotFound
		}
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"backlinks": backlinks, "kind": kind, "id": entityID})
}

func (s *server) contextInventory() *inventory.Inventory {
	if s.inventoryCache != nil && (s.inventoryCachedAt.IsZero() || time.Since(s.inventoryCachedAt) < s.inventoryTTL) {
		return s.inventoryCache
	}
	if s.sessionCache == nil {
		return nil
	}
	inv := inventory.Scan(s.sessionCache.getSessions(false), s.cfg.NewProjectDir)
	s.inventoryCache = inv
	s.inventoryCachedAt = time.Now()
	return inv
}

func contextCandidateMatches(query string, item collaborationContextCandidate) bool {
	query = strings.TrimSpace(strings.ToLower(query))
	if query == "" {
		return true
	}
	haystack := strings.ToLower(strings.Join([]string{item.Kind, item.ID, item.Label, item.Snapshot, item.Source}, " "))
	for _, token := range strings.Fields(query) {
		if !strings.Contains(haystack, strings.Trim(token, "\"'")) {
			return false
		}
	}
	return true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func boolLabel(value bool) string {
	if value {
		return "available"
	}
	return "unavailable"
}

func itoa(value int) string {
	return fmt.Sprintf("%d", value)
}

func stripMarkup(value string) string {
	value = strings.ReplaceAll(value, "<mark>", "")
	return strings.ReplaceAll(value, "</mark>", "")
}
