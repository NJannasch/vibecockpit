package behavior

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

type contextualModel struct {
	transitions map[string]int
	totals      map[string]int
	tools       map[string]int
	domains     map[string]int
	states      map[string]bool
	sessions    int
}

type traceContribution struct {
	transitions map[string]int
	totals      map[string]int
	tools       map[string]int
	domains     map[string]int
}

func correlateEvents(events []provider.Event) []provider.Event {
	result := append([]provider.Event(nil), events...)
	calls := make(map[string]provider.Event)
	callIndexes := make(map[string]int)
	for i := range result {
		if result[i].AgentID == "" {
			result[i].AgentID = "main"
		}
		if result[i].Kind == provider.EventToolCall && result[i].CallID != "" {
			calls[result[i].CallID] = result[i]
			callIndexes[result[i].CallID] = i
		}
	}
	for i := range result {
		if result[i].Kind != provider.EventToolResult {
			continue
		}
		call, ok := calls[result[i].ParentCallID]
		if !ok {
			continue
		}
		result[i].ToolName = call.ToolName
		result[i].ToolNamespace = call.ToolNamespace
		result[i].ToolCategory = call.ToolCategory
		if result[i].AgentID == "" {
			result[i].AgentID = call.AgentID
		}
		if result[i].Timestamp.After(call.Timestamp) {
			result[i].DurationMS = result[i].Timestamp.Sub(call.Timestamp).Milliseconds()
		}
		if callIndex, ok := callIndexes[result[i].ParentCallID]; ok {
			result[callIndex].Status = result[i].Status
			result[callIndex].DurationMS = result[i].DurationMS
		}
	}
	for i := range result {
		enrichEventResources(&result[i])
	}
	return result
}

// rebuildAnalysis trains models per provider and project. Each trace is scored
// against a baseline with its own contribution removed.
func (s *Service) rebuildAnalysis() error {
	traces, err := s.analysisTraces()
	if err != nil {
		return err
	}
	models := make(map[string]*contextualModel)
	contributions := make(map[string]*traceContribution)
	globalTransitions := make(map[string]int)
	globalTotals := make(map[string]int)
	globalStates := map[string]bool{"START": true, "END": true}

	for key, trace := range traces {
		states := toolStates(trace.Events)
		if len(states) == 0 {
			continue
		}
		scope := analysisScope(trace.Summary)
		model := models[scope]
		if model == nil {
			model = &contextualModel{
				transitions: make(map[string]int), totals: make(map[string]int),
				tools: make(map[string]int), domains: make(map[string]int), states: map[string]bool{"START": true, "END": true},
			}
			models[scope] = model
		}
		own := &traceContribution{
			transitions: make(map[string]int), totals: make(map[string]int), tools: make(map[string]int), domains: make(map[string]int),
		}
		model.sessions++
		previous := "START"
		for _, state := range append(states, "END") {
			transition := previous + "\x00" + state
			model.transitions[transition]++
			model.totals[previous]++
			model.states[previous], model.states[state] = true, true
			own.transitions[transition]++
			own.totals[previous]++
			globalTransitions[transition]++
			globalTotals[previous]++
			globalStates[previous], globalStates[state] = true, true
			previous = state
		}
		for _, tool := range states {
			model.tools[tool]++
			own.tools[tool]++
		}
		seenDomains := make(map[string]bool)
		for _, event := range trace.Events {
			for _, domain := range event.ExternalDomains {
				if !seenDomains[domain] {
					seenDomains[domain] = true
					model.domains[domain]++
					own.domains[domain]++
				}
			}
		}
		contributions[key] = own
	}
	if err := s.replaceTransitions(globalTransitions, globalTotals, len(globalStates)); err != nil {
		return err
	}
	var findings []Finding
	for key, trace := range traces {
		own := contributions[key]
		if own != nil {
			findings = append(findings, contextualFindings(trace, models[analysisScope(trace.Summary)], own)...)
		}
	}
	return s.replaceFindings(findings)
}

func (s *Service) analysisTraces() (map[string]*storedSession, error) {
	rows, err := s.db.Query("SELECT s.provider, s.session_id, s.project_name, s.model, s.modified, e.event_json FROM behavior_sessions s JOIN behavior_events e ON e.provider = s.provider AND e.session_id = s.session_id ORDER BY s.provider, s.session_id, e.sequence")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	traces := make(map[string]*storedSession)
	for rows.Next() {
		var providerName, sessionID, projectName, modelName, modified, raw string
		if err := rows.Scan(&providerName, &sessionID, &projectName, &modelName, &modified, &raw); err != nil {
			return nil, err
		}
		key := providerName + ":" + sessionID
		if traces[key] == nil {
			parsed, _ := time.Parse(time.RFC3339Nano, modified)
			traces[key] = &storedSession{Summary: SessionSummary{
				Provider: providerName, SessionID: sessionID, ProjectName: projectName,
				Model: modelName, Modified: parsed,
			}}
		}
		var event provider.Event
		if json.Unmarshal([]byte(raw), &event) == nil {
			traces[key].Events = append(traces[key].Events, event)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return traces, nil
}

func (s *Service) replaceTransitions(transitions, totals map[string]int, stateCount int) error {
	if _, err := s.db.Exec("DELETE FROM behavior_transitions"); err != nil {
		return err
	}
	statement, err := s.db.Prepare("INSERT INTO behavior_transitions (from_state, to_state, count, source_total, probability) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer statement.Close()
	keys := make([]string, 0, len(transitions))
	for key := range transitions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		parts := strings.SplitN(key, "\x00", 2)
		count := transitions[key]
		probability := float64(count+1) / float64(totals[parts[0]]+stateCount)
		if _, err := statement.Exec(parts[0], parts[1], count, totals[parts[0]], probability); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) replaceFindings(findings []Finding) error {
	if _, err := s.db.Exec("DELETE FROM behavior_findings"); err != nil {
		return err
	}
	statement, err := s.db.Prepare("INSERT INTO behavior_findings (id, provider, session_id, project_name, event_id, type, severity, score, confidence, title, detail, evidence_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, finding := range findings {
		evidence, _ := json.Marshal(finding.Evidence)
		if _, err := statement.Exec(
			finding.ID, finding.Provider, finding.SessionID, finding.ProjectName, finding.EventID,
			finding.Type, finding.Severity, finding.Score, finding.Confidence, finding.Title,
			finding.Detail, evidence, finding.CreatedAt.Format(time.RFC3339Nano),
		); err != nil {
			return err
		}
	}
	return nil
}

func contextualFindings(trace *storedSession, model *contextualModel, own *traceContribution) []Finding {
	if model == nil || model.sessions < 2 {
		findings := deterministicFindings(trace)
		return append(findings, resourceFindings(trace)...)
	}
	var findings []Finding
	states := toolStates(trace.Events)
	previous := "START"
	rareCount := 0
	for index, state := range append(states, "END") {
		key := previous + "\x00" + state
		baselineCount := model.transitions[key] - own.transitions[key]
		baselineTotal := model.totals[previous] - own.totals[previous]
		probability := float64(baselineCount+1) / float64(baselineTotal+len(model.states))
		if baselineTotal >= 3 && (baselineCount == 0 || probability < 0.08) && rareCount < 8 {
			severity := "medium"
			if probability < 0.03 && baselineTotal >= 10 {
				severity = "high"
			}
			confidence := "medium"
			if baselineTotal >= 10 {
				confidence = "high"
			}
			eventID := ""
			if index < len(states) {
				eventID = eventIDForTool(state, trace.Events)
			}
			findings = append(findings, newContextFinding(
				trace, "rare_transition", key, severity,
				math.Min(96, 58+(-math.Log10(math.Max(probability, 0.0001))*18)), confidence,
				"Rare tool transition",
				fmt.Sprintf("The move from %q to %q has %.1f%% probability in the comparison baseline.", previous, state, probability*100),
				eventID, map[string]any{
					"from": previous, "to": state, "probability": probability,
					"baselineCount": baselineCount, "baselineSupport": baselineTotal,
					"baselineSessions": model.sessions - 1, "scope": analysisScope(trace.Summary),
				},
			))
			rareCount++
		}
		previous = state
	}
	seenTools := make(map[string]bool)
	for _, state := range states {
		if seenTools[state] {
			continue
		}
		seenTools[state] = true
		if model.tools[state]-own.tools[state] == 0 && model.sessions >= 3 {
			findings = append(findings, newContextFinding(
				trace, "new_tool", state, "low", 62, "medium", "New tool in this context",
				fmt.Sprintf("%q does not occur in the other indexed sessions for this provider and project.", state),
				eventIDForTool(state, trace.Events), map[string]any{
					"tool": state, "baselineSessions": model.sessions - 1, "scope": analysisScope(trace.Summary),
				},
			))
		}
	}
	seenDomains := make(map[string]bool)
	for _, event := range trace.Events {
		for _, domain := range event.ExternalDomains {
			if seenDomains[domain] {
				continue
			}
			seenDomains[domain] = true
			if model.domains[domain]-own.domains[domain] == 0 && model.sessions >= 3 {
				findings = append(findings, newContextFinding(
					trace, "new_external_domain", domain, "medium", 68, "medium",
					"New external domain",
					"The domain "+domain+" does not occur in the other indexed sessions for this provider and project.",
					event.ID, map[string]any{"domain": domain, "baselineSessions": model.sessions - 1, "scope": analysisScope(trace.Summary)},
				))
			}
		}
	}
	findings = append(findings, deterministicFindings(trace)...)
	return append(findings, resourceFindings(trace)...)
}

func deterministicFindings(trace *storedSession) []Finding {
	var findings []Finding
	byAgent := make(map[string][]provider.Event)
	results, failures := 0, 0
	for _, event := range trace.Events {
		agent := event.AgentID
		if agent == "" {
			agent = "main"
		}
		if event.Kind == provider.EventToolCall {
			byAgent[agent] = append(byAgent[agent], event)
		}
		if event.Kind == provider.EventToolResult {
			results++
			if event.Status == "error" {
				failures++
			}
		}
	}
	for agent, calls := range byAgent {
		for i := 0; i+2 < len(calls); i++ {
			if calls[i].ToolName == calls[i+1].ToolName && calls[i].ToolName == calls[i+2].ToolName {
				tool := calls[i].ToolName
				findings = append(findings, newContextFinding(
					trace, "repetition_loop", agent+":"+tool, "medium", 70, "high",
					"Repeated tool-call loop",
					fmt.Sprintf("%q was called at least three times consecutively on the %s lane.", tool, agent),
					calls[i].ID, map[string]any{"tool": tool, "agentId": agent, "count": 3},
				))
				break
			}
		}
	}
	if results >= 3 && failures >= 3 && float64(failures)/float64(results) >= 0.5 {
		rate := float64(failures) / float64(results)
		findings = append(findings, newContextFinding(
			trace, "failure_burst", fmt.Sprintf("%d:%d", failures, results), "high",
			math.Min(95, 68+rate*25), "high", "Tool failure burst",
			fmt.Sprintf("%d of %d tool results failed in this session.", failures, results),
			"", map[string]any{"failures": failures, "results": results, "failureRate": rate},
		))
	}
	return findings
}

func newContextFinding(trace *storedSession, findingType, key, severity string, score float64, confidence, title, detail, eventID string, evidence map[string]any) Finding {
	return Finding{
		ID:       findingID(trace.Summary.Provider, trace.Summary.SessionID, findingType+":"+key),
		Provider: trace.Summary.Provider, SessionID: trace.Summary.SessionID,
		ProjectName: trace.Summary.ProjectName, EventID: eventID, Type: findingType,
		Severity: severity, Score: score, Confidence: confidence, Title: title,
		Detail: detail, Evidence: evidence, CreatedAt: traceTimestamp(trace),
	}
}

func traceTimestamp(trace *storedSession) time.Time {
	var latest time.Time
	for _, event := range trace.Events {
		if event.Timestamp.After(latest) {
			latest = event.Timestamp
		}
	}
	if latest.IsZero() {
		latest = trace.Summary.Modified
	}
	if latest.IsZero() {
		latest = time.Now()
	}
	return latest
}

func analysisScope(summary SessionSummary) string {
	project := summary.ProjectName
	if project == "" {
		project = "*"
	}
	return summary.Provider + " / " + project
}

func extractorVersion(providerName string) string {
	switch providerName {
	case "claude":
		return "claude-jsonl-v2"
	case "codex":
		return "codex-rollout-v1"
	case "kimi":
		return "kimi-wire-v1"
	default:
		return providerName + "-events-v1"
	}
}

func (s *Service) sessionCurrent(session provider.Session, version string) bool {
	var modified, coverage, storedVersion string
	err := s.db.QueryRow("SELECT modified, coverage, source_version FROM behavior_sessions WHERE provider = ? AND session_id = ?", session.Provider, session.ID).Scan(&modified, &coverage, &storedVersion)
	return err == nil && coverage == "complete" && storedVersion == version && modified == session.Modified.Format(time.RFC3339Nano)
}
