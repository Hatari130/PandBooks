package translator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"bookpress/internal/storage"
)

// A translation-only provider must never receive chat, word lookup, or
// glossary extraction prompts. Existing plugins use ValidateAutomatic for AI.
func TranslationOnly(st storage.AppSettings) bool {
	p, ok := storage.Provider(st.Provider)
	return st.EngineMode == "api" && ok && p.TranslationOnly
}

func ValidateTranslation(st storage.AppSettings) error {
	if st.EngineMode == "api" {
		return validateAPI(st)
	}
	return ValidateAutomatic(st)
}

func apiEndpoint(raw string) (*url.URL, bool, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, false, errors.New("请填写有效的翻译接口地址，密钥请单独填写")
	}
	host := u.Hostname()
	local := strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	if u.Scheme != "https" && !local {
		return nil, false, errors.New("远程翻译服务请使用 HTTPS。本机服务可填 http://127.0.0.1 和端口")
	}
	return u, local, nil
}

// Never follow a redirect with a book fragment or a provider-specific
// authentication header. All endpoints in the registry are final URLs.
func apiClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

var regionPattern = regexp.MustCompile("^[A-Za-z0-9-]{1,64}$")

func validateAPI(st storage.AppSettings) error {
	p, known := storage.Provider(st.Provider)
	u, local, err := apiEndpoint(st.BaseURL)
	if err != nil {
		return err
	}
	if strings.ContainsAny(st.APIKey+st.APIID, "\r\n\x00") {
		return errors.New("密钥或应用 ID 包含换行，请重新填写")
	}
	if p.IDLabel != "" && strings.TrimSpace(st.APIID) == "" {
		return fmt.Errorf("请填写%s的 %s", p.Name, p.IDLabel)
	}
	if strings.TrimSpace(st.APIKey) == "" && !(local && p.IDLabel == "") && st.Provider != "immersive" && st.Provider != "libretranslate" {
		label := p.KeyLabel
		if label == "" {
			label = "API Key"
		}
		return fmt.Errorf("请填写%s的 %s", p.Name, label)
	}
	if !p.TranslationOnly || p.Model != "" {
		if strings.TrimSpace(st.Model) == "" {
			return errors.New("请填写模型名称或部署名称")
		}
	}
	if !known || !p.TranslationOnly {
		return nil
	}
	if (st.Provider == "microsoft" || st.Provider == "tencent") && st.APIRegion != "" && !regionPattern.MatchString(st.APIRegion) {
		return errors.New("请填写正确的服务区域代码")
	}
	switch st.Provider {
	case "volcengine", "tencent", "aliyun":
		if u.RawQuery != "" || (u.Path != "" && u.Path != "/") {
			return errors.New("云签名接口请填写服务根地址，不带路径和参数")
		}
	case "deepl-pro":
		if strings.HasSuffix(st.APIKey, ":fx") {
			return errors.New("这是 DeepL API Free 密钥，请选择 DeepL API Free")
		}
	}
	_, _, err = languagePair(st)
	return err
}

func transportProblem(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return errors.New("翻译服务响应超时，请检查网络后续译")
	}
	return errors.New("无法连接翻译服务，请检查接口地址、网络和 HTTPS 证书")
}
