package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/inventory"
	"vibecockpit/internal/memory"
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
