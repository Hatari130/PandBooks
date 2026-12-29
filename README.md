<div align="center">

<img src="web/icons/mujian.svg" alt="幕间图标" width="96" height="96" />

# 幕间

**Windows 本地阅读器，支持中文扫描书重排与外文翻译**
<p><a href="https://github.com/Hatari130/PandBooks/releases/latest"><strong>下载最新版幕间 · Windows x64</strong></a>　·　<a href="#快速上手">快速上手</a></p>

*打开 PDF 或 EPUB，按自己喜欢的字体、行距和版心阅读。中文扫描件可在本机识别，逐段对照原页校正并导出可重排电子书。阅读不需要模型、账号或 API Key。*

<p>
  <a href="docs/reader.md"><strong>阅读与扫描重排指南</strong></a> · <a href="docs/translation.md"><strong>翻译 API 设置</strong></a> · <a href="docs/assistant.md">书房与 AI 伴读</a> · <a href="docs/plugins.md">安装与卸载插件</a> · <a href="docs/engineering.md">工程验证与书稿恢复</a>
</p>

</div>

<p align="center">
  <img src="docs/home.png" alt="幕间书房首页与继续阅读" width="92%" />
</p>

---

## 核心特性

- **单文件阅读器** 用 Go、Win32 和 WebView2 构建。运行 `幕间.exe` 无需安装 Python 或 Node.js。
- **阅读与翻译** 在书内点「阅读」或「翻译」。两种模式分别记住原文、译文或对照视图，共用这本书的字体、字号、行距和版心。阅读时支持查找、书签、续读与专注模式。[双语阅读](docs/reading-parallel.png) · [翻译排版](docs/translate-style.png)
- **本机中文 OCR** 按需使用 Windows 已安装的中文识别组件。支持横排单页、左右对开、文字层与图片混排，按原页高亮校正，导出原文 EPUB 或分章 Markdown。
- **外观** 默认显示彩色书封，书架、阅读和翻译跟随左下角的明暗开关。左下角「墨水屏」或阅读页「排版」可切换灰阶显示、纸面颗粒和较少动效。原文件和导出图片保持原色。[深色首页](docs/home-dark.png) · [墨水屏模式](docs/home-ink.png) · [视觉资源说明](docs/appearance.md)
- **我的书架** 从上次停下的章节继续阅读，按在读、未读、已读完或有书签筛选。可切换封面和列表视图，用 `Ctrl+F` 搜索书名或作者。`Alt+Home` 返回首页。
- **[Z-Library 插件](docs/reader.md#z-library-搜索)** 默认只显示本地书架。在「设置 → 插件」安装并启用后，输入书名、作者或 ISBN，点「搜索书目」或按 `Ctrl+Enter`，直接在书架查看封面、版本、格式和简介。网站需要登录或验证时会弹出独立窗口，完成后自动继续。普通输入和回车只查本地。网站确认登录后，顶部显示「Z-Library ✓」。有可用下载入口的 PDF 和 EPUB 可点「导入书架」，完成后点「开始阅读」。下架版本可一键隐藏，已入库的书仍可打开。
- **[翻译 API](docs/translation.md)** 可选 Qwen-MT、DeepSeek、豆包、DeepL 等 35 项配置，含专用翻译、通用模型与自建接口。填入自己的密钥即可试译，划选翻译和整书翻译无需安装 CLI 或伴读插件。[查看设置](docs/translate-api.png) · [双语预览](docs/translate-reader.png)
- **本机检测** 启动只检查常用 CLI 的程序入口。没有 CLI 也可以配置翻译 API，或直接阅读。测试翻译和测试对话由你发起。[连接方式与留存范围](docs/assistant.md)
- **[插件](docs/plugins.md)** 在「设置 → 插件」从 GitHub 安装 AI 伴读、生词本、Z-Library、电影术语或选段提问。停用保留包，卸载删除包，书籍和个人记录保留，重启不会自动装回。
- **分批翻译与逐段校验**
  - 专用接口检查返回的条数和内容。Claude CLI 和支持 SSE 的通用模型可以流式显示译文。
  - 通用模型按 `<seg id="N">` 匹配译文，缺少编号时单段补译。续译跳过已完成的段落，保留人工校订。断流和保存失败不会计入完成段落。
- **全书术语表**
  - 通用模型可提取并沿用术语。Qwen-MT 参考本段命中的译名，其他专用翻译接口仅翻译正文。
  - 支持一键「AI 提取本书术语」及导入/导出 `glossary.txt`。
- **智能目录识别与扫描件 OCR**
  - **EPUB** 跟随书中目录合并章节，自动过滤封面、扉页和版权页等非正文内容。
  - **PDF** 使用内嵌 PDF.js 读取文字层和目录。云端 PaddleOCR 为可选操作，只有明确选择并确认才会提交 PDF。
- **[存储与缓存](docs/reader.md#书库和缓存)** 设置可查看书籍、插件、个人记录、库内导出和本机缓存的路径与用量。启动时可清缓存合计超过 64 MiB 会自动清理，也可手动安排下次启动清理。浏览器登录、阅读进度、书库和 OCR 结果会保留。
- **校订与导出** 在「翻译」模式里编辑或重译段落，按 `Ctrl+Enter` 保存校订。翻译中断后可以续译，也能[只补失败段](docs/translation.md#翻译超时与补译)。支持导出原文、译文或双语对照 EPUB，以及分章 Markdown 压缩包。

---

## 快速上手

**从 PandBooks 升级**时请先从托盘退出旧版。幕间沿用原书库、设置和插件目录，默认位置仍为 `%APPDATA%\PandBooks`。使用便携模式时，把 `幕间.exe` 放在原来的 `PandBooks-Data` 旁边即可。

1. 从 [Releases](https://github.com/Hatari130/PandBooks/releases/latest) 下载 Windows x64 的 `.exe` 文件，双击运行。Windows 需有 WebView2 运行时，本机扫描识别还需中文 OCR 组件。
2. 从首页点「添加书籍」，也可以按 `Ctrl+O` 或拖入文件。EPUB 直接打开。选好 PDF 后才会显示[导入方式](docs/pdf-import.png)，默认「本机自动」。遇到中文乱码可选「中文扫描重排」。
3. 点「继续阅读」回到上次读到的位置。可以对照原页，点章名或段落旁的铅笔校正，点「导出」得到重排原文。想看已有译文，点「中文」或「对照」。
4. 想要翻译，点书架左下角「翻译设置」→「翻译 API」，选服务并填入自己的密钥，点「测试翻译」后保存。划选文字可[就地看译文](docs/translate-selection.png)。打开「翻译」工作台可翻译单段、章节或全书。用量由服务方计算，先试一段再批量翻译。
5. 在「设置 → 插件」按需安装功能。看到旧版 AI 伴读或 Z-Library 标有「可更新」时点「更新」。原有书籍、书签和个人记录保留。

> 已有书库请用「设置 → 目录与 OCR → 迁至便携目录」。新书库可以在启动前创建与 EXE 同级的 `PandBooks-Data`。插件、记录和默认导出随书库迁移，指定的外部导出路径、浏览器资料和网站登录留在本机。

---

## 保存与恢复

重新识别成功后，上一版章节和书稿信息会保存在书库的 `books/<书籍 ID>/previous-parse/`。每本书只保留最近一次重识备份。原文未能匹配的译稿可以从其中的 `chapters/ch-*.json` 找回。详见 [工程与恢复说明](docs/engineering.md)。

## 从源码构建

Windows 下使用 **Go 1.27.4 或更新版本**。默认构建关闭 CGO。完整验证脚本还需要 Node.js，已用 Node.js 24 验证。

```powershell
.\scripts\verify.ps1
```

脚本依次核对插件目录与包摘要，运行 JavaScript 检查与测试、Go 测试和 `go vet`。通过后生成 `dist\幕间.exe` 和对应的 `.sha256` 文件。只做测试可以加 `-TestOnly`。中文 OCR、浏览器、竞态检测、真实书籍样本和基准测试的用法见 [验证步骤](docs/engineering.md#验证步骤)。

仅使用 Go 时可以手动构建。

```powershell
$env:CGO_ENABLED = "0"
go test ./...
go build -trimpath -buildvcs=false -ldflags="-H windowsgui -s -w" -o dist\幕间.exe .\cmd\bookpress
```

只有修改 [图标源文件](web/icons/mujian.svg) 后才需更新两套 ICO 与 EXE 内嵌资源。生成脚本依赖 Edge 和 Node.js 的 `playwright-core`，也可以把 Playwright 的模块绝对路径作为参数传给脚本。执行以下命令后重新构建。

```powershell
node scripts/build-icons.cjs
go run github.com/akavel/rsrc@v0.10.2 -ico assets\mujian.ico -arch amd64 -o cmd\bookpress\rsrc_windows_amd64.syso
```

---

## License

[MIT](LICENSE)
