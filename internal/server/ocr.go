package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"bookpress/internal/ocr"
	"bookpress/internal/storage"
)

type ocrJob struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *Server) ocrActive(id string) bool {
	s.ocrMu.Lock()
	defer s.ocrMu.Unlock()
	if id == "" {
		return len(s.ocrJobs) > 0
	}
	return s.ocrJobs[id] != nil
}

func (s *Server) stopOCR(ctx context.Context, id string) error {
	s.ocrMu.Lock()
	job := s.ocrJobs[id]
	s.ocrMu.Unlock()
	if job == nil {
		return nil
	}
	job.cancel()
	select {
	case <-job.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) handleStartOCR(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BookID string `json:"bookId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(s.store.GetSettings().PaddleToken) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先在右上角「设置」中填入 PaddleOCR AI Studio Token"))
		return
	}
	if s.ocrActive(req.BookID) {
		writeErr(w, http.StatusConflict, errors.New("当前书籍已在识别中"))
		return
	}
	path := filepath.Join(s.store.BookDir(req.BookID), "source.pdf")
	if _, err := os.Stat(path); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("未找到源 PDF 文件"))
		return
	}
	if err := s.engine.StopBook(r.Context(), req.BookID); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	book, err := s.store.UpdateBook(req.BookID, func(b *storage.BookProject) error {
		b.ParseStatus, b.ParseMessage = "ocr_running", "正在提交 PaddleOCR-VL 云端版面识别…"
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.launchOCRBackground(book, path)
	writeJSON(w, http.StatusOK, map[string]any{"book": book})
}

func (s *Server) launchOCRBackground(book *storage.BookProject, pdfPath string) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &ocrJob{cancel: cancel, done: make(chan struct{})}
	s.ocrMu.Lock()
	s.ocrJobs[book.ID] = job
	s.ocrMu.Unlock()
	go func() {
		defer cancel()
		defer func() {
			s.ocrMu.Lock()
			if s.ocrJobs[book.ID] == job {
				delete(s.ocrJobs, book.ID)
			}
			close(job.done)
			s.ocrMu.Unlock()
		}()
		if err := s.runOCR(ctx, book, pdfPath); err != nil {
			msg := err.Error()
			if ctx.Err() != nil {
				msg = "识别已中断，可重新提交。"
			}
			if _, saveErr := s.parseFailed(book, msg); saveErr != nil {
				log.Printf("记录 OCR 失败状态时出错: %v", saveErr)
			}
		}
	}()
}

func (s *Server) runOCR(ctx context.Context, book *storage.BookProject, pdfPath string) error {
	assets, err := os.MkdirTemp(s.store.BookDir(book.ID), ".pandbooks-ocr-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(assets)
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	update := func(change func(*storage.BookProject)) {
		if ctx.Err() != nil {
			return
		}
		_, err := s.store.UpdateBook(book.ID, func(cur *storage.BookProject) error {
			if cur.ParseRevision != book.ParseRevision {
				return storage.ErrConflict
			}
			change(cur)
			return nil
		})
		if err != nil {
			stop(err)
		}
	}
	settings := s.store.GetSettings()
	chapters, lang, err := ocr.RunPaddleOCRBook(ctx, pdfPath, assets, settings.PaddleToken, settings.PaddleModel, book.OCRJobID, book.TitleOrig,
		func(msg string) { update(func(cur *storage.BookProject) { cur.ParseMessage = msg }) },
		func(id string) { update(func(cur *storage.BookProject) { cur.OCRJobID = id }) })
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if errors.Is(err, ocr.ErrJobGone) {
		update(func(cur *storage.BookProject) { cur.OCRJobID = "" })
	}
	if err != nil {
		return err
	}
	if len(chapters) == 0 {
		return errors.New("OCR 未提取到章节")
	}
	pageCount := chapters[len(chapters)-1].EndPage
	if book.PageCount > 0 && book.PageCount != pageCount {
		return fmt.Errorf("原书共 %d 页，OCR 返回 %d 页，保留原稿", book.PageCount, pageCount)
	}
	_, _, err = s.publishParse(book, chapters, assets, func(b *storage.BookProject) {
		b.PageCount = pageCount
		if lang != "" {
			b.SourceLang = lang
		}
		b.ExtractMode = "paddle_ocr"
		b.ForceScan = false
		b.OCRPages, b.UnreadPages = pageCount, nil
	})
	return err
}
