package web

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

type transcriptCacheProvider struct {
	root  string
	calls int
	count int
}

func (p *transcriptCacheProvider) Name() string        { return "pi" }
func (p *transcriptCacheProvider) Icon() string        { return "" }
func (p *transcriptCacheProvider) SessionRoot() string { return p.root }
func (p *transcriptCacheProvider) ScanSessions(context.Context) ([]provider.Session, error) {
	p.calls++
	return []provider.Session{{ID: "session-test", Provider: "pi", MessageCount: p.count}}, nil
}
func (p *transcriptCacheProvider) ResumeCommand(provider.Session) (string, []string) {
	return "", nil
}
func (p *transcriptCacheProvider) NewCommand(string) (string, []string) { return "", nil }
func (p *transcriptCacheProvider) DeleteSession(string) error           { return nil }

func cacheForTranscripts(t *testing.T) (*scanCache, *transcriptCacheProvider, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "custom-pi-home", "sessions")
	path := filepath.Join(root, "--project--", "session-test", "2026-10-12T15-12-10-396Z_session.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	p := &transcriptCacheProvider{root: root, count: 1}
	cache := newScanCache([]provider.Provider{p})
	cache.cachePath = filepath.Join(t.TempDir(), "sessions.json")
	return cache, p, path
}

func expireScanCache(cache *scanCache) {
	cache.lastScan = time.Now().Add(-11 * time.Second)
}

func TestScanCacheDetectsTranscriptAppend(t *testing.T) {
	cache, p, path := cacheForTranscripts(t)
	rootBefore, err := os.Stat(p.root)
	if err != nil {
		t.Fatal(err)
	}
	cache.getSessions(false)
	if err := os.WriteFile(path, []byte("original plus appended event"), 0600); err != nil {
		t.Fatal(err)
	}
	p.count = 2
	rootAfter, err := os.Stat(p.root)
	if err != nil {
		t.Fatal(err)
	}
	if !rootAfter.ModTime().Equal(rootBefore.ModTime()) {
		t.Fatal("test must change the transcript without changing its session root")
	}
	expireScanCache(cache)
	refreshed := make(chan []provider.Session, 1)
	cache.onRefresh = func(sessions []provider.Session) { refreshed <- sessions }
	sessions := cache.getSessions(false)
	if p.calls != 2 || len(sessions) != 1 || sessions[0].MessageCount != 2 {
		t.Fatalf("append did not refresh metadata: scans=%d sessions=%+v", p.calls, sessions)
	}
	select {
	case snapshot := <-refreshed:
		if snapshot[0].MessageCount != 2 {
			t.Fatalf("refresh callback saw stale metadata: %+v", snapshot)
		}
	case <-time.After(time.Second):
		t.Fatal("refresh callback was not invoked")
	}
	cache.getSessions(false)
	if p.calls != 2 {
		t.Fatal("ten-second throttle did not suppress a repeat scan")
	}
}

func TestScanCacheSkipsUnchangedTranscriptTree(t *testing.T) {
	cache, p, _ := cacheForTranscripts(t)
	cache.getSessions(false)
	expireScanCache(cache)
	cache.getSessions(false)
	if p.calls != 1 {
		t.Fatalf("unchanged transcript tree caused %d scans", p.calls)
	}
}

func TestScanCacheDetectsNestedTranscriptAddAndDelete(t *testing.T) {
	cache, p, path := cacheForTranscripts(t)
	cache.getSessions(false)
	newPath := filepath.Join(filepath.Dir(path), "2026-10-12T15-16-00-000Z_new-session.jsonl")
	if err := os.WriteFile(newPath, []byte("new generation"), 0600); err != nil {
		t.Fatal(err)
	}
	expireScanCache(cache)
	cache.getSessions(false)
	if p.calls != 2 {
		t.Fatalf("new transcript generation did not refresh: %d scans", p.calls)
	}
	if err := os.Remove(newPath); err != nil {
		t.Fatal(err)
	}
	expireScanCache(cache)
	cache.getSessions(false)
	if p.calls != 3 {
		t.Fatalf("deleted transcript did not refresh: %d scans", p.calls)
	}
	newSession := filepath.Join(p.root, "--project--", "session-new", "2026-10-12T15-17-00-000Z_session.jsonl")
	if err := os.Mkdir(filepath.Dir(newSession), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newSession, []byte("new session"), 0600); err != nil {
		t.Fatal(err)
	}
	expireScanCache(cache)
	cache.getSessions(false)
	if p.calls != 4 {
		t.Fatalf("new nested session did not refresh: %d scans", p.calls)
	}
}

func TestScanCacheDetectsTranscriptMtimeChange(t *testing.T) {
	cache, p, path := cacheForTranscripts(t)
	cache.getSessions(false)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	modified := info.ModTime().Add(time.Nanosecond)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	expireScanCache(cache)
	cache.getSessions(false)
	if p.calls != 2 {
		t.Fatalf("mtime-only transcript change did not refresh: %d scans", p.calls)
	}
}

func TestScanCachePersistsTranscriptStamps(t *testing.T) {
	cache, p, path := cacheForTranscripts(t)
	cache.getSessions(false)
	cold := newScanCache([]provider.Provider{p})
	cold.cachePath = cache.cachePath
	cold.getSessions(false)
	if p.calls != 1 {
		t.Fatalf("unchanged persisted stamp caused a cold scan: %d", p.calls)
	}
	if err := os.WriteFile(path, []byte("changed after previous process exited"), 0600); err != nil {
		t.Fatal(err)
	}
	cold = newScanCache([]provider.Provider{p})
	cold.cachePath = cache.cachePath
	cold.getSessions(false)
	if p.calls != 2 {
		t.Fatalf("changed persisted stamp did not cause a cold scan: %d", p.calls)
	}
	// Older cache files predate sourceStamps. They must not hide Pi sessions.
	cold.sourceStamps = nil
	cold.saveToDisk()
	cold = newScanCache([]provider.Provider{p})
	cold.cachePath = cache.cachePath
	cold.getSessions(false)
	if p.calls != 3 {
		t.Fatalf("missing persisted stamp did not force a scan: %d", p.calls)
	}
}

func TestCanonicalTranscriptNameAcceptsPiJSONL(t *testing.T) {
	for _, name := range []string{"2026-10-12T15-12-10-396Z_session.jsonl", "session.v4.jsonl.zstd"} {
		if !canonicalTranscriptName(name) {
			t.Errorf("canonicalTranscriptName(%q) = false", name)
		}
	}
	for _, name := range []string{"notes.txt", "session.vx.jsonl.zstd"} {
		if canonicalTranscriptName(name) {
			t.Errorf("canonicalTranscriptName(%q) = true", name)
		}
	}
}

func TestTranscriptStampIgnoresNoncanonicalFilesAndSymlinks(t *testing.T) {
	_, p, path := cacheForTranscripts(t)
	before, err := transcriptStamp(p.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"session.lock", "session.v4.jsonl.zstd.tmp", "session.vx.jsonl", "session.v.jsonl", "notes.txt"} {
		candidate := filepath.Join(filepath.Dir(path), name)
		if name == "notes.txt" {
			if err := os.Symlink(path, candidate); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(candidate, []byte("not a canonical transcript"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "linked-session")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "session.v4.jsonl"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(p.root, "--project--", "session-linked")); err != nil {
		t.Fatal(err)
	}
	after, err := transcriptStamp(p.root)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatal("noncanonical files or symlinks changed the transcript stamp")
	}
}

func TestScanCacheDetectsCustomRootChange(t *testing.T) {
	cache, p, _ := cacheForTranscripts(t)
	cache.getSessions(false)
	p.root = filepath.Join(t.TempDir(), "different-home", "sessions")
	expireScanCache(cache)
	cache.getSessions(false)
	if p.calls != 2 {
		t.Fatalf("changing the configured session root did not refresh: %d scans", p.calls)
	}
}
