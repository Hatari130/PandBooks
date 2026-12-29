package translator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var errTextShape = errors.New("没有识别到完整译文，请检查服务、密钥和接口地址")

// Never pass arbitrary error messages or raw bodies from a service into the
// persisted book. A short numeric error code is useful for provider support.
var numericCode = regexp.MustCompile("^[0-9]{1,9}$")

func codeError(code string) error {
	switch code {
	case "54003", "54005", "411", "412", "113":
		return errors.New("已触发服务频率限制，请稍后续译")
	case "54004", "401", "13003":
		return errors.New("额度不足，请检查翻译服务余额")
	case "52003", "54001", "101", "108", "202", "203", "13002":
		return errors.New("认证失败，请检查应用 ID、密钥和系统时间")
	}
	if numericCode.MatchString(code) {
		return fmt.Errorf("翻译服务返回错误 %s，请核对语言、权限与用量", code)
	}
	return errTextShape
}

type textRow struct {
	Text           string
	TranslatedText string
}

func decodeTranslations(provider string, raw []byte) ([]string, error) {
	switch provider {
	case "deepl", "deepl-pro", "immersive":
		var r struct{ Translations []textRow }
		if json.Unmarshal(raw, &r) != nil || len(r.Translations) == 0 {
			return nil, errTextShape
		}
		out := make([]string, len(r.Translations))
		for i, item := range r.Translations {
			out[i] = item.Text
		}
		return out, nil
	case "microsoft":
		var list []struct{ Translations []textRow }
		if json.Unmarshal(raw, &list) != nil {
			return nil, errTextShape
		}
		out := make([]string, len(list))
		for i, item := range list {
			if len(item.Translations) != 1 {
				return nil, errTextShape
			}
			out[i] = item.Translations[0].Text
		}
		return out, nil
	case "google":
		var r struct {
			Data struct{ Translations []textRow }
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		out := make([]string, len(r.Data.Translations))
		for i, item := range r.Data.Translations {
			out[i] = item.TranslatedText
		}
		return out, nil
	case "openl":
		var r struct {
			Status bool
			Result string
		}
		if json.Unmarshal(raw, &r) != nil || !r.Status {
			return nil, errTextShape
		}
		return []string{r.Result}, nil
	case "libretranslate", "caiyun":
		var r struct{ TranslatedText, Target json.RawMessage }
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		field := r.TranslatedText
		if provider == "caiyun" {
			field = r.Target
		}
		var out []string
		if json.Unmarshal(field, &out) == nil {
			return out, nil
		}
		var one string
		if json.Unmarshal(field, &one) != nil {
			return nil, errTextShape
		}
		return []string{one}, nil
	case "baidu":
		var r struct {
			Code json.Number            `json:"error_code"`
			Rows []struct{ Dst string } `json:"trans_result"`
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if r.Code != "" && r.Code != "52000" {
			return nil, codeError(string(r.Code))
		}
		var lines []string
		for _, item := range r.Rows {
			if strings.TrimSpace(item.Dst) == "" {
				return nil, errTextShape
			}
			lines = append(lines, item.Dst)
		}
		return []string{strings.Join(lines, "\n")}, nil
	case "youdao":
		var r struct {
			ErrorCode   json.Number
			Translation []string
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if r.ErrorCode != "0" {
			return nil, codeError(string(r.ErrorCode))
		}
		return r.Translation, nil
	case "youdao-llm":
		return youdaoStream(raw)
	case "niutrans-v2":
		var r struct {
			TgtText   string
			ErrorCode json.Number
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if r.ErrorCode != "" && r.ErrorCode != "0" {
			return nil, codeError(string(r.ErrorCode))
		}
		return []string{r.TgtText}, nil
	case "niutrans":
		var r struct {
			Text string      `json:"tgt_text"`
			Code json.Number `json:"error_code"`
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if r.Code != "" && r.Code != "0" {
			return nil, codeError(string(r.Code))
		}
		return []string{r.Text}, nil
	case "qwen-mt":
		var r struct {
			Choices []struct {
				Message      struct{ Content string }
				FinishReason string `json:"finish_reason"`
			}
		}
		if json.Unmarshal(raw, &r) != nil || len(r.Choices) != 1 {
			return nil, errTextShape
		}
		if err := checkFinishReason(r.Choices[0].FinishReason); err != nil {
			return nil, err
		}
		return []string{r.Choices[0].Message.Content}, nil
	case "tencent":
		var r struct {
			Response struct {
				TargetTextList []string
				Error          *struct{ Code string }
			}
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if r.Response.Error != nil {
			return nil, cloudFailure(r.Response.Error.Code)
		}
		return r.Response.TargetTextList, nil
	case "aliyun":
		var r struct {
			Code json.RawMessage
			Data struct{ Translated string }
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if code := strings.Trim(string(r.Code), "\""); code != "200" {
			return nil, cloudFailure(code)
		}
		return []string{r.Data.Translated}, nil
	case "volcengine":
		var r struct {
			ResponseMetadata struct{ Error *struct{ Code string } }
			TranslationList  []struct{ Translation string }
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, errTextShape
		}
		if r.ResponseMetadata.Error != nil {
			return nil, cloudFailure(r.ResponseMetadata.Error.Code)
		}
		out := make([]string, len(r.TranslationList))
		for i, item := range r.TranslationList {
			out[i] = item.Translation
		}
		return out, nil
	}
	return nil, errTextShape
}

func cloudFailure(code string) error {
	c := strings.ToLower(code)
	switch {
	case strings.Contains(c, "limit"), strings.Contains(c, "throttl"):
		return errors.New("请求超过服务限制，请稍后续译")
	case strings.Contains(c, "balance"), strings.Contains(c, "amount"), strings.Contains(c, "arrear"):
		return errors.New("请检查翻译服务的用量与余额")
	case strings.Contains(c, "language"):
		return errors.New("服务无法识别语种，请指定原文语言或更换目标语言")
	default:
		return errors.New("服务拒绝翻译，请核对云账号权限、密钥、区域和系统时间")
	}
}

// Youdao's increment stream ends at HTTP EOF. Read the bounded response to
// completion before decoding; a transport error or a bad frame discards it.
func youdaoStream(raw []byte) ([]string, error) {
	var out strings.Builder
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == ':' || bytes.HasPrefix(line, []byte("event:")) || bytes.HasPrefix(line, []byte("id:")) {
			continue
		}
		line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if string(line) == "[DONE]" {
			break
		}
		var r struct {
			Code       json.Number
			Successful *bool
			Data       struct{ TransIncre, TransFull string }
		}
		if json.Unmarshal(line, &r) != nil {
			return nil, errTextShape
		}
		if r.Code != "0" || (r.Successful != nil && !*r.Successful) {
			return nil, codeError(string(r.Code))
		}
		if r.Data.TransFull != "" {
			out.Reset()
			out.WriteString(r.Data.TransFull)
		} else {
			out.WriteString(r.Data.TransIncre)
		}
	}
	if out.Len() == 0 {
		return nil, errTextShape
	}
	return []string{out.String()}, nil
}
