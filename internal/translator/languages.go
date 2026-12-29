package translator

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"bookpress/internal/storage"
)

// The existing target field also accepts free-form instructions for LLMs.
// Only text-translation APIs need a language code.
var languageNames = map[string]string{
	"自动": "auto", "自动识别": "auto", "自动检测": "auto",
	"中文": "zh-CN", "简中": "zh-CN", "简体": "zh-CN", "中文简体": "zh-CN", "中文（简体）": "zh-CN", "简体中文": "zh-CN", "汉语": "zh-CN",
	"chinese": "zh-CN", "simplified chinese": "zh-CN", "zh": "zh-CN", "zh-cn": "zh-CN", "zh-hans": "zh-CN", "zh-chs": "zh-CN",
	"繁中": "zh-TW", "繁体": "zh-TW", "中文繁体": "zh-TW", "中文（繁体）": "zh-TW", "繁体中文": "zh-TW", "繁體中文": "zh-TW",
	"traditional chinese": "zh-TW", "zh-tw": "zh-TW", "zh-hant": "zh-TW", "zh-cht": "zh-TW",
	"英语": "en", "英文": "en", "english": "en", "英式英语": "en-GB", "美式英语": "en-US",
	"日语": "ja", "日文": "ja", "日本語": "ja", "japanese": "ja", "韩语": "ko", "韩文": "ko", "korean": "ko",
	"法语": "fr", "法文": "fr", "french": "fr", "德语": "de", "德文": "de", "german": "de", "俄语": "ru", "俄文": "ru", "russian": "ru",
	"西班牙语": "es", "西语": "es", "spanish": "es", "葡萄牙语": "pt", "葡语": "pt", "portuguese": "pt", "意大利语": "it", "italian": "it",
	"阿拉伯语": "ar", "泰语": "th", "荷兰语": "nl", "越南语": "vi", "波兰语": "pl", "印尼语": "id", "印地语": "hi", "土耳其语": "tr", "马来语": "ms", "瑞典语": "sv", "乌克兰语": "uk",
}
var langCode = regexp.MustCompile("^[A-Za-z]{2,3}([-_][A-Za-z0-9]{2,8}){0,2}$")

func canonicalLang(s string) string {
	s = strings.TrimSpace(s)
	if code, ok := languageNames[strings.ToLower(strings.ReplaceAll(s, "_", "-"))]; ok {
		return code
	}
	if strings.EqualFold(s, "auto") {
		return "auto"
	}
	if !langCode.MatchString(s) {
		return ""
	}
	if len(s) <= 3 {
		return strings.ToLower(s)
	}
	return s
}

var baiduCodes = map[string]string{
	"zh-CN": "zh", "zh-TW": "cht", "ja": "jp", "ko": "kor", "fr": "fra", "es": "spa", "ar": "ara",
	"bg": "bul", "et": "est", "da": "dan", "fi": "fin", "ro": "rom", "sl": "slo", "sv": "swe", "vi": "vie",
}

func serviceLang(provider, code string, source bool) string {
	if code == "auto" {
		return code
	}
	if provider == "deepl" || provider == "deepl-pro" {
		if code == "zh-CN" || code == "zh-TW" {
			if source {
				return "ZH"
			}
			if code == "zh-TW" {
				return "ZH-HANT"
			}
			return "ZH-HANS"
		}
		if source {
			code, _, _ = strings.Cut(code, "-")
		}
		return strings.ToUpper(code)
	}
	if provider == "immersive" || provider == "google" {
		return code
	}
	if strings.HasPrefix(code, "en-") {
		code = "en"
	}
	if provider == "baidu" {
		if mapped := baiduCodes[code]; mapped != "" {
			return mapped
		}
	}
	if code != "zh-CN" && code != "zh-TW" {
		return code
	}
	zh, tw := "zh", "zh-TW"
	switch provider {
	case "microsoft":
		zh, tw = "zh-Hans", "zh-Hant"
	case "youdao", "youdao-llm":
		zh, tw = "zh-CHS", "zh-CHT"
	case "qwen-mt":
		tw = "zh_tw"
	case "caiyun", "volcengine", "libretranslate":
		tw = "zh-Hant"
	case "aliyun":
		tw = "zh-tw"
	case "niutrans", "niutrans-v2":
		tw = "cht"
	}
	if code == "zh-TW" {
		return tw
	}
	return zh
}

func languagePair(st storage.AppSettings) (string, string, error) {
	source, target := canonicalLang(st.APISourceLang), canonicalLang(st.TargetLang)
	if strings.TrimSpace(st.APISourceLang) == "" {
		source = "auto"
	}
	if strings.TrimSpace(st.TargetLang) == "" {
		target = "zh-CN"
	}
	if source == "" || target == "" || target == "auto" {
		return "", "", errors.New("请选择原文和目标语言，或填写该服务支持的语言代码（如 en、zh-CN）")
	}
	if source == target {
		return "", "", errors.New("原文和目标语言相同，请修改目标语言或使用自动识别")
	}
	if st.Provider == "caiyun" && target != "zh-CN" && target != "zh-TW" && target != "en" && target != "ja" && target != "ko" {
		return "", "", fmt.Errorf("彩云小译不支持目标语言 %s，请换用其他翻译服务", target)
	}
	return serviceLang(st.Provider, source, true), serviceLang(st.Provider, target, false), nil
}
