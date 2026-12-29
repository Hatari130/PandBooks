//go:build integration

package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"bookpress/internal/storage"
)

func TestEdgeTranslation(t *testing.T) {
	// Synthetic text and a private endpoint only. The captured service traffic
	// must include exactly the sample and each new title/paragraph once.
	phrases := map[string]string{
		"the first ferry":                                   "第一班渡轮",
		"This book is interesting.":                         "这本书很有趣。",
		"The Light Across the Bay":                          "海湾彼岸的光",
		"Chapter One · The Crossing":                        "第一章　渡海",
		"At dawn, the first ferry left the harbor.":         "清晨，第一班渡轮驶出港口。",
		"She folded the map and put it in her coat pocket.": "她把地图折好，放进外套口袋里。",
		"By the time the sun reached the rooftops, the lighthouse was already a small white dot.": "阳光照到屋顶时，灯塔已成了一个小白点。",
		"Chapter Two · The Island":              "第二章　岛上",
		"The island appeared through the mist.": "小岛从薄雾中显现出来。",
	}
	var mu sync.Mutex
	calls := map[string]int{}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text []string `json:"text_list"`
			From string   `json:"source_lang"`
			To   string   `json:"target_lang"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.Header.Get("Authorization") != "Bearer ephemeral-test" || r.URL.Path != "/translate" || in.From != "auto" || in.To != "zh-CN" || len(in.Text) == 0 {
			t.Error("unexpected service request")
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		var out []map[string]string
		for _, phrase := range in.Text {
			if phrases[phrase] == "" {
				t.Errorf("unexpected text %q", phrase)
			}
			calls[phrase]++
			out = append(out, map[string]string{"text": phrases[phrase], "detected_source_lang": "en"})
		}
		json.NewEncoder(w).Encode(map[string]any{"translations": out})
	}))
	defer mock.Close()
	st := storage.NewStore(t.TempDir())
	b := &storage.BookProject{ID: "bk_translator", TitleOrig: "The Light Across the Bay", Author: "L. Reed", SourceFormat: "epub", SourceLang: "en", ParserVersion: storage.CurrentEPUBParserVersion, ExtractMode: "epub"}
	if err := st.SaveAllChapters(b, []storage.Chapter{
		{TitleOrig: "Chapter One · The Crossing", Blocks: []storage.Block{
			{Type: "paragraph", Orig: "At dawn, the first ferry left the harbor."},
			{Type: "paragraph", Status: "error", Error: "context deadline exceeded", Orig: "She folded the map and put it in her coat pocket."},
			{Type: "paragraph", Orig: "By the time the sun reached the rooftops, the lighthouse was already a small white dot."},
		}},
		{TitleOrig: "Chapter Two · The Island", Blocks: []storage.Block{{Type: "paragraph", Orig: "The island appeared through the mist."}}},
	}); err != nil {
		t.Fatal(err)
	}
	runEdge(t, st, "translation", mock.URL)
	mu.Lock()
	defer mu.Unlock()
	for src := range phrases {
		if calls[src] != 1 {
			t.Errorf("expected exactly one translation for %q, got %d", src, calls[src])
		}
	}
	if saved := storage.NewStore(st.RootDir()).GetSettings(); saved.APIKey != "ephemeral-test" || saved.Provider != "immersive" {
		t.Fatal("lost profile")
	}
}
