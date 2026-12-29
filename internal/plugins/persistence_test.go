package plugins

import (
	"os"
	"sync"
	"testing"

	"bookpress/internal/storage"
)

func TestDamagedPluginDataIsNotOverwritten(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	vocab := NewVocabStore(st)
	assistant := NewAssistantStore(st)
	paths := []string{vocab.dataPath(), assistant.chatFile("bk_sample")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("[{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := vocab.Delete("word"); err == nil {
		t.Fatal("bad vocabulary must not be reset")
	}
	if _, err := vocab.ExportAnkiTSV(""); err == nil {
		t.Fatal("cannot export corrupt vocabulary")
	}
	if _, err := assistant.History("bk_sample"); err == nil {
		t.Fatal("expected history read error")
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != "[{" {
			t.Fatalf("plugin data changed: %s %v", raw, err)
		}
	}
}

func TestConcurrentPluginToggles(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	m := NewManager(st)
	installTestModules(t, st)
	var wg sync.WaitGroup
	for _, id := range []string{PluginAIAssistant, PluginVocabBook} {
		wg.Go(func() {
			if _, err := m.SetEnabled(id, false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if m.IsEnabled(PluginAIAssistant) || m.IsEnabled(PluginVocabBook) {
		t.Fatal("concurrent toggle lost")
	}
}
