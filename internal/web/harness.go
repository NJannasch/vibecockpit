package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// Harness UI endpoints: make the whole automation layer visible and
// controllable from the browser — monitored repos, dispatcher state,
// roles, playbooks and webhooks.

// handleHarnessStatus returns the dispatcher's live state plus the
// configured roles and playbooks.
func (s *server) handleHarnessStatus(w http.ResponseWriter, _ *http.Request) {
	roles := make(map[string]config.RolePreset, len(s.cfg.Roles)+4)
	for name, preset := range config.DefaultRolePrompts {
		roles[name] = config.RolePreset{Prompt: preset} // built-in defaults
	}
	for name, preset := range s.cfg.Roles {
		roles[name] = preset // configured presets override built-ins
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"dispatcher": s.dispatcher.Status(),
		"roles":      roles,
		"templates":  s.cfg.Templates,
		"webhooks":   len(s.cfg.Webhooks),
	})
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
	boards, _ := s.discoverBoards()
	if b := board.FindBoard(boards, req.Board); b == nil {
		jsonError(w, fmt.Sprintf("board %q not found — create it first", req.Board), 400)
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
