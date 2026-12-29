package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bookpress/internal/brand"
	"bookpress/internal/storage"
)

const maxCLIOutput = 8 << 20

// Leave unrelated temp files (including older versions' workspaces) alone.
// Serialize root creation/removal but allow independent concurrent jobs.
var scratchMu sync.Mutex

func newCLIWorkspace() (string, error) {
	scratchMu.Lock()
	defer scratchMu.Unlock()
	root := storage.CLIWorkspaceDir()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "task-")
}

func removeCLIWorkspace(dir string) error {
	var err error
	for _, delay := range []time.Duration{0, 30, 90, 200, 400} {
		if delay > 0 {
			time.Sleep(delay * time.Millisecond)
		}
		if err = os.RemoveAll(dir); err == nil {
			scratchMu.Lock()
			_ = os.Remove(filepath.Dir(dir)) // only succeeds if empty
			scratchMu.Unlock()
			return nil
		}
	}
	return err
}

func callCLI(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (out string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	entry, err := cliEntry(st)
	if err != nil {
		return "", err
	}
	dir, err := newCLIWorkspace()
	if err != nil {
		return "", err
	}
	defer func() {
		if cleanupErr := removeCLIWorkspace(dir); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("未能移除临时目录 %s: %w", dir, cleanupErr))
		}
	}()
	// A turn may already have reached the provider even if the process exits
	// abnormally. Let the reader decide whether to send it again.
	return invokeCLIOnce(ctx, st, entry, dir, systemPrompt+"\n\n"+userPrompt, onDelta)
}

func invokeCLIOnce(ctx context.Context, st storage.AppSettings, entry, workDir, prompt string, onDelta func(string)) (string, error) {
	runCtx, progress, cancel := cliRunContext(ctx)
	defer cancel()
	provider, model := firstNonEmpty(st.CLIProvider, "claude"), strings.TrimSpace(st.CLIModel)
	var args []string
	useStdin := true
	stream := provider == "claude" && onDelta != nil
	switch provider {
	case "claude":
		args = []string{"-p", "--no-session-persistence", "--tools", "", "--strict-mcp-config", "--disable-slash-commands"}
		if stream {
			args = append(args, "--output-format", "stream-json", "--verbose", "--include-partial-messages")
		} else {
			args = append(args, "--output-format", "text")
		}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "codex":
		args = []string{"exec", "--skip-git-repo-check", "--ephemeral", "-s", "read-only", "--color", "never"}
		if model != "" {
			args = append(args, "-m", model)
		}
		args = append(args, "-") // only the final message goes to stdout
	case "codebuddy":
		args = []string{"-p", "--output-format", "text"}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "gemini", "qwen", "opencode":
		args = []string{"-p", ""}
		if provider == "opencode" {
			args = []string{"run", "--title", brand.Name}
		}
		if model != "" {
			args = append(args, "-m", model)
		}
	case "ollama":
		args = []string{"run", model}
	case "custom":
		for _, arg := range splitCommandArgs(st.CLICommand)[1:] {
			if strings.Contains(arg, "{prompt_file}") {
				file := filepath.Join(workDir, "prompt.txt")
				if useStdin {
					if err := os.WriteFile(file, []byte(prompt), 0o600); err != nil {
						return "", err
					}
					useStdin = false
				}
				arg = strings.ReplaceAll(arg, "{prompt_file}", file)
			}
			args = append(args, strings.ReplaceAll(arg, "{model}", model))
		}
	default:
		return "", errors.New("不支持的 CLI")
	}
	if jsEntry(entry) {
		args = append([]string{entry}, args...)
		entry = findNode(entry)
		if entry == "" {
			return "", errors.New("找不到 Node.js，无法启动所选 CLI")
		}
	}
	if provider == "ollama" {
		if err := requireOllamaModel(runCtx, entry, workDir, model); err != nil {
			return "", err
		}
	}
	cmd := exec.CommandContext(runCtx, entry, args...)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "NO_COLOR=1", "FORCE_COLOR=0")
	if provider == "opencode" {
		// The CLI's default session database belongs to the user. Request a
		// per-call database under our scratch directory and no tool access.
		cmd.Env = append(cmd.Env,
			"OPENCODE_DB="+filepath.Join(workDir, "session.sqlite"),
			"OPENCODE_DISABLE_AUTOUPDATE=1",
			`OPENCODE_PERMISSION={"*":"deny"}`,
		)
	}
	if useStdin {
		cmd.Stdin = strings.NewReader(prompt)
	}
	stdout := &limitedOutput{limit: maxCLIOutput, progress: progress}
	stderr := &limitedOutput{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var events claudeEvents
	if stream {
		events.onDelta = func(text string) {
			progress()
			onDelta(text)
		}
		cmd.Stdout = &events
	}
	err := runCLIJob(cmd)
	if runCtx.Err() != nil {
		return "", cliContextError(runCtx)
	}
	if err != nil {
		// CLI error streams can echo prompts, settings or credentials.
		return "", friendlyCLIError(provider, stderr.buf.String(), err)
	}
	if stdout.overflow || events.overflow {
		return "", errors.New("CLI 输出过长，已忽略不完整的回复")
	}
	text := cleanCLIOutput(stdout.buf.String())
	if stream {
		events.finish()
		if events.failed || !events.done {
			return "", errors.New("Claude 未正常结束本次回答，已忽略不完整的回复")
		}
		text = cleanCLIOutput(events.final)
	}
	if text == "" {
		return "", errors.New("CLI 没有返回正文，请检查登录状态和模型")
	}
	if onDelta != nil {
		onDelta(text)
	}
	return text, nil
}

// "ollama run" can pull a missing model. Check the inventory only on
// an explicit operation, with no book content or question attached.
func requireOllamaModel(ctx context.Context, entry, dir, model string) error {
	check, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(check, entry, "list")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out := &limitedOutput{limit: 1 << 20}
	cmd.Stdout = out
	if err := runCLIJob(cmd); err != nil {
		if err := check.Err(); err != nil {
			return err
		}
		return errors.New("无法确认 Ollama 模型列表，请检查服务是否可用")
	}
	for _, line := range strings.Split(cleanCLIOutput(out.buf.String()), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.EqualFold(fields[0], "NAME") {
			continue
		}
		if fields[0] == model || fields[0] == model+":latest" {
			return nil
		}
	}
	return errors.New("Ollama 未列出这个模型，已停止调用。请填写本机已有的完整模型名")
}

func friendlyCLIError(provider, stderr string, err error) error {
	detail := strings.ToLower(stderr)
	var reason string
	switch {
	case strings.Contains(detail, "401"), strings.Contains(detail, "login"), strings.Contains(detail, "sign in"), strings.Contains(detail, "authenticat"):
		reason = "请先在对应工具中登录"
	case strings.Contains(detail, "429"), strings.Contains(detail, "quota"), strings.Contains(detail, "rate limit"):
		reason = "请检查可用额度，或稍后重试"
	case strings.Contains(detail, "unknown option"), strings.Contains(detail, "unexpected argument"):
		reason = "此版本不支持所需参数，请更新 CLI 或改用翻译 API"
	case strings.Contains(detail, "timeout"), strings.Contains(detail, "connection"):
		reason = "请检查网络或模型服务"
	default:
		reason = err.Error()
	}
	return fmt.Errorf("%s 调用失败，%s", provider, reason)
}

type limitedOutput struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
	progress func()
}

func (out *limitedOutput) Write(p []byte) (int, error) {
	n := min(len(p), out.limit-out.buf.Len())
	out.buf.Write(p[:n])
	if out.progress != nil && len(bytes.TrimSpace(p[:n])) > 0 {
		out.progress()
	}
	out.overflow = out.overflow || n < len(p)
	return len(p), nil // keep draining pipes even when full
}

// os/exec owns the pipe reader. A child holding a handle open cannot strand a
// scanner after cancellation. Accumulated text is provisional until result.
type claudeEvents struct {
	onDelta                func(string)
	pending                []byte
	partial                strings.Builder
	last                   time.Time
	final                  string
	done, failed, overflow bool
}

func (c *claudeEvents) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && !c.overflow {
		line, rest, eol := bytes.Cut(p, []byte{'\n'})
		if len(c.pending)+len(line) > maxCLIOutput {
			c.overflow = true
			break
		}
		c.pending = append(c.pending, line...)
		if eol {
			c.finish()
		}
		p = rest
	}
	return n, nil
}

func (c *claudeEvents) finish() {
	line := bytes.TrimSpace(c.pending)
	c.pending = c.pending[:0]
	if len(line) == 0 || line[0] != '{' {
		return
	}
	var ev struct {
		Type    string
		Subtype string
		IsError bool `json:"is_error"`
		Result  string
		Event   struct {
			Type  string
			Delta struct{ Type, Text string }
		}
	}
	if json.Unmarshal(line, &ev) != nil {
		c.failed = true
		return
	}
	switch ev.Type {
	case "stream_event":
		delta := ev.Event.Delta
		if ev.Event.Type == "content_block_delta" && delta.Type == "text_delta" && delta.Text != "" {
			if c.partial.Len()+len(delta.Text) > maxCLIOutput {
				c.overflow = true
				return
			}
			c.partial.WriteString(delta.Text)
			if time.Since(c.last) >= 100*time.Millisecond {
				c.last = time.Now()
				c.onDelta(c.partial.String())
			}
		}
	case "result":
		c.done = true
		c.failed = c.failed || ev.IsError || (ev.Subtype != "" && ev.Subtype != "success")
		c.final = ev.Result
	case "error":
		c.failed = true
	}
}
