package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/config"
	"vibecockpit/internal/sanitize"
)

const telegramAdapterName = "telegram"

type telegramAPI struct {
	token  string
	base   string
	client *http.Client
}

type telegramResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
}

type telegramUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type telegramChat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

type telegramEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

type telegramMessage struct {
	ID              int64            `json:"message_id"`
	From            *telegramUser    `json:"from"`
	Chat            telegramChat     `json:"chat"`
	MessageThreadID int64            `json:"message_thread_id"`
	Text            string           `json:"text"`
	Caption         string           `json:"caption"`
	Entities        []telegramEntity `json:"entities"`
	CaptionEntities []telegramEntity `json:"caption_entities"`
	ReplyToMessage  *telegramMessage `json:"reply_to_message"`
}

type telegramUpdate struct {
	ID      int64            `json:"update_id"`
	Message *telegramMessage `json:"message"`
}

type telegramAdapterStatus struct {
	Adapter         string `json:"adapter"`
	Enabled         bool   `json:"enabled"`
	State           string `json:"state"`
	Error           string `json:"error,omitempty"`
	ConversationID  string `json:"conversationId,omitempty"`
	BotName         string `json:"botName,omitempty"`
	LastReceivedAt  string `json:"lastReceivedAt,omitempty"`
	LastDeliveredAt string `json:"lastDeliveredAt,omitempty"`
}

func newTelegramAPI(cfg config.TelegramConfig) *telegramAPI {
	base := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	token := strings.TrimSpace(cfg.BotToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("VIBECOCKPIT_TELEGRAM_BOT_TOKEN"))
	}
	return &telegramAPI{token: token, base: base, client: &http.Client{Timeout: 40 * time.Second}}
}

func (a *telegramAPI) call(ctx context.Context, method string, params map[string]any, result any) error {
	if a == nil || a.token == "" {
		return errors.New("telegram bot token is not configured")
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/bot"+a.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := a.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var envelope telegramResponse
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || !envelope.OK {
		if envelope.Description == "" {
			envelope.Description = response.Status
		}
		return fmt.Errorf("telegram %s: %s", method, envelope.Description)
	}
	if result != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return fmt.Errorf("telegram %s response: %w", method, err)
		}
	}
	return nil
}

func (a *telegramAPI) getMe(ctx context.Context) (telegramUser, error) {
	var user telegramUser
	return user, a.call(ctx, "getMe", map[string]any{}, &user)
}

func (a *telegramAPI) updates(ctx context.Context, offset int64, timeout int) ([]telegramUpdate, error) {
	var updates []telegramUpdate
	if timeout <= 0 || timeout > 50 {
		timeout = 25
	}
	return updates, a.call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         timeout,
		"allowed_updates": []string{"message"},
	}, &updates)
}

func (a *telegramAPI) sendMessage(ctx context.Context, chatID, text string) error {
	if len([]rune(text)) == 0 {
		return nil
	}
	for _, chunk := range telegramChunks(text, 4096) {
		if err := a.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": chunk}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (a *telegramAPI) typing(ctx context.Context, chatID string) error {
	return a.call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": "typing"}, nil)
}

func telegramChunks(text string, max int) []string {
	runes := []rune(text)
	if len(runes) <= max {
		return []string{text}
	}
	chunks := make([]string, 0, (len(runes)+max-1)/max)
	for len(runes) > 0 {
		n := max
		if len(runes) < n {
			n = len(runes)
		}
		chunks = append(chunks, string(runes[:n]))
		runes = runes[n:]
	}
	return chunks
}

type telegramWorker struct {
	server *server
	cfg    config.TelegramConfig
	api    *telegramAPI

	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.RWMutex
	status  telegramAdapterStatus
	offset  int64
	botID   int64
	botName string
}

func newTelegramWorker(s *server) *telegramWorker {
	cfg := s.cfg.Telegram
	status := telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: cfg.Enabled, State: "disabled", ConversationID: strings.TrimSpace(cfg.ConversationID)}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: status}
	if !cfg.Enabled {
		worker.status.Error = "Telegram adapter is disabled"
	} else if worker.api.token == "" {
		worker.status.State = "misconfigured"
		worker.status.Error = "set VIBECOCKPIT_TELEGRAM_BOT_TOKEN"
	} else if strings.TrimSpace(cfg.ConversationID) == "" {
		worker.status.State = "misconfigured"
		worker.status.Error = "set telegram.conversation_id"
	}
	return worker
}

func (w *telegramWorker) start() {
	if w == nil || !w.cfg.Enabled || w.api.token == "" || strings.TrimSpace(w.cfg.ConversationID) == "" {
		return
	}
	ctx, cancel := context.WithCancel(w.server.ctx)
	w.cancel = cancel
	w.setState("connecting", "")
	go func() {
		defer close(w.done)
		w.run(ctx)
	}()
}

func (w *telegramWorker) stop() {
	if w == nil {
		return
	}
	if w.cancel != nil {
		w.cancel()
		select {
		case <-w.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (w *telegramWorker) setState(state, errText string) {
	w.mu.Lock()
	w.status.State = state
	w.status.Error = strings.TrimSpace(errText)
	w.mu.Unlock()
}

func (w *telegramWorker) snapshot() telegramAdapterStatus {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.status
}

func (w *telegramWorker) run(ctx context.Context) {
	me, err := w.api.getMe(ctx)
	if err != nil {
		w.setState("error", err.Error())
		return
	}
	w.mu.Lock()
	w.botID = me.ID
	w.botName = me.Username
	w.status.BotName = me.Username
	w.status.State = "connected"
	w.status.Error = ""
	w.mu.Unlock()
	for {
		if err := w.pollOnce(ctx); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				w.setState("stopped", "")
				return
			}
			w.setState("error", err.Error())
			select {
			case <-ctx.Done():
				w.setState("stopped", "")
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		w.setState("connected", "")
	}
}

func (w *telegramWorker) pollOnce(ctx context.Context) error {
	timeout := w.cfg.PollTimeoutSeconds
	if timeout <= 0 {
		timeout = 25
	}
	pollCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout+10)*time.Second)
	updates, err := w.api.updates(pollCtx, w.offset, timeout)
	cancel()
	if err != nil {
		return err
	}
	for _, update := range updates {
		if update.ID >= w.offset {
			w.offset = update.ID + 1
		}
		if err := w.handleUpdate(ctx, update); err != nil {
			w.setState("error", err.Error())
		}
	}
	return w.deliverOutbox(ctx)
}

func (w *telegramWorker) handleUpdate(ctx context.Context, update telegramUpdate) error {
	message := update.Message
	if message == nil || message.From == nil || message.Chat.ID == 0 {
		return nil
	}
	chatID := strconv.FormatInt(message.Chat.ID, 10)
	userID := strconv.FormatInt(message.From.ID, 10)
	isGroup := message.Chat.Type == "group" || message.Chat.Type == "supergroup"
	if !w.allowed(userID, chatID, isGroup) || (isGroup && w.cfg.RequireMentionGroups && !w.mentioned(message)) {
		return nil
	}
	content := strings.TrimSpace(message.Text)
	if content == "" {
		content = strings.TrimSpace(message.Caption)
	}
	content = w.stripMention(content)
	if content == "" {
		return nil
	}
	if err := w.api.typing(ctx, chatID); err != nil {
		// Typing is advisory; an unavailable indicator must not drop a message.
		w.setState("degraded", err.Error())
	}
	conversationID := strings.TrimSpace(w.cfg.ConversationID)
	if _, _, err := w.server.collab.GetConversation(conversationID, localActorID); err != nil {
		return fmt.Errorf("telegram conversation %q: %w", conversationID, err)
	}
	if err := w.server.collab.UpsertExternalMapping(telegramAdapterName, chatID, conversationID); err != nil {
		return err
	}
	externalMessageID := chatID + ":" + strconv.FormatInt(message.ID, 10)
	if existing, err := w.server.collab.FindMessageByExternal(telegramAdapterName, externalMessageID, localActorID); err == nil {
		_ = existing
		return nil
	}
	actorName := "Telegram"
	if message.From.Username != "" {
		actorName += " · " + message.From.Username
	}
	if err := w.server.collab.EnsureActor(collaboration.Actor{ID: "external-telegram", Kind: "external", Name: actorName}); err != nil {
		return err
	}
	threadID, replyToID := "", ""
	if message.ReplyToMessage != nil {
		replyExternalID := chatID + ":" + strconv.FormatInt(message.ReplyToMessage.ID, 10)
		if reply, err := w.server.collab.FindMessageByExternal(telegramAdapterName, replyExternalID, localActorID); err == nil {
			replyToID = reply.ID
			threadID = firstNonEmpty(reply.ThreadID, reply.ID)
		}
	}
	stored, _, err := w.server.collab.AddMessage(collaboration.Message{
		ConversationID: conversationID, ThreadID: threadID, ReplyToID: replyToID,
		ActorID: "external-telegram", ActorKind: "external", Content: sanitize.Text(content), Status: "sent",
		ExternalSource: telegramAdapterName, ExternalMessageID: externalMessageID,
	})
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.status.LastReceivedAt = time.Now().UTC().Format(time.RFC3339Nano)
	w.mu.Unlock()
	w.server.dispatchWatchersForMessage(conversationID, stored, "message")
	return nil
}

func (w *telegramWorker) deliverOutbox(ctx context.Context) error {
	conversationID := strings.TrimSpace(w.cfg.ConversationID)
	externalConversationID, err := w.server.collab.ExternalConversation(telegramAdapterName, conversationID)
	if err != nil {
		return nil // No inbound Telegram mapping yet.
	}
	if err := w.server.collab.SyncExternalOutbox(telegramAdapterName, conversationID, externalConversationID); err != nil {
		return err
	}
	items, err := w.server.collab.ClaimExternalOutbox(telegramAdapterName, conversationID, localActorID, "", 20)
	if err != nil {
		return err
	}
	for _, item := range items {
		err := w.api.sendMessage(ctx, item.ExternalConversationID, sanitize.Text(item.Message.Content))
		if completeErr := w.server.collab.CompleteExternalDelivery(telegramAdapterName, item.Message.ID, err == nil, errorString(err)); completeErr != nil && err == nil {
			err = completeErr
		}
		if err != nil {
			w.setState("degraded", err.Error())
			continue
		}
		w.mu.Lock()
		w.status.LastDeliveredAt = time.Now().UTC().Format(time.RFC3339Nano)
		w.mu.Unlock()
	}
	return nil
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (w *telegramWorker) allowed(userID, chatID string, group bool) bool {
	if group {
		groupOK := false
		for _, allowed := range w.cfg.AllowedGroups {
			if allowed == "*" || allowed == chatID {
				groupOK = true
				break
			}
		}
		if !groupOK || len(w.cfg.AllowedUsers) == 0 {
			return false
		}
	}
	for _, allowed := range w.cfg.AllowedUsers {
		if allowed == "*" || allowed == userID {
			return true
		}
	}
	return false
}

func (w *telegramWorker) mentioned(message *telegramMessage) bool {
	if w.botName == "" {
		return false
	}
	needle := "@" + strings.ToLower(w.botName)
	return strings.Contains(strings.ToLower(message.Text), needle)
}

func (w *telegramWorker) stripMention(content string) string {
	if w.botName == "" {
		return content
	}
	needle := "@" + strings.ToLower(w.botName)
	lower := strings.ToLower(content)
	if index := strings.Index(lower, needle); index >= 0 {
		content = content[:index] + content[index+len(needle):]
	}
	return strings.TrimSpace(content)
}

func (s *server) startTelegramAdapter() {
	if s == nil || s.collab == nil {
		return
	}
	s.telegram = newTelegramWorker(s)
	s.telegram.start()
}

func (s *server) handleCollaborationAdapters(w http.ResponseWriter, r *http.Request) {
	if s.telegram == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]telegramAdapterStatus{{Adapter: telegramAdapterName, Enabled: false, State: "disabled", Error: "Telegram adapter is disabled"}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode([]telegramAdapterStatus{s.telegram.snapshot()})
}
