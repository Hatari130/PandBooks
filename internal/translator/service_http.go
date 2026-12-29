package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"bookpress/internal/storage"
)

const maxAPIReply = 4 << 20

func postData(ctx context.Context, endpoint, contentType string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(endpoint), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("接口地址无效")
	}
	req.Header.Set("Content-Type", contentType)
	return req, nil
}
func postJSON(ctx context.Context, endpoint string, value any) (*http.Request, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return postData(ctx, endpoint, "application/json", body)
}

func sendAPI(req *http.Request) ([]byte, error) {
	resp, err := apiClient(180 * time.Second).Do(req)
	if err != nil {
		return nil, transportProblem(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, responseError(resp.StatusCode, nil)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIReply+1))
	if err != nil {
		return nil, transportProblem(err)
	}
	if len(raw) > maxAPIReply {
		return nil, errors.New("服务返回的数据过大，未保存不完整译文")
	}
	return raw, nil
}

func allowsTemperature(st storage.AppSettings) bool {
	if st.Provider == "kimi" || st.Provider == "grok" || st.Provider == "claude" {
		return false
	}
	name := strings.ToLower(st.Model)
	if _, tail, ok := strings.Cut(name, "/"); ok {
		name = tail
	}
	for _, prefix := range []string{"gpt-5", "gpt-6", "o1", "o3", "o4", "kimi-k", "deepseek-reasoner"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

// Anthropic Messages uses a separate system field and block-array content.
func claudeMessages(ctx context.Context, st storage.AppSettings, messages []map[string]string, onDelta func(string)) (string, error) {
	payload := map[string]any{"model": st.Model, "max_tokens": 8192}
	if len(messages) > 0 && messages[0]["role"] == "system" {
		payload["system"] = messages[0]["content"]
		messages = messages[1:]
	}
	payload["messages"] = messages
	url := strings.TrimRight(strings.TrimSpace(st.BaseURL), "/")
	if strings.HasSuffix(url, "/v1") {
		url += "/messages"
	}
	req, err := postJSON(ctx, url, payload)
	if err != nil {
		return "", err
	}
	req.Header.Set("x-api-key", st.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	raw, err := sendAPI(req)
	if err != nil {
		return "", err
	}
	var r struct {
		StopReason string `json:"stop_reason"`
		Content    []struct{ Type, Text string }
	}
	if json.Unmarshal(raw, &r) != nil || r.StopReason == "" {
		return "", errors.New("Claude 响应不完整，请检查 Messages 接口")
	}
	if r.StopReason != "end_turn" && r.StopReason != "stop_sequence" {
		return "", errors.New("Claude 未完成生成，请减小单批字数后重试")
	}
	var b strings.Builder
	for _, p := range r.Content {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", errors.New("Claude 没有返回译文")
	}
	if onDelta != nil {
		onDelta(out)
	}
	return out, nil
}

func requestTranslation(ctx context.Context, st storage.AppSettings, from, to string, rows []string, terms []storage.GlossaryEntry) ([]string, error) {
	p, _ := storage.Provider(st.Provider)
	req, err := textRequest(ctx, st, from, to, rows, terms)
	if err == nil {
		var body []byte
		body, err = sendAPI(req)
		if err == nil {
			var texts []string
			texts, err = decodeTranslations(st.Provider, body)
			if err == nil {
				return texts, nil
			}
		}
	}
	return nil, fmt.Errorf("%s · %w", p.Name, err)
}
