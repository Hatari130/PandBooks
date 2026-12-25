package server_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"bookpress"
	"bookpress/internal/exporter"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

var reTestSeg = regexp.MustCompile(`(?s)<seg\s+id="(\d+)">(.*?)</seg>`)

func TestEndToEndBookTranslationAndExport(t *testing.T) {
	// 1. Mock OpenAI-compatible LLM server that translates <seg id="N"> blocks deterministically
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		userMsg := ""
		for _, m := range body.Messages {
			if m.Role == "user" {
				userMsg = m.Content
			}
		}

		matches := reTestSeg.FindAllStringSubmatch(userMsg, -1)
		var reply strings.Builder
		if len(matches) > 0 {
			for _, m := range matches {
				reply.WriteString(fmt.Sprintf("<seg id=\"%s\">【译】%s（场面调度）</seg>\n", m[1], strings.TrimSpace(m[2])))
			}
		} else {
			reply.WriteString("【译】" + strings.TrimSpace(userMsg))
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": reply.String()}},
			},
		})
	}))
	defer mockLLM.Close()

	// 2. Boot temporary Store + Engine + HTTP Server
	tmpDir := t.TempDir()
	store := storage.NewStore(tmpDir)
	_ = store.SaveSettings(storage.AppSettings{
		EngineMode:    "api",
		Provider:      "openai",
		BaseURL:       mockLLM.URL,
		APIKey:        "sk-test-key",
		Model:         "mock-translator",
		TargetLang:    "简体中文",
		StylePreset:   "academic",
		Concurrency:   2,
		BatchMaxChars: 800,
		Temperature:   0.2,
	})
	engine := translator.NewEngine(store, nil)
	srv, err := server.Start(store, engine, bookpress.WebFS, nil)
	if err != nil {
		t.Fatalf("server.Start failed: %v", err)
	}
	defer srv.Close()

	// 3. Test PDF upload + finalize-parse
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("extractMode", "pdf_local")
	fw, _ := mw.CreateFormFile("file", "Poetics_Sample.pdf")
	_, _ = fw.Write([]byte("%PDF-1.4 dummy test bytes"))
	_ = mw.Close()

	resp, err := http.Post(srv.BaseURL()+"/api/books/upload", mw.FormDataContentType(), &mpBuf)
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	var upRes struct {
		Book               storage.BookProject `json:"book"`
		NeedsLocalPdfParse bool                `json:"needsLocalPdfParse"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&upRes)
	resp.Body.Close()

	if !upRes.NeedsLocalPdfParse || upRes.Book.ID == "" {
		t.Fatalf("expected NeedsLocalPdfParse=true, got %+v", upRes)
	}
	bookID := upRes.Book.ID

	// Finalize parsed chapters
	finPayload, _ := json.Marshal(map[string]any{
		"bookId":    bookID,
		"titleOrig": "Poetics of Cinema",
		"author":    "Raul Ruiz",
		"pageCount": 12,
		"chapters": []map[string]any{
			{
				"titleOrig": "Chapter 1: Central Conflict",
				"startPage": 1,
				"endPage":   6,
				"markdown":  "Cinema begins with mise en scène and time.\n\nEvery shot carries its own duration and gravity.\n\n> Sculpture in time is not mere editing.",
			},
		},
	})
	resp2, err := http.Post(srv.BaseURL()+"/api/books/finalize-parse", "application/json", bytes.NewReader(finPayload))
	if err != nil {
		t.Fatalf("finalize-parse failed: %v", err)
	}
	resp2.Body.Close()

	// 4. Save glossary
	glPayload, _ := json.Marshal(map[string]any{
		"bookId":  bookID,
		"rawText": "mise en scène → 场面调度\nmontage -> 蒙太奇",
	})
	respG, _ := http.Post(srv.BaseURL()+"/api/glossary/save", "application/json", bytes.NewReader(glPayload))
	respG.Body.Close()

	// 5. Start translation & wait for completion
	trPayload, _ := json.Marshal(map[string]any{"bookId": bookID, "chapterNum": 0, "force": false})
	respT, err := http.Post(srv.BaseURL()+"/api/translate/start", "application/json", bytes.NewReader(trPayload))
	if err != nil {
		t.Fatalf("translate/start failed: %v", err)
	}
	respT.Body.Close()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if !engine.IsRunning() {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if engine.IsRunning() {
		t.Fatalf("translation did not finish in time")
	}

	book, err := store.GetBook(bookID)
	if err != nil {
		t.Fatalf("GetBook failed: %v", err)
	}
	if book.TranslatedCount != 3 || book.TotalBlocks != 3 {
		t.Fatalf("expected 3/3 translated blocks, got %d/%d", book.TranslatedCount, book.TotalBlocks)
	}

	// 6. Verify QA & valid EPUB 3.0 output
	qaRep, err := translator.RunBookQA(store, bookID)
	if err != nil || qaRep.HardCount != 0 || qaRep.Untranslated != 0 {
		t.Fatalf("unexpected QA report: %+v err=%v", qaRep, err)
	}

	epubBytes, epubName, err := exporter.BuildEPUBBytes(store, bookID, true)
	if err != nil || len(epubBytes) == 0 || !strings.HasSuffix(epubName, ".epub") {
		t.Fatalf("BuildEPUBBytes failed: name=%s err=%v", epubName, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(epubBytes), int64(len(epubBytes)))
	if err != nil {
		t.Fatalf("invalid epub zip: %v", err)
	}
	if len(zr.File) < 5 || zr.File[0].Name != "mimetype" || zr.File[0].Method != zip.Store {
		t.Fatalf("EPUB spec violation on first entry: %+v", zr.File[0])
	}

	// 7. Test real Japanese EPUB extraction if sample exists in parent workspace
	realEPUB := filepath.Join("..", "..", "..", "見るレッスン 映画史特別講義 (光文社新書) (蓮實 重彥) (z-library.sk, 1lib.sk, z-lib.sk).epub")
	if rawEpub, err := os.ReadFile(realEPUB); err == nil {
		var eb bytes.Buffer
		emw := multipart.NewWriter(&eb)
		efw, _ := emw.CreateFormFile("file", "miru_lesson.epub")
		_, _ = io.Copy(efw, bytes.NewReader(rawEpub))
		_ = emw.Close()

		repub, err := http.Post(srv.BaseURL()+"/api/books/upload", emw.FormDataContentType(), &eb)
		if err != nil {
			t.Fatalf("real epub upload failed: %v", err)
		}
		var epRes struct {
			Book storage.BookProject `json:"book"`
		}
		_ = json.NewDecoder(repub.Body).Decode(&epRes)
		repub.Body.Close()

		if epRes.Book.ParseStatus != "ready" || len(epRes.Book.Chapters) != 9 || epRes.Book.SourceLang != "ja" {
			t.Fatalf("unexpected real EPUB parse result: status=%s chaps=%d lang=%s",
				epRes.Book.ParseStatus, len(epRes.Book.Chapters), epRes.Book.SourceLang)
		}
	}
}

func TestLocalCLIDetectionAndSilentExecution(t *testing.T) {
	clis := translator.DetectInstalledCLIs()
	if len(clis) < 4 {
		t.Fatalf("expected CLI catalog, got %d items", len(clis))
	}
	t.Logf("Detected CLIs:")
	for _, c := range clis {
		t.Logf("  %s (%s): installed=%v path=%s", c.Key, c.Name, c.Installed, c.Path)
	}

	// Test custom CLI execution silently via stdin using powershell echo
	st := storage.AppSettings{
		EngineMode:  "cli",
		CLIProvider: "custom",
		CLICommand:  `powershell -NoProfile -Command "[Console]::OutputEncoding=[Text.Encoding]::UTF8; Write-Output '电影是对时间的雕刻。'"`,
	}
	reply, _, err := translator.TestLLMConnection(t.Context(), st)
	if err != nil {
		t.Fatalf("TestLLMConnection in CLI mode failed: %v", err)
	}
	if !strings.Contains(reply, "时间") {
		t.Fatalf("unexpected CLI reply: %q", reply)
	}
}
