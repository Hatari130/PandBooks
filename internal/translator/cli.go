package translator

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"bookpress/internal/storage"
)

var reANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

type cliCatalogItem struct {
	Key     string
	Name    string
	Command string
	Hint    string
}

var cliCatalog = []cliCatalogItem{
	{Key: "claude", Name: "Claude Code", Command: "claude", Hint: "单次提问，关闭内置工具和会话保存"},
	{Key: "codex", Name: "Codex CLI", Command: "codex", Hint: "只读沙盒，使用临时会话"},
	{Key: "opencode", Name: "OpenCode", Command: "opencode", Hint: "请求使用临时会话库，客户端可能另存日志"},
	{Key: "codebuddy", Name: "CodeBuddy Code", Command: "codebuddy", Hint: "腾讯命令行工具，单次提问，客户端可能另存会话"},
	{Key: "gemini", Name: "Gemini CLI", Command: "gemini", Hint: "单次提问，客户端可能另存会话"},
	{Key: "qwen", Name: "Qwen Code", Command: "qwen", Hint: "单次提问，客户端可能另存会话"},
	{Key: "ollama", Name: "Ollama", Command: "ollama", Hint: "填写本机已有模型名，运行时可能启动 Ollama 服务"},
}

func extraSearchDirs() []string {
	var dirs []string
	for _, key := range []string{"NPM_CONFIG_PREFIX", "PNPM_HOME", "VOLTA_HOME"} {
		if root := os.Getenv(key); filepath.IsAbs(root) {
			if key == "VOLTA_HOME" {
				root = filepath.Join(root, "bin")
			}
			dirs = append(dirs, root)
		}
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		dirs = append(dirs, filepath.Join(appData, "npm"))
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		dirs = append(dirs,
			filepath.Join(localApp, "Programs", "Ollama"),
			filepath.Join(localApp, "Programs", "OpenAI", "Codex", "bin"),
			filepath.Join(localApp, "qwen-code", "bin"),
			filepath.Join(localApp, "Volta", "bin"),
			filepath.Join(localApp, "pnpm"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".opencode", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, "scoop", "shims"),
		)
	}
	dirs = append(dirs, `D:\npm-global`, `C:\npm-global`)
	return dirs
}

func isIgnoredShimPath(p string) bool {
	low := strings.ToLower(filepath.Clean(p))
	return strings.Contains(low, `\copilot-shim\`)
}

// Startup only checks entry points. Loading local model preferences is opt-in.
// Neither path starts a CLI, contacts a service or tests a user's credentials.
func DetectInstalledCLIs() []storage.DetectedCLI {
	return detectCLIs(false)
}

func ScanLocalModels() []storage.DetectedCLI {
	return detectCLIs(true)
}

func detectCLIs(withModels bool) []storage.DetectedCLI {
	home, _ := os.UserHomeDir()
	out := make([]storage.DetectedCLI, 0, len(cliCatalog)+1)
	for _, item := range cliCatalog {
		path := resolveBinary(item.Command)
		c := storage.DetectedCLI{
			Key: item.Key, Name: item.Name, Command: item.Command,
			Path: path, Installed: path != "", Hint: item.Hint,
		}
		if withModels && c.Installed {
			c.DefaultModel, c.Models = discoverModelsForAgent(item.Key, home, os.Getenv("APPDATA"))
		}
		out = append(out, c)
	}
	return append(out, storage.DetectedCLI{
		Key: "custom", Name: "自定义命令",
		Hint: "仅使用你信任的程序。默认从标准输入读取问题",
	})
}

func appendUniqueModel(list *[]storage.CLIModelOption, seen map[string]int, opt storage.CLIModelOption) {
	id := strings.TrimSpace(opt.ID)
	if id == "" {
		return
	}
	opt.ID = id
	opt.Label = strings.TrimSpace(opt.Label)
	opt.Description = strings.TrimSpace(opt.Description)
	if idx, ok := seen[id]; ok {
		if (*list)[idx].Label == "" && opt.Label != "" {
			(*list)[idx].Label = opt.Label
		}
		if (*list)[idx].Description == "" && opt.Description != "" {
			(*list)[idx].Description = opt.Description
		}
		return
	}
	seen[id] = len(*list)
	*list = append(*list, opt)
}

func discoverModelsForAgent(key, home, appData string) (string, []storage.CLIModelOption) {
	switch key {
	case "claude":
		return discoverClaudeModels(home)
	case "codex":
		return discoverCodexModels(home)
	case "gemini":
		return discoverGeminiModels(home)
	case "opencode":
		return discoverOpenCodeModels(home, appData)
	case "qwen":
		return discoverQwenModels(home)
	default:
		return "", nil
	}
}

func discoverClaudeModels(home string) (string, []storage.CLIModelOption) {
	var models []storage.CLIModelOption
	seen := map[string]int{}
	var defModel string

	readSettingsFile := func(p string) {
		raw, err := os.ReadFile(p)
		if err != nil {
			return
		}
		var cfg struct {
			Model string `json:"model"`
			Env   struct {
				Model  string `json:"ANTHROPIC_MODEL"`
				Sonnet string `json:"ANTHROPIC_DEFAULT_SONNET_MODEL"`
				Opus   string `json:"ANTHROPIC_DEFAULT_OPUS_MODEL"`
				Haiku  string `json:"ANTHROPIC_DEFAULT_HAIKU_MODEL"`
			} `json:"env"`
			ModelPicker *struct {
				Options []struct {
					Model       string `json:"model"`
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"modelPicker"`
		}
		if json.Unmarshal(raw, &cfg) != nil {
			return
		}
		if m := strings.TrimSpace(cfg.Model); m != "" {
			defModel = m
			appendUniqueModel(&models, seen, storage.CLIModelOption{ID: m})
		}
		if cfg.ModelPicker != nil {
			for _, o := range cfg.ModelPicker.Options {
				appendUniqueModel(&models, seen, storage.CLIModelOption{
					ID:          o.Model,
					Label:       o.Label,
					Description: o.Description,
				})
			}
		}
		if defModel == "" {
			defModel = strings.TrimSpace(cfg.Env.Model)
		}
		for _, name := range []string{cfg.Env.Model, cfg.Env.Sonnet, cfg.Env.Opus, cfg.Env.Haiku} {
			if value := strings.TrimSpace(name); value != "" {
				appendUniqueModel(&models, seen, storage.CLIModelOption{ID: value})
			}
		}
	}

	if home != "" {
		readSettingsFile(filepath.Join(home, ".claude", "settings.json"))
		readSettingsFile(filepath.Join(home, ".claude", "settings.local.json"))
	}

	// Short aliases are options, not evidence of an account or a default.
	appendUniqueModel(&models, seen, storage.CLIModelOption{ID: "sonnet", Label: "Claude Sonnet（别名）"})
	appendUniqueModel(&models, seen, storage.CLIModelOption{ID: "opus", Label: "Claude Opus（旗舰别名）"})
	appendUniqueModel(&models, seen, storage.CLIModelOption{ID: "haiku", Label: "Claude Haiku（轻量别名）"})
	return defModel, models
}

var reTomlKV = regexp.MustCompile(`^\s*([A-Za-z0-9_.-]+)\s*=\s*"([^"]*)"`)

func discoverCodexModels(home string) (string, []storage.CLIModelOption) {
	var models []storage.CLIModelOption
	seen := map[string]int{}
	var defModel string
	var catalogPath string

	if home != "" {
		codexDir := filepath.Join(home, ".codex")
		if raw, err := os.ReadFile(filepath.Join(codexDir, "config.toml")); err == nil {
			inSection := false
			for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
				trim := strings.TrimSpace(line)
				if trim == "" || strings.HasPrefix(trim, "#") {
					continue
				}
				if strings.HasPrefix(trim, "[") {
					inSection = true
					continue
				}
				if inSection {
					continue
				}
				if m := reTomlKV.FindStringSubmatch(trim); len(m) == 3 {
					switch m[1] {
					case "model":
						defModel = strings.TrimSpace(m[2])
					case "model_catalog_json":
						catalogPath = strings.TrimSpace(m[2])
					}
				}
			}
		}
		if defModel != "" {
			appendUniqueModel(&models, seen, storage.CLIModelOption{ID: defModel})
		}
		if catalogPath != "" {
			if !filepath.IsAbs(catalogPath) {
				catalogPath = filepath.Join(codexDir, catalogPath)
			}
			if raw, err := os.ReadFile(catalogPath); err == nil {
				var cat struct {
					Models []struct {
						Slug        string `json:"slug"`
						DisplayName string `json:"display_name"`
						Name        string `json:"name"`
						Description string `json:"description"`
					} `json:"models"`
				}
				if json.Unmarshal(raw, &cat) == nil {
					for _, item := range cat.Models {
						lbl := firstNonEmpty(item.DisplayName, item.Name)
						appendUniqueModel(&models, seen, storage.CLIModelOption{
							ID:          item.Slug,
							Label:       lbl,
							Description: item.Description,
						})
					}
				}
			}
		}
	}

	return defModel, models
}

func extractJSONModelField(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return firstNonEmpty(obj.Name, obj.ID)
	}
	return ""
}

func discoverGeminiModels(home string) (string, []storage.CLIModelOption) {
	var models []storage.CLIModelOption
	seen := map[string]int{}
	var defModel string

	if home != "" {
		if raw, err := os.ReadFile(filepath.Join(home, ".gemini", "settings.json")); err == nil {
			var cfg struct {
				Model json.RawMessage `json:"model"`
			}
			if json.Unmarshal(raw, &cfg) == nil {
				if m := extractJSONModelField(cfg.Model); m != "" {
					defModel = m
					appendUniqueModel(&models, seen, storage.CLIModelOption{ID: m})
				}
			}
		}
	}

	return defModel, models
}

func discoverOpenCodeModels(home, appData string) (string, []storage.CLIModelOption) {
	var models []storage.CLIModelOption
	seen := map[string]int{}
	var defModel string

	var paths []string
	if home != "" {
		paths = append(paths,
			filepath.Join(home, ".config", "opencode", "opencode.json"),
			filepath.Join(home, ".config", "opencode", "config.json"),
		)
	}
	if appData != "" {
		paths = append(paths, filepath.Join(appData, "opencode", "opencode.json"))
	}

	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg struct {
			Model      string `json:"model"`
			SmallModel string `json:"small_model"`
			Provider   map[string]struct {
				Name   string `json:"name"`
				Models map[string]struct {
					Name string `json:"name"`
				} `json:"models"`
			} `json:"provider"`
		}
		if json.Unmarshal(raw, &cfg) != nil {
			continue
		}
		if m := strings.TrimSpace(cfg.Model); m != "" {
			if defModel == "" {
				defModel = m
			}
			appendUniqueModel(&models, seen, storage.CLIModelOption{ID: m})
		}
		if m := strings.TrimSpace(cfg.SmallModel); m != "" {
			appendUniqueModel(&models, seen, storage.CLIModelOption{ID: m})
		}
		for provKey, prov := range cfg.Provider {
			for mk, mv := range prov.Models {
				fullID := mk
				if !strings.Contains(mk, "/") && provKey != "" {
					fullID = provKey + "/" + mk
				}
				lbl := strings.TrimSpace(mv.Name)
				if lbl != "" && prov.Name != "" {
					lbl = lbl + " · " + prov.Name
				}
				appendUniqueModel(&models, seen, storage.CLIModelOption{ID: fullID, Label: lbl})
			}
		}
	}
	return defModel, models
}

func discoverQwenModels(home string) (string, []storage.CLIModelOption) {
	var models []storage.CLIModelOption
	seen := map[string]int{}
	var defModel string

	if home != "" {
		if raw, err := os.ReadFile(filepath.Join(home, ".qwen", "settings.json")); err == nil {
			var cfg struct {
				Model json.RawMessage `json:"model"`
			}
			if json.Unmarshal(raw, &cfg) == nil {
				if m := extractJSONModelField(cfg.Model); m != "" {
					defModel = m
					appendUniqueModel(&models, seen, storage.CLIModelOption{ID: m})
				}
			}
		}
	}
	return defModel, models
}

func cleanCLIOutput(s string) string {
	s = reANSI.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(s)
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

func splitCommandArgs(input string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	for _, r := range input {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}
