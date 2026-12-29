# 在幕间里翻译书籍

只想读书、识别扫描页或导出重排原文，可以跳过翻译设置。想划选即译、保存译稿，或看双语对照，配置一次翻译 API 即可，无需安装 CLI、桌面 AI 或伴读插件。

## 第一次试译

1. 从书架左下角打开「翻译设置」，也可在书内打开「设置 → 翻译与 AI」。选择「翻译 API」。
2. 有阿里云百炼密钥可选「通义翻译 Qwen-MT」。想用自己的翻译风格提示和自动提取术语，可选「DeepSeek」等通用模型。使用其他平台时，从下拉列表选择对应服务。「查看官方说明」可打开密钥申请页或接口说明。
3. 填写该服务的 API 密钥和界面要求的其他字段。通用模型可手填模型名，支持查询的服务也可以点「拉取列表」。把「译为」设为目标语言，专用翻译可指定原文语言或自动识别。
4. 点「测试翻译」，核对示例短句的实际译文和耗时。满意后点「保存设置」。测试会请求所选服务，可能计费，不会读取书中内容。
5. 打开书，先试一段，检查人名、专业术语和费用，再决定要不要翻译整本书。

![翻译 API 服务与密钥设置](translate-api.png)

[查看试译示例](translate-sample.png) · [查看划选翻译](translate-selection.png) · [查看双语排版](translate-reader.png)

## 读到哪里，翻到哪里

| 目的 | 操作 | 保存方式 |
| --- | --- | --- |
| 临时读懂一句话 | 划选 1 到 5000 字，点「翻译」。可复制结果，按 `Esc` 收起 | 只翻选中文字，不会覆盖段落译稿 |
| 精读和校对 | 打开「翻译」工作台，在段落旁点「译此段」 | 译文随书保存。手动校订后按 `Ctrl+Enter` 保存 |
| 阅读长篇 | 点「译本章」或「开始全书翻译」。中断后点「继续翻译」 | 续译跳过已完成的段落，保留手动校订。已有译稿时先看清重译提示 |
| 带到另一台设备 | 在「翻译」模式点「导出」，选择译文或双语版本 | 可导出 EPUB 或按章组织的 Markdown ZIP，原书不变 |

扫描 PDF 请先做文字识别。遇到明显错字，先对照原页校正，避免把识别错误带入译文。参考[阅读与扫描重排](reader.md)。

**术语与风格**　通用模型可使用翻译提示和书内术语，支持「AI 提取本书术语」。Qwen-MT 会参考当前段落命中的术语。其他专用翻译接口只翻正文。术语表支持手动编辑和导入 `glossary.txt`，例如每行写一条 `long take → 长镜头`。

## 翻译超时与补译

旧版用本机 CLI 翻译时，每次请求有固定的 4 分钟期限。多个相邻段落可能共用一次请求。那一批超时，正文会连续出现 `context deadline exceeded`，其他批次仍可继续。底部计时显示整个任务的时长。

新版限制单次 CLI 请求连续 4 分钟无正文，或累计达到 15 分钟。正常输出的正文会重新开始计算空闲时间，心跳和错误日志不会。主动暂停或调用方更短的时限仍然有效。超时不自动重复调用 CLI。

1. 等任务完成，或先点「暂停」等它停止。升级时从托盘退出原程序，再打开新版。
2. 进入「翻译」。如果只想修复错误，点「只补失败段」。它会在全书中筛选标有失败且没有译文的段落，逐段串行提交，跳过未开始、已译、已校订的内容和标题。
3. 还要翻译未开始的内容时，点「继续翻译」。这会处理剩余内容，失败段会单独提交。重试可能消耗额度。频繁超时时，先把 CLI 并发降到 1，再尝试减小单批字数。

![只补失败段和已保留的译文](translation-recovery.png)

## 服务清单和凭据

按[沉浸式翻译公开的服务清单](https://immersivetranslate.com/zh-Hans/docs/services/)和[自定义接口说明](https://immersivetranslate.com/zh-Hans/docs/services/custom/)对照实现。下拉菜单共 35 个配置选项，含不同套餐、协议版本和自建接口。幕间直接调用所选服务，不能使用沉浸式翻译会员额度、网页版登录或浏览器登录状态抵扣 API 用量。各服务的开通地区、模型权限、额度、价格及留存规则以提供方为准。

### 专用翻译和自建接口，共 17 项

| 菜单项 | 需要填写的内容 |
| --- | --- |
| [通义翻译 Qwen-MT](https://help.aliyun.com/zh/model-studio/machine-translation) | 百炼 API Key 和 Qwen-MT 模型。密钥须对应所选地域 |
| [DeepL API Free、DeepL API Pro](https://developers.deepl.com/docs/getting-started/auth) | 分别使用 Free 或 Pro 的 API 密钥。以 `:fx` 结尾选 Free |
| [微软 Azure 翻译](https://learn.microsoft.com/azure/ai-services/translator/text-translation/reference/authentication) | 订阅密钥。区域或多服务资源还要填所属区域 |
| [Google Cloud Translation](https://docs.cloud.google.com/translate/docs/reference/rest/v2/translate) | 已开通 Basic v2 的 Google Cloud API Key |
| [百度翻译](https://fanyi-api.baidu.com/product/11) | 翻译开放平台的 APP ID 和密钥 |
| [有道智云](https://ai.youdao.com/DOCSIRMA/html/trans/api/wbfy/index.html)、[有道子曰大模型翻译](https://ai.youdao.com/DOCSIRMA/html/trans/api/dmxfy/index.html) | 对应服务的应用 ID 和应用密钥 |
| [彩云小译](https://docs.caiyunapp.com/lingocloud-api/index.html) | 翻译 API Token，注意支持的语言方向 |
| [小牛翻译 v2](https://niutrans.com/documents/contents/transapi_text_v2)、小牛翻译旧版 | v2 需要 App ID 和 API Key，已有旧版接口的用户可选旧版 |
| [腾讯云机器翻译](https://cloud.tencent.com/document/product/551/15614) | SecretId、SecretKey 和区域，使用 TMT |
| [阿里云机器翻译](https://help.aliyun.com/zh/machine-translation/developer-reference/api-alimt-2018-10-12-translategeneral) | AccessKey ID 和 AccessKey Secret，使用通用版 TranslateGeneral |
| [火山引擎机器翻译](https://docs.volcengine.com/docs/machine-translation/text-translation-api?lang=zh) | Access Key ID 和 Secret Access Key |
| [LibreTranslate](https://docs.libretranslate.com/api/operations/translate/) | 完整的 `/translate` 地址，按实例要求提供密钥 |
| [自定义 · 沉浸式翻译格式](https://immersivetranslate.com/zh-Hans/docs/services/custom/) | 自己部署或信任的完整服务地址，按需填 Bearer 密钥 |
| OpenL · 兼容接口 | 仅兼容[旧客户端的单服务协议](https://github.com/AgaveTech/bob-plugin-openl-translate/blob/master/src/main.js)。原站可用性未确认，未预填域名。只有具备可信的 `/services/服务代码/translate` 地址时才可使用，密钥随 JSON 正文发送 |

### 通用模型，共 18 项

| 服务 | 配置提示 |
| --- | --- |
| [DeepSeek](https://api-docs.deepseek.com/zh-cn/quick_start/your_first_api_call/)、[豆包 · 火山方舟](https://console.volcengine.com/ark/region:cn-beijing/apiKey)、[通义千问 · 阿里云百炼](https://help.aliyun.com/zh/model-studio/get-api-key) | 使用相应平台的 API Key 和已开通的模型名。方舟也可填 `ep-` 开头的推理接入点 |
| [Kimi](https://platform.moonshot.cn/console/api-keys)、[智谱 GLM](https://open.bigmodel.cn/usercenter/apikeys)、[文心 · 百度千帆](https://cloud.baidu.com/doc/qianfan-api/s/vmwbl43ut)、[腾讯混元 · TokenHub](https://cloud.tencent.com/document/product/1823/130078)、[硅基流动](https://cloud.siliconflow.cn/account/ak)、[零一万物 Yi](https://platform.lingyiwanwu.com/) | 使用对应平台的模型 API 密钥。千帆用 v2 API Key。混元使用 TokenHub |
| [OpenAI](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create/)、[Claude](https://platform.claude.com/docs/en/api/messages/create)、[Gemini](https://ai.google.dev/gemini-api/docs/openai?hl=zh-cn)、[Azure OpenAI](https://learn.microsoft.com/en-us/azure/foundry/openai/latest) | Claude 使用 Messages 接口，Gemini 使用官方 OpenAI 兼容接口。Azure 需填写资源的 `/openai/v1` 地址，模型填部署名称 |
| [OpenRouter](https://openrouter.ai/keys)、[Groq](https://console.groq.com/keys)、[Grok · xAI](https://docs.x.ai/developers/rest-api-reference/inference/chat) | 填写对应密钥与模型 ID，注意 Groq 和 Grok 分属不同服务 |
| [Ollama · 本机](https://docs.ollama.com/openai)、自定义 · OpenAI 兼容 | 前者需本机已有运行中的服务与模型。后者可填兼容服务的 `/v1` 基址或完整 `/chat/completions` 地址，配合模型 ID 使用 |

### 给自建服务的示例

「自定义 · 沉浸式翻译格式」向所填地址发送 HTTP POST。下面是一组中英句子的请求和响应示例。响应条数与顺序须和原文一致，每条译文都应有内容。

```json
{"source_lang":"en","target_lang":"zh-CN","text_list":["The ferry arrives at dawn.","We wait on the pier."]}
```

```json
{"translations":[{"text":"渡轮黎明时抵达。"},{"text":"我们在码头上等候。"}]}
```

## 密钥、费用和故障处理

- **保存和换机**　每项服务可分别保存密钥。Windows 版使用当前用户的 DPAPI 加密翻译密钥。旧版明文翻译密钥在下次保存设置时迁移。改服务地址或应用 ID 后需重新输入对应密钥，换电脑或 Windows 账号后也可能需要重填。要移除某一项，选中服务，点「清除密钥」再保存。要撤销授权，请到服务商控制台操作。
- **发送范围**　选中文字不会自动发送。点划选翻译仅提交选段及必要翻译指令。翻译章节、全书或提取术语时，会将相应书稿分批发往所选服务。云端翻译需要联网，费用由提供方收取。停止任务无法撤回已提交的批次。
- **地址与权限**　只使用可信地址。远程服务需使用 HTTPS，本机回环地址可用 HTTP。程序拒绝自动跟随接口重定向。云平台访问密钥建议使用只开通所需翻译权限的子账号。
- **请求失败**　出现 401 或 403 时核对密钥、模型权限、区域和应用 ID。出现 404 时确认地址和模型名。出现 429 时检查额度与调用频率，稍后续译。签名错误还应检查电脑系统时间。
- **短句成功，长文失败**　先检查语言方向、单次字数上限、上下文和剩余额度。通用模型还要能按要求返回分段编号。切换服务前先在一段文字上核对效果，防止译名不一致。专用翻译服务不提供伴读对话，问答另见[伴读说明](assistant.md)。

## 验证范围

本版对 35 个配置选项做了本地模拟协议测试，并用合成书验证了试译、密钥留存、划选、分段、续译、校订和导出。示例图使用本机测试服务。没有用真实付费密钥逐家发起请求，模拟通过不能保证每个账号、地域、模型或历史接口仍然可用。
