package dsh

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"vibecockpit/internal/provider"
)

func writeLog(t *testing.T, root, bucket, id, name string, records ...any) string {
	t.Helper()
	dir := filepath.Join(root, "sessions", bucket, "session-"+id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, record := range records {
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(b.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func header(id, cwd string) map[string]any {
	return map[string]any{"type": "session", "version": 4, "id": id, "cwd": cwd, "createdAt": int64(1700000000000), "isSeeded": false, "delegationDepth": 0}
}
func event(kind string, seq int, data any) map[string]any {
	return map[string]any{"type": kind, "seq": seq - 1, "time": int64(1700000000000) + int64(seq)*1000, "data": data, "surfaceOp": "append"}
}
func user(seq int, text string) map[string]any {
	return event("user/message", seq, map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "source": map[string]any{"kind": "user"}})
}
func assistant(seq int, model, text string, usage any) map[string]any {
	return event("assistant/message", seq, map[string]any{"message": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "source": map[string]any{"model": model}}, "usage": usage})
}

func TestDiscoveryUsesAuthoritativeMetadataWithoutProjectionCache(t *testing.T) {
	root := t.TempDir()
	path := writeLog(t, root, "--encoded-bucket--", "s1", "session.v4.jsonl", header("s1", "/real/workspace/project"),
		user(1, "First human prompt"), event("request/header", 2, map[string]any{"header": map[string]any{"config": map[string]any{"model": "initial-model"}}}),
		assistant(3, "qwen-local", "Answer", map[string]any{"inputTokens": 10, "outputTokens": 20, "cacheReadTokens": 30, "cacheWriteTokens": 40, "reasoningTokens": 7}),
		assistant(4, "qwen-final", "Done", map[string]any{"inputTokens": 1, "outputTokens": 2, "reasoningTokens": 1, "totalTokens": 3}),
		event("session/title", 5, map[string]any{"title": "Final title"}))
	modified := time.Unix(1800000000, 0)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	// Persistent lockfiles must not make a session look active.
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "session.lock"), []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
	s := sessions[0]
	if s.ID != "s1" || s.Provider != "dsh" || s.ProjectPath != "/real/workspace/project" || s.ProjectName != "project" || s.Summary != "Final title" || s.FirstPrompt != "First human prompt" || s.Model != "qwen-final" || s.MessageCount != 3 || s.IsActive {
		t.Fatalf("metadata=%+v", s)
	}
	if !s.Modified.Equal(modified) || !s.Created.Equal(time.UnixMilli(1700000000000)) || s.DataPath != path {
		t.Fatalf("timestamps/path=%+v", s)
	}
	want := provider.TokenUsage{InputTokens: 11, OutputTokens: 22, CacheReadTokens: 30, CacheWriteTokens: 40, ReasoningTokens: 8, TotalTokens: 103}
	if s.Tokens != want {
		t.Fatalf("usage=%+v want=%+v", s.Tokens, want)
	}
}

func TestNewestGenerationNumericAndNoFutureFallback(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "bucket", "good", "session.v4.jsonl", header("good", "/project"), user(1, "Keep me"))
	writeLog(t, root, "bucket", "future", "session.v4.jsonl", header("future", "/old"), user(1, "Stale"))
	future := header("future", "/future")
	future["version"] = 10
	path := writeLog(t, root, "bucket", "future", "session.v10.jsonl", future, user(1, "Future"))
	chosen, err := latestLog(filepath.Dir(path))
	if err != nil || chosen != path {
		t.Fatalf("chosen=%q err=%v", chosen, err)
	}
	writeLog(t, root, "bucket", "future", "session.v4.jsonl.tmp", header("future", "/temporary"))
	writeLog(t, root, "bucket", "corrupt", "session.v4.jsonl", map[string]any{"not": "header"})
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].ID != "good" {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
}

func TestFutureFilenameWithV4HeaderDoesNotFallBack(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "bucket", "future", "session.v4.jsonl", header("future", "/old"), user(1, "Stale"))
	writeLog(t, root, "bucket", "future", "session.v10.jsonl", header("future", "/unexpected"), user(1, "Unsupported filename generation"))
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 0 {
		t.Fatalf("future filename accepted or older generation indexed: count=%d err=%v", len(sessions), err)
	}
}

func TestDiscoverySkipsSymlinksAndUnexpectedLayouts(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	path := writeLog(t, outside, "bucket", "external", "session.v4.jsonl", header("external", "/outside"), user(1, "Outside"))
	if err := os.MkdirAll(filepath.Join(root, "sessions", "bucket", "session-link"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(root, "sessions", "bucket", "session-link", "session.v4.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "sessions", "bucket"), filepath.Join(root, "sessions", "linked-bucket")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(path), filepath.Join(root, "sessions", "bucket", "session-dirlink")); err != nil {
		t.Fatal(err)
	}
	writeLog(t, root, "bucket", "valid", "session.v4.jsonl", header("valid", "/real"), user(1, "Valid"))
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].ID != "valid" {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
}

func TestCustomHomeAvailabilityCancellationAndReadOnlyDelete(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DSH_HOME", root)
	d := New()
	if d.BaseDir() != root || d.SessionRoot() != filepath.Join(root, "sessions") || d.Available() {
		t.Fatalf("custom root/availability=%v", d)
	}
	path := writeLog(t, root, "bucket", "s1", "session.v4.jsonl", header("s1", "/project"), user(1, "Keep"))
	if !d.Available() {
		t.Fatal("sessions directory should be available")
	}
	before, _ := os.ReadFile(path)
	if err := d.DeleteSession("s1"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("delete=%v", err)
	}
	after, _ := os.ReadFile(path)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("DeleteSession changed authoritative data")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.ScanSessions(ctx); err != context.Canceled {
		t.Fatalf("cancellation=%v", err)
	}
	if sessions, err := NewAt(filepath.Join(root, "missing")).ScanSessions(context.Background()); err != nil || len(sessions) != 0 {
		t.Fatalf("missing root=%v %v", sessions, err)
	}
}

func TestLaunchUsesOnlyInstalledExecutable(t *testing.T) {
	cache := t.TempDir()
	packageDir := filepath.Join(cache, "_npx", "abc", "node_modules", "@deepseek-ai", "dsh")
	if err := os.MkdirAll(filepath.Join(packageDir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(packageDir, "lib", "bin.js")
	if err := os.WriteFile(bin, []byte("#!/usr/bin/env node\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, "package.json"), []byte(`{"name":"@deepseek-ai/dsh","bin":{"dsh":"lib/bin.js"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("NPM_CONFIG_CACHE", cache)
	d := NewAt(t.TempDir())
	newBin, newArgs := d.NewCommand("/project")
	resumeBin, resumeArgs := d.ResumeCommand(provider.Session{ID: "s1", ProjectPath: "/project"})
	if newBin != bin || resumeBin != bin || !reflect.DeepEqual(newArgs, []string{"--profile", "web"}) || !reflect.DeepEqual(newArgs, resumeArgs) {
		t.Fatalf("launch=%q %v resume=%q %v", newBin, newArgs, resumeBin, resumeArgs)
	}
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if got := cachedLauncher(cache); got != "dsh" {
		t.Fatalf("missing executable fallback=%q", got)
	}
}

func TestRequestModelAndSummaryFallback(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "bucket", "s1", "session.v4.jsonl", header("s1", "/project"), user(1, "First\n human prompt"), event("request/header", 2, map[string]any{"header": map[string]any{"config": map[string]any{"model": "route-only-model"}}}))
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
	if sessions[0].Model != "route-only-model" || sessions[0].Summary != "First human prompt" {
		t.Fatalf("metadata=%+v", sessions[0])
	}
}

func TestSeededLineageAndCompactionCopiesAreNotCountedTwice(t *testing.T) {
	root := t.TempDir()
	h := header("child", "/project")
	h["isSeeded"] = true
	h["parentSession"] = "parent"
	inherited := assistant(2, "ancestor-model", "Ancestor reply", map[string]any{"inputTokens": 900, "outputTokens": 800})
	copy := assistant(6, "old-model", "Compacted copy", map[string]any{"inputTokens": 50, "outputTokens": 60})
	copy["surfaceOp"] = map[string]any{"replace": []int{3, 4}}
	writeLog(t, root, "bucket", "child", "session.v4.jsonl", h, user(1, "Ancestor prompt"), inherited,
		event("session/end-seed", 3, map[string]any{"inherited": true}), user(4, "Own prompt"),
		assistant(5, "local-model", "Own reply", map[string]any{"inputTokens": 5, "outputTokens": 6}), copy)
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
	s := sessions[0]
	if s.FirstPrompt != "Own prompt" || s.MessageCount != 2 || s.Model != "local-model" || s.Tokens.InputTokens != 5 || s.Tokens.OutputTokens != 6 || s.Tokens.TotalTokens != 11 {
		t.Fatalf("own metadata=%+v", s)
	}
}

func TestCompressedCanonicalLogPreferredOverPlainCopy(t *testing.T) {
	root := t.TempDir()
	plain := writeLog(t, root, "bucket", "s1", "session.v4.jsonl", header("s1", "/old"), user(1, "Stale copy"))
	compressedSource := writeLog(t, root, "bucket", "s1", "session.v4.jsonl.source", header("s1", "/current"), user(1, "Current compressed"))
	data, err := os.ReadFile(compressedSource)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	compressed := encoder.EncodeAll(data, nil)
	encoder.Close()
	path := plain + ".zstd"
	if err := os.WriteFile(path, compressed, 0600); err != nil {
		t.Fatal(err)
	}
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
	if sessions[0].DataPath != path || sessions[0].ProjectPath != "/current" || sessions[0].FirstPrompt != "Current compressed" {
		t.Fatalf("canonical choice=%+v", sessions[0])
	}
}

func TestSessionMetadataRedactsCredentials(t *testing.T) {
	root := t.TempDir()
	secret := "ghp_" + strings.Repeat("a", 36)
	writeLog(t, root, "bucket", "s1", "session.v4.jsonl", header("s1", "/project"),
		user(1, "Please check "+secret), event("session/title", 2, map[string]any{"title": "Investigate " + secret}))
	sessions, err := NewAt(root).ScanSessions(context.Background())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions count=%d err=%v", len(sessions), err)
	}
	if strings.Contains(sessions[0].FirstPrompt, secret) || strings.Contains(sessions[0].Summary, secret) || !strings.Contains(sessions[0].FirstPrompt, "[REDACTED]") || !strings.Contains(sessions[0].Summary, "[REDACTED]") {
		t.Fatal("credentials were not redacted from session metadata")
	}
}
