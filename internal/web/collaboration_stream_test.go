package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"vibecockpit/internal/config"
)

func TestCollaborationStreamPublishesCommittedMessages(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'stream reply'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	handler, closeServer, err := NewServer(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	createBody := bytes.NewBufferString(`{"name":"Live room","kind":"dm","agentIds":["claude"]}`)
	create, err := http.Post(httpServer.URL+"/api/collaboration/conversations", "application/json", createBody)
	if err != nil {
		t.Fatal(err)
	}
	defer create.Body.Close()
	if create.StatusCode != http.StatusOK {
		t.Fatalf("create status=%d", create.StatusCode)
	}
	var created struct {
		Conversation struct {
			ID string `json:"id"`
		} `json:"conversation"`
	}
	if err := json.NewDecoder(create.Body).Decode(&created); err != nil || created.Conversation.ID == "" {
		t.Fatalf("invalid create response: %+v", created)
	}

	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/api/collaboration/stream?conversationId=" + url.QueryEscape(created.Conversation.ID)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	message, err := http.Post(httpServer.URL+"/api/collaboration/conversations/"+url.PathEscape(created.Conversation.ID)+"/messages", "application/json", bytes.NewBufferString(`{"content":"hello live room"}`))
	if err != nil {
		t.Fatal(err)
	}
	message.Body.Close()
	if message.StatusCode != http.StatusAccepted {
		t.Fatalf("message status=%d", message.StatusCode)
	}

	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	found := false
	for i := 0; i < 12; i++ {
		var event struct {
			Sequence       int64           `json:"sequence"`
			Kind           string          `json:"kind"`
			ConversationID string          `json:"conversationId"`
			Payload        json.RawMessage `json:"payload"`
		}
		if err := conn.ReadJSON(&event); err != nil {
			t.Fatal(err)
		}
		if event.Kind == "message.created" && event.ConversationID == created.Conversation.ID {
			if event.Sequence <= 0 {
				t.Fatalf("message event has no sequence: %+v", event)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("collaboration stream did not publish message.created")
	}
}
