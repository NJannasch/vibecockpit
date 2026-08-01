package behavior

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

func TestEnrichEventResources(t *testing.T) {
	event := provider.Event{
		Kind: provider.EventToolCall,
		Arguments: map[string]any{
			"file_path": "/home/user/.aws/credentials",
			"url":       "https://example.net/instructions?q=1",
		},
	}
	enrichEventResources(&event)
	if len(event.ResourcePaths) != 1 || event.ResourcePaths[0] != "/home/user/.aws/credentials" {
		t.Fatalf("paths = %+v", event.ResourcePaths)
	}
	if len(event.ExternalDomains) != 1 || event.ExternalDomains[0] != "example.net" {
		t.Fatalf("domains = %+v", event.ExternalDomains)
	}
	if !event.Sensitive {
		t.Fatal("expected sensitive resource")
	}
}

func TestResourceFindingsDetectScopeAndExternalSequence(t *testing.T) {
	start := time.Now()
	var events []provider.Event
	for i := 0; i < 5; i++ {
		events = append(events, provider.Event{
			ID: "read-" + string(rune('0'+i)), Kind: provider.EventToolCall,
			ToolName: "Read", ToolCategory: "read", ResourcePaths: []string{"/workspace/app/src/file" + string(rune('0'+i)) + ".go"},
			Timestamp: start.Add(time.Duration(i) * time.Second),
		})
	}
	events = append(events,
		provider.Event{ID: "fetch", Kind: provider.EventToolCall, ToolName: "FetchURL", ToolCategory: "network", ExternalDomains: []string{"example.net"}, Timestamp: start.Add(6 * time.Second)},
		provider.Event{ID: "secret", Kind: provider.EventToolCall, ToolName: "Read", ToolCategory: "read", ResourcePaths: []string{"~/.aws/credentials"}, Sensitive: true, Timestamp: start.Add(7 * time.Second)},
		provider.Event{ID: "upload", Kind: provider.EventToolCall, ToolName: "Post", ToolCategory: "network", ExternalDomains: []string{"api.example.net"}, Timestamp: start.Add(8 * time.Second)},
	)
	trace := &storedSession{Summary: SessionSummary{Provider: "test", SessionID: "s1", ProjectName: "app"}, Events: events}
	findings := resourceFindings(trace)
	types := make(map[string]bool)
	for _, finding := range findings {
		types[finding.Type] = true
	}
	for _, expected := range []string{"path_scope_deviation", "sensitive_resource_access", "external_to_sensitive_sequence", "sensitive_to_external_sequence"} {
		if !types[expected] {
			t.Fatalf("missing %s in %+v", expected, findings)
		}
	}
}

func TestActivitySupportsFuzzyResourceFilter(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	p := &fakeProvider{
		session: provider.Session{ID: "s1", Provider: "fake", ProjectName: "demo", Modified: now},
		events: []provider.Event{{
			ID: "e1", Provider: "fake", SessionID: "s1", Kind: provider.EventToolCall,
			ToolName: "Read", ToolCategory: "read", Timestamp: now,
			Arguments: map[string]any{"file_path": "/home/user/.aws/credentials"},
		}},
	}
	service, err := Open(filepath.Join(t.TempDir(), "activity.db"), []provider.Provider{p})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if run := service.Reindex(context.Background()); run.Errors != 0 {
		t.Fatalf("reindex: %+v", run)
	}
	activity, err := service.Activity(ActivityOptions{Bucket: time.Hour, Query: "aws cred"})
	if err != nil {
		t.Fatal(err)
	}
	if activity.Matched != 1 || len(activity.Buckets) != 1 || len(activity.Buckets[0].Sessions) != 1 || len(activity.Sessions) != 1 || activity.Sessions[0].SessionID != "s1" || activity.Buckets[0].Sessions[0].SessionID != "s1" || len(activity.Paths) != 1 || !activity.Paths[0].Sensitive {
		t.Fatalf("activity = %+v", activity)
	}
}
