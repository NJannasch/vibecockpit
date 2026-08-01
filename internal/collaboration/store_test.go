package collaboration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorePersistsConversationMessagesEventsAndSearch(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertAgentProfile(AgentProfile{ID: "claude-reviewer", Provider: "claude", Model: "sonnet", Available: true}); err != nil {
		t.Fatal(err)
	}
	c, created, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Incident room"}, []Membership{{ActorID: "local-user", Role: "owner"}, {ActorID: "agent-claude-reviewer", Role: "agent"}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Sequence == 0 || created.Kind != "conversation.created" {
		t.Fatalf("unexpected creation event: %+v", created)
	}
	message, event, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "Investigate the expired access key", Context: []ContextRef{{Kind: "inventory", EntityID: "current", Label: "Current inventory", Snapshot: "2 sensitive files"}}})
	if err != nil {
		t.Fatal(err)
	}
	if event.Sequence <= created.Sequence || message.ID == "" {
		t.Fatalf("message event did not advance sequence: %+v", event)
	}
	messages, err := s.ListMessages(c.ID, "local-user", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || len(messages[0].Context) != 1 || messages[0].Context[0].Snapshot != "2 sensitive files" {
		t.Fatalf("message projection lost context: %+v", messages)
	}
	hits, err := s.Search("local-user", "access", 20)
	if err != nil {
		t.Fatal(err)
		hits, err = s.Search("local-user", "expired-access.key?", 20)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 1 || hits[0].ID != message.ID {
			t.Fatalf("punctuation search missed message: %+v", hits)
		}
	}
	if len(hits) != 1 || hits[0].ID != message.ID {
		t.Fatalf("unexpected search hits: %+v", hits)
	}
	events, err := s.Replay(0, c.ID, "local-user", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].Kind != "message.created" {
		t.Fatalf("unexpected replay: %+v", events)
	}
	if _, err := s.ListMessages(c.ID, "someone-else", 20); err == nil {
		t.Fatal("expected membership check")
	}
}

func TestStoreDeduplicatesDMByMembership(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertAgentProfile(AgentProfile{ID: "codex", Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	members := []Membership{{ActorID: "local-user", Role: "owner"}, {ActorID: "agent-codex", Role: "agent"}}
	first, _, err := s.CreateConversation(Conversation{Kind: "dm", Name: "Codex"}, members)
	if err != nil {
		t.Fatal(err)
	}
	second, event, err := s.CreateConversation(Conversation{Kind: "dm", Name: "Codex again"}, []Membership{members[1], members[0]})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || event.Sequence != 0 {
		t.Fatalf("DM was not reused: first=%+v second=%+v event=%+v", first, second, event)
	}
	if _, _, err := s.GetConversation(first.ID, "unknown"); err == nil || errors.Is(err, nil) {
		t.Fatal("expected access denial for unknown actor")
	}
}

func TestStoreRecoversInFlightTurns(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertAgentProfile(AgentProfile{ID: "codex", Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.CreateConversation(Conversation{Kind: "dm", Name: "Recovery"}, []Membership{{ActorID: "local-user", Role: "owner"}, {ActorID: "agent-codex", Role: "bot"}})
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "continue"})
	if err != nil {
		t.Fatal(err)
	}
	turn, _, err := s.CreateTurn(Turn{ConversationID: c.ID, MessageID: m.ID, AgentID: "agent-codex", Provider: "codex", Project: "/work/project", SessionID: "session-1", CostUSD: 1.25, InputTokens: 120, OutputTokens: 45, CacheReadTokens: 30, TotalTokens: 195, Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	count, err := s.RecoverInFlightTurns()
	if err != nil || count != 1 {
		t.Fatalf("recovery count=%d err=%v", count, err)
	}
	turns, err := s.ListTurns(c.ID, "local-user")
	if err != nil || len(turns) != 1 || turns[0].Status != "interrupted" || turns[0].ID != turn.ID || turns[0].Project != "/work/project" || turns[0].SessionID != "session-1" || turns[0].CostUSD != 1.25 || turns[0].InputTokens != 120 || turns[0].OutputTokens != 45 || turns[0].CacheReadTokens != 30 || turns[0].TotalTokens != 195 {
		t.Fatalf("recovered turns=%+v err=%v", turns, err)
	}
}

func TestStoreThreadsAndReactions(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Threads"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "reply", ThreadID: root.ID, ReplyToID: root.ID}); err != nil {
		t.Fatal(err)
	}
	threads, err := s.ListThreads(c.ID, "local-user")
	if err != nil || len(threads) != 1 || threads[0].RootMessageID != root.ID || threads[0].ReplyCount != 1 {
		t.Fatalf("threads=%+v err=%v", threads, err)
	}
	if _, _, err := s.SetReaction(root.ID, "local-user", "like"); err != nil {
		t.Fatal(err)
	}
	messages, err := s.ListMessages(c.ID, "local-user", 20)
	if err != nil || len(messages) != 2 || len(messages[0].Reactions) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	if _, err := s.RemoveReaction(root.ID, "local-user", "like"); err != nil {
		t.Fatal(err)
	}
}

func TestStoreDraftReadStateAndUnreadCount(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Unread"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDraft(Draft{ConversationID: c.ID, ActorID: "local-user", Content: "continue this", ThreadID: "thread-1", Context: []ContextRef{{Kind: "session", EntityID: "s1", Label: "Session"}}}); err != nil {
		t.Fatal(err)
	}
	draft, err := s.GetDraft(c.ID, "local-user")
	if err != nil || draft.Content != "continue this" || len(draft.Context) != 1 {
		t.Fatalf("draft=%+v err=%v", draft, err)
	}
	message, event, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "new message"})
	if err != nil {
		t.Fatal(err)
	}
	conversations, err := s.ListConversations("local-user")
	if err != nil || len(conversations) != 1 || conversations[0].UnreadCount != 1 {
		t.Fatalf("conversations=%+v err=%v", conversations, err)
	}
	if err := s.MarkRead(ReadState{ConversationID: c.ID, ActorID: "local-user", LastSequence: event.Sequence, MessageID: message.ID}); err != nil {
		t.Fatal(err)
	}
	conversations, err = s.ListConversations("local-user")
	if err != nil || conversations[0].UnreadCount != 0 {
		t.Fatalf("read conversations=%+v err=%v", conversations, err)
	}
	state, err := s.GetReadState(c.ID, "local-user")
	if err != nil || state.LastSequence != event.Sequence || state.MessageID != message.ID {
		t.Fatalf("state=%+v err=%v", state, err)
	}
}

func TestStoreApprovalLifecycle(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Approval room"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "run the migration", Status: "waiting_approval"})
	if err != nil {
		t.Fatal(err)
	}
	approval, created, err := s.CreateApproval(Approval{ConversationID: c.ID, MessageID: m.ID, RequestedBy: "local-user", Capabilities: []string{"write", "github"}, Reason: "Apply the reviewed migration"})
	if err != nil || created.Kind != "approval.created" || approval.State != ApprovalPending {
		t.Fatalf("approval=%+v event=%+v err=%v", approval, created, err)
	}
	list, err := s.ListApprovals(c.ID, "local-user")
	if err != nil || len(list) != 1 || len(list[0].Capabilities) != 2 {
		t.Fatalf("approvals=%+v err=%v", list, err)
	}
	decided, event, err := s.DecideApproval(approval.ID, "local-user", ApprovalApproved)
	if err != nil || event.Kind != "approval.decided" || decided.State != ApprovalApproved {
		t.Fatalf("decided=%+v event=%+v err=%v", decided, event, err)
	}
	claimed, _, didClaim, err := s.ClaimApprovalResume(approval.ID, "local-user")
	if err != nil || !didClaim || claimed.ResumeState != ApprovalResumeStarting {
		t.Fatalf("claim=%+v didClaim=%v err=%v", claimed, didClaim, err)
	}
	if _, _, didClaim, err := s.ClaimApprovalResume(approval.ID, "local-user"); err != nil || didClaim {
		t.Fatalf("duplicate claim didClaim=%v err=%v", didClaim, err)
	}
	resumed, _, err := s.MarkApprovalResumed(approval.ID, "local-user", "turn-approved")
	if err != nil || resumed.ResumeState != ApprovalResumeResumed || resumed.ResumeTurnID != "turn-approved" {
		t.Fatalf("resumed=%+v err=%v", resumed, err)
	}
	message, err := s.GetMessage(m.ID, "local-user")
	if err != nil || message.Status != ApprovalApproved {
		t.Fatalf("message=%+v err=%v", message, err)
	}
	if _, _, err := s.DecideApproval(approval.ID, "local-user", ApprovalDenied); err == nil {
		t.Fatal("expected a second decision to be rejected")
	}
	if _, _, err := s.CreateApproval(Approval{ConversationID: c.ID, MessageID: m.ID, RequestedBy: "local-user", Capabilities: []string{"unknown"}}); err == nil {
		t.Fatal("expected unknown capability to be rejected")
	}
	m2, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "continue in this room", Status: "waiting_approval"})
	if err != nil {
		t.Fatal(err)
	}
	conversationApproval, _, err := s.CreateApproval(Approval{ConversationID: c.ID, MessageID: m2.ID, RequestedBy: "local-user", Capabilities: []string{"network"}})
	if err != nil {
		t.Fatal(err)
	}
	decidedConversation, grantEvent, err := s.DecideApproval(conversationApproval.ID, "local-user", ApprovalApproved, ApprovalScopeConversation)
	if err != nil || decidedConversation.Scope != ApprovalScopeConversation || grantEvent.Kind != "approval.decided" {
		t.Fatalf("conversation approval=%+v event=%+v err=%v", decidedConversation, grantEvent, err)
	}
	grants, err := s.ListApprovalGrants(c.ID, "local-user")
	if err != nil || len(grants) != 1 || grants[0].Capabilities[0] != "network" {
		t.Fatalf("grants=%+v err=%v", grants, err)
	}
	active, err := s.ActiveApprovalCapabilities(c.ID, "local-user", []string{"network", "write"})
	if err != nil || len(active) != 1 || active[0] != "network" {
		t.Fatalf("active=%+v err=%v", active, err)
	}
	if _, err := s.RevokeApprovalGrant(grants[0].ID, "local-user"); err != nil {
		t.Fatal(err)
	}
	active, err = s.ActiveApprovalCapabilities(c.ID, "local-user", []string{"network"})
	if err != nil || len(active) != 0 {
		t.Fatalf("revoked active=%+v err=%v", active, err)
	}
	// Conversation grants are bound to the exact execution profile that was approved.
	m3, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "run the scoped action", Status: "waiting_approval"})
	if err != nil {
		t.Fatal(err)
	}
	keyA := ApprovalActionKey("claude", "sonnet", []string{"vibecockpit"}, []string{"claude"}, "session-a", []ContextRef{{Kind: "session", EntityID: "s-1"}})
	keyB := ApprovalActionKey("codex", "o3", []string{"vibecockpit"}, []string{"codex"}, "session-b", []ContextRef{{Kind: "session", EntityID: "s-2"}})
	scoped, _, err := s.CreateApproval(Approval{ConversationID: c.ID, MessageID: m3.ID, RequestedBy: "local-user", Capabilities: []string{"network"}, ActionKey: keyA})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.DecideApproval(scoped.ID, "local-user", ApprovalApproved, ApprovalScopeConversation); err != nil {
		t.Fatal(err)
	}
	active, err = s.ActiveApprovalCapabilities(c.ID, "local-user", []string{"network"}, keyA)
	if err != nil || len(active) != 1 || active[0] != "network" {
		t.Fatalf("exact action should match: active=%+v err=%v", active, err)
	}
	active, err = s.ActiveApprovalCapabilities(c.ID, "local-user", []string{"network"}, keyB)
	if err != nil || len(active) != 0 {
		t.Fatalf("different action must not match: active=%+v err=%v", active, err)
	}
}

func TestStoreContextManifestRedactsAndPersists(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Context", Project: "/work/project", Host: "local"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "inspect this", Context: []ContextRef{{Kind: "inventory", EntityID: "tools", Label: "Inventory", Snapshot: "api_key=super-secret"}}})
	if err != nil {
		t.Fatal(err)
	}
	manifest := BuildContextManifest(c, m, "turn-1")
	if len(manifest.Items) != 3 || !strings.Contains(manifest.Items[2].Snapshot, "[redacted]") || !manifest.Items[2].Sensitive {
		t.Fatalf("manifest did not redact context: %+v", manifest)
	}
	stored, event, err := s.CreateContextManifest(manifest)
	if err != nil || event.Kind != "context.manifest.created" || stored.TurnID != "turn-1" {
		t.Fatalf("stored=%+v event=%+v err=%v", stored, event, err)
	}
	list, err := s.ListContextManifests(c.ID, "local-user")
	if err != nil || len(list) != 1 || len(list[0].Items) != 3 {
		t.Fatalf("manifests=%+v err=%v", list, err)
	}
	backlinks, err := s.ListContextBacklinks("inventory", "tools", "local-user", 10)
	if err != nil || len(backlinks) != 1 || backlinks[0].MessageID != m.ID || backlinks[0].TurnID != "turn-1" {
		t.Fatalf("backlinks=%+v err=%v", backlinks, err)
	}
}

func TestContextManifestPreservesResolutionStatus(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _, err := s.CreateConversation(Conversation{Kind: "dm", Name: "Context"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := s.AddMessage(Message{
		ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "review this",
		Context: []ContextRef{{Kind: "session", EntityID: "gone", Label: "Old session", Resolved: true, Authorized: false, Reason: "reference is stale"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := s.GetMessage(m.ID, "local-user")
	if err != nil || len(reloaded.Context) != 1 || !reloaded.Context[0].Resolved || reloaded.Context[0].Authorized {
		t.Fatalf("context resolution did not survive reload: %+v err=%v", reloaded.Context, err)
	}
	manifest := BuildContextManifest(c, reloaded, "turn-1")
	if len(manifest.Items) != 2 || manifest.Items[1].Authorized || manifest.Items[1].Reason != "reference is stale" {
		t.Fatalf("manifest lost resolution status: %+v", manifest)
	}
}

func TestStoreMembershipChangesAreTransactional(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnsureActor(Actor{ID: "agent-codex", Kind: "agent", Name: "Codex"}); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Agents"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	member, event, err := s.AddMember(c.ID, "local-user", "agent-codex", "bot")
	if err != nil || member.Role != "bot" || event.Kind != "membership.added" {
		t.Fatalf("member=%+v event=%+v err=%v", member, event, err)
	}
	if _, _, err := s.AddMember(c.ID, "local-user", "agent-codex", "bot"); err == nil {
		t.Fatal("expected duplicate membership to fail")
	}
	if _, event, err := s.RemoveMember(c.ID, "local-user", "agent-codex"); err != nil || event.Kind != "membership.removed" {
		t.Fatalf("remove event=%+v err=%v", event, err)
	}
	_, members, err := s.GetConversation(c.ID, "local-user")
	if err != nil || len(members) != 1 || members[0].ActorID != "local-user" {
		t.Fatalf("members after removal=%+v err=%v", members, err)
	}
}

func TestStoreMessageLifecycle(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnsureActor(Actor{ID: "agent-reviewer", Kind: "agent", Name: "Reviewer"}); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Lifecycle"}, []Membership{{ActorID: "local-user", Role: "owner"}, {ActorID: "agent-reviewer", Role: "bot"}})
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := s.AddMessage(Message{ConversationID: c.ID, ActorID: "local-user", ActorKind: "human", Content: "old access key"})
	if err != nil {
		t.Fatal(err)
	}
	updated, edited, err := s.EditMessage(m.ID, "local-user", "new access key")
	if err != nil || edited.Kind != "message.edited" || updated.Content != "new access key" || updated.EditedAt == "" {
		t.Fatalf("updated=%+v event=%+v err=%v", updated, edited, err)
	}
	revisions, err := s.ListMessageRevisions(m.ID, "local-user")
	if err != nil || len(revisions) != 1 || revisions[0].Content != "old access key" || revisions[0].Kind != "edit" {
		t.Fatalf("revisions after edit=%+v err=%v", revisions, err)
	}
	if hits, err := s.Search("local-user", "old", 20); err != nil || len(hits) != 0 {
		t.Fatalf("old content remained searchable: hits=%+v err=%v", hits, err)
	}
	deleted, deletedEvent, err := s.DeleteMessage(m.ID, "local-user")
	if err != nil || deletedEvent.Kind != "message.deleted" || deleted.Status != "deleted" || deleted.DeletedAt == "" {
		t.Fatalf("deleted=%+v event=%+v err=%v", deleted, deletedEvent, err)
	}
	revisions, err = s.ListMessageRevisions(m.ID, "local-user")
	if err != nil || len(revisions) != 2 || revisions[1].Content != "new access key" || revisions[1].Kind != "delete" {
		t.Fatalf("revisions after delete=%+v err=%v", revisions, err)
	}
	if _, _, err := s.EditMessage(m.ID, "local-user", "resurrect"); err == nil {
		t.Fatal("expected deleted message to be immutable")
	}
	if _, _, err := s.EditMessage(m.ID, "agent-reviewer", "unauthorized"); err == nil {
		t.Fatal("expected bot member without admin role to be unauthorized")
	}
}

func TestNormalizeContextRefsBoundsAndRedacts(t *testing.T) {
	refs, err := NormalizeContextRefs([]ContextRef{{
		Kind: " Sensitive_Resource ", EntityID: " .env ", Label: "Credentials", Route: "/inventory", Snapshot: "api_key=super-secret",
	}})
	if err != nil || len(refs) != 1 {
		t.Fatalf("refs=%+v err=%v", refs, err)
	}
	if refs[0].Kind != "sensitive_resource" || !strings.Contains(refs[0].Snapshot, "[redacted]") {
		t.Fatalf("normalization did not redact or normalize: %+v", refs[0])
	}
	if !ContextRequiresSensitiveApproval(refs) {
		t.Fatal("sensitive context should require approval")
	}
	if _, err := NormalizeContextRefs([]ContextRef{{Snapshot: "no label"}}); err == nil {
		t.Fatal("expected an unlabeled context reference to be rejected")
	}
	tooMany := make([]ContextRef, 33)
	for i := range tooMany {
		tooMany[i] = ContextRef{Kind: "session", EntityID: "s", Label: "session"}
	}
	if _, err := NormalizeContextRefs(tooMany); err == nil {
		t.Fatal("expected too many context references to be rejected")
		for _, route := range []string{"https://example.com", "//example.com", "/chat\nX-Injected: yes"} {
			if _, err := NormalizeContextRefs([]ContextRef{{Kind: "session", EntityID: "s", Label: "session", Route: route}}); err == nil {
				t.Fatalf("expected unsafe route %q to be rejected", route)
			}
		}
	}
}

func TestOpenConversationVisibilityAndJoin(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnsureActor(Actor{ID: "guest", Kind: "human", Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	open, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Public", Visibility: "open"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	private, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Private", Visibility: "private"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.ListOpenConversations("guest")
	if err != nil || len(found) != 1 || found[0].ID != open.ID || found[0].Visibility != "open" {
		t.Fatalf("discoverable=%+v err=%v", found, err)
	}
	member, event, err := s.JoinConversation(open.ID, "guest")
	if err != nil || event.Kind != "membership.joined" || member.Role != "member" {
		t.Fatalf("member=%+v event=%+v err=%v", member, event, err)
	}
	if found, err := s.ListOpenConversations("guest"); err != nil || len(found) != 0 {
		t.Fatalf("joined channel remained discoverable: %+v err=%v", found, err)
	}
	if _, _, err := s.JoinConversation(private.ID, "guest"); err == nil {
		t.Fatal("private channel should not be joinable")
	}
}

func TestArtifactsPersistAndDeduplicate(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	conversation, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Artifacts"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	message, _, err := s.AddMessage(Message{ConversationID: conversation.ID, ActorID: "local-user", ActorKind: "human", Content: "inspect"})
	if err != nil {
		t.Fatal(err)
	}
	first, event, err := s.CreateArtifact(Artifact{ConversationID: conversation.ID, MessageID: message.ID, Kind: "terminal", Title: "Shell session", EntityID: "term-1", Route: "/terminal?session=term-1", Summary: "active"}, "local-user")
	if err != nil {
		t.Fatal(err)
	}
	if event.Kind != "artifact.created" || first.ID == "" {
		t.Fatalf("unexpected artifact event: %+v %+v", first, event)
	}
	second, duplicateEvent, err := s.CreateArtifact(Artifact{ConversationID: conversation.ID, MessageID: message.ID, Kind: "terminal", Title: "Shell session", EntityID: "term-1", Route: "/terminal?session=term-1"}, "local-user")
	if err != nil {
		t.Fatal(err)
	}
	if duplicateEvent.ID != "" || second.ID != first.ID {
		t.Fatalf("artifact was not deduplicated: first=%+v second=%+v event=%+v", first, second, duplicateEvent)
	}
	artifacts, err := s.ListArtifacts(conversation.ID, "local-user")
	if err != nil || len(artifacts) != 1 || artifacts[0].Route != first.Route {
		t.Fatalf("unexpected artifacts: %+v err=%v", artifacts, err)
	}
	if _, _, err := s.CreateArtifact(Artifact{ConversationID: conversation.ID, MessageID: message.ID, Kind: "link", Title: "External", Route: "https://example.com"}, "local-user"); err == nil {
		t.Fatal("expected external artifact route rejection")
	}
}

func TestConversationPolicyDefaultsAndOwnerUpdate(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnsureActor(Actor{ID: "guest", Kind: "human", Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	conversation, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Policy"}, []Membership{{ActorID: "local-user", Role: "owner"}, {ActorID: "guest", Role: "member"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(conversation.Policy.RequireApproval) != len(approvalCapabilityNames) || len(conversation.Policy.Denied) != 0 {
		t.Fatalf("unexpected conservative default: %+v", conversation.Policy)
	}
	policy, event, err := s.UpdateConversationPolicy(conversation.ID, "local-user", CapabilityPolicy{RequireApproval: []string{"write"}, Denied: []string{"network"}, Watchers: []string{"codex", "codex"}, WatcherEvents: []string{"finding", "message", "message"}})
	if err != nil || event.Kind != "conversation.policy.updated" {
		t.Fatalf("policy=%+v event=%+v err=%v", policy, event, err)
	}
	if _, blocked := policy.ApprovalCapabilities([]string{"write", "network"}); len(blocked) != 1 || blocked[0] != "network" {
		t.Fatalf("policy gate mismatch: %+v", policy)
	}
	if !policy.Watches("finding") || policy.Watches("reaction") || len(policy.WatcherEvents) != 2 {
		t.Fatalf("watcher event filter mismatch: %+v", policy)
	}
	if _, _, err := s.UpdateConversationPolicy(conversation.ID, "local-user", CapabilityPolicy{WatcherEvents: []string{"unknown"}}); err == nil {
		t.Fatal("unknown watcher event should be rejected")
	}
	if _, _, err := s.UpdateConversationPolicy(conversation.ID, "guest", CapabilityPolicy{}); err == nil {
		t.Fatal("non-owner should not update policy")
	}
	loaded, _, err := s.GetConversation(conversation.ID, "local-user")
	if err != nil || len(loaded.Policy.RequireApproval) != 1 || loaded.Policy.RequireApproval[0] != "write" || len(loaded.Policy.Denied) != 1 || len(loaded.Policy.Watchers) != 1 || loaded.Policy.Watchers[0] != "codex" || len(loaded.Policy.WatcherEvents) != 2 || loaded.Policy.WatcherEvents[0] != "finding" {
		t.Fatalf("policy was not persisted: %+v err=%v", loaded.Policy, err)
	}
}

func TestMessageAttachmentsPersistAndAuthorize(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collaboration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	conversation, _, err := s.CreateConversation(Conversation{Kind: "channel", Name: "Attachments"}, []Membership{{ActorID: "local-user", Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(path, []byte("quarantined"), 0o600); err != nil {
		t.Fatal(err)
	}
	message, _, err := s.AddMessage(Message{ConversationID: conversation.ID, ActorID: "local-user", ActorKind: "human", Content: "see file", Attachments: []Attachment{{Name: "../report.txt", MediaType: "text/plain", SizeBytes: 11, SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Status: "quarantined", StoragePath: path}}})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := s.GetMessage(message.ID, "local-user")
	if err != nil || len(loaded.Attachments) != 1 || loaded.Attachments[0].Name != "report.txt" || loaded.Attachments[0].Status != "quarantined" {
		t.Fatalf("loaded=%+v err=%v", loaded, err)
	}
	if _, err := s.GetAttachment(loaded.Attachments[0].ID, "not-a-member"); err == nil {
		t.Fatal("unauthorized attachment access should fail")
	}
	if attachment, err := s.GetAttachment(loaded.Attachments[0].ID, "local-user"); err != nil || attachment.StoragePath != path {
		t.Fatalf("attachment=%+v err=%v", attachment, err)
	}
	cleared, event, err := s.DecideAttachment(loaded.Attachments[0].ID, "local-user", "ready")
	if err != nil || event.Kind != "attachment.status_changed" || cleared.Status != "ready" {
		t.Fatalf("clear attachment=%+v event=%+v err=%v", cleared, event, err)
	}
	if _, _, err := s.DecideAttachment(loaded.Attachments[0].ID, "not-a-member", "rejected"); err == nil {
		t.Fatal("unauthorized attachment decision should fail")
	}
	rejected, _, err := s.DecideAttachment(loaded.Attachments[0].ID, "local-user", "rejected")
	if err != nil || rejected.Status != "rejected" {
		t.Fatalf("reject attachment=%+v err=%v", rejected, err)
	}
	if _, _, err := s.DecideAttachment(loaded.Attachments[0].ID, "local-user", "ready"); err == nil {
		t.Fatal("rejected attachment should not be re-enabled")
	}
}
