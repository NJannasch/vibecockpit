package behavior

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

type fakeProvider struct {
	session provider.Session
	events  []provider.Event
}

func (p *fakeProvider) Name() string { return "fake" }
func (p *fakeProvider) Icon() string { return "*" }
func (p *fakeProvider) ScanSessions(context.Context) ([]provider.Session, error) {
	return []provider.Session{p.session}, nil
}
func (p *fakeProvider) ResumeCommand(provider.Session) (string, []string) { return "", nil }
func (p *fakeProvider) NewCommand(string) (string, []string)              { return "", nil }
func (p *fakeProvider) DeleteSession(string) error                        { return nil }
func (p *fakeProvider) ExtractEvents(context.Context, provider.Session, provider.EventCursor) (provider.EventBatch, error) {
	return provider.EventBatch{Events: p.events, Complete: true}, nil
}

func TestReindexIsIdempotentAndQueryable(t *testing.T) {
	p := &fakeProvider{
		session: provider.Session{ID: "s1", Provider: "fake", ProjectName: "demo", Modified: time.Now()},
		events: []provider.Event{
			{ID: "e1", Provider: "fake", SessionID: "s1", Sequence: 0, Kind: provider.EventToolCall, ToolName: "read_file"},
			{ID: "e2", Provider: "fake", SessionID: "s1", Sequence: 1, Kind: provider.EventToolResult, ParentCallID: "e1", Status: "success"},
		},
	}
	path := filepath.Join(t.TempDir(), "behavior.db")
	s, err := Open(path, []provider.Provider{p})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := s.Reindex(context.Background())
	second := s.Reindex(context.Background())
	if first.Events != 2 || second.Events != 0 || second.Skipped != 1 {
		t.Fatalf("unexpected reindex counts: first=%+v second=%+v", first, second)
	}
	summary, err := s.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if summary.Sessions != 1 || summary.ToolCalls != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	trace, err := s.Trace("fake", "s1")
	if err != nil || len(trace.Events) != 2 {
		t.Fatalf("unexpected trace: len=%d err=%v", len(trace.Events), err)
	}
	transitions, err := s.Transitions(10)
	if err != nil || len(transitions) == 0 || transitions[0].From != "START" {
		t.Fatalf("unexpected transitions: %+v err=%v", transitions, err)
	}
}
