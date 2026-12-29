package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"bookpress/internal/storage"
)

func (s *Server) handleCachePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.baseURL == "" || r.Header.Get("Origin") != s.baseURL || r.Header.Get("X-PandBooks-Action") != "cache-plan" {
		writeErr(w, http.StatusForbidden, errors.New("请在阅读器的设置中操作"))
		return
	}
	var data struct {
		Enabled *bool `json:"enabled"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128))
	dec.DisallowUnknownFields()
	if dec.Decode(&data) != nil || data.Enabled == nil || dec.Decode(new(any)) != io.EOF {
		writeErr(w, http.StatusBadRequest, errors.New("请选择安排清理或取消清理"))
		return
	}
	if err := storage.SetCacheCleanup(*data.Enabled); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cacheQueued": *data.Enabled})
}
