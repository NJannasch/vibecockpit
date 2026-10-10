// Package dsh discovers DeepSeek Harness sessions from their authoritative logs.
// Projection caches and profile/credential files are deliberately not read.
package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"vibecockpit/internal/dshlog"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/sanitize"
)

type DSH struct{ baseDir string }

func New() *DSH {
	if root := os.Getenv("DSH_HOME"); strings.TrimSpace(root) != "" {
		return NewAt(root)
	}
	home, _ := os.UserHomeDir()
	return NewAt(filepath.Join(home, ".dsh"))
}

// NewAt supports an explicit Harness home, including mounted read-only exports.
func NewAt(root string) *DSH {
	if root == "~" || strings.HasPrefix(root, "~/") {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(root, "~"), "/"))
	}
	if absolute, err := filepath.Abs(root); err == nil {
		root = absolute
	}
	return &DSH{baseDir: root}
}
func (d *DSH) BaseDir() string     { return d.baseDir }
func (d *DSH) SessionRoot() string { return filepath.Join(d.baseDir, "sessions") }
func (d *DSH) Available() bool {
	info, err := os.Lstat(d.SessionRoot())
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
func (d *DSH) Name() string { return "dsh" }
func (d *DSH) Icon() string { return "◒" }

// Web has no direct session-resume CLI switch. Open its session selector in the
// session's workspace instead; the caller launches commands with ProjectPath as cwd.
func (d *DSH) ResumeCommand(_ provider.Session) (string, []string) {
	return launcher(), []string{"--profile", "web"}
}
func (d *DSH) NewCommand(_ string) (string, []string) {
	return launcher(), []string{"--profile", "web"}
}
func (d *DSH) DeleteSession(_ string) error {
	return fmt.Errorf("DeepSeek Harness session integration is read-only; manage deletion in Harness")
}

// launcher never invokes npx or a package installer. PATH and Vibecockpit's
// provider_paths override remain the preferred installation mechanisms. The
// fallback recognizes an already-installed npm CLI, matching this user's setup.
func launcher() string {
	if path, err := exec.LookPath("dsh"); err == nil {
		return path
	}
	home, _ := os.UserHomeDir()
	cache := os.Getenv("NPM_CONFIG_CACHE")
	if cache == "" {
		cache = filepath.Join(home, ".npm")
	}
	return cachedLauncher(cache)
}

func cachedLauncher(cache string) string {
	paths, _ := filepath.Glob(filepath.Join(cache, "_npx", "*", "node_modules", "@deepseek-ai", "dsh", "lib", "bin.js"))
	// Glob is lexically sorted: selection is deterministic and does not depend on
	// user session contents or arbitrary executables beneath DSH_HOME.
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(path)), "package.json"))
		if err != nil {
			continue
		}
		var pkg struct {
			Name string            `json:"name"`
			Bin  map[string]string `json:"bin"`
		}
		if json.Unmarshal(data, &pkg) == nil && pkg.Name == "@deepseek-ai/dsh" && pkg.Bin["dsh"] == "lib/bin.js" {
			return path
		}
	}
	return "dsh"
}

var canonicalLog = regexp.MustCompile(`^session\.v([1-9][0-9]*)\.jsonl(\.zstd)?$`)

// latestLog selects the highest numeric generation, even if the reader cannot
// understand it. Falling back to an older generation could index stale history.
func latestLog(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var chosen string
	var highest uint64
	for _, entry := range entries {
		match := canonicalLog.FindStringSubmatch(entry.Name())
		if match == nil || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		version, err := strconv.ParseUint(match[1], 10, 64)
		if err != nil {
			return "", fmt.Errorf("invalid log generation")
		}
		if version > highest || (version == highest && strings.HasSuffix(entry.Name(), ".zstd")) {
			highest, chosen = version, filepath.Join(dir, entry.Name())
		}
	}
	return chosen, nil
}

func (d *DSH) ScanSessions(ctx context.Context) ([]provider.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rootInfo, err := os.Lstat(d.SessionRoot())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("DSH sessions root is not a regular directory")
	}
	buckets, err := os.ReadDir(d.SessionRoot())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sessions []provider.Session
	for _, bucket := range buckets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !bucket.IsDir() || bucket.Type()&os.ModeSymlink != 0 {
			continue
		}
		dirs, err := os.ReadDir(filepath.Join(d.SessionRoot(), bucket.Name()))
		if err != nil {
			log.Printf("dsh: cannot read session bucket %q", bucket.Name())
			continue
		}
		for _, dir := range dirs {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !dir.IsDir() || dir.Type()&os.ModeSymlink != 0 || !strings.HasPrefix(dir.Name(), "session-") || dir.Name() == "session-" {
				continue
			}
			path, err := latestLog(filepath.Join(d.SessionRoot(), bucket.Name(), dir.Name()))
			if err != nil || path == "" {
				continue
			}
			s, err := parseSession(ctx, path)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				// Do not print decoder errors, which could contain private event data.
				log.Printf("dsh: skipping unreadable session log %q", path)
				continue
			}
			sessions = append(sessions, s)
		}
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].Modified.Equal(sessions[j].Modified) {
			return sessions[i].DataPath < sessions[j].DataPath
		}
		return sessions[i].Modified.After(sessions[j].Modified)
	})
	return sessions, nil
}

func parseSession(ctx context.Context, path string) (provider.Session, error) {
	match := canonicalLog.FindStringSubmatch(filepath.Base(path))
	if match == nil || match[1] != "4" {
		return provider.Session{}, fmt.Errorf("unsupported DSH session filename generation")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return provider.Session{}, fmt.Errorf("not a regular session log")
	}
	transcript, err := dshlog.Read(ctx, path)
	if err != nil {
		return provider.Session{}, err
	}
	s := provider.Session{ID: transcript.Header.ID, Provider: "dsh", ProjectPath: transcript.Header.Cwd, DataPath: path, Modified: info.ModTime()}
	if s.ID == "" {
		s.ID = strings.TrimPrefix(filepath.Base(filepath.Dir(path)), "session-")
	}
	s.ProjectName = filepath.Base(s.ProjectPath)
	if s.ProjectPath == "" {
		s.ProjectName = "dsh-session"
	}
	if transcript.Header.CreatedAt > 0 {
		s.Created = time.UnixMilli(transcript.Header.CreatedAt)
	} else {
		s.Created = s.Modified
	}
	for _, msg := range transcript.Messages() {
		s.MessageCount++
		if msg.Role == "user" && s.FirstPrompt == "" {
			s.FirstPrompt = msg.Text
		}
	}
	for _, event := range transcript.OwnEvents() {
		switch event.Type {
		case "session/title":
			var data struct {
				Title string `json:"title"`
			}
			if json.Unmarshal(event.Data, &data) == nil && data.Title != "" {
				s.Summary = data.Title
			}
		case "request/header":
			var data struct {
				Header struct {
					Config struct {
						Model string `json:"model"`
					} `json:"config"`
				} `json:"header"`
			}
			if json.Unmarshal(event.Data, &data) == nil && data.Header.Config.Model != "" {
				s.Model = data.Header.Config.Model
			}
		case "assistant/message":
			var surface string
			if json.Unmarshal(event.SurfaceOp, &surface) != nil || surface != "append" {
				continue
			}
			var data struct {
				Message struct {
					Source struct {
						Model string `json:"model"`
					} `json:"source"`
				} `json:"message"`
				Usage *struct {
					Input      int64  `json:"inputTokens"`
					Output     int64  `json:"outputTokens"`
					CacheRead  int64  `json:"cacheReadTokens"`
					CacheWrite int64  `json:"cacheWriteTokens"`
					Reasoning  int64  `json:"reasoningTokens"`
					Total      *int64 `json:"totalTokens"`
				} `json:"usage"`
			}
			if json.Unmarshal(event.Data, &data) != nil {
				continue
			}
			if data.Message.Source.Model != "" {
				s.Model = data.Message.Source.Model
			}
			if u := data.Usage; u != nil {
				s.Tokens.InputTokens += nonnegative(u.Input)
				s.Tokens.OutputTokens += nonnegative(u.Output)
				s.Tokens.CacheReadTokens += nonnegative(u.CacheRead)
				s.Tokens.CacheWriteTokens += nonnegative(u.CacheWrite)
				s.Tokens.ReasoningTokens += nonnegative(u.Reasoning)
				// Reasoning is already included in outputTokens in DSH's contract.
				total := nonnegative(u.Input) + nonnegative(u.Output) + nonnegative(u.CacheRead) + nonnegative(u.CacheWrite)
				if u.Total != nil && *u.Total >= 0 {
					total = *u.Total
				}
				s.Tokens.TotalTokens += total
			}
		}
	}
	if s.Summary == "" {
		runes := []rune(strings.Join(strings.Fields(s.FirstPrompt), " "))
		if len(runes) > 120 {
			runes = append(runes[:117], '.', '.', '.')
		}
		s.Summary = string(runes)
	}
	s.FirstPrompt = sanitize.Text(s.FirstPrompt)
	s.Summary = sanitize.Text(s.Summary)
	// session.lock is a persistent record, not proof of a live process.
	return s, nil
}

func nonnegative(n int64) int64 {
	if n < 0 {
		return 0
	}
	return n
}
