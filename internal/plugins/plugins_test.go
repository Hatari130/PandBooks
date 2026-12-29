package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookpress/internal/storage"
)

func TestPluginManagerToggleAndExternalDiscovery(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	mgr := NewManager(st)

	if len(mgr.List()) != 0 || mgr.IsEnabled(PluginAIAssistant) || mgr.IsEnabled(PluginVocabBook) {
		t.Fatal("new library auto-installed plugins")
	}
	installTestModules(t, st)
	// Drop a sample external plugin manifest
	extDir := filepath.Join(st.PluginsDir(), "film-glossary-pack")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"film-glossary-pack","name":"电影学词库包","description":"内置电影理论术语","version":"1.0.0","capabilities":["pack"]}`
	if err := os.WriteFile(filepath.Join(extDir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	list := mgr.List()
	if len(list) != 3 {
		t.Fatalf("expected 3 plugins (2 downloaded + 1 external), got %d", len(list))
	}
	if !mgr.IsEnabled(PluginAIAssistant) || !mgr.IsEnabled(PluginVocabBook) {
		t.Fatalf("newly installed plugins should be enabled")
	}

	list, err := mgr.SetEnabled(PluginVocabBook, false)
	if err != nil {
		t.Fatal(err)
	}
	if mgr.IsEnabled(PluginVocabBook) {
		t.Fatalf("expected vocab-notebook to be disabled")
	}
	foundDisabled := false
	for _, p := range list {
		if p.ID == PluginVocabBook && !p.Enabled {
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("disabled state not reflected in List()")
	}
}

func TestVocabStoreCRUDDedupAndExport(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	vs := NewVocabStore(st)

	e1, err := vs.LookupAndAdd(context.Background(), AddVocabRequest{
		Word:         "mise-en-scène",
		Reading:      "/ˌmiːz ɒn ˈsɛn/",
		POS:          "名词",
		Meaning:      "场面调度",
		SentenceOrig: "Ford's mise-en-scène reveals space through gesture.",
		SentenceZh:   "福特的场面调度借由手势揭示空间。",
		BookID:       "bk_1",
		BookTitle:    "物质幽灵",
		ChapterNum:   2,
		Lang:         "en",
		AutoLookup:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Duplicate insert for same book should update rather than duplicate
	_, err = vs.LookupAndAdd(context.Background(), AddVocabRequest{
		Word:       "MISE-EN-SCÈNE",
		Meaning:    "场面调度（更新）",
		BookID:     "bk_1",
		AutoLookup: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if vs.Count() != 1 {
		t.Fatalf("expected deduped count=1, got %d", vs.Count())
	}

	list, err := vs.SetMastered(e1.ID, true)
	if err != nil || !list[0].Mastered {
		t.Fatalf("expected mastered=true, got err=%v list=%+v", err, list)
	}

	tsv, err := vs.ExportAnkiTSV("bk_1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tsv, "场面调度（更新）") || !strings.Contains(tsv, "\t") {
		t.Fatalf("unexpected Anki TSV: %q", tsv)
	}
	md, err := vs.ExportMarkdown("bk_1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "- [x] **MISE-EN-SCÈNE**") {
		t.Fatalf("unexpected Markdown export: %q", md)
	}

	list, err = vs.Delete(e1.ID)
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty list after delete, got %d", len(list))
	}
}

func TestAssistantThreadPersistenceAndLegacyMigration(t *testing.T) {
	st := storage.NewStore(t.TempDir())
	asst := NewAssistantStore(st)

	// Simulate legacy plain array JSON file
	legacyJSON := `[{"id":"m1","role":"user","content":"你好"}]`
	if err := os.WriteFile(asst.chatFile("bk_legacy"), []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	msgs, err := asst.History("bk_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Content != "你好" {
		t.Fatalf("failed to read legacy history: %+v", msgs)
	}

	// Verify ChatThread with SessionID round-trips cleanly and Clear resets it
	th := ChatThread{
		SessionID:      "sess_abc123",
		SessionEngine:  "cli:claude:",
		LastChapterNum: 2,
		Messages:       msgs,
	}
	if err := asst.writeThreadUnlocked("bk_legacy", th); err != nil {
		t.Fatal(err)
	}
	got, err := asst.readThreadUnlocked("bk_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "sess_abc123" || got.LastChapterNum != 2 || len(got.Messages) != 1 {
		t.Fatalf("unexpected thread after round-trip: %+v", got)
	}
	if err := asst.Clear("bk_legacy"); err != nil {
		t.Fatal(err)
	}
	cleared, err := asst.readThreadUnlocked("bk_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if cleared.SessionID != "" || len(cleared.Messages) != 0 {
		t.Fatalf("expected cleared thread, got: %+v", cleared)
	}
}
