# 在书库中管理插件

打开「设置 → 插件」。没有安装插件也能导入书籍、阅读、搜索、做书签、识别中文扫描书、配置[翻译 API](translation.md)并翻译选段、章节或整本书。

**从旧版升级**时，在原来的书库中找到 AI 伴读和 Z-Library。已安装 1.0.0 时点「更新」，下载 1.1.0 并校验成功后替换。旧模块在更新前暂停运行。网络中断或校验失败会保留旧文件，原先停用的包更新后仍保持停用。看到「记录已保留」且尚未安装时，点「安装」即可重新使用旧数据。

![旧版书库中的插件目录和记录提示](plugins-library.png)

| 插件 | 装好后怎么用 | 配合使用 |
| --- | --- | --- |
| AI 伴读 | 左栏点「AI 伴读」，或在正文选字后点「问 AI」，按书直接续聊 | 需要本机 CLI 或支持对话的通用模型 API |
| 生词本 | 选中单词收录或手动输入，可标记掌握、导出 Anki 或 Markdown | 无模型时支持手动记录 |
| [Z-Library](reader.md#z-library-搜索) | 在书架输入书名、作者或 ISBN，按 `Ctrl+Enter` 搜索书目。可查看详情并导入有可用入口的 PDF 或 EPUB | 独立插件，访问网站可能需要登录 |
| 电影术语 | 在生词本收录 `long take` 等词时，优先使用离线中文释义 | 先启用生词本 |
| 选段提问 | 选段打开伴读，点快捷问题填入输入框，确认后再发送 | 先启用 AI 伴读 |

插件操作即时生效。关闭设置不会撤销插件操作。启用扩展不会自动安装它需要的主插件。缺少主插件时，扩展保留在书库中，显示「等待主插件」。

![安装后的开关和卸载入口](plugins-installed.png)

## 只保留本地书架

不安装 Z-Library，首页只显示本地书名和作者搜索。安装或更新并启用后，登录按钮才会显示。

已经安装的用户可以关闭开关或点「卸载」。书目窗口会关闭，书架上的搜索词和本地匹配结果保留。已导入的文件、正文、书签和阅读进度不会被移除。再次安装后可以识别同一个版本。正在导入时请先取消或等待完成。卸载不清除本机网站登录资料，需要退出账号时请先在书目窗口内操作。

## 停用、卸载和重装

- **停用**会关闭插件功能并保留安装文件，重新启用无需下载。
- **卸载**会移除当前书库里对应的 `plugins/<插件 ID>.pbpack`。退出再启动仍会保持卸载状态。插件目录中的名称会保留，方便日后重新安装。
- **重新安装**需要连接 GitHub。插件和个人记录分开存放。伴读按书保存到 `plugins-data/ai-assistant`，生词保存在 `plugins-data/vocab-notebook`。换盘时请使用[书库迁移](reader.md#书库和缓存)。卸载插件不会清空这些记录。主动删除书籍、清空对话或删除生词是另行处理的操作。
- **下载失败**时可以继续阅读。先检查能否访问 [GitHub 插件目录](https://github.com/Hatari130/PandBooks/tree/pandbooks-plugins/v1)。若安装文件损坏，卸载对应包再重新安装。遇到「正在使用」，先结束当前问答或查词。

## 发布与验证

当前程序内置核准的目录和 SHA-256 摘要。五个包从 [GitHub 上对应的提交](https://github.com/Hatari130/PandBooks/commit/eb82541fb50ecf7158a40e51ea0d1b6f387d8d68) 读取。每次启动只读取磁盘上的安装状态，安装时只向 GitHub 请求所选包，使用固定版本的公开地址，不附带书目、选段或账号信息。读取失败时可以改从同一提交的 GitHub Contents 接口获取。校验不通过时不会执行或写入。已安装的包可离线加载，需要模型的操作仍取决于连接方式。

新版运行校验过的模块原文。AI 伴读只在阅读器中发起对话。Z-Library 保留内置验证窗口、书架检索、详情和单本导入。

开发时，主程序提供对话、词本存储、书目窗口和文件导入等本地服务。下载的三个模块负责伴读、生词本和书目搜索的界面与交互，另外两个包提供数据。安装包不编入 EXE。目录限定了可运行的模块，不能填写任意脚本地址。旧式本地 `plugin.json` 只提供展示信息。

1. 在 `plugin-packages/v1/` 维护包文件。使用 UTF-8 和 LF。更新版本时同时更新 `scripts/plugin-catalog.mjs` 的文件名规则及测试样本版本。
2. 执行 `node scripts/plugin-catalog.mjs` 生成发布目录和内嵌校验目录。执行 `node scripts/plugin-catalog.mjs --check` 确认内容一致。
3. 将 `index.json` 与本次更新的版本化插件包放入独立发布分支 `pandbooks-plugins` 的 `v1/`。核对远端字节后，把 `internal/plugins/release.go` 里的 `releaseRef` 指向对应的提交，再验证和构建阅读器。已有客户端继续使用原先批准的版本。
4. 本地功能回归用 `.\scripts\verify.ps1 -Edge -TestOnly`。如需真实安装测试，在项目根目录单独执行以下命令。它会启用临时书库，通过阅读器安装五个插件、卸载、重启并重新下载伴读、生词本和 Z-Library，检查原记录仍然可用。 第二个测试另取两个旧包作为临时文件，验证实际更新、重启和卸载。

```powershell
$prior = $env:PANDBOOKS_GITHUB_CHECK
try {
    $env:PANDBOOKS_GITHUB_CHECK = '1'
    go test -tags integration -count=1 -v -run '^TestLiveGitHubPluginShelf$' -timeout 6m ./internal/server
    go test -tags integration -count=1 -v -run '^TestLiveGitHubPluginUpgrade$' -timeout 3m ./internal/plugins
} finally {
    $env:PANDBOOKS_GITHUB_CHECK = $prior
}
```
