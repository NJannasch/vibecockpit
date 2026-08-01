package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibecockpit/internal/config"
)

func TestCollaborationApprovalResumesAgentTurn(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'approved reply'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	handler, closeServer, err := NewServer(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()

	create := httptest.NewRecorder()
	createBody := bytes.NewBufferString(`{"name":"Approval room","kind":"dm","agentIds":["claude"]}`)
	handler.ServeHTTP(create, localTestRequest(http.MethodPost, "/api/collaboration/conversations", createBody))
	if create.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", create.Code, create.Body.String())
	}
	var created struct {
		Conversation struct {
			ID string `json:"id"`
		} `json:"conversation"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil || created.Conversation.ID == "" {
		t.Fatalf("create response=%s", create.Body.String())
	}
	id := created.Conversation.ID

	message := httptest.NewRecorder()
	handler.ServeHTTP(message, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+id+"/messages", bytes.NewBufferString(`{"content":"apply the change","capabilities":["write"],"reason":"reviewed"}`)))
	if message.Code != http.StatusAccepted {
		t.Fatalf("message status=%d body=%s", message.Code, message.Body.String())
	}
	var pending struct {
		Approval struct{ ID, State string } `json:"approval"`
	}
	if err := json.Unmarshal(message.Body.Bytes(), &pending); err != nil || pending.Approval.ID == "" || pending.Approval.State != "pending" {
		t.Fatalf("pending response=%s", message.Body.String())
	}

	decision := httptest.NewRecorder()
	handler.ServeHTTP(decision, localTestRequest(http.MethodPost, "/api/collaboration/approvals/"+pending.Approval.ID+"/decision", bytes.NewBufferString(`{"decision":"approved","scope":"conversation"}`)))
	if decision.Code != http.StatusOK {
		t.Fatalf("decision status=%d body=%s", decision.Code, decision.Body.String())
	}
	retry := httptest.NewRecorder()
	handler.ServeHTTP(retry, localTestRequest(http.MethodPost, "/api/collaboration/approvals/"+pending.Approval.ID+"/decision", bytes.NewBufferString(`{"decision":"approved"}`)))
	if retry.Code != http.StatusAccepted {
		t.Fatalf("idempotent decision status=%d body=%s", retry.Code, retry.Body.String())
	}
	var retryBody struct {
		Approval struct{ ResumeState string } `json:"approval"`
		Status   string                       `json:"status"`
	}
	if err := json.Unmarshal(retry.Body.Bytes(), &retryBody); err != nil || retryBody.Approval.ResumeState != "resumed" || retryBody.Status != "resumed" {
		t.Fatalf("idempotent decision response=%s", retry.Body.String())
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		get := httptest.NewRecorder()
		handler.ServeHTTP(get, localTestRequest(http.MethodGet, "/api/collaboration/conversations/"+id, nil))
		var snapshot struct {
			Messages []struct {
				ID, ThreadID, ReplyToID, ActorKind, Content, Status string
				Context                                             []struct{ Kind, Snapshot string } `json:"context"`
			} `json:"messages"`
			Turns          []struct{ Status string } `json:"turns"`
			Approvals      []struct{ State string }  `json:"approvals"`
			ApprovalGrants []struct {
				Capabilities []string `json:"capabilities"`
				Scope        string   `json:"scope"`
			} `json:"approvalGrants"`
		}
		if json.Unmarshal(get.Body.Bytes(), &snapshot) == nil && len(snapshot.Messages) == 2 && len(snapshot.Messages[0].Context) == 1 && snapshot.Messages[0].Context[0].Kind == "policy" && strings.Contains(snapshot.Messages[0].Context[0].Snapshot, "write") && len(snapshot.Turns) == 1 && snapshot.Turns[0].Status == "responded" && snapshot.Messages[1].ActorKind == "agent" && snapshot.Messages[1].Content == "approved reply" && snapshot.Messages[1].ThreadID == snapshot.Messages[0].ID && snapshot.Messages[1].ReplyToID == snapshot.Messages[0].ID && snapshot.Approvals[0].State == "approved" && len(snapshot.ApprovalGrants) == 1 && snapshot.ApprovalGrants[0].Scope == "conversation" && len(snapshot.ApprovalGrants[0].Capabilities) == 1 && snapshot.ApprovalGrants[0].Capabilities[0] == "write" {
			return
		}
	}
	t.Fatal("approved durable agent reply did not arrive")
}

func TestCollaborationChannelRequiresExplicitMention(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'mentioned reply'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	handler, closeServer, err := NewServer(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()
	create := httptest.NewRecorder()
	handler.ServeHTTP(create, localTestRequest(http.MethodPost, "/api/collaboration/conversations", bytes.NewBufferString(`{"name":"Channel","kind":"channel","agentIds":["claude"]}`)))
	if create.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", create.Code, create.Body.String())
	}
	var created struct {
		Conversation struct {
			ID string `json:"id"`
		} `json:"conversation"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil || created.Conversation.ID == "" {
		t.Fatalf("create response=%s", create.Body.String())
	}
	id := created.Conversation.ID
	ordinary := httptest.NewRecorder()
	handler.ServeHTTP(ordinary, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+id+"/messages", bytes.NewBufferString(`{"content":"hello channel"}`)))
	if ordinary.Code != http.StatusAccepted || bytes.Contains(ordinary.Body.Bytes(), []byte(`"turn"`)) {
		t.Fatalf("ordinary channel message unexpectedly activated: status=%d body=%s", ordinary.Code, ordinary.Body.String())
	}
	mentioned := httptest.NewRecorder()
	handler.ServeHTTP(mentioned, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+id+"/messages", bytes.NewBufferString(`{"content":"@claude please inspect"}`)))
	if mentioned.Code != http.StatusAccepted {
		t.Fatalf("mention status=%d body=%s", mentioned.Code, mentioned.Body.String())
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		get := httptest.NewRecorder()
		handler.ServeHTTP(get, localTestRequest(http.MethodGet, "/api/collaboration/conversations/"+id, nil))
		var snapshot struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if json.Unmarshal(get.Body.Bytes(), &snapshot) == nil && len(snapshot.Messages) == 3 && snapshot.Messages[2].Content == "mentioned reply" {
			return
		}
	}
	t.Fatal("explicit mention did not produce an agent reply")
}
