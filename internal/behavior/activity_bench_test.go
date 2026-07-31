package behavior

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

func benchmarkActivityService(b *testing.B, count int) *Service {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "activity.db"), nil)
	if err != nil {
		b.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	base := time.Now().Add(-24 * time.Hour)
	for i := 0; i < count; i++ {
		event := provider.Event{
			ID: fmt.Sprintf("event-%d", i), Provider: "bench", SessionID: fmt.Sprintf("session-%d", i%100),
			Sequence: int64(i), Timestamp: base.Add(time.Duration(i%86400) * time.Second), Kind: provider.EventToolCall,
			ToolName: "Read", ToolCategory: "read", ResourcePaths: []string{fmt.Sprintf("/workspace/file-%d.go", i%1000)},
		}
		data, _ := json.Marshal(event)
		if _, err := tx.Exec("INSERT INTO behavior_events (id, provider, session_id, sequence, timestamp, kind, tool_name, status, parent_call_id, event_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", event.ID, event.Provider, event.SessionID, event.Sequence, event.Timestamp.Format(time.RFC3339Nano), event.Kind, event.ToolName, event.Status, event.ParentCallID, data); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	return s
}

func BenchmarkActivityQuery10K(b *testing.B) {
	s := benchmarkActivityService(b, 10_000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Activity(ActivityOptions{Bucket: time.Hour, Query: "workspace"}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkActivityQuery100K(b *testing.B) {
	s := benchmarkActivityService(b, 100_000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Activity(ActivityOptions{Bucket: time.Hour, Query: "workspace"}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkActivityQuery1M(b *testing.B) {
	s := benchmarkActivityService(b, 1_000_000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Activity(ActivityOptions{Bucket: time.Hour, Provider: "bench", Since: time.Now().Add(-time.Hour), Query: "workspace"}); err != nil {
			b.Fatal(err)
		}
	}
}
