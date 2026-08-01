package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	handler.ServeHTTP(decision, localTestRequest(http.MethodPost, "/api/collaboration/approvals/"+pending.Approval.ID+"/decision", bytes.NewBufferString(`{"decision":"approved"}`)))
	if decision.Code != http.StatusOK {
		t.Fatalf("decision status=%d body=%s", decision.Code, decision.Body.String())
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		get := httptest.NewRecorder()
		handler.ServeHTTP(get, localTestRequest(http.MethodGet, "/api/collaboration/conversations/"+id, nil))
		var snapshot struct {
			Messages  []struct{ ActorKind, Content, Status string } `json:"messages"`
			Turns     []struct{ Status string }                     `json:"turns"`
			Approvals []struct{ State string }                      `json:"approvals"`
		}
		if json.Unmarshal(get.Body.Bytes(), &snapshot) == nil && len(snapshot.Messages) == 2 && len(snapshot.Turns) == 1 && snapshot.Turns[0].Status == "responded" && snapshot.Messages[1].ActorKind == "agent" && snapshot.Messages[1].Content == "approved reply" && snapshot.Approvals[0].State == "approved" {
			return
		}
	}
	t.Fatal("approved durable agent reply did not arrive")
}
