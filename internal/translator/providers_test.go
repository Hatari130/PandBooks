package translator

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bookpress/internal/storage"
)

func fixtureAPI(p storage.ProviderPreset, endpoint string) storage.AppSettings {
	st := storage.AppSettings{EngineMode: "api", Provider: p.Key, APIKey: "fixture-key", BaseURL: endpoint, TargetLang: "简体中文", APIRegion: p.Region, Model: p.Model}
	if p.IDLabel != "" {
		st.APIID = "sample-id"
	}
	if st.Model == "" && !p.TranslationOnly {
		st.Model = "sample-model"
	}
	return st
}

// Exercise each registry entry through the actual test-translation code and
// HTTP transport. An added provider must speak a known wire protocol.
func TestAllTranslationPresets(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range storage.DefaultPresets() {
		if seen[p.Key] || p.Name == "" || p.Key == "" {
			t.Fatalf("duplicate/malformed provider %q", p.Key)
		}
		seen[p.Key] = true
		t.Run(p.Key, func(t *testing.T) {
			var requests atomic.Int32
			const sample = "This book is interesting."
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				form, _ := url.ParseQuery(body)
				if r.Method != "POST" || (!strings.Contains(body, sample) && !strings.Contains(form.Get("q")+form.Get("i")+form.Get("src_text")+form.Get("srcText")+form.Get("SourceText"), sample)) {
					t.Error("wrong sample or method")
				}
				if strings.Contains(r.URL.RawQuery, "fixture-key") || strings.Contains(body, "<seg") || strings.Contains(body, "glossary") {
					t.Error("key or prompt leaked")
				}
				header := func(name, want string) {
					if r.Header.Get(name) != want {
						t.Errorf("%s header missing", name)
					}
				}
				has := func(patterns ...string) {
					for _, s := range patterns {
						if !strings.Contains(body, s) {
							t.Errorf("missing field %s", s)
						}
					}
				}
				if p.TranslationOnly && strings.Contains(body, "system") {
					t.Error("translation provider received a chat prompt")
				}
				response := `{"translations":[{"text":"译文"}]}`
				switch p.Key {
				case "deepl", "deepl-pro":
					header("Authorization", "DeepL-Auth-Key fixture-key")
					has(`"target_lang":"ZH-HANS"`, `"text":[`)
					if strings.Contains(body, "source_lang") {
						t.Error("auto source must be omitted")
					}
				case "microsoft":
					header("Ocp-Apim-Subscription-Key", "fixture-key")
					if r.URL.Query().Get("to") != "zh-Hans" || r.URL.Query().Get("api-version") != "3.0" || r.URL.Query().Has("from") {
						t.Error("bad translate query")
					}
					has(`"Text":`)
					response = "[" + response + "]"
				case "google":
					header("X-Goog-Api-Key", "fixture-key")
					has(`"target":"zh-CN"`, `"format":"text"`, `"q":[`)
					response = `{"data":{"translations":[{"translatedText":"译文"}]}}`
				case "openl":
					has(`"apikey":"fixture-key"`, `"target_lang":"zh"`, `"source_lang":"auto"`, `"text":"This book is interesting."`)
					response = `{"status":true,"result":"译文"}`
				case "libretranslate":
					has(`"api_key":"fixture-key"`, `"q":[`, `"source":"auto"`)
					response = `{"translatedText":["译文"]}`
				case "immersive":
					header("Authorization", "Bearer fixture-key")
					has(`"text_list":[`, `"source_lang":"auto"`, `"target_lang":"zh-CN"`)
				case "caiyun":
					header("X-Authorization", "token fixture-key")
					has(`"detect":true`, `"trans_type":"auto2zh"`, `"source":[`)
					response = `{"target":["译文"]}`
				case "qwen-mt":
					header("Authorization", "Bearer fixture-key")
					has(`"translation_options":`, `"target_lang":"zh"`, `"role":"user"`)
					response = `{"choices":[{"message":{"content":"译文"},"finish_reason":"stop"}]}`
				case "baidu":
					want := fmt.Sprintf("%x", md5.Sum([]byte("sample-id"+sample+form.Get("salt")+"fixture-key")))
					if form.Get("appid") != "sample-id" || form.Get("from") != "auto" || form.Get("to") != "zh" || form.Get("sign") != want {
						t.Error("bad Baidu parameters")
					}
					response = `{"trans_result":[{"dst":"译文"}]}`
				case "youdao", "youdao-llm":
					want := fmt.Sprintf("%x", sha256.Sum256([]byte("sample-idThis book 25teresting."+form.Get("salt")+form.Get("curtime")+"fixture-key")))
					if form.Get("appKey") != "sample-id" || form.Get("signType") != "v3" || form.Get("sign") != want || form.Get("to") != "zh-CHS" {
						t.Error("bad Youdao v3 parameters")
					}
					response = `{"errorCode":"0","translation":["译文"]}`
					if p.Key == "youdao-llm" {
						if form.Get("i") != sample || form.Get("streamType") != "increment" {
							t.Error("bad streaming fields")
						}
						w.Header().Set("Content-Type", "text/event-stream")
						response = "event: message\ndata: " + `{"code":"0","successful":true,"data":{"transIncre":"译"}}` + "\n\ndata: " + `{"code":"0","successful":true,"data":{"transIncre":"文"}}` + "\n\n"
					}
				case "niutrans-v2":
					signed := "apikey=fixture-key&appId=sample-id&from=auto&srcText=" + sample + "&timestamp=" + form.Get("timestamp") + "&to=zh"
					if form.Get("authStr") != fmt.Sprintf("%x", md5.Sum([]byte(signed))) || form.Get("srcText") != sample || form.Has("apikey") {
						t.Error("incorrect v2 authorization")
					}
					response = `{"tgtText":"译文"}`
				case "niutrans":
					if form.Get("apikey") != "fixture-key" || form.Get("to") != "zh" || form.Get("src_text") != sample {
						t.Error("wrong NiuTrans fields")
					}
					response = `{"tgt_text":"译文"}`
				case "tencent":
					header("X-TC-Action", "TextTranslateBatch")
					header("X-TC-Region", "ap-guangzhou")
					has(`"SourceTextList":[`, `"ProjectId":0`)
					response = `{"Response":{"TargetTextList":["译文"]}}`
				case "aliyun":
					header("X-Acs-Action", "TranslateGeneral")
					header("X-Acs-Version", "2018-10-12")
					if form.Get("SourceLanguage") != "auto" || form.Get("TargetLanguage") != "zh" {
						t.Error("bad language")
					}
					response = `{"Code":200,"Data":{"Translated":"译文"}}`
				case "volcengine":
					if r.URL.Query().Get("Action") != "TranslateText" || r.URL.Query().Get("Version") != "2020-06-01" {
						t.Error("bad query")
					}
					has(`"TextList":[`, `"TargetLanguage":"zh"`)
					response = `{"TranslationList":[{"Translation":"译文"}]}`
				case "claude":
					header("x-api-key", "fixture-key")
					header("anthropic-version", "2023-06-01")
					has(`"max_tokens":`, `"system":`)
					response = `{"stop_reason":"end_turn","content":[{"type":"thinking","text":"skip"},{"type":"text","text":"译文"}]}`
				default:
					if p.TranslationOnly {
						t.Errorf("uncovered translation protocol %s", p.Key)
					}
					if p.Key == "azure-openai" {
						header("api-key", "fixture-key")
					} else {
						header("Authorization", "Bearer fixture-key")
					}
					if r.URL.Path != "/chat/completions" {
						t.Error("expected chat endpoint")
					}
					has(`"messages":`, `"role":"system"`, `"model":`)
					response = `{"choices":[{"message":{"content":"译文"},"finish_reason":"stop"}]}`
				}
				fmt.Fprint(w, response)
			}))
			defer remote.Close()
			st := fixtureAPI(p, remote.URL)
			if p.BaseURL != "" {
				seed := st
				seed.BaseURL = p.BaseURL
				if err := ValidateTranslation(seed); err != nil {
					t.Fatal(err)
				}
			}
			if err := ValidateTranslation(st); err != nil {
				t.Fatal(err)
			}
			if p.TranslationOnly {
				if _, err := CallLLM(t.Context(), st, "chat", "unrelated", nil); err == nil {
					t.Fatal("chat to translation endpoint")
				}
				if _, err := CallChatSession(t.Context(), st, "system", "question", nil, nil); err == nil {
					t.Fatal("chat history to translation endpoint")
				}
			}
			out, _, err := TestLLMConnection(t.Context(), st)
			if err != nil || out != "译文" || requests.Load() != 1 {
				t.Fatalf("got %q err=%v requests=%d", out, err, requests.Load())
			}
		})
	}
}

func TestTextBatchAlignmentAndProtection(t *testing.T) {
	cases := []struct {
		reply string
		ok    bool
	}{
		{`{"translations":[{"text":"电影⟦1⟧"},{"text":"⟦1⟧城市⟦2⟧"}]}`, true},
		{`{"translations":[{"text":"电影⟦1⟧"}]}`, false},
		{`{"translations":[{"text":"电影"},{"text":"城市"}]}`, false},
		{`{"translations":[{"text":"电影⟦1⟧"},{"text":"⟦2⟧城市⟦1⟧"}]}`, false},
		{`{"translations":[{"text":"电影⟦1⟧"},{"text":" "}]}`, false},
		{`{"translations":[{"text":"电影⟦1⟧"},{"text":"⟦1⟧城市⟦2⟧"},{"text":"unexpected"}]}`, false},
		{"<html>sign in</html>", false},
	}
	for _, c := range cases {
		var calls atomic.Int32
		mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Texts []string `json:"text_list"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			if !slices.Equal(body.Texts, []string{"Film⟦1⟧", "⟦1⟧City⟦2⟧"}) {
				t.Error("marker encoding", body.Texts)
			}
			calls.Add(1)
			fmt.Fprint(w, c.reply)
		}))
		st := storage.AppSettings{Provider: "immersive", EngineMode: "api", BaseURL: mock.URL}
		out, err := translateTextList(t.Context(), st, nil, []string{"Film<sup>2</sup>", "**City**"})
		mock.Close()
		if (err == nil) != c.ok || calls.Load() != 1 || (err != nil && out != nil) {
			t.Fatalf("partial or repeated response: %v %v", out, err)
		}
		if c.ok && !slices.Equal(out, []string{"电影<sup>2</sup>", "**城市**"}) {
			t.Fatal(out)
		}
	}
}

func TestMTLimitsAndCancellation(t *testing.T) {
	if youdaoInput("这是一段用来校验汉字截断的中文示例句子文本") != "这是一段用来校验汉字21断的中文示例句子文本" {
		t.Error("Unicode length for Youdao")
	}
	s := strings.Repeat("字", 399) + "⟦1⟧" + strings.Repeat("文", 425)
	parts := splitText(s, 400)
	if len(parts) != 3 || strings.Join(parts, "") != s || !strings.HasPrefix(parts[1], "⟦1⟧") {
		t.Fatal("Unicode split broke marker")
	}
	ctx, cancel := context.WithCancel(withPacing(t.Context(), time.Hour))
	if err := waitForRequest(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if waitForRequest(ctx) != context.Canceled {
		t.Fatal("waiting after cancellation")
	}
}
