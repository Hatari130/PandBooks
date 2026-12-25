package translator

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"bookpress/internal/storage"
)

const createNoWindow = 0x08000000

var reANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

type cliCatalogItem struct {
	Key     string
	Name    string
	Command string
	Hint    string
}

var cliCatalog = []cliCatalogItem{
	{Key: "claude", Name: "Claude Code", Command: "claude", Hint: "复用 Claude Pro/Max 订阅 · 静默纯文本翻译"},
	{Key: "codex", Name: "Codex CLI", Command: "codex", Hint: "复用 ChatGPT Plus/Pro 订阅 · exec 静默输出"},
	{Key: "gemini", Name: "Gemini CLI", Command: "gemini", Hint: "复用 Google 账号额度 · 非交互模式"},
	{Key: "opencode", Name: "OpenCode", Command: "opencode", Hint: "复用 OpenCode 已配置模型"},
	{Key: "qwen", Name: "Qwen Code", Command: "qwen", Hint: "复用 Qwen Code CLI 已登录额度"},
}

func extraSearchDirs() []string {
	var dirs []string
	if appData := os.Getenv("APPDATA"); appData != "" {
		dirs = append(dirs, filepath.Join(appData, "npm"))
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		dirs = append(dirs,
			filepath.Join(localApp, "Programs", "OpenAI", "Codex", "bin"),
			filepath.Join(localApp, "qwen-code", "bin"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
		)
	}
	dirs = append(dirs, `D:\npm-global`, `C:\npm-global`)
	return dirs
}

func resolveBinary(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	if filepath.IsAbs(cmd) {
		if _, err := os.Stat(cmd); err == nil {
			return cmd
		}
		return ""
	}
	if p, err := exec.LookPath(cmd); err == nil {
		return p
	}
	exts := []string{".exe", ".cmd", ".bat", ""}
	for _, dir := range extraSearchDirs() {
		for _, ext := range exts {
			cand := filepath.Join(dir, cmd+ext)
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
				return cand
			}
		}
	}
	return ""
}

func DetectInstalledCLIs() []storage.DetectedCLI {
	out := make([]storage.DetectedCLI, 0, len(cliCatalog)+1)
	for _, item := range cliCatalog {
		found := resolveBinary(item.Command)
		out = append(out, storage.DetectedCLI{
			Key:       item.Key,
			Name:      item.Name,
			Command:   item.Command,
			Path:      found,
			Installed: found != "",
			Hint:      item.Hint,
		})
	}
	out = append(out, storage.DetectedCLI{
		Key:       "custom",
		Name:      "自定义 CLI 命令",
		Command:   "",
		Installed: true,
		Hint:      "任意支持标准输入（stdin）或 {prompt_file} 的本地 CLI",
	})
	return out
}

func PickBestDefaultCLI() string {
	for _, item := range DetectInstalledCLIs() {
		if item.Key != "custom" && item.Installed {
			return item.Key
		}
	}
	return "claude"
}

func ValidateCLISettings(st storage.AppSettings) error {
	if st.CLIProvider == "custom" {
		if strings.TrimSpace(st.CLICommand) == "" {
			return errors.New("请填写自定义 CLI 命令（例如：ollama run qwen2.5:14b）")
		}
		fields := splitCommandArgs(st.CLICommand)
		if len(fields) == 0 || resolveBinary(fields[0]) == "" {
			return fmt.Errorf("未找到自定义命令可执行文件：%s", st.CLICommand)
		}
		return nil
	}
	binName := strings.TrimSpace(st.CLICommand)
	if binName == "" {
		binName = st.CLIProvider
	}
	if resolveBinary(binName) == "" {
		return fmt.Errorf("本机未检测到 `%s` CLI，请确认已安装并在 PATH 中，或切换其他已检测的 CLI / HTTP API 模式", binName)
	}
	return nil
}

func callCLI(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	if err := ValidateCLISettings(st); err != nil {
		return "", err
	}

	fullPrompt := systemPrompt + "\n\n" + userPrompt

	// Isolated empty working directory so agentic CLIs never scan random repo files
	workDir, err := os.MkdirTemp("", "bookpress_cli_work_")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(workDir)

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		out, err := invokeCLIOnce(ctx, st, workDir, fullPrompt, onDelta)
		if err == nil && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(out), nil
		}
		lastErr = err
		if lastErr == nil {
			lastErr = errors.New("CLI 返回内容为空")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return "", lastErr
}

func invokeCLIOnce(ctx context.Context, st storage.AppSettings, workDir, fullPrompt string, onDelta func(string)) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 240*time.Second)
	defer cancel()

	var exePath string
	var args []string
	var codexOutFile string
	useStdin := true
	useClaudeStream := false

	provider := st.CLIProvider
	if provider == "" {
		provider = "claude"
	}

	switch provider {
	case "claude":
		bin := resolveBinary(firstNonEmpty(st.CLICommand, "claude"))
		// Prefer direct claude.exe over npm .cmd shim so empty args like --tools "" are never mangled by cmd.exe
		if strings.HasSuffix(strings.ToLower(bin), ".cmd") {
			native := filepath.Join(filepath.Dir(bin), "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
			if fi, err := os.Stat(native); err == nil && !fi.IsDir() {
				bin = native
			}
		}
		exePath = bin
		if onDelta != nil {
			useClaudeStream = true
			args = []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--no-session-persistence", "--tools", ""}
		} else {
			args = []string{"-p", "--output-format", "text", "--no-session-persistence", "--tools", ""}
		}
		if m := strings.TrimSpace(st.CLIModel); m != "" {
			args = append(args, "--model", m)
		}

	case "codex":
		exePath = resolveBinary(firstNonEmpty(st.CLICommand, "codex"))
		codexOutFile = filepath.Join(workDir, "codex_last.txt")
		args = []string{
			"exec",
			"--skip-git-repo-check",
			"--ephemeral",
			"-s", "read-only",
			"--color", "never",
			"-o", codexOutFile,
		}
		if m := strings.TrimSpace(st.CLIModel); m != "" {
			args = append(args, "-m", m)
		}
		args = append(args, "-")

	case "gemini":
		exePath = resolveBinary(firstNonEmpty(st.CLICommand, "gemini"))
		args = []string{"-p", ""}
		if m := strings.TrimSpace(st.CLIModel); m != "" {
			args = append(args, "-m", m)
		}

	case "opencode":
		exePath = resolveBinary(firstNonEmpty(st.CLICommand, "opencode"))
		args = []string{"run"}
		if m := strings.TrimSpace(st.CLIModel); m != "" {
			args = append(args, "-m", m)
		}

	case "qwen":
		exePath = resolveBinary(firstNonEmpty(st.CLICommand, "qwen"))
		args = []string{"-p", ""}
		if m := strings.TrimSpace(st.CLIModel); m != "" {
			args = append(args, "-m", m)
		}

	case "custom":
		parts := splitCommandArgs(st.CLICommand)
		if len(parts) == 0 {
			return "", errors.New("自定义 CLI 命令为空")
		}
		exePath = resolveBinary(parts[0])
		rawArgs := parts[1:]
		promptFile := filepath.Join(workDir, "prompt.txt")
		_ = os.WriteFile(promptFile, []byte(fullPrompt), 0o644)
		for _, a := range rawArgs {
			if strings.Contains(a, "{prompt_file}") {
				useStdin = false
				a = strings.ReplaceAll(a, "{prompt_file}", promptFile)
			}
			if strings.Contains(a, "{model}") {
				a = strings.ReplaceAll(a, "{model}", strings.TrimSpace(st.CLIModel))
			}
			args = append(args, a)
		}

	default:
		return "", fmt.Errorf("未知 CLI 类型：%s", provider)
	}

	if exePath == "" {
		return "", fmt.Errorf("未找到 CLI 可执行文件（%s）", provider)
	}

	cmd := exec.CommandContext(runCtx, exePath, args...)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	// Ensure UTF-8 encoding in child Node/Python/CLI processes
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "NO_COLOR=1", "FORCE_COLOR=0")
	if useStdin {
		cmd.Stdin = strings.NewReader(fullPrompt)
	}

	if useClaudeStream {
		return runClaudeStream(cmd, exePath, onDelta)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if codexOutFile != "" {
		if raw, rerr := os.ReadFile(codexOutFile); rerr == nil && len(bytes.TrimSpace(raw)) > 0 {
			return cleanCLIOutput(string(raw)), nil
		}
	}

	outStr := cleanCLIOutput(stdout.String())
	errStr := cleanCLIOutput(stderr.String())

	if err != nil {
		if outStr != "" && strings.Contains(outStr, "<seg ") {
			return outStr, nil
		}
		detail := errStr
		if detail == "" {
			detail = outStr
		}
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("CLI 执行失败 (%s): %s", filepath.Base(exePath), truncateStr(detail, 260))
	}
	return outStr, nil
}

func runClaudeStream(cmd *exec.Cmd, exePath string, onDelta func(string)) (string, error) {
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动 CLI 失败 (%s): %w", filepath.Base(exePath), err)
	}

	var streamBuf strings.Builder
	var resultFallback string
	var assistantFallback string
	lastEmit := time.Time{}

	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var ev struct {
			Type   string `json:"type"`
			Result string `json:"result"`
			Event  *struct {
				Type  string `json:"type"`
				Delta *struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
			} `json:"event"`
			Message *struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}

		switch ev.Type {
		case "stream_event":
			if ev.Event != nil && ev.Event.Type == "content_block_delta" && ev.Event.Delta != nil && ev.Event.Delta.Type == "text_delta" && ev.Event.Delta.Text != "" {
				streamBuf.WriteString(ev.Event.Delta.Text)
				if onDelta != nil && time.Since(lastEmit) >= 120*time.Millisecond {
					lastEmit = time.Now()
					onDelta(streamBuf.String())
				}
			}
		case "assistant":
			if ev.Message != nil {
				var ab strings.Builder
				for _, c := range ev.Message.Content {
					if c.Type == "text" {
						ab.WriteString(c.Text)
					}
				}
				if ab.Len() > 0 {
					assistantFallback = ab.String()
					if streamBuf.Len() == 0 && onDelta != nil {
						onDelta(assistantFallback)
					}
				}
			}
		case "result":
			if strings.TrimSpace(ev.Result) != "" {
				resultFallback = ev.Result
			}
		}
	}

	waitErr := cmd.Wait()
	finalText := strings.TrimSpace(streamBuf.String())
	if finalText == "" {
		finalText = strings.TrimSpace(resultFallback)
	}
	if finalText == "" {
		finalText = strings.TrimSpace(assistantFallback)
	}
	finalText = cleanCLIOutput(finalText)
	if finalText != "" && onDelta != nil {
		onDelta(finalText)
	}

	if waitErr != nil {
		if finalText != "" && strings.Contains(finalText, "<seg ") {
			return finalText, nil
		}
		detail := cleanCLIOutput(stderr.String())
		if detail == "" {
			detail = waitErr.Error()
		}
		return "", fmt.Errorf("CLI 执行失败 (%s): %s", filepath.Base(exePath), truncateStr(detail, 260))
	}
	return finalText, nil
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
