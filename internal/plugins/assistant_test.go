package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bookpress/internal/storage"
)

func testReaderChat(t *testing.T, api string) (*storage.Store, *AssistantStore) {
	t.Helper()
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: api, Model: "first"}); err != nil {
		t.Fatal(err)
	}
	book := &storage.BookProject{ID: "bk_a", TitleOrig: "从前的故事", SourceFormat: "pdf"}
	if err := st.SaveAllChapters(book, []storage.Chapter{{TitleOrig: "河岸", Blocks: []storage.Block{
		{Type: "paragraph", Orig: "这段默认不发送" + strings.Repeat("甲", 3100) + "结尾"},
	}}}); err != nil {
		t.Fatal(err)
	}
	return st, NewAssistantStore(st)
}

func TestChatContextAndLegacyIsolation(t *testing.T) {
	received := make(chan string, 12)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		received <- string(data)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"本机测试回答"},"finish_reason":"stop"}]}`)
	}))
	defer mock.Close()
	st, a := testReaderChat(t, mock.URL)
	req := AskRequest{BookID: "bk_a", ChapterNum: 1, Question: "第一问", Quote: "只发选段", IncludeHistory: true}
	if err := a.writeThreadUnlocked(req.BookID, ChatThread{SessionID: "old_session", SessionEngine: "cli:claude:", Messages: []ChatMessage{{Role: "user", Content: "旧会话内容"}}}); err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		t.Helper()
		if _, err := a.Ask(t.Context(), req, nil); err != nil {
			t.Fatal(err)
		}
		return <-received
	}
	raw := ask()
	if strings.Contains(raw, "这段默认不发送") || strings.Contains(raw, "旧会话内容") || strings.Contains(raw, "从前的故事") || !strings.Contains(raw, "只发选段") {
		t.Fatal(raw)
	}
	req.Question, req.Quote, req.IncludeChapter = "第二问", "", true
	raw = ask()
	if !strings.Contains(raw, "这段默认不发送") || strings.Contains(raw, "结尾") || !strings.Contains(raw, "从前的故事") || !strings.Contains(raw, "第一问") || !strings.Contains(raw, "本机测试回答") {
		t.Fatal("opt-in context or bounded excerpt incorrect")
	}
	req.IncludeChapter = false
	for i := 3; i <= 6; i++ {
		req.Question = fmt.Sprintf("后续问题%d", i)
		raw = ask()
	}
	if strings.Contains(raw, "第一问") || !strings.Contains(raw, "第二问") || strings.Contains(raw, "这段默认不发送") {
		t.Fatal("unexpected history", raw)
	}
	thread, err := a.readThreadUnlocked("bk_a")
	if err != nil || thread.SessionID != "" || thread.SessionEngine != "" {
		t.Fatal("stored legacy session", err)
	}
	if _, err := os.Stat(filepath.Join(st.PluginDataDir(PluginAIAssistant), "sessions")); !os.IsNotExist(err) {
		t.Fatal("created permanent CLI workspace")
	}
	req.Channel = ChatChannel(st.GetSettings())
	if err := st.UpdateSettings(func(s *storage.AppSettings) { s.Model = "second" }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Ask(t.Context(), req, nil); err == nil || len(received) > 0 {
		t.Fatal("stale model accepted")
	}
	req.Question = "另一模型"
	req.Channel = ChatChannel(st.GetSettings())
	if raw = ask(); strings.Contains(raw, "后续问题") || strings.Contains(raw, "本机测试回答") {
		t.Fatalf("history leaked to new model: %s", raw)
	}
}

func TestInactiveChatAndPreservedLegacyHistory(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer mock.Close()
	st, a := testReaderChat(t, mock.URL)
	if err := st.UpdateSettings(func(s *storage.AppSettings) { s.EngineMode = "off" }); err != nil {
		t.Fatal(err)
	}
	req := AskRequest{BookID: "bk_a", ChapterNum: 1, Question: "请解释", Quote: "一行文字"}
	out, err := a.question(req)
	if err != nil || out != "【选段】\n一行文字\n【问题】\n请解释" {
		t.Fatal(out, err)
	}
	if _, err := a.Ask(t.Context(), req, nil); err == nil {
		t.Fatal("inactive reader reached automatic backend")
	}
	for i := 0; i < 22; i++ {
		req.Question = fmt.Sprintf("问%d", i)
		if _, err := a.savePair(t.Context(), req, "本地回答", "WorkBuddy · 手动记录", "manual:workbuddy", 0); err != nil {
			t.Fatal(err)
		}
	}
	messages, err := a.History("bk_a")
	if err != nil || len(messages) != 40 || messages[0].Content != "问2" || !strings.Contains(messages[39].Source, "WorkBuddy") {
		t.Fatal(len(messages), err)
	}
	if turns := recentTurns(messages, ChatChannel(st.GetSettings())); len(turns) != 0 {
		t.Fatal("legacy replies must not enter a model request")
	}
	for _, id := range []string{"global", "GLOBAL", "../bk_a", "bk_a/", " ", "NUL"} {
		if err := a.Clear(id); err == nil {
			t.Errorf("clear accepted %q", id)
		}
		if _, err := a.History(id); err == nil {
			t.Errorf("history accepted %q", id)
		}
	}
	for _, b := range []AskRequest{{Question: "x", BookID: "bk_deleted", ChapterNum: 1}, {Question: "x", BookID: "bk_a", ChapterNum: 5}, {Question: "x", ChapterNum: 2}} {
		if _, err := a.question(b); err == nil {
			t.Errorf("invalid context: %+v", b)
		}
	}
	msgs, _ := a.History("")
	if len(msgs) > 0 || calls.Load() != 0 {
		t.Fatal("unexpected global conversation or remote request")
	}
}

func TestClearDuringChatDoesNotRestoreOldReply(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "过期回复"}}}})
	}))
	defer mock.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, a := testReaderChat(t, mock.URL)
	done := make(chan error, 1)
	go func() {
		_, err := a.Ask(ctx, AskRequest{BookID: "bk_a", Question: "测试"}, nil)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := a.Clear("bk_a"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "已清空") {
		t.Fatal(err)
	}
	msgs, err := a.History("bk_a")
	if err != nil || len(msgs) != 0 {
		t.Fatal("stale reply saved", err)
	}
}

func TestChatDoesNotRetryFailure(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer mock.Close()
	_, a := testReaderChat(t, mock.URL)
	if _, err := a.Ask(t.Context(), AskRequest{Question: "测试"}, nil); err == nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
}
