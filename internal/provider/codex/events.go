package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

type rolloutEnvelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type rolloutItem struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Arguments json.RawMessage `json:"arguments"`
	Output    json.RawMessage `json:"output"`
	Status    string          `json:"status"`
}

// ExtractEvents reads canonical response_item records and ignores the related
// event_msg completion records so calls are never counted twice.
func (c *Codex) ExtractEvents(ctx context.Context, session provider.Session, cursor provider.EventCursor) (provider.EventBatch, error) {
	if session.DataPath == "" {
		return provider.EventBatch{Complete: false, Diagnostics: []string{"session has no rollout path"}}, nil
	}
	file, err := os.Open(session.DataPath)
	if err != nil {
		return provider.EventBatch{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return provider.EventBatch{}, err
	}
	if cursor.Offset > info.Size() {
		cursor.Offset = 0
	}
	if cursor.Offset > 0 {
		if _, err := file.Seek(cursor.Offset, io.SeekStart); err != nil {
			return provider.EventBatch{}, err
		}
	}
	reader := bufio.NewReaderSize(file, 1024*1024)
	batch := provider.EventBatch{Complete: true}
	offset := cursor.Offset
	for {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		line, readErr := reader.ReadBytes('\n')
		lineOffset := offset
		offset += int64(len(line))
		if len(bytes.TrimSpace(line)) > 0 {
			event, parseErr := parseRolloutLine(line, session, lineOffset)
			if parseErr != nil {
				if readErr == io.EOF {
					offset = lineOffset
					batch.Complete = false
					batch.Diagnostics = append(batch.Diagnostics, fmt.Sprintf("incomplete record at offset %d", lineOffset))
				} else {
					batch.Diagnostics = append(batch.Diagnostics, fmt.Sprintf("invalid record at offset %d: %v", lineOffset, parseErr))
				}
			} else if event != nil {
				event.Sequence = int64(len(batch.Events))
				batch.Events = append(batch.Events, *event)
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return batch, readErr
			}
			break
		}
	}
	batch.NextCursor = provider.EventCursor{
		SourceVersion: "codex-rollout-v1", Offset: offset,
		Fingerprint: fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano()),
	}
	return batch, nil
}

func parseRolloutLine(line []byte, session provider.Session, offset int64) (*provider.Event, error) {
	var envelope rolloutEnvelope
	if err := json.Unmarshal(line, &envelope); err != nil {
		return nil, err
	}
	if envelope.Type != "response_item" {
		return nil, nil
	}
	var item rolloutItem
	if err := json.Unmarshal(envelope.Payload, &item); err != nil {
		return nil, err
	}
	ts, _ := time.Parse(time.RFC3339Nano, envelope.Timestamp)
	base := provider.Event{
		Provider: "codex", SessionID: session.ID, AgentID: "main",
		Timestamp: ts, SourceOffset: offset,
	}
	switch item.Type {
	case "custom_tool_call", "function_call":
		raw := item.Input
		if len(raw) == 0 {
			raw = item.Arguments
		}
		name, namespace, category := codexToolName(item.Name)
		base.ID = codexEventID(session.ID, offset, "call", item.CallID)
		base.Kind = provider.EventToolCall
		base.ToolName, base.ToolNamespace, base.ToolCategory = name, namespace, category
		base.CallID = item.CallID
		if base.CallID == "" {
			base.CallID = item.ID
		}
		base.Arguments = decodeCodexArgs(raw)
		base.Status = item.Status
		return &base, nil
	case "custom_tool_call_output", "function_call_output":
		preview := decodeCodexOutput(item.Output)
		base.ID = codexEventID(session.ID, offset, "result", item.CallID)
		base.Kind = provider.EventToolResult
		base.ParentCallID = item.CallID
		base.ResultPreview = preview
		base.ResultHash = codexHash(preview)
		base.Status = "success"
		lower := strings.ToLower(preview)
		if strings.Contains(lower, "\"iserror\":true") || strings.Contains(lower, "\"is_error\":true") || strings.HasPrefix(lower, "error:") {
			base.Status = "error"
		}
		return &base, nil
	default:
		return nil, nil
	}
}

func decodeCodexArgs(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var encoded string
	if json.Unmarshal(raw, &encoded) == nil {
		var result map[string]any
		if json.Unmarshal([]byte(encoded), &result) == nil {
			return result
		}
		return map[string]any{"value": encoded}
	}
	var result map[string]any
	if json.Unmarshal(raw, &result) == nil {
		return result
	}
	return map[string]any{"value": string(raw)}
}

func decodeCodexOutput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, block := range blocks {
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	return string(raw)
}

func codexToolName(raw string) (string, string, string) {
	parts := strings.Split(raw, "__")
	if len(parts) >= 3 && parts[0] == "mcp" {
		return strings.Join(parts[2:], "__"), parts[1], "mcp"
	}
	category := "other"
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "read"), strings.Contains(lower, "search"), strings.Contains(lower, "find"), strings.Contains(lower, "list"):
		category = "read"
	case strings.Contains(lower, "write"), strings.Contains(lower, "patch"), strings.Contains(lower, "edit"), strings.Contains(lower, "delete"):
		category = "write"
	case strings.Contains(lower, "exec"), strings.Contains(lower, "command"), strings.Contains(lower, "shell"):
		category = "command"
	case strings.Contains(lower, "web"), strings.Contains(lower, "fetch"), strings.Contains(lower, "http"):
		category = "network"
	case strings.Contains(lower, "agent"), strings.Contains(lower, "task"):
		category = "delegation"
	}
	return raw, "", category
}

func codexEventID(sessionID string, offset int64, kind, callID string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%s", sessionID, offset, kind, callID)))
	return hex.EncodeToString(sum[:12])
}

func codexHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}
