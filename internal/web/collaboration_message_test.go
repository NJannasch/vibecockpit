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
				ActorKind string `json:"actorKind"`
				Content   string `json:"content"`
			} `json:"messages"`
			Turns []struct {
				Status string `json:"status"`
			} `json:"turns"`
		}
		if json.Unmarshal(get.Body.Bytes(), &snapshot) == nil && len(snapshot.Messages) == 2 && len(snapshot.Turns) == 1 && snapshot.Turns[0].Status == "responded" && snapshot.Messages[1].ActorKind == "agent" && snapshot.Messages[1].Content == "reply from fake agent" {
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
