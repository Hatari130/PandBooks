package translator

import (
	"context"
	"crypto/md5" // Baidu's documented signing format
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bookpress/internal/storage"
)

func requestNonce() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func textRequest(ctx context.Context, st storage.AppSettings, from, to string, rows []string, terms []storage.GlossaryEntry) (*http.Request, error) {
	endpoint := strings.TrimSpace(st.BaseURL)
	key := strings.TrimSpace(st.APIKey)
	headers := http.Header{}
	var payload any
	form := url.Values{}
	manualSource := from != "auto"
	switch st.Provider {
	case "deepl", "deepl-pro":
		headers.Set("Authorization", "DeepL-Auth-Key "+key)
		body := map[string]any{"text": rows, "target_lang": to}
		if manualSource {
			body["source_lang"] = from
		}
		payload = body
	case "microsoft":
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, errors.New("微软翻译地址无效")
		}
		q := u.Query()
		q.Set("api-version", "3.0")
		q.Set("to", to)
		q.Del("from")
		if manualSource {
			q.Set("from", from)
		}
		u.RawQuery = q.Encode()
		endpoint = u.String()
		headers.Set("Ocp-Apim-Subscription-Key", key)
		if st.APIRegion != "" {
			headers.Set("Ocp-Apim-Subscription-Region", st.APIRegion)
		}
		list := make([]map[string]string, len(rows))
		for i, s := range rows {
			list[i] = map[string]string{"Text": s}
		}
		payload = list
	case "google":
		headers.Set("X-Goog-Api-Key", key)
		body := map[string]any{"q": rows, "target": to, "format": "text"}
		if manualSource {
			body["source"] = from
		}
		payload = body
	case "caiyun":
		headers.Set("X-Authorization", "token "+key)
		payload = map[string]any{"source": rows, "trans_type": from + "2" + to, "detect": !manualSource, "request_id": requestNonce()}
	case "immersive":
		if key != "" {
			headers.Set("Authorization", "Bearer "+key)
		}
		payload = map[string]any{"text_list": rows, "source_lang": from, "target_lang": to}
	case "openl":
		payload = map[string]string{"text": rows[0], "source_lang": from, "target_lang": to, "apikey": key}
	case "libretranslate":
		body := map[string]any{"source": from, "target": to, "format": "text", "q": rows}
		if key != "" {
			body["api_key"] = key
		}
		payload = body
	case "qwen-mt":
		headers.Set("Authorization", "Bearer "+key)
		options := map[string]any{"source_lang": from, "target_lang": to}
		if hits := matchGlossary(terms, rows[0]); len(hits) > 0 {
			var pairs []map[string]string
			for _, hit := range hits[:min(len(hits), 30)] {
				pairs = append(pairs, map[string]string{"source": hit.Source, "target": hit.Target})
			}
			options["terms"] = pairs
		}
		payload = map[string]any{"model": st.Model, "messages": []map[string]string{{"role": "user", "content": rows[0]}}, "translation_options": options}
	case "baidu":
		salt := requestNonce()
		sign := md5.Sum([]byte(st.APIID + rows[0] + salt + key))
		form = url.Values{"q": {rows[0]}, "from": {from}, "to": {to}, "appid": {st.APIID}, "salt": {salt}, "sign": {hex.EncodeToString(sign[:])}}
	case "youdao", "youdao-llm":
		q := rows[0]
		salt, now := requestNonce(), strconv.FormatInt(time.Now().Unix(), 10)
		sign := sha256.Sum256([]byte(st.APIID + youdaoInput(q) + salt + now + key))
		form = url.Values{"from": {from}, "to": {to}, "appKey": {st.APIID}, "salt": {salt}, "curtime": {now}, "signType": {"v3"}, "sign": {hex.EncodeToString(sign[:])}}
		if st.Provider == "youdao-llm" {
			form.Set("i", q)
			form.Set("streamType", "increment")
			headers.Set("Accept", "text/event-stream")
		} else {
			form.Set("q", q)
		}
	case "niutrans-v2":
		stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		raw := "apikey=" + key + "&appId=" + st.APIID + "&from=" + from + "&srcText=" + rows[0] + "&timestamp=" + stamp + "&to=" + to
		sign := md5.Sum([]byte(raw))
		form = url.Values{"appId": {st.APIID}, "from": {from}, "to": {to}, "timestamp": {stamp}, "srcText": {rows[0]}, "authStr": {hex.EncodeToString(sign[:])}}
	case "niutrans":
		form = url.Values{"from": {from}, "to": {to}, "apikey": {key}, "src_text": {rows[0]}}
	case "tencent", "aliyun", "volcengine":
		return signedTextRequest(ctx, st, from, to, rows, time.Now().UTC(), requestNonce())
	default:
		return nil, errors.New("此接口尚未配置翻译协议")
	}
	var req *http.Request
	var err error
	if len(form) > 0 {
		req, err = postData(ctx, endpoint, "application/x-www-form-urlencoded", []byte(form.Encode()))
	} else {
		req, err = postJSON(ctx, endpoint, payload)
	}
	if err != nil {
		return nil, err
	}
	for k, values := range headers {
		req.Header[k] = values
	}
	return req, nil
}

func youdaoInput(q string) string {
	r := []rune(q)
	if len(r) <= 20 {
		return q
	}
	return fmt.Sprintf("%s%d%s", string(r[:10]), len(r), string(r[len(r)-10:]))
}
