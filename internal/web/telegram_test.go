package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestTelegramApprovalButtonsAndCallbackAuthorization(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var sent []map[string]any
	var callbacks []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			sent = append(sent, payload)
		}
		if strings.HasSuffix(r.URL.Path, "/answerCallbackQuery") {
			if text, ok := payload["text"].(string); ok {
				callbacks = append(callbacks, text)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer api.Close()

	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Telegram approvals"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.TelegramConfig{Enabled: true, BotToken: "test", ConversationID: conversation.ID, AllowedUsers: []string{"42"}, APIBaseURL: api.URL}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: true}}
	worker.botName = "vibebot"
	root := telegramUpdate{ID: 1, Message: &telegramMessage{ID: 10, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -100, Type: "private"}, Text: "Need approval"}}
	if err := worker.handleUpdate(s.ctx, root); err != nil {
		t.Fatal(err)
	}
	pendingMessage, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Apply the change", Status: "waiting_approval"})
	if err != nil {
		t.Fatal(err)
	}
	approval, _, err := s.collab.CreateApproval(collaboration.Approval{ConversationID: conversation.ID, MessageID: pendingMessage.ID, RequestedBy: localActorID, Capabilities: []string{"write"}, Reason: "reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.deliverOutbox(s.ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("sent=%v", sent)
	}
	markup, ok := sent[0]["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("missing approval markup: %#v", sent[0])
	}
	rawRows, ok := markup["inline_keyboard"].([]any)
	if !ok || len(rawRows) != 1 {
		t.Fatalf("markup=%#v", markup)
	}
	rawButtons, ok := rawRows[0].([]any)
	if !ok || len(rawButtons) != 3 {
		t.Fatalf("markup=%#v", markup)
	}
	firstButton, ok := rawButtons[0].(map[string]any)
	if !ok || !strings.Contains(firstButton["callback_data"].(string), approval.ID+":once") {
		t.Fatalf("callback=%#v", rawButtons)
	}

	unauthorized := telegramUpdate{ID: 2, CallbackQuery: &telegramCallbackQuery{ID: "cb-unauth", From: &telegramUser{ID: 99}, Data: "vibecockpit:approval:" + approval.ID + ":deny", Message: &telegramMessage{Chat: telegramChat{ID: -100, Type: "private"}}}}
	if err := worker.handleUpdate(s.ctx, unauthorized); err != nil {
		t.Fatal(err)
	}
	stillPending, err := s.collab.GetApproval(approval.ID, localActorID)
	if err != nil || stillPending.State != collaboration.ApprovalPending {
		t.Fatalf("unauthorized approval=%+v err=%v", stillPending, err)
	}

	denied := telegramUpdate{ID: 3, CallbackQuery: &telegramCallbackQuery{ID: "cb-deny", From: &telegramUser{ID: 42}, Data: "vibecockpit:approval:" + approval.ID + ":deny", Message: &telegramMessage{Chat: telegramChat{ID: -100, Type: "private"}}}}
	if err := worker.handleUpdate(s.ctx, denied); err != nil {
		t.Fatal(err)
	}
	decided, err := s.collab.GetApproval(approval.ID, localActorID)
	if err != nil || decided.State != collaboration.ApprovalDenied {
		t.Fatalf("denied approval=%+v err=%v", decided, err)
	}
	if len(callbacks) == 0 || callbacks[len(callbacks)-1] != "Denied" {
		t.Fatalf("callbacks=%v", callbacks)
	}
	if err := worker.handleUpdate(s.ctx, denied); err != nil {
		t.Fatal(err)
	}
	if len(callbacks) < 2 || callbacks[len(callbacks)-1] != "Already decided" {
		t.Fatalf("duplicate callbacks=%v", callbacks)
	}
}

func TestTelegramMediaContextAndReactionsRemainDurable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer api.Close()
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Telegram media"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.TelegramConfig{Enabled: true, BotToken: "test", ConversationID: conversation.ID, AllowedUsers: []string{"42"}, APIBaseURL: api.URL}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: true}}
	photo := telegramUpdate{ID: 1, Message: &telegramMessage{ID: 20, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -200, Type: "private"}, Photo: []telegramPhotoSize{{FileID: "photo-small", Width: 320, Height: 200}, {FileID: "photo-large", Width: 1280, Height: 800}}}}
	if err := worker.handleUpdate(s.ctx, photo); err != nil {
		t.Fatal(err)
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	if messages[0].Content != "[Telegram photo]" || len(messages[0].Context) != 1 || messages[0].Context[0].Kind != "external-media" || messages[0].Context[0].EntityID != "telegram:photo-large" {
		t.Fatalf("media message=%+v", messages[0])
	}
	reaction := telegramUpdate{ID: 2, MessageReaction: &telegramMessageReaction{Chat: telegramChat{ID: -200, Type: "private"}, MessageID: 20, User: &telegramUser{ID: 42}, NewReaction: []telegramReaction{{Type: "emoji", Emoji: "👍"}}}}
	if err := worker.handleUpdate(s.ctx, reaction); err != nil {
		t.Fatal(err)
	}
	messages, err = s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages[0].Reactions) != 1 || messages[0].Reactions[0].Kind != "👍" {
		t.Fatalf("reaction message=%+v err=%v", messages[0], err)
	}
	remove := telegramUpdate{ID: 3, MessageReaction: &telegramMessageReaction{Chat: telegramChat{ID: -200, Type: "private"}, MessageID: 20, User: &telegramUser{ID: 42}, OldReaction: []telegramReaction{{Type: "emoji", Emoji: "👍"}}}}
	if err := worker.handleUpdate(s.ctx, remove); err != nil {
		t.Fatal(err)
	}
	messages, err = s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages[0].Reactions) != 0 {
		t.Fatalf("removed reaction message=%+v err=%v", messages[0], err)
	}
}

func TestTelegramTopicMappingsIsolateConversationsAndOutboxReplies(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var sent []map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			sent = append(sent, payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer api.Close()
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	roomA, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Topic A"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	roomB, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Topic B"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.TelegramConfig{Enabled: true, BotToken: "test", Conversations: map[string]string{"-300:topic:10": roomA.ID, "-300:topic:20": roomB.ID}, AllowedUsers: []string{"42"}, AllowedGroups: []string{"-300"}, APIBaseURL: api.URL}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: true}}
	if err := worker.ensureConfiguredMappings(); err != nil {
		t.Fatal(err)
	}
	for _, update := range []telegramUpdate{
		{ID: 1, Message: &telegramMessage{ID: 31, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -300, Type: "supergroup"}, MessageThreadID: 10, Text: "topic A"}},
		{ID: 2, Message: &telegramMessage{ID: 32, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -300, Type: "supergroup"}, MessageThreadID: 20, Text: "topic B"}},
	} {
		if err := worker.handleUpdate(s.ctx, update); err != nil {
			t.Fatal(err)
		}
	}
	messagesA, err := s.collab.ListMessages(roomA.ID, localActorID, 20)
	if err != nil || len(messagesA) != 1 || messagesA[0].ExternalConversationID != "-300:topic:10" {
		t.Fatalf("room A=%+v err=%v", messagesA, err)
	}
	messagesB, err := s.collab.ListMessages(roomB.ID, localActorID, 20)
	if err != nil || len(messagesB) != 1 || messagesB[0].ExternalConversationID != "-300:topic:20" {
		t.Fatalf("room B=%+v err=%v", messagesB, err)
	}
	if err := s.collab.EnsureActor(collaboration.Actor{ID: "agent-claude", Kind: "agent", Name: "Claude"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: roomA.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "reply A", ExternalConversationID: "-300:topic:10"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: roomB.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "reply B", ExternalConversationID: "-300:topic:20"}); err != nil {
		t.Fatal(err)
	}
	if err := worker.deliverOutbox(s.ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 {
		t.Fatalf("sent=%v", sent)
	}
	seenTopics := map[float64]bool{}
	for _, payload := range sent {
		if payload["chat_id"] != "-300" {
			t.Fatalf("payload=%v", payload)
		}
		if topic, ok := payload["message_thread_id"].(float64); ok {
			seenTopics[topic] = true
		}
	}
	if !seenTopics[10] || !seenTopics[20] {
		t.Fatalf("topic routing=%v", seenTopics)
	}
}

func TestTelegramAttachmentsQuarantineAndOutboxDelivery(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var sentDocuments int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"documents/report.txt"}}`))
			return
		case strings.HasSuffix(r.URL.Path, "/sendDocument"):
			sentDocuments++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
			return
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
			return
		case strings.HasSuffix(r.URL.Path, "/sendChatAction"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
			return
		case strings.HasSuffix(r.URL.Path, "/file/bottest/documents/report.txt"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("report body"))
			return
		default:
			t.Fatalf("unexpected telegram API path %s", r.URL.Path)
		}
	}))
	defer api.Close()

	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Telegram files"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.TelegramConfig{Enabled: true, BotToken: "test", ConversationID: conversation.ID, AllowedUsers: []string{"42"}, APIBaseURL: api.URL, AttachmentDir: t.TempDir(), AttachmentMaxBytes: 1024}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: true}}
	update := telegramUpdate{ID: 1, Message: &telegramMessage{ID: 51, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -500, Type: "private"}, Document: &telegramDocument{FileID: "file-1", FileName: "report.txt", MimeType: "text/plain", FileSize: 11}}}
	if err := worker.handleUpdate(s.ctx, update); err != nil {
		t.Fatal(err)
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 1 || len(messages[0].Attachments) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	attachment := messages[0].Attachments[0]
	if attachment.Status != "quarantined" || attachment.SHA256 == "" || attachment.ExternalFileID != "file-1" || messages[0].Context[0].Route == "" {
		t.Fatalf("attachment=%+v context=%+v", attachment, messages[0].Context)
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	record := httptest.NewRecorder()
	mux.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/collaboration/attachments/"+attachment.ID, nil))
	if record.Code != http.StatusOK || record.Body.String() != "report body" {
		t.Fatalf("attachment download status=%d body=%q", record.Code, record.Body.String())
	}
	data, err := os.ReadFile(attachment.StoragePath)
	if err != nil || string(data) != "report body" {
		t.Fatalf("quarantined file=%q err=%v", data, err)
	}
	if err := s.collab.EnsureActor(collaboration.Actor{ID: "agent-claude", Kind: "agent", Name: "Claude"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "sending file", ExternalConversationID: "-500", Attachments: []collaboration.Attachment{{ID: collaboration.NewAttachmentID(), Name: attachment.Name, MediaType: attachment.MediaType, SizeBytes: attachment.SizeBytes, SHA256: attachment.SHA256, Status: "ready", StoragePath: attachment.StoragePath}}}); err != nil {
		t.Fatal(err)
	}
	if err := worker.deliverOutbox(s.ctx); err != nil {
		t.Fatal(err)
	}
	if sentDocuments != 1 {
		t.Fatalf("sent documents=%d", sentDocuments)
	}
}

func TestTelegramRateLimitPreservesInboundRetry(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Rate limited"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.TelegramConfig{Enabled: true, BotToken: "test", ConversationID: conversation.ID, AllowedUsers: []string{"42"}, RateLimitPerMinute: 1}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: true}}
	first := telegramUpdate{ID: 1, Message: &telegramMessage{ID: 1, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -600, Type: "private"}, Text: "first"}}
	if err := worker.handleUpdate(s.ctx, first); err != nil {
		t.Fatal(err)
	}
	second := telegramUpdate{ID: 2, Message: &telegramMessage{ID: 2, From: &telegramUser{ID: 42}, Chat: telegramChat{ID: -600, Type: "private"}, Text: "second"}}
	if err := worker.handleUpdate(s.ctx, second); !errors.Is(err, errTelegramRateLimited) {
		t.Fatalf("second update error=%v", err)
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 1 || messages[0].Content != "first" {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
}
