package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bookpress"
	"bookpress/internal/server"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

// Only the child copy of the test executable takes this path. This is the
// actual HTTP -> assistant -> custom CLI -> stdin/stdout pipeline.
func TestReaderCLIHelper(t *testing.T) {
	log := os.Getenv("PANDBOOKS_READER_TEST_CHILD")
	if log == "" {
		t.Skip("subprocess fixture")
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(3)
	}
	if bytes.Contains(input, []byte("等待退出")) {
		dir, _ := os.Getwd()
		if os.WriteFile(log, []byte(dir), 0600) != nil {
			os.Exit(4)
		}
		time.Sleep(12 * time.Second)
		fmt.Print("不应收到")
	} else if bytes.Contains(input, []byte("第二问")) && bytes.Contains(input, []byte("第一问")) && bytes.Contains(input, []byte("第一次回答")) {
		fmt.Print("已带入上一轮")
	} else if bytes.Contains(input, []byte("第一问")) {
		fmt.Print("第一次回答")
	} else {
		fmt.Print("没有历史")
	}
	os.Exit(0)
}

func TestReaderCLIContextAndShutdown(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	fixturePlugins(t, st, "ai-assistant")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "active-dir")
	t.Setenv("PANDBOOKS_READER_TEST_CHILD", log)
	if err := st.SaveSettings(storage.AppSettings{EngineMode: "cli", CLIProvider: "custom", CLICommand: fmt.Sprintf("\"%s\" -test.run=^TestReaderCLIHelper$", exe)}); err != nil {
		t.Fatal(err)
	}
	srv, err := server.Start(st, translator.NewEngine(st, nil), bookpress.WebFS, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	client := http.Client{Timeout: 15 * time.Second}
	ask := func(q string) (string, error) {
		payload, _ := json.Marshal(map[string]any{"question": q, "includeHistory": true})
		resp, err := client.Post(srv.BaseURL()+"/api/plugins/ai-assistant/ask", "application/json", bytes.NewReader(payload))
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		return string(raw), err
	}
	for _, item := range []struct{ question, answer string }{{"第一问", "第一次回答"}, {"第二问", "已带入上一轮"}} {
		reply, err := ask(item.question)
		if err != nil || !strings.Contains(reply, item.answer) || !strings.Contains(reply, `"done":true`) {
			t.Fatalf("%q: %s %v", item.question, reply, err)
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = ask("等待退出") }()
	var dir string
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) {
		if data, err := os.ReadFile(log); err == nil && len(data) > 0 {
			dir = string(data)
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if dir == "" {
		t.Fatal("child never started")
	}
	srv.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("request still running after close")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("workspace remains: %s, %v", dir, err)
	}
}
