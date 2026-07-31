package kimi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

type wireEnvelope struct {
	Type  string `json:"type"`
	Time  int64  `json:"time"`
	Event struct {
		Type       string          `json:"type"`
		Name       string          `json:"name"`
		Args       json.RawMessage `json:"args"`
		Result     json.RawMessage `json:"result"`
		ToolCallID string          `json:"toolCallId"`
		TraceID    string          `json:"traceId"`
		TurnID     string          `json:"turnId"`
		StepUUID   string          `json:"stepUuid"`
		UUID       string          `json:"uuid"`
	} `json:"event"`
}

type kimiAgentTrace struct {
	id       string
	path     string
	events   []provider.Event
	first    time.Time
	complete bool
	notes    []string
	size     int64
	modified int64
}

// ExtractEvents reads every agent wire in a Kimi session and merges them into
// one timestamp-ordered trace. Kimi has no single cursor for this set of files,
// so the aggregate fingerprint identifies the snapshot and reindexing is full.
func (k *Kimi) ExtractEvents(ctx context.Context, session provider.Session, _ provider.EventCursor) (provider.EventBatch, error) {
	traces, err := kimiAgentTraces(session.DataPath)
	if err != nil {
		return provider.EventBatch{}, err
	}
	batch := provider.EventBatch{Complete: true}
	var fingerprint strings.Builder
	for i := range traces {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		if err := readKimiTrace(ctx, session, &traces[i]); err != nil {
			return batch, err
		}
		batch.Events = append(batch.Events, traces[i].events...)
		batch.Diagnostics = append(batch.Diagnostics, traces[i].notes...)
		batch.Complete = batch.Complete && traces[i].complete
		fmt.Fprintf(&fingerprint, "%s:%d:%d;", traces[i].id, traces[i].size, traces[i].modified)
	}
	addKimiDelegations(&batch.Events, traces)
	sort.SliceStable(batch.Events, func(i, j int) bool {
		left, right := batch.Events[i], batch.Events[j]
		if left.Timestamp.Equal(right.Timestamp) {
			if left.AgentID == right.AgentID {
				return left.SourceOffset < right.SourceOffset
			}
			return left.AgentID < right.AgentID
		}
		return left.Timestamp.Before(right.Timestamp)
	})
	for i := range batch.Events {
		batch.Events[i].Sequence = int64(i)
	}
	sum := sha256.Sum256([]byte(fingerprint.String()))
	batch.NextCursor = provider.EventCursor{SourceVersion: "kimi-wire-v1", Fingerprint: hex.EncodeToString(sum[:8])}
	return batch, nil
}

func kimiAgentTraces(mainPath string) ([]kimiAgentTrace, error) {
	if mainPath == "" {
		return nil, fmt.Errorf("session has no Kimi wire path")
	}
	agentsDir := filepath.Dir(filepath.Dir(mainPath))
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return nil, err
	}
	var traces []kimiAgentTrace
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(agentsDir, entry.Name(), "wire.jsonl")
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		traces = append(traces, kimiAgentTrace{
			id: entry.Name(), path: path, complete: true,
			size: info.Size(), modified: info.ModTime().UnixNano(),
		})
	}
	sort.Slice(traces, func(i, j int) bool {
		if traces[i].id == "main" {
			return true
		}
		if traces[j].id == "main" {
			return false
		}
		return traces[i].id < traces[j].id
	})
	return traces, nil
}

func readKimiTrace(ctx context.Context, session provider.Session, trace *kimiAgentTrace) error {
	f, err := os.Open(trace.path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 256*1024), 16*1024*1024)
	var offset int64
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := append([]byte(nil), scanner.Bytes()...)
		lineOffset := offset
		offset += int64(len(line)) + 1
		events, err := parseKimiLine(line, session, trace.id, lineOffset)
		if err != nil {
			trace.notes = append(trace.notes, fmt.Sprintf("%s:%d: %v", trace.id, lineOffset, err))
			continue
		}
		for _, event := range events {
			if trace.first.IsZero() || (!event.Timestamp.IsZero() && event.Timestamp.Before(trace.first)) {
				trace.first = event.Timestamp
			}
			trace.events = append(trace.events, event)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if trace.size > 0 {
		var tail [1]byte
		if _, err := f.ReadAt(tail[:], trace.size-1); err == nil && tail[0] != '\n' {
			trace.complete = false
			trace.notes = append(trace.notes, trace.id+": transcript may contain an incomplete final record")
		}
	}
	return nil
}

func parseKimiLine(line []byte, session provider.Session, agentID string, offset int64) ([]provider.Event, error) {
	if !bytes.Contains(line, []byte(`"context.append_loop_event"`)) {
		return nil, nil
	}
	var envelope wireEnvelope
	if err := json.Unmarshal(line, &envelope); err != nil {
		return nil, err
	}
	if envelope.Type != "context.append_loop_event" {
		return nil, nil
	}
	ts := time.Time{}
	if envelope.Time > 0 {
		ts = time.UnixMilli(envelope.Time)
	}
	base := provider.Event{
		Provider: "kimi", SessionID: session.ID, AgentID: agentID,
		TurnID: envelope.Event.TurnID, TraceID: envelope.Event.TraceID,
		StepID: envelope.Event.StepUUID, Timestamp: ts, SourceOffset: offset,
	}
	if agentID != "main" {
		base.ParentAgentID = "main"
	}
	switch envelope.Event.Type {
	case "tool.call":
		args := decodeKimiArgs(envelope.Event.Args)
		name, namespace, category := kimiToolName(envelope.Event.Name)
		base.ID = kimiEventID(session.ID, agentID, offset, "call", envelope.Event.ToolCallID)
		base.Kind = provider.EventToolCall
		base.ToolName, base.ToolNamespace, base.ToolCategory = name, namespace, category
		base.CallID = envelope.Event.ToolCallID
		if base.CallID == "" {
			base.CallID = envelope.Event.UUID
		}
		base.Arguments = args
		return []provider.Event{base}, nil
	case "tool.result":
		preview, failed := decodeKimiResult(envelope.Event.Result)
		base.ID = kimiEventID(session.ID, agentID, offset, "result", envelope.Event.ToolCallID)
		base.Kind = provider.EventToolResult
		base.ParentCallID = envelope.Event.ToolCallID
		base.ResultPreview = preview
		base.ResultHash = kimiHash(preview)
		base.Status = "success"
		if failed {
			base.Status = "error"
		}
		return []provider.Event{base}, nil
	default:
		return nil, nil
	}
}

func addKimiDelegations(events *[]provider.Event, traces []kimiAgentTrace) {
	var calls []provider.Event
	var children []kimiAgentTrace
	for _, event := range *events {
		if event.AgentID == "main" && event.Kind == provider.EventToolCall && strings.EqualFold(event.ToolName, "Agent") {
			calls = append(calls, event)
		}
	}
	for _, trace := range traces {
		if trace.id != "main" {
			children = append(children, trace)
		}
	}
	sort.Slice(calls, func(i, j int) bool { return calls[i].Timestamp.Before(calls[j].Timestamp) })
	sort.Slice(children, func(i, j int) bool {
		if children[i].first.Equal(children[j].first) {
			return children[i].id < children[j].id
		}
		return children[i].first.Before(children[j].first)
	})
	for i := 0; i < len(calls) && i < len(children); i++ {
		child, call := children[i], calls[i]
		*events = append(*events, provider.Event{
			ID:       kimiEventID(call.SessionID, child.id, call.SourceOffset, "delegation", call.CallID),
			Provider: "kimi", SessionID: call.SessionID, AgentID: child.id, ParentAgentID: "main",
			Timestamp: call.Timestamp, Kind: provider.EventDelegation, ParentCallID: call.CallID,
			ToolName: "Agent", Status: "started", SourceOffset: call.SourceOffset,
		})
	}
}

func decodeKimiArgs(raw json.RawMessage) map[string]any {
	var result map[string]any
	if len(raw) > 0 && json.Unmarshal(raw, &result) == nil {
		return result
	}
	if len(raw) > 0 {
		return map[string]any{"value": string(raw)}
	}
	return nil
}

func decodeKimiResult(raw json.RawMessage) (string, bool) {
	var result struct {
		Output  json.RawMessage `json:"output"`
		IsError bool            `json:"isError"`
	}
	if json.Unmarshal(raw, &result) == nil && len(result.Output) > 0 {
		var text string
		if json.Unmarshal(result.Output, &text) == nil {
			return text, result.IsError
		}
		return string(result.Output), result.IsError
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, false
	}
	return string(raw), false
}

func kimiToolName(raw string) (string, string, string) {
	parts := strings.Split(raw, "__")
	if len(parts) >= 3 && parts[0] == "mcp" {
		return strings.Join(parts[2:], "__"), parts[1], "mcp"
	}
	category := "other"
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "read"), strings.Contains(lower, "grep"), strings.Contains(lower, "glob"), strings.Contains(lower, "search"):
		category = "read"
	case strings.Contains(lower, "write"), strings.Contains(lower, "edit"), strings.Contains(lower, "patch"), strings.Contains(lower, "delete"):
		category = "write"
	case strings.Contains(lower, "bash"), strings.Contains(lower, "shell"), strings.Contains(lower, "exec"):
		category = "command"
	case strings.Contains(lower, "fetch"), strings.Contains(lower, "web"), strings.Contains(lower, "http"):
		category = "network"
	case strings.Contains(lower, "agent"):
		category = "delegation"
	}
	return raw, "", category
}

func kimiEventID(sessionID, agentID string, offset int64, kind, callID string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s:%s", sessionID, agentID, offset, kind, callID)))
	return hex.EncodeToString(sum[:12])
}

func kimiHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}
