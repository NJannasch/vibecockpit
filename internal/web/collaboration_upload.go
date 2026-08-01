package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vibecockpit/internal/collaboration"
	"vibecockpit/internal/sanitize"
)

const maxCollaborationAttachmentBytes int64 = 20 * 1024 * 1024
const maxCollaborationAttachmentCount = 8

type collaborationMessageRequest struct {
	Content      string                     `json:"content"`
	ThreadID     string                     `json:"threadId"`
	ReplyToID    string                     `json:"replyToId"`
	Tool         string                     `json:"tool"`
	Model        string                     `json:"model"`
	MCPServers   []string                   `json:"mcpServers"`
	Context      []collaboration.ContextRef `json:"context"`
	Tools        []string                   `json:"tools"`
	Capabilities []string                   `json:"capabilities"`
	Reason       string                     `json:"reason"`
	SessionID    string                     `json:"sessionId"`
	Attachments  []collaboration.Attachment `json:"attachments,omitempty"`
}

func splitFormList(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

func decodeFormList(value string) []string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "[") {
		var values []string
		if json.Unmarshal([]byte(value), &values) == nil {
			return splitFormList(strings.Join(values, ","))
		}
	}
	return splitFormList(value)
}

func decodeFormJSON(value string, target any) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(value), target); err != nil {
		return fmt.Errorf("invalid multipart field: %w", err)
	}
	return nil
}

func attachmentSensitivity(data []byte) string {
	lower := strings.ToLower(string(data))
	for _, marker := range []string{"api_key=", "access_token=", "password=", "private_key=", "secret="} {
		if strings.Contains(lower, marker) {
			return "sensitive"
		}
	}
	return ""
}

func collaborationAttachmentDir(s *server) string {
	if s != nil && s.collab != nil {
		return filepath.Join(filepath.Dir(s.collab.Path()), "attachments", "local")
	}
	return filepath.Join(os.TempDir(), "vibecockpit-attachments")
}

func saveMultipartAttachment(s *server, header *multipart.FileHeader) (collaboration.Attachment, error) {
	if header == nil {
		return collaboration.Attachment{}, errors.New("attachment is missing")
	}
	if header.Size < 0 || header.Size > maxCollaborationAttachmentBytes {
		return collaboration.Attachment{}, fmt.Errorf("attachment %q exceeds the %d MiB limit", header.Filename, maxCollaborationAttachmentBytes/(1024*1024))
	}
	file, err := header.Open()
	if err != nil {
		return collaboration.Attachment{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxCollaborationAttachmentBytes+1))
	if err != nil {
		return collaboration.Attachment{}, err
	}
	if int64(len(data)) > maxCollaborationAttachmentBytes {
		return collaboration.Attachment{}, fmt.Errorf("attachment %q exceeds the %d MiB limit", header.Filename, maxCollaborationAttachmentBytes/(1024*1024))
	}
	name := strings.TrimSpace(filepath.Base(strings.ReplaceAll(sanitize.Text(header.Filename), "\\", "/")))
	if name == "" || name == "." || name == ".." {
		name = "attachment-" + strconv.FormatInt(int64(len(data)), 10)
	}
	mediaType := strings.TrimSpace(header.Header.Get("Content-Type"))
	if parsed, _, parseErr := mime.ParseMediaType(mediaType); parseErr == nil {
		mediaType = parsed
	}
	if mediaType == "" || mediaType == "application/octet-stream" {
		mediaType = http.DetectContentType(data)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	dir := collaborationAttachmentDir(s)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return collaboration.Attachment{}, err
	}
	tmp, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return collaboration.Attachment{}, err
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return collaboration.Attachment{}, err
	}
	if _, err := tmp.Write(data); err != nil {
		return collaboration.Attachment{}, err
	}
	if err := tmp.Sync(); err != nil {
		return collaboration.Attachment{}, err
	}
	if err := tmp.Close(); err != nil {
		return collaboration.Attachment{}, err
	}
	finalPath := filepath.Join(dir, hash+filepath.Ext(name))
	if err := os.Rename(tmpPath, finalPath); err != nil && !os.IsExist(err) {
		return collaboration.Attachment{}, err
	}
	keep = true
	return collaboration.Attachment{ID: collaboration.NewAttachmentID(), Name: name, MediaType: mediaType, SizeBytes: int64(len(data)), SHA256: hash, Status: "quarantined", Sensitivity: attachmentSensitivity(data), StoragePath: finalPath}, nil
}

func (s *server) decodeCollaborationMessageRequest(r *http.Request) (collaborationMessageRequest, error) {
	var req collaborationMessageRequest
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxCollaborationAttachmentBytes); err != nil {
			return req, err
		}
		req.Content = r.FormValue("content")
		req.ThreadID = r.FormValue("threadId")
		req.ReplyToID = r.FormValue("replyToId")
		req.Tool = r.FormValue("tool")
		req.Model = r.FormValue("model")
		req.Reason = r.FormValue("reason")
		req.SessionID = r.FormValue("sessionId")
		req.MCPServers = decodeFormList(r.FormValue("mcpServers"))
		req.Tools = decodeFormList(r.FormValue("tools"))
		if err := decodeFormJSON(r.FormValue("context"), &req.Context); err != nil {
			return req, err
		}
		if err := decodeFormJSON(r.FormValue("capabilities"), &req.Capabilities); err != nil {
			return req, err
		}
		files := r.MultipartForm.File["files"]
		if len(files) > maxCollaborationAttachmentCount {
			return req, fmt.Errorf("at most %d attachments may be sent", maxCollaborationAttachmentCount)
		}
		for _, header := range files {
			attachment, err := saveMultipartAttachment(s, header)
			if err != nil {
				for _, existing := range req.Attachments {
					_ = os.Remove(existing.StoragePath)
				}
				return req, err
			}
			req.Attachments = append(req.Attachments, attachment)
		}
		return req, nil
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return req, err
	}
	return req, nil
}

func cleanupCollaborationAttachments(attachments []collaboration.Attachment) {
	for _, attachment := range attachments {
		if attachment.StoragePath != "" {
			_ = os.Remove(attachment.StoragePath)
		}
	}
}
