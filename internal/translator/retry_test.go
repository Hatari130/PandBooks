package translator

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"bookpress/internal/storage"
)

func TestRetryFailedOnlyIsSerialAndScoped(t *testing.T) {
	var mu sync.Mutex
	var inputs []string
	var active, peak int
	e, b := testEngine(t, 6, func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 2 {
			t.Error("invalid chat body")
			w.WriteHeader(400)
			return
		}
		orig := body.Messages[1].Content
		mu.Lock()
		active++
		peak = max(peak, active)
		inputs = append(inputs, orig)
		mu.Unlock()
		time.Sleep(15 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		reply(w, "译文 "+orig)
	})
	if err := e.store.UpdateSettings(func(st *storage.AppSettings) { st.Concurrency = 3 }); err != nil {
		t.Fatal(err)
	}
	_, err := e.store.UpdateChapter(b.ID, 1, func(ch *storage.Chapter, book *storage.BookProject) error {
		book.TitleOrig = "Do not send the title"
		ch.TitleOrig = "Do not send the heading"
		ch.Blocks[0].Zh, ch.Blocks[0].Status = "已译", "done"
		for _, i := range []int{1, 2, 4} {
			ch.Blocks[i].Status, ch.Blocks[i].Error = "error", "context deadline exceeded"
		}
		ch.Blocks[3].Zh, ch.Blocks[3].Status = "校订", "edited"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.StartJob(b.ID, 0, JobOptions{Force: true, FailedOnly: true}, nil); err == nil {
		t.Fatal("conflicting options accepted")
	}
	if err := e.StartJob(b.ID, 0, JobOptions{FailedOnly: true}, nil); err != nil {
		t.Fatal(err)
	}
	st := waitDone(t, e)
	if st.DoneJobs != 3 || st.TotalJobs != 3 || st.ErrorJobs != 0 || st.TotalBatches != 3 {
		t.Fatalf("status %+v", st)
	}
	mu.Lock()
	defer mu.Unlock()
	if peak != 1 || strings.Join(inputs, ",") != "line 1,line 2,line 4" {
		t.Fatalf("peak=%d requests=%q", peak, inputs)
	}
	ch, err := e.store.GetChapter(b.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"已译", "译文 line 1", "译文 line 2", "校订", "译文 line 4", ""} {
		if ch.Blocks[i].Zh != want || ch.Blocks[i].Error != "" {
			t.Fatalf("block %d: %+v", i, ch.Blocks[i])
		}
	}
	if ch.Blocks[3].Status != "edited" || ch.TitleZh != "" {
		t.Fatal("unrelated content changed")
	}
	if e.store.GetSettings().Concurrency != 3 {
		t.Fatal("user settings changed")
	}
}
