package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/config"
)

func TestTelegramAdapterThreadsInboundAndDeliversReplies(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var sent []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendChatAction"):
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			if text, ok := payload["text"].(string); ok {
				sent = append(sent, text)
			}
		default:
			t.Fatalf("unexpected telegram API path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer api.Close()

	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Telegram room"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.TelegramConfig{Enabled: true, BotToken: "test", ConversationID: conversation.ID, AllowedUsers: []string{"42"}, APIBaseURL: api.URL}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: true}}
	worker.botName = "vibebot"

	rootUpdate := telegramUpdate{ID: 1, Message: &telegramMessage{ID: 10, From: &telegramUser{ID: 42, Username: "nils"}, Chat: telegramChat{ID: -100, Type: "private"}, Text: "Inspect the deployment"}}
	if err := worker.handleUpdate(s.ctx, rootUpdate); err != nil {
		t.Fatal(err)
	}
	replyUpdate := telegramUpdate{ID: 2, Message: &telegramMessage{ID: 11, From: &telegramUser{ID: 42, Username: "nils"}, Chat: telegramChat{ID: -100, Type: "private"}, Text: "Also check logs", ReplyToMessage: rootUpdate.Message}}
	if err := worker.handleUpdate(s.ctx, replyUpdate); err != nil {
		t.Fatal(err)
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 2 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	if messages[1].ThreadID != messages[0].ID || messages[1].ReplyToID != messages[0].ID {
		t.Fatalf("telegram reply lost thread: root=%+v reply=%+v", messages[0], messages[1])
	}

	if err := s.collab.EnsureActor(collaboration.Actor{ID: "agent-claude", Kind: "agent", Name: "Claude"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ThreadID: messages[0].ID, ReplyToID: messages[0].ID, ActorID: "agent-claude", ActorKind: "agent", Content: "Deployment looks healthy."}); err != nil {
		t.Fatal(err)
	}
	if err := worker.deliverOutbox(s.ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0] != "Deployment looks healthy." {
		t.Fatalf("sent=%v", sent)
	}
	if err := worker.deliverOutbox(s.ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("delivered message repeated: %v", sent)
	}
}
