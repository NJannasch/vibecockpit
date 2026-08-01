package web

import (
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
