package web

import (
	"testing"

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
	dm := &chat.Chat{Kind: "dm", AgentTools: []string{"kimi"}}
	if got := collaborationAgentTargets(dm, "hello", "", nil); len(got) != 1 || got[0] != "kimi" {
		t.Fatalf("DM activation=%v", got)
	}
}
