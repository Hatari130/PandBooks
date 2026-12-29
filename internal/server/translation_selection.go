package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// A preview never creates a job or writes a block. Only the explicitly
// selected text is passed to the configured translator.
func (s *Server) handleTranslateSelection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 48<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("选段格式无效"))
		return
	}
	input := strings.TrimSpace(body.Text)
	if input == "" || utf8.RuneCountInString(input) > 5000 {
		writeErr(w, http.StatusBadRequest, errors.New("请选择 1 到 5000 字。更长的内容可使用「译本章」"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	output, err := s.engine.TranslateSelection(ctx, input)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": output})
}
