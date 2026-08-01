package web

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *server) handleGetCollaborationAttachment(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	attachment, err := s.collab.GetAttachment(r.PathValue("id"), localActorID)
	if err != nil {
		jsonError(w, "attachment not found", http.StatusNotFound)
		return
	}
	if attachment.Status == "deleted" || attachment.Status == "rejected" {
		jsonError(w, "attachment is unavailable", http.StatusNotFound)
		return
	}
	path := strings.TrimSpace(attachment.StoragePath)
	if path == "" || filepath.Base(path) == "." || filepath.Base(path) == ".." {
		jsonError(w, "attachment storage is unavailable", http.StatusNotFound)
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		jsonError(w, "attachment storage is unavailable", http.StatusNotFound)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		jsonError(w, "attachment storage is unavailable", http.StatusNotFound)
		return
	}
	defer file.Close()
	mediaType := strings.TrimSpace(attachment.MediaType)
	if mediaType == "" {
		mediaType = mime.TypeByExtension(filepath.Ext(attachment.Name))
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(attachment.Name)))
	http.ServeContent(w, r, filepath.Base(attachment.Name), info.ModTime(), file)
}

func (s *server) handleDecideCollaborationAttachment(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid attachment decision", http.StatusBadRequest)
		return
	}
	attachment, event, err := s.collab.DecideAttachment(r.PathValue("id"), localActorID, req.Status)
	if err != nil {
		status := http.StatusConflict
		if strings.Contains(err.Error(), "no rows") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "access denied") {
			status = http.StatusForbidden
		}
		jsonError(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"attachment": attachment, "event": event})
}
