//go:build integration

package plugins

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"bookpress/internal/storage"
)

// The release tree retains the last published modules for older readers.
// Download them as inert data and exercise the real upgrade path.
func TestLiveGitHubPluginUpgrade(t *testing.T) {
	if os.Getenv("PANDBOOKS_GITHUB_CHECK") != "1" {
		t.Skip("set PANDBOOKS_GITHUB_CHECK to exercise the public release")
	}
	for _, id := range []string{PluginAIAssistant, PluginZLibrary} {
		t.Run(id, func(t *testing.T) {
			st := storage.NewStore(t.TempDir())
			m := NewManager(st)
			prev := priorModules[id]
			prev.File = id + "-1.0.0.mjs"
			old, err := m.download(t.Context(), prev)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(st.PluginsDir(), id+".pbpack")
			if err := os.WriteFile(path, old, 0600); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(st.PluginDataDir(id), "sample.json")
			if err := os.WriteFile(marker, []byte("[]"), 0600); err != nil {
				t.Fatal(err)
			}
			if !m.canUpdate(id) || m.IsEnabled(id) {
				t.Fatal("prior module should only be available for replacement")
			}
			if err := m.Install(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			current, _ := approved(id)
			restarted := NewManager(st)
			if data, ok := restarted.verified(id); !ok || !current.matches(data) || !restarted.IsEnabled(id) || restarted.canUpdate(id) {
				t.Fatal("installed module not ready after restart")
			}
			if err := restarted.Uninstall(id); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("package remained after removal", err)
			}
			if b, err := os.ReadFile(marker); err != nil || !bytes.Equal(b, []byte("[]")) {
				t.Fatal("upgrade or removal changed local data")
			}
			t.Logf("verified GitHub %s to %s, restart and removal", prev.File, current.File)
		})
	}
}
