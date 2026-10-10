package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/provider/dsh"
)

func TestDSHDiscoveryToSearchAndContext(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprint(compressed), func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "sessions", "lossy-bucket", "session-test")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			var lines []string
			add := func(v any) {
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				lines = append(lines, string(b))
			}
			add(map[string]any{"type": "session", "version": 4, "id": "session-test", "cwd": "/workspace/real-project", "createdAt": 1700000000000, "isSeeded": false, "delegationDepth": 0})
			event := func(seq int, kind string, data any, op any) {
				add(map[string]any{"type": kind, "seq": seq, "time": 1700000000100 + seq, "data": data, "surfaceOp": op})
			}
			content := func(s string) []any { return []any{map[string]any{"type": "text", "text": s}} }
			key := "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdef1234"
			event(0, "user/message", map[string]any{"source": map[string]any{"kind": "user"}, "content": content("Investigate hypervisor routing. Credential " + key)}, "append")
			event(1, "assistant/message", map[string]any{"message": map[string]any{"source": map[string]any{"kind": "model", "model": "Qwen.gguf"}, "content": []any{map[string]any{"type": "text", "text": "Check USB4 discovery."}, map[string]any{"type": "reasoning", "text": "hiddenreasoning"}}}, "usage": map[string]any{"inputTokens": 10, "outputTokens": 5, "totalTokens": 15}}, "append")
			event(2, "user/message", map[string]any{"source": map[string]any{"kind": "system"}, "content": content("injectedcontext")}, "append")
			event(3, "assistant/message", map[string]any{"message": map[string]any{"content": content("compactionreplacement")}}, map[string]any{"type": "replace", "index": 0})
			raw := []byte(strings.Join(lines, "\n") + "\n")
			name := "session.v4.jsonl"
			if compressed {
				enc, err := zstd.NewWriter(nil)
				if err != nil {
					t.Fatal(err)
				}
				raw = enc.EncodeAll(raw, nil)
				enc.Close()
				name += ".zstd"
			}
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			sessions, err := dsh.NewAt(root).ScanSessions(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(sessions) != 1 || sessions[0].ProjectPath != "/workspace/real-project" {
				t.Fatalf("discovery mismatch: %d", len(sessions))
			}
			s := sessions[0]
			doc, err := BuildSessionDoc(SessionContent{ID: s.ID, Provider: s.Provider, ProjectPath: s.ProjectPath, Modified: s.Modified, DataPath: s.DataPath})
			if err != nil {
				t.Fatal(err)
			}
			if len(doc.Messages) != 2 {
				t.Fatalf("unexpected transcript count %d", len(doc.Messages))
			}
			if strings.Contains(doc.Messages[0].Content, key) {
				t.Fatal("credential leaked to memory")
			}
			idx := newTestIndex(t)
			if _, err = idx.PutSession(doc); err != nil {
				t.Fatal(err)
			}
			hits, err := idx.Search("hypervisor", SearchOpts{Providers: []string{"dsh"}})
			if err != nil || len(hits) != 1 {
				t.Fatalf("search: %d hits, %v", len(hits), err)
			}
			window, err := idx.Context(s.ID, hits[0].MessageIdx, 1)
			if err != nil || len(window) != 2 {
				t.Fatalf("context: %d rows, %v", len(window), err)
			}
			for _, term := range []string{"hiddenreasoning", "injectedcontext", "compactionreplacement"} {
				hits, err = idx.Search(term, SearchOpts{})
				if err != nil || len(hits) != 0 {
					t.Fatalf("excluded content searchable: %s", term)
				}
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(raw) {
				t.Fatal("source log changed")
			}
		})
	}
}

func TestDSHExtractionRejectsFutureVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.v5.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session","version":5}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractMessages(path); err == nil {
		t.Fatal("future version silently accepted")
	}
}

var _ provider.Provider = (*dsh.DSH)(nil)
