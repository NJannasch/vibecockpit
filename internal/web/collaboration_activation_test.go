package web

import (
	"testing"

	"vibecockpit/internal/behavior"
	"vibecockpit/internal/chat"
)

func TestCollaborationAgentTargets(t *testing.T) {
	base := &chat.Chat{Kind: "channel", AgentTools: []string{"claude", "codex"}, Messages: []chat.Message{{ID: "agent-msg", AuthorID: "agent:codex", AuthorKind: "agent", Tool: "codex"}}}
	if got := collaborationAgentTargets(base, "hello everyone", "", nil); len(got) != 0 {
		t.Fatalf("ordinary channel message activated agents: %v", got)
	}
	if got := collaborationAgentTargets(base, "@Claude please inspect", "", nil); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("mention activation=%v", got)
	}
	if got := collaborationAgentTargets(base, "please continue", "agent-msg", nil); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("reply activation=%v", got)
	}
	base.Watchers = []string{"codex"}
	if got := collaborationAgentTargets(base, "hello everyone", "", nil); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("watcher activation=%v", got)
	}
	base.WatcherEvents = []string{"reaction"}
	if got := collaborationAgentTargets(base, "hello everyone", "", nil); len(got) != 0 {
		t.Fatalf("message watcher filter ignored: %v", got)
	}
	base.WatcherEvents = []string{"message"}
	if got := collaborationAgentTargets(base, "hello everyone", "", nil); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("message watcher filter activation=%v", got)
	}
	dm := &chat.Chat{Kind: "dm", AgentTools: []string{"kimi"}}
	if got := collaborationAgentTargets(dm, "hello", "", nil); len(got) != 1 || got[0] != "kimi" {
		t.Fatalf("DM activation=%v", got)
	}
}
func TestFindingMatchesFacet(t *testing.T) {
	pathFinding := behavior.Finding{Evidence: map[string]any{"path": "~/.aws/credentials"}}
	if !findingMatchesFacet(pathFinding, "path", "~/.aws/credentials") {
		t.Fatal("expected sensitive path facet to match")
	}
	domainFinding := behavior.Finding{Evidence: map[string]any{"sourceDomains": []any{"api.example.net"}}}
	if !findingMatchesFacet(domainFinding, "domain", "API.EXAMPLE.NET") {
		t.Fatal("expected external domain facet to match")
	}
	if findingMatchesFacet(pathFinding, "domain", "api.example.net") {
		t.Fatal("path evidence should not match a domain facet")
	}
}
