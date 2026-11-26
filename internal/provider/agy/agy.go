package agy

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"vibecockpit/internal/provider"
)

type Agy struct {
	baseDir      string
	workspaceDir string
}

func New(workspaceDir string) *Agy {
	home, _ := os.UserHomeDir()
	return &Agy{
		baseDir:      filepath.Join(home, ".gemini", "antigravity-cli"),
		workspaceDir: workspaceDir,
	}
}

func Available() bool {
	home, _ := os.UserHomeDir()
	_, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli", "conversations"))
	return err == nil
}

func (a *Agy) Name() string { return "agy" }
func (a *Agy) Icon() string { return "◈" }

func (a *Agy) ResumeCommand(s provider.Session) (string, []string) {
	return "agy", []string{"--conversation", s.ID}
}

func (a *Agy) NewCommand(_ string) (string, []string) {
	return "agy", nil
}

func (a *Agy) DeleteSession(id string) error {
	convDir := filepath.Join(a.baseDir, "conversations")
	for _, ext := range []string{".pb", ".db", ".db-wal", ".db-shm"} {
		_ = os.Remove(filepath.Join(convDir, id+ext))
	}
	_ = os.RemoveAll(filepath.Join(a.baseDir, "brain", id))
	return nil
}

type convFile struct {
	id       string
	path     string
	modified time.Time
}

func (a *Agy) ScanSessions(_ context.Context) ([]provider.Session, error) {
	model := a.loadModel()
	history := a.loadHistory()
	summaries := a.loadSummaries()
	active := scanActivePIDs()

	convDir := filepath.Join(a.baseDir, "conversations")
	entries, err := os.ReadDir(convDir)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]convFile)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		var id string
		switch {
		case strings.HasSuffix(name, ".db"):
			id = strings.TrimSuffix(name, ".db")
		case strings.HasSuffix(name, ".pb"):
			id = strings.TrimSuffix(name, ".pb")
		default:
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		mod := info.ModTime()
		if strings.HasSuffix(name, ".db") {
			if walInfo, err := os.Stat(filepath.Join(convDir, name+"-wal")); err == nil && walInfo.ModTime().After(mod) {
				mod = walInfo.ModTime()
			}
		}
		path := filepath.Join(convDir, name)
		if prev, ok := byID[id]; ok {
			if mod.After(prev.modified) {
				prev.modified = mod
			}
			// Prefer .db over .pb as the primary conversation file.
			if strings.HasSuffix(name, ".db") {
				prev.path = path
			}
			byID[id] = prev
			continue
		}
		byID[id] = convFile{id: id, path: path, modified: mod}
	}

	sessions := make([]provider.Session, 0, len(byID))
	for _, cf := range byID {
		sessions = append(sessions, a.buildSession(cf, model, history, summaries[cf.id], active))
	}

	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].Modified.After(sessions[j].Modified)
	})
	return sessions, nil
}

type convMeta struct {
	workspace   string
	firstPrompt string
	created     time.Time
}

type historyEntry struct {
	Display        string `json:"display"`
	Timestamp      int64  `json:"timestamp"`
	Workspace      string `json:"workspace"`
	ConversationID string `json:"conversationId"`
	Type           string `json:"type"`
}

type summaryMeta struct {
	title                string
	preview              string
	workspace            string
	stepCount            int
	modified             time.Time
	status               string
	parentConversationID string
	clientUserAgent      string
}

type transcriptEntry struct {
	Source          string `json:"source"`
	Type            string `json:"type"`
	Content         string `json:"content"`
	CreatedAt       string `json:"created_at"`
	InputTokens     int64  `json:"input_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
	CacheReadTokens int64  `json:"cache_read_tokens"`
}

type brainMeta struct {
	Summary   string `json:"summary"`
	UpdatedAt string `json:"updatedAt"`
}

func (a *Agy) loadModel() string {
	data, err := os.ReadFile(filepath.Join(a.baseDir, "settings.json"))
	if err != nil {
		return "gemini"
	}
	var s struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(data, &s) == nil && s.Model != "" {
		return s.Model
	}
	return "gemini"
}

func (a *Agy) loadHistory() map[string]*convMeta {
	result := make(map[string]*convMeta)

	f, err := os.Open(filepath.Join(a.baseDir, "history.jsonl"))
	if err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 256*1024), 256*1024)

		var pending *historyEntry
		for scanner.Scan() {
			var entry historyEntry
			if json.Unmarshal(scanner.Bytes(), &entry) != nil {
				continue
			}
			if entry.ConversationID == "" {
				if entry.Type != "slash_command" {
					pending = &entry
				}
				continue
			}
			meta, ok := result[entry.ConversationID]
			if !ok {
				meta = &convMeta{
					workspace: entry.Workspace,
					created:   time.UnixMilli(entry.Timestamp),
				}
				result[entry.ConversationID] = meta
			}
			if meta.workspace == "" && entry.Workspace != "" {
				meta.workspace = entry.Workspace
			}
			if meta.firstPrompt == "" && entry.Type != "slash_command" {
				if pending != nil && pending.Workspace == entry.Workspace {
					meta.firstPrompt = truncate(pending.Display, 200)
					if pending.Timestamp > 0 {
						meta.created = time.UnixMilli(pending.Timestamp)
					}
				} else if entry.Display != "" {
					meta.firstPrompt = truncate(entry.Display, 200)
				}
			}
			pending = nil
		}
	}

	if data, err := os.ReadFile(filepath.Join(a.baseDir, "cache", "last_conversations.json")); err == nil {
		var lastConvs map[string]string
		if json.Unmarshal(data, &lastConvs) == nil {
			for workspace, convID := range lastConvs {
				if _, ok := result[convID]; !ok {
					result[convID] = &convMeta{workspace: workspace}
				}
			}
		}
	}

	return result
}

func (a *Agy) loadSummaries() map[string]*summaryMeta {
	result := make(map[string]*summaryMeta)
	dbPath := filepath.Join(a.baseDir, "conversation_summaries.db")
	if _, err := os.Stat(dbPath); err != nil {
		return result
	}

	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_busy_timeout=1000")
	if err != nil {
		return result
	}
	defer db.Close()

	hasExtendedCols := true
	rows, err := db.Query(`SELECT conversation_id, title, preview, step_count, last_modified_time, workspace_uris, status, parent_conversation_id, raw_summary FROM conversation_summaries`)
	if err != nil {
		hasExtendedCols = false
		rows, err = db.Query(`SELECT conversation_id, title, preview, step_count, last_modified_time, workspace_uris FROM conversation_summaries`)
		if err != nil {
			return result
		}
	}
	defer rows.Close()

	for rows.Next() {
		var id, title, preview, modStr, urisJSON, status, parentID string
		var stepCount int
		var rawSummary []byte
		if hasExtendedCols {
			if err := rows.Scan(&id, &title, &preview, &stepCount, &modStr, &urisJSON, &status, &parentID, &rawSummary); err != nil || id == "" {
				continue
			}
		} else {
			if err := rows.Scan(&id, &title, &preview, &stepCount, &modStr, &urisJSON); err != nil || id == "" {
				continue
			}
		}
		meta := &summaryMeta{
			title:                strings.TrimSpace(title),
			preview:              strings.TrimSpace(preview),
			stepCount:            stepCount,
			workspace:            parseFirstWorkspaceURI(urisJSON),
			modified:             parseSQLiteTime(modStr),
			status:               strings.TrimSpace(status),
			parentConversationID: strings.TrimSpace(parentID),
			clientUserAgent:      extractClientUserAgent(rawSummary),
		}
		result[id] = meta
	}
	return result
}

func extractClientUserAgent(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	const prefix = "Mozilla/"
	idx := strings.Index(string(raw), prefix)
	if idx < 0 {
		return ""
	}
	end := idx
	for end < len(raw) && end-idx < 256 {
		b := raw[end]
		if b < 0x20 || b > 0x7e {
			break
		}
		end++
	}
	ua := strings.TrimSpace(string(raw[idx:end]))
	if len(ua) <= len(prefix) {
		return ""
	}
	return ua
}

func parseFirstWorkspaceURI(urisJSON string) string {
	if urisJSON == "" {
		return ""
	}
	var uris []string
	if json.Unmarshal([]byte(urisJSON), &uris) != nil || len(uris) == 0 {
		return ""
	}
	raw := uris[0]
	if strings.HasPrefix(raw, "file://") {
		if u, err := url.Parse(raw); err == nil && u.Path != "" {
			return u.Path
		}
		return strings.TrimPrefix(raw, "file://")
	}
	return raw
}

func parseSQLiteTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "0001-") {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (a *Agy) buildSession(cf convFile, model string, history map[string]*convMeta, sm *summaryMeta, active map[string]int) provider.Session {
	id := cf.id
	modified := cf.modified
	created := modified

	var projectPath, firstPrompt, summary string
	var messageCount int
	var tokens provider.TokenUsage

	if meta, ok := history[id]; ok {
		projectPath = meta.workspace
		firstPrompt = meta.firstPrompt
		if !meta.created.IsZero() {
			created = meta.created
		}
	}

	if sm != nil {
		if projectPath == "" && sm.workspace != "" {
			projectPath = sm.workspace
		}
		if sm.modified.After(modified) {
			modified = sm.modified
		}
	}

	transcriptPath := filepath.Join(a.baseDir, "brain", id, ".system_generated", "logs", "transcript.jsonl")
	if tc := parseTranscript(transcriptPath); tc != nil {
		messageCount = tc.messageCount
		tokens = tc.tokens
		if firstPrompt == "" && tc.firstPrompt != "" {
			firstPrompt = tc.firstPrompt
		}
		if !tc.created.IsZero() && tc.created.Before(created) {
			created = tc.created
		}
	}

	brainDir := filepath.Join(a.baseDir, "brain", id)
	summary = loadBrainSummary(brainDir)
	if summary == "" && sm != nil {
		if sm.title != "" {
			summary = sm.title
		} else {
			summary = sm.preview
		}
	}

	if messageCount == 0 {
		if entries, err := os.ReadDir(brainDir); err == nil {
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "task.md.resolved.") {
					messageCount++
				}
			}
		}
	}
	if messageCount == 0 && sm != nil && sm.stepCount > 0 {
		messageCount = sm.stepCount
	}

	if projectPath == "" {
		projectPath = extractPathFromBrain(brainDir)
	}
	if projectPath == "" {
		projectPath = a.fuzzyMatchWorkspace(loadProjectName(brainDir))
	}

	projectName := filepath.Base(projectPath)
	if projectPath == "" {
		projectName = "agy-session"
	}

	var gitBranch string
	var isActive bool
	var activePID int

	if projectPath != "" {
		gitBranch = detectGitBranch(projectPath)
	}

	if pid, ok := active[id]; ok {
		isActive = true
		activePID = pid
	} else if sm != nil && sm.status == "CASCADE_RUN_STATUS_RUNNING" && time.Since(modified) <= 10*time.Minute {
		isActive = true
	}

	dataPath := transcriptPath
	if _, err := os.Stat(dataPath); err != nil {
		dataPath = cf.path
	}

	var clientUserAgent, parentSessionID string
	if sm != nil {
		clientUserAgent = sm.clientUserAgent
		parentSessionID = sm.parentConversationID
	}

	sessionModel := model
	if strings.HasSuffix(cf.path, ".db") {
		if m := extractSessionModel(cf.path); m != "" {
			sessionModel = m
		}
	}

	return provider.Session{
		ID:              id,
		Provider:        "agy",
		ProjectName:     projectName,
		ProjectPath:     projectPath,
		Summary:         truncate(summary, 200),
		FirstPrompt:     firstPrompt,
		Model:           sessionModel,
		GitBranch:       gitBranch,
		MessageCount:    messageCount,
		Tokens:          tokens,
		Created:         created,
		Modified:        modified,
		IsActive:        isActive,
		ActivePID:       activePID,
		ClientUserAgent: clientUserAgent,
		ParentSessionID: parentSessionID,
		DataPath:        dataPath,
	}
}

func extractSessionModel(dbPath string) string {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_busy_timeout=200")
	if err != nil {
		return ""
	}
	defer db.Close()

	var data []byte
	if err := db.QueryRow(`SELECT data FROM gen_metadata ORDER BY idx DESC LIMIT 1`).Scan(&data); err != nil || len(data) == 0 {
		return ""
	}
	return extractModelFromBlob(data)
}

func extractModelFromBlob(data []byte) string {
	prefixes := []string{"gemini-", "claude-", "gpt-", "o1-", "o3-", "o4-", "deepseek-", "kimi-"}
	s := string(data)
	for _, prefix := range prefixes {
		idx := strings.Index(s, prefix)
		if idx < 0 {
			continue
		}
		end := idx
		for end < len(data) && end-idx < 64 {
			b := data[end]
			if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '.' || b == '_' {
				end++
				continue
			}
			break
		}
		candidate := string(data[idx:end])
		if len(candidate) > len(prefix) {
			return candidate
		}
	}
	return ""
}

type transcriptInfo struct {
	messageCount int
	firstPrompt  string
	created      time.Time
	tokens       provider.TokenUsage
}

func parseTranscript(path string) *transcriptInfo {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	info := &transcriptInfo{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)

	for scanner.Scan() {
		var entry transcriptEntry
		if json.Unmarshal(scanner.Bytes(), &entry) != nil {
			continue
		}
		if entry.InputTokens > 0 || entry.OutputTokens > 0 || entry.CacheReadTokens > 0 {
			info.tokens.InputTokens += entry.InputTokens
			info.tokens.OutputTokens += entry.OutputTokens
			info.tokens.CacheReadTokens += entry.CacheReadTokens
			info.tokens.TotalTokens = info.tokens.InputTokens + info.tokens.OutputTokens + info.tokens.CacheReadTokens
		}
		if entry.Source == "USER_EXPLICIT" && entry.Type == "USER_INPUT" {
			info.messageCount++
			if info.firstPrompt == "" {
				content := entry.Content
				if idx := strings.Index(content, "<USER_REQUEST>"); idx >= 0 {
					content = content[idx+len("<USER_REQUEST>"):]
				}
				if idx := strings.Index(content, "</USER_REQUEST>"); idx >= 0 {
					content = content[:idx]
				}
				info.firstPrompt = truncate(strings.TrimSpace(content), 200)
			}
			if info.created.IsZero() && entry.CreatedAt != "" {
				if t, err := time.Parse(time.RFC3339, entry.CreatedAt); err == nil {
					info.created = t
				}
			}
		}
	}
	return info
}

func loadBrainSummary(brainDir string) string {
	for _, name := range []string{"walkthrough.md.metadata.json", "task.md.metadata.json", "implementation_plan.md.metadata.json"} {
		data, err := os.ReadFile(filepath.Join(brainDir, name))
		if err != nil {
			continue
		}
		var meta brainMeta
		if json.Unmarshal(data, &meta) == nil && meta.Summary != "" {
			return meta.Summary
		}
	}
	return ""
}

func loadProjectName(brainDir string) string {
	for _, name := range []string{"walkthrough.md", "task.md"} {
		data, err := os.ReadFile(filepath.Join(brainDir, name))
		if err != nil {
			continue
		}
		if title := extractTitle(string(data)); title != "" {
			return title
		}
	}
	return ""
}

//nolint:gosec // paths are extracted from local brain files, not external input
func extractPathFromBrain(brainDir string) string {
	files := []string{"walkthrough.md", "implementation_plan.md", "task.md"}
	if entries, err := os.ReadDir(brainDir); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".resolved") || strings.Contains(e.Name(), ".resolved.") {
				files = append(files, e.Name())
			}
		}
	}

	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(brainDir, name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			idx := strings.Index(line, "/home/")
			if idx < 0 {
				idx = strings.Index(line, "/Users/")
			}
			if idx < 0 {
				continue
			}
			path := line[idx:]
			for _, suffix := range []string{")", "]", "`", "\"", "'"} {
				if i := strings.Index(path, suffix); i > 0 {
					path = path[:i]
				}
			}
			if strings.Contains(path, "/.gemini/") {
				continue
			}
			dir := filepath.Dir(path)
			candidate := dir
			for candidate != "/" && candidate != "." {
				if _, err := os.Stat(filepath.Join(candidate, ".git")); err == nil {
					return candidate
				}
				candidate = filepath.Dir(candidate)
			}
			candidate = dir
			var found string
			for candidate != "/" && candidate != "." {
				if info, err := os.Stat(candidate); err == nil && info.IsDir() {
					for _, marker := range []string{"package.json", "go.mod", "Cargo.toml", "pyproject.toml", "Makefile"} {
						if _, err := os.Stat(filepath.Join(candidate, marker)); err == nil {
							found = candidate
						}
					}
				}
				candidate = filepath.Dir(candidate)
			}
			if found != "" {
				return found
			}
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return dir
			}
		}
	}
	return ""
}

func (a *Agy) fuzzyMatchWorkspace(projectName string) string {
	if projectName == "" || projectName == "agy-session" || a.workspaceDir == "" {
		return ""
	}

	keywords := tokenize(projectName)
	if len(keywords) == 0 {
		return ""
	}

	var bestMatch string
	bestScore := 0

	entries, err := os.ReadDir(a.workspaceDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		score := matchScore(keywords, tokenize(e.Name()))
		if score > bestScore {
			bestScore = score
			bestMatch = filepath.Join(a.workspaceDir, e.Name())
		}
	}

	if bestScore >= 2 || (bestScore == 1 && len(keywords) == 1) {
		return bestMatch
	}
	return ""
}

func tokenize(s string) []string {
	s = strings.ToLower(s)
	for _, c := range []string{"-", "_", ".", "(", ")", ",", ":", "!", "/"} {
		s = strings.ReplaceAll(s, c, " ")
	}
	var tokens []string
	for _, w := range strings.Fields(s) {
		if len(w) >= 3 {
			tokens = append(tokens, w)
		}
	}
	return tokens
}

func matchScore(projectKeywords, dirTokens []string) int {
	score := 0
	for _, kw := range projectKeywords {
		for _, dt := range dirTokens {
			if kw == dt {
				score += 3
			} else if strings.Contains(dt, kw) || strings.Contains(kw, dt) {
				score += 2
			}
		}
	}
	unmatched := len(dirTokens) - len(projectKeywords)
	if unmatched > 0 && score > 0 {
		score -= unmatched
	}
	return score
}

func extractTitle(md string) string {
	for _, line := range strings.SplitN(md, "\n", 5) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			title := strings.TrimPrefix(line, "# ")
			for _, suffix := range []string{" - Task Breakdown", " - Task List", " - Implementation Complete", " - Walkthrough", " Walkthrough"} {
				title = strings.TrimSuffix(title, suffix)
			}
			for _, prefix := range []string{"Walkthrough - ", "Walkthrough: "} {
				title = strings.TrimPrefix(title, prefix)
			}
			if len(title) > 100 {
				title = title[:100]
			}
			return title
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	if len(s) > max {
		s = s[:max-3] + "..."
	}
	return s
}

func detectGitBranch(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// scanActivePIDs finds running agy processes and maps conversation IDs to PIDs.
func scanActivePIDs() map[string]int {
	if runtime.GOOS == "darwin" {
		return scanActivePIDsPS()
	}
	result := make(map[string]int)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return result
	}
	for _, e := range entries {
		name := e.Name()
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		if err := syscall.Kill(pid, 0); err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + name + "/cmdline")
		if err != nil {
			continue
		}
		args := strings.Split(string(data), "\x00")
		if len(args) == 0 {
			continue
		}
		base := filepath.Base(args[0])
		if base != "agy" {
			continue
		}
		for i, arg := range args {
			if arg == "--conversation" && i+1 < len(args) {
				result[args[i+1]] = pid
				break
			}
		}
	}
	return result
}

func scanActivePIDsPS() map[string]int {
	result := make(map[string]int)
	out, err := exec.Command("ps", "-ax", "-o", "pid=,args=").Output()
	if err != nil {
		return result
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		if filepath.Base(fields[1]) != "agy" {
			continue
		}
		for i := 2; i+1 < len(fields); i++ {
			if fields[i] == "--conversation" {
				result[fields[i+1]] = pid
				break
			}
		}
	}
	return result
}
