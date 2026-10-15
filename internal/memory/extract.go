package memory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vibecockpit/internal/sanitize"
)

// MaxMessageBytes caps how much text we keep per message. Long
// agent runs can produce hundreds of KB of single-message content;
// the marginal search value past 64 KB is near zero.
const MaxMessageBytes = 64 * 1024

// MaxMessagesPerSession caps total rows per session so a runaway
// transcript doesn't blow up the index.
const MaxMessagesPerSession = 5000

// Message is one transcript entry. Index.PutSession writes one FTS row
// per Message; Index.Context fetches a ±N window around a hit.
type Message struct {
	Idx       int       // 0-based ordinal within the session
	Role      string    // "user" | "assistant"
	Timestamp time.Time // zero when not present in the source
	Content   string    // already-sanitized text
}

// ExtractMessages reads a session's transcript and returns it as a
// list of Messages. Tool-use and image blocks are skipped; secrets
// are scrubbed via internal/sanitize before the text reaches the index.
//
// For unknown formats ExtractMessages returns nil — callers should
// fall back to indexing a synthesized "summary + first prompt"
// pseudo-message rather than treating an empty result as an error.
func ExtractMessages(dataPath string) ([]Message, error) {
	if dataPath == "" {
		return nil, nil
	}
	fi, err := os.Stat(dataPath)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, nil
	}

	switch strings.ToLower(filepath.Ext(dataPath)) {
	case ".zstd":
		return extractDSHMessages(dataPath)
	case ".jsonl":
		return extractJSONLMessages(dataPath)
	case ".json":
		return extractClaudeDesktopWrapperMessages(dataPath)
	}
	return nil, nil
}

// extractJSONLMessages handles the Claude Code transcript format. Each
// line is a JSON object with `type` and `message.content` (string or
// content blocks). It also auto-detects two other formats and delegates:
//   - agy/Antigravity transcripts (keyed on `"source"` + `"step_index"`)
//   - Kimi Code wire.jsonl logs (keyed on `"type":"metadata"` + `"protocol_version"`)
func extractJSONLMessages(path string) ([]Message, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 8*1024*1024)

	if !scanner.Scan() {
		return nil, nil
	}
	first := scanner.Bytes()
	var header struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(first, &header) == nil && header.Type == "session" {
		if bytes.Contains(first, []byte(`"cwd"`)) && bytes.Contains(first, []byte(`"createdAt"`)) {
			return extractDSHMessages(path)
		}
		if bytes.Contains(first, []byte(`"cwd"`)) {
			return extractPiMessages(first, scanner), nil
		}
		return extractDSHMessages(path)
	}

	if bytes.Contains(first, []byte(`"source"`)) && bytes.Contains(first, []byte(`"step_index"`)) {
		return extractAgyMessages(first, scanner), nil
	}

	if bytes.Contains(first, []byte(`"type":"metadata"`)) && bytes.Contains(first, []byte(`"protocol_version"`)) {
		return extractKimiMessages(first, scanner), nil
	}

	return extractClaudeMessages(first, scanner), nil
}

// extractPiMessages reads Pi's JSONL entry stream. Pi records branched history
// in one append-only file, so retain message entries in file order for search.
func extractPiMessages(firstLine []byte, scanner *bufio.Scanner) []Message {
	var msgs []Message
	process := func(line []byte) {
		if len(msgs) >= MaxMessagesPerSession || !bytes.Contains(line, []byte(`"message"`)) {
			return
		}
		var entry struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Message   struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "message" {
			return
		}
		if entry.Message.Role != "user" && entry.Message.Role != "assistant" {
			return
		}
		text := decodeContent(entry.Message.Content)
		if text == "" {
			return
		}
		if len(text) > MaxMessageBytes {
			text = text[:MaxMessageBytes]
		}
		ts, _ := time.Parse(time.RFC3339Nano, entry.Timestamp)
		msgs = append(msgs, Message{Idx: len(msgs), Role: entry.Message.Role, Timestamp: ts, Content: sanitize.Text(text)})
	}
	process(firstLine)
	for scanner.Scan() {
		process(scanner.Bytes())
	}
	return msgs
}

func extractClaudeMessages(firstLine []byte, scanner *bufio.Scanner) []Message {
	var msgs []Message
	idx := 0

	process := func(line []byte) {
		if len(msgs) >= MaxMessagesPerSession {
			return
		}
		if !bytes.Contains(line, []byte(`"message"`)) {
			return
		}
		var entry struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Message   struct {
				Content json.RawMessage `json:"content"`
				Role    string          `json:"role"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &entry); err != nil {
			return
		}
		if entry.Type != "user" && entry.Type != "assistant" {
			return
		}
		text := decodeContent(entry.Message.Content)
		if text == "" {
			return
		}
		if len(text) > MaxMessageBytes {
			text = text[:MaxMessageBytes]
		}
		text = sanitize.Text(text)
		ts, _ := time.Parse(time.RFC3339, entry.Timestamp)
		msgs = append(msgs, Message{
			Idx:       idx,
			Role:      entry.Type,
			Timestamp: ts,
			Content:   text,
		})
		idx++
	}

	process(firstLine)
	for scanner.Scan() {
		process(scanner.Bytes())
	}
	return msgs
}

// extractAgyMessages handles the agy/Antigravity CLI transcript format.
// Each line has source (USER_EXPLICIT, MODEL, SYSTEM), type, and content.
func extractAgyMessages(firstLine []byte, scanner *bufio.Scanner) []Message {
	var msgs []Message
	idx := 0

	process := func(line []byte) {
		if len(msgs) >= MaxMessagesPerSession {
			return
		}
		var entry struct {
			Source    string `json:"source"`
			Type      string `json:"type"`
			Content   string `json:"content"`
			Thinking  string `json:"thinking"`
			CreatedAt string `json:"created_at"`
		}
		if err := json.Unmarshal(line, &entry); err != nil {
			return
		}
		var role, text string
		switch {
		case entry.Source == "USER_EXPLICIT" && entry.Type == "USER_INPUT":
			role = "user"
			text = entry.Content
			if i := strings.Index(text, "<USER_REQUEST>"); i >= 0 {
				text = text[i+len("<USER_REQUEST>"):]
			}
			if i := strings.Index(text, "</USER_REQUEST>"); i >= 0 {
				text = text[:i]
			}
		case entry.Source == "MODEL" && entry.Type == "PLANNER_RESPONSE":
			role = "assistant"
			text = entry.Content
			if text == "" {
				text = entry.Thinking
			}
		default:
			return
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if len(text) > MaxMessageBytes {
			text = text[:MaxMessageBytes]
		}
		text = sanitize.Text(text)
		ts, _ := time.Parse(time.RFC3339, entry.CreatedAt)
		msgs = append(msgs, Message{
			Idx:       idx,
			Role:      role,
			Timestamp: ts,
			Content:   text,
		})
		idx++
	}

	process(firstLine)
	for scanner.Scan() {
		process(scanner.Bytes())
	}
	return msgs
}

// extractKimiMessages handles the Kimi Code wire.jsonl event log. User
// text comes from context.append_message events; assistant replies from
// context.append_loop_event content.part entries of type "text". Think
// parts, tool calls/results, prompts (duplicated by append_message) and
// config/usage records are skipped. Timestamps are epoch milliseconds.
func extractKimiMessages(firstLine []byte, scanner *bufio.Scanner) []Message {
	var msgs []Message
	idx := 0

	msgTag := []byte(`"type":"context.append_message"`)
	partTag := []byte(`"content.part"`)

	process := func(line []byte) {
		if len(msgs) >= MaxMessagesPerSession {
			return
		}
		var role, text string
		var epochMs int64
		switch {
		case bytes.Contains(line, msgTag):
			var e struct {
				Message struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"message"`
				Time int64 `json:"time"`
			}
			if err := json.Unmarshal(line, &e); err != nil {
				return
			}
			if e.Message.Role != "user" && e.Message.Role != "assistant" {
				return
			}
			role = e.Message.Role
			text = decodeContent(e.Message.Content)
			epochMs = e.Time
		case bytes.Contains(line, partTag):
			var e struct {
				Event struct {
					Type string `json:"type"`
					Part struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"part"`
				} `json:"event"`
				Time int64 `json:"time"`
			}
			if err := json.Unmarshal(line, &e); err != nil {
				return
			}
			if e.Event.Type != "content.part" || e.Event.Part.Type != "text" {
				return
			}
			role = "assistant"
			text = e.Event.Part.Text
			epochMs = e.Time
		default:
			return
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if len(text) > MaxMessageBytes {
			text = text[:MaxMessageBytes]
		}
		text = sanitize.Text(text)
		var ts time.Time
		if epochMs != 0 {
			ts = time.UnixMilli(epochMs).UTC()
		}
		msgs = append(msgs, Message{
			Idx:       idx,
			Role:      role,
			Timestamp: ts,
			Content:   text,
		})
		idx++
	}

	process(firstLine)
	for scanner.Scan() {
		process(scanner.Bytes())
	}
	return msgs
}

//   - a bare string ("hello there")
//   - an array of content blocks ([{type:"text", text:"..."}, ...])
//
// Tool-use, image, and other non-text blocks are skipped.
func decodeContent(raw json.RawMessage) string {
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

// extractClaudeDesktopWrapperMessages reads a wrapper.json, finds the
// cliSessionId, then extracts messages from the matching JSONL.
func extractClaudeDesktopWrapperMessages(path string) ([]Message, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var w struct {
		CliSessionID string `json:"cliSessionId"`
		Cwd          string `json:"cwd"`
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, nil // not a wrapper we recognize; not an error
	}
	if w.CliSessionID == "" {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	projectDir := filepath.Join(home, ".claude", "projects", slugify(w.Cwd))
	jsonl := filepath.Join(projectDir, w.CliSessionID+".jsonl")
	if _, err := os.Stat(jsonl); err != nil {
		matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", w.CliSessionID+".jsonl"))
		if len(matches) == 0 {
			return nil, nil
		}
		jsonl = matches[0]
	}
	return extractJSONLMessages(jsonl)
}

func slugify(cwd string) string {
	if cwd == "" {
		return ""
	}
	return strings.ReplaceAll(cwd, "/", "-")
}

// SessionContent is what the indexer feeds to Index.PutSession. It's
// just enough provider-agnostic metadata that the FTS rows know what
// session they belong to.
type SessionContent struct {
	ID          string
	Provider    string
	ProjectName string
	ProjectPath string
	Model       string
	GitBranch   string
	Modified    time.Time
	Summary     string
	FirstPrompt string
	DataPath    string
}

// BuildSessionDoc walks a session and produces a SessionDoc ready for
// Index.PutSession. If extraction returns no messages we synthesize a
// single pseudo-message from summary+firstPrompt so the session is
// still findable by metadata terms.
func BuildSessionDoc(sc SessionContent) (SessionDoc, error) {
	msgs, err := ExtractMessages(sc.DataPath)
	if err != nil {
		return SessionDoc{}, err
	}
	if len(msgs) == 0 {
		fallback := strings.TrimSpace(sc.Summary + "\n" + sc.FirstPrompt)
		if fallback != "" {
			msgs = []Message{{
				Idx:     0,
				Role:    "user",
				Content: sanitize.Text(fallback),
			}}
		}
	}
	return SessionDoc{
		ID:          sc.ID,
		Provider:    sc.Provider,
		ProjectName: sc.ProjectName,
		ProjectPath: sc.ProjectPath,
		Model:       sc.Model,
		GitBranch:   sc.GitBranch,
		Modified:    sc.Modified,
		Summary:     sanitize.Text(sc.Summary),
		Messages:    msgs,
	}, nil
}
