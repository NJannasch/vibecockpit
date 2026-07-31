package web

import (
	"encoding/json"
	"net/http"
	"strconv"

	"vibecockpit/internal/terminal"
)

func (s *server) handleTerminalList(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	items := []terminal.Info{}
	if s.terminals != nil {
		items = s.terminals.List()
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"terminals": items})
}

func (s *server) handleTerminalCreate(w http.ResponseWriter, r *http.Request) {
	if s.terminals == nil {
		jsonError(w, "terminal workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		SessionID string `json:"sessionId"`
		Provider  string `json:"provider"`
		Model     string `json:"model,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" || req.Provider == "" {
		jsonError(w, "provider and sessionId are required", http.StatusBadRequest)
		return
	}
	prov := s.findProvider(req.Provider)
	if prov == nil {
		jsonError(w, "unknown provider: "+req.Provider, http.StatusBadRequest)
		return
	}
	sess, err := s.findSession(prov, req.SessionID)
	if err != nil {
		jsonError(w, "session not found", http.StatusNotFound)
		return
	}
	if req.Model != "" {
		sess.Model = req.Model
	}
	info, err := s.terminals.Open(prov, *sess, s.cfg)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(info)
}

func (s *server) handleTerminalInfo(w http.ResponseWriter, r *http.Request) {
	if s.terminals == nil {
		jsonError(w, "terminal workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	info, ok := s.terminals.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(info)
}

func (s *server) handleTerminalClose(w http.ResponseWriter, r *http.Request) {
	if s.terminals == nil {
		jsonError(w, "terminal workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	terminate := true
	if raw := r.URL.Query().Get("terminate"); raw != "" {
		terminate, _ = strconv.ParseBool(raw)
	}
	if !s.terminals.Close(r.PathValue("id"), terminate) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *server) handleTerminalWebSocket(w http.ResponseWriter, r *http.Request) {
	if s.terminals == nil {
		http.Error(w, "terminal workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	s.terminals.ServeWebSocket(w, r, r.PathValue("id"))
}
