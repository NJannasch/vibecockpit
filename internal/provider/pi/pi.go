// Package pi discovers sessions written by pi-coding-agent.
package pi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vibecockpit/internal/provider"
)

// Pi scans Pi's native JSONL session files. PI_CODING_AGENT_DIR can override
// the default ~/.pi/agent directory.
type Pi struct {
	baseDir string
}

func New() *Pi {
	base := os.Getenv("PI_CODING_AGENT_DIR")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".pi", "agent")
	}
	return NewAt(base)
}

// NewAt creates a provider rooted at an explicit Pi agent directory.
func NewAt(baseDir string) *Pi {
	return &Pi{baseDir: baseDir}
}

func (p *Pi) Available() bool {
	info, err := os.Stat(filepath.Join(p.baseDir, "sessions"))
	return err == nil && info.IsDir()
}

func (p *Pi) Name() string { return "pi" }
func (p *Pi) Icon() string { return "π" }

// SessionRoot returns the directory scanned for Pi transcript files. The scan
// cache fingerprints transcript files beneath this root for change detection.
func (p *Pi) SessionRoot() string { return filepath.Join(p.baseDir, "sessions") }

func (p *Pi) ResumeCommand(s provider.Session) (string, []string) {
	return "pi", []string{"--session", s.DataPath}
}

func (p *Pi) NewCommand(_ string) (string, []string) {
	return "pi", nil
}

func (p *Pi) DeleteSession(_ string) error {
	return fmt.Errorf("Pi session integration is read-only; manage deletion in Pi")
}

type sessionHeader struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CWD       string `json:"cwd"`
	Timestamp string `json:"timestamp"`
}

type sessionEntry struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Name      string `json:"name"`
	Message   struct {
		Role     string          `json:"role"`
		Content  json.RawMessage `json:"content"`
		Provider string          `json:"provider"`
		Model    string          `json:"model"`
		Usage    struct {
			Input       int64 `json:"input"`
			Output      int64 `json:"output"`
			CacheRead   int64 `json:"cacheRead"`
			CacheWrite  int64 `json:"cacheWrite"`
			TotalTokens int64 `json:"totalTokens"`
		} `json:"usage"`
	} `json:"message"`
}

// activeSessions finds live Pi CLI processes and maps their working directory
// to a PID. Pi does not maintain a documented active-session PID marker, so
// active sessions are associated with the most recently modified file in cwd.
func activeSessions() map[string]int {
	result := make(map[string]int)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return result
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || !isPiProcess(cmdline) {
			continue
		}
		cwd, err := os.Readlink(filepath.Join("/proc", entry.Name(), "cwd"))
		if err != nil {
			continue
		}
		if err := syscall.Kill(pid, 0); err == nil {
			result[filepath.Clean(cwd)] = pid
		}
	}
	return result
}

func isPiProcess(cmdline []byte) bool {
	for _, arg := range strings.Split(string(cmdline), "\x00") {
		if filepath.Base(arg) == "pi" || strings.Contains(arg, "pi-coding-agent/dist/cli.js") {
			return true
		}
	}
	return false
}

func (p *Pi) ScanSessions(ctx context.Context) ([]provider.Session, error) {
	root := filepath.Join(p.baseDir, "sessions")
	active := activeSessions()
	projects, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var sessions []provider.Session
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return sessions, err
		}
		if !project.IsDir() {
			continue
		}
		projectDir := filepath.Join(root, project.Name())
		files, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".jsonl") {
				continue
			}
			path := filepath.Join(projectDir, file.Name())
			sess, err := scanSessionFile(path)
			if err != nil {
				continue
			}
			sessions = append(sessions, sess)
		}
	}
	for projectPath, pid := range active {
		mostRecent := -1
		for i := range sessions {
			if filepath.Clean(sessions[i].ProjectPath) == projectPath &&
				(mostRecent < 0 || sessions[i].Modified.After(sessions[mostRecent].Modified)) {
				mostRecent = i
			}
		}
		if mostRecent >= 0 {
			sessions[mostRecent].IsActive = true
			sessions[mostRecent].ActivePID = pid
		}
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Modified.After(sessions[j].Modified) })
	return sessions, nil
}

func scanSessionFile(path string) (provider.Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return provider.Session{}, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return provider.Session{}, err
	}
	session := provider.Session{
		Provider: "pi",
		DataPath: path,
		Modified: fi.ModTime(),
	}
	var header sessionHeader
	var firstPrompt string
	var lastUserPrompt string
	var lastAssistantText string
	var scanErr error

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if err := json.Unmarshal(line, &header); err == nil && header.Type == "session" && session.ID == "" {
			session.ID = header.ID
			session.ProjectPath = header.CWD
			if header.Timestamp != "" {
				session.Created, _ = time.Parse(time.RFC3339Nano, header.Timestamp)
			}
			continue
		}
		var entry sessionEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}
		if entry.Type == "session_info" && entry.Name != "" {
			session.Summary = entry.Name
		}
		if entry.Type != "message" {
			continue
		}
		if entry.Message.Role == "user" {
			text := contentText(entry.Message.Content)
			if text != "" {
				if firstPrompt == "" {
					firstPrompt = text
				}
				lastUserPrompt = text
			}
		}
		if entry.Message.Role == "assistant" {
			if entry.Message.Model != "" {
				session.Model = entry.Message.Model
				if entry.Message.Provider != "" {
					session.Model = entry.Message.Provider + "/" + entry.Message.Model
				}
			}
			usage := entry.Message.Usage
			session.Tokens.InputTokens += usage.Input
			session.Tokens.OutputTokens += usage.Output
			session.Tokens.CacheReadTokens += usage.CacheRead
			session.Tokens.CacheWriteTokens += usage.CacheWrite
			if usage.TotalTokens > 0 {
				session.Tokens.TotalTokens += usage.TotalTokens
			} else {
				session.Tokens.TotalTokens += usage.Input + usage.Output
			}
			text := contentText(entry.Message.Content)
			if text != "" {
				lastAssistantText = text
			}
		}
		if entry.Message.Role == "user" || entry.Message.Role == "assistant" {
			session.MessageCount++
		}
	}
	if err := sc.Err(); err != nil {
		scanErr = err
	}
	if scanErr != nil {
		return provider.Session{}, scanErr
	}
	if session.ID == "" {
		return provider.Session{}, fmt.Errorf("missing Pi session header")
	}
	if session.ProjectPath != "" {
		session.ProjectName = filepath.Base(session.ProjectPath)
	}
	session.FirstPrompt = firstPrompt
	if session.Summary == "" {
		session.Summary = lastUserPrompt
		if session.Summary == "" {
			session.Summary = lastAssistantText
		}
	}
	if session.Created.IsZero() {
		session.Created = fi.ModTime()
	}
	return session, nil
}

func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, block := range blocks {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			parts = append(parts, strings.TrimSpace(block.Text))
		}
	}
	return strings.Join(parts, " ")
}
