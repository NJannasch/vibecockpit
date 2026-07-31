package behavior

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"vibecockpit/internal/provider"
	"vibecockpit/internal/sanitize"
)

const schemaVersion = 1

type Service struct {
	db        *sql.DB
	path      string
	providers []provider.Provider
	mu        sync.Mutex
	runMu     sync.Mutex
	running   bool
	lastRun   Run
}

type Run struct {
	StartedAt time.Time `json:"startedAt"`
	Duration  string    `json:"duration"`
	Sessions  int       `json:"sessions"`
	Events    int       `json:"events"`
	Findings  int       `json:"findings"`
	Skipped   int       `json:"skipped"`
	Errors    int       `json:"errors"`
	LastError string    `json:"lastError,omitempty"`
}

type Status struct {
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Running   bool   `json:"running"`
	LastRun   Run    `json:"lastRun"`
}

type SessionSummary struct {
	Provider    string    `json:"provider"`
	SessionID   string    `json:"sessionId"`
	ProjectName string    `json:"projectName,omitempty"`
	Model       string    `json:"model,omitempty"`
	Modified    time.Time `json:"modified,omitempty"`
	EventCount  int       `json:"eventCount"`
	ToolCalls   int       `json:"toolCalls"`
	Errors      int       `json:"errors"`
	Coverage    string    `json:"coverage"`
	Severity    string    `json:"severity,omitempty"`
}

type Trace struct {
	SessionSummary
	Events []provider.Event `json:"events"`
}

type Finding struct {
	ID          string         `json:"id"`
	Provider    string         `json:"provider"`
	SessionID   string         `json:"sessionId"`
	ProjectName string         `json:"projectName,omitempty"`
	EventID     string         `json:"eventId,omitempty"`
	Type        string         `json:"type"`
	Severity    string         `json:"severity"`
	Score       float64        `json:"score"`
	Confidence  string         `json:"confidence"`
	Title       string         `json:"title"`
	Detail      string         `json:"detail"`
	Evidence    map[string]any `json:"evidence,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
}

type Transition struct {
	From        string  `json:"from"`
	To          string  `json:"to"`
	Count       int     `json:"count"`
	SourceTotal int     `json:"sourceTotal"`
	Probability float64 `json:"probability"`
}

type Summary struct {
	Sessions    int        `json:"sessions"`
	ToolCalls   int        `json:"toolCalls"`
	UniqueTools int        `json:"uniqueTools"`
	Findings    int        `json:"findings"`
	Errors      int        `json:"errors"`
	Providers   []Coverage `json:"providers"`
	LastRun     Run        `json:"lastRun"`
}

type Coverage struct {
	Provider string `json:"provider"`
	Sessions int    `json:"sessions"`
	Events   int    `json:"events"`
	State    string `json:"state"`
}

type storedSession struct {
	Summary SessionSummary
	Events  []provider.Event
}

func DefaultPath() (string, error) {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		configHome = filepath.Join(home, ".config")
	}
	return filepath.Join(configHome, "vibecockpit", "cache", "behavior.db"), nil
}

func Open(path string, providers []provider.Provider) (*Service, error) {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Service{db: db, path: path, providers: providers}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Service) Close() error { return s.db.Close() }

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Available: s.db != nil, Path: s.path, Running: s.running, LastRun: s.lastRun}
}

func (s *Service) LastRun() Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRun
}

func (s *Service) migrate() error {
	stmts := []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"CREATE TABLE IF NOT EXISTS behavior_sessions (provider TEXT NOT NULL, session_id TEXT NOT NULL, project_name TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', modified TEXT NOT NULL DEFAULT '', event_count INTEGER NOT NULL DEFAULT 0, tool_calls INTEGER NOT NULL DEFAULT 0, errors INTEGER NOT NULL DEFAULT 0, coverage TEXT NOT NULL DEFAULT 'partial', PRIMARY KEY (provider, session_id))",
		"CREATE TABLE IF NOT EXISTS behavior_events (id TEXT PRIMARY KEY, provider TEXT NOT NULL, session_id TEXT NOT NULL, sequence INTEGER NOT NULL, timestamp TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, tool_name TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT '', parent_call_id TEXT NOT NULL DEFAULT '', event_json TEXT NOT NULL)",
		"CREATE INDEX IF NOT EXISTS behavior_events_session_idx ON behavior_events(provider, session_id, sequence)",
		"CREATE INDEX IF NOT EXISTS behavior_events_tool_idx ON behavior_events(tool_name)",
		"CREATE TABLE IF NOT EXISTS behavior_findings (id TEXT PRIMARY KEY, provider TEXT NOT NULL, session_id TEXT NOT NULL, project_name TEXT NOT NULL DEFAULT '', event_id TEXT NOT NULL DEFAULT '', type TEXT NOT NULL, severity TEXT NOT NULL, score REAL NOT NULL, confidence TEXT NOT NULL, title TEXT NOT NULL, detail TEXT NOT NULL, evidence_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL)",
		"CREATE INDEX IF NOT EXISTS behavior_findings_time_idx ON behavior_findings(created_at)",
		"CREATE TABLE IF NOT EXISTS behavior_transitions (from_state TEXT NOT NULL, to_state TEXT NOT NULL, count INTEGER NOT NULL, source_total INTEGER NOT NULL, probability REAL NOT NULL, PRIMARY KEY (from_state, to_state))",
		fmt.Sprintf("PRAGMA user_version = %d", schemaVersion),
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("behavior migration: %w", err)
		}
	}
	return nil
}

func (s *Service) Reindex(ctx context.Context) Run {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.mu.Lock()
	s.running = true
	s.mu.Unlock()
	run := Run{StartedAt: time.Now()}
	defer func() {
		s.mu.Lock()
		s.running = false
		s.lastRun = run
		s.mu.Unlock()
	}()
	for _, p := range s.providers {
		if ctx.Err() != nil {
			run.LastError = ctx.Err().Error()
			run.Errors++
			break
		}
		ep, ok := p.(provider.EventProvider)
		if !ok {
			continue
		}
		sessions, err := p.ScanSessions(ctx)
		if err != nil {
			run.Errors++
			run.LastError = p.Name() + ": " + err.Error()
			continue
		}
		for _, session := range sessions {
			if ctx.Err() != nil {
				break
			}
			batch, err := ep.ExtractEvents(ctx, session, provider.EventCursor{})
			if err != nil {
				run.Errors++
				run.LastError = session.ID + ": " + err.Error()
				continue
			}
			events := sanitizeEvents(batch.Events)
			if err := s.putSession(session, events, batch.Complete); err != nil {
				run.Errors++
				run.LastError = session.ID + ": " + err.Error()
				continue
			}
			run.Sessions++
			run.Events += len(events)
			run.Skipped += len(batch.Diagnostics)
		}
	}
	if err := s.rebuildAnalysis(); err != nil {
		run.Errors++
		run.LastError = err.Error()
	}
	_ = s.db.QueryRow("SELECT COUNT(*) FROM behavior_findings").Scan(&run.Findings)
	run.Duration = time.Since(run.StartedAt).Round(time.Millisecond).String()
	return run
}

func sanitizeEvents(events []provider.Event) []provider.Event {
	result := make([]provider.Event, 0, len(events))
	for _, event := range events {
		if event.Arguments != nil {
			data, _ := json.Marshal(event.Arguments)
			redacted := sanitize.Text(string(data))
			var args map[string]any
			if json.Unmarshal([]byte(redacted), &args) == nil {
				event.Arguments = args
			} else {
				event.Arguments = map[string]any{"_redacted": redacted}
			}
		}
		event.ResultPreview = truncate(sanitize.Text(event.ResultPreview), 1200)
		result = append(result, event)
	}
	return result
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}

func (s *Service) putSession(session provider.Session, events []provider.Event, complete bool) error {
	coverage := "complete"
	if !complete {
		coverage = "partial"
	}
	toolCalls, errorsCount := 0, 0
	for _, event := range events {
		if event.Kind == provider.EventToolCall {
			toolCalls++
		}
		if event.Kind == provider.EventToolResult && event.Status == "error" {
			errorsCount++
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("DELETE FROM behavior_events WHERE provider = ? AND session_id = ?", session.Provider, session.ID); err != nil {
		return err
	}
	for _, event := range events {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO behavior_events (id, provider, session_id, sequence, timestamp, kind, tool_name, status, parent_call_id, event_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", event.ID, session.Provider, session.ID, event.Sequence, event.Timestamp.Format(time.RFC3339Nano), event.Kind, event.ToolName, event.Status, event.ParentCallID, data); err != nil {
			return err
		}
	}
	_, err = tx.Exec("INSERT INTO behavior_sessions (provider, session_id, project_name, model, modified, event_count, tool_calls, errors, coverage) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(provider, session_id) DO UPDATE SET project_name=excluded.project_name, model=excluded.model, modified=excluded.modified, event_count=excluded.event_count, tool_calls=excluded.tool_calls, errors=excluded.errors, coverage=excluded.coverage", session.Provider, session.ID, session.ProjectName, session.Model, session.Modified.Format(time.RFC3339Nano), len(events), toolCalls, errorsCount, coverage)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) rebuildAnalysis() error {
	rows, err := s.db.Query("SELECT provider, session_id, event_json FROM behavior_events ORDER BY provider, session_id, sequence")
	if err != nil {
		return err
	}
	defer rows.Close()
	traces := map[string]*storedSession{}
	for rows.Next() {
		var providerName, sessionID, raw string
		if err := rows.Scan(&providerName, &sessionID, &raw); err != nil {
			return err
		}
		var event provider.Event
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			continue
		}
		key := providerName + ":" + sessionID
		if traces[key] == nil {
			traces[key] = &storedSession{Summary: SessionSummary{Provider: providerName, SessionID: sessionID}}
		}
		traces[key].Events = append(traces[key].Events, event)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	transitions := map[string]int{}
	totals := map[string]int{}
	for _, trace := range traces {
		states := toolStates(trace.Events)
		if len(states) == 0 {
			continue
		}
		previous := "START"
		for _, state := range append(states, "END") {
			transitions[previous+"\x00"+state]++
			totals[previous]++
			previous = state
		}
	}
	states := map[string]bool{"START": true, "END": true}
	for key := range transitions {
		parts := strings.Split(key, "\x00")
		states[parts[0]] = true
		states[parts[1]] = true
	}
	if _, err := s.db.Exec("DELETE FROM behavior_transitions"); err != nil {
		return err
	}
	stmt, err := s.db.Prepare("INSERT INTO behavior_transitions (from_state, to_state, count, source_total, probability) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	for key, count := range transitions {
		parts := strings.Split(key, "\x00")
		denom := totals[parts[0]] + len(states)
		prob := float64(count+1) / float64(denom)
		if _, err := stmt.Exec(parts[0], parts[1], count, totals[parts[0]], prob); err != nil {
			_ = stmt.Close()
			return err
		}
	}
	_ = stmt.Close()
	if _, err := s.db.Exec("DELETE FROM behavior_findings"); err != nil {
		return err
	}
	findings := make([]Finding, 0)
	for _, trace := range traces {
		findings = append(findings, detectFindings(trace, transitions, totals, len(states))...)
	}
	for _, finding := range findings {
		data, _ := json.Marshal(finding.Evidence)
		if _, err := s.db.Exec("INSERT OR REPLACE INTO behavior_findings (id, provider, session_id, project_name, event_id, type, severity, score, confidence, title, detail, evidence_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", finding.ID, finding.Provider, finding.SessionID, finding.ProjectName, finding.EventID, finding.Type, finding.Severity, finding.Score, finding.Confidence, finding.Title, finding.Detail, data, finding.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return nil
}

func toolStates(events []provider.Event) []string {
	states := make([]string, 0)
	for _, event := range events {
		if event.Kind == provider.EventToolCall && event.ToolName != "" {
			states = append(states, event.ToolName)
		}
	}
	return states
}

func detectFindings(trace *storedSession, transitions map[string]int, totals map[string]int, stateCount int) []Finding {
	states := toolStates(trace.Events)
	if len(states) == 0 {
		return nil
	}
	var findings []Finding
	previous := "START"
	for i, state := range append(states, "END") {
		key := previous + "\x00" + state
		if transitions[key] == 0 && totals[previous] >= 3 {
			finding := Finding{
				ID: findingID(trace.Summary.Provider, trace.Summary.SessionID, key), Provider: trace.Summary.Provider,
				SessionID: trace.Summary.SessionID, Type: "rare_transition", Severity: "medium",
				Score: 80, Confidence: "medium", Title: "Unseen tool transition",
				Detail:    fmt.Sprintf("This session moved from %q to %q, a transition not present in the indexed baseline.", previous, state),
				Evidence:  map[string]any{"from": previous, "to": state, "sourceTotal": totals[previous], "support": 0},
				CreatedAt: time.Now(),
			}
			if i < len(states) {
				finding.EventID = eventIDForTool(states[i], trace.Events)
			}
			findings = append(findings, finding)
		}
		previous = state
	}
	for i := 0; i+2 < len(states); i++ {
		if states[i] == states[i+1] && states[i] == states[i+2] {
			findings = append(findings, Finding{
				ID: findingID(trace.Summary.Provider, trace.Summary.SessionID, "loop:"+states[i]), Provider: trace.Summary.Provider,
				SessionID: trace.Summary.SessionID, Type: "repetition_loop", Severity: "low", Score: 65,
				Confidence: "high", Title: "Repeated tool call", Detail: fmt.Sprintf("%q was called three times consecutively.", states[i]),
				Evidence: map[string]any{"tool": states[i], "count": 3}, CreatedAt: time.Now(),
			})
			break
		}
	}
	return findings
}

func eventIDForTool(tool string, events []provider.Event) string {
	for _, event := range events {
		if event.Kind == provider.EventToolCall && event.ToolName == tool {
			return event.ID
		}
	}
	return ""
}

func findingID(providerName, sessionID, key string) string {
	h := sha256.Sum256([]byte(providerName + ":" + sessionID + ":" + key))
	return hex.EncodeToString(h[:12])
}

func (s *Service) Summary() (Summary, error) {
	var result Summary
	if err := s.db.QueryRow("SELECT COUNT(*), COALESCE(SUM(tool_calls), 0), COALESCE(SUM(errors), 0) FROM behavior_sessions").Scan(&result.Sessions, &result.ToolCalls, &result.Errors); err != nil {
		return result, err
	}
	if err := s.db.QueryRow("SELECT COUNT(DISTINCT tool_name) FROM behavior_events WHERE kind = 'tool_call' AND tool_name != ''").Scan(&result.UniqueTools); err != nil {
		return result, err
	}
	if err := s.db.QueryRow("SELECT COUNT(*) FROM behavior_findings").Scan(&result.Findings); err != nil {
		return result, err
	}
	result.LastRun = s.LastRun()
	rows, err := s.db.Query("SELECT provider, COUNT(*), COALESCE(SUM(event_count), 0), coverage FROM behavior_sessions GROUP BY provider, coverage")
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Coverage
		if err := rows.Scan(&c.Provider, &c.Sessions, &c.Events, &c.State); err != nil {
			return result, err
		}
		result.Providers = append(result.Providers, c)
	}
	return result, rows.Err()
}

func (s *Service) Traces(limit int) ([]SessionSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query("SELECT provider, session_id, project_name, model, modified, event_count, tool_calls, errors, coverage FROM behavior_sessions ORDER BY modified DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []SessionSummary
	for rows.Next() {
		var item SessionSummary
		var modified string
		if err := rows.Scan(&item.Provider, &item.SessionID, &item.ProjectName, &item.Model, &modified, &item.EventCount, &item.ToolCalls, &item.Errors, &item.Coverage); err != nil {
			return nil, err
		}
		item.Modified, _ = time.Parse(time.RFC3339Nano, modified)
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Service) Trace(providerName, sessionID string) (Trace, error) {
	var summary SessionSummary
	var modified string
	err := s.db.QueryRow("SELECT provider, session_id, project_name, model, modified, event_count, tool_calls, errors, coverage FROM behavior_sessions WHERE provider = ? AND session_id = ?", providerName, sessionID).Scan(&summary.Provider, &summary.SessionID, &summary.ProjectName, &summary.Model, &modified, &summary.EventCount, &summary.ToolCalls, &summary.Errors, &summary.Coverage)
	if errors.Is(err, sql.ErrNoRows) {
		return Trace{}, os.ErrNotExist
	}
	if err != nil {
		return Trace{}, err
	}
	summary.Modified, _ = time.Parse(time.RFC3339Nano, modified)
	rows, err := s.db.Query("SELECT event_json FROM behavior_events WHERE provider = ? AND session_id = ? ORDER BY sequence", providerName, sessionID)
	if err != nil {
		return Trace{}, err
	}
	defer rows.Close()
	var events []provider.Event
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return Trace{}, err
		}
		var event provider.Event
		if json.Unmarshal([]byte(raw), &event) == nil {
			events = append(events, event)
		}
	}
	calls := make(map[string]provider.Event)
	for _, event := range events {
		if event.Kind == provider.EventToolCall && event.CallID != "" {
			calls[event.CallID] = event
		}
	}
	for i := range events {
		if events[i].Kind != provider.EventToolResult {
			continue
		}
		if call, ok := calls[events[i].ParentCallID]; ok {
			events[i].ToolName = call.ToolName
			events[i].ToolNamespace = call.ToolNamespace
			events[i].ToolCategory = call.ToolCategory
			if !events[i].Timestamp.IsZero() && !call.Timestamp.IsZero() {
				events[i].DurationMS = events[i].Timestamp.Sub(call.Timestamp).Milliseconds()
			}
		}
	}
	return Trace{SessionSummary: summary, Events: events}, rows.Err()
}

func (s *Service) Findings(limit int) ([]Finding, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query("SELECT id, provider, session_id, project_name, event_id, type, severity, score, confidence, title, detail, evidence_json, created_at FROM behavior_findings ORDER BY created_at DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Finding
	for rows.Next() {
		var item Finding
		var evidence, created string
		if err := rows.Scan(&item.ID, &item.Provider, &item.SessionID, &item.ProjectName, &item.EventID, &item.Type, &item.Severity, &item.Score, &item.Confidence, &item.Title, &item.Detail, &evidence, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(evidence), &item.Evidence)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Service) Transitions(limit int) ([]Transition, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.db.Query("SELECT from_state, to_state, count, source_total, probability FROM behavior_transitions ORDER BY count DESC, CASE WHEN from_state = 'START' THEN 0 ELSE 1 END, from_state, to_state LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Transition
	for rows.Next() {
		var item Transition
		if err := rows.Scan(&item.From, &item.To, &item.Count, &item.SourceTotal, &item.Probability); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func ToolNames(events []provider.Event) []string {
	var result []string
	for _, event := range events {
		if event.Kind == provider.EventToolCall && event.ToolName != "" {
			result = append(result, event.ToolName)
		}
	}
	return result
}

func SortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool { return findings[i].CreatedAt.After(findings[j].CreatedAt) })
}
