package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// slugRe constrains names that end up as config keys or URL path
// segments (webhooks, playbooks).
var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Harness UI endpoints: make the whole automation layer visible and
// controllable from the browser — monitored repos, dispatcher state,
// roles, playbooks and webhooks.

// handleHarnessStatus returns the dispatcher's live state plus the
// configured roles and playbooks. customRoles marks presets that
// override a built-in default (deleting one restores the default).
func (s *server) handleHarnessStatus(w http.ResponseWriter, _ *http.Request) {
	roles := make(map[string]config.RolePreset, len(s.cfg.Roles)+4)
	for name, preset := range config.DefaultRolePrompts {
		roles[name] = config.RolePreset{Prompt: preset} // built-in defaults
	}
	for name, preset := range s.cfg.Roles {
		roles[name] = preset // configured presets override built-ins
	}
	custom := make([]string, 0, len(s.cfg.Roles))
	for name := range s.cfg.Roles {
		custom = append(custom, name)
	}
	sort.Strings(custom)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"dispatcher":  s.dispatcher.Status(),
		"roles":       roles,
		"customRoles": custom,
		"templates":   s.cfg.Templates,
		"webhooks":    len(s.cfg.Webhooks),
		"mcpServers":  s.cfg.MCPServers,
	})
}

// handleUpdateDispatcher changes the dispatch limits (max_concurrent,
// cost_cap) from the UI and persists them to config.yaml. The dispatch
// loop reads them live, so changes take effect on the next tick.
func (s *server) handleUpdateDispatcher(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MaxConcurrent int     `json:"maxConcurrent"`
		CostCap       float64 `json:"costCap"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if req.MaxConcurrent < 0 || req.MaxConcurrent > 16 {
		jsonError(w, "maxConcurrent must be between 0 and 16", 400)
		return
	}
	if req.CostCap < 0 {
		jsonError(w, "costCap must be ≥ 0", 400)
		return
	}
	s.cfg.Harness.MaxConcurrent = req.MaxConcurrent
	s.cfg.Harness.CostCap = req.CostCap
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.dispatcher.Status())
}

// handleAddWebhook declares a new inbound webhook endpoint from the UI
// and persists it to config.yaml.
func (s *server) handleAddWebhook(w http.ResponseWriter, r *http.Request) {
	var req config.WebhookConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if !slugRe.MatchString(req.Name) {
		jsonError(w, "name must be lowercase letters, digits and dashes", 400)
		return
	}
	if req.Source == "" {
		req.Source = "github"
	}
	if req.Source != "github" {
		jsonError(w, "only source=github is supported right now", 400)
		return
	}
	if req.Board == "" {
		jsonError(w, "board required", 400)
		return
	}
	boards, _ := s.discoverBoards()
	if b := board.FindBoard(boards, req.Board); b == nil {
		jsonError(w, fmt.Sprintf("board %q not found — create it first", req.Board), 400)
		return
	}
	for _, wc := range s.cfg.Webhooks {
		if wc.Name == req.Name {
			jsonError(w, "webhook name already in use", 409)
			return
		}
	}
	s.cfg.Webhooks = append(s.cfg.Webhooks, req)
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(req)
}

// handleDeleteWebhook removes an inbound webhook endpoint.
func (s *server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	found := false
	kept := s.cfg.Webhooks[:0]
	for _, wc := range s.cfg.Webhooks {
		if wc.Name == name {
			found = true
			continue
		}
		kept = append(kept, wc)
	}
	if !found {
		jsonError(w, "webhook not found", 404)
		return
	}
	s.cfg.Webhooks = kept
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "removed", "name": name})
}

// handleSaveTemplate creates or updates a playbook from the UI.
func (s *server) handleSaveTemplate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !slugRe.MatchString(name) {
		jsonError(w, "name must be lowercase letters, digits and dashes", 400)
		return
	}
	var req config.TaskTemplate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if s.cfg.Templates == nil {
		s.cfg.Templates = map[string]config.TaskTemplate{}
	}
	s.cfg.Templates[name] = req
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{name: req})
}

// handleDeleteTemplate removes a playbook.
func (s *server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.cfg.Templates[name]; !ok {
		jsonError(w, "template not found", 404)
		return
	}
	delete(s.cfg.Templates, name)
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "removed", "name": name})
}

// handleGitHubSyncStatus lists every monitored repo with its last sync
// outcome (GET), or triggers an immediate sync of all repos (POST).
func (s *server) handleGitHubSyncStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		go s.ghSync.SyncAll()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "syncing"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.ghSync.Status())
}

// validateRepoTarget checks that the board exists and the playbook is
// configured. Returns "" when valid, else the error message.
func (s *server) validateRepoTarget(boardName, playbook string) string {
	boards, _ := s.discoverBoards()
	if b := board.FindBoard(boards, boardName); b == nil {
		return fmt.Sprintf("board %q not found — create it first", boardName)
	}
	if playbook != "" {
		if _, ok := s.cfg.Templates[playbook]; !ok {
			return fmt.Sprintf("playbook %q not found — create it first", playbook)
		}
	}
	return ""
}

// handleAddGitHubRepo starts monitoring a repo (writes config.yaml).
func (s *server) handleAddGitHubRepo(w http.ResponseWriter, r *http.Request) {
	var req config.GitHubSyncConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	parts := strings.Split(req.Repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		jsonError(w, "repo must be in owner/name form", 400)
		return
	}
	if req.Board == "" {
		jsonError(w, "board required", 400)
		return
	}
	if msg := s.validateRepoTarget(req.Board, req.Playbook); msg != "" {
		jsonError(w, msg, 400)
		return
	}
	for _, rc := range s.cfg.GitHubSync {
		if rc.Repo == req.Repo {
			jsonError(w, "repo already monitored", 409)
			return
		}
	}
	s.cfg.GitHubSync = append(s.cfg.GitHubSync, req)
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	// Sync the new repo right away so the board isn't empty.
	go s.ghSync.SyncAll()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(req)
}

// handleUpdateGitHubRepo changes a monitored repo's settings in place
// (writes config.yaml). The repo name comes from the path; the board
// and playbook are validated like in the add flow.
func (s *server) handleUpdateGitHubRepo(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimPrefix(r.URL.Path, "/api/github-sync/repos/")
	var req config.GitHubSyncConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if req.Board == "" {
		jsonError(w, "board required", 400)
		return
	}
	if msg := s.validateRepoTarget(req.Board, req.Playbook); msg != "" {
		jsonError(w, msg, 400)
		return
	}
	for i, rc := range s.cfg.GitHubSync {
		if rc.Repo == repo {
			req.Repo = repo // path is authoritative
			s.cfg.GitHubSync[i] = req
			if err := s.cfg.Save(); err != nil {
				jsonError(w, "save config: "+err.Error(), 500)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(req)
			return
		}
	}
	jsonError(w, "repo not monitored", 404)
}

// handleDeleteGitHubRepo stops monitoring a repo (writes config.yaml).
// The board and its tasks are left untouched.
func (s *server) handleDeleteGitHubRepo(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimPrefix(r.URL.Path, "/api/github-sync/repos/")
	if repo == "" {
		jsonError(w, "repo required", 400)
		return
	}
	found := false
	kept := s.cfg.GitHubSync[:0]
	for _, rc := range s.cfg.GitHubSync {
		if rc.Repo == repo {
			found = true
			continue
		}
		kept = append(kept, rc)
	}
	if !found {
		jsonError(w, "repo not monitored", 404)
		return
	}
	s.cfg.GitHubSync = kept
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "removed", "repo": repo})
}

// envNameRe validates variable names in a board's env passthrough list.
var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// handleBoardSettings updates a board's automation settings (setup
// script, env passthrough, task defaults, auto-review and status-comment
// flags, transition rules) and persists the board.
func (s *server) handleBoardSettings(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Setup          string             `json:"setup"`
		Env            []string           `json:"env"`
		Rules          []board.Rule       `json:"rules"`
		Defaults       board.TaskDefaults `json:"defaults"`
		AutoReview     bool               `json:"autoReview"`
		StatusComments bool               `json:"statusComments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	for _, v := range req.Env {
		if !envNameRe.MatchString(v) {
			jsonError(w, fmt.Sprintf("invalid env var name %q", v), 400)
			return
		}
	}
	for _, rule := range req.Rules {
		if strings.TrimSpace(rule.On) == "" {
			jsonError(w, "every rule needs an event (on)", 400)
			return
		}
		a := rule.Then
		if a.Move == "" && a.SetRole == "" && a.Comment == "" && a.CreateTask == "" && a.WebhookOut == "" {
			jsonError(w, fmt.Sprintf("rule %q needs at least one action", rule.On), 400)
			return
		}
	}
	boards, _ := s.discoverBoards()
	b := board.FindBoard(boards, name)
	if b == nil {
		jsonError(w, "board not found", 404)
		return
	}
	b.Setup = req.Setup
	b.Env = req.Env
	b.Rules = req.Rules
	b.Defaults = req.Defaults
	b.AutoReview = req.AutoReview
	b.StatusComments = req.StatusComments
	if err := b.Save(); err != nil {
		jsonError(w, "save board: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"setup": b.Setup, "env": b.Env, "rules": b.Rules,
		"defaults": b.Defaults, "autoReview": b.AutoReview,
		"statusComments": b.StatusComments,
	})
}

// handleSaveRole creates a role preset or overrides a built-in default
// and persists it to config.yaml.
func (s *server) handleSaveRole(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !slugRe.MatchString(name) {
		jsonError(w, "name must be lowercase letters, digits and dashes", 400)
		return
	}
	var req config.RolePreset
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if req.MaxIterations < 0 {
		jsonError(w, "maxIterations must be ≥ 0", 400)
		return
	}
	if s.cfg.Roles == nil {
		s.cfg.Roles = map[string]config.RolePreset{}
	}
	s.cfg.Roles[name] = req
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{name: req})
}

// handleDeleteRole removes a role preset. When it overrode a built-in
// default, the default becomes active again.
func (s *server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.cfg.Roles[name]; !ok {
		jsonError(w, "role not configured", 404)
		return
	}
	delete(s.cfg.Roles, name)
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "removed", "name": name})
}

// handleSaveMCPServer declares a named MCP server that roles, tasks,
// playbooks and jobs can inject. Exactly one of command or URL must
// be set.
func (s *server) handleSaveMCPServer(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !slugRe.MatchString(name) {
		jsonError(w, "name must be lowercase letters, digits and dashes", 400)
		return
	}
	var req config.MCPServerDef
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", 400)
		return
	}
	if (req.Command == "") == (req.URL == "") {
		jsonError(w, "set exactly one of command or url", 400)
		return
	}
	if s.cfg.MCPServers == nil {
		s.cfg.MCPServers = map[string]config.MCPServerDef{}
	}
	s.cfg.MCPServers[name] = req
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{name: req})
}

// handleDeleteMCPServer removes a named MCP server.
func (s *server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.cfg.MCPServers[name]; !ok {
		jsonError(w, "MCP server not found", 404)
		return
	}
	delete(s.cfg.MCPServers, name)
	if err := s.cfg.Save(); err != nil {
		jsonError(w, "save config: "+err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "removed", "name": name})
}
