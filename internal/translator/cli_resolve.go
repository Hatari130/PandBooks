package translator

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bookpress/internal/storage"
)

// A Windows npm shim can survive uninstallation. Resolve its actual package
// entry point instead of invoking cmd.exe (and re-parsing user arguments).
var npmPackages = map[string]string{
	"claude":    "@anthropic-ai/claude-code",
	"codex":     "@openai/codex",
	"gemini":    "@google/gemini-cli",
	"opencode":  "opencode-ai",
	"qwen":      "@qwen-code/qwen-code",
	"codebuddy": "@tencent-ai/codebuddy-code",
}

func usableFile(path string) bool {
	if !filepath.IsAbs(path) || isIgnoredShimPath(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func jsEntry(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".cjs", ".mjs":
		return true
	}
	return false
}

func findNode(entry string) string {
	// npm installs node.exe alongside a shim or exposes it on PATH.
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, "node.exe")
		if usableFile(p) {
			return p
		}
	}
	for d := filepath.Dir(entry); filepath.Dir(d) != d; d = filepath.Dir(d) {
		if strings.EqualFold(filepath.Base(d), "node_modules") {
			if p := filepath.Join(filepath.Dir(d), "node.exe"); usableFile(p) {
				return p
			}
		}
	}
	return ""
}

func resolveEntry(p string) string {
	if !usableFile(p) {
		return ""
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".exe", ".com":
		return p
	case ".cmd", ".bat":
		name := strings.ToLower(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
		pkg, ok := npmPackages[name]
		if !ok {
			return ""
		}
		dir := filepath.Join(filepath.Dir(p), "node_modules", pkg)
		raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
		var meta struct {
			Name string
			Bin  json.RawMessage
		}
		if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Name != pkg {
			return ""
		}
		var bin string
		if json.Unmarshal(meta.Bin, &bin) != nil {
			var bins map[string]string
			if json.Unmarshal(meta.Bin, &bins) != nil {
				return ""
			}
			bin = bins[name]
		}
		if !filepath.IsLocal(bin) {
			return ""
		}
		p = filepath.Join(dir, bin)
		if !usableFile(p) {
			return ""
		}
		if strings.EqualFold(filepath.Ext(p), ".exe") {
			return p
		}
	}
	if jsEntry(p) && findNode(p) != "" {
		return p
	}
	return ""
}

func resolveBinary(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if filepath.IsAbs(cmd) {
		return resolveEntry(cmd)
	}
	if cmd == "" || filepath.Base(cmd) != cmd {
		return ""
	}
	exts := []string{".exe", ".cmd", ".bat", ".com"}
	if filepath.Ext(cmd) != "" {
		exts = []string{""}
	}
	// LookPath stops at the first broken shim. Continue through PATH in order,
	// excluding empty and relative entries and never using the book directory.
	seen := map[string]bool{}
	for _, dir := range append(filepath.SplitList(os.Getenv("PATH")), extraSearchDirs()...) {
		key := strings.ToLower(dir)
		if !filepath.IsAbs(dir) || seen[key] {
			continue
		}
		seen[key] = true
		for _, ext := range exts {
			if p := resolveEntry(filepath.Join(dir, cmd+ext)); p != "" {
				return p
			}
		}
	}
	return ""
}

var ErrCommandMissing = errors.New("找不到程序")

func cliEntry(st storage.AppSettings) (string, error) {
	provider := firstNonEmpty(st.CLIProvider, "claude")
	if provider == "custom" {
		fields := splitCommandArgs(st.CLICommand)
		if len(fields) == 0 {
			return "", errors.New("请填写自定义 CLI 命令")
		}
		p := resolveBinary(fields[0])
		if p == "" {
			return "", fmt.Errorf("%w，请填写可执行文件或 Node 脚本的完整路径", ErrCommandMissing)
		}
		return p, nil
	}
	for _, item := range cliCatalog {
		if item.Key != provider {
			continue
		}
		path := resolveBinary(firstNonEmpty(st.CLICommand, item.Command))
		if path == "" {
			return "", fmt.Errorf("%s %w，请在翻译设置里选择其他 CLI 或翻译 API", item.Name, ErrCommandMissing)
		}
		if provider == "ollama" && strings.TrimSpace(st.CLIModel) == "" {
			return "", errors.New("请填写本机已安装的 Ollama 模型名")
		}
		return path, nil
	}
	return "", errors.New("不支持的 CLI，请重新选择")
}

func ValidateCLISettings(st storage.AppSettings) error {
	_, err := cliEntry(st)
	return err
}
