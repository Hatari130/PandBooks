# 幕间工程与恢复说明

## 运行路径

Windows 客户端在本机启动 Go 服务，WebView2 加载随程序嵌入的页面。PDF 文字层和目录由 `web/pdf-parser.js` 在本机处理。页面把分章 Markdown 或带页码和位置的段落发到本地的 `/api/books/finalize-parse`。EPUB 直接由 Go 解包。使用云端 OCR、翻译 API 或助手时，内容会按用户选择的引擎发送处理。操作方法见[原文阅读与扫描重排](reader.md)。

| 模块 | 职责 |
| --- | --- |
| `internal/storage` | 书库、读写同步、章节提交、中断恢复、跨盘迁移与缓存白名单 |
| `internal/plugins`、`internal/server/plugins.go`、`web/plugins.js` | 受信任目录、安装校验、启停、运行时与卸载。见[插件说明](plugins.md) |
| `web/storage.js` | 空间明细、下次启动清理和取消计划 |
| `web/translation-settings.js`、`web/quick-translation.js` | 翻译服务配置、试译和划选预览 |
| `internal/server` | 上传、解析、重识保留旧译、OCR 生命周期和本地 API |
| `internal/storage/providers.go`、`api_profiles.go`、`key_windows.go` | 服务目录、按服务保存配置、Windows DPAPI 翻译密钥保护 |
| `internal/translator` | 通用模型流式响应、专用翻译协议与签名、批次计划、术语和进度 |
| `internal/exporter` | 同一份书稿快照生成 EPUB、Markdown ZIP |
| `internal/localocr` | Windows.Media.Ocr 本机识别、系统语言枚举、灰度缓冲、取消与资源释放 |
| `web/scan-ocr.js` | 检查文字层、逐页渲染、复用识别缓存、记录未识别页 |
| `web/scan-layout.js` | 拼行、页眉页脚、目录和印刷页码、标题、段落与脚注、跨页来源范围 |
| `web/reader.js`、`reader-state.js`、`proof.js` | 续读、分模式视图、书签、按视图查找、共享排版、PDF 对照和原文校正 |
| `web/home.js` | 最近阅读、阅读状态筛选、书架搜索、排序和视图切换 |
| `plugin-packages/v1/z-library-1.1.0.mjs`、`internal/server/catalog_*.go`、`internal/ui/catalog*_windows.go`、`internal/ui/catalog_*.js` | 书架检索、登录提示、原生验证、结果渲染与单本导入 |
| `web/book-import.js` | 选书与拖放、单本 PDF 选项和确认、EPUB 直接打开 |
| `web/reader-sync.js` | 检查接口响应顺序、章节版本及需要更新的译文行 |

## Z-Library 书目

插件包含登录和书目界面、样式、搜索与导入交互。安装或启用后，宿主加载校验过的模块，在书架挂载搜索与快捷键。停用或卸载时释放网页消息和键盘监听器、移除书目控件并恢复本地搜索。只有已启用的插件才会收到站点、登录提示和桌面能力信息。未安装、停用或文件损坏时，本机服务会拒绝访问 `/api/zlibrary/` 下的搜索、预览和导入接口。

主程序保留 Windows 窗口、单本下载验证和本地文件解析能力。书目请求和卸载操作互斥。停用或移除前通过 `WithCatalogClose` 让窗口线程释放控制器，未完成的导入或登录数据清理会阻止该操作。插件安装目录与书库、网站资料分别管理。保存的 `zLibraryId` 继续用于同版本识别。

`POST /api/zlibrary/search` 接收站点、操作及关键词或书目路径。服务端校验本机来源与动作头，按站点列表生成 HTTPS 链接。域名取自 [Z-Library 发布的站点说明](https://mastodon.social/@Z_Lib_official/115982676684123606)，请定期复核 `storage.ZLibrarySites()`。输入、普通回车和切换站点都不会自动联网查询。

桌面版通过 `WithCatalogWindow` 注册账号窗口和书目读取函数。`login` 只在用户主动打开账户时使用。`browse` 和 `detail` 在独立的 WebView2 中加载由服务端构建的 URL，返回 `catalog.Page`。读取请求通过 Win32 消息进入主线程。正常查询不显示窗口，验证完成后优先使用当前结果，若网页跳回首页则自动续查一次。改词、换站、关闭验证窗口或离开书架会取消旧请求。异步回调核对请求对象、导航编号、站点及关键词、页码或书目路径，避免旧页覆盖新结果。

网页在读取完成后卸载，空闲约 90 秒后释放控制器。网站资料保存在 `%LOCALAPPDATA%\PandBooks\ZLibrary`。程序在使用和清除前核对实际配置目录。清除需要用户在窗口菜单中二次确认，卸载网页后通过 `ICoreWebView2Profile2.ClearBrowsingDataAll` 清除该专用配置。

原生窗口禁用网站端消息桥、主机对象、外部协议和密码自动保存。普通浏览和书目查询一律拦截下载。登录、搜索和书目浏览只允许列表里的 HTTPS 主站顶层导航。`catalog_page.js` 通过 [WebView2 ExecuteScript](https://learn.microsoft.com/en-us/microsoft-edge/webview2/how-to/javascript) 在当前页面读取限定字段。验证识别只检查页面提示和相关控件的存在与可见性，不读取表单值、密码或 Cookie。只处理浏览器允许访问的已解码封面。服务端再校验链接、长度和 JPEG 缩略图，前端按文本节点显示。主阅读器不访问来自页面的远程资源。参考微软的 [WebView2 安全建议](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/security) 和 [清理浏览数据](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/clear-browsing-data)。

书目路径由 `internal/catalog/path.go` 校验。旧式路径使用数字编号和校验字段，新式路径使用十位字母数字标识和以 `.html` 结尾的书名。重定向后核对同一站点和版本，允许书名改变。旧书库沿用数字编号，新标识在书架键中增加 `code-` 前缀，避免与旧编号冲突。书名、下载地址和搜索结果的行号均不参与去重。

如果站点仅给出外层链接、组件内部链接或同一张卡片的编号和标识，解析器会将其规范为本站的书目详情路径。没有静态地址的结果仍能显示操作按钮。用户明确操作后，`resolve` 才会在同一站点重读原查询和页码，把显示的书目字段与页面结果匹配。遇到多个匹配、缺失或站外链接会中止。对仅响应点击的书目卡片，独立窗口最多激活一次匹配标题，拦截详情页导航并只交回校验过的书目路径。不会根据书名猜测下载链接，也不会逐条查询整个结果页。

书目中的 `availability` 只接收 `removed` 和 `unavailable`。搜索卡片的 `deleted` 或 `data-deleted` 明确为 `1` 或 `true` 时标为已下架。详情页还会检查主操作区的禁用下载控件和对应提示，忽略正文与推荐书目。即使卡片保留了文件属性，也不能把它当作有效入口。若导入时才发现限制，原生端在发起文件请求前停止，本机接口返回 `catalog_removed` 或 `catalog_unavailable`，书架立即更新操作。筛选只隐藏尚未入库的已下架项。

登录提示由 `catalog_account.js` 检查网页账户控件得到。只有确认过的站点名会保存在 WebView2 专属目录的 `signed-in.json`。启动时从本机还原提示，网页显示访客状态或用户清除本机登录后撤下。提示不参与鉴权。普通书目和搜索结果不作为登录依据。

`POST /api/zlibrary/import` 要求同源和专用动作头，只接收白名单站点、规范书目路径和 PDF 或 EPUB 格式。服务器按书目编号检查重复，串行处理单本导入。独立 WebView2 使用 `catalog_offer.js` 只读检查详情页。新版的书目编号和文件编号各自独立，必须在详情操作区找到唯一可见且格式匹配的本站按钮。`catalog_import.js` 再次核对入口和当前页面，在同一视图中直接打开网站提供的链接。原生端用 [WebView2 导航编号和重定向标记](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/navigation-events) 跟踪该请求，最多接受六次服务器跳转。站点转至 HTTPS 文件主机时，仅为本次操作保留当前目标，拒绝其他页面脚本发起的独立跳转所返回的附件。临时地址不进入书库和诊断信息。

原生端在 [DownloadStarting](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2downloadstartingeventargs) 事件再次校验来源、所选路径、类型与目标文件。通过 [DownloadOperation](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2downloadoperation) 读取进度、取消和完成状态。详情页遇到短暂连接故障、502 或 504 时先核对是否已请求文件，尚未请求时最多重读一次。登录验证完成后可续接一次。传输开始后不会自动重试。账号、下载地址和网页表单都不会送进主阅读器。

书籍暂存于服务端新建的私有书籍目录。检查 300 MiB 上限、文件签名、PDF 末尾和 EPUB 容器后才会改名为源文件。失败或取消会回收未发布目录。线上与本地共用 `publishBookSource`，随后由同一套 EPUB 解析器或 PDF.js 和本机 OCR 处理。识别中断时已入库的 PDF 可以本地重试。仅在线导入的版本记录 `zLibraryId`，跨站和重启均据此去重。

独立的 `search` 操作用于公开预览或无原生窗口的前端。单次请求链最多等待 12 秒，允许三次同站搜索路径跳转，使用临时内存 Cookie 容器。它不会获得内置窗口的登录数据。

公开书目由本机服务用 `golang.org/x/net/html` 提取文本。前端通过文本节点显示内容，不执行网页脚本。登录验证使用独立的内置窗口。

## 阅读状态和翻译超时

书中保存的 `mode` 兼容旧记录，`readView` 和 `translateView` 各自保存原文、译文或对照。排版共用，忽略旧版单书纸色，背景按全局 `data-theme` 渲染。查找按当前视图选择段落和高亮列。阅读时只展示已保存译文，流式草稿留在翻译界面。

`internal/translator/cli_deadline.go` 为同一次 CLI 请求设置正文空闲时限和总时限，分别为 4 和 15 分钟。普通续译会将错误段单独打包。`failedOnly` 不能与强制重译并用，单次任务串行补译失败的空白段，不修改已保存的并发和批次设置。详见[翻译超时与补译](translation.md#翻译超时与补译)。

## 保存与恢复

打开设置里的存储目录即可找到当前书库。默认位置为 `%APPDATA%\PandBooks`。程序旁的 `PandBooks-Data` 目录存在时优先使用便携目录。换用可执行文件前先退出原程序，便携版应把新版放到原程序同一目录。

- 每本书位于 `books/<书籍 ID>/`。原文件是 `source.pdf` 或 `source.epub`。书名、目录与术语保存在 `book.json`，章节保存在 `chapters/ch-001.json` 等文件中。
- 阅读位置、段落锚点、书签和排版保存在每本书的 `reading.json`。进度写入与书稿版本分离。读取失败时原文件会保留，先备份再排查。原文校正在章节的 `orig` 和 `titleOrig`，首次识别文本在 `extracted` 和 `extractedTitle`。旧译仍保存在 `zh` 和 `titleZh`。
- 扫描页一次只发一张灰度图到本机服务。识别结果以文字和位置缓存在 `ocr-pages/`，不另存整页位图。缓存键含算法版本、书库副本大小和时间、物理页、左右侧和渲染尺寸。扫描页数量 `ocrPages` 按物理页统计，`forceScan` 仅表示用户明确选择了忽略原有文字层。备份书库时请将这些本地文件一并视作书籍内容。
- 重识时优先按章名和原文匹配，重复原文按出现顺序逐次使用。重新分段、原文变化或合并段落后可能需要手动校订。成功重识后，`previous-parse` 保存上一次的 `book.json` 和 `chapters`，被替换的封面或插图也会保留。找回未匹配的译文时，可用原文搜索该目录中的章节文件，复制对应的 `zh` 内容到校订框。请在下一次重识之前完成，或单独复制这份备份。
- 程序会先准备新文件，再替换章节及资源，最后切换 `book.json`。若程序中途退出，下次启动按 `.pandbooks-pending` 内的提交状态恢复。请保留这个目录，解除占用后重启。如果需要人工排查，先退出程序并复制整本书所在的目录。
- 重识备份只有一代。长期留档建议定期复制整个书库。跨盘迁移会检查目标书库是否已有数据，目标冲突或复制失败时不会清理源文件。
- 译文提交会校验解析版本、段落编号、原文和翻译前的状态。全书校译会略过人工校订。主动点某一段的重译可以替换已有译文，期间再次编辑同段则保留新编辑。只有已保存的内容能够跨重启恢复。

## 空间与按需加载

启动页面使用 `/api/bootstrap?light=1`，统计用量在打开「目录与 OCR」或主动刷新时进行。应用先取得桌面单实例锁，再检查两套 WebView2 的可清缓存。只处理 `internal/storage/cache.go` 内列出的目录，跳过链接、书库和导出位置。清理计划写在当前机器的缓存根目录，清理成功才撤销。命令行工作目录按任务创建并回收。外部导出路径不参与递归统计。

`-Edge` 包含两套独立配置。无插件和外部工具时，验证离线阅读、仅提供划选翻译、缓存计划和取消。插件测试使用本地替身传送五个真实包，验证安装、停用、卸载、跨进程重装和旧记录保留。默认验证不联网获取插件。实际 GitHub 下载测试和插件版本校验见[发布与验证](plugins.md#发布与验证)。

## 验证步骤

在项目根目录打开 PowerShell，准备 Windows 版 Go 1.27.4 或更新版本以及 Node.js 24。脚本会在失败时中止，退出后还原本次设置的环境变量。默认生成 `dist/幕间.exe` 和同名 SHA-256 校验文件。可用 `-OutputName 幕间-Local` 指定其他构建名称，避免覆盖上次发布。

`-Edge` 使用一次性测试书库。书架测试覆盖续读、筛选、搜索、缺失封面、拖放、同一文件再次选择、取消导入、令牌设置返回、拒绝云端提交和 EPUB 直接添加。外观测试检查彩色、墨水屏与明暗主题的组合、正文跟随主题、显示对比度和设置保存。伴读测试使用本地模拟 API 和测试进程，覆盖对话中断、切书、缺失工具、直接发送与草稿保护。不会调用已安装的第三方 AI 模型或启动桌面助手。设置 `PANDBOOKS_STUDIO_ARTIFACTS` 目录可选择保存书房和伴读截图。

[翻译 API](translation.md) 的测试用本地 HTTP 服务校验请求、响应、签名、语言转换、拆批、漏段、限流及重定向处理。Windows 单测覆盖翻译密钥加密存储和切换服务。浏览器集成测试从设置与短句试译开始，检查划选翻译、单段和整章翻译、全书续译、仅补失败段、原文与译文查找、两种模式的排版和切换、人工校订及双语和译文导出。测试不使用真实云服务凭据，无法验证服务商的实时可用性或账户权限。

```powershell
.\scripts\verify.ps1
.\scripts\verify.ps1 -TestOnly -Benchmark
```

额外的竞态检测需要适配 Go 的 MinGW-w64 编译器。脚本只在运行 `go test -race` 时启用 CGO。可选浏览器验收需要已安装 Microsoft Edge、Python 3.11 或更新版本及其 Playwright 包。

```powershell
.\scripts\verify.ps1 -TestOnly -Race
.\scripts\verify.ps1 -TestOnly -Edge
.\scripts\verify.ps1 -TestOnly -Scan
.\scripts\verify.ps1 -Desktop
.\scripts\verify.ps1 -TestOnly -PdfPaths @('D:\Samples\PDF', 'D:\Samples\Book.pdf')
.\scripts\verify.ps1 -TestOnly -PdfPaths @('D:\Samples\PDF') -PdfBaseline '.\tests\pdf-layout-baseline.json'
```

`-Desktop` 在临时目录验证原生 WebView2 和书目窗口。三个独立进程依次验证模拟站点登录、关窗重开、重启续用、清除后恢复访客状态，并检查后台读取、延迟渲染、封面、取消、连续搜索、验证后续查、普通访问错误、站外跳转、普通浏览下载拦截、指定附件导入、额度和体积限制、登录指示与回调释放。测试还通过实际本机接口加载 51 条模拟书目，从第二条长标题中选择 EPUB，在网页拦截模拟点击时直接打开可见链接，经两次 HTTP 跳转交付并读回正文。PDF 测试覆盖详情页重连、独立文件站点交付与本地解析状态。测试还会拒绝非原导航的附件和页面脚本替换的链接。桌面测试还会加载已安装的插件、检查原生菜单回传，在模拟登录后停用并检查会话保留。构建后运行成品的 `--self-test`，检查未安装插件时书籍以原文阅读模式启动，且书目面板未加载。该选项不需要 Python。

`-Edge` 还会验证 Z-Library 面板的输入、主动查询、书架内结果和详情、格式筛选、取消、翻页、验证提示、公开预览和站内操作。对外请求使用本地测试替身。模拟下载提供合成的 PDF 和 EPUB，校验取消、入库、下架和禁用状态、组合筛选、原位显示、重启去重及打开正文。Go 单元测试另用固定 HTML 验证页面解析、跳转、会话隔离和失败处理。

单独的 `TestZLibraryPublicCatalog` 只有在指定环境变量 `PANDBOOKS_CATALOG_PROBE` 为列表中的一个主机名，并执行 `go test -tags integration -run '^TestZLibraryPublicCatalog$' -v -count=1 ./internal/server` 时才发出真实请求。探测使用固定的公版书名，不读取个人书库。遇到站点验证时该探测不会通过，也不会尝试代替用户验证。同一环境变量也可用于 `go test -tags integration -run '^TestCatalogPublicWindow$' -v -count=1 ./internal/ui`，在隔离的内置窗口访问一次公开首页。此项只检查 HTTP 响应，结果中会列出状态码，不能证明账号可登录。 使用 `go test -tags integration -run '^TestCatalogPublicShelf$' -v -count=1 ./internal/ui` 可在临时配置中检验同一公版书名的站内读取，出现验证提示就关闭窗口。遇到无法访问的页面会报告 HTTP 状态码。

`-Scan` 在独立书库中验证本机中文识别。除上述浏览器测试环境外还需要 PyMuPDF、系统宋体 `simsun.ttc` 和 Windows 中文 OCR。测试用 `tests/scan_fixture.py` 生成原创中文底稿的图像 PDF、左右对开、带文字层、部分扫描和轻微倾斜版本。底稿只用于生成和核对样书。测试会在首张识别后暂停再继续，先导出未经修改的 OCR 初稿。随后通过界面逐段校正差异，重识后核对正文，解包导出文件并重新导入 EPUB。从书架续读时核对章名、原书页码、书签和滚动位置。混合页样书还会在不重新上传的情况下切换为强制 OCR 和单页，再切回自动模式。设置环境变量 `PANDBOOKS_SCAN_ARTIFACTS` 为专用绝对目录可留下样书、导出和界面截图。默认均使用临时目录。

`-PdfPaths` 接受文件或目录，只取每个目录第一层的 PDF。浏览器测试通过临时书库和独立的无头 Edge 实例执行。测试只读取样本，使用本地模拟翻译接口，不使用真实密钥或提交云端 OCR。每本有文字层的 PDF 都会记录页数、章节数、文本块数和章节起始页，再写入一段测试校订并重新识别。测试会打开原文 EPUB、原文 Markdown、中文 EPUB 和双语 Markdown 共四份导出，检查文件完整性、章节数量和 EPUB 的 XML，并确认测试译文只出现在翻译版本。图像扫描件的封面保留与失败恢复由单元测试覆盖。

[样本分章基线](../tests/pdf-layout-baseline.json) 仅含原九本测试 PDF 的序号、页数、章数、正文块数和章节起始页。只有使用同一组样本和顺序时才传入此基线。使用其他样本请省略 `-PdfBaseline`，或提供相应的基线。

`-PdfBaseline` 可选，按传入顺序检查每本书的页数、章数、文本块和各章首页。目录内按文件名排序，跨目录沿用参数顺序。脚本在构建前检查文件数与基线是否一致。下载目录里若混有其他 PDF，请通过 `-PdfPaths` 按基线顺序列出要检查的书，避免把无关文档带入临时书库。基线文件是一个 UTF-8 JSON 数组，每一项来自核对过的 `PDF {...}` 输出，去掉行首的 `PDF `。例如，只有一本两章样书时可写成下列形式。

```json
[{"index":1,"pages":25,"chapters":2,"blocks":90,"starts":[3,14]}]
```

更换样书或调整解析规则后需重新核对基线。测试只读取这份文件，不会用当前结果覆盖预期值。

`-Benchmark` 测量本地进度请求和术语质检的时间及内存分配。两组对照分别是完整响应与无变化响应、逐段准备术语与复用整书索引。模型生成译文所需的时间不在测量范围内。

## 维护注意事项

- 调用 `UpdateBook`、`UpdateChapter`、`UpdateSettings` 时，回调只修改当前传入的数据。网络请求、模型调用和耗时计算放到回调外，避免在持有存储锁时再次调用存储方法。
- `parseRevision` 标记一次解析生成的整本书结构，章节摘要的 `revision` 随章节保存更新。轮询接口接受上次书稿的 `updatedAt` 作为 `since`。未变化时返回任务状态和 `book: null`，旧客户端不传该参数仍可取得完整书稿。版本缓存按单进程运行设计，直接从外部替换书库文件前应退出应用。
- 同步提交和恢复覆盖正常文件错误及进程中断。没有模拟断电、文件系统损坏或多个程序同时写同一书库。浏览器验收覆盖的是 Edge 页面逻辑，Windows 原生回调另有 Go 测试。
