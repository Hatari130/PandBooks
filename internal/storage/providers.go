package storage

// Keep provider defaults separate from user choices. Lookups never replace a
// saved endpoint or model; in particular a custom host must keep its own key.
var providerDefaults = []ProviderPreset{
	{Key: "qwen-mt", Name: "通义翻译 Qwen-MT", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", Model: "qwen-mt-flash", Guide: "https://help.aliyun.com/zh/model-studio/machine-translation", TranslationOnly: true, Hint: "使用阿里云百炼密钥。翻译时会带上本段命中的书内术语。"},
	{Key: "deepl", Name: "DeepL API Free", BaseURL: "https://api-free.deepl.com/v2/translate", Guide: "https://developers.deepl.com/docs/getting-started/auth", TranslationOnly: true, Hint: "适用于以 :fx 结尾的 DeepL API Free 密钥。"},
	{Key: "deepl-pro", Name: "DeepL API Pro", BaseURL: "https://api.deepl.com/v2/translate", Guide: "https://developers.deepl.com/docs/getting-started/auth", TranslationOnly: true, Hint: "需要 DeepL API Pro 密钥。"},
	{Key: "microsoft", Name: "微软 Azure 翻译", BaseURL: "https://api.cognitive.microsofttranslator.com/translate", Guide: "https://learn.microsoft.com/azure/ai-services/translator/text-translation/reference/authentication", TranslationOnly: true, KeyLabel: "订阅密钥", Hint: "全局资源可留空区域。多服务或区域资源请填写所在区域。"},
	{Key: "google", Name: "Google Cloud Translation", BaseURL: "https://translation.googleapis.com/language/translate/v2", Guide: "https://docs.cloud.google.com/translate/docs/reference/rest/v2/translate", TranslationOnly: true, Hint: "请使用已启用 Cloud Translation Basic v2 的 Google Cloud 密钥。"},
	{Key: "baidu", Name: "百度翻译", BaseURL: "https://fanyi-api.baidu.com/api/trans/vip/translate", Guide: "https://fanyi-api.baidu.com/product/11", TranslationOnly: true, IDLabel: "APP ID", KeyLabel: "密钥", Hint: "使用百度翻译开放平台的通用文本翻译 API。"},
	{Key: "youdao", Name: "有道智云", BaseURL: "https://openapi.youdao.com/api", Guide: "https://ai.youdao.com/DOCSIRMA/html/trans/api/wbfy/index.html", TranslationOnly: true, IDLabel: "应用 ID", KeyLabel: "应用密钥"},
	{Key: "youdao-llm", Name: "有道子曰大模型翻译", BaseURL: "https://openapi.youdao.com/proxy/http/llm-trans", Guide: "https://ai.youdao.com/DOCSIRMA/html/trans/api/dmxfy/index.html", TranslationOnly: true, IDLabel: "应用 ID", KeyLabel: "应用密钥"},
	{Key: "caiyun", Name: "彩云小译", BaseURL: "https://api.interpreter.caiyunai.com/v1/translator", Guide: "https://docs.caiyunapp.com/lingocloud-api/index.html", TranslationOnly: true, KeyLabel: "翻译 API Token", Hint: "使用彩云翻译 API 令牌，请留意服务支持的语种。"},
	{Key: "niutrans-v2", Name: "小牛翻译 v2", BaseURL: "https://api.niutrans.com/v2/text/translate", Guide: "https://niutrans.com/documents/contents/transapi_text_v2", TranslationOnly: true, IDLabel: "App ID"},
	{Key: "niutrans", Name: "小牛翻译 · 旧版", BaseURL: "https://api.niutrans.com/NiuTransServer/translation", Guide: "https://niutrans.com/documents/contents/transapi_text_v2", TranslationOnly: true},
	{Key: "tencent", Name: "腾讯云机器翻译", BaseURL: "https://tmt.tencentcloudapi.com/", Guide: "https://cloud.tencent.com/document/product/551/15614", TranslationOnly: true, IDLabel: "SecretId", KeyLabel: "SecretKey", Region: "ap-guangzhou", Hint: "使用腾讯云 TMT 文本翻译。建议为翻译创建最小权限的子账号。"},
	{Key: "aliyun", Name: "阿里云机器翻译", BaseURL: "https://mt.cn-hangzhou.aliyuncs.com/", Guide: "https://help.aliyun.com/zh/machine-translation/", TranslationOnly: true, IDLabel: "AccessKey ID", KeyLabel: "AccessKey Secret", Hint: "使用通用版 TranslateGeneral。建议为翻译创建最小权限的 RAM 用户。"},
	{Key: "volcengine", Name: "火山引擎机器翻译", BaseURL: "https://translate.volcengineapi.com/", Guide: "https://docs.volcengine.com/docs/machine-translation/text-translation-api?lang=zh", TranslationOnly: true, IDLabel: "Access Key ID", KeyLabel: "Secret Access Key", Hint: "使用火山引擎机器翻译的访问密钥，建议仅授权翻译。"},
	{Key: "libretranslate", Name: "LibreTranslate · 自建", Guide: "https://docs.libretranslate.com/api/operations/translate/", TranslationOnly: true, Hint: "填写完整的 /translate 地址。无需认证的实例可留空密钥。"},
	{Key: "immersive", Name: "自定义 · 沉浸式翻译格式", Guide: "https://immersivetranslate.com/zh-Hans/docs/services/custom/", TranslationOnly: true, Hint: "使用支持 text_list 的完整服务地址。服务需要 Bearer 认证时再填密钥。"},
	{Key: "openl", Name: "OpenL · 兼容接口", TranslationOnly: true, Hint: "仅限已确认的可信服务，请填完整的 /services/服务代码/translate 地址。原站可用性未核实。"},
	{Key: "deepseek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash", Guide: "https://platform.deepseek.com/api_keys"},
	{Key: "doubao", Name: "豆包 · 火山方舟", BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Model: "doubao-seed-2-2-turbo-261215", Guide: "https://console.volcengine.com/ark/region:cn-beijing/apiKey", Hint: "模型可填方舟中已开通的模型 ID 或 ep- 开头的推理接入点。"},
	{Key: "dashscope", Name: "通义千问 · 阿里云百炼", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen-plus", Guide: "https://help.aliyun.com/zh/model-studio/get-api-key"},
	{Key: "kimi", Name: "Kimi · 月之暗面", BaseURL: "https://api.moonshot.cn/v1", Model: "kimi-k3.1-pro", Guide: "https://platform.moonshot.cn/console/api-keys"},
	{Key: "glm", Name: "智谱 GLM", BaseURL: "https://open.bigmodel.cn/api/paas/v4", Model: "glm-5.4", Guide: "https://open.bigmodel.cn/usercenter/apikeys"},
	{Key: "qianfan", Name: "文心 · 百度千帆", BaseURL: "https://qianfan.baidubce.com/v2", Model: "ernie-4.5-turbo-128k", Guide: "https://cloud.baidu.com/doc/qianfan-api/s/vmwbl43ut", Hint: "使用千帆 v2 的 API Key。旧版的 AK / SK 不适用。"},
	{Key: "hunyuan", Name: "腾讯混元 · TokenHub", BaseURL: "https://tokenhub.tencentmaas.com/v1", Model: "hy4-flash", Guide: "https://cloud.tencent.com/document/product/1823/130078"},
	{Key: "siliconflow", Name: "硅基流动 SiliconFlow", BaseURL: "https://api.siliconflow.cn/v1", Model: "Qwen/Qwen3-8B", Guide: "https://cloud.siliconflow.cn/account/ak"},
	{Key: "yi", Name: "零一万物 Yi", BaseURL: "https://api.lingyiwanwu.com/v1", Model: "yi-lightning", Guide: "https://platform.lingyiwanwu.com/"},
	{Key: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini", Guide: "https://platform.openai.com/api-keys"},
	{Key: "claude", Name: "Claude · Anthropic", BaseURL: "https://api.anthropic.com/v1/messages", Model: "claude-haiku-5-5", Guide: "https://platform.claude.com/docs/en/api/messages/create", Hint: "直接使用 Anthropic Messages 接口。"},
	{Key: "gemini", Name: "Google Gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-3.8-flash", Guide: "https://aistudio.google.com/apikey", Hint: "使用 Google 官方 OpenAI 兼容接口。"},
	{Key: "azure-openai", Name: "Azure OpenAI", Guide: "https://learn.microsoft.com/azure/ai-foundry/openai/api-version-lifecycle", Hint: "填入资源的 https://…openai.azure.com/openai/v1 地址，模型填部署名称。"},
	{Key: "openrouter", Name: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", Model: "openai/gpt-4o-mini", Guide: "https://openrouter.ai/keys"},
	{Key: "groq", Name: "Groq", BaseURL: "https://api.groq.com/openai/v1", Model: "llama-3.3-70b-versatile", Guide: "https://console.groq.com/keys"},
	{Key: "grok", Name: "Grok · xAI", BaseURL: "https://api.x.ai/v1", Model: "grok-4.6", Guide: "https://console.x.ai/"},
	{Key: "ollama", Name: "Ollama · 本机", BaseURL: "http://127.0.0.1:11434/v1", Model: "qwen2.5:14b", Guide: "https://docs.ollama.com/openai", Hint: "使用本机已运行的 Ollama 服务，可拉取模型。无需 CLI 登录。"},
	{Key: "custom", Name: "自定义 · OpenAI 兼容", Hint: "填写可信服务的 API 地址和模型名，支持 /v1 或完整的 /chat/completions 地址。"},
}

func DefaultPresets() []ProviderPreset {
	return append([]ProviderPreset(nil), providerDefaults...)
}

func Provider(key string) (ProviderPreset, bool) {
	for _, p := range providerDefaults {
		if p.Key == key {
			return p, true
		}
	}
	return ProviderPreset{}, false
}
