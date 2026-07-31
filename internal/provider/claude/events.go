package claude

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

// ExtractEvents reads Claude Code's JSONL transcript. It emits tool calls and
// results plus enough metadata to build a trace. Redaction happens downstream.
func (c *Claude) ExtractEvents(ctx context.Context, session provider.Session, cursor provider.EventCursor) (provider.EventBatch, error) {
	if session.DataPath == "" {
		return provider.EventBatch{Complete: false, Diagnostics: []string{"session has no transcript path"}}, nil
	}
	f, err := os.Open(session.DataPath)
	if err != nil {
		return provider.EventBatch{}, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return provider.EventBatch{}, err
	}
	if cursor.Offset > info.Size() {
		cursor.Offset = 0
	}
	if cursor.Offset > 0 {
		if _, err := f.Seek(cursor.Offset, io.SeekStart); err != nil {
			return provider.EventBatch{}, err
		}
	}

	reader := bufio.NewReaderSize(f, 1024*1024)
	var batch provider.EventBatch
	batch.Complete = true
	offset := cursor.Offset
	sequence := int64(0)
	for {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		line, readErr := reader.ReadBytes('\n')
		lineOffset := offset
		offset += int64(len(line))
		if len(bytes.TrimSpace(line)) > 0 {
			events, parseErr := parseClaudeLine(line, session, sequence, lineOffset)
			if parseErr != nil {
				if readErr == io.EOF {
					// The provider may still be writing this final record.
					offset = lineOffset
					batch.Complete = false
					batch.Diagnostics = append(batch.Diagnostics, fmt.Sprintf("incomplete record at offset %d", lineOffset))
				} else {
					batch.Diagnostics = append(batch.Diagnostics, fmt.Sprintf("invalid record at offset %d: %v", lineOffset, parseErr))
				}
			} else {
				batch.Events = append(batch.Events, events...)
				sequence += int64(len(events))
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
		SourceVersion: "claude-jsonl-v1",
		Offset:        offset,
		Fingerprint:   fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano()),
	}
	return batch, nil
}

type claudeEnvelope struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	SessionID string `json:"sessionId"`
	ParentID  string `json:"parentSessionId"`
	Message   struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func parseClaudeLine(line []byte, session provider.Session, sequence, offset int64) ([]provider.Event, error) {
	var env claudeEnvelope
	if err := json.Unmarshal(line, &env); err != nil {
		return nil, err
	}
	if env.Type != "user" && env.Type != "assistant" {
		return nil, nil
	}
	sessionID := env.SessionID
	if sessionID == "" {
		sessionID = session.ID
	}
	ts, _ := time.Parse(time.RFC3339Nano, env.Timestamp)
	blocks := decodeBlocks(env.Message.Content)
	var events []provider.Event
	for _, block := range blocks {
		switch block.Type {
		case "tool_use":
			args := map[string]any{}
			if len(block.Input) > 0 && string(block.Input) != "null" {
				if err := json.Unmarshal(block.Input, &args); err != nil {
					return nil, fmt.Errorf("tool input %s: %w", block.ID, err)
				}
			}
			name, namespace, category := normalizeToolName(block.Name)
			events = append(events, provider.Event{
				ID: makeEventID(sessionID, offset, "tool_call", block.ID), Provider: "claude",
				SessionID: sessionID, ParentSessionID: env.ParentID,
				Sequence: sequence + int64(len(events)), Timestamp: ts,
				Kind: provider.EventToolCall, ToolName: name, ToolNamespace: namespace,
				ToolCategory: category, CallID: block.ID, Arguments: args,
				SourceOffset: offset,
			})
		case "tool_result":
			preview := decodeBlockText(block.Content)
			status := "success"
			if block.IsError {
				status = "error"
			}
			events = append(events, provider.Event{
				ID: makeEventID(sessionID, offset, "tool_result", block.ToolUseID), Provider: "claude",
				SessionID: sessionID, ParentSessionID: env.ParentID,
				Sequence: sequence + int64(len(events)), Timestamp: ts,
				Kind: provider.EventToolResult, ParentCallID: block.ToolUseID,
				ResultPreview: preview, ResultHash: hashText(preview), Status: status,
				SourceOffset: offset,
			})
		}
	}
	return events, nil
}

func decodeBlocks(raw json.RawMessage) []contentBlock {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) == nil {
		return blocks
	}
	return nil
}

func decodeBlockText(raw json.RawMessage) string {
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
		return strings.Join(parts, " ")
	}
	return string(raw)
}

func normalizeToolName(raw string) (string, string, string) {
	parts := strings.Split(raw, "__")
	if len(parts) >= 3 && parts[0] == "mcp" {
		return strings.Join(parts[2:], "__"), parts[1], "mcp"
	}
	category := "other"
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "read"), strings.Contains(lower, "search"), strings.Contains(lower, "list"):
		category = "read"
	case strings.Contains(lower, "write"), strings.Contains(lower, "edit"), strings.Contains(lower, "create"), strings.Contains(lower, "delete"):
		category = "write"
	case strings.Contains(lower, "bash"), strings.Contains(lower, "shell"), strings.Contains(lower, "exec"):
		category = "command"
	case strings.Contains(lower, "web"), strings.Contains(lower, "http"), strings.Contains(lower, "fetch"):
		category = "network"
	}
	return raw, "", category
}

func makeEventID(sessionID string, offset int64, kind, callID string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%s", sessionID, offset, kind, callID)))
	return hex.EncodeToString(h[:12])
}

func hashText(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:8])
}
