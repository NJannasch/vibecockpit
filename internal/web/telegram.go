package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/config"
	"vibecockpit/internal/sanitize"
)

const telegramAdapterName = "telegram"

var errTelegramRateLimited = errors.New("telegram adapter rate limit exceeded")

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

type telegramPhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int64  `json:"file_size"`
}

type telegramDocument struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

type telegramFile struct {
	FilePath string `json:"file_path"`
}

type telegramMessage struct {
	ID              int64               `json:"message_id"`
	From            *telegramUser       `json:"from"`
	Chat            telegramChat        `json:"chat"`
	MessageThreadID int64               `json:"message_thread_id"`
	Text            string              `json:"text"`
	Caption         string              `json:"caption"`
	Entities        []telegramEntity    `json:"entities"`
	CaptionEntities []telegramEntity    `json:"caption_entities"`
	Photo           []telegramPhotoSize `json:"photo"`
	Document        *telegramDocument   `json:"document"`
	ReplyToMessage  *telegramMessage    `json:"reply_to_message"`
}

type telegramReaction struct {
	Type          string `json:"type"`
	Emoji         string `json:"emoji"`
	CustomEmojiID string `json:"custom_emoji_id"`
}

type telegramMessageReaction struct {
	Chat        telegramChat       `json:"chat"`
	MessageID   int64              `json:"message_id"`
	User        *telegramUser      `json:"user"`
	NewReaction []telegramReaction `json:"new_reaction"`
	OldReaction []telegramReaction `json:"old_reaction"`
}

type telegramCallbackQuery struct {
	ID      string           `json:"id"`
	From    *telegramUser    `json:"from"`
	Data    string           `json:"data"`
	Message *telegramMessage `json:"message"`
}

type telegramUpdate struct {
	ID              int64                    `json:"update_id"`
	Message         *telegramMessage         `json:"message"`
	CallbackQuery   *telegramCallbackQuery   `json:"callback_query"`
	MessageReaction *telegramMessageReaction `json:"message_reaction"`
}

type telegramAdapterStatus struct {
	Adapter           string `json:"adapter"`
	Enabled           bool   `json:"enabled"`
	State             string `json:"state"`
	Error             string `json:"error,omitempty"`
	ConversationID    string `json:"conversationId,omitempty"`
	ConversationCount int    `json:"conversationCount,omitempty"`
	BotName           string `json:"botName,omitempty"`
	LastReceivedAt    string `json:"lastReceivedAt,omitempty"`
	LastDeliveredAt   string `json:"lastDeliveredAt,omitempty"`
}

func telegramExternalConversationID(chatID string, topicID int64) string {
	chatID = strings.TrimSpace(chatID)
	if topicID > 0 {
		return chatID + ":topic:" + strconv.FormatInt(topicID, 10)
	}
	return chatID
}

func telegramBaseConversationID(externalConversationID string) string {
	if index := strings.Index(externalConversationID, ":topic:"); index >= 0 {
		return externalConversationID[:index]
	}
	return externalConversationID
}

func telegramExternalTarget(externalConversationID string) (string, int64) {
	base := telegramBaseConversationID(externalConversationID)
	if index := strings.Index(externalConversationID, ":topic:"); index >= 0 {
		topicID, _ := strconv.ParseInt(externalConversationID[index+len(":topic:"):], 10, 64)
		return base, topicID
	}
	return base, 0
}

func (w *telegramWorker) conversationForExternal(externalConversationID string) string {
	if w == nil {
		return ""
	}
	if configured := strings.TrimSpace(w.cfg.Conversations[strings.TrimSpace(externalConversationID)]); configured != "" {
		return configured
	}
	if base := strings.TrimSpace(w.cfg.Conversations[telegramBaseConversationID(externalConversationID)]); base != "" {
		return base
	}
	return strings.TrimSpace(w.cfg.ConversationID)
}

func (w *telegramWorker) hasConfiguredRoute() bool {
	return w != nil && (strings.TrimSpace(w.cfg.ConversationID) != "" || len(w.cfg.Conversations) > 0)
}

func (w *telegramWorker) ensureConfiguredMappings() error {
	if w == nil || w.server == nil || w.server.collab == nil {
		return nil
	}
	for externalID, conversationID := range w.cfg.Conversations {
		externalID, conversationID = strings.TrimSpace(externalID), strings.TrimSpace(conversationID)
		if externalID == "" || conversationID == "" {
			continue
		}
		if _, _, err := w.server.collab.GetConversation(conversationID, localActorID); err != nil {
			return fmt.Errorf("telegram mapping %q: %w", externalID, err)
		}
		if err := w.server.collab.UpsertExternalMapping(telegramAdapterName, externalID, conversationID); err != nil {
			return err
		}
	}
	return nil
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

func (a *telegramAPI) getFile(ctx context.Context, fileID string) (telegramFile, error) {
	var file telegramFile
	err := a.call(ctx, "getFile", map[string]any{"file_id": strings.TrimSpace(fileID)}, &file)
	return file, err
}

func (a *telegramAPI) downloadFile(ctx context.Context, filePath string, maxBytes int64) ([]byte, string, error) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" || filepath.IsAbs(filePath) || strings.Contains(filePath, "\x00") {
		return nil, "", errors.New("telegram file path is invalid")
	}
	for _, part := range strings.Split(filepath.ToSlash(filePath), "/") {
		if part == ".." || part == "" {
			return nil, "", errors.New("telegram file path is unsafe")
		}
	}
	if maxBytes <= 0 {
		maxBytes = 20 * 1024 * 1024
	}
	parts := strings.Split(filepath.ToSlash(filePath), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+"/file/bot"+a.token+"/"+strings.Join(parts, "/"), nil)
	if err != nil {
		return nil, "", err
	}
	response, err := a.client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, "", fmt.Errorf("telegram file download: %s", response.Status)
	}
	if response.ContentLength > maxBytes {
		return nil, "", fmt.Errorf("telegram attachment exceeds %d bytes", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("telegram attachment exceeds %d bytes", maxBytes)
	}
	return data, strings.TrimSpace(response.Header.Get("Content-Type")), nil
}

func (a *telegramAPI) updates(ctx context.Context, offset int64, timeout int) ([]telegramUpdate, error) {
	var updates []telegramUpdate
	if timeout <= 0 || timeout > 50 {
		timeout = 25
	}
	return updates, a.call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         timeout,
		"allowed_updates": []string{"message", "callback_query", "message_reaction"},
	}, &updates)
}

func (a *telegramAPI) sendAttachment(ctx context.Context, chatID string, topicID int64, attachment collaboration.Attachment) error {
	if a == nil || a.token == "" {
		return errors.New("telegram bot token is not configured")
	}
	if attachment.Status != "ready" {
		return fmt.Errorf("attachment %q is not cleared for external delivery", attachment.Name)
	}
	file, err := os.Open(attachment.StoragePath)
	if err != nil {
		return err
	}
	defer file.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("chat_id", chatID)
	if topicID > 0 {
		_ = writer.WriteField("message_thread_id", strconv.FormatInt(topicID, 10))
	}
	if attachment.Name != "" {
		_ = writer.WriteField("caption", attachment.Name)
	}
	part, err := writer.CreateFormFile("document", filepath.Base(attachment.Name))
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, file); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/bot"+a.token+"/sendDocument", &body)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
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
		return fmt.Errorf("telegram sendDocument: %s", envelope.Description)
	}
	return nil
}

func (a *telegramAPI) sendMessage(ctx context.Context, chatID, text string) error {
	return a.sendMessageMarkup(ctx, chatID, text, nil)
}

func (a *telegramAPI) sendMessageMarkup(ctx context.Context, chatID, text string, replyMarkup any) error {
	return a.sendMessageMarkupToTopic(ctx, chatID, 0, text, replyMarkup)
}

func (a *telegramAPI) sendMessageMarkupToTopic(ctx context.Context, chatID string, topicID int64, text string, replyMarkup any) error {
	if len([]rune(text)) == 0 {
		return nil
	}
	for index, chunk := range telegramChunks(text, 4096) {
		params := map[string]any{"chat_id": chatID, "text": chunk}
		if topicID > 0 {
			params["message_thread_id"] = topicID
		}
		if index == 0 && replyMarkup != nil {
			params["reply_markup"] = replyMarkup
		}
		if err := a.call(ctx, "sendMessage", params, nil); err != nil {
			return err
		}
	}
	return nil
}

func (a *telegramAPI) answerCallbackQuery(ctx context.Context, callbackID, text string) error {
	return a.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": callbackID, "text": text, "show_alert": false}, nil)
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

	cancel                    context.CancelFunc
	done                      chan struct{}
	mu                        sync.RWMutex
	status                    telegramAdapterStatus
	rateMu                    sync.Mutex
	inboundRate, outboundRate []time.Time
	offset                    int64
	botID                     int64
	botName                   string
}

func newTelegramWorker(s *server) *telegramWorker {
	cfg := s.cfg.Telegram
	status := telegramAdapterStatus{Adapter: telegramAdapterName, Enabled: cfg.Enabled, State: "disabled", ConversationID: strings.TrimSpace(cfg.ConversationID), ConversationCount: len(cfg.Conversations)}
	worker := &telegramWorker{server: s, cfg: cfg, api: newTelegramAPI(cfg), done: make(chan struct{}), status: status}
	if !cfg.Enabled {
		worker.status.Error = "Telegram adapter is disabled"
	} else if worker.api.token == "" {
		worker.status.State = "misconfigured"
		worker.status.Error = "set VIBECOCKPIT_TELEGRAM_BOT_TOKEN"
	} else if !worker.hasConfiguredRoute() {
		worker.status.State = "misconfigured"
		worker.status.Error = "set telegram.conversation_id or telegram.conversations"
	}
	return worker
}

func (w *telegramWorker) start() {
	if w == nil || !w.cfg.Enabled || w.api.token == "" || !w.hasConfiguredRoute() {
		return
	}
	if err := w.ensureConfiguredMappings(); err != nil {
		w.setState("misconfigured", err.Error())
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

func (w *telegramWorker) consumeRate(direction string) bool {
	limit := w.cfg.RateLimitPerMinute
	if limit <= 0 {
		limit = 60
	}
	nowValue := time.Now()
	cutoff := nowValue.Add(-time.Minute)
	w.rateMu.Lock()
	defer w.rateMu.Unlock()
	window := &w.inboundRate
	if direction == "outbound" {
		window = &w.outboundRate
	}
	kept := (*window)[:0]
	for _, timestamp := range *window {
		if timestamp.After(cutoff) {
			kept = append(kept, timestamp)
		}
	}
	*window = kept
	if len(*window) >= limit {
		return false
	}
	*window = append(*window, nowValue)
	return true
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
		if err := w.handleUpdate(ctx, update); err != nil {
			if errors.Is(err, errTelegramRateLimited) {
				w.setState("rate_limited", err.Error())
				return err
			}
			w.setState("error", err.Error())
		}
		if update.ID >= w.offset {
			w.offset = update.ID + 1
		}
	}
	return w.deliverOutbox(ctx)
}

type telegramMediaSpec struct {
	FileID    string
	Name      string
	MediaType string
	SizeBytes int64
	Label     string
}

func telegramMediaSpecFor(message *telegramMessage) *telegramMediaSpec {
	if message == nil {
		return nil
	}
	if len(message.Photo) > 0 {
		photo := message.Photo[len(message.Photo)-1]
		if photo.FileID == "" {
			return nil
		}
		return &telegramMediaSpec{FileID: photo.FileID, Name: "telegram-" + photo.FileID + ".jpg", MediaType: "image/jpeg", SizeBytes: photo.FileSize, Label: "Telegram photo"}
	}
	if message.Document != nil && message.Document.FileID != "" {
		name := sanitize.Text(message.Document.FileName)
		if name == "" {
			name = "telegram-" + message.Document.FileID
		}
		mediaType := sanitize.Text(message.Document.MimeType)
		return &telegramMediaSpec{FileID: message.Document.FileID, Name: name, MediaType: mediaType, SizeBytes: message.Document.FileSize, Label: "Telegram document · " + name}
	}
	return nil
}

func telegramMediaContext(message *telegramMessage) *collaboration.ContextRef {
	spec := telegramMediaSpecFor(message)
	if spec == nil {
		return nil
	}
	snapshot := spec.MediaType
	if spec.SizeBytes > 0 {
		snapshot = fmt.Sprintf("%s · %d bytes", snapshot, spec.SizeBytes)
	}
	return &collaboration.ContextRef{Kind: "external-media", EntityID: "telegram:" + spec.FileID, Label: spec.Label, Snapshot: snapshot, Source: telegramAdapterName, Availability: "external", Resolved: true, Authorized: true}
}

func (w *telegramWorker) attachmentDir() string {
	if configured := strings.TrimSpace(w.cfg.AttachmentDir); configured != "" {
		return configured
	}
	if w != nil && w.server != nil && w.server.collab != nil {
		return filepath.Join(filepath.Dir(w.server.collab.Path()), "attachments", "telegram")
	}
	return filepath.Join(os.TempDir(), "vibecockpit-telegram-attachments")
}

func (w *telegramWorker) quarantineTelegramMedia(ctx context.Context, message *telegramMessage) (*collaboration.Attachment, *collaboration.ContextRef) {
	spec := telegramMediaSpecFor(message)
	ref := telegramMediaContext(message)
	if spec == nil || ref == nil {
		return nil, nil
	}
	file, err := w.api.getFile(ctx, spec.FileID)
	if err != nil {
		ref.Availability, ref.Authorized, ref.Reason = "unavailable", false, "Telegram file metadata could not be retrieved"
		return nil, ref
	}
	maxBytes := w.cfg.AttachmentMaxBytes
	if maxBytes <= 0 || maxBytes > 20*1024*1024 {
		maxBytes = 20 * 1024 * 1024
	}
	data, remoteType, err := w.api.downloadFile(ctx, file.FilePath, maxBytes)
	if err != nil {
		ref.Availability, ref.Authorized, ref.Reason = "unavailable", false, "Telegram file could not be quarantined"
		return nil, ref
	}
	mediaType := spec.MediaType
	if remoteType != "" {
		if parsed, _, parseErr := mime.ParseMediaType(remoteType); parseErr == nil {
			mediaType = parsed
		}
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	name := filepath.Base(strings.ReplaceAll(spec.Name, "\\", "/"))
	if name == "" || name == "." || name == ".." {
		name = "telegram-" + spec.FileID
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	dir := w.attachmentDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		ref.Availability, ref.Authorized, ref.Reason = "unavailable", false, "Attachment quarantine storage is unavailable"
		return nil, ref
	}
	tmp, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		ref.Availability, ref.Authorized, ref.Reason = "unavailable", false, "Attachment quarantine storage is unavailable"
		return nil, ref
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return nil, ref
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, ref
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, ref
	}
	if err := tmp.Close(); err != nil {
		return nil, ref
	}
	finalPath := filepath.Join(dir, hash+filepath.Ext(name))
	if err := os.Rename(tmpPath, finalPath); err != nil && !os.IsExist(err) {
		return nil, ref
	}
	status, sensitivity := "quarantined", ""
	lower := bytes.ToLower(data)
	for _, marker := range [][]byte{[]byte("api_key="), []byte("access_token="), []byte("password="), []byte("private_key="), []byte("secret=")} {
		if bytes.Contains(lower, marker) {
			sensitivity = "sensitive"
			break
		}
	}
	attachment := &collaboration.Attachment{ID: collaboration.NewAttachmentID(), Name: name, MediaType: mediaType, SizeBytes: int64(len(data)), SHA256: hash, Status: status, Sensitivity: sensitivity, ExternalSource: telegramAdapterName, ExternalFileID: spec.FileID, StoragePath: finalPath}
	ref.EntityID = "attachment:" + attachment.ID
	ref.Label = name
	ref.Snapshot = fmt.Sprintf("%s · %d bytes · quarantined", mediaType, len(data))
	ref.Route = "/api/collaboration/attachments/" + attachment.ID
	ref.Availability, ref.Authorized, ref.Reason = "quarantined", true, ""
	return attachment, ref
}

func telegramReactionKind(reaction telegramReaction) string {
	if reaction.Type == "emoji" && reaction.Emoji != "" {
		return reaction.Emoji
	}
	if reaction.Type == "custom_emoji" && reaction.CustomEmojiID != "" {
		return "custom:" + reaction.CustomEmojiID
	}
	return ""
}

func (w *telegramWorker) handleReaction(ctx context.Context, update *telegramMessageReaction) error {
	if update == nil || update.User == nil || update.Chat.ID == 0 || update.MessageID == 0 {
		return nil
	}
	chatID := strconv.FormatInt(update.Chat.ID, 10)
	userID := strconv.FormatInt(update.User.ID, 10)
	isGroup := update.Chat.Type == "group" || update.Chat.Type == "supergroup"
	if !w.allowed(userID, chatID, isGroup) {
		return nil
	}
	externalID := chatID + ":" + strconv.FormatInt(update.MessageID, 10)
	message, err := w.server.collab.FindMessageByExternal(telegramAdapterName, externalID, localActorID)
	if err != nil {
		return nil
	}
	externalConversationID := strings.TrimSpace(message.ExternalConversationID)
	if externalConversationID == "" {
		externalConversationID = chatID
	}
	if telegramBaseConversationID(externalConversationID) != chatID || w.conversationForExternal(externalConversationID) != message.ConversationID {
		return nil
	}
	if err := w.server.collab.EnsureActor(collaboration.Actor{ID: "external-telegram", Kind: "external", Name: "Telegram reactions"}); err != nil {
		return err
	}
	_, members, membershipErr := w.server.collab.GetConversation(message.ConversationID, localActorID)
	if membershipErr != nil {
		return membershipErr
	}
	memberExists := false
	for _, member := range members {
		if member.ActorID == "external-telegram" {
			memberExists = true
			break
		}
	}
	if !memberExists {
		if _, _, err := w.server.collab.AddMember(message.ConversationID, localActorID, "external-telegram", "bot"); err != nil {
			return err
		}
	}
	for _, oldReaction := range update.OldReaction {
		if kind := telegramReactionKind(oldReaction); kind != "" {
			_, _ = w.server.collab.RemoveReaction(message.ID, "external-telegram", kind)
		}
	}
	for _, newReaction := range update.NewReaction {
		kind := telegramReactionKind(newReaction)
		if kind == "" {
			continue
		}
		reaction, event, setErr := w.server.collab.SetReaction(message.ID, "external-telegram", kind)
		if setErr != nil {
			return setErr
		}
		w.server.dispatchReactionWatchers(message.ID, reaction, event)
	}
	_ = ctx
	return nil
}

func (w *telegramWorker) handleCallback(ctx context.Context, callback *telegramCallbackQuery) error {
	if callback == nil || callback.From == nil || callback.Message == nil || callback.Message.Chat.ID == 0 {
		return nil
	}
	chatID := strconv.FormatInt(callback.Message.Chat.ID, 10)
	userID := strconv.FormatInt(callback.From.ID, 10)
	isGroup := callback.Message.Chat.Type == "group" || callback.Message.Chat.Type == "supergroup"
	if !w.allowed(userID, chatID, isGroup) {
		_ = w.api.answerCallbackQuery(ctx, callback.ID, "Not authorized")
		return nil
	}
	parts := strings.Split(callback.Data, ":")
	if len(parts) != 4 || parts[0] != "vibecockpit" || parts[1] != "approval" {
		_ = w.api.answerCallbackQuery(ctx, callback.ID, "Unknown action")
		return nil
	}
	approvalID := strings.TrimSpace(parts[2])
	scope := strings.TrimSpace(parts[3])
	externalConversationID := telegramExternalConversationID(chatID, callback.Message.MessageThreadID)
	mappedConversation, err := w.server.collab.MappedConversation(telegramAdapterName, externalConversationID)
	if err != nil {
		_ = w.api.answerCallbackQuery(ctx, callback.ID, "Chat mapping is no longer active")
		return nil
	}
	approval, err := w.server.collab.GetApproval(approvalID, localActorID)
	if err != nil || approval.ConversationID != mappedConversation {
		_ = w.api.answerCallbackQuery(ctx, callback.ID, "Approval is unavailable")
		return nil
	}
	decision := collaboration.ApprovalDenied
	if scope == collaboration.ApprovalScopeOnce || scope == collaboration.ApprovalScopeConversation {
		decision = collaboration.ApprovalApproved
	} else if scope != "deny" {
		_ = w.api.answerCallbackQuery(ctx, callback.ID, "Unknown approval scope")
		return nil
	}
	decisionScope := scope
	if decision == collaboration.ApprovalDenied {
		decisionScope = ""
	}
	response, err := w.server.decideCollaborationApproval(approvalID, decision, decisionScope)
	if err != nil {
		if strings.Contains(err.Error(), "already") {
			_ = w.api.answerCallbackQuery(ctx, callback.ID, "Already decided")
			return nil
		}
		_ = w.api.answerCallbackQuery(ctx, callback.ID, "Approval failed")
		return err
	}
	_ = response
	label := "Denied"
	if decision == collaboration.ApprovalApproved {
		label = "Approved; agent resuming"
		if scope == collaboration.ApprovalScopeConversation {
			label = "Approved for this conversation for 24h"
		}
	}
	if err := w.api.answerCallbackQuery(ctx, callback.ID, label); err != nil {
		w.setState("degraded", err.Error())
	}
	return w.api.sendMessage(ctx, chatID, label+".")
}

func (w *telegramWorker) handleUpdate(ctx context.Context, update telegramUpdate) error {
	if !w.consumeRate("inbound") {
		return errTelegramRateLimited
	}
	if update.CallbackQuery != nil {
		return w.handleCallback(ctx, update.CallbackQuery)
	}
	if update.MessageReaction != nil {
		return w.handleReaction(ctx, update.MessageReaction)
	}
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
	mediaContext := telegramMediaContext(message)
	attachment, downloadedContext := w.quarantineTelegramMedia(ctx, message)
	if downloadedContext != nil {
		mediaContext = downloadedContext
	}
	if content == "" && mediaContext != nil {
		content = "[" + mediaContext.Label + "]"
	}
	if content == "" {
		return nil
	}
	if err := w.api.typing(ctx, chatID); err != nil {
		// Typing is advisory; an unavailable indicator must not drop a message.
		w.setState("degraded", err.Error())
	}
	externalConversationID := telegramExternalConversationID(chatID, message.MessageThreadID)
	conversationID := w.conversationForExternal(externalConversationID)
	if conversationID == "" {
		return fmt.Errorf("telegram chat %q is not mapped to a conversation", externalConversationID)
	}
	if _, _, err := w.server.collab.GetConversation(conversationID, localActorID); err != nil {
		return fmt.Errorf("telegram conversation %q: %w", conversationID, err)
	}
	if err := w.server.collab.UpsertExternalMapping(telegramAdapterName, externalConversationID, conversationID); err != nil {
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
		ExternalSource: telegramAdapterName, ExternalConversationID: externalConversationID, ExternalMessageID: externalMessageID,
		Attachments: func() []collaboration.Attachment {
			if attachment == nil {
				return nil
			}
			return []collaboration.Attachment{*attachment}
		}(),
		Context: func() []collaboration.ContextRef {
			if mediaContext == nil {
				return nil
			}
			return []collaboration.ContextRef{*mediaContext}
		}(),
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
	mappings, err := w.server.collab.ListExternalMappings(telegramAdapterName)
	if err != nil {
		return err
	}
	for _, mapping := range mappings {
		if err := w.server.collab.SyncExternalOutbox(telegramAdapterName, mapping.ConversationID, mapping.ExternalConversationID); err != nil {
			return err
		}
		items, err := w.server.collab.ClaimExternalOutbox(telegramAdapterName, mapping.ConversationID, localActorID, "", 20)
		if err != nil {
			return err
		}
		for _, item := range items {
			var markup any
			if item.Message.Status == "waiting_approval" {
				if approvals, approvalErr := w.server.collab.ListApprovals(mapping.ConversationID, localActorID); approvalErr == nil {
					for _, approval := range approvals {
						if approval.MessageID == item.Message.ID && approval.State == collaboration.ApprovalPending {
							markup = telegramApprovalKeyboard(approval.ID)
							break
						}
					}
				}
			}
			targetChatID, targetTopicID := telegramExternalTarget(item.ExternalConversationID)
			deliveryErr := error(nil)
			if !w.consumeRate("outbound") {
				deliveryErr = errTelegramRateLimited
			} else {
				deliveryErr = w.api.sendMessageMarkupToTopic(ctx, targetChatID, targetTopicID, sanitize.Text(item.Message.Content), markup)
			}
			if deliveryErr == nil {
				for _, attachment := range item.Message.Attachments {
					if !w.consumeRate("outbound") {
						deliveryErr = errTelegramRateLimited
						break
					}
					if err := w.api.sendAttachment(ctx, targetChatID, targetTopicID, attachment); err != nil {
						deliveryErr = err
						break
					}
				}
			}
			if completeErr := w.server.collab.CompleteExternalDelivery(telegramAdapterName, item.Message.ID, deliveryErr == nil, errorString(deliveryErr)); completeErr != nil && deliveryErr == nil {
				deliveryErr = completeErr
			}
			if deliveryErr != nil {
				w.setState("degraded", deliveryErr.Error())
				continue
			}
			w.mu.Lock()
			w.status.LastDeliveredAt = time.Now().UTC().Format(time.RFC3339Nano)
			w.mu.Unlock()
		}
	}
	return nil
}

func telegramApprovalKeyboard(approvalID string) map[string]any {
	return map[string]any{"inline_keyboard": [][]map[string]string{{
		{"text": "Approve once", "callback_data": "vibecockpit:approval:" + approvalID + ":once"},
		{"text": "Allow 24h", "callback_data": "vibecockpit:approval:" + approvalID + ":conversation"},
		{"text": "Deny", "callback_data": "vibecockpit:approval:" + approvalID + ":deny"},
	}}}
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
