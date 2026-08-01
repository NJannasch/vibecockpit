package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/chat"
	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/config"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/runner"
	"vibecockpit/internal/scheduler"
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

func TestCollaborationThreadCreatesPlannerTask(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf reply\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	handler, closeServer, err := NewServer(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()
	boardBody, _ := json.Marshal(map[string]string{"name": "chat-board", "project": t.TempDir()})
	boardCreate := httptest.NewRecorder()
	handler.ServeHTTP(boardCreate, localTestRequest(http.MethodPost, "/api/boards", bytes.NewReader(boardBody)))
	if boardCreate.Code != http.StatusOK {
		t.Fatalf("board create status=%d body=%s", boardCreate.Code, boardCreate.Body.String())
	}
	conversationBody, _ := json.Marshal(map[string]any{"name": "Task room", "kind": "dm", "agentIds": []string{"claude"}})
	conversationCreate := httptest.NewRecorder()
	handler.ServeHTTP(conversationCreate, localTestRequest(http.MethodPost, "/api/collaboration/conversations", bytes.NewReader(conversationBody)))
	if conversationCreate.Code != http.StatusOK {
		t.Fatalf("conversation create status=%d body=%s", conversationCreate.Code, conversationCreate.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(conversationCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	conversationID, _ := created["conversation"].(map[string]any)["id"].(string)
	if conversationID == "" {
		t.Fatalf("missing conversation id: %s", conversationCreate.Body.String())
	}
	messageBody, _ := json.Marshal(map[string]string{"content": "Investigate the failing deployment"})
	message := httptest.NewRecorder()
	handler.ServeHTTP(message, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+conversationID+"/messages", bytes.NewReader(messageBody)))
	if message.Code != http.StatusAccepted {
		t.Fatalf("message status=%d body=%s", message.Code, message.Body.String())
	}
	var messageResponse map[string]any
	if err := json.Unmarshal(message.Body.Bytes(), &messageResponse); err != nil {
		t.Fatal(err)
	}
	messageID, _ := messageResponse["message"].(map[string]any)["id"].(string)
	if messageID == "" {
		t.Fatalf("missing message id: %s", message.Body.String())
	}
	taskBody, _ := json.Marshal(map[string]string{"board": "chat-board", "title": "Investigate deployment", "priority": "high"})
	task := httptest.NewRecorder()
	handler.ServeHTTP(task, localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+conversationID+"/messages/"+messageID+"/task", bytes.NewReader(taskBody)))
	if task.Code != http.StatusCreated {
		t.Fatalf("task status=%d body=%s", task.Code, task.Body.String())
	}
	var taskResponse map[string]any
	if err := json.Unmarshal(task.Body.Bytes(), &taskResponse); err != nil {
		t.Fatal(err)
	}
	artifact := taskResponse["artifact"].(map[string]any)
	if artifact["kind"] != "board_task" || artifact["route"] == "" || artifact["threadId"] != messageID {
		t.Fatalf("missing task artifact: %s", task.Body.String())
	}
	boardGet := httptest.NewRecorder()
	handler.ServeHTTP(boardGet, localTestRequest(http.MethodGet, "/api/boards/chat-board", nil))
	if boardGet.Code != http.StatusOK {
		t.Fatalf("board status=%d body=%s", boardGet.Code, boardGet.Body.String())
	}
	var boardResponse map[string]any
	if err := json.Unmarshal(boardGet.Body.Bytes(), &boardResponse); err != nil {
		t.Fatal(err)
	}
	tasks := boardResponse["tasks"].([]any)
	if len(tasks) != 1 || !strings.Contains(tasks[0].(map[string]any)["description"].(string), "Source thread") {
		t.Fatalf("task lost source thread: %s", boardGet.Body.String())
	}
}

func TestSchedulerRunProjectsIntoChatThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := config.Default()
	s := newServerState(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Scheduled work"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	job := scheduler.Job{ID: "daily-report", Name: "Daily report", Cron: "0 9 * * *", Prompt: "Review the project", ConversationID: conversation.ID}
	s.handleSchedulerRunEvent(scheduler.RunEvent{Phase: "started", Job: job, TaskID: "job-daily-report-1"})
	s.handleSchedulerRunEvent(scheduler.RunEvent{Phase: "completed", Job: job, TaskID: "job-daily-report-1", Log: &runner.AgentLogResponse{Status: "All checks passed"}})
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].ActorKind != "system" || messages[1].ThreadID != messages[0].ID || messages[1].ReplyToID != messages[0].ID || !strings.Contains(messages[1].Content, "All checks passed") {
		t.Fatalf("unexpected scheduled messages: %+v", messages)
	}
	artifacts, err := s.collab.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 || artifacts[0].Kind != "scheduler_run" || artifacts[0].EntityID != "job-daily-report-1" {
		t.Fatalf("missing scheduler artifact: %+v err=%v", artifacts, err)
	}
}

func TestSchedulerWatcherStartsDurableAgentTurn(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf 'scheduled watcher reply'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ProviderPaths = map[string]string{"claude": fake}
	s := newServerState(cfg, nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Watched schedule"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.chatMgr.CreateChatWithID(conversation.ID, conversation.Name, "claude", "", "", nil, conversation.Kind, []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	if err := s.chatMgr.SetAgentWatchers(conversation.ID, []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	job := scheduler.Job{ID: "watch-job", Name: "Watch job", Cron: "0 9 * * *", Prompt: "Inspect the latest result", ConversationID: conversation.ID}
	s.handleSchedulerRunEvent(scheduler.RunEvent{Phase: "started", Job: job, TaskID: "watch-run-1"})
	turns, err := s.collab.ListTurns(conversation.ID, localActorID)
	if err != nil || len(turns) != 1 || turns[0].Provider != "claude" {
		t.Fatalf("expected one durable watcher turn, turns=%+v err=%v", turns, err)
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) < 1 || messages[0].ExternalSource != "scheduler" {
		t.Fatalf("expected scheduler root message, messages=%+v err=%v", messages, err)
	}
	rootID := messages[0].ID
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		messages, err = s.collab.ListMessages(conversation.ID, localActorID, 20)
		if err == nil && len(messages) == 2 && messages[1].ActorKind == "agent" {
			if messages[1].ThreadID != rootID || messages[1].ReplyToID != rootID {
				t.Fatalf("watcher reply escaped root thread: root=%s reply=%+v", rootID, messages[1])
			}
			return
		}
	}
	t.Fatal("scheduled watcher reply did not arrive in the originating thread")
}

func TestExternalAdapterMessageIsDurableAndIdempotent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "External bridge"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.collab.EnsureActor(collaboration.Actor{ID: "agent-claude", Kind: "agent", Name: "Claude", Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "Historical context should stay local."}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	payload := `{"conversationId":"` + conversation.ID + `","externalConversationId":"telegram-chat-42","externalMessageId":"telegram-msg-7","sender":"nils","content":"Please inspect the deployment","attachments":[{"name":"report.txt","mediaType":"text/plain","sizeBytes":12,"sha256":"0000000000000000000000000000000000000000000000000000000000000000","externalFileId":"file-7"}]}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodPost, "/api/collaboration/adapters/telegram/messages", strings.NewReader(payload)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first adapter message status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodPost, "/api/collaboration/adapters/telegram/messages", strings.NewReader(payload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("duplicate adapter message status=%d body=%s", rec.Code, rec.Body.String())
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 2 || messages[1].ExternalSource != "telegram" || messages[1].ActorID != "external-telegram" {
		t.Fatalf("unexpected external messages=%+v err=%v", messages, err)
	}
	if len(messages[1].Attachments) != 1 || messages[1].Attachments[0].Status != "remote" || messages[1].Attachments[0].ExternalFileID != "file-7" || messages[1].Attachments[0].Route != "" {
		t.Fatalf("external attachment contract not preserved: %+v", messages[1].Attachments)
	}
	attachmentPath := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(attachmentPath, []byte("adapter report"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "I will inspect the deployment.", Attachments: []collaboration.Attachment{{Name: "report.txt", MediaType: "text/plain", SizeBytes: 13, SHA256: "0000000000000000000000000000000000000000000000000000000000000000", Status: "ready", StoragePath: attachmentPath}}}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodGet, "/api/collaboration/adapters/telegram/outbox?conversationId="+conversation.ID, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "I will inspect the deployment") {
		t.Fatalf("adapter outbox status=%d body=%s", rec.Code, rec.Body.String())
	}
	var outbox struct {
		Messages []collaboration.ExternalDelivery `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &outbox); err != nil || len(outbox.Messages) != 1 {
		t.Fatalf("unexpected claimed outbox=%+v err=%v", outbox, err)
	}
	delivery := outbox.Messages[0]
	if len(delivery.Message.Attachments) != 1 || delivery.Message.Attachments[0].Status != "ready" || delivery.Message.Attachments[0].Route == "" || delivery.Message.Attachments[0].StoragePath != "" {
		t.Fatalf("adapter attachment contract not exposed safely: %+v", delivery.Message.Attachments)
	}
	receiptBody := strings.NewReader(`{"success":true}`)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodPost, "/api/collaboration/adapters/telegram/outbox/"+delivery.Message.ID+"/receipt", receiptBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("delivery receipt status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodGet, "/api/collaboration/adapters/telegram/outbox?conversationId="+conversation.ID, nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "I will inspect the deployment") {
		t.Fatalf("delivered message was re-enqueued status=%d body=%s", rec.Code, rec.Body.String())
	}
	second, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "The deployment is healthy."})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodGet, "/api/collaboration/adapters/telegram/outbox?conversationId="+conversation.ID, nil))
	var retryOutbox struct {
		Messages []collaboration.ExternalDelivery `json:"messages"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &retryOutbox) != nil || len(retryOutbox.Messages) != 1 || retryOutbox.Messages[0].Message.ID != second.ID {
		t.Fatalf("unexpected second outbox=%+v status=%d body=%s", retryOutbox, rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodPost, "/api/collaboration/adapters/telegram/outbox/"+second.ID+"/receipt", strings.NewReader(`{"success":false,"error":"telegram unavailable"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("failed delivery receipt status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, localTestRequest(http.MethodGet, "/api/collaboration/adapters/telegram/outbox?conversationId="+conversation.ID, nil))
	var failedOutbox struct {
		Messages []collaboration.ExternalDelivery `json:"messages"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &failedOutbox) != nil || len(failedOutbox.Messages) != 1 || failedOutbox.Messages[0].Attempts != 2 {
		t.Fatalf("failed delivery was not retryable=%+v status=%d body=%s", failedOutbox, rec.Code, rec.Body.String())
	}
}

func TestPlannerStatusProjectsIntoChatThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Planner work"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Implement the release checklist"})
	if err != nil {
		t.Fatal(err)
	}
	task := &board.Task{ID: "release", Title: "Release checklist", ChatConversationID: conversation.ID, ChatMessageID: root.ID, ChatThreadID: root.ID}
	s.handleBoardTaskMove(&board.Board{Name: "release-board"}, task, "backlog", "in-progress")
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[1].ThreadID != root.ID || !strings.Contains(messages[1].Content, "backlog → in-progress") {
		t.Fatalf("unexpected planner thread messages: %+v", messages)
	}
	artifacts, err := s.collab.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 || artifacts[0].Kind != "board_task_status" {
		t.Fatalf("missing planner status artifact: %+v err=%v", artifacts, err)
	}
}

func TestPlannerAcceptanceProjectsIntoChatThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Acceptance work"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Implement and verify the release checklist"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.CreateBoard("acceptance-board", ".")
	if err != nil {
		t.Fatal(err)
	}
	b.AddTask("Release checklist", "high", "")
	task := &b.Tasks[len(b.Tasks)-1]
	task.ID = "acceptance-task"
	task.ChatConversationID = conversation.ID
	task.ChatMessageID = root.ID
	task.ChatThreadID = root.ID
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	s.handleRunnerRunEvent(runner.RunEvent{Phase: "acceptance", TaskID: task.ID, BoardName: b.Name, TaskTitle: task.Title, Iteration: 1, Status: "failed", Failed: []string{"run: go test ./..."}, Output: "FAIL: go test ./...\nghp_123456789012345678901234567890123456"})
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 2 || messages[1].ThreadID != root.ID || !strings.Contains(messages[1].Content, "Acceptance checks failed") || strings.Contains(messages[1].Content, "secret=redacted") {
		t.Fatalf("unexpected acceptance messages: %+v err=%v", messages, err)
	}
	artifacts, err := s.collab.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 || artifacts[0].Kind != "acceptance" || !strings.Contains(artifacts[0].Route, "acceptance-board") {
		t.Fatalf("missing acceptance artifact: %+v err=%v", artifacts, err)
	}
}

func TestGitHubWebhookProjectsIntoChatThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "GitHub work"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Investigate the failing check"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.CreateBoard("github-board", ".")
	if err != nil {
		t.Fatal(err)
	}
	b.AddTask("Fix CI", "high", "")
	task := &b.Tasks[len(b.Tasks)-1]
	task.ID = "github-task"
	task.ExternalRef = "github-ci:acme/app"
	task.ExternalURL = "https://github.com/acme/app/actions/runs/42"
	task.ChatConversationID = conversation.ID
	task.ChatMessageID = root.ID
	task.ChatThreadID = root.ID
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	s.handleGitHubWebhookEvent(harness.WebhookEvent{Event: "check_suite", Action: "completed", BoardName: b.Name, TaskID: task.ID, TaskTitle: task.Title, ExternalRef: task.ExternalRef, ExternalURL: task.ExternalURL, Detail: "created fixer task github-task", Status: 200})
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 2 {
		t.Fatalf("unexpected GitHub messages: %+v err=%v", messages, err)
	}
	reply := messages[1]
	if reply.ThreadID != root.ID || reply.ReplyToID != root.ID || reply.ExternalSource != "github" || !strings.Contains(reply.Content, "GitHub check_suite") || !strings.Contains(reply.Content, "created fixer task") {
		t.Fatalf("unexpected GitHub reply: %+v", reply)
	}
	artifacts, err := s.collab.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 || artifacts[0].Kind != "github_event" || !strings.Contains(artifacts[0].Route, "github-board") {
		t.Fatalf("missing GitHub artifact: %+v err=%v", artifacts, err)
	}
}

func TestPlannerReviewProjectsIntoChatThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Review work"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := s.collab.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Review the implementation"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.CreateBoard("review-board", ".")
	if err != nil {
		t.Fatal(err)
	}
	b.AddTask("Review implementation", "high", "")
	task := &b.Tasks[len(b.Tasks)-1]
	task.ID = "review-task"
	task.ChatConversationID = conversation.ID
	task.ChatMessageID = root.ID
	task.ChatThreadID = root.ID
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	s.handleRunnerRunEvent(runner.RunEvent{Phase: "completed", TaskID: task.ID, BoardName: b.Name, TaskTitle: task.Title, Role: "critic", Review: true, Iteration: 1, Status: "failed", Output: "Missing regression test\nVERDICT: FAIL\nghp_123456789012345678901234567890123456"})
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 2 {
		t.Fatalf("unexpected review messages: %+v err=%v", messages, err)
	}
	reply := messages[1]
	if reply.ThreadID != root.ID || reply.ReplyToID != root.ID || reply.ExternalSource != "review" || !strings.Contains(reply.Content, "Review failed") || !strings.Contains(reply.Content, "Missing regression test") || strings.Contains(reply.Content, "ghp_") {
		t.Fatalf("unexpected review reply: %+v", reply)
	}
	artifacts, err := s.collab.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 || artifacts[0].Kind != "review" || artifacts[0].Summary != "needs_review" {
		t.Fatalf("missing review artifact: %+v err=%v", artifacts, err)
	}
}

func TestToolCallArtifactsPersistRedactedSummary(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, err := collaboration.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conversation, _, err := store.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Tool trace"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureActor(collaboration.Actor{ID: "agent-claude", Kind: "agent", Name: "Claude"}); err != nil {
		t.Fatal(err)
	}
	root, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Inspect the credentials safely"})
	if err != nil {
		t.Fatal(err)
	}
	turn, _, err := store.CreateTurn(collaboration.Turn{ID: "turn-tool-trace", ConversationID: conversation.ID, MessageID: root.ID, AgentID: "agent-claude", Provider: "claude", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	reply, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "I inspected the file.", Status: "responded", AgentTurnID: turn.ID})
	if err != nil {
		t.Fatal(err)
	}
	createToolCallArtifacts(store, conversation.ID, chat.Message{ID: reply.ID, ThreadID: reply.ThreadID}, turn, []provider.Event{
		{ID: "call-1", Provider: "claude", SessionID: "session-1", Kind: provider.EventToolCall, ToolName: "Read", ToolCategory: "read", CallID: "call-1", Arguments: map[string]any{"path": "/home/.aws/credentials", "token": "ghp_123456789012345678901234567890123456"}},
		{ID: "result-1", Provider: "claude", SessionID: "session-1", Kind: provider.EventToolResult, ParentCallID: "call-1", Status: "success", ResultPreview: "redacted file contents"},
	})
	artifacts, err := store.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 {
		t.Fatalf("artifacts=%+v err=%v", artifacts, err)
	}
	if artifacts[0].Kind != "tool_call" || artifacts[0].Title != "Tool call · Read" || !strings.Contains(artifacts[0].Summary, "completed") || strings.Contains(artifacts[0].Summary, "ghp_") || !strings.Contains(artifacts[0].Route, "/behavior/traces/claude/session-1") || artifacts[0].Sensitivity != "normal" {
		t.Fatalf("unexpected tool artifact: %+v", artifacts[0])
	}
}

func TestCausalityEvidenceProjectsIntoReplyThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, err := collaboration.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conversation, _, err := store.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Causality"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureActor(collaboration.Actor{ID: "agent-claude", Kind: "agent", Name: "Claude"}); err != nil {
		t.Fatal(err)
	}
	trigger, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Inspect the external input safely"})
	if err != nil {
		t.Fatal(err)
	}
	turn := collaboration.Turn{ID: "turn-causality", ConversationID: conversation.ID, MessageID: trigger.ID, AgentID: "agent-claude", Provider: "claude", SessionID: "session-causality", Status: "responded"}
	if _, _, err := store.CreateTurn(turn); err != nil {
		t.Fatal(err)
	}
	reply, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ThreadID: trigger.ID, ReplyToID: trigger.ID, ActorID: "agent-claude", ActorKind: "agent", Content: "I found a risk.", AgentTurnID: turn.ID, Status: "responded"})
	if err != nil {
		t.Fatal(err)
	}
	events := []provider.Event{
		{ID: "call-read", Provider: "claude", SessionID: turn.SessionID, Kind: provider.EventToolCall, ToolName: "Read", ToolCategory: "read", Sensitive: true, ResourcePaths: []string{"/home/.aws/credentials"}, Arguments: map[string]any{"token": "ghp_123456789012345678901234567890123456"}},
		{ID: "call-net", Provider: "claude", SessionID: turn.SessionID, Kind: provider.EventToolCall, ToolName: "WebFetch", ToolCategory: "network", ExternalDomains: []string{"example.com"}},
	}
	ref := causalityContextRef(trigger, turn, events)
	if ref.Kind != "causality" || !ref.Sensitive || !strings.Contains(ref.Snapshot, "temporal correlation only") || !strings.Contains(ref.Route, "/behavior/traces/claude/session-causality") || strings.Contains(ref.Snapshot, "ghp_") {
		t.Fatalf("unexpected causality ref: %+v", ref)
	}
	createCollaborationArtifacts(store, conversation.ID, chat.Message{ID: reply.ID, ThreadID: reply.ThreadID}, trigger, turn, events)
	artifacts, err := store.ListArtifacts(conversation.ID, localActorID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, artifact := range artifacts {
		if artifact.Kind == "causality" {
			found = true
			if !strings.Contains(artifact.Summary, "2 tool calls") || artifact.Sensitivity != "sensitive" {
				t.Fatalf("unexpected causality artifact: %+v", artifact)
			}
		}
	}
	if !found {
		t.Fatalf("causality artifact missing: %+v", artifacts)
	}
}

func TestLiveToolActivityPostsIntoOriginThread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, err := collaboration.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conversation, _, err := store.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Live activity"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureActor(collaboration.Actor{ID: "agent-codex", Kind: "agent", Name: "Codex"}); err != nil {
		t.Fatal(err)
	}
	root, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Inspect the repository"})
	if err != nil {
		t.Fatal(err)
	}
	server := &server{collab: store}
	server.postLiveToolActivity(conversation.ID, chat.Message{ID: root.ID}, chat.Turn{ID: "turn-live", Tool: "codex"}, provider.Event{
		ID: "call-live", Provider: "codex", SessionID: "session-live", Kind: provider.EventToolCall,
		ToolName: "Read", ToolCategory: "read", CallID: "call-live",
		Arguments: map[string]any{"path": "/home/.ssh/id_ed25519", "token": "ghp_123456789012345678901234567890123456"},
	}, nil)
	messages, err := store.ListMessages(conversation.ID, localActorID, 20)
	if err != nil {
		t.Fatal(err)
	}
	var activity collaboration.Message
	for _, message := range messages {
		if message.Status == "tool_call" {
			activity = message
			break
		}
	}
	if len(messages) != 2 || activity.ID == "" || activity.ThreadID != root.ID || activity.ReplyToID != root.ID || strings.Contains(activity.Content, "ghp_") {
		t.Fatalf("unexpected live activity messages: %+v", messages)
	}
}

func TestUsageArtifactPersistsTokenEvidence(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, err := collaboration.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conversation, _, err := store.CreateConversation(collaboration.Conversation{Kind: "dm", Name: "Usage evidence"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureActor(collaboration.Actor{ID: "agent-kimi", Kind: "agent", Name: "Kimi"}); err != nil {
		t.Fatal(err)
	}
	root, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: localActorID, ActorKind: "human", Content: "Summarize the session"})
	if err != nil {
		t.Fatal(err)
	}
	turn, _, err := store.CreateTurn(collaboration.Turn{ID: "turn-usage", ConversationID: conversation.ID, MessageID: root.ID, AgentID: "agent-kimi", Provider: "kimi", Status: "responded"})
	if err != nil {
		t.Fatal(err)
	}
	reply, _, err := store.AddMessage(collaboration.Message{ConversationID: conversation.ID, ActorID: "agent-kimi", ActorKind: "agent", Content: "Done", Status: "responded", AgentTurnID: turn.ID, ThreadID: root.ID, ReplyToID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	createUsageArtifact(store, conversation.ID, chat.Message{ID: reply.ID, ThreadID: root.ID}, turn, provider.Session{ID: "session-kimi", Tokens: provider.TokenUsage{InputTokens: 120, OutputTokens: 30, TotalTokens: 150, CacheReadTokens: 12}, EstCostUSD: 0.0042})
	artifacts, err := store.ListArtifacts(conversation.ID, localActorID)
	if err != nil || len(artifacts) != 1 {
		t.Fatalf("artifacts=%+v err=%v", artifacts, err)
	}
	if artifacts[0].Kind != "usage" || !strings.Contains(artifacts[0].Summary, "120 input") || !strings.Contains(artifacts[0].Summary, "$0.0042") || !strings.Contains(artifacts[0].Route, "/costs?session=session-kimi") {
		t.Fatalf("unexpected usage artifact: %+v", artifacts[0])
	}
}

func TestCollaborationMultipartAttachmentMessage(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := newServerState(config.Default(), nil, StartOpts{Bind: "127.0.0.1", Token: "test-token"})
	defer s.Close()
	conversation, _, err := s.collab.CreateConversation(collaboration.Conversation{Kind: "channel", Name: "Upload room"}, []collaboration.Membership{{ActorID: localActorID, Role: "owner"}})
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("content", "Review this file")
	part, err := writer.CreateFormFile("files", "../secrets.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("api_key=should-be-quarantined"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := localTestRequest(http.MethodPost, "/api/collaboration/conversations/"+conversation.ID+"/messages", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	messages, err := s.collab.ListMessages(conversation.ID, localActorID, 20)
	if err != nil || len(messages) != 1 || len(messages[0].Attachments) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	attachment := messages[0].Attachments[0]
	if attachment.Name != "secrets.txt" || attachment.Status != "quarantined" || attachment.Sensitivity != "sensitive" || len(messages[0].Context) != 1 || messages[0].Context[0].Kind != "attachment" {
		t.Fatalf("message=%+v attachment=%+v", messages[0], attachment)
	}
	decision := httptest.NewRecorder()
	decisionReq := localTestRequest(http.MethodPatch, "/api/collaboration/attachments/"+attachment.ID, strings.NewReader(`{"status":"ready"}`))
	mux.ServeHTTP(decision, decisionReq)
	if decision.Code != http.StatusOK || !strings.Contains(decision.Body.String(), `"status":"ready"`) {
		t.Fatalf("decision status=%d body=%s", decision.Code, decision.Body.String())
	}
	download := httptest.NewRecorder()
	mux.ServeHTTP(download, localTestRequest(http.MethodGet, "/api/collaboration/attachments/"+attachment.ID, nil))
	if download.Code != http.StatusOK || download.Body.String() != "api_key=should-be-quarantined" {
		t.Fatalf("download status=%d body=%q", download.Code, download.Body.String())
	}
}
