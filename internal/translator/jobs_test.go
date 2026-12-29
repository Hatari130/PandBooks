package translator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bookpress/internal/storage"
)

func testEngine(t *testing.T, n int, handler http.HandlerFunc) (*Engine, *storage.BookProject) {
	t.Helper()
	mock := httptest.NewServer(handler)
	t.Cleanup(mock.Close)
	st := storage.NewStore(t.TempDir())
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "api", BaseURL: mock.URL, Model: "fake", Concurrency: 1, BatchMaxChars: 500}); err != nil {
		t.Fatal(err)
	}
	book := &storage.BookProject{ID: "bk_job"}
	blocks := make([]storage.Block, n)
	for i := range blocks {
		blocks[i] = storage.Block{Type: "paragraph", Orig: fmt.Sprintf("line %d", i)}
	}
	if err := st.SaveAllChapters(book, []storage.Chapter{{Blocks: blocks}}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(st, nil)
	t.Cleanup(func() { e.Stop() })
	return e, book
}

func reply(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}})
}

func waitSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for job")
	}
}

func waitDone(t *testing.T, e *Engine) JobStatus {
	t.Helper()
	e.mu.Lock()
	done := e.jobDone
	e.mu.Unlock()
	if done != nil {
		waitSignal(t, done)
	}
	st := e.GetStatus()
	if st.Running || st.ActiveBatches != 0 || len(st.ActiveBlockIDs)+len(st.LiveDrafts) != 0 {
		t.Fatalf("job did not terminate cleanly: %+v", st)
	}
	return st
}

func pausedModel(t *testing.T, n int, output string) (*Engine, *storage.BookProject, <-chan struct{}, func()) {
	t.Helper()
	started, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	engine, b := testEngine(t, n, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		once.Do(func() { close(started) })
		select {
		case <-r.Context().Done():
			return
		case <-resume:
			reply(w, output)
		}
	})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	return engine, b, started, release
}

func TestManualEditsSurviveBatch(t *testing.T) {
	e, b, started, resume := pausedModel(t, 2, `<seg id="1">覆盖</seg><seg id="2">第二段</seg><glossary>term → 术语</glossary>`)
	if err := e.StartTranslate(b.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, started)
	_, err := e.store.UpdateChapter(b.ID, 1, func(ch *storage.Chapter, _ *storage.BookProject) error {
		ch.Blocks[0].Status, ch.Blocks[0].Zh = "edited", "人工译文"
		ch.TitleZh = "译名"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	resume()
	status := waitDone(t, e)
	got, err := e.store.GetChapter(b.ID, 1)
	if err != nil || got.Blocks[0].Zh != "人工译文" || got.Blocks[1].Zh != "第二段" || got.TitleZh != "译名" {
		t.Fatalf("lost edits: %+v %v", got, err)
	}
	saved, err := e.store.GetBook(b.ID)
	if err != nil || len(saved.Glossary) != 1 || saved.TranslatedCount != 2 || status.DoneJobs != 1 || status.SkippedJobs != 1 || status.ErrorJobs != 0 {
		t.Fatalf("result: %+v %+v %v", saved, status, err)
	}
}

func TestSingleBlockRejectsInFlightChanges(t *testing.T) {
	for _, action := range []string{"edited", "reparsed", "deleted"} {
		t.Run(action, func(t *testing.T) {
			e, b, started, resume := pausedModel(t, 2, "stale")
			result := make(chan error, 1)
			go func() {
				_, _, err := e.TranslateSingleBlock(context.Background(), b.ID, 1, "c1-b2", &b.ParseRevision)
				result <- err
			}()
			waitSignal(t, started)
			var err error
			switch action {
			case "edited":
				_, err = e.store.UpdateChapter(b.ID, 1, func(ch *storage.Chapter, _ *storage.BookProject) error {
					ch.Blocks[1].Zh = "new"
					ch.Blocks[1].Status = "edited"
					return nil
				})
			case "reparsed":
				err = e.store.SaveAllChapters(b, []storage.Chapter{{Blocks: []storage.Block{{Type: "paragraph", Orig: "other"}}}})
			case "deleted":
				err = e.store.DeleteBook(b.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			resume()
			select {
			case err = <-result:
				if !errors.Is(err, storage.ErrConflict) && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected conflict or deletion, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stalled single translation")
			}
		})
	}
}

func TestJobFailureIsNotReportedAsSuccess(t *testing.T) {
	t.Run("read", func(t *testing.T) {
		e, b := testEngine(t, 1, http.NotFound)
		if err := os.Remove(filepath.Join(e.store.BookDir(b.ID), "chapters", "ch-001.json")); err != nil {
			t.Fatal(err)
		}
		if err := e.StartTranslate(b.ID, 0, false); err != nil {
			t.Fatal(err)
		}
		st := waitDone(t, e)
		if st.LastError == "" || strings.Contains(st.Message, "翻译完成") {
			t.Fatalf("hidden read error: %+v", st)
		}
	})
	t.Run("commit", func(t *testing.T) {
		e, b, started, resume := pausedModel(t, 1, "translated")
		if err := e.StartTranslate(b.ID, 0, false); err != nil {
			t.Fatal(err)
		}
		waitSignal(t, started)
		if err := os.WriteFile(filepath.Join(e.store.BookDir(b.ID), ".pandbooks-pending"), []byte("busy"), 0o644); err != nil {
			t.Fatal(err)
		}
		resume()
		st := waitDone(t, e)
		if st.LastError == "" || st.DoneJobs != 0 || st.ErrorJobs != 1 || !strings.Contains(st.Message, "中止") {
			t.Fatalf("hidden commit error: %+v", st)
		}
		ch, err := e.store.GetChapter(b.ID, 1)
		if err != nil || ch.Blocks[0].Zh != "" {
			t.Fatalf("unexpected change: %+v %v", ch, err)
		}
	})
	t.Run("unauthorized", func(t *testing.T) {
		var calls atomic.Int32
		e, b := testEngine(t, 28, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		})
		if err := e.StartTranslate(b.ID, 0, false); err != nil {
			t.Fatal(err)
		}
		st := waitDone(t, e)
		if calls.Load() != 1 || !strings.Contains(st.LastError, "401") || st.DoneJobs != 0 {
			t.Fatalf("%d calls, status %+v", calls.Load(), st)
		}
	})
}

func TestStopAndForceProtectManualEdits(t *testing.T) {
	e, b, started, resume := pausedModel(t, 2, "校译稿")
	_, err := e.store.UpdateChapter(b.ID, 1, func(ch *storage.Chapter, _ *storage.BookProject) error {
		ch.Blocks[0].Status, ch.Blocks[0].Zh = "edited", "定稿"
		ch.Blocks[1].Status, ch.Blocks[1].Zh = "done", "旧稿"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.StartTranslate(b.ID, 1, true); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, started)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.StopBook(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	st := waitDone(t, e)
	if st.DoneJobs != 0 || st.ErrorJobs != 0 || st.TotalJobs != 1 || !strings.Contains(st.Message, "暂停") {
		t.Fatalf("unexpected stop: %+v", st)
	}
	resume()
	if err := e.StartTranslate(b.ID, 1, true); err != nil {
		t.Fatal(err)
	}
	st = waitDone(t, e)
	ch, err := e.store.GetChapter(b.ID, 1)
	if err != nil || st.DoneJobs != 1 || ch.Blocks[0].Zh != "定稿" || ch.Blocks[1].Zh != "校译稿" {
		t.Fatalf("force result: %+v %+v %v", st, ch, err)
	}
}

func TestParallelBatchesCommitEachResultExactlyOnce(t *testing.T) {
	const workers = 4
	const n = 96
	started, resume := make(chan struct{}), make(chan struct{})
	var calls, inFlight, peak atomic.Int32
	e, b := testEngine(t, n, func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		active := inFlight.Add(1)
		defer inFlight.Add(-1)
		for old := peak.Load(); active > old && !peak.CompareAndSwap(old, active); old = peak.Load() {
		}
		call := calls.Add(1)
		if call == workers {
			close(started)
		}
		select {
		case <-resume:
		case <-r.Context().Done():
			return
		}
		var out strings.Builder
		for _, m := range reSegExtract.FindAllStringSubmatch(body.Messages[len(body.Messages)-1].Content, -1) {
			fmt.Fprintf(&out, "<seg id=\"%s\">译 %s</seg>", m[1], m[2])
		}
		fmt.Fprintf(&out, "<glossary>entry %d → 第 %d 批</glossary>", call, call)
		reply(w, out.String())
	})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	if err := e.store.UpdateSettings(func(st *storage.AppSettings) { st.Concurrency = workers }); err != nil {
		t.Fatal(err)
	}
	var observed sync.Mutex
	last := 0
	e.SetTrayCallback(func(_ bool, _ string) {
		observed.Lock()
		defer observed.Unlock()
		now := e.GetStatus().DoneJobs
		if now < last {
			t.Errorf("progress moved backwards from %d to %d", last, now)
		}
		last = now
	})
	if err := e.StartTranslate(b.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, started)
	if _, err := e.store.UpdateChapter(b.ID, 1, func(ch *storage.Chapter, _ *storage.BookProject) error {
		ch.Blocks[0].Status, ch.Blocks[0].Zh = "edited", "protected"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release()
	status := waitDone(t, e)
	if status.DoneJobs != n-1 || status.SkippedJobs != 1 || status.ErrorJobs != 0 || status.DoneBatches != n/8 || calls.Load() != n/8 || peak.Load() != workers {
		t.Fatalf("bad parallel progress: %+v calls=%d peak=%d", status, calls.Load(), peak.Load())
	}
	bk, chapters, err := e.store.Snapshot(b.ID)
	if err != nil || bk.TranslatedCount != n || len(bk.Glossary) != n/8 {
		t.Fatalf("unexpected book: %+v %v", bk, err)
	}
	for i, blk := range chapters[0].Blocks {
		want := fmt.Sprintf("译 line %d", i)
		if i == 0 {
			want = "protected"
		}
		if blk.Zh != want {
			t.Fatalf("block %d got %q, want %q", i, blk.Zh, want)
		}
	}
}
