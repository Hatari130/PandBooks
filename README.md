<div align="center">

<img src="assets/logo.png" alt="PandBooks Logo" width="96" height="96" />

# PandBooks

**轻量级单文件 Windows 桌面书籍翻译工作台（Go + WebView2）**

*拖入外文 PDF 或 EPUB，离线秒解目录与段落，直连本机 AI CLI 或任意大模型 API 实时流式翻译，自动沉淀全书术语表，一键导出出版级中文 / 双语对照电子书。*

<p>
  <a href="https://github.com/Hatari130/PandBooks/releases/latest"><strong>⬇️ 下载最新绿色单文件版 PandBooks.exe</strong></a>
</p>

</div>

<p align="center">
  <img src="docs/screenshot.png" alt="PandBooks 工作台界面" width="92%" />
</p>

---

## 核心特性

- **单文件绿色版，双击即用**：纯 Go（`CGO_ENABLED=0`）+ Win32 原生窗口与系统托盘 + 系统内置 WebView2，单文件 `PandBooks.exe` 约 **10.9 MB**，无需安装 Python / Node.js / .NET。
- **本机 AI CLI 免 Key 直连 + HTTP API 双驱动**：
  - 自动检测本机已安装的 **Claude Code**、**Codex CLI**、**Gemini CLI**、**OpenCode**、**Qwen Code** 及任意自定义 CLI，直接复用已有订阅额度；
  - 同样支持 DeepSeek、OpenAI、Google Gemini、硅基流动、通义千问、本地 Ollama 等所有 OpenAI 兼容接口。
- **实时流式译制与段落级 100% 对齐**：
  - Claude CLI（`stream-json`）与 HTTP API（SSE）均支持逐字流式渲染到双语纸面；
  - `<seg id="N">` 锚点协议保证逐段严格对齐，缺失自动单段补译，每批落盘支持任意时刻暂停与断点续译。
- **自动沉淀全书术语表**：
  - 随翻译推进自动提取并去重合并人名、片名、书名与核心术语，后续批次实时注入沿用同一译名；
  - 支持一键「✨ AI 提取本书术语」及导入/导出 `glossary.txt`。
- **智能目录识别与扫描件 OCR**：
  - **EPUB**：基于 `<nav epub:type="toc">` / `toc.ncx` 真实目录归并章节，自动过滤封面、扉页、口絵、奥付等非正文页；
  - **PDF**：内嵌离线 PDF.js 几何引擎，支持自动双页对开切分与多级目录识别；纯图片扫描 PDF 可一键提交 **PaddleOCR-VL-1.8** 云端版面识别。
- **便携模式与独立存储管理**：
  - 浏览器缓存自动隔离至 `%LocalAppData%\PandBooks` 并在启动时自动瘦身；
  - 支持在设置中一键迁移书库至程序同级 `PandBooks-Data/`（**便携模式**，整包拷走不占 C 盘）或任意盘符目录，并支持自定义导出目录。
- **精排阅读、行内校订与多格式导出**：
  - 支持双语对照 / 沉浸中文 / 仅看原文三种视图、暖白纸面 / 暗墨纸面切换、全高自适应行内编辑（`Ctrl+Enter` 保存）与单段重译；
  - 一键导出 **EPUB 3.0（纯中文 / 双语对照，含封面与原书插图）** 与 **分章 Markdown (.zip)**。

---

## 快速上手

1. 前往 [Releases](https://github.com/Hatari130/PandBooks/releases/latest) 下载 `PandBooks.exe`，双击直接运行（Windows 10 / 11 自带 WebView2 运行时）。
2. 点左下角模型按钮确认本机已检测到的 CLI（如 Claude / Codex）或填入 API Key，可点击「⚡ 测试连通」验证。
3. 将 `.pdf` 或 `.epub` 拖入窗口，点右上角 **「开始全书翻译」** 即可实时流式译制；译完点 **「导出」** 生成中文或双语对照 EPUB。

> **便携模式提示**：在左下角 **设置 → 目录与 OCR → 迁至便携目录**，或在 `PandBooks.exe` 同级新建 `PandBooks-Data` 文件夹，所有书库、设置与导出将自动保存在该目录内。

---

## 从源码构建

需要 **Go 1.24+**（Windows，无需 GCC / CGO）：

```powershell
$env:CGO_ENABLED = "0"
go test ./...
go build -trimpath -ldflags="-H windowsgui -s -w" -o dist\PandBooks.exe .\cmd\bookpress
```

如需重新生成内嵌 `.exe` 图标资源（`cmd/bookpress/rsrc_windows_amd64.syso`）：

```powershell
go run github.com/akavel/rsrc@latest -ico assets\panda_idle.ico -arch amd64 -o cmd\bookpress\rsrc_windows_amd64.syso
```

---

## License

[MIT](LICENSE)
