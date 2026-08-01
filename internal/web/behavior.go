package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"vibecockpit/internal/behavior"
)

func writeBehaviorUnavailable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"available": false,
		"message":   "Behavior indexing is unavailable",
	})
}

func (s *server) handleBehaviorStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	_ = json.NewEncoder(w).Encode(s.behavior.Status())
}

func (s *server) handleBehaviorReindex(w http.ResponseWriter, _ *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	go s.behavior.Reindex(s.ctx)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"started": true})
}

func (s *server) handleBehaviorSummary(w http.ResponseWriter, _ *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	result, err := s.behavior.Summary()
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func behaviorLimit(r *http.Request, fallback int) int {
	limit := fallback
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	return limit
}

func (s *server) handleBehaviorTraces(w http.ResponseWriter, r *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	result, err := s.behavior.Traces(behaviorLimit(r, 50))
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if result == nil {
		result = []behavior.SessionSummary{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "traces": result})
}

func (s *server) handleBehaviorTrace(w http.ResponseWriter, r *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	result, err := s.behavior.Trace(r.PathValue("provider"), r.PathValue("sessionID"))
	if err != nil {
		if err == os.ErrNotExist {
			jsonError(w, "trace not found", http.StatusNotFound)
		} else {
			jsonError(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *server) handleBehaviorFindings(w http.ResponseWriter, r *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	result, err := s.behavior.Findings(behaviorLimit(r, 100))
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if result == nil {
		result = []behavior.Finding{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "findings": result})
}

func findingMatchesFacet(finding behavior.Finding, kind, value string) bool {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return false
	}
	evidence := finding.Evidence
	if kind == "path" {
		path, _ := evidence["path"].(string)
		return strings.EqualFold(strings.TrimSpace(path), value)
	}
	if kind == "domain" {
		if source, ok := evidence["source"].(string); ok && strings.EqualFold(strings.TrimSpace(source), value) {
			return true
		}
		if domains, ok := evidence["sourceDomains"].([]any); ok {
			for _, domain := range domains {
				if strings.EqualFold(strings.TrimSpace(fmt.Sprint(domain)), value) {
					return true
				}
			}
		}
	}
	return false
}

func (s *server) handleBehaviorFacet(w http.ResponseWriter, r *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	value := strings.TrimSpace(r.URL.Query().Get("value"))
	if (kind != "path" && kind != "domain") || value == "" {
		jsonError(w, "kind (path or domain) and value are required", http.StatusBadRequest)
		return
	}
	activity, err := s.behavior.Activity(behavior.ActivityOptions{Query: value, Provider: r.URL.Query().Get("provider"), Bucket: 24 * time.Hour})
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	findings, err := s.behavior.Findings(500)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	related := make([]behavior.Finding, 0)
	for _, finding := range findings {
		if findingMatchesFacet(finding, kind, value) {
			related = append(related, finding)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "kind": kind, "value": value, "sessions": activity.Sessions, "findings": related})
}

func (s *server) handleBehaviorTransitions(w http.ResponseWriter, r *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	result, err := s.behavior.Transitions(behaviorLimit(r, 500))
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if result == nil {
		result = []behavior.Transition{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "transitions": result})
}

func (s *server) handleBehaviorActivity(w http.ResponseWriter, r *http.Request) {
	if s.behavior == nil {
		writeBehaviorUnavailable(w)
		return
	}
	query := r.URL.Query()
	bucket := 24 * time.Hour
	switch query.Get("bucket") {
	case "hour":
		bucket = time.Hour
	case "week":
		bucket = 7 * 24 * time.Hour
	}
	options := behavior.ActivityOptions{
		Bucket: bucket, Query: query.Get("q"), Provider: query.Get("provider"), Category: query.Get("category"),
	}
	options.Since, _ = time.Parse(time.RFC3339, query.Get("since"))
	options.Until, _ = time.Parse(time.RFC3339, query.Get("until"))
	result, err := s.behavior.Activity(options)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
