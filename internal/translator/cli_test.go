package translator

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdditionalLocalEntryPoints(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, env := range []string{"NPM_CONFIG_PREFIX", "PNPM_HOME", "VOLTA_HOME"} {
		dir := t.TempDir()
		t.Setenv(env, dir)
		if env == "VOLTA_HOME" {
			dir = filepath.Join(dir, "bin")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		entry := filepath.Join(dir, "codex.exe")
		if err := os.WriteFile(entry, []byte("entry point marker only"), 0600); err != nil {
			t.Fatal(err)
		}
		if got := resolveBinary("codex"); got != entry {
			t.Fatalf("%s: %q", env, got)
		}
		t.Setenv(env, "")
	}
}

func TestDiscoverClaudeModels(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsJSON := `{
		"model": "trae-cn/deepseek-v4.1-flash-1214",
		"modelPicker": {
			"options": [
				{"model": "auto/deepseek-v4.1-flash[1m]", "label": "DeepSeek V4.1 Flash", "description": "routing"},
				{"model": "codex/gpt-6.3-astra", "label": "GPT-6.3 Astra", "description": "ChatGPT"}
			]
		},
		"env": {
			"ANTHROPIC_DEFAULT_SONNET_MODEL": "trae-cn/deepseek-v4.1-flash-1214"
		}
	}`
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(settingsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	defModel, models := discoverClaudeModels(home)
	if defModel != "trae-cn/deepseek-v4.1-flash-1214" {
		t.Fatalf("expected default model trae-cn/deepseek-v4.1-flash-1214, got %q", defModel)
	}
	ids := map[string]string{}
	for _, m := range models {
		ids[m.ID] = m.Label
	}
	if _, ok := ids["auto/deepseek-v4.1-flash[1m]"]; !ok {
		t.Fatalf("missing modelPicker option in %+v", models)
	}
	if ids["codex/gpt-6.3-astra"] != "GPT-6.3 Astra" {
		t.Fatalf("expected label GPT-6.3 Astra, got %q", ids["codex/gpt-6.3-astra"])
	}
	if _, ok := ids["sonnet"]; !ok {
		t.Fatalf("expected standard sonnet alias fallback")
	}
}

func TestDiscoverCodexModels(t *testing.T) {
	home := t.TempDir()
	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `
# comment
model = "gpt-6.3-astra"
model_catalog_json = "catalog.json"

[model_providers.other]
model = "should-be-ignored"
`
	catalog := `{"models": [
		{"slug": "gpt-6.3-astra", "display_name": "GPT-6.3-Astra"},
		{"slug": "gpt-6.2-sol", "display_name": "GPT-6.2-Sol"}
	]}`
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "catalog.json"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}

	defModel, models := discoverCodexModels(home)
	if defModel != "gpt-6.3-astra" {
		t.Fatalf("expected default gpt-6.3-astra, got %q", defModel)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 deduplicated models, got %d: %+v", len(models), models)
	}
	if models[0].Label != "GPT-6.3-Astra" {
		t.Fatalf("expected enriched display_name label on default model, got %+v", models[0])
	}
}

func TestDiscoverOpenCodeModels(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{
		"model": "anthropic/claude-sonnet-4-5",
		"provider": {
			"deepseek": {
				"name": "DeepSeek",
				"models": {
					"deepseek-chat": {"name": "DeepSeek Chat"}
				}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	defModel, models := discoverOpenCodeModels(home, "")
	if defModel != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("expected default anthropic/claude-sonnet-4-5, got %q", defModel)
	}
	foundDS := false
	for _, m := range models {
		if m.ID == "deepseek/deepseek-chat" && m.Label == "DeepSeek Chat · DeepSeek" {
			foundDS = true
		}
	}
	if !foundDS {
		t.Fatalf("expected deepseek/deepseek-chat in %+v", models)
	}
}

func TestIgnoredShimPath(t *testing.T) {
	if !isIgnoredShimPath(`D:\Program Files\Microsoft VS Code\bin\copilot-shim\copilot.exe`) {
		t.Fatalf("expected VS Code copilot-shim to be ignored")
	}
	if isIgnoredShimPath(`D:\npm-global\claude.cmd`) {
		t.Fatalf("claude.cmd should not be ignored")
	}
}
