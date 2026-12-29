package translator

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bookpress/internal/storage"
)

// Independent fixtures calculated with Node crypto using the documented
// canonical request examples, fixed UTC clock, nonce and dummy key.
func TestCloudRequestFixtures(t *testing.T) {
	at := time.Date(2026, 1, 15, 11, 12, 13, 0, time.UTC)
	for id, sig := range map[string]string{
		"tencent":    "8b85b33be762c1a97709aaffa3eb4a4545e07326c256e30930f2eeade0d926bd",
		"aliyun":     "3eb35bd1c3790cb0969a3abc98519d22cd313666b2b5416a76e66444fbe9bb17",
		"volcengine": "4b2bf5140015625017675dcf6bc85e712b0778cd58624edd931624097e3de9ac",
	} {
		p, _ := storage.Provider(id)
		r, err := signedTextRequest(t.Context(), fixtureAPI(p, p.BaseURL), "auto", "zh", []string{"Good morning"}, at, "nonce")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(r.Header.Get("Authorization"), "Signature="+sig) {
			t.Error("unexpected canonical signature", id)
		}
	}
}

func TestQuotaStopsAndResumesWithoutRebillingDoneBlocks(t *testing.T) {
	var calls atomic.Int32
	var retried atomic.Bool
	e, b := testEngine(t, 4, func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		json.NewDecoder(r.Body).Decode(&body)
		n := calls.Add(1)
		if n == 2 {
			http.Error(w, "fixture-key sample text", 429)
			return
		}
		if len(body.Messages) != 1 {
			t.Error("received prompts instead of text")
			return
		}
		if n > 2 && body.Messages[0].Content == "line 0" {
			retried.Store(true)
		}
		reply(w, "完成 "+body.Messages[0].Content)
	})
	if err := e.store.UpdateSettings(func(s *storage.AppSettings) { s.Provider = "qwen-mt"; s.APIKey = "fixture-key"; s.Concurrency = 8 }); err != nil {
		t.Fatal(err)
	}
	if err := e.StartTranslate(b.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	st := waitDone(t, e)
	if st.DoneJobs != 1 || calls.Load() != 2 || !strings.Contains(st.LastError, "429") || strings.Contains(st.LastError, "fixture-key") {
		t.Fatal("bad status", st, calls.Load())
	}
	if err := e.StartTranslate(b.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	st = waitDone(t, e)
	if st.DoneJobs != 3 || calls.Load() != 5 || retried.Load() || st.LastError != "" {
		t.Fatal("resubmitted finished blocks", st)
	}
}

func TestRedirectNeverCarriesCredentialsOrText(t *testing.T) {
	var hits atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer receiver.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, receiver.URL, 307)
	}))
	defer redirect.Close()
	for _, id := range []string{"deepl", "openai", "claude", "microsoft", "immersive", "tencent"} {
		p, _ := storage.Provider(id)
		st := fixtureAPI(p, redirect.URL)
		if _, _, err := TestLLMConnection(t.Context(), st); err == nil || !strings.Contains(err.Error(), "307") {
			t.Error("redirect was not rejected", id, err)
		}
	}
	if _, err := FetchAPIModels(t.Context(), redirect.URL, "dummy"); err == nil {
		t.Error("model list redirect accepted")
	}
	if hits.Load() != 0 {
		t.Fatal("redirect forwarded data")
	}
	for _, s := range []string{"http://example.invalid", "https://user:secret@example.invalid", "ftp://example.invalid", "not a url"} {
		if _, _, err := apiEndpoint(s); err == nil {
			t.Error("unsafe endpoint")
		}
	}
}

func TestLongTextAndQwenTerminology(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s := string(raw)
		n := calls.Add(1)
		if strings.Contains(s, "Unused") || strings.Contains(s, "本地备注") || strings.Contains(s, "system") {
			t.Error("unrelated data")
		}
		if (n == 1) != strings.Contains(s, "长镜头") {
			t.Error("wrong glossary matches")
		}
		reply(w, fmt.Sprintf("片段%d", n))
	}))
	defer mock.Close()
	p, _ := storage.Provider("qwen-mt")
	st := fixtureAPI(p, mock.URL)
	st.BatchMaxChars = 400
	original := "Long take. " + strings.Repeat("a", 410)
	result, err := translateTextList(t.Context(), st, []storage.GlossaryEntry{
		{Source: "Long take", Target: "长镜头", Note: "本地备注"},
		{Source: "Unused", Target: "不发送"},
	}, []string{original})
	if err != nil || len(result) != 1 || result[0] != "片段1片段2" {
		t.Fatal(result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := translateTextList(ctx, st, nil, []string{original}); err != context.Canceled || calls.Load() != 2 {
		t.Fatal("cancel not honored", err)
	}
}

func TestProviderLanguagePairs(t *testing.T) {
	for _, r := range [][5]string{
		{"deepl", "简体中文", "英语", "ZH", "EN"}, {"deepl-pro", "auto", "繁体中文", "auto", "ZH-HANT"},
		{"youdao", "zh", "日语", "zh-CHS", "ja"}, {"microsoft", "英语", "繁体中文", "en", "zh-Hant"},
		{"baidu", "日语", "法语", "jp", "fra"}, {"qwen-mt", "auto", "繁体中文", "auto", "zh_tw"},
		{"immersive", "韩语", "简体中文", "ko", "zh-CN"}, {"google", "自动识别", "繁體中文", "auto", "zh-TW"},
	} {
		from, to, err := languagePair(storage.AppSettings{Provider: r[0], APISourceLang: r[1], TargetLang: r[2]})
		if err != nil || from != r[3] || to != r[4] {
			t.Error(r, from, to, err)
		}
	}
}
