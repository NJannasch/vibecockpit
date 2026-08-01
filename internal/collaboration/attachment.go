package collaboration

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var attachmentHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func NewAttachmentID() string { return newID("att") }

func attachmentDownloadRoute(attachment Attachment) string {
	if attachment.StoragePath == "" || attachment.Status == "deleted" || attachment.Status == "rejected" {
		return ""
	}
	return "/api/collaboration/attachments/" + attachment.ID
}

func normalizeAttachment(attachment Attachment, conversationID, messageID, threadID string) (Attachment, error) {
	attachment.ID = strings.TrimSpace(attachment.ID)
	if attachment.ID == "" {
		attachment.ID = newID("att")
	}
	attachment.ConversationID = conversationID
	attachment.MessageID = messageID
	attachment.ThreadID = threadID
	attachment.Name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(attachment.Name, "\\", "/")))
	if attachment.Name == "" || attachment.Name == "." || attachment.Name == ".." {
		attachment.Name = "attachment"
	}
	if len(attachment.Name) > 255 || strings.ContainsAny(attachment.Name, "\x00\r\n") {
		return Attachment{}, errors.New("attachment name is invalid")
	}
	attachment.MediaType = strings.TrimSpace(attachment.MediaType)
	if len(attachment.MediaType) > 120 || strings.ContainsAny(attachment.MediaType, "\x00\r\n") {
		return Attachment{}, errors.New("attachment media type is invalid")
	}
	if attachment.SizeBytes < 0 || attachment.SizeBytes > 100*1024*1024 {
		return Attachment{}, errors.New("attachment size is outside the supported range")
	}
	attachment.SHA256 = strings.ToLower(strings.TrimSpace(attachment.SHA256))
	if attachment.SHA256 != "" && !attachmentHashPattern.MatchString(attachment.SHA256) {
		return Attachment{}, errors.New("attachment hash is invalid")
	}
	attachment.StoragePath = strings.TrimSpace(attachment.StoragePath)
	if strings.ContainsAny(attachment.StoragePath, "\x00\r\n") {
		return Attachment{}, errors.New("attachment storage path is invalid")
	}
	attachment.Status = strings.ToLower(strings.TrimSpace(attachment.Status))
	if attachment.Status == "" {
		attachment.Status = "quarantined"
	}
	switch attachment.Status {
	case "quarantined", "ready", "rejected", "deleted", "remote":
	default:
		return Attachment{}, fmt.Errorf("unknown attachment status %q", attachment.Status)
	}
	attachment.Sensitivity = strings.TrimSpace(attachment.Sensitivity)
	if len(attachment.Sensitivity) > 40 {
		return Attachment{}, errors.New("attachment sensitivity is too long")
	}
	attachment.ExternalSource = strings.TrimSpace(attachment.ExternalSource)
	attachment.ExternalFileID = strings.TrimSpace(attachment.ExternalFileID)
	if len(attachment.ExternalSource) > 80 || len(attachment.ExternalFileID) > 512 {
		return Attachment{}, errors.New("attachment external identity is too long")
	}
	if attachment.StoragePath == "" && (attachment.Status != "remote" || attachment.ExternalSource == "" || attachment.ExternalFileID == "") {
		return Attachment{}, errors.New("attachment storage path is required unless the attachment is remote")
	}
	attachment.Route = ""
	if attachment.StoragePath != "" && attachment.Status != "deleted" && attachment.Status != "rejected" {
		attachment.Route = "/api/collaboration/attachments/" + attachment.ID
	}
	if attachment.CreatedAt == "" {
		attachment.CreatedAt = now()
	}
	return attachment, nil
}

func attachmentScanArgs(attachment *Attachment) []any {
	return []any{&attachment.ID, &attachment.ConversationID, &attachment.ThreadID, &attachment.MessageID, &attachment.Name, &attachment.MediaType, &attachment.SizeBytes, &attachment.SHA256, &attachment.StoragePath, &attachment.Status, &attachment.Sensitivity, &attachment.ExternalSource, &attachment.ExternalFileID, &attachment.CreatedAt}
}

func loadAttachmentsTx(tx *sql.Tx, messageID string) ([]Attachment, error) {
	rows, err := tx.Query(`SELECT id, conversation_id, thread_id, message_id, name, media_type, size_bytes, sha256, storage_path, status, sensitivity, external_source, external_file_id, created_at FROM attachments WHERE message_id = ? ORDER BY created_at, id`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Attachment
	for rows.Next() {
		var attachment Attachment
		if err := rows.Scan(attachmentScanArgs(&attachment)...); err != nil {
			return nil, err
		}
		attachment.Route = attachmentDownloadRoute(attachment)
		result = append(result, attachment)
	}
	return result, rows.Err()
}

func (s *Store) loadAttachments(messageID string) ([]Attachment, error) {
	rows, err := s.db.Query(`SELECT id, conversation_id, thread_id, message_id, name, media_type, size_bytes, sha256, storage_path, status, sensitivity, external_source, external_file_id, created_at FROM attachments WHERE message_id = ? ORDER BY created_at, id`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Attachment
	for rows.Next() {
		var attachment Attachment
		if err := rows.Scan(attachmentScanArgs(&attachment)...); err != nil {
			return nil, err
		}
		attachment.Route = attachmentDownloadRoute(attachment)
		result = append(result, attachment)
	}
	return result, rows.Err()
}

// DecideAttachment makes the quarantine boundary explicit. Only a member of
// the owning conversation may clear or reject a file; a ready file can still
// be rejected, but rejected/deleted files cannot be silently re-enabled.
func (s *Store) DecideAttachment(id, actorID, status string) (Attachment, Event, error) {
	id = strings.TrimSpace(id)
	status = strings.ToLower(strings.TrimSpace(status))
	if id == "" {
		return Attachment{}, Event{}, errors.New("attachment id is required")
	}
	if status != "ready" && status != "rejected" {
		return Attachment{}, Event{}, errors.New("attachment status must be ready or rejected")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Attachment{}, Event{}, err
	}
	defer tx.Rollback()
	var attachment Attachment
	if err := tx.QueryRow(`SELECT id, conversation_id, thread_id, message_id, name, media_type, size_bytes, sha256, storage_path, status, sensitivity, external_source, external_file_id, created_at FROM attachments WHERE id = ?`, id).Scan(attachmentScanArgs(&attachment)...); err != nil {
		return Attachment{}, Event{}, err
	}
	var allowed int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM memberships WHERE conversation_id = ? AND actor_id = ?`, attachment.ConversationID, actorID).Scan(&allowed); err != nil || allowed == 0 {
		return Attachment{}, Event{}, errors.New("conversation access denied")
	}
	if attachment.Status == "deleted" || attachment.Status == "rejected" {
		return attachment, Event{}, fmt.Errorf("attachment is already %s", attachment.Status)
	}
	if status == "ready" && attachment.Status != "quarantined" {
		return attachment, Event{}, fmt.Errorf("attachment cannot be cleared from %s", attachment.Status)
	}
	attachment.Status = status
	attachment.Route = attachmentDownloadRoute(attachment)
	if _, err := tx.Exec(`UPDATE attachments SET status = ? WHERE id = ? AND status IN ('quarantined', 'ready')`, status, id); err != nil {
		return Attachment{}, Event{}, err
	}
	event, err := appendEventTx(tx, "attachment.status_changed", attachment.ConversationID, attachment.ThreadID, actorID, attachment)
	if err != nil {
		return Attachment{}, Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Attachment{}, Event{}, err
	}
	s.emitEvent(event)
	return attachment, event, nil
}

func (s *Store) GetAttachment(id, actorID string) (Attachment, error) {
	var attachment Attachment
	if err := s.db.QueryRow(`SELECT id, conversation_id, thread_id, message_id, name, media_type, size_bytes, sha256, storage_path, status, sensitivity, external_source, external_file_id, created_at FROM attachments WHERE id = ?`, strings.TrimSpace(id)).Scan(attachmentScanArgs(&attachment)...); err != nil {
		return Attachment{}, err
	}
	if err := s.requireMembership(attachment.ConversationID, actorID); err != nil {
		return Attachment{}, err
	}
	attachment.Route = attachmentDownloadRoute(attachment)
	return attachment, nil
}
