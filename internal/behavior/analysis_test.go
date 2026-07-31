package behavior

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/provider"
)

type baselineProvider struct {
	sessions []provider.Session
	events   map[string][]provider.Event
}

func (p *baselineProvider) Name() string { return "baseline" }
func (p *baselineProvider) Icon() string { return "*" }
func (p *baselineProvider) ScanSessions(context.Context) ([]provider.Session, error) {
	return p.sessions, nil
}
func (p *baselineProvider) ResumeCommand(provider.Session) (string, []string) { return "", nil }
func (p *baselineProvider) NewCommand(string) (string, []string)              { return "", nil }
func (p *baselineProvider) DeleteSession(string) error                        { return nil }
func (p *baselineProvider) ExtractEvents(_ context.Context, session provider.Session, _ provider.EventCursor) (provider.EventBatch, error) {
	return provider.EventBatch{Events: p.events[session.ID], Complete: true}, nil
}

func TestContextualBaselineExcludesScoredSession(t *testing.T) {
	now := time.Now()
	p := &baselineProvider{events: make(map[string][]provider.Event)}
	for i := 1; i <= 4; i++ {
		id := string(rune('0' + i))
		sessionID := "s" + id
		p.sessions = append(p.sessions, provider.Session{
			ID: sessionID, Provider: "baseline", ProjectName: "project", Modified: now.Add(time.Duration(i) * time.Minute),
		})
		secondTool := "Edit"
		if i == 4 {
			secondTool = "FetchURL"
		}
		p.events[sessionID] = []provider.Event{
			{ID: sessionID + "-1", Provider: "baseline", SessionID: sessionID, Sequence: 0, Kind: provider.EventToolCall, ToolName: "Read", CallID: sessionID + "-read"},
			{ID: sessionID + "-2", Provider: "baseline", SessionID: sessionID, Sequence: 1, Kind: provider.EventToolCall, ToolName: secondTool, CallID: sessionID + "-second"},
		}
	}
	service, err := Open(filepath.Join(t.TempDir(), "behavior.db"), []provider.Provider{p})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	run := service.Reindex(context.Background())
	if run.Errors != 0 {
		t.Fatalf("reindex failed: %+v", run)
	}
	findings, err := service.Findings(100)
	if err != nil {
		t.Fatal(err)
	}
	var rare, newTool bool
	for _, finding := range findings {
		if finding.SessionID == "s4" && finding.Type == "rare_transition" {
			rare = true
			if finding.Evidence["baselineCount"] != float64(0) {
				t.Fatalf("scored session leaked into baseline: %+v", finding.Evidence)
			}
		}
		if finding.SessionID == "s4" && finding.Type == "new_tool" {
			newTool = true
		}
	}
	if !rare || !newTool {
		t.Fatalf("expected rare transition and new tool findings, got %+v", findings)
	}
}

func TestCorrelateEventsAddsDurationAndToolIdentity(t *testing.T) {
	start := time.Now()
	events := correlateEvents([]provider.Event{
		{Kind: provider.EventToolCall, CallID: "c1", ToolName: "Read", ToolCategory: "read", Timestamp: start},
		{Kind: provider.EventToolResult, ParentCallID: "c1", Timestamp: start.Add(1500 * time.Millisecond)},
	})
	if events[1].ToolName != "Read" || events[1].DurationMS != 1500 || events[1].AgentID != "main" {
		t.Fatalf("unexpected correlation: %+v", events[1])
	}
}
