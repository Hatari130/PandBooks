package server_test

import (
	"os"
	"path/filepath"
	"testing"

	"bookpress/internal/storage"
)

func fixturePlugins(t *testing.T, st *storage.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		version := "1.0.0"
		if id == "ai-assistant" || id == "z-library" {
			version = "1.1.0"
		}
		raw, err := os.ReadFile(filepath.Join("../../plugin-packages/v1", id+"-"+version+".mjs"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(st.PluginsDir(), id+".pbpack"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
