package kimi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

// Kimi scans Kimi Code CLI sessions. Layout (honoring KIMI_CODE_HOME):
//
//	~/.kimi-code/
//	├── session_index.jsonl                    # {"sessionId","sessionDir","workDir"} per line
//	└── sessions/<workDirKey>/<sessionId>/
//	    ├── state.json                         # title, lastPrompt, createdAt, updatedAt, workDir
//	    └── agents/main/wire.jsonl             # full event log (prompts, llm.request, usage.record)
type Kimi struct {
	baseDir string
}

func New() *Kimi {
	if dir := os.Getenv("KIMI_CODE_HOME"); dir != "" {
		return &Kimi{baseDir: dir}
	}
	home, _ := os.UserHomeDir()
	return &Kimi{baseDir: filepath.Join(home, ".kimi-code")}
}

func (k *Kimi) Available() bool {
	_, err := os.Stat(filepath.Join(k.baseDir, "sessions"))
	return err == nil
}

func (k *Kimi) Name() string { return "kimi" }
func (k *Kimi) Icon() string { return "☾" }

func (k *Kimi) ResumeCommand(s provider.Session) (string, []string) {
	return "kimi", []string{"--session", s.ID}
}

func (k *Kimi) NewCommand(dir string) (string, []string) {
	return "kimi", nil
}

type indexEntry struct {
	SessionID  string `json:"sessionId"`
	SessionDir string `json:"sessionDir"`
	WorkDir    string `json:"workDir"`
}

type stateFile struct {
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	Title      string `json:"title"`
	LastPrompt string `json:"lastPrompt"`
	WorkDir    string `json:"workDir"`
}

func (k *Kimi) ScanSessions(_ context.Context) ([]provider.Session, error) {
	entries := k.loadIndex()
	if len(entries) == 0 {
		entries = k.walkSessionDirs()
	}

	var sessions []provider.Session
	for _, e := range entries {
		s, err := k.parseSession(e)
		if err != nil {
			continue
		}
		sessions = append(sessions, *s)
	}

	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].Modified.After(sessions[j].Modified)
	})
	return sessions, nil
}

func (k *Kimi) DeleteSession(sessionID string) error {
	for _, e := range k.loadIndex() {
		if e.SessionID != sessionID {
			continue
		}
		if err := os.RemoveAll(e.SessionDir); err != nil {
			return err
		}
		return k.removeFromIndex(sessionID)
	}
	return fmt.Errorf("session not found: %s", sessionID)
}

// loadIndex reads session_index.jsonl. Missing file is not an error —
// callers fall back to walking the sessions tree.
func (k *Kimi) loadIndex() []indexEntry {
	f, err := os.Open(filepath.Join(k.baseDir, "session_index.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()

	var entries []indexEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e indexEntry
		if json.Unmarshal(line, &e) == nil && e.SessionID != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

// walkSessionDirs discovers sessions without the index, e.g. when
// session_index.jsonl was deleted.
func (k *Kimi) walkSessionDirs() []indexEntry {
	buckets, err := os.ReadDir(filepath.Join(k.baseDir, "sessions"))
	if err != nil {
		return nil
	}
	var entries []indexEntry
	for _, b := range buckets {
		if !b.IsDir() {
			continue
		}
		bucketDir := filepath.Join(k.baseDir, "sessions", b.Name())
		dirs, err := os.ReadDir(bucketDir)
		if err != nil {
			continue
		}
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			entries = append(entries, indexEntry{
				SessionID:  d.Name(),
				SessionDir: filepath.Join(bucketDir, d.Name()),
			})
		}
	}
	return entries
}

func (k *Kimi) parseSession(e indexEntry) (*provider.Session, error) {
	if e.SessionDir == "" {
		return nil, fmt.Errorf("no session dir for %s", e.SessionID)
	}

	var st stateFile
	if data, err := os.ReadFile(filepath.Join(e.SessionDir, "state.json")); err == nil {
		_ = json.Unmarshal(data, &st)
	}

	wirePath := filepath.Join(e.SessionDir, "agents", "main", "wire.jsonl")
	stats := scanWire(wirePath)

	projectPath := e.WorkDir
	if projectPath == "" {
		projectPath = st.WorkDir
	}
	projectName := filepath.Base(projectPath)
	if projectPath == "" {
		projectName = "kimi-session"
	}

	created, _ := time.Parse(time.RFC3339Nano, st.CreatedAt)
	modified, _ := time.Parse(time.RFC3339Nano, st.UpdatedAt)
	if modified.IsZero() {
		if fi, err := os.Stat(wirePath); err == nil {
			modified = fi.ModTime()
		}
	}
	if created.IsZero() {
		created = modified
	}

	firstPrompt := stats.firstPrompt
	if firstPrompt == "" {
		firstPrompt = st.LastPrompt
	}

	return &provider.Session{
		ID:           e.SessionID,
		Provider:     "kimi",
		ProjectName:  projectName,
		ProjectPath:  projectPath,
		Summary:      st.Title,
		FirstPrompt:  firstPrompt,
		Model:        stats.model,
		MessageCount: stats.messageCount,
		Tokens:       stats.tokens,
		Created:      created,
		Modified:     modified,
		DataPath:     wirePath,
	}, nil
}

func (k *Kimi) removeFromIndex(sessionID string) error {
	indexPath := filepath.Join(k.baseDir, "session_index.jsonl")
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return nil // no index, nothing to scrub
	}
	var kept []byte
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e indexEntry
		if json.Unmarshal([]byte(line), &e) == nil && e.SessionID == sessionID {
			continue
		}
		kept = append(kept, line...)
		kept = append(kept, '\n')
	}
	return os.WriteFile(indexPath, kept, 0644)
}

type wireStats struct {
	model        string
	firstPrompt  string
	messageCount int
	tokens       provider.TokenUsage
}

// scanWire extracts model, token usage, message count and the first user
// prompt from a wire.jsonl event log. Relevant event types:
//
//	context.append_message     user/assistant messages with content blocks
//	context.append_loop_event  assistant replies as content.part{text|think}
//	llm.request                model + modelAlias per API call
//	usage.record               per-turn token usage (inputOther, output,
//	                           inputCacheRead, inputCacheCreation)
func scanWire(path string) wireStats {
	f, err := os.Open(path)
	if err != nil {
		return wireStats{}
	}
	defer f.Close()

	var stats wireStats
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 256*1024), 8*1024*1024)

	msgTag := []byte(`"type":"context.append_message"`)
	loopTag := []byte(`"type":"context.append_loop_event"`)
	reqTag := []byte(`"type":"llm.request"`)
	usageTag := []byte(`"type":"usage.record"`)

	for sc.Scan() {
		line := sc.Bytes()
		switch {
		case bytes.Contains(line, msgTag):
			var e struct {
				Message struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			if e.Message.Role != "user" && e.Message.Role != "assistant" {
				continue
			}
			stats.messageCount++
			if e.Message.Role == "user" && stats.firstPrompt == "" {
				stats.firstPrompt = decodeText(e.Message.Content)
			}
		case bytes.Contains(line, loopTag):
			if !bytes.Contains(line, []byte(`"content.part"`)) {
				continue
			}
			var e struct {
				Event struct {
					Type string `json:"type"`
					Part struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"part"`
				} `json:"event"`
			}
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			// Each text part is one visible assistant reply; think parts
			// and tool events don't count as messages.
			if e.Event.Type == "content.part" && e.Event.Part.Type == "text" && e.Event.Part.Text != "" {
				stats.messageCount++
			}
		case bytes.Contains(line, reqTag):
			var e struct {
				Model      string `json:"model"`
				ModelAlias string `json:"modelAlias"`
			}
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			if e.ModelAlias != "" {
				stats.model = e.ModelAlias
			} else if e.Model != "" {
				stats.model = e.Model
			}
		case bytes.Contains(line, usageTag):
			var e struct {
				Usage struct {
					InputOther         int64 `json:"inputOther"`
					Output             int64 `json:"output"`
					InputCacheRead     int64 `json:"inputCacheRead"`
					InputCacheCreation int64 `json:"inputCacheCreation"`
				} `json:"usage"`
			}
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			u := e.Usage
			stats.tokens.InputTokens += u.InputOther
			stats.tokens.OutputTokens += u.Output
			stats.tokens.CacheReadTokens += u.InputCacheRead
			stats.tokens.CacheWriteTokens += u.InputCacheCreation
			stats.tokens.TotalTokens += u.InputOther + u.Output + u.InputCacheRead + u.InputCacheCreation
		}
	}
	return stats
}

// decodeText handles content as a bare string or an array of blocks
// ([{type:"text", text:"..."}]), the same two shapes Claude uses.
func decodeText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err == nil {
		var b strings.Builder
		for _, blk := range blocks {
			if blk.Type == "text" && blk.Text != "" {
				if b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(blk.Text)
			}
		}
		return b.String()
	}
	return ""
}
