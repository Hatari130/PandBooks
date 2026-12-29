package translator

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bookpress/internal/storage"
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSteps(key string, messages ...string) string {
	bytes := []byte(key)
	for _, msg := range messages {
		mac := hmac.New(sha256.New, bytes)
		mac.Write([]byte(msg))
		bytes = mac.Sum(nil)
	}
	return hex.EncodeToString(bytes)
}

// Each service signs the exact bytes sent. All three use POST / with a
// fixed, canonical query and a different set of required signed headers.
func canonicalDigest(req *http.Request, fields, hash string) string {
	var headers strings.Builder
	for _, name := range strings.Split(fields, ";") {
		value := req.Header.Get(name)
		if name == "host" {
			value = req.URL.Host
		}
		if name == "x-tc-action" {
			value = strings.ToLower(value)
		}
		headers.WriteString(name + ":" + strings.TrimSpace(value) + "\n")
	}
	raw := strings.Join([]string{req.Method, "/", req.URL.RawQuery, headers.String(), fields, hash}, "\n")
	return digest([]byte(raw))
}

func signedTextRequest(ctx context.Context, st storage.AppSettings, from, to string, rows []string, now time.Time, nonce string) (*http.Request, error) {
	contentType := "application/json"
	var body []byte
	var err error
	switch st.Provider {
	case "tencent":
		contentType += "; charset=utf-8"
		body, err = json.Marshal(map[string]any{"Source": from, "Target": to, "SourceTextList": rows, "ProjectId": 0})
	case "aliyun":
		contentType = "application/x-www-form-urlencoded"
		form := url.Values{"SourceLanguage": {from}, "TargetLanguage": {to}, "SourceText": {rows[0]}, "FormatType": {"text"}, "Scene": {"general"}}
		body = []byte(form.Encode())
	case "volcengine":
		data := map[string]any{"TargetLanguage": to, "TextList": rows}
		if from != "auto" {
			data["SourceLanguage"] = from
		}
		body, err = json.Marshal(data)
	default:
		return nil, errors.New("云端翻译服务不支持该签名")
	}
	if err != nil {
		return nil, err
	}
	req, err := postData(ctx, st.BaseURL, contentType, body)
	if err != nil {
		return nil, err
	}
	req.URL.Path = "/"
	h := req.Header
	hash := digest(body)
	now = now.UTC()
	var auth string
	switch st.Provider {
	case "tencent":
		const fields = "content-type;host;x-tc-action"
		const alg = "TC3-HMAC-SHA256"
		stamp := strconv.FormatInt(now.Unix(), 10)
		date := now.Format("2006-01-02")
		scope := date + "/tmt/tc3_request"
		region := st.APIRegion
		if region == "" {
			region = "ap-guangzhou"
		}
		h.Set("X-TC-Action", "TextTranslateBatch")
		h.Set("X-TC-Version", "2018-03-21")
		h.Set("X-TC-Timestamp", stamp)
		h.Set("X-TC-Region", region)
		input := strings.Join([]string{alg, stamp, scope, canonicalDigest(req, fields, hash)}, "\n")
		sig := hmacSteps("TC3"+st.APIKey, date, "tmt", "tc3_request", input)
		auth = alg + " Credential=" + st.APIID + "/" + scope + ", SignedHeaders=" + fields + ", Signature=" + sig
	case "aliyun":
		const fields = "host;x-acs-action;x-acs-content-sha256;x-acs-date;x-acs-signature-nonce;x-acs-version"
		const alg = "ACS3-HMAC-SHA256"
		h.Set("x-acs-action", "TranslateGeneral")
		h.Set("x-acs-version", "2018-10-12")
		h.Set("x-acs-date", now.Format(time.RFC3339))
		h.Set("x-acs-signature-nonce", nonce)
		h.Set("x-acs-content-sha256", hash)
		input := alg + "\n" + canonicalDigest(req, fields, hash)
		auth = alg + " Credential=" + st.APIID + ",SignedHeaders=" + fields + ",Signature=" + hmacSteps(st.APIKey, input)
	case "volcengine":
		const fields = "content-type;host;x-content-sha256;x-date"
		const alg = "HMAC-SHA256"
		stamp := now.Format("20060102T150405Z")
		date := stamp[:8]
		scope := date + "/cn-north-1/translate/request"
		req.URL.RawQuery = "Action=TranslateText&Version=2020-06-01"
		h.Set("X-Date", stamp)
		h.Set("X-Content-Sha256", hash)
		input := strings.Join([]string{alg, stamp, scope, canonicalDigest(req, fields, hash)}, "\n")
		sig := hmacSteps(st.APIKey, date, "cn-north-1", "translate", "request", input)
		auth = alg + " Credential=" + st.APIID + "/" + scope + ", SignedHeaders=" + fields + ", Signature=" + sig
	}
	h.Set("Authorization", auth)
	return req, nil
}
