package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vibecockpit/internal/config"
)

func TestCollaborationMessagePersistsAgentReply(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'reply from fake agent'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	handler, closeServer, err := NewServer(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()

	createBody, _ := json.Marshal(map[string]any{"name": "Reply room", "kind": "dm", "agentIds": []string{"claude"}})
	create := httptest.NewRecorder()
	handler.ServeHTTP(create, localTestRequest(http.MethodPost, "/api/collaboration/conversations", bytes.NewReader(createBody)))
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

	messageBody := bytes.NewBufferString(`{"content":"say hello"}`)
	message := httptest.NewRecorder()
	handler.ServeHTTP(message, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+created.Conversation.ID+"/messages", messageBody))
	if message.Code != http.StatusAccepted {
		t.Fatalf("message status=%d body=%s", message.Code, message.Body.String())
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		get := httptest.NewRecorder()
		handler.ServeHTTP(get, localTestRequest(http.MethodGet, "/api/collaboration/conversations/"+created.Conversation.ID, nil))
		var snapshot struct {
			Messages []struct {
				ID        string `json:"id"`
				ActorKind string `json:"actorKind"`
				ThreadID  string `json:"threadId"`
				ReplyToID string `json:"replyToId"`
				Content   string `json:"content"`
			} `json:"messages"`
			Turns []struct {
				Status string `json:"status"`
			} `json:"turns"`
		}
		if json.Unmarshal(get.Body.Bytes(), &snapshot) == nil && len(snapshot.Messages) == 2 && len(snapshot.Turns) == 1 && snapshot.Turns[0].Status == "responded" && snapshot.Messages[1].ActorKind == "agent" && snapshot.Messages[1].Content == "reply from fake agent" && snapshot.Messages[1].ThreadID == snapshot.Messages[0].ID && snapshot.Messages[1].ReplyToID == snapshot.Messages[0].ID {
			return
		}
	}
	t.Fatal("durable agent reply did not arrive")
}

func localTestRequest(method, url string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, url, body)
	r.RemoteAddr = "127.0.0.1:1234"
	return r
}

func TestCollaborationMessageLifecycleEndpoints(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'unused'\n"), 0o755); err != nil {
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
	handler.ServeHTTP(create, localTestRequest(http.MethodPost, "/api/collaboration/conversations", bytes.NewBufferString(`{"name":"Lifecycle room","kind":"channel","agentIds":["claude"]}`)))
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
	handler.ServeHTTP(message, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+id+"/messages", bytes.NewBufferString(`{"content":"before edit"}`)))
	if message.Code != http.StatusAccepted {
		t.Fatalf("message status=%d body=%s", message.Code, message.Body.String())
	}
	var createdMessage struct {
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	if err := json.Unmarshal(message.Body.Bytes(), &createdMessage); err != nil || createdMessage.Message.ID == "" {
		t.Fatalf("message response=%s", message.Body.String())
	}
	messageID := createdMessage.Message.ID
	edit := httptest.NewRecorder()
	handler.ServeHTTP(edit, localTestRequest(http.MethodPatch, "/api/collaboration/messages/"+messageID, bytes.NewBufferString(`{"content":"after edit"}`)))
	if edit.Code != http.StatusOK || !bytes.Contains(edit.Body.Bytes(), []byte(`"editedAt"`)) {
		t.Fatalf("edit status=%d body=%s", edit.Code, edit.Body.String())
	}
	revisions := httptest.NewRecorder()
	handler.ServeHTTP(revisions, localTestRequest(http.MethodGet, "/api/collaboration/messages/"+messageID+"/revisions", nil))
	if revisions.Code != http.StatusOK || !bytes.Contains(revisions.Body.Bytes(), []byte("before edit")) {
		t.Fatalf("revisions status=%d body=%s", revisions.Code, revisions.Body.String())
	}
	remove := httptest.NewRecorder()
	handler.ServeHTTP(remove, localTestRequest(http.MethodDelete, "/api/collaboration/messages/"+messageID, nil))
	if remove.Code != http.StatusOK || !bytes.Contains(remove.Body.Bytes(), []byte(`"deletedAt"`)) {
		t.Fatalf("delete status=%d body=%s", remove.Code, remove.Body.String())
	}
}

func TestCollaborationMessageIdempotencyPreventsDuplicateTurn(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep 0.05\nprintf 'one reply'\n"), 0o755); err != nil {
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
	handler.ServeHTTP(create, localTestRequest(http.MethodPost, "/api/collaboration/conversations", bytes.NewBufferString(`{"name":"Idempotent room","kind":"channel","agentIds":["claude"]}`)))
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
	path := "/api/collaboration/conversations/" + created.Conversation.ID + "/messages"
	first := localTestRequest(http.MethodPost, path, bytes.NewBufferString(`{"content":"@claude inspect"}`))
	first.Header.Set("Idempotency-Key", "same-message-1")
	response1 := httptest.NewRecorder()
	handler.ServeHTTP(response1, first)
	if response1.Code != http.StatusAccepted {
		t.Fatalf("first status=%d body=%s", response1.Code, response1.Body.String())
	}
	second := localTestRequest(http.MethodPost, path, bytes.NewBufferString(`{"content":"@claude inspect"}`))
	second.Header.Set("Idempotency-Key", "same-message-1")
	response2 := httptest.NewRecorder()
	handler.ServeHTTP(response2, second)
	if response2.Code != http.StatusAccepted || !bytes.Contains(response2.Body.Bytes(), []byte(`"idempotent":true`)) {
		t.Fatalf("duplicate status=%d body=%s", response2.Code, response2.Body.String())
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		get := httptest.NewRecorder()
		handler.ServeHTTP(get, localTestRequest(http.MethodGet, "/api/collaboration/conversations/"+created.Conversation.ID, nil))
		var snapshot struct {
			Messages []struct{ ActorKind, Content string } `json:"messages"`
			Turns    []struct{ Status string }             `json:"turns"`
		}
		if json.Unmarshal(get.Body.Bytes(), &snapshot) == nil && len(snapshot.Messages) == 2 && len(snapshot.Turns) == 1 && snapshot.Messages[1].Content == "one reply" {
			return
		}
	}
	t.Fatal("idempotent message produced duplicate or missing agent turn")
}
