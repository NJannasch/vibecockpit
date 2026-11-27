package scancache

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/costs"
	"vibecockpit/internal/provider"
)

// Cache caches scanned sessions in memory (10s TTL) and on disk
// (~/.config/vibecockpit/cache/sessions.json) with directory mtime and
// transcript-stamp invalidation. Safe for concurrent use by Web, MCP, and CLI.
type Cache struct {
	mu           sync.Mutex
	providers    []provider.Provider
	sessions     []provider.Session
	lastScan     time.Time
	dirModTimes  map[string]time.Time
	sourceStamps map[string]string
	cachePath    string

	// onRefresh fires after a real rescan completes (i.e. not when
	// returning the in-memory or on-disk cache). Used by the memory
	// indexer to keep FTS in sync with what the dashboard sees.
	onRefresh func([]provider.Session)
}

type cacheFile struct {
	Sessions     []provider.Session `json:"sessions"`
	DirModTimes  map[string]string  `json:"dirModTimes"`
	SourceStamps map[string]string  `json:"sourceStamps,omitempty"`
	CachedAt     string             `json:"cachedAt"`
}

// New creates a Cache backed by ~/.config/vibecockpit/cache/sessions.json.
func New(providers []provider.Provider) *Cache {
	home, _ := os.UserHomeDir()
	return &Cache{
		providers:    providers,
		dirModTimes:  make(map[string]time.Time),
		sourceStamps: make(map[string]string),
		cachePath:    filepath.Join(home, ".config", "vibecockpit", "cache", "sessions.json"),
	}
}

// NewWithSessions creates a pre-populated in-memory Cache (useful for tests).
func NewWithSessions(sessions []provider.Session, lastScan time.Time) *Cache {
	return &Cache{
		sessions:     sessions,
		lastScan:     lastScan,
		dirModTimes:  make(map[string]time.Time),
		sourceStamps: make(map[string]string),
	}
}

// SetCachePath overrides the on-disk cache file location.
func (sc *Cache) SetCachePath(path string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.cachePath = path
}

// SetOnRefresh registers a callback invoked asynchronously after a real rescan.
func (sc *Cache) SetOnRefresh(fn func([]provider.Session)) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.onRefresh = fn
}

// LoadCachedOnly returns sessions already in memory or in the on-disk cache
// file without triggering a live provider or remote SSH rescan.
func (sc *Cache) LoadCachedOnly() []provider.Session {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.sessions == nil {
		sc.loadFromDisk()
	}
	if len(sc.sessions) == 0 {
		return nil
	}
	return append([]provider.Session(nil), sc.sessions...)
}

// GetSessions returns cached sessions if fresh and unchanged on disk,
// otherwise rescans all providers concurrently and persists the cache.
func (sc *Cache) GetSessions(forceRefresh bool) []provider.Session {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	if !forceRefresh && sc.sessions != nil && time.Since(sc.lastScan) < 10*time.Second {
		return sc.sessions
	}

	if !forceRefresh && sc.sessions == nil {
		sc.loadFromDisk()
	}

	changed := forceRefresh || sc.sessions == nil
	// Record stamps before scanning, so an append during a scan remains visible
	// to the next refresh rather than being mistaken for indexed content.
	stamps := make(map[string]string)
	for _, p := range sc.providers {
		if source, ok := p.(interface{ SessionRoot() string }); ok {
			stamp, err := transcriptStamp(source.SessionRoot())
			if err != nil {
				changed = true
				continue
			}
			stamps[p.Name()] = stamp
			if previous, ok := sc.sourceStamps[p.Name()]; !ok || previous != stamp {
				changed = true
			}
		}
	}
	if !changed {
		for _, p := range sc.providers {
			if _, ok := stamps[p.Name()]; ok {
				continue
			}
			dir := providerDir(p.Name())
			if dir == "" {
				continue
			}
			info, err := os.Stat(dir)
			if err != nil {
				continue
			}
			prev, ok := sc.dirModTimes[dir]
			if !ok || info.ModTime().After(prev) {
				changed = true
				break
			}
		}
	}

	if !changed {
		sc.lastScan = time.Now()
		return sc.sessions
	}

	type providerScan struct {
		name     string
		sessions []provider.Session
		ok       bool
	}
	results := make([]providerScan, len(sc.providers))
	var wg sync.WaitGroup
	for i, p := range sc.providers {
		wg.Add(1)
		go func(idx int, prov provider.Provider) {
			defer wg.Done()
			sessions, err := prov.ScanSessions(context.Background())
			if err != nil {
				return
			}
			for j := range sessions {
				sessions[j].EstCostUSD = costs.EstimateCost(sessions[j].Model, sessions[j].Tokens)
			}
			results[idx] = providerScan{name: prov.Name(), sessions: sessions, ok: true}
		}(i, p)
	}
	wg.Wait()

	var all []provider.Session
	for _, r := range results {
		if !r.ok {
			continue
		}
		all = append(all, r.sessions...)
		if stamp, ok := stamps[r.name]; ok {
			sc.sourceStamps[r.name] = stamp
			continue
		}

		dir := providerDir(r.name)
		if dir != "" {
			if info, err := os.Stat(dir); err == nil {
				sc.dirModTimes[dir] = info.ModTime()
			}
		}
	}

	sort.Slice(all, func(i, j int) bool {
		return all[i].Modified.After(all[j].Modified)
	})

	sc.sessions = all
	sc.lastScan = time.Now()
	sc.saveToDisk()

	if sc.onRefresh != nil {
		// Snapshot before releasing the lock; callback runs synchronously
		// only if it's cheap. Memory indexing is wrapped in a goroutine
		// at the wiring site, so this stays fast.
		snap := append([]provider.Session(nil), sc.sessions...)
		go sc.onRefresh(snap)
	}
	return sc.sessions
}

func (sc *Cache) loadFromDisk() {
	if sc.cachePath == "" {
		return
	}
	data, err := os.ReadFile(sc.cachePath)
	if err != nil {
		return
	}
	var cf cacheFile
	if json.Unmarshal(data, &cf) != nil {
		return
	}
	cachedAt, err := time.Parse(time.RFC3339, cf.CachedAt)
	if err != nil || time.Since(cachedAt) > 24*time.Hour {
		return
	}
	sc.sessions = cf.Sessions
	sc.sourceStamps = cf.SourceStamps
	if sc.sourceStamps == nil {
		sc.sourceStamps = make(map[string]string)
	}
	sc.dirModTimes = make(map[string]time.Time)
	for k, v := range cf.DirModTimes {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			sc.dirModTimes[k] = t
		}
	}
	sc.lastScan = cachedAt
}

func (sc *Cache) saveToDisk() {
	if sc.cachePath == "" {
		return
	}
	modTimes := make(map[string]string)
	for k, v := range sc.dirModTimes {
		modTimes[k] = v.Format(time.RFC3339)
	}
	cf := cacheFile{
		Sessions:     sc.sessions,
		DirModTimes:  modTimes,
		SourceStamps: sc.sourceStamps,
		CachedAt:     time.Now().Format(time.RFC3339),
	}
	data, err := json.Marshal(cf)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(sc.cachePath), 0755)
	_ = os.WriteFile(sc.cachePath, data, 0644)
}

// transcriptStamp observes nested session files without opening or decoding
// their contents. WalkDir does not follow symlinks; checking the root separately
// also prevents a configured symlink from traversing outside the session tree.
func transcriptStamp(root string) (string, error) {
	root = filepath.Clean(root)
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "%s\x00", root)
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return fmt.Sprintf("%x", hash.Sum(nil)), nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("session root is not a directory: %s", root)
	}
	entries := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		entries++
		if entries > 100000 {
			return fmt.Errorf("session tree exceeds metadata scan limit")
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		depth := strings.Count(relative, string(filepath.Separator)) + 1
		if entry.IsDir() {
			if depth >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if depth != 3 || entry.Type()&os.ModeSymlink != 0 || !canonicalTranscriptName(entry.Name()) {
			return nil
		}
		fileInfo, err := entry.Info()
		if err != nil {
			return err
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}
		_, _ = fmt.Fprintf(hash, "%s\x00%d\x00%d\x00", relative, fileInfo.Size(), fileInfo.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func canonicalTranscriptName(name string) bool {
	if strings.HasSuffix(name, ".jsonl") {
		base := strings.TrimSuffix(name, ".jsonl")
		return strings.Contains(base, "_") && strings.Contains(base, "T")
	}
	if !strings.HasPrefix(name, "session.v") {
		return false
	}
	version := strings.TrimPrefix(name, "session.v")
	switch {
	case strings.HasSuffix(version, ".jsonl.zstd"):
		version = strings.TrimSuffix(version, ".jsonl.zstd")
	case strings.HasSuffix(version, ".jsonl"):
		version = strings.TrimSuffix(version, ".jsonl")
	default:
		return false
	}
	if version == "" {
		return false
	}
	for _, digit := range version {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func providerDir(name string) string {
	home, _ := os.UserHomeDir()
	switch name {
	case "claude":
		return filepath.Join(home, ".claude", "projects")
	case "codex":
		return filepath.Join(home, ".codex")
	case "copilot":
		return filepath.Join(home, ".config", "github-copilot")
	case "gemini":
		return filepath.Join(home, ".gemini")
	case "agy":
		return filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	case "opencode":
		return filepath.Join(home, ".opencode")
	case "cursor":
		return filepath.Join(home, ".cursor")
	case "pi":
		base := os.Getenv("PI_CODING_AGENT_DIR")
		if base == "" {
			base = filepath.Join(home, ".pi", "agent")
		}
		return filepath.Join(base, "sessions")
	default:
		return ""
	}
}
