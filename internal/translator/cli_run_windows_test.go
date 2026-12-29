package translator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bookpress/internal/storage"

	"golang.org/x/sys/windows"
)

type cliInvocation struct {
	Args   []string
	Dir    string
	Prompt string
	Files  []string
}

func TestMain(m *testing.M) {
	if path := os.Getenv("PANDBOOKS_TEST_CLI_LOG"); path != "" {
		if err := fakeCLI(path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Exercise exactly the Windows launcher used by the GUI, but never run an
// installed AI command. The test binary stands in for each tool.
func fakeCLI(log string) error {
	mode := os.Getenv("PANDBOOKS_TEST_CLI_MODE")
	if len(os.Args) == 2 && os.Args[1] == "list" {
		if input, _ := io.ReadAll(os.Stdin); len(input) != 0 {
			return errors.New("content sent to model inventory")
		}
		fmt.Println("NAME  ID  SIZE")
		fmt.Println("tiny:latest  aa  1GB")
		return nil
	}
	if mode == "child" {
		if err := os.WriteFile(log+".child", []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
			return err
		}
		time.Sleep(25 * time.Second)
		return nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	call := cliInvocation{Args: os.Args[1:], Dir: dir}
	if slices.Contains(call.Args, "--title") {
		if os.Getenv("OPENCODE_DB") != filepath.Join(dir, "session.sqlite") || os.Getenv("OPENCODE_DISABLE_AUTOUPDATE") != "1" || os.Getenv("OPENCODE_PERMISSION") != `{"*":"deny"}` {
			return errors.New("missing per-call database or process-scoped options")
		}
	}
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	call.Prompt = string(raw)
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		call.Files = append(call.Files, f.Name())
	}
	if mode == "file" {
		if len(call.Args) != 2 || call.Args[1] != "tiny" || call.Prompt != "" {
			return errors.New("unexpected file command")
		}
		data, err := os.ReadFile(call.Args[0])
		if err != nil {
			return err
		}
		call.Prompt = string(data)
	}
	f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(f).Encode(call); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	switch mode {
	case "tree":
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "PANDBOOKS_TEST_CLI_MODE=child")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			return err
		}
		return child.Wait()
	case "failure":
		fmt.Print("<seg id=\"1\">截断")
		return errors.New("unauthorized example PRIVATE_CONTENT")
	case "stream", "truncated", "rejected":
		fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"草稿"}}}`)
		switch mode {
		case "stream":
			fmt.Print(`{"type":"result","subtype":"success","result":"最终结果"}`)
		case "rejected":
			fmt.Println(`{"type":"result","is_error":true,"result":"拒绝"}`)
		}
	case "blank":
	default:
		fmt.Print("最终结果")
	}
	return nil
}

func cliTestConfig(t *testing.T, provider, mode string) (storage.AppSettings, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	log := filepath.Join(dir, "invocations.jsonl")
	t.Setenv("PANDBOOKS_TEST_CLI_LOG", log)
	t.Setenv("PANDBOOKS_TEST_CLI_MODE", mode)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := self
	if provider == "custom" {
		cmd = "\"" + self + "\""
	}
	return storage.AppSettings{EngineMode: "cli", CLIProvider: provider, CLICommand: cmd, CLIModel: "tiny"}, log
}

func checkInvocation(t *testing.T, path string) cliInvocation {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var call cliInvocation
	if err := json.Unmarshal(data, &call); err != nil {
		t.Fatalf("expected one launch: %s %v", data, err)
	}
	if !strings.HasPrefix(filepath.Base(call.Dir), "task-") || filepath.Base(filepath.Dir(call.Dir)) != "PandBooks-CLI" {
		t.Fatalf("working dir %q", call.Dir)
	}
	if _, err := os.Stat(call.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch remains: %v", err)
	}
	return call
}

func TestCLIInvocationIsolation(t *testing.T) {
	for _, provider := range []string{"claude", "codex", "codebuddy", "opencode", "gemini", "qwen", "ollama", "custom", "file"} {
		t.Run(provider, func(t *testing.T) {
			mode := "text"
			if provider == "claude" {
				mode = "stream"
			}
			if provider == "file" {
				mode = "file"
				provider = "custom"
			}
			st, log := cliTestConfig(t, provider, mode)
			if mode == "file" {
				st.CLICommand += " {prompt_file} {model}"
			}
			var events []string
			reply, err := callCLI(t.Context(), st, "系统", "段落 & 故事 📖", func(s string) { events = append(events, s) })
			if err != nil || reply != "最终结果" {
				t.Fatalf("reply %q %v", reply, err)
			}
			call := checkInvocation(t, log)
			if call.Prompt != "系统\n\n段落 & 故事 📖" || strings.Contains(strings.Join(call.Args, " "), "段落") {
				t.Fatal(call)
			}
			if mode == "file" && !slices.Equal(call.Files, []string{"prompt.txt"}) || mode != "file" && len(call.Files) != 0 {
				t.Fatalf("unexpected files: %v", call.Files)
			}
			if slices.Contains(call.Args, "--resume") || slices.Contains(call.Args, "--dangerously-skip-permissions") {
				t.Fatal(call.Args)
			}
			switch provider {
			case "claude":
				if !slices.Contains(call.Args, "--no-session-persistence") || !slices.Contains(call.Args, "") || !slices.Equal(events, []string{"草稿", "最终结果"}) {
					t.Fatal(call.Args, events)
				}
			case "opencode":
				if !slices.Contains(call.Args, "--title") || !slices.Contains(call.Args, "幕间") {
					t.Fatal(call.Args)
				}
			case "codex":
				if !slices.Contains(call.Args, "read-only") || !slices.Contains(call.Args, "--ephemeral") || slices.Contains(call.Args, "-o") || call.Args[len(call.Args)-1] != "-" {
					t.Fatal(call.Args)
				}
			}
		})
	}
}

func TestCLIFailureNeverCommitsOrResends(t *testing.T) {
	for _, mode := range []string{"failure", "blank", "truncated", "rejected"} {
		t.Run(mode, func(t *testing.T) {
			provider := "codex"
			if mode == "truncated" || mode == "rejected" {
				provider = "claude"
			}
			st, log := cliTestConfig(t, provider, mode)
			reply, err := callCLI(t.Context(), st, "", "问题", func(string) {})
			if err == nil || reply != "" || strings.Contains(err.Error(), "PRIVATE_CONTENT") {
				t.Fatal(reply, err)
			}
			checkInvocation(t, log)
		})
	}
}

func TestCancelCLIStopsChildProcess(t *testing.T) {
	st, log := cliTestConfig(t, "custom", "tree")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := callCLI(ctx, st, "", "取消", nil); done <- err }()
	var pid uint32
	for pid == 0 {
		if raw, err := os.ReadFile(log + ".child"); err == nil {
			_, _ = fmt.Sscanf(string(raw), "%d", &pid)
		}
		if pid > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("launcher exited before child: %v", err)
		case <-ctx.Done():
			t.Fatal("child did not start")
		case <-time.After(20 * time.Millisecond):
		}
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("cancellation did not finish")
	}
	if state, err := windows.WaitForSingleObject(handle, 1500); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("child still running %d %v", state, err)
	}
	checkInvocation(t, log)
}

func TestOllamaMissingModelNeverRuns(t *testing.T) {
	st, log := cliTestConfig(t, "ollama", "text")
	st.CLIModel = "not-installed"
	if _, err := callCLI(t.Context(), st, "", "本机选段", nil); err == nil || !strings.Contains(err.Error(), "未列出") {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("tried to run missing model")
	}
}

func TestCLIResolveBrokenNPM(t *testing.T) {
	dir := t.TempDir()
	shim := filepath.Join(dir, "gemini.cmd")
	pkg := filepath.Join(dir, "node_modules", "@google", "gemini-cli")
	if err := os.MkdirAll(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(shim, "placeholder")
	write(filepath.Join(dir, "node.exe"), "placeholder")
	t.Setenv("PATH", dir)
	if resolveEntry(shim) != "" {
		t.Fatal("orphaned shim detected")
	}
	meta := filepath.Join(pkg, "package.json")
	write(meta, `{"name":"@google/gemini-cli","bin":{"gemini":"index.js"}}`)
	if resolveEntry(shim) != "" {
		t.Fatal("missing target detected")
	}
	target := filepath.Join(pkg, "index.js")
	write(target, "placeholder")
	if resolveEntry(shim) != target {
		t.Fatal("valid shim not detected")
	}
	write(meta, `{"name":"@google/gemini-cli","bin":{"gemini":"../../../node.exe"}}`)
	if resolveEntry(shim) != "" {
		t.Fatal("escaped package root")
	}
}
